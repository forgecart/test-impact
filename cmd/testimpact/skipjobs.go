// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/modfile"

	"github.com/forgecart/test-impact"
)

// The job of a Go module's project lints, tests and builds the module.
// What those three read is, by the workspace's Nx settings (nx.json): the
// module's own files, the files of the modules it depends on, and a fixed
// list of files of the workspace (jobInputs). Nx puts the job into the
// matrix when any of them changed, and it takes a module it depends on
// whole: one changed file anywhere in it. The go command builds from
// packages, not modules: of another module, the job reads the packages the
// module's packages import, directly or through others, and no other.
//
// So a module's job is left out of the matrix when the change, from the
// base commit to the head (from their merge base when the head does not
// hold the base: the branch's own change), reaches none of its code:
//
//  1. no file of the module changed;
//  2. no file changed in or under a package the module's packages import,
//     test files' imports among them, directly or through others;
//  3. no file changed that every Go job reads (jobInputs, and the files
//     that run every test, testimpact.FullRun), no project file of a
//     directory the module lies under (testimpact.ProjectOf; the module's
//     own and those inside it are files of the module), and a changed
//     go.mod or go.sum moved no version the workspace is built from;
//  4. the plan of its tests, made from its map, picks none: a test may
//     read any file of the repository when it runs, and the map knows.
//
// A module without tests is judged by the first three. Whatever cannot be
// told keeps the job: a project file that sets targets of its own or names
// projects it depends on (an entry "!x" names none: it removes one),
// packages that cannot be listed, an import that
// is neither there nor a generated package whose sources say what it
// imports (generated code is not there when the matrix is made: gen.go) nor
// in the module's map.

// The files of the workspace every Go job reads beside the code are the
// config's nx.jobInputs: Nx's named inputs and the other inputs of the
// plugin's targets.

// generatedBy returns the package of typed queries generated from a query
// file, by the config's generated.sqlc.queriesPackage: the file's path up
// to its From, then To; "" for any other file, and for a config without
// sqlc. The generated package is not in the tree when the matrix is made:
// a change to its queries is a change to it, for every module that builds
// with it.
func (r *reach) generatedBy(file string) string {
	sqlc := r.cfg.Generated.Sqlc
	if sqlc == nil {
		return ""
	}
	if at := strings.Index(file, sqlc.QueriesPackage.From); at >= 0 {
		return file[:at] + sqlc.QueriesPackage.To
	}
	return ""
}

// jobInput says why file is one every Go job reads (the config's
// nx.jobInputs, or a rule of every test), or "".
func (r *reach) jobInput(file string) string {
	for _, rule := range r.cfg.Nx.JobInputs {
		if testimpact.Matches(rule.Pattern, file) {
			return rule.Why
		}
	}
	if rule, ok := r.cfg.FullRule(file); ok {
		return rule.Why
	}
	return ""
}

// inputStart reads an input of a target in a project file: the start of
// the paths it takes in the workspace, "" for one that is judged already
// (the module's own files, the named inputs of nx.json the config's
// nx.judgedInputs lists, the go command's version), and false for a kind
// that is not judged. A pattern is taken by its start, up to its first
// star: wider than the pattern, never narrower.
func (r *reach) inputStart(input any) (start string, ok bool) {
	text, isText := input.(string)
	if !isText {
		runtime, _ := input.(map[string]any)
		return "", len(runtime) == 1 && runtime["runtime"] == "go version"
	}
	switch {
	case slices.Contains(r.cfg.Nx.JudgedInputs, text):
		return "", true
	case strings.HasPrefix(text, "{projectRoot}/") || strings.HasPrefix(text, "!{projectRoot}/"):
		return "", true
	case strings.HasPrefix(text, "{workspaceRoot}/"):
		start, _, _ = strings.Cut(strings.TrimPrefix(text, "{workspaceRoot}/"), "*")
		return start, start != ""
	}
	return "", false
}

// reach is what a change is to the Go jobs of the matrix: read once, asked
// for each job.
type reach struct {
	// cfg is the repository's: its module prefix, its task runner, its
	// generated code.
	cfg *testimpact.Config
	// git is asked for the files of both trees: an answer it did not
	// give (git.failed) reads as a file that is not there, so with one
	// nothing is told.
	git     *git
	src     *trees
	maps    string
	changes []testimpact.Change
	build   *testimpact.BuildList
	// imports are the packages of the workspace each of its packages
	// imports, by directory; tests are those its test files import beside
	// them. A binary is built with the test files of its own package
	// alone: a module's job reads the tests' imports of the module's own
	// packages and not those of the packages it depends on.
	imports map[string][]string
	tests   map[string][]string
	// modules are the directories of the workspace's modules.
	modules []string
	// problem says why nothing can be told: every job stays.
	problem string
}

// listedPackage is a package as go list prints it.
type listedPackage struct {
	ImportPath   string
	Imports      []string
	TestImports  []string
	XTestImports []string
}

