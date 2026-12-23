// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"cmp"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// The startup rules: what runs, or may run in another order, when a
// process starts reaches every test whose binary links the package, unless
// it can be shown to reach fewer.
//
// A first-time import (newImport) links the imported package, and what it
// imports in turn, into binaries that did not link it. That picks the
// binary's tests only when what it links anew can do something at start: an
// init function, an initialiser that can run code or fail (inertStrict), a
// link directive, cgo, a file that is linked and is not Go, generated code
// the tree under test does not hold, a package outside the workspace; or
// when the new package can make the packages that were there start in
// another order (orderKept), or another edge out of the importer that
// differs from the map's commit can (edgeRule). Multi-package closures stay
// broad for now. Of the initialisers that run code, one that makes its value
// by the listed calls of a pure one (besideListed) picks at most the
// cheapest test of the binary: it acts on nothing else, and where it may
// fail it fails alike in every test.
//
// That is what the imported package does. The importing one runs at start
// too, and may do so otherwise for the import. A value it makes there for the
// first time, or for the last, gives it a place in the order or takes it
// (importerDelta). An initialiser of it that may fail by what the import
// brought picks the cheapest test of the binary (mayFail). One that calls,
// and an init function, are judged as any that changed is, and where the
// import took a name the file held before, so are those that kept their text
// (GoChange.File).
//
// An init function that only registers into a listed registry
// (Registries, registryOnly) is seen only by the tests that executed the
// registry's readers: it picks them, and the cheapest test of each binary
// that links the package as a start probe.
//
// Both say what a change can do to a test today, which is all the gate
// asks. A recording that carries the tests it does not pick (Input.Carries)
// needs their records to hold for the next change too: it records every
// test that executes a registry's writers at start from now on
// (registryOnly), and one where a binary links a package anew and no other
// is recorded (relink).

// startState is what the startup rules read of the trees: it depends on
// them alone, so the selection of stale shares it.
type startState struct {
	// facts are what each package of the tree under test holds that can
	// act at start, by directory (startFacts).
	facts map[string]*startFacts
	// counted are the counted files of each package of the tree under
	// test by directory, and g0 those of an importer as G0 has them
	// (countedIn).
	counted, g0 map[string][]countedFile
	// closures are the judgements of what a first-time import links anew
	// into one binary, by "<binary's package> <imported path>".
	closures map[string]closureJudgement
	// deps are the walks from a package on G0, by "<start> <importer>
	// <skipped> <file not counted>".
	deps map[string]depWalk
	// kept are the order checks, by "<importer> <new package>": the
	// package J that keeps the order, "" when none does.
	kept map[string]string
	// deltas are how each importer differs from the map's commit in what
	// places it in the start order (importerDelta), by directory; edges
	// the judgements of the edge rule, by "<importer> <new package>".
	deltas map[string]importerDelta
	edges  map[string]string
	// failing are the initialisers of each package of the tree under test
	// that may fail at start and that the rule Live lets through
	// (mayFail), by directory.
	failing map[string]string
}

func newStartState() *startState {
	return &startState{
		facts: map[string]*startFacts{}, counted: map[string][]countedFile{}, g0: map[string][]countedFile{},
		closures: map[string]closureJudgement{}, deps: map[string]depWalk{}, kept: map[string]string{},
		deltas: map[string]importerDelta{}, edges: map[string]string{}, failing: map[string]string{},
	}
}

// startFacts is what one package of the tree under test does at start.
type startFacts struct {
	// imports are the import paths of all its Go files, of every build,
	// sorted; readable is false when it has none or one does not parse,
	// and imports are then not all it imports.
	imports  []string
	readable bool
	// bare is set when no file of it imports anything or gives a
	// package-level variable a value: where it does nothing at start
	// besides, it has no place in the order the packages start in
	// (orderKept).
	bare bool
	// probe is set when an initialiser that why leaves out may fail when a
	// process starts (besideListed).
	probe bool
	// why says why it may do something when a process starts, or why that
	// cannot be told; "" when it does nothing.
	why string
}

// placeless reports whether the package surely has no place in the order the
// packages start in (orderKept).
func (f *startFacts) placeless() bool { return f.bare && f.why == "" }

// closureJudgement is what a first-time import links anew into one binary:
// the packages, and why that may act at start ("" when it does not).
type closureJudgement struct {
	members []string
	why     string
}

// countedFile is a Go file every build of its package compiles, as the
// order check reads it: its imports, and whether it declares an init
// function the compiler keeps (keptInit), which gives its package an
// inittask.
type countedFile struct {
	path    string
	imports []string
	init    bool
}

// depWalk is a walk of counted files from a package on G0: the import
// paths reached, the directories of the workspace's packages walked, and
// whether a counted file of one of them declares an init function.
type depWalk struct {
	deps     map[string]bool
	dirs     []string
	inittask bool
}

// importerDelta is how a package differs between the map's commit and the
// tree under test in what places it in the order the packages start in:
// the imports its files gained and those they lost, each with the first
// file by name that did; the first file by name in which the values made at
// start may differ (changesValue), "" when there is none; and the names of
// the declarations that differ, but for the constants and types that came. why
// says why that cannot be judged, "" when it can.
type importerDelta struct {
	gained, lost []edge
	value        string
	names        map[string]bool
	why          string
}

// edge is an import path and the file that gained or lost it.
type edge struct{ path, file string }

// notGoSource are the extensions of the files the go command builds into
// a package beside its Go files (go/build): code that is linked and that
// this selector does not read.
var notGoSource = map[string]bool{
	".c": true, ".cc": true, ".cpp": true, ".cxx": true, ".m": true, ".h": true, ".hh": true, ".hpp": true, ".hxx": true,
	".f": true, ".F": true, ".for": true, ".f90": true, ".s": true, ".S": true, ".sx": true, ".swig": true, ".swigcxx": true, ".syso": true,
}

