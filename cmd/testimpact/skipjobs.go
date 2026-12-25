// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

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
//  2. no Go file changed of a package that the module's packages import, test
//     files' imports among them, or that the programs of its tool lines build
//     with, directly or through others, but for a test file, which its own
//     package's test binary alone holds, and no other file in or under such a
//     package (goFileSeen says when a Go file counts as one of those), nor a
//     file such a package is generated from (generatedBy, protoReach);
//  3. no file changed that every Go job reads (jobInputs, and the files
//     that run every test, testimpact.FullRun), no project file of a
//     directory the module lies under (testimpact.ProjectOf; the module's
//     own and those inside it are files of the module) but in what leaves
//     how its targets run as it was (testimpact.SameRuns), and a changed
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
// in the module's map, and, when a proto file changed, a package that may
// hold code generated from it without a rule saying so (madeElsewhere).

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
// for any other file, and for a proto file none of whose code, as far as a
// rule of gen.go says, reaches the module (madeElsewhere asks for the rest).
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
// Whatever could leave one of them out of sight keeps every job: a version
// of the file that cannot be read or names no package of the workspace, and
// a config or another proto file that leaves unknown which files import it
// (generated.problem). So does a file whose code no job of the matrix builds
// with, its module without a job of its own, say: a file that breaks the
// generation breaks every job, and were all of them left out, none would
// show it. And a file beside the proto files keeps every job where it may be
// the generator's own: a buf.yaml say, a go.mod that pins its plugins, or the
// Go file that runs it (runsGenerator), but no other Go file.
func (r *reach) protoReach(file, dir string) string {
	if !r.cfg.ProtoSource(file) {
		switch {
		case !strings.HasPrefix(file, r.cfg.Generated.Proto.Root+"/") || slices.Contains(strings.Split(path.Dir(file), "/"), "testdata"):
			return ""
		case !strings.HasSuffix(file, ".go"):
			return "it lies beside the proto files code is generated from, and the generator may read it"
		case r.runsGenerator(file):
			return "it lies beside the proto files code is generated from, and may run the generator: it has a //go:generate line, is of package main or does not parse"
		}
		return ""
	}
	if r.gen.problem != "" {
		return "code is generated from it, and which cannot be told: " + r.gen.problem
	}
	made := slices.Clone(r.cfg.Generated.Proto.ImportsEvery)
	for _, body := range [][]byte{r.src.Old(file), r.src.New(file)} {
		if body == nil {
			continue
		}
		pkg, _, why := protoCode(r.cfg, body)
		if why == "" && pkg == "" {
			why = "names no package of the workspace"
		}
		if why != "" {
			return "code is generated from it, and which cannot be told: " + file + " " + why
		}
		made = append(made, pkg)
	}
	if pkg := r.firstBuilt(dir, made); pkg != "" {
		return "the code of " + pkg + ", which the module builds with, is generated from it"
	}
	if !slices.ContainsFunc(r.jobs, func(job string) bool { return r.firstBuilt(job, made) != "" }) {
		return "no job of the matrix builds with the code generated from it, so none would show that it can still be generated"
	}
	return ""
}

// firstBuilt returns the first of the packages made that the module at dir
// holds or builds with, "" for none.
func (r *reach) firstBuilt(dir string, made []string) string {
	built := r.builds(dir).built
	for _, pkg := range made {
		if built[pkg] || r.moduleOf(pkg) == dir {
			return pkg
		}
	}
	return ""
}

// runsGenerator reports whether a Go file beside the proto files may be what
// runs the generator, before the change or after it: one with a //go:generate
// line, a program, or one that does not parse. Any other Go file is code, of
// the package it lies in.
func (r *reach) runsGenerator(file string) bool {
	for _, body := range [][]byte{r.src.Old(file), r.src.New(file)} {
		if body == nil {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), "", body, parser.PackageClauseOnly)
		if err != nil || parsed.Name.Name == "main" || generates(body) {
			return true
		}
	}
	return false
}

// generates reports whether a Go file has a //go:generate line, as the go
// command reads it: at the start of a line, whatever stands around it.
func generates(body []byte) bool {
	for line := range bytes.Lines(body) {
		if bytes.HasPrefix(line, []byte("//go:generate")) {
			return true
		}
	}
	return false
}

// madeElsewhere says why the job of the module at dir stays when a proto
// file changed and no rule of gen.go says that the module builds with its
// code: it builds with a package that may hold some all the same. "" where
// every package is known. A generator may write more than the packages of
// the files' go_package: those of a further plugin, or the same code in
// another directory (buf's managed mode). Such code lies alone in its
// package or beside hand-written files, and the tree holds none of it.
//
// A package a rule answers for is known. One the tree asks for and does not
// hold is not. Any other is known where the maps show it hand-written
// (handWritten), unless the config says that generated code lies there
// (generated.dirs). And of a module without a map nothing names a generated
// package of its own that no package imports. Before the maps are at hand
// (strict unset) the job is only a candidate, and nothing is asked that a map
// may answer.
func (r *reach) madeElsewhere(dir string, strict bool) string {
	if _, mapped := r.recorded[dir]; strict && !mapped {
		return "no map of the module is at hand, which would name the generated packages it holds"
	}
	builds := r.builds(dir)
	for _, pkg := range slices.Sorted(maps.Keys(builds.built)) {
		if _, answered := r.gen.importsOf(pkg); answered {
			continue
		}
		switch {
		case builds.tree[pkg] && !r.there(pkg):
			return "the module builds with " + pkg + ", which is not there when the matrix is made and may be generated from it: no rule of generated code answers for that package (gen.go)"
		case r.cfg.GeneratedDir(pkg):
			return "the module builds with " + pkg + ", which may be generated from it: the config's generated.dirs names its directory, and no rule of generated code answers for it (gen.go)"
		case strict && !r.handWritten(pkg, dir):
			return "the module builds with " + pkg + ", some of whose code may be generated from it: the modules' maps do not show that the repository held all of it"
		}
	}
	return ""
}