// newReach reads the change of the branch, from base (changeBase) to head,
// and the packages of the workspace as the working tree has them.
func newReach(cfg *testimpact.Config, g *git, root, base, head, maps string, stderr io.Writer) *reach {
	r := &reach{cfg: cfg, git: g, src: &trees{git: g, root: root, base: base, head: head, cfg: cfg}, maps: maps, imports: map[string][]string{}, tests: map[string][]string{}}
	from, err := changeBase(g, base, head, stderr)
	if err != nil {
		r.problem = "head does not hold base and the two share no commit: what the branch changed cannot be told"
		return r
	}
	r.src.base = from
	if r.changes, err = g.changes(from, head); err != nil {
		r.problem = "git did not say what changed"
		return r
	}
	r.build = buildList(g, r.src, r.changes)
	work, err := modfile.ParseWork("go.work", r.src.New("go.work"), nil)
	if err != nil {
		r.problem = "the workspace file does not parse"
		return r
	}
	for _, use := range work.Use {
		r.modules = append(r.modules, path.Clean(filepath.ToSlash(use.Path)))
	}
	// "work": every package of the workspace's modules. -e: a package
	// that imports generated code not there yet is listed all the same,
	// with the import by its name.
	out, err := g.programs.output(g.ctx, root, false, "env", "GOFLAGS=", "go", "list", "-e", "-json=ImportPath,Imports,TestImports,XTestImports", "work")
	if err != nil {
		r.problem = "the packages of the workspace could not be listed"
		return r
	}
	decoder := json.NewDecoder(bytes.NewReader(out))
	for decoder.More() {
		var p listedPackage
		if err := decoder.Decode(&p); err != nil {
			r.problem = "the packages of the workspace could not be listed"
			return r
		}
		dir, ok := strings.CutPrefix(p.ImportPath, cfg.ModulePrefix)
		if !ok {
			continue
		}
		inner := func(paths []string) []string {
			dirs := []string{}
			for _, imported := range paths {
				if d, ok := strings.CutPrefix(imported, cfg.ModulePrefix); ok && d != dir && !contains(dirs, d) {
					dirs = append(dirs, d)
				}
			}
			return dirs
		}
		r.imports[dir] = inner(p.Imports)
		r.tests[dir] = inner(append(p.TestImports, p.XTestImports...))
	}
	if len(r.imports) == 0 {
		r.problem = "the packages of the workspace could not be listed"
		return r
	}
	r.addGenerated(readGenerated(r.src))
	return r
}

// changeBase returns the commit the change of head is judged from: base
// when head holds it, and otherwise their merge base, the commit the branch
// forked from. What base gained after the fork is no change of the branch:
// the head under test does not hold it, so no job of the matrix runs it. A
// two-point diff would list each such file, reversed, and keep the jobs it
// reaches for nothing. The merge base is said on stderr; a pair with none
// is an error.
func changeBase(g *git, base, head string, stderr io.Writer) (string, error) {
	if g.isAncestor(base, head) {
		return base, nil
	}
	fork, err := g.mergeBase(base, head)
	if err != nil {
		return "", err
	}
	_, _ = fmt.Fprintf(stderr, "testimpact: head %s does not hold base %s: comparing with their merge base %s, the change of the branch alone\n", head, base, fork)
	return fork, nil
}

// addGenerated gives the generated packages the listed ones import, which
// are not there when the matrix is made, the imports their sources say
// (gen.go), and so on through what those import. One no rule answers for
// stays out of imports: a module that builds with it keeps its job.
func (r *reach) addGenerated(gen generated) {
	var queue []string
	for _, lists := range []map[string][]string{r.imports, r.tests} {
		for _, imported := range lists {
			queue = append(queue, imported...)
		}
	}
	for ; len(queue) > 0; queue = queue[1:] {
		dir := queue[0]
		if _, listed := r.imports[dir]; listed {
			continue
		}
		imports, ok := gen.importsOf(dir)
		if !ok {
			continue
		}
		r.imports[dir] = imports
		queue = append(queue, imports...)
	}
}

// moduleOf returns the workspace module a directory belongs to: the
// longest of the modules' directories it is or lies under.
func (r *reach) moduleOf(dir string) string {
	best := ""
	for _, module := range r.modules {
		if (dir == module || strings.HasPrefix(dir, module+"/")) && len(module) > len(best) {
			best = module
		}
	}
	return best
}