// countedBuilds are the systems and processors a counted file is built
// for: all of them.
var countedBuilds = [][2]string{
	{"linux", "amd64"}, {"linux", "arm64"}, {"darwin", "amd64"}, {"darwin", "arm64"}, {"windows", "amd64"}, {"windows", "arm64"},
}

// newImport: a file imports a path it did not. The binaries that link the
// package may link the imported one for the first time; the map says which
// link it already (another file of the package may import it, but only in
// another build: that is no answer). Such a binary's tests run unless what
// the import links anew does nothing at start and changes no package's
// place in the order the packages start in (quiet). Of a quiet binary the
// cheapest test runs where what is linked anew makes a value by a call that
// may fail at start (startFacts.probe), or where the package itself has an
// initialiser that may fail there by what the import brought (mayFail), else
// none, but for the one the next map may need (relink).
func (s *selection) newImport(file, imported string) bool {
	dir := path.Dir(file)
	reason := "its binary links the package " + dir + ", which imports " + imported + " for the first time in " + file
	picked := false
	// quiet are the places of the tests of each quiet binary.
	binaries, quiet := map[string]bool{}, map[string][]int{}
	keeper := ""
	inner, inWorkspace := s.in.Config.PackageDir(imported)
	for _, at := range s.ix.linkers[dir] {
		binary := s.in.Map.Tests[at].Package
		binaries[binary] = true
		// A binary that links the imported package already runs its
		// initialisation; one the map cannot answer for runs.
		links, known := s.ix.links(at, imported)
		if links && known {
			continue
		}
		_, listed := s.ix.linked[binary]
		if !known || !listed || !inWorkspace {
			picked = s.pick(at, reason) || picked
			continue
		}
		why, j := s.firstLink(at, file, inner)
		if why != "" {
			picked = s.pick(at, reason+": "+why) || picked
			continue
		}
		quiet[binary], keeper = append(quiet[binary], at), j
		s.linksAnew(at, file, imported)
	}
	probe := ""
	if len(quiet) > 0 {
		if failing := s.mayFail(dir); s.startFacts(inner).probe {
			probe = "what that links anew makes its values at start by calls that act on nothing else, and that may fail there alike in every test of the binary"
		} else if failing != "" {
			probe = "what that links anew does nothing at start, but by what it brings the initialiser of " + failing + " may fail there, alike in every test of the binary"
		}
	}
	if probe != "" {
		for _, binary := range sortedKeys(mapKeys(quiet)) {
			if at := s.cheapest(quiet[binary]); at >= 0 {
				picked = s.pick(at, reason+": "+probe+": the cheapest test of its binary") || picked
			}
		}
	} else if len(quiet) > 0 {
		order := "(" + imported + " starts before " + keeper + " in the linker's order, " + dir + " waits for " + keeper + ", and " + keeper + " waits for every import of " + imported + ")"
		switch keeper {
		case dir:
			order = "(" + imported + " starts before " + dir + " in the linker's order, and " + dir + " waits for every import of " + imported + ")"
		case inner:
			order = "(" + imported + " imports nothing and gives no variable a value, so it has no place in the linker's order)"
		}
		s.notes = append(s.notes, file+" imports "+imported+" for the first time: what that links anew does nothing when a process starts (no init function, no initialiser that can act or fail, no link directive, no cgo, no file but Go), and no package starts in another order "+order+": no test is picked for it in "+strconv.Itoa(len(quiet))+" of the "+strconv.Itoa(len(binaries))+" binaries that link "+dir)
	}
	return picked
}

// linksAnew notes that an import of a file links a package anew into the
// binary of the test at place at, for which it does not pick it (relink).
func (s *selection) linksAnew(at int, file, imported string) {
	if s.relinked == nil {
		s.relinked = map[int]string{}
	}
	s.relinked[at] = cmp.Or(s.relinked[at], file+" imports "+imported)
}

// relink picks a test for what linksAnew noted where no rule picks any, for
// a plan that carries the others (Input.Carries), and names the test
// packages in it (Plan.Relinked). What the test binaries link is read with a
// recording, of however few tests: a landing that records none carries what
// the map before says of them (Carry). By that, a binary that links a
// package anew does not link it, and a later change of the package would not
// reach its tests.
func (s *selection) relink(plan *Plan) {
	if !s.in.Carries {
		return
	}
	places := slices.Sorted(maps.Keys(s.relinked))
	for _, at := range places {
		plan.Relinked = append(plan.Relinked, s.in.Map.Tests[at].Package)
	}
	plan.Relinked = sortedSet(plan.Relinked)
	if len(s.picks)+len(s.extra) > 0 {
		return
	}
	if at := s.cheapest(places); at >= 0 {
		s.pick(at, s.relinked[at]+" for the first time, and no other test runs: the next map learns what the test binaries link only from a recording, so one test runs")
	}
}

// mayFail returns the first package-level variable by name of the package in
// dir of the tree under test, "<name> in <file>", whose initialiser may fail
// when a process starts though it neither calls nor receives (inertStrict,
// inert): an index, a slice, a field of a pointer, a type assertion, a key
// that may not hash. "" when it has none. The rule Live lets these through,
// and one may read what a first-time import brought, in whatever file of the
// package. So it counts where its own declaration differs from the map's
// commit (importerDelta), or where it names one of the package that does,
// directly or through others: var third = all[at] keeps its text while the
// constant at becomes one of the package imported.
func (s *selection) mayFail(dir string) string {
	if failing, ok := s.start.failing[dir]; ok {
		return failing
	}
	// failing are the files of each such variable, by its name (varName).
	known, failing, files := s.resolver(dir, false), map[string][]string{}, map[string]string{}
	for _, file := range s.in.Source.GoFiles(dir) {
		read, ok := readGo(s.in.Source.New(file), known)
		if !ok {
			continue
		}
		files[file] = read.pkg
		for name := range read.vars {
			if read.strict[name] && !read.live[name] {
				failing[varName(name)] = append(failing[varName(name)], file)
			}
		}
	}
	names := maps.Clone(s.importerDelta(dir).names)
	for grew := len(failing) > 0 && len(names) > 0; grew; {
		grew = false
		for file, pkg := range files {
			uses, _ := FindUses(s.in.Source.New(file), s.in.Config.ImportPath(dir), pkg, true, names, nil)
			for _, name := range uses.Decls {
				grew = grew || !names[name]
				names[name] = true
			}
		}
	}
	s.start.failing[dir] = ""
	for _, name := range sortedKeys(mapKeys(failing)) {
		if names[name] {
			s.start.failing[dir] = name + " in " + failing[name][0]
			break
		}
	}
	return s.start.failing[dir]
}