// recording is what the map of a module says of the packages the module was
// built with when it was recorded, with the generated code in place. Each is
// named by its directory.
type recording struct {
	// packages are those packages.
	packages map[string]bool
	// linked are the ones a test binary links, shown the ones of which the
	// map holds every function, executed or not (shownBy).
	linked, shown map[string]bool
	// held is what the repository held at the map's commit: its files, and
	// the directories of its Go files. generated are the directories of the
	// functions of the map whose file it did not hold.
	held, generated map[string]bool
}

// handWritten reports whether the maps show that the repository held all the
// code of pkg, a package the module at dir builds with: one of them shows its
// functions, and in none one lies in a file the repository did not hold. A
// package of the module itself that no test binary links is let pass, for no
// map can show its code: generated code in it is for the config to name
// (generated.dirs, generated.proto.importsEvery).
func (r *reach) handWritten(pkg, dir string) bool {
	linked, shown := false, false
	for _, was := range r.recorded {
		if was.generated[pkg] {
			return false
		}
		linked = linked || was.linked[pkg]
		shown = shown || was.shown[pkg] && was.held[pkg]
	}
	return shown || !linked && r.moduleOf(pkg) == dir && r.recorded[dir].held[pkg]
}

// shownBy returns the packages of which the map m holds every function, by
// directory: those a test binary linked as it ran for the recording, the ones
// without functions among them. generated are the packages with a function in
// a file the repository did not hold; changed those with a Go file that
// changed since the last recording of every test, nil where that is not known.
//
// After a recording of every test (Map.FullCommit) they are what the binaries
// link that have a test in the map. The recording after a landing runs the
// tests the landing reaches, and no other binary. What the map says of the
// links is of its commit all the same: it names a package that a binary came
// to link in code no test executes, and not the code generated into it. That
// the map holds a function of such a package shows nothing either, for it
// takes in the functions of every file that changed (carry). So a map of a
// part shows a package where
//
//   - its own test binary ran, or a test executed a function of it;
//   - a package imports it that is itself shown, did not change since the last
//     recording of every test and is not generated: whichever binary showed
//     the one linked the other. This answers for a package without functions,
//     of constants say, of which no map holds anything.
//
// Where it is not known what changed, the first alone answers.
func (r *reach) shownBy(m *testimpact.Map, generated, changed map[string]bool) map[string]bool {
	// ran are the packages whose test binary ran. A test whose binary did not
	// build, say, failed and executed nothing.
	shown, ran := map[string]bool{}, map[string]bool{}
	executed := make([]bool, len(m.Funcs))
	for _, t := range m.Tests {
		if t.Passed || len(t.Executed) > 0 {
			shown[t.Package], ran[t.Package] = true, true
		}
		for _, at := range t.Executed {
			executed[at] = true
		}
	}
	if m.FullCommit == m.Commit {
		for tested := range ran {
			for _, at := range m.Linked[tested] {
				if pkg, ok := r.cfg.PackageDir(m.Paths[at]); ok {
					shown[pkg] = true
				}
			}
		}
		return shown
	}
	for at, key := range m.Funcs {
		if file, _, _ := strings.Cut(key, "#"); executed[at] {
			shown[path.Dir(file)] = true
		}
	}
	if changed == nil {
		return shown
	}
	for next := slices.Collect(maps.Keys(shown)); len(next) > 0; next = next[1:] {
		pkg := next[0]
		if changed[pkg] || generated[pkg] {
			continue
		}
		for _, imported := range m.Packages[pkg].Imports {
			// The map counts what the tests of a package import among its
			// imports, and only its own binary links those.
			if !shown[imported] && (ran[pkg] || contains(r.imports[pkg], imported)) {
				shown[imported] = true
				next = append(next, imported)
			}
		}
	}
	return shown
}

// changedSince returns the directories of the Go files that differ between
// two commits; nil where git does not say, for the clone may not hold the
// older one.
func (r *reach) changedSince(old, commit string) map[string]bool {
	if !isCommitID(old) {
		return nil
	}
	changes, err := r.git.changes(old, commit)
	if err != nil {
		return nil
	}
	changed := map[string]bool{}
	for _, c := range changes {
		if strings.HasSuffix(c.Path, ".go") {
			changed[path.Dir(c.Path)] = true
		}
	}
	return changed
}