// unreached says whether the change reaches none of the code of the
// module at dir (points 1 to 3 above): the number of packages it builds
// with when so, and otherwise why its job stays.
//
// Without a map at hand yet (strict unset) an import that is not there is
// let through: the answer then only says whether the module's map and
// plan are worth fetching and making.
func (r *reach) unreached(dir string, strict bool) (packages int, stays string) {
	if r.problem != "" {
		return 0, r.problem
	}
	if r.src.New(dir+"/go.mod") == nil || r.moduleOf(dir) != dir {
		return 0, "it is no Go module of the workspace"
	}
	// What the project file adds to the inputs of its targets.
	var named []string
	if data := r.src.New(dir + "/" + r.cfg.Nx.ProjectFile); data != nil {
		var project struct {
			Targets              map[string]map[string]json.RawMessage `json:"targets"`
			ImplicitDependencies []string                              `json:"implicitDependencies"`
		}
		if err := json.Unmarshal(data, &project); err != nil {
			return 0, "its project file does not parse"
		}
		for _, on := range project.ImplicitDependencies {
			// An entry "!x" removes the dependency on x in Nx and adds
			// none; an import of x's packages is judged below all the same.
			if !slices.Contains(r.cfg.Nx.ImplicitDependencies, on) && !strings.HasPrefix(on, "!") {
				return 0, "its project file names a project it depends on beyond the code it imports: " + on
			}
		}
		for name, target := range project.Targets {
			for key := range target {
				if key != "inputs" {
					return 0, "its project file sets the " + key + " of the target " + name + ": how that target runs is not judged"
				}
			}
			var inputs []any
			if err := json.Unmarshal(target["inputs"], &inputs); err != nil {
				return 0, "its project file does not parse"
			}
			for _, input := range inputs {
				start, ok := r.inputStart(input)
				if !ok {
					return 0, fmt.Sprintf("its project file gives the target %s an input of a kind that is not judged: %v", name, input)
				}
				if start != "" {
					named = append(named, start)
				}
			}
		}
	}
	// The packages the module builds with: its own, and what they import.
	built := map[string]bool{}
	var walk func(pkg string)
	walk = func(pkg string) {
		if built[pkg] {
			return
		}
		built[pkg] = true
		for _, imported := range r.imports[pkg] {
			walk(imported)
		}
	}
	for pkg := range r.imports {
		if r.moduleOf(pkg) == dir {
			walk(pkg)
			for _, imported := range r.tests[pkg] {
				walk(imported)
			}
		}
	}
	if len(built) == 0 {
		return 0, "no package of it was listed"
	}
	// What the map says the module was built with when recorded: the
	// generated packages are in it, with what they import.
	recorded := map[string]bool{}
	if r.maps != "" {
		if m, _ := readMap(filepath.Join(r.maps, testimpact.Slug(dir)+".json.gz")); m != nil && m.Module == dir {
			for pkg := range m.Packages {
				recorded[pkg] = true
			}
		}
	}
	for pkg := range built {
		if _, listed := r.imports[pkg]; strict && !listed && !recorded[pkg] {
			return 0, "it imports " + pkg + ", which is not there when the matrix is made, no rule of generated code answers for (gen.go), and not in the module's map: what that package imports is not known"
		}
	}
	for pkg := range recorded {
		built[pkg] = true
	}
	if r.build != nil {
		switch {
		case r.build.Problem != "":
			return 0, "a go.mod or go.sum changed: " + r.build.Problem
		case len(r.build.Moved) > 0:
			return 0, "a go.mod or go.sum changed, and the version of " + r.build.Moved[0].Path + " moved"
		}
	}
	for _, c := range r.changes {
		if c.Path == dir || strings.HasPrefix(c.Path, dir+"/") {
			return 0, c.Path + " changed, a file of the module"
		}
		if why := r.jobInput(c.Path); why != "" && !isModuleFile(c.Path) {
			return 0, c.Path + " changed: " + why
		}
		if why := r.cfg.ProjectOf(c.Path, dir); why != "" {
			return 0, c.Path + " changed: " + why
		}
		if gen := r.generatedBy(c.Path); gen != "" && built[gen] {
			return 0, c.Path + " changed: the typed queries of " + gen + ", which the module builds with, are generated from it"
		}
		for _, start := range named {
			if strings.HasPrefix(c.Path, start) {
				return 0, c.Path + " changed, an input its project file names"
			}
		}
		for in := path.Dir(c.Path); in != "." && in != "/"; in = path.Dir(in) {
			if built[in] {
				return 0, c.Path + " changed, in the package " + in + " that the module builds with"
			}
		}
	}
	return len(built), ""
}

// isModuleFile reports whether file is a go.mod or go.sum: judged by the
// versions they resolve to, not as a file.
func isModuleFile(file string) bool {
	base := path.Base(file)
	return base == "go.mod" || base == "go.sum"
}

// moduleJob says why the job of a Go module's project has nothing to do
// (left), or why it stays, for the log.
func (r *reach) moduleJob(dir, plans, mode string) (left, stays string) {
	packages, stays := r.unreached(dir, true)
	if stays != "" {
		return "", stays
	}
	p, _, err := readPlan(filepath.Join(plans, testimpact.Slug(dir)+".plan.json"))
	switch {
	case err != nil:
		return "", "no plan of its tests was made"
	case p.Module != dir:
		return "", "the plan is of another module"
	case p.Tests == 0 && len(p.Picks) == 0:
		return fmt.Sprintf("the change reaches none of its code: no file of %s, and none of the %d packages it builds with; it has no tests", dir, packages), ""
	case p.MapCommit == "":
		return "", "its tests have no map: " + strings.Join(p.Full, "; ")
	case p.Action(mode) != testimpact.ActionNone || len(p.Picks) != 0:
		return "", fmt.Sprintf("the plan of its tests is %s, %d picked of %d", p.Mode, len(p.Picks), p.Tests)
	}
	return fmt.Sprintf("the change reaches none of its code: no file of %s, none of the %d packages it builds with, and none of its %d tests", dir, packages, p.Tests), ""
}