// firstLink judges what a first-time import of the workspace package in
// dir imported links anew into the binary of the test at place at: why
// that may act at start, "" when it does not, and then the package that
// keeps the order the packages start in (orderKept).
func (s *selection) firstLink(at int, file, imported string) (why, keeper string) {
	closure := s.newlyLinked(at, imported)
	if closure.why != "" {
		return closure.why, ""
	}
	if len(closure.members) > 1 {
		return "it links more than one package anew", ""
	}
	importer := path.Dir(file)
	keeper, kept := s.orderKept(importer, imported)
	switch value := s.importerDelta(importer).value; {
	case kept:
	case value != "" && s.startFacts(imported).placeless():
		return "the packages may start in another order: " + importer + " may get its place in it, or lose it, for " + value + " changes the value of a variable, which may have to be made at start", ""
	default:
		return "the packages may start in another order: no package that " + importer + " waits for starts after " + imported + " in the linker's order and waits for every import of it", ""
	}
	if why := s.edgeRule(importer, imported); why != "" {
		return why, ""
	}
	return "", keeper
}

// newlyLinked returns the packages a first-time import of the workspace
// package in dir imported links anew into the binary of the test at place
// at: imported and every package it imports, directly or through others,
// that the binary does not link yet, every file of every build followed.
// The closure may act at start (why) when a package of it is outside the
// workspace or does something at start (startFacts). The walk ends at the
// second package: firstLink judges no closure of more.
func (s *selection) newlyLinked(at int, imported string) closureJudgement {
	binary := s.in.Map.Tests[at].Package
	key := binary + " " + imported
	if judged, ok := s.start.closures[key]; ok {
		return judged
	}
	var judged closureJudgement
	cfg := s.in.Config
	seen := map[string]bool{cfg.ImportPath(imported): true}
	for queue := []string{cfg.ImportPath(imported)}; len(queue) > 0 && judged.why == ""; queue = queue[1:] {
		inner, ok := cfg.PackageDir(queue[0])
		if !ok {
			judged.why = queue[0] + " is no package of the workspace, and the binary does not link it yet"
			break
		}
		judged.members = append(judged.members, inner)
		facts := s.startFacts(inner)
		if facts.why != "" {
			judged.why = facts.why
			break
		}
		if len(judged.members) > 1 {
			break
		}
		for _, next := range facts.imports {
			if seen[next] {
				continue
			}
			seen[next] = true
			if links, known := s.ix.links(at, next); links && known {
				continue
			}
			queue = append(queue, next)
		}
	}
	s.start.closures[key] = judged
	return judged
}

// startFacts reads the package in dir of the tree under test, every file
// of every build: what it imports, and why it may do something when a
// process starts, "" when it does nothing (no init function, no
// initialiser that can run code or fail, but for one that besideListed
// leaves out, no link directive, no cgo, no linked file but Go).
func (s *selection) startFacts(dir string) *startFacts {
	if facts, ok := s.start.facts[dir]; ok {
		return facts
	}
	files := s.in.Source.GoFiles(dir)
	facts := &startFacts{readable: len(files) > 0}
	parsed := map[string]*ast.File{}
	imports := map[string]bool{}
	values := false
	for _, file := range files {
		src := s.in.Source.New(file)
		tree, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution|parser.ParseComments)
		if src == nil || err != nil {
			facts.readable = false
			continue
		}
		parsed[file] = tree
		values = values || len(valued(tree)) > 0
		for _, spec := range tree.Imports {
			if importPath, err := strconv.Unquote(spec.Path.Value); err == nil {
				imports[importPath] = true
			}
		}
	}
	if facts.readable {
		facts.imports = sortedKeys(imports)
		facts.bare = len(imports) == 0 && !values
	}
	facts.why = s.startWork(dir, files, parsed)
	s.start.facts[dir] = facts
	if facts.why != "" {
		facts.why, facts.probe = s.besideListed(dir, files, parsed)
	}
	return facts
}

// valued returns the specifications of a file that give package-level
// variables a value where they declare them. The compiler may make that
// value in a function that runs at start.
func valued(file *ast.File) []*ast.ValueSpec {
	var specs []*ast.ValueSpec
	for _, decl := range file.Decls {
		d, ok := decl.(*ast.GenDecl)
		if !ok || d.Tok != token.VAR {
			continue
		}
		for _, spec := range d.Specs {
			if value, ok := spec.(*ast.ValueSpec); ok && len(value.Values) > 0 {
				specs = append(specs, value)
			}
		}
	}
	return specs
}