// readRecordings reads what the modules' maps, in the directory dir, say of
// the packages.
func (r *reach) readRecordings(dir string) {
	r.recorded = map[string]recording{}
	// The maps of one recording are of one commit, whose files are asked
	// for once. Where git does not list them, no package is shown to be
	// hand-written. since holds what changed up to that commit, asked for
	// once for each commit that every test was last recorded at.
	at, since := map[string]map[string]bool{}, map[string]map[string]bool{}
	for _, module := range r.modules {
		m, _ := readMap(filepath.Join(dir, testimpact.Slug(module)+".json.gz"))
		if m == nil || m.Module != module {
			continue
		}
		held, asked := at[m.Commit]
		if !asked {
			held = map[string]bool{}
			out, _ := r.git.output("ls-tree", "-r", "--name-only", "-z", m.Commit)
			for _, file := range splitZero(out) {
				held[file] = true
				if strings.HasSuffix(file, ".go") {
					held[path.Dir(file)] = true
				}
			}
			at[m.Commit] = held
		}
		was := recording{packages: map[string]bool{}, linked: map[string]bool{}, held: held, generated: map[string]bool{}}
		for _, key := range m.Funcs {
			if file, _, _ := strings.Cut(key, "#"); !held[file] {
				was.generated[path.Dir(file)] = true
			}
		}
		for _, importPath := range m.Paths {
			if pkg, ok := r.cfg.PackageDir(importPath); ok {
				was.linked[pkg] = true
			}
		}
		span := m.FullCommit + " " + m.Commit
		if _, asked := since[span]; !asked && m.FullCommit != m.Commit {
			since[span] = r.changedSince(m.FullCommit, m.Commit)
		}
		was.shown = r.shownBy(m, was.generated, since[span])
		for pkg := range m.Packages {
			// A map names the external test package of a package of its
			// module "<directory>_test". Nothing builds with that one, and
			// what it imports is read with the package's tests. Generated
			// code in a directory of such a name has functions, and the
			// map holds none of a test file.
			if tested, test := strings.CutSuffix(pkg, "_test"); test && r.moduleOf(tested) == module && held[tested] && !was.generated[pkg] {
				continue
			}
			was.packages[pkg] = true
		}
		r.recorded[module] = was
	}
}

