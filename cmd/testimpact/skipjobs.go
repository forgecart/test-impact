// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strconv"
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
// base commit to the head, reaches none of its code:
//
//  1. no file of the module changed;
//  2. no file changed in or under a package the module's packages import,
//     test files' imports among them, directly or through others, nor one
//     such a package is generated from (generatedBy, protoReach);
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
// sqlc or without queriesPackage. The generated package is not in the tree
// when the matrix is made: a change to its queries is a change to it, for
// every module that builds with it.
func (r *reach) generatedBy(file string) string {
	sqlc := r.cfg.Generated.Sqlc
	if sqlc == nil || sqlc.QueriesPackage.From == "" {
		return ""
	}
	if at := strings.Index(file, sqlc.QueriesPackage.From); at >= 0 {
		return file[:at] + sqlc.QueriesPackage.To
	}
	return ""
}

// protoReach says why the job of the module at dir, which builds with the
// packages built, stays when file changed: a proto file code is generated
// from (testimpact.ProtoSource), or a file beside such files. It returns ""
// for any other file, and for a proto file that reaches none of the module's
// code.
//
// Why no job is missed. A Go job generates the code before it lints, builds
// and tests, so a proto file reaches it through the Go code made from it,
// and through nothing else (a test that reads the proto file itself when it
// runs is in the map, and its plan picks it). A change to a file changes the
// code of three kinds of packages, and a module that holds or builds with
// any of them keeps its job:
//
//   - the package its go_package names, and the service package under it,
//     which imports it. The go_package is read at the base and at the head,
//     so a file that came, went or moved counts at both ends. The module the
//     package lies in builds it whether or not anything imports it;
//   - a package made from every proto file (generated.proto.importsEvery);
//   - the packages of the proto files that import it, directly or through
//     others: a type that became another kind of type, or a file that is
//     imported publicly, changes their code too. Every import of a proto
//     file is one of its package (gen.go), so a module that builds with one
//     of them builds with the package of the changed file as well, and is
//     kept for that. An import the change took away needs no rule of its
//     own: the file, or the Go file, that held it changed too, and lies on
//     the way from the module to the package it no longer reaches.
//
// Whatever could leave one of them out of sight keeps the job: a version of
// the file that cannot be read or names no package of the workspace, any
// other proto file that cannot be read for certain (generated.problem), and
// a package the module builds with that is neither there nor made by a rule
// of gen.go, which may come from this very file. So does a file whose code
// nothing in the workspace builds with: were every job left out, none would
// show that the code can still be generated. And a file beside the proto
// files that is neither one nor Go code keeps every job: it may be the
// generator's own, a buf.yaml say.
func (r *reach) protoReach(file, dir string, built map[string]bool) string {
	root := r.cfg.Generated.Proto.Root
	if !r.cfg.ProtoSource(file) {
		if root == "" || !strings.HasPrefix(file, root+"/") || strings.HasSuffix(file, ".go") || slices.Contains(strings.Split(path.Dir(file), "/"), "testdata") {
			return ""
		}
		return "it lies beside the proto files code is generated from, and the generator may read it"
	}
	if r.gen.problem != "" {
		return "code is generated from it, and which cannot be told: " + r.gen.problem
	}
	made := slices.Clone(r.cfg.Generated.Proto.ImportsEvery)
	for at, body := range [][]byte{r.src.Old(file), r.src.New(file)} {
		if body == nil {
			continue
		}
		pkg, _, why := protoCode(r.cfg, body)
		if why == "" && pkg == "" {
			why = "names no package of the workspace"
		}
		if why == "" && at == 1 && root != "" && r.gen.protoPackage[file] != pkg {
			why = "was not among the proto files listed"
		}
		if why != "" {
			return "code is generated from it, and which cannot be told: " + file + " " + why
		}
		made = append(made, pkg)
	}
	used := false
	for _, pkg := range made {
		module := r.moduleOf(pkg)
		if built[pkg] || module == dir {
			return "the code of " + pkg + ", which the module builds with, is generated from it"
		}
		_, reached := r.imports[pkg]
		used = used || reached || module != ""
	}
	if !used {
		return "nothing in the workspace builds with the code generated from it, so no other job would show that it can still be generated"
	}
	for _, pkg := range slices.Sorted(maps.Keys(built)) {
		if _, listed := r.imports[pkg]; listed {
			continue
		}
		if _, answered := r.gen.importsOf(pkg); !answered {
			return "the module builds with " + pkg + ", which is not there when the matrix is made and may be generated from it: no rule of generated code answers for that package (gen.go)"
		}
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
	// gen is what the generated packages are made of.
	gen generated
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
	// IgnoredGoFiles are its Go files a build constraint leaves out.
	IgnoredGoFiles []string
}

// newReach reads the change between base and head and the packages of the
// workspace as the working tree has them.
func newReach(cfg *testimpact.Config, g *git, root, base, head, maps string) *reach {
	r := &reach{cfg: cfg, git: g, src: &trees{git: g, root: root, base: base, head: head, cfg: cfg}, maps: maps, imports: map[string][]string{}, tests: map[string][]string{}}
	var err error
	if r.changes, err = g.changes(base, head); err != nil {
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
	out, err := g.programs.output(g.ctx, root, false, "env", "GOFLAGS=", "go", "list", "-e", "-json=ImportPath,Imports,TestImports,XTestImports,IgnoredGoFiles", "work")
	if err != nil {
		r.problem = "the packages of the workspace could not be listed"
		return r
	}
	var constrained []string
	decoder := json.NewDecoder(bytes.NewReader(out))
	for decoder.More() {
		var p listedPackage
		if err := decoder.Decode(&p); err != nil {
			r.problem = "the packages of the workspace could not be listed"
			return r
		}
		dir, ok := cfg.PackageDir(p.ImportPath)
		if !ok {
			continue
		}
		r.imports[dir] = r.inner(nil, dir, p.Imports)
		r.tests[dir] = r.inner(nil, dir, append(p.TestImports, p.XTestImports...))
		for _, file := range p.IgnoredGoFiles {
			constrained = append(constrained, dir+"/"+file)
		}
	}
	if len(r.imports) == 0 {
		r.problem = "the packages of the workspace could not be listed"
		return r
	}
	r.addConstrained(constrained)
	r.gen = readGenerated(r.src)
	r.addGenerated()
	return r
}

// inner adds the packages of the workspace among the import paths of the
// package in dir to dirs, each once.
func (r *reach) inner(dirs []string, dir string, paths []string) []string {
	if dirs == nil {
		dirs = []string{}
	}
	for _, imported := range paths {
		if d, ok := r.cfg.PackageDir(imported); ok && d != dir && !contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// addConstrained adds what the Go files import that a build constraint
// leaves out of the listing, files among them and every file of a directory
// go list names no package of: it answers for this system and without tags,
// while a job may lint, build or test with others.
func (r *reach) addConstrained(files []string) {
	every, ok := r.src.List()
	if !ok {
		r.problem = "the files of the workspace could not be listed"
		return
	}
	// used says of each directory with a go.mod whether go.work uses it: a
	// module it does not use is no part of the workspace.
	used := map[string]bool{}
	for _, file := range every {
		if dir := path.Dir(file); path.Base(file) == "go.mod" {
			used[dir] = slices.Contains(r.modules, dir)
		}
	}
	inWorkspace := func(dir string) bool {
		for ; ; dir = path.Dir(dir) {
			if in, module := used[dir]; module || dir == "." {
				return in
			}
		}
	}
	for _, file := range every {
		dir := path.Dir(file)
		if _, listed := r.imports[dir]; listed || !strings.HasSuffix(file, ".go") || !inWorkspace(dir) {
			continue
		}
		if !slices.ContainsFunc(strings.Split(file, "/"), func(part string) bool {
			return part == "testdata" || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_")
		}) {
			files = append(files, file)
		}
	}
	for _, file := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), "", r.src.New(file), parser.ImportsOnly)
		if err != nil {
			r.problem = "what " + file + " imports, which a build constraint leaves out of the listing, could not be read"
			return
		}
		var paths []string
		for _, spec := range parsed.Imports {
			if imported, err := strconv.Unquote(spec.Path.Value); err == nil {
				paths = append(paths, imported)
			}
		}
		dir := path.Dir(file)
		if strings.HasSuffix(file, "_test.go") {
			r.tests[dir] = r.inner(r.tests[dir], dir, paths)
			paths = nil
		}
		r.imports[dir] = r.inner(r.imports[dir], dir, paths)
	}
}

// addGenerated gives the generated packages the listed ones import, which
// are not there when the matrix is made, the imports their sources say
// (gen.go), and so on through what those import. A listed package some of
// whose files are generated has theirs beside its own. One no rule answers
// for stays out of imports: a module that builds with it keeps its job.
func (r *reach) addGenerated() {
	queue := slices.Collect(maps.Keys(r.imports))
	for _, lists := range []map[string][]string{r.imports, r.tests} {
		for _, imported := range lists {
			queue = append(queue, imported...)
		}
	}
	asked := map[string]bool{}
	for ; len(queue) > 0; queue = queue[1:] {
		dir := queue[0]
		if asked[dir] {
			continue
		}
		asked[dir] = true
		imports, ok := r.gen.importsOf(dir)
		if !ok {
			continue
		}
		known := slices.Clone(r.imports[dir])
		for _, imported := range imports {
			if !contains(known, imported) {
				known = append(known, imported)
			}
		}
		r.imports[dir] = known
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
		if why := r.protoReach(c.Path, dir, built); why != "" {
			return 0, c.Path + " changed: " + why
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