// besideListed is startWork for a package linked anew that does something at
// start, but that it leaves out an initialiser that makes its value by
// listed calls: one that is pure (pure.go) and calls no function of the
// workspace, so that its calls are those of pureCalls, pureTypeReads and
// descriptorReads and conversions that cannot fail. probe is set when one of
// those left out may panic.
//
// Such an initialiser writes nothing that another package or a test reads
// but its variable. The binary did not link the package before, so in it no
// code reads the variable but what the change calls anew, and the tests that
// execute the calling code are picked for that. The arguments are constants,
// so a call that panics does so in every test of the binary, and one of them
// shows it.
//
// A call of a function of the workspace keeps every test, pure as it may be.
// Each would execute the function as its binary starts, and the records of
// those not picked, which the next map carries, would not say so: a later
// change that makes the function act would not reach them.
func (s *selection) besideListed(dir string, files []string, parsed map[string]*ast.File) (why string, probe bool) {
	known := *s.resolver(dir, false)
	known.funcs, known.importedFuncs = nil, nil
	for _, tree := range parsed {
		scope := newInitScope(tree.Imports, &known, nilConversions{isStruct: known.structTypes(), bare: true})
		for _, value := range valued(tree) {
			if impure, fails := pureInit(value, scope); impure == "" {
				// The files are parsed for startFacts alone, which reads them
				// no more: without its value the variable is no work.
				value.Values = nil
				probe = probe || fails
			}
		}
	}
	why = s.startWork(dir, files, parsed)
	return why, probe
}

// startWork says why the package in dir of the tree under test, its Go
// files as parsed (a file that does not parse is missing), may do
// something when a process starts, or why that cannot be told; "" when it
// does nothing.
func (s *selection) startWork(dir string, files []string, parsed map[string]*ast.File) string {
	if s.in.Config.generatedDir(dir) {
		// The plan's tree holds no generated code (Generated.Dirs of the
		// config), and generated code registers what it declares when a
		// process starts.
		return dir + " is generated code, which the tree under test does not hold"
	}
	if len(files) == 0 {
		return dir + " has no Go file in the tree under test"
	}
	lister, ok := s.in.Source.(DirSource)
	if !ok {
		return "the directory listing of " + dir + " cannot be read"
	}
	for _, file := range lister.Files(dir) {
		if notGoSource[path.Ext(file)] {
			return dir + " holds " + file + ", which is linked but not Go"
		}
	}
	known := s.resolver(dir, false)
	for _, file := range files {
		tree, ok := parsed[file]
		if !ok {
			return file + " does not parse"
		}
		if why := fileStartWork(file, tree, known); why != "" {
			return why
		}
	}
	return ""
}

// fileStartWork says what one file of a package does when a process
// starts: an init function, cgo, a link directive, or an initialiser that
// can run code or fail; "" for nothing.
func fileStartWork(file string, parsed *ast.File, known *typeResolver) string {
	for _, decl := range parsed.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
			return file + " has an init function"
		}
	}
	for _, spec := range parsed.Imports {
		if spec.Path.Value == `"C"` {
			return file + " uses cgo"
		}
	}
	for _, group := range parsed.Comments {
		for _, comment := range group.List {
			for _, directive := range []string{"//go:linkname", "//go:cgo_"} {
				if strings.HasPrefix(comment.Text, directive) {
					return file + " has a " + strings.Fields(comment.Text)[0] + " directive"
				}
			}
		}
	}
	scope := newInitScope(parsed.Imports, known, nilConversions{isStruct: known.structTypes(), bare: true})
	for _, decl := range parsed.Decls {
		d, ok := decl.(*ast.GenDecl)
		if !ok || d.Tok != token.VAR {
			continue
		}
		for _, spec := range d.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if ok && !inertStrict(value, scope) {
				return "the initialiser of " + value.Names[0].Name + " in " + file + " can run code or fail at start"
			}
		}
	}
	return ""
}

// orderKept reports whether a new import of the workspace package in dir
// imported by the package in dir importer leaves every package that starts
// where it started: the package J that shows it, and false when none does.
//
// The linker starts the packages one at a time, always the first by its
// key (initKey) among those whose imports have all started. Adding the
// edge importer → imported can change that only through importer, which
// now also waits for imported. Take J, importer or a package it waits for,
// with an inittask, that sorts after imported and waits for every import of
// imported: imported is then ready no later than J starts, and starts before
// it; importer starts after J (or is J), so after imported, at the place it
// had. Every claim is made on G0, the tree under test without the edges out
// of importer that are new since the map's commit, so that no new edge
// vouches for another (countedIn); the walks read only the files every
// build compiles and never enter imported, so they are never more than the
// real dependencies.
//
// An imported package that does nothing at start, imports nothing and gives
// no variable a value (startFacts.bare) needs no such J and is named in its
// place: it has no place in that order. The compiler gives a package an
// inittask only for an import that has one or for a function to run at
// start, one of its own or the one it makes for the values it cannot lay out
// (cmd/compile/internal/pkginit, MakeTask), and notes the edge importer →
// imported in importer's inittask only where imported has one. The linker
// orders the inittasks by their names and those edges, and sees nothing else
// of the packages (cmd/link/internal/ld, inittaskSym): with the import and
// without it, it orders the same ones by the same edges. Two kinds of builds
// are left out of this, for the compiler has a package run code of its own at
// start there: one that measures the coverage of imported itself (-coverpkg),
// and one with -asan.
//
// That says nothing of importer itself, which the import may give the first
// value it has to make at start, a table of the constants it brought, or
// spare the last. Its inittask then comes or goes, and every package that
// imports importer waits for one more or one less. So importer must have an
// inittask on G0, or no variable with another value than at the map's commit
// (importerDelta).
func (s *selection) orderKept(importer, imported string) (string, bool) {
	key := importer + " " + imported
	if keeper, ok := s.start.kept[key]; ok {
		return keeper, keeper != ""
	}
	keeper := s.keeper(importer, imported)
	s.start.kept[key] = keeper
	return keeper, keeper != ""
}