// jobInput says why file is one every Go job reads (the config's
// nx.jobInputs, or a rule of every test that no other run of the change
// answers for: Config.Spared), or "".
func (r *reach) jobInput(file string) string {
	for _, rule := range r.cfg.Nx.JobInputs {
		if testimpact.Matches(rule.Pattern, file) {
			return rule.Why
		}
	}
	if rule, ok := r.cfg.FullRule(file); ok && !r.cfg.Spared(r.src.proven, file) {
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
	// used says of each directory with a go.mod whether go.work uses it: a
	// module it does not use is no part of the workspace. stranger is a file
	// that takes in a module whose imports are not read, "" where none does, and
	// tools the packages of the workspace that the tool lines of a go.mod name,
	// by that file (readModFiles).
	used     map[string]bool
	stranger string
	tools    map[string][]string
	// missing are the packages the listed ones import that go list does not
	// name and no rule answers for (there).
	missing map[string]bool
	// testFiles are the test files go list names, of the packages whose code
	// the go command can load.
	testFiles map[string]bool
	// embeds is what the code of a directory's package embeds (embedsOf), links
	// the symbolic links of the tree, by their paths and by the last name of
	// what each leads to (linkTo), generator a Go file that runs a generator
	// (generatorLine), tooled what the programs of the tool lines build with
	// (toolBuilds), and requirer a module of another repository that may import
	// a package of the workspace (requiredBack): each once asked for.
	embeds    map[string]embeds
	links     map[string]string
	generator func() string
	tooled    func() map[string]string
	requirer  func() string
	// moved says of a changed Go file whether it imports other packages of
	// other modules than before, once asked for (tidyReads).
	moved map[string]bool
	// recorded is what the map of each module says of the time it was
	// recorded, by the module's directory; none before the maps are at
	// hand.
	recorded map[string]recording
	// modules are the directories of the workspace's modules, jobs those of
	// the jobs of the matrix that this judges, and with what each module
	// builds with, once asked for (builds).
	modules, jobs []string
	with          map[string]buildsWith
	// problem says why nothing can be told: every job stays.
	problem string
}

// listedPackage is a package as go list prints it.
type listedPackage struct {
	ImportPath   string
	Imports      []string
	TestImports  []string
	XTestImports []string
	// GoFiles and CgoFiles are the Go files its code is built from,
	// IgnoredGoFiles those a build constraint leaves out, test files among
	// them.
	GoFiles, CgoFiles, IgnoredGoFiles []string
	// TestGoFiles are its test files, XTestGoFiles those of its external test
	// package. Error says why the go command cannot load it; nil where it can.
	TestGoFiles  []string
	XTestGoFiles []string
	Error        *struct{ Err string }
}

// codeLoads reports whether the go command loads code of the package, and has so
// held its test files against it. Where a build constraint leaves out all of the
// code it has not, and a job may build with that code all the same, for another
// system or with a tag.
func (p listedPackage) codeLoads() bool {
	return p.Error == nil && len(p.GoFiles)+len(p.CgoFiles) > 0
}

// newReach reads the change of the branch, from base (changeBase) to head, the
// packages of the workspace as the working tree has them, and the modules' maps
// in the directory maps, "" before they are at hand. jobs are the directories of
// the jobs to judge.
func newReach(cfg *testimpact.Config, g *git, root, base, head, maps string, jobs []string, stderr io.Writer) *reach {
	r := &reach{cfg: cfg, git: g, src: &trees{git: g, root: root, base: base, head: head, cfg: cfg}, imports: map[string][]string{}, tests: map[string][]string{}, missing: map[string]bool{}, testFiles: map[string]bool{}, embeds: map[string]embeds{}, moved: map[string]bool{}, jobs: jobs, with: map[string]buildsWith{}}
	r.generator, r.tooled, r.requirer = sync.OnceValue(r.generatorLine), sync.OnceValue(r.toolBuilds), sync.OnceValue(r.requiredBack)
	from, err := changeBase(g, base, head, stderr)
	if err != nil {
		r.problem = "head does not hold base, and git names no commit that both hold: what the branch changed cannot be told"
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
	out, err := g.programs.output(g.ctx, root, false, "env", "GOFLAGS=", "go", "list", "-e", "-json=ImportPath,Imports,TestImports,XTestImports,GoFiles,CgoFiles,IgnoredGoFiles,TestGoFiles,XTestGoFiles,Error", "work")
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
		for _, file := range append(p.TestGoFiles, p.XTestGoFiles...) {
			r.testFiles[dir+"/"+file] = p.codeLoads()
		}
	}
	if len(r.imports) == 0 {
		r.problem = "the packages of the workspace could not be listed"
		return r
	}
	r.gen = readGenerated(r.src)
	r.addConstrained(constrained)
	r.addGenerated()
	if maps != "" {
		r.readRecordings(maps)
	}
	return r
}

// changeBase returns the commit the change of head is judged from: base
// when head holds it, and otherwise their merge base, the commit the branch
// forked from. What base gained after the fork is no change of the branch:
// the head under test does not hold it, so no job of the matrix runs it. A
// two-point diff would list each such file, reversed, and keep the jobs it
// reaches for nothing. The merge base is said on stderr. A pair with none
// is an error, and so is a commit that the clone does not hold.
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
	r.readModFiles(every)
	// The code of a package that a listed one imports and go list does not
	// name is generated, or lies behind a build constraint. What such a file
	// imports counts, and does not make the package one that is there: the
	// file may be the generator of the rest.
	for _, lists := range []map[string][]string{r.imports, r.tests} {
		for _, imported := range lists {
			for _, dir := range imported {
				_, listed := r.imports[dir]
				_, answered := r.gen.importsOf(dir)
				r.missing[dir] = !listed && !answered
			}
		}
	}
	// hidden are the Go files of the directories a pattern of the go command
	// passes over, by directory: a package all the same for one that names it in
	// an import, and for a tool line. What such a package imports is read once
	// one does.
	hidden := map[string][]string{}
	for _, file := range every {
		dir := path.Dir(file)
		if _, listed := r.imports[dir]; listed || !strings.HasSuffix(file, ".go") || !r.used[r.goModOf(dir)] {
			continue
		}
		if !slices.ContainsFunc(strings.Split(file, "/"), func(part string) bool {
			return part == "testdata" || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_")
		}) {
			files = append(files, file)
		} else {
			hidden[dir] = append(hidden[dir], file)
		}
	}
	named := func() (files []string) {
		for _, lists := range []map[string][]string{r.imports, r.tests, r.tools} {
			for _, imported := range lists {
				for _, dir := range imported {
					files = append(files, hidden[dir]...)
					delete(hidden, dir)
				}
			}
		}
		return files
	}
	for files = append(files, named()...); len(files) > 0 && r.problem == ""; files = named() {
		r.addImports(files)
	}
}

// readModFiles reads what the go.mod and go.work files among every, the files of
// the tree, say of its modules: which ones go.work uses, which file takes in one
// whose imports are not read (stranger), and which programs the tool lines name.
//
// The imports that are read are those of the modules of go.work, each by the path
// that says its directory. A module that is taken in by another path, or that
// go.work does not use, may import any package, and nothing would show it. So
// stranger is a file that replaces another path by a directory, or that replaces or
// uses a directory which is no module of go.work.
//
// A job may have the go command read another file than the one it would find
// (-modfile, GOWORK), so every file that ends like one of them counts. Which
// modules of other repositories a go.mod takes in that go.work does not read, no
// graph says (requiredBack), and they may import a package of any module that it
// replaces by a directory. The go.mod of a module that go.work does not use, an
// example or a copy of another repository say, speaks for that module alone: it
// counts only with a tool line, for a job may run the tool.
//
// A file that does not parse is none the go command takes, but for the go.mod of a
// module of go.work: it may be written for a later go command than this program
// knows, and then nothing is told.
func (r *reach) readModFiles(every []string) {
	r.used, r.tools = map[string]bool{}, map[string][]string{}
	for _, file := range every {
		if dir := path.Dir(file); path.Base(file) == "go.mod" {
			r.used[dir] = slices.Contains(r.modules, dir)
		}
	}
	for _, file := range every {
		dir, replaces, strange, tools := path.Dir(file), []*modfile.Replace(nil), false, false
		used, module := r.used[r.goModOf(dir)]
		read := path.Base(file) == "go.mod" && r.used[dir] // go.work reads it
		switch path.Ext(file) {
		case ".mod":
			mod, err := modfile.Parse(file, r.src.New(file), nil)
			if err != nil {
				if read {
					r.problem = file + " does not parse"
				}
				continue
			}
			replaces, tools = mod.Replace, len(mod.Tool) > 0
			for _, tool := range mod.Tool {
				if program, ok := r.cfg.PackageDir(tool.Path); ok && used {
					r.tools[file] = append(r.tools[file], program)
				}
			}
		case ".work":
			work, err := modfile.ParseWork(file, r.src.New(file), nil)
			if err != nil {
				continue
			}
			replaces, read = work.Replace, true // and it requires no module
			for _, use := range work.Use {
				at := filepath.ToSlash(use.Path)
				strange = strange || path.IsAbs(at) || !r.used[path.Join(dir, at)]
			}
		}
		for _, replace := range replaces {
			at := r.replacedBy(dir, replace)
			strange = strange || at != "" && (!read || !r.used[at] || replace.Old.Path != r.cfg.ImportPath(at))
		}
		if strange && (dir == "." || used || !module || tools) {
			r.stranger = file
		}
	}
}