// keeper is orderKept's search: importer first, then the packages it waits
// for in the order of their directories.
func (s *selection) keeper(importer, imported string) string {
	facts := s.startFacts(imported)
	if !facts.readable {
		// What imported imports is not known. Whether it does something
		// at start is no question here: a first-time import was judged
		// quiet before, and a package linked already is started already.
		return ""
	}
	from := s.depsFrom(importer, importer, imported, "")
	if facts.placeless() && (from.inittask || s.importerDelta(importer).value == "") {
		return imported
	}
	waits := func(walk depWalk) bool {
		for _, imp := range facts.imports {
			if !walk.deps[imp] {
				return false
			}
		}
		return true
	}
	if !waits(from) {
		// Every package importer waits for waits for less than importer.
		return ""
	}
	cfg := s.in.Config
	key := initKey(cfg, imported)
	if initKey(cfg, importer) > key && from.inittask {
		return importer
	}
	for _, j := range from.dirs {
		// Each candidate's walk is read once: orderKept keeps the answer,
		// not the walks.
		if initKey(cfg, j) <= key {
			continue
		}
		if walk := s.walkDeps(j, importer, imported, ""); walk.inittask && waits(walk) {
			return j
		}
	}
	return ""
}

// edgeRule says why the edges out of importer that differ between the
// map's commit and the tree under test (importerDelta), the one to the new
// package imported left out, may move importer in the order the packages
// start in. An import a file gained must be one importer waits for on G0
// already, or one whose edge keeps the order (orderKept). An import a file
// lost must be one importer still waits for on G0, so that it starts no
// earlier and no binary stops linking the package. "" when every edge is so.
//
// Every edge counts, not only those of the file judged: a pick of every
// linker for that file, as before, would have run the tests of every other.
func (s *selection) edgeRule(importer, imported string) string {
	key := importer + " " + imported
	if why, ok := s.start.edges[key]; ok {
		return why
	}
	why := s.judgeEdges(importer, imported)
	s.start.edges[key] = why
	return why
}

// judgeEdges is edgeRule's judgement.
func (s *selection) judgeEdges(importer, imported string) string {
	delta := s.importerDelta(importer)
	if delta.why != "" {
		return delta.why
	}
	waits := s.depsFrom(importer, importer, "", "").deps
	for _, e := range delta.gained {
		if e.path == s.in.Config.ImportPath(imported) || waits[e.path] {
			continue
		}
		if inner, ok := s.in.Config.PackageDir(e.path); ok {
			if _, kept := s.orderKept(importer, inner); kept {
				continue
			}
		}
		return e.file + " also imports " + e.path + " for the first time, and " + importer + " may then start at another point"
	}
	for _, e := range delta.lost {
		if !waits[e.path] {
			return e.file + " no longer imports " + e.path + ", which " + importer + " may then no longer wait for: it may start at another point, or a binary may no longer link " + e.path
		}
	}
	return ""
}

// importerDelta reads how the package in dir differs between the map's
// commit and the tree under test in what places it in the order the
// packages start in, from each of its files that the change or a landing
// since the map's commit touched (Changes, Since), test files left out: the
// imports each gained and lost, of every build, the declarations that differ
// and whether the values of its variables do. It cannot be judged when a
// version of such a file does not parse, when one came with a //go:
// directive other than an embed pattern (diffGo compares the directives of
// two versions alone, so no other rule reads them), or when such a file is
// linked and is not Go.
func (s *selection) importerDelta(dir string) importerDelta {
	if delta, ok := s.start.deltas[dir]; ok {
		return delta
	}
	touched := map[string]bool{}
	for _, list := range [][]Change{s.in.Changes, s.in.Since} {
		for _, c := range list {
			if path.Dir(c.Path) == dir && !strings.HasSuffix(c.Path, "_test.go") {
				touched[c.Path] = true
			}
		}
	}
	delta := importerDelta{names: map[string]bool{}}
	oldTypes, newTypes := s.resolver(dir, true), s.resolver(dir, false)
	gained, lost := map[string]bool{}, map[string]bool{}
	for _, file := range sortedKeys(touched) {
		if notGoSource[path.Ext(file)] {
			delta.why = file + " is linked but not Go, and differs from the map's commit"
			break
		}
		if !strings.HasSuffix(file, ".go") {
			continue
		}
		oldSrc, newSrc := s.in.Source.Old(file), s.in.Source.New(file)
		was, wasOK := importsOf(oldSrc)
		now, nowOK := importsOf(newSrc)
		if !wasOK || !nowOK {
			delta.why = file + " does not parse"
			break
		}
		if oldSrc == nil && now.directive != "" {
			delta.why = file + " is new and has a " + now.directive + " directive, which no rule reads in a file that came"
			break
		}
		change := diffGo(oldSrc, newSrc, oldTypes, newTypes, nil)
		for _, name := range slices.Concat(change.Names, change.Vars) {
			delta.names[name] = true
		}
		if delta.value == "" && changesValue(oldSrc, newSrc, change.Vars) {
			delta.value = file
		}
		for _, imp := range now.imports {
			if !slices.Contains(was.imports, imp) && !gained[imp] {
				gained[imp] = true
				delta.gained = append(delta.gained, edge{path: imp, file: file})
			}
		}
		for _, imp := range was.imports {
			if !slices.Contains(now.imports, imp) && !lost[imp] {
				lost[imp] = true
				delta.lost = append(delta.lost, edge{path: imp, file: file})
			}
		}
	}
	s.start.deltas[dir] = delta
	return delta
}

// changesValue reports whether the compiler may make a value at start in one
// version of a Go file that it does not in the other: one of vars, the
// variables that came, went, changed or may stand for something else now
// (GoChange.Vars), has a value where it is declared, or a constant, which the
// compiler lays out in every value that names it, became a variable or was
// one. A version is nil where it has no such file.
func changesValue(old, updated []byte, vars []string) bool {
	was, had := readGo(old, nil)
	is, has := readGo(updated, nil)
	for _, name := range vars {
		if had && was.gives(name) || has && is.gives(name) {
			return true
		}
	}
	if had && has {
		for name := range is.decls {
			if was.decls[name] != "" && was.vars[name] != is.vars[name] {
				return true
			}
		}
	}
	return false
}

// fileImports are the import paths of one version of a Go file and its
// first //go: directive other than an embed pattern.
type fileImports struct {
	imports   []string
	directive string
}

// importsOf reads one version of a Go file: nothing for a file the version
// does not have, and ok false for one that does not parse.
func importsOf(src []byte) (fileImports, bool) {
	if src == nil {
		return fileImports{}, true
	}
	parsed, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return fileImports{}, false
	}
	var out fileImports
	for _, spec := range parsed.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return fileImports{}, false
		}
		out.imports = append(out.imports, importPath)
	}
	out.directive = directiveBesideEmbed(parsed)
	return out, true
}

// depsFrom walks the counted files of the tree under test from the package
// in dir start, on G0 for the files of importer (countedIn), into the
// workspace's packages alone, never into skip and never counting it: the
// import paths reached, the workspace's packages walked after start, and
// whether a counted file of one of them, start among them and the file not
// left out, declares an init function the compiler keeps (keptInit), which
// gives its package an inittask and so every package that waits for it.
func (s *selection) depsFrom(start, importer, skip, not string) depWalk {
	key := start + " " + importer + " " + skip + " " + not
	if walk, ok := s.start.deps[key]; ok {
		return walk
	}
	walk := s.walkDeps(start, importer, skip, not)
	s.start.deps[key] = walk
	return walk
}

// walkDeps is depsFrom's walk, kept nowhere.
func (s *selection) walkDeps(start, importer, skip, not string) depWalk {
	walk := depWalk{deps: map[string]bool{}}
	seen := map[string]bool{start: true}
	for queue := []string{start}; len(queue) > 0; queue = queue[1:] {
		for _, file := range s.countedIn(queue[0], importer) {
			walk.inittask = walk.inittask || (file.init && file.path != not)
			for _, imp := range file.imports {
				inner, inWorkspace := s.in.Config.PackageDir(imp)
				if inWorkspace && inner == skip {
					continue
				}
				walk.deps[imp] = true
				if inWorkspace && !seen[inner] {
					seen[inner] = true
					walk.dirs = append(walk.dirs, inner)
					queue = append(queue, inner)
				}
			}
		}
	}
	sort.Strings(walk.dirs)
	return walk
}

// countedIn returns the counted files of the package in dir: the Go files
// of the tree under test that every build compiles (counted). In importer,
// the files as G0 has them: only a file the map's commit has too, giving
// only the imports both versions have, and an init function only where
// both versions declare one, so that what is new since the map's commit
// never vouches for itself.
func (s *selection) countedIn(dir, importer string) []countedFile {
	cache := s.start.counted
	if dir == importer {
		cache = s.start.g0
	}
	if files, ok := cache[dir]; ok {
		return files
	}
	var files []countedFile
	for _, file := range s.in.Source.GoFiles(dir) {
		now, ok := counted(file, s.in.Source.New(file))
		if !ok {
			continue
		}
		if dir == importer {
			was, ok := counted(file, s.in.Source.Old(file))
			if !ok {
				continue
			}
			now.imports = slices.DeleteFunc(now.imports, func(imp string) bool { return !slices.Contains(was.imports, imp) })
			now.init = now.init && was.init
		}
		files = append(files, now)
	}
	cache[dir] = files
	return files
}

// counted reads a Go file every build of its package compiles: no build
// constraint line before its package clause, no cgo, a name the go command
// does not leave out, and one it builds for every system and processor of
// countedBuilds. ok is false for any other file and for one that does not
// parse. An init function counts only when the compiler keeps it
// (keptInit).
func counted(file string, src []byte) (countedFile, bool) {
	name := path.Base(file)
	if src == nil || strings.HasPrefix(name, "_") || strings.HasPrefix(name, ".") || strings.HasSuffix(name, "_test.go") {
		return countedFile{}, false
	}
	parsed, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return countedFile{}, false
	}
	for _, group := range parsed.Comments {
		if group.Pos() >= parsed.Package {
			break
		}
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:build") || strings.HasPrefix(comment.Text, "// +build") {
				return countedFile{}, false
			}
		}
	}
	for _, goos := range countedBuilds {
		ctx := build.Default
		ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled, ctx.BuildTags = goos[0], goos[1], false, nil
		ctx.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(src)), nil }
		if match, err := ctx.MatchFile(path.Dir(file), name); err != nil || !match {
			return countedFile{}, false
		}
	}
	out := countedFile{path: file}
	for _, spec := range parsed.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || importPath == "C" {
			return countedFile{}, false
		}
		out.imports = append(out.imports, importPath)
	}
	for _, decl := range parsed.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" && keptInit(fn) {
			out.init = true
		}
	}
	return out, true
}

// keptInit reports whether the compiler surely keeps an init function, and
// so gives its package an inittask: its body holds a call as a statement of
// its own, at the top. The compiler drops an init function whose body comes
// to nothing once dead code is cut (cmd/compile/internal/pkginit, MakeTask:
// "func init() {}", "if false { ... }", a constant or a type alone), and a
// package with nothing else to initialise then has no inittask. A call
// statement is never cut; checked with go1.27.3 for calls of functions,
// methods, generic functions, function literals, inlined empty functions
// and the builtins a statement may call.
func keptInit(fn *ast.FuncDecl) bool {
	if fn.Body == nil {
		return false
	}
	for _, stmt := range fn.Body.List {
		if expr, ok := stmt.(*ast.ExprStmt); ok {
			if _, call := expr.X.(*ast.CallExpr); call {
				return true
			}
		}
	}
	return false
}