// anywhere stands for a directory that cannot be told.
const anywhere = ".."

// replacedBy returns the directory of the tree that a replace of a go.mod or
// go.work in dir takes for a module, "" for one that names a module's version. It
// is anywhere for an absolute path, one that leaves the tree and one over a
// symbolic link, which may lead to a module of the tree all the same: at none of
// these does the tree hold a go.mod.
func (r *reach) replacedBy(dir string, replace *modfile.Replace) string {
	to := filepath.ToSlash(replace.New.Path)
	if !modfile.IsDirectoryPath(to) {
		return ""
	}
	at := path.Join(dir, to)
	if _, held := r.used[at]; path.IsAbs(to) || !held {
		return anywhere
	}
	return at
}

// goModOf returns the directory of the module that the package of a directory is
// of: that of the nearest go.mod, in it or above it, "." where there is none.
func (r *reach) goModOf(dir string) string {
	for ; dir != "."; dir = path.Dir(dir) {
		if _, module := r.used[dir]; module {
			break
		}
	}
	return dir
}

// addImports adds what Go files import that go list did not read.
func (r *reach) addImports(files []string) {
	for _, file := range files {
		body := r.src.New(file)
		if body == nil {
			r.problem = "what " + file + " imports, which a build constraint leaves out of the listing, could not be read"
			return
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), "", body, parser.ImportsOnly)
		if err != nil {
			// A template, say. No job that takes the file passes, whatever
			// its imports are: the go command refuses the package.
			continue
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

// addGenerated gives the generated packages a rule answers for, which are
// not there when the matrix is made, the imports their sources say (gen.go):
// all of them, for the module a package lies in builds it whether or not
// anything imports it, and the service packages the listed ones import. A
// listed package some of whose files are generated has theirs beside its
// own. One no rule answers for stays out of imports: a module that builds
// with it keeps its job.
func (r *reach) addGenerated() {
	dirs := slices.Collect(maps.Keys(r.gen.imports))
	for _, lists := range []map[string][]string{r.imports, r.tests} {
		for _, imported := range lists {
			dirs = append(dirs, imported...)
		}
	}
	slices.Sort(dirs)
	for _, dir := range slices.Compact(dirs) {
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
	}
}

// there reports whether the tree says what a package imports: go list names
// it, a rule answers for it, or it lies whole behind a build constraint, or where
// no pattern looks, and no package go list names imports it.
func (r *reach) there(pkg string) bool {
	_, known := r.imports[pkg]
	return known && !r.missing[pkg]
}

// buildsWith are the packages a module builds with, by directory: tree its
// own, and what they and its tests import, directly or through others, as the
// tree says; built those and the ones it was built with when it was recorded,
// the generated packages with what they import among them, and what the programs
// build with that the tool lines of its go.mod name; imported what is not merely
// its own: a package that another one imports, or the map names.
type buildsWith struct {
	tree, built, imported map[string]bool
}

// builds returns what the module at dir builds with.
func (r *reach) builds(dir string) buildsWith {
	if with, ok := r.with[dir]; ok {
		return with
	}
	built, imported := map[string]bool{}, map[string]bool{}
	var walk func(pkgs []string)
	walk = func(pkgs []string) {
		for _, pkg := range pkgs {
			imported[pkg] = true
			if !built[pkg] {
				built[pkg] = true
				walk(r.imports[pkg])
			}
		}
	}
	for pkg := range r.imports {
		if r.moduleOf(pkg) == dir {
			built[pkg] = true
			walk(r.imports[pkg])
			walk(r.tests[pkg])
		}
	}
	tree := maps.Clone(built)
	walk(slices.Collect(maps.Keys(r.recorded[dir].packages)))
	maps.Copy(built, r.closure(r.tools[path.Join(dir, "go.mod")]))
	r.with[dir] = buildsWith{tree: tree, built: built, imported: imported}
	return r.with[dir]
}

// closure returns the packages and all that they import, directly or through
// others.
func (r *reach) closure(pkgs []string) map[string]bool {
	all := map[string]bool{}
	for next := slices.Clone(pkgs); len(next) > 0; next = next[1:] {
		if pkg := next[0]; !all[pkg] {
			all[pkg] = true
			next = append(next, r.imports[pkg]...)
		}
	}
	return all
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
// Without a map at hand yet (strict unset) what a map may answer is let
// through, such as an import that is not there: the answer then only says
// whether the module's map and plan are worth fetching and making.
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
	with := r.builds(dir)
	built := with.built
	if len(with.tree) == 0 {
		return 0, "no package of it was listed"
	}
	for pkg := range with.imported {
		if strict && !r.there(pkg) && !r.recorded[dir].packages[pkg] {
			return 0, "it imports " + pkg + ", which is not there when the matrix is made, no rule of generated code answers for (gen.go), and not in the module's map: what that package imports is not known"
		}
	}
	if r.build != nil {
		switch {
		case r.build.Problem != "":
			return 0, "a go.mod or go.sum changed: " + r.build.Problem
		case len(r.build.Moved) > 0:
			return 0, "a go.mod or go.sum changed, and the version of " + r.build.Moved[0].Path + " moved"
		}
	}
	source := "" // a proto file that changed
	for _, c := range r.changes {
		if c.Path == dir || strings.HasPrefix(c.Path, dir+"/") {
			return 0, c.Path + " changed, a file of the module"
		}
		// A go.mod or go.sum was judged by its versions (r.build), but for one
		// another run answers for: a job may still read it.
		if why := r.jobInput(c.Path); why != "" && (!isModuleFile(c.Path) || r.cfg.Spared(r.src.proven, c.Path)) {
			return 0, c.Path + " changed: " + why
		}
		if why := r.cfg.ProjectOf(c.Path, dir); why != "" && !testimpact.SameRuns(r.src.Old(c.Path), r.src.New(c.Path), r.src.New("nx.json")) {
			return 0, c.Path + " changed: " + why
		}
		if gen := r.generatedBy(c.Path); gen != "" && built[gen] {
			return 0, c.Path + " changed: the typed queries of " + gen + ", which the module builds with, are generated from it"
		}
		if why := r.protoReach(c.Path, dir); why != "" {
			return 0, c.Path + " changed: " + why
		}
		if r.cfg.ProtoSource(c.Path) {
			source = c.Path
		}
		for _, start := range named {
			if strings.HasPrefix(c.Path, start) {
				return 0, c.Path + " changed, an input its project file names"
			}
		}
		for in := path.Dir(c.Path); in != "." && in != "/"; in = path.Dir(in) {
			if !built[in] {
				continue
			}
			stays := c.Path + " changed, in the package " + in + " that the module builds with"
			if code := in == path.Dir(c.Path) && !strings.HasSuffix(c.Path, "_test.go"); code || !strings.HasSuffix(c.Path, ".go") {
				return 0, stays
			}
			if why := r.goFileSeen(c, in, dir); why != "" {
				return 0, stays + ": " + why
			}
		}
	}
	if source != "" {
		if why := r.madeElsewhere(dir, strict); why != "" {
			return 0, source + " changed: " + why
		}
	}
	return len(built), ""
}

// goFileSeen says why a changed Go file of another module may reach the module
// at dir, which builds with the package in, where the file is no code of that
// package: a test file beside it, or any Go file in a directory below. It is ""
// where the file does not reach the module.
//
// Why it does not, as a rule. The go command builds a package from the Go files
// of its own directory, and compiles a test file into the test binary of that
// directory and into no other: one of the package, its export_test.go too, and
// one of its external test package (package p_test). No package imports it. So
// the job of another module builds the same code with it and without it, and
// lints the same code: a lint type-checks the test files of the packages it runs
// on, the module's own, and takes of the packages those import what the compiler
// takes. It sees no test file of theirs, nor a fact an analyzer could have of
// one. And which of the module's tests run is the plan's to say, as before: the
// map names the tests that opened the file or listed its directory (moduleJob).
//
// Where it may, for more than its own package takes the file:
//
//   - it is a test file beside the package's code, and go list names it as none
//     of a package whose code loads. The go command reads the head of every test
//     file of a package it loads: the build constraint, the package clause and
//     the import lines. One it cannot read, or of another package, fails the
//     build of every package that imports that one; one with an import of a
//     package that is not there does not. With a file that a build constraint
//     leaves out a job may build all the same, and where all of the package's
//     code is behind one, nothing says that the file fits it (codeLoads). What
//     the file was before the change, its path and its package clause say;
//   - code that the tree does not hold is generated from it: the config says so
//     (Config.GeneratedFrom), or a Go file of the tree has a //go:generate line
//     (generatorLine);
//   - the package embeds it, or may: some of its code is not in the tree or does
//     not parse. What a test file embeds goes into its own test binary alone;
//   - a symbolic link leads to it or to a directory above it, which makes it a
//     file of another package too, or it is one itself, whose text says nothing;
//   - it is of a directory below, whose package a module may build with though no
//     import shows it (builtUnseen);
//   - it imports other packages than before, and go mod tidy of the module reads
//     that (tidyReads).
//
// A renamed file is two changes, one of each name (git.changes): where one of
// them is code of the package, that one keeps the job.
func (r *reach) goFileSeen(c testimpact.Change, in, dir string) string {
	if path.Dir(c.Path) == in {
		if c.Status != 'A' {
			_, err := parser.ParseFile(token.NewFileSet(), "", r.src.Old(c.Path), parser.PackageClauseOnly)
			if err != nil || !testimpact.PackageTestFile(c.Path) {
				return "it was no test file of a package"
			}
		}
		if c.Status != 'D' && !r.testFiles[c.Path] {
			return "go list names it as no test file of a package whose code loads"
		}
	}
	if r.cfg.GeneratedFrom(c.Path) {
		return "the config says that code is generated from it"
	}
	with := r.embedsOf(in)
	for _, pattern := range with.patterns {
		if testimpact.EmbedTakes(pattern, strings.TrimPrefix(c.Path, in+"/")) {
			return "the package embeds it (//go:embed " + pattern + ")"
		}
	}
	if with.unknown != "" {
		return "the package may embed it: " + with.unknown
	}
	if why := r.linkTo(c.Path, path.Dir(c.Path) != in); why != "" {
		return why
	}
	if why := r.tidyReads(c.Path, dir); why != "" {
		return why
	}
	if why := r.generator(); why != "" || path.Dir(c.Path) == in {
		return why
	}
	return r.builtUnseen(path.Dir(c.Path))
}

// builtUnseen says why a module may build with the package of a directory though
// no import that the tree or a map shows leads to it, "" where nothing says so:
//
//   - go.work does not use its module, and go list does not name the package. A
//     replace may take the module in, or a go.work or go.mod file that the job
//     has the go command read in place of the workspace's;
//   - such a file takes in a module whose imports are not read (readModFiles);
//   - a program that a tool line names builds with it, or may (toolBuilds). In a
//     workspace go tool runs the tools of all its modules, whichever it is called
//     from;
//   - a module of another repository may import it (requiredBack).
func (r *reach) builtUnseen(pkg string) string {
	if !r.used[r.goModOf(pkg)] {
		return "it is of a module that go.work does not use, and a replace may take that in"
	}
	if r.stranger != "" {
		return r.stranger + " takes in a module whose imports are not read, and which may import its package"
	}
	for _, at := range []string{pkg, anywhere} {
		if file := r.tooled()[at]; file != "" {
			return "a tool that " + file + " names may build with its package, and go tool may run it here"
		}
	}
	return r.requirer()
}

// toolBuilds returns the packages that the programs of the tool lines build with,
// the programs among them, by directory, each with a go.mod that names one. For a
// package whose imports the tree does not say (there), one of a module that go.work
// does not use or generated code, it has anywhere.
func (r *reach) toolBuilds() map[string]string {
	by := map[string]string{}
	for _, file := range slices.Sorted(maps.Keys(r.tools)) {
		for pkg := range r.closure(r.tools[file]) {
			if !r.there(pkg) {
				pkg = anywhere
			}
			by[pkg] = file
		}
	}
	return by
}

// requiredBack says which module of another repository requires one of the
// workspace, and so may import a package of it, "" where none does. In a workspace
// the go command then takes the package from the tree. It has read the graph for
// go list already, so nothing is fetched for this.
func (r *reach) requiredBack() string {
	out, err := r.git.programs.output(r.git.ctx, r.src.root, false, "env", "GOFLAGS=", "go", "mod", "graph")
	if err != nil {
		return "what the modules of other repositories require could not be listed, and one may import its package"
	}
	own := func(module string) bool {
		name, _, _ := strings.Cut(module, "@")
		dir, ok := r.cfg.PackageDir(name)
		return ok && slices.Contains(r.modules, dir)
	}
	// "<module>@<version> <one it requires>@<version>" of each, a module of
	// go.work without a version too.
	for line := range strings.Lines(string(out)) {
		if by, required, _ := strings.Cut(strings.TrimSpace(line), " "); own(required) && !own(by) {
			return by + " requires " + required + ", and may import its package"
		}
	}
	return ""
}

// embeds is what the code of a package embeds: the patterns of the //go:embed
// directives of its Go files, of those a build constraint leaves out too, and
// not of its test files. unknown says why they are not all known, "" where they
// are.
type embeds struct {
	patterns []string
	unknown  string
}

// embedsOf reads the Go files of a directory, as the tree under test has them. A
// directive that the change took away needs no such look: the file that held it
// is code of the package, and keeps the job itself.
func (r *reach) embedsOf(dir string) embeds {
	if with, asked := r.embeds[dir]; asked {
		return with
	}
	with, code := embeds{}, false
	every, _ := r.src.List() // listed before, or every job stays (addConstrained)
	for _, file := range every {
		if path.Dir(file) != dir || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			continue
		}
		code = true
		patterns, ok := testimpact.EmbedPatterns(r.src.New(file))
		if !ok {
			with.unknown = file + " does not parse"
		}
		with.patterns = append(with.patterns, patterns...)
	}
	switch {
	case !code:
		with.unknown = "none of its code is in the tree"
	case r.cfg.GeneratedDir(dir):
		with.unknown = "the config's generated.dirs names its directory, and generated code is not in the tree"
	}
	r.embeds[dir] = with
	return with
}

// generatorLine names a Go file with a //go:generate line, of the tree or as the
// change found it, "" where there is none. Such a line may run any program, from
// any directory and over any file, and nothing says over which: one of another
// module may count the tests of this one.
func (r *reach) generatorLine() string {
	const reads = " has a //go:generate line, which may read it"
	for _, c := range r.changes {
		if strings.HasSuffix(c.Path, ".go") && generates(r.src.Old(c.Path)) {
			return c.Path + reads
		}
	}
	out, err := r.git.output("grep", "-G", "-l", "-z", "-e", "^//go:generate", r.src.head, "--", "*.go")
	// git ends with 1 where no line matches.
	if ended := interface{ ExitCode() int }(nil); err != nil && !(errors.As(err, &ended) && ended.ExitCode() == 1) {
		return "the tree could not be searched for a //go:generate line, which may read it"
	}
	// "<commit>:<file>" of each.
	if files := splitZero(out); len(files) > 0 {
		return strings.TrimPrefix(files[0], r.src.head+":") + reads
	}
	return ""
}

// tidyReads says why go mod tidy may write another go.mod or go.sum for the
// module at dir after a Go file of another module changed, and a check with go
// mod tidy -diff fail; "" where the file moves neither. go.sum holds what it
// takes to test the packages the module builds with, so what their test files
// import counts, but for packages of the standard library. go mod tidy reads no
// go.work: it takes another module of the workspace from its directory only where
// a replace of the module's go.mod says so.
func (r *reach) tidyReads(file, dir string) string {
	moved, asked := r.moved[file]
	if !asked {
		moved = !slices.Equal(r.outside(r.src.Old(file)), r.outside(r.src.New(file)))
		r.moved[file] = moved
	}
	if !moved {
		return ""
	}
	// One that does not parse is none go list takes: every job stays.
	mod, err := modfile.Parse(dir+"/go.mod", r.src.New(dir+"/go.mod"), nil)
	if err != nil {
		return ""
	}
	of := r.moduleOf(path.Dir(file))
	if !slices.ContainsFunc(mod.Replace, func(replace *modfile.Replace) bool {
		at := r.replacedBy(dir, replace)
		return at == of || at == anywhere
	}) {
		return ""
	}
	return "it imports other packages than before, which go mod tidy of the module reads: its go.mod replaces " + of
}

// outside returns the packages a Go file imports from outside the standard
// library, whose paths start with a domain or are of the workspace, sorted.
func (r *reach) outside(body []byte) []string {
	var paths []string
	parsed, _ := parser.ParseFile(token.NewFileSet(), "", body, parser.ImportsOnly)
	for _, spec := range parsed.Imports {
		imported, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		host, _, _ := strings.Cut(imported, "/")
		if _, inside := r.cfg.PackageDir(imported); inside || strings.Contains(host, ".") {
			paths = append(paths, imported)
		}
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

// linkTo says why file may be one of another directory too, "" where it is no
// symbolic link itself and none of the tree under test leads to it nor, with
// above set, to a directory above it. A package may be imported through a link to
// its directory, though "./..." passes that over; of a test file that go list
// names (testFiles) the go command reads the head alone then, which fits. A link
// counts by the last name of the path it holds, for that path may go through
// another link. One that ends in "." or ".." may lead to any directory.
func (r *reach) linkTo(file string, above bool) string {
	if r.links == nil {
		out, err := r.git.output("ls-tree", "-r", "-z", r.src.head)
		if err != nil {
			return "the symbolic links of the tree could not be listed"
		}
		r.links = map[string]string{}
		for _, entry := range splitZero(out) {
			// "<mode> <type> <object>\t<file>", mode 120000 for a link.
			if mode, link, _ := strings.Cut(entry, "\t"); strings.HasPrefix(mode, "120000 ") {
				r.links[path.Base(string(r.src.New(link)))], r.links[link] = link, link
			}
		}
	}
	if _, link := r.links[file]; link {
		return "it is a symbolic link"
	}
	names := []string{path.Base(file)}
	if above {
		for dir := path.Dir(file); dir != "."; dir = path.Dir(dir) {
			names = append(names, path.Base(dir))
		}
		names = append(names, ".", "..")
	}
	for _, name := range names {
		if link, ok := r.links[name]; ok {
			return "the symbolic link " + link + " may lead to it"
		}
	}
	return ""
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
		return fmt.Sprintf("the change reaches none of its code: no file of %s, and none that goes into the %d packages it builds with; it has no tests", dir, packages), ""
	case p.MapCommit == "":
		return "", "its tests have no map: " + strings.Join(p.Full, "; ")
	case p.Action(mode) != testimpact.ActionNone || len(p.Picks) != 0:
		return "", fmt.Sprintf("the plan of its tests is %s, %d picked of %d", p.Mode, len(p.Picks), p.Tests)
	}
	return fmt.Sprintf("the change reaches none of its code: no file of %s, none that goes into the %d packages it builds with, and none of its %d tests", dir, packages, p.Tests), ""
}