// initKey is the name of the linker's symbol of a workspace package's
// inittask, by which it orders the packages that are ready to start
// (cmd/link/internal/ld/inittask.go): pathToPrefix of the import path, and
// "..inittask".
func initKey(cfg *Config, dir string) string { return pathToPrefix(cfg.ImportPath(dir)) + "..inittask" }

// pathToPrefix is objabi.PathToPrefix of the Go toolchain
// (cmd/internal/objabi/path.go): the import path as a symbol's prefix, with
// %xx for every byte up to the space, for %, " and the bytes from 0x7f on,
// and for each . after the last slash.
func pathToPrefix(importPath string) string {
	slash := strings.LastIndex(importPath, "/")
	const hex = "0123456789abcdef"
	var out strings.Builder
	for at := 0; at < len(importPath); at++ {
		c := importPath[at]
		if c <= ' ' || (c == '.' && at > slash) || c == '%' || c == '"' || c >= 0x7f {
			out.WriteByte('%')
			out.WriteByte(hex[c>>4])
			out.WriteByte(hex[c&0xf])
			continue
		}
		out.WriteByte(c)
	}
	return out.String()
}

// initChange: the init functions of a file came, changed or went. Each runs
// in every process that links the package, whatever it executes after,
// unless all they do is register into a listed registry (registryOnly).
func (s *selection) initChange(c Change, change GoChange) bool {
	dir := path.Dir(c.Path)
	touched, why, narrow := s.registryOnly(c, change)
	if narrow {
		return s.pickRegistry(c, touched)
	}
	if why == "" {
		why = "its binary links the package " + dir + ", whose init function in " + c.Path + " changed or went and does more than register into a listed registry"
		if change.NewInit {
			why = "its binary links the package " + dir + ", which gets a new init function in " + c.Path
		}
	}
	return s.pickStart(dir, why)
}

// registryOnly reports whether the init functions of a file, in both
// versions, do nothing but register into listed registries (Registries),
// and the change touches nothing else that acts at start; touched are the
// registries their calls write, removed calls among them. why is set when
// the reason to pick every linker is that the map does not hold a reader.
// A changed or new variable of the file whose initialiser may run code or
// fail is something else that acts at start, judged by inertStrict
// (LiveStrict), which is stricter than the rule Live: the narrowing may
// rest on nothing that rule lets through.
//
// A process then differs at start only in those calls, each with arguments
// that cannot fail (registryArg), and what they register is seen only by
// the readers. The file is no new node of the order the packages start in
// (the package had an inittask without it), and every edge out of the
// package that differs from the map's commit, in any of its files, leaves
// that order as it was (edgeRule); a file of it that came with a //go:
// directive other than an embed pattern, this one among them, is never
// narrowed, for diffGo compares directives only between two versions.
//
// The writers those calls name run in every test of the binaries from then
// on. That is nothing a test sees, by what the config says of the registry,
// but a later change of a writer may be: a recording that carries tests
// needs each to say that it executes them, and is not narrowed.
func (s *selection) registryOnly(c Change, change GoChange) (touched []Registry, why string, ok bool) {
	dir := path.Dir(c.Path)
	oldSrc, newSrc := s.in.Source.Old(c.Path), s.in.Source.New(c.Path)
	if newSrc == nil || change.Unreadable || change.Directives || change.Live || change.LiveStrict || change.File || !change.InitChanged {
		return nil, "", false
	}
	versions := map[bool][]byte{true: oldSrc, false: newSrc}
	registries := map[int]bool{}
	for _, old := range []bool{true, false} {
		if versions[old] == nil {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), "", versions[old], parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			return nil, "", false
		}
		scope := newInitScope(parsed.Imports, s.resolver(dir, old), nilConversions{})
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name != "init" || fn.Body == nil {
				continue
			}
			for _, stmt := range fn.Body.List {
				at, ok := registryCall(stmt, dir, scope, s.in.Config)
				if !ok {
					return nil, "", false
				}
				registries[at] = true
			}
		}
	}
	// Every edge out of the package that differs from the map's commit,
	// and a file that came with a directive no rule reads (this one among
	// them: diffGo compares directives only where both versions exist).
	if s.edgeRule(dir, "") != "" {
		return nil, "", false
	}
	if !s.depsFrom(dir, dir, "", c.Path).inittask {
		// The init function may be its package's first: the package would
		// be a new node of the order the packages start in.
		return nil, "", false
	}
	for at, r := range s.in.Config.Registries {
		if !registries[at] {
			continue
		}
		if s.in.Carries {
			return nil, "its binary links the package " + dir + ", whose init function in " + c.Path + " registers into " + r.Var + ": every test of the binary executes the registry's writers from now on, and a record carried to the next map would not say so", false
		}
		for _, key := range r.Readers {
			if place, held := s.ix.place[key]; !held || len(s.ix.byFunc[place]) == 0 {
				// A reader moved or renamed since the map's commit, or
				// executed by no test: its tests cannot be found.
				return nil, "its binary links the package " + dir + ", whose init function in " + c.Path + " registers into " + r.Var + ", whose reader " + key + " the map does not hold", false
			}
		}
		touched = append(touched, r)
	}
	return touched, "", true
}

// directiveBesideEmbed returns the first //go: directive of a file that is
// not an embed pattern, by its name; "" when it has none.
func directiveBesideEmbed(parsed *ast.File) string {
	for _, group := range parsed.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:") && !strings.HasPrefix(comment.Text, "//go:embed") {
				return strings.Fields(comment.Text)[0]
			}
		}
	}
	return ""
}

// registryCall returns the place in cfg's Registries of the registry a
// statement of an init function writes: a call of a listed writer, through
// the file's import of the registry's package or bare in that package,
// without "...", whose arguments cannot fail (registryArg). ok is false for
// any other statement.
func registryCall(stmt ast.Stmt, dir string, scope initScope, cfg *Config) (int, bool) {
	expr, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return 0, false
	}
	call, ok := expr.X.(*ast.CallExpr)
	if !ok || call.Ellipsis.IsValid() {
		return 0, false
	}
	for _, arg := range call.Args {
		if !registryArg(arg, scope) {
			return 0, false
		}
	}
	for at, r := range cfg.Registries {
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			if dir == r.Package && slices.Contains(r.Writers, fun.Name) {
				return at, true
			}
		case *ast.SelectorExpr:
			q, ok := fun.X.(*ast.Ident)
			if ok && slices.Contains(r.Writers, fun.Sel.Name) && importNamed(scope.imports, q.Name) == cfg.ImportPath(r.Package) {
				return at, true
			}
		}
	}
	return 0, false
}

// importNamed returns the path of the import a file knows by name: its
// alias, or, unaliased, the last element of its path, which is the package
// clause of a registry's package (TestARegistryIsSeenOnlyThroughItsReaders).
func importNamed(imports []*ast.ImportSpec, name string) string {
	for _, spec := range imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		if (spec.Name != nil && spec.Name.Name == name) || (spec.Name == nil && path.Base(importPath) == name) {
			return importPath
		}
	}
	return ""
}

// registryUnary and registryBinary are the operators an argument of a
// writer may hold: none of them can fail, whatever its operands hold.
var (
	registryUnary  = map[token.Token]bool{token.ADD: true, token.SUB: true, token.XOR: true, token.NOT: true}
	registryBinary = map[token.Token]bool{token.ADD: true, token.SUB: true, token.MUL: true, token.AND: true, token.OR: true, token.XOR: true, token.AND_NOT: true, token.LAND: true, token.LOR: true}
)

// registryArg reports whether evaluating an argument of a writer cannot
// fail, whatever the names it reads hold now or after a later change: a
// literal, a name, a name of a package of the file and one of its names, a
// function literal (its body is not entered), parentheses, and the
// operators of registryUnary and registryBinary. An index, a slice, a
// dereference, a field or a method, a conversion, a call, a composite
// literal, a division, a shift or a comparison is refused.
func registryArg(e ast.Expr, scope initScope) bool {
	switch x := e.(type) {
	case *ast.BasicLit, *ast.Ident, *ast.FuncLit:
		return true
	case *ast.SelectorExpr:
		name, ok := x.X.(*ast.Ident)
		return ok && scope.packageName(name.Name)
	case *ast.ParenExpr:
		return registryArg(x.X, scope)
	case *ast.UnaryExpr:
		return registryUnary[x.Op] && registryArg(x.X, scope)
	case *ast.BinaryExpr:
		return registryBinary[x.Op] && registryArg(x.X, scope) && registryArg(x.Y, scope)
	}
	return false
}

// pickRegistry: an init function that only registers. Its registrations
// are seen by the tests that executed a reader of the registries it writes
// (pickKey, which keeps the spread of a reader executed only sometimes);
// and it runs when every binary that links its package starts, which the
// cheapest test of each binary shows, except at the level
// registration=readers, where that probe is withheld (withhold).
func (s *selection) pickRegistry(c Change, touched []Registry) bool {
	dir := path.Dir(c.Path)
	reached := false
	for _, r := range touched {
		which := "the one reader"
		if len(r.Readers) > 1 {
			which = "a reader"
		}
		for _, key := range r.Readers {
			reached = s.pickKey(key, "executed "+show(key)+", "+which+" of "+r.Var+", into which the init function of "+c.Path+", new or changed, only registers") || reached
		}
	}
	if s.narrowed(RuleRegistration, levelReaders) {
		s.withhold(func() bool { return s.pickProbes(dir, c.Path) })
		return reached
	}
	return s.pickProbes(dir, c.Path) || reached
}

// pickProbes picks the cheapest test of each binary that links the package
// in dir (pickCheapest) for the init function of file, new or changed.
func (s *selection) pickProbes(dir, file string) bool {
	return s.pickCheapest(dir, "the cheapest test of its binary, which links the package "+dir+": the init function of "+file+", new or changed, runs when the binary starts, and a failure there fails every test of the binary alike")
}

// pickCheapest picks the cheapest test of each binary that links the
// package in dir, by its recorded time and then its name, among the tests
// of the tree under test that passed when recorded; where none did, the
// cheapest of the tree under test.
func (s *selection) pickCheapest(dir, reason string) bool {
	binaries := map[string][]int{}
	for _, at := range s.ix.linkers[dir] {
		binary := s.in.Map.Tests[at].Package
		binaries[binary] = append(binaries[binary], at)
	}
	picked := false
	for _, binary := range sortedKeys(mapKeys(binaries)) {
		if probe := s.cheapest(binaries[binary]); probe >= 0 {
			picked = s.pick(probe, reason) || picked
		}
	}
	return picked
}

// cheapest returns, of the tests at the given places, the cheapest of the
// tree under test that passed when recorded; where none did, the cheapest
// of the tree under test; -1 where it holds none.
func (s *selection) cheapest(tests []int) int {
	for _, passed := range []bool{true, false} {
		best := -1
		for _, at := range tests {
			t := s.in.Map.Tests[at]
			if !s.head[t.ID()] || (passed && (!t.Passed || t.Skipped)) {
				continue
			}
			if b := s.in.Map.Tests[max(best, 0)]; best < 0 || t.Millis < b.Millis || (t.Millis == b.Millis && t.Name < b.Name) {
				best = at
			}
		}
		if best >= 0 {
			return best
		}
	}
	return -1
}

// mapKeys returns the keys of a map as a set.
func mapKeys[V any](m map[string]V) map[string]bool {
	set := make(map[string]bool, len(m))
	for key := range m {
		set[key] = true
	}
	return set
}
