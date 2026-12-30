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

	"github.com/forgecart/test-impact/internal/workspace"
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
// the tree under test does not hold; or
// when the new package can make the packages that were there start in
// another order (orderKept), or another edge out of the importer that
// differs from the map's commit can (edgeRule), unless the order itself can be
// worked out and those that act start in it as they did (inOrder, schedule.go).
// Where it links more than one package anew, each is asked what it does at start.
// A package outside the workspace is judged by its source, with all it brings,
// and the order by what starts later for it (outside.go). Of the initialisers
// that run code, one that makes its value
// by the listed calls of a pure one (besideListed) picks at most the
// cheapest test of the binary: it acts on nothing else, and where it may
// fail it fails alike in every test.
//
// That is what the imported package does. The importing one runs at start
// too, and may do so otherwise for the import. A value it makes there for the
// first time, or for the last, gives it a place in the order or takes it
// (importerDelta). An initialiser that may fail by what the import brought, of
// the package or of one that imports it, picks the cheapest test of the binary
// (mayFail); so does one of a test file that gained an import (testRefs). One
// that calls, and an init function, are judged as any that changed is, and
// where the import took a name the file held before, so are those that kept
// their text (GoChange.File).
//
// A test file's first import of a package (testImport) is linked anew into
// one binary, its own package's. There a closure of any number of packages
// is judged, a pure initialiser (pure.go) that calls no function of the
// workspace is no reason, and the order is kept where no package that was
// there can start between the test file's package and the last of the new
// ones (testOrder). A package that the binary links already runs nothing
// more, but the test file's package now starts after it: the order is kept
// where it did before (testWaits). So it is for an import that went, of a
// package that stays in the binary, where the test file's package still
// waits for it (testLeft). Where the order can be worked out, neither matters but
// for two packages that act at start and change places (inOrder, schedule.go).
//
// An import of a package that a binary links already, one that goes from a
// file that is no test file, and a package that gets something to run at start
// or has nothing left to run are judged in startorder.go.
//
// An init function that only registers into a listed registry
// (Registries, registryOnly) is seen only by the tests that executed the
// registry's readers: it picks them, and the cheapest test of each binary
// that links the package as a start probe. Where the entries of the registry
// act only for a caller that names one, a new entry is judged in oncall.go.
//
// All of it says what a change can do to a test today, and the gate asks no
// more. A recording that carries the tests it does not pick (Input.Carries)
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
	// into one binary, by "<tree> <binary's package> <imported path>".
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
	// failing are the initialisers that may fail at start by what an importer
	// makes of its import, and that the rule Live lets through (mayFail), by
	// the importer's directory and the one of their package.
	failing map[string]map[string]string
	// was are the counted files of each package a Go file of which changed
	// since the map's commit, as the tree before the change has them
	// (countedAt), by "<tree> <directory>"; changed are those packages, nil
	// until they are asked for.
	was     map[string][]countedFile
	changed map[string]bool
	// walks are what the source of a tree shows a package to wait for, by
	// "<tree> <directory>" (packageWalk) and, for the package of a test
	// file, "<tree> test <directory>", an external test package's with
	// "_test" (testWalk); joined say why the map's list of what the test
	// binary of a package links may be of more than one build, by
	// "<tree> <directory>" (joinedLinks).
	walks  map[string]map[string]bool
	joined map[string]string
	// decides says of a directory whether the go.mod in it decides what the
	// tests are built from in one of the two trees (decidesLinks), nil until it
	// is asked for.
	decides func(dir string) bool
	// moved are the judgements of what an import of a package outside the
	// workspace has start later, by "<tree> <importer> <binary's package>"
	// (firstOutside), and those of startOrder, by what was asked first
	// (toldOnce).
	moved map[string]string
	// modules say why a package may read which modules a binary is built from,
	// "" where it does not, by its directory (modulesTold).
	modules map[string]string
	// former are what each package that changed since the map's commit did at
	// start before the change (factsBefore), by "<tree> <directory>"; steady what
	// the files of each package have in common in every tree, by directory; and
	// surely what a package surely waits for by those (surely, surelyTests).
	former map[string]*startFacts
	steady map[string]steadyFiles
	surely map[string]startWalk
	// places are what startsBefore asks of a package, by "<tree> <import path>"
	// (placeOf), and versions the versions of each file that counted read, by its
	// path (countedOnce).
	places   map[string]startPlace
	versions map[string][]countedVersion
	// gathered are the test binaries whose packages outside the workspace were
	// asked for all at once, and asked those packages, by import path
	// (outsideAtHand). atHand says of each that was asked for by itself whether
	// the source has it (packageAt), hasGo of a directory whether the tree under
	// test has a Go file there (hasGo), and keys are the names by which the linker
	// orders the packages (keyOf), by import path too.
	gathered, asked map[string]bool
	atHand, hasGo   map[string]bool
	keys            map[string]string
	// builds are the ways in which the tests may be built (testBuilds). starters
	// are the packages of the test binaries as their order asks for them
	// (starterOf), and starts what a tree holds of each, by "<tree> <import path>"
	// (startOf); laid the names a package declares, by "<tree> <directory>"
	// (laidIn), acting what a package does at start (actsAtStart), and orders what
	// the order of a binary tells, by "<tree> <binary's package>" (inOrder).
	builds   []testBuild
	starters map[starterKey]*starter
	starts   map[string]startAt
	laid     map[string]*laidNames
	acting   map[starterKey]startAct
	orders   map[string]startsTold
	// sources are the files that code is generated from and that each tree has
	// otherwise than the map's commit (changedSources), and protos and typed what
	// its proto files and its configs of sqlc say of the code generated from them
	// (protoTree, sqlcPackages), by "<tree>". made is what each generated package
	// imports there, by "<tree> <directory>" (madeCode), and madeUsers are those
	// that a changed source may have import a package, by its import path, for the
	// tree before the change and the one after it (madeUsers).
	sources   map[string]*changedSources
	protos    map[string]*protoTree
	typed     map[string]*sqlcPackages
	made      map[string]*madeCode
	madeUsers map[string]map[string][]string
	// modulesLanded says whether a landing since the map's commit may have moved
	// what the tests are built from (listTold), nil until it is asked for.
	// landings are what the landings did to the imports of the packages
	// (landedImporters), nil until then too, bases how the binary of each test
	// package at the change's base differs from the one that the map lists, and
	// brought the tests whose binary links a package since a landing alone, by the
	// package's directory (baseLinks, linkersOf).
	modulesLanded *bool
	landings      *landedImporters
	bases         map[string]*baseLinks
	brought       map[string][]int
	// refused says why the setting of a registry whose entries act on call
	// does not hold, by "<package> <variable>" (refusedOnCall). By directory,
	// entries are what a package linked anew registers (entriesOf), files the Go
	// files of a package (goFilesOf), and code what entryWalk asks of them.
	refused map[string]string
	entries map[string]entries
	files   map[string][]parsedFile
	code    map[string]*entryCode
}

func newStartState() *startState {
	return &startState{
		facts: map[string]*startFacts{}, counted: map[string][]countedFile{}, g0: map[string][]countedFile{},
		closures: map[string]closureJudgement{}, deps: map[string]depWalk{}, kept: map[string]string{},
		deltas: map[string]importerDelta{}, edges: map[string]string{}, was: map[string][]countedFile{}, walks: map[string]map[string]bool{}, joined: map[string]string{}, failing: map[string]map[string]string{}, moved: map[string]string{}, modules: map[string]string{},
		former: map[string]*startFacts{}, steady: map[string]steadyFiles{}, surely: map[string]startWalk{}, places: map[string]startPlace{}, versions: map[string][]countedVersion{},
		gathered: map[string]bool{}, asked: map[string]bool{}, atHand: map[string]bool{}, hasGo: map[string]bool{}, keys: map[string]string{}, bases: map[string]*baseLinks{},
		starters: map[starterKey]*starter{}, starts: map[string]startAt{}, laid: map[string]*laidNames{}, acting: map[starterKey]startAct{}, orders: map[string]startsTold{},
		sources: map[string]*changedSources{}, protos: map[string]*protoTree{}, typed: map[string]*sqlcPackages{}, made: map[string]*madeCode{}, madeUsers: map[string]map[string][]string{},
		refused: map[string]string{}, entries: map[string]entries{}, files: map[string][]parsedFile{}, code: map[string]*entryCode{},
	}
}

// startFacts is what one package of the tree under test does at start.
type startFacts struct {
	// imports are the import paths of all its Go files, of every build,
	// sorted; readable is false when it has none or one does not parse,
	// and imports are then not all it imports.
	imports  []string
	readable bool
	// held is set where the tree before the change has a file of it
	// (factsBefore).
	held bool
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
	// acts is why, but that an initialiser is a reason only where it is
	// not pure (pure.go) or calls a function of the workspace: every test
	// of the binary then executes that function as it starts, and the
	// records of those not picked, which the next map carries, would not
	// say so. A later change that has it act would not reach them. fails is
	// set when an initialiser that is no such reason may still fail.
	acts  string
	fails bool
}

// placeless reports whether the package surely has no place in the order the
// packages start in (orderKept).
func (f *startFacts) placeless() bool { return f.bare && f.why == "" }

// closureJudgement is what a first-time import links anew into one binary:
// the packages, and why that may act at start ("" when it does not).
// linked says, where it may, that the binary linked the imported package
// before: only the order its packages start in may then differ (testImport).
type closureJudgement struct {
	members []string
	why     string
	linked  bool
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

// countedVersion is what counted says of one version of a file, whose text src is.
type countedVersion struct {
	src  []byte
	file countedFile
	ok   bool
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
// may fail at start (startFacts.probe), or where the package itself, or one of
// the binary that imports it, has an initialiser that may fail there by what
// the import brought (mayFail), else none, but for the one the next map may
// need (relink).
func (s *selection) newImport(file, imported string) bool {
	dir := path.Dir(file)
	reason := "its binary links the package " + dir + ", which imports " + imported + " for the first time in " + file
	picked := false
	// quiet are the places of the tests of each quiet binary, and entering
	// those of a binary into which the import only brings entries of the
	// registries into (entersAnew).
	binaries, quiet := map[string]bool{}, map[string][]int{}
	var entering []int
	var into []Registry
	keeper := ""
	inner, _ := s.in.Config.PackageDir(imported)
	for _, at := range s.linkersOf(dir) {
		binary := s.in.Map.Tests[at].Package
		binaries[binary] = true
		// A binary that links the imported package already runs its
		// initialisation; one the map cannot answer for runs.
		links, known := s.linksBefore(at, imported)
		if links && known {
			continue
		}
		_, listed := s.ix.linked[binary]
		if !known || !listed {
			picked = s.pick(at, reason) || picked
			continue
		}
		why, j := s.firstLink(at, file, imported)
		if why != "" {
			if touched, ok := s.entersAnew(at, file, imported); ok {
				s.withhold(func() bool { return s.pick(at, reason+": "+why) })
				entering, into = append(entering, at), touched
				continue
			}
			picked = s.pick(at, s.forCause(reason, reason+": "+why)) || picked
			continue
		}
		quiet[binary], keeper = append(quiet[binary], at), j
		s.linksAnew(at, file, imported)
	}
	picked = s.pickEntering(entering, into, dir, imported, reason) || picked
	// still counts the quiet binaries of which no test is picked.
	still := 0
	for _, binary := range sortedKeys(mapKeys(quiet)) {
		probe := ""
		anew := s.newlyLinked(quiet[binary][0], imported).members
		if failing := s.mayFail(dir, quiet[binary][0]); slices.ContainsFunc(anew, func(member string) bool { return s.startFacts(member).probe }) {
			probe = "what that links anew makes its values at start by calls that act on nothing else, and that may fail there alike in every test of the binary"
		} else if failing != "" {
			probe = "what that links anew does nothing at start, but by what it brings the initialiser of " + failing + " may fail there, alike in every test of the binary"
		} else {
			still++
			continue
		}
		if at := s.cheapest(quiet[binary]); at >= 0 {
			picked = s.pick(at, reason+": "+probe+": the cheapest test of its binary") || picked
		}
	}
	if still > 0 {
		order := "(" + imported + " starts before " + keeper + " in the linker's order, " + dir + " waits for " + keeper + ", and " + keeper + " waits for every import of " + imported + ")"
		switch keeper {
		case "":
			order = "that matters (what acts at start does so in the order it did)"
		case dir:
			order = "(" + imported + " starts before " + dir + " in the linker's order, and " + dir + " waits for every import of " + imported + ")"
		case inner:
			order = "(" + imported + " imports nothing and gives no variable a value, so it has no place in the linker's order)"
		}
		s.notes = append(s.notes, file+" imports "+imported+" for the first time: what that links anew does nothing when a process starts (no init function, no initialiser that can act or fail, no link directive, no cgo, no file but Go), and no package starts in another order "+order+": no test is picked for it in "+strconv.Itoa(still)+" of the "+strconv.Itoa(len(binaries))+" binaries that link "+dir)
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

// mayFail returns a package-level variable, "<name> in <file>", that the
// binary of the test at place at makes at start and whose initialiser may fail
// there by what the package in dir makes of an import it gained; "" where
// there is none (failsBy).
func (s *selection) mayFail(dir string, at int) string {
	failing := s.failsBy(dir)
	for _, user := range sortedKeys(mapKeys(failing)) {
		if links, _ := s.ix.links(at, s.in.Config.ImportPath(user)); links {
			return failing[user]
		}
	}
	return ""
}

// failsBy returns the initialisers of the tree under test that may fail when a
// process starts though they neither call nor receive (inertStrict, inert): an
// index, a slice, a field of a pointer, a type assertion, a key that may not
// hash. The rule Live lets these through, and one may read what a first-time
// import of the package in dir brought. So it counts where its own declaration
// is of that package and differs from the map's commit (importerDelta), and
// where it names a declaration that counts, directly or through others, in the
// same package or in one that imports it: var third = all[at] keeps its text
// while the constant at becomes one of the package imported. Of each package
// that has one the first by name is returned, by the package's directory.
func (s *selection) failsBy(dir string) map[string]string {
	if failing, ok := s.start.failing[dir]; ok {
		return failing
	}
	failing := map[string]string{}
	s.start.failing[dir] = failing
	// names are the declarations that count, by the directory of their
	// package. The map does not say who imports it since the map's commit.
	names := map[string]map[string]bool{dir: maps.Clone(s.importerDelta(dir).names)}
	var landed []string
	for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
		if strings.HasSuffix(c.Path, ".go") && !strings.HasSuffix(c.Path, "_test.go") {
			landed = append(landed, path.Dir(c.Path))
		}
	}
	for queue := []string{dir}; len(queue) > 0; queue = queue[1:] {
		from := queue[0]
		importPath := s.in.Config.ImportPath(from)
		for _, user := range sortedSet(slices.Concat([]string{from}, s.ix.importers[from], landed)) {
			grew := false
			for _, file := range s.in.Source.GoFiles(user) {
				src := s.in.Source.New(file)
				if user != from && !bytes.Contains(src, []byte(importPath)) || !mentions(src, names[from], nil) {
					continue
				}
				// The files of a package may not agree on its name, where one
				// is a program that no build takes.
				pkg := cmp.Or(s.clauseOf(from, false), path.Base(from))
				if user == from {
					if file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.PackageClauseOnly); err == nil {
						pkg = file.Name.Name
					}
				}
				uses, _ := FindUses(src, importPath, pkg, user == from, names[from], nil)
				for _, name := range uses.Decls {
					if names[user] == nil {
						names[user] = map[string]bool{}
					}
					grew = grew || !names[user][name]
					names[user][name] = true
				}
			}
			if grew {
				queue = append(queue, user)
			}
		}
	}
	for user, named := range names {
		known := s.resolver(user, false)
		for _, file := range s.in.Source.GoFiles(user) {
			src := s.in.Source.New(file)
			if !mentions(src, named, nil) {
				continue
			}
			read, ok := readGo(src, known)
			if !ok {
				continue
			}
			for key := range read.vars {
				which := varName(key) + " in " + file
				if read.strict[key] && !read.live[key] && named[varName(key)] && (failing[user] == "" || which < failing[user]) {
					failing[user] = which
				}
			}
		}
	}
	return failing
}

// firstLink judges what a first-time import of a package links anew into the
// binary of the test at place at: why that may act at start, "" when it does
// not, and then the package that keeps the order the packages start in
// (orderKept), "" where the order itself tells that what acts keeps its place
// (inOrder), and for a package outside the workspace (firstOutside).
//
// Where no package keeps the order, or another import that the change brought
// may move the importer (edgeRule), that is asked of the order itself. It says
// nothing of an import that went (lostEdge): a package that the binary may no
// longer link does nothing at start any more.
func (s *selection) firstLink(at int, file, importPath string) (why, keeper string) {
	closure := s.newlyLinked(at, importPath)
	if closure.why != "" {
		return closure.why, ""
	}
	importer, binary := path.Dir(file), s.in.Map.Tests[at].Package
	imported, ok := s.in.Config.PackageDir(importPath)
	if !ok {
		return s.firstOutside(importer, binary, closure.members), ""
	}
	keeper, moves := s.linkMoves(importer, imported, closure.members)
	if moves == "" {
		return "", keeper
	}
	if why := s.inOrder(binary, later, func() string { return moves }); why != "" {
		return why, ""
	}
	if why := s.lostEdge(importer); why != "" {
		return why, ""
	}
	return s.modulesTold(binary, closure.members), ""
}

// linkMoves says why the packages of a binary may start in another order for a
// first-time import of the package in dir imported by the one in dir importer,
// which links members anew, as far as no order is worked out: "" where the
// package keeper keeps it (orderKept), and no other import of the importer
// changes it (edgeRule).
func (s *selection) linkMoves(importer, imported string, members []string) (keeper, why string) {
	if len(members) > 1 {
		return "", "it links more than one package anew"
	}
	keeper, kept := s.orderKept(importer, imported)
	switch value := s.importerDelta(importer).value; {
	case kept:
		return keeper, s.edgeRule(importer, imported)
	case value != "" && s.startFacts(imported).placeless():
		return "", moved + importer + " may get its place in it, or lose it, for " + value + " changes the value of a variable, which may have to be made at start"
	}
	return "", moved + "no package that " + importer + " waits for starts after " + imported + " in the linker's order and waits for every import of it"
}

// newlyLinked judges what a first-time import of a package links anew into
// the binary of the test at place at (linkedAnew), each package of it by what
// does nothing at start (startFacts.why).
func (s *selection) newlyLinked(at int, imported string) closureJudgement {
	key := strings.Join([]string{s.treeName(true), s.in.Map.Tests[at].Package, imported}, " ")
	if judged, ok := s.start.closures[key]; ok {
		return judged
	}
	links := func(importPath string) bool {
		links, known := s.linksBefore(at, importPath)
		return links && known
	}
	judged := s.linkedAnew(links, imported, func(facts *startFacts) string { return facts.why })
	s.start.closures[key] = judged
	return judged
}

// linkedAnew returns the packages a first-time import of a package links
// anew into a binary: imported and every package it imports, directly or
// through others, that the binary does not link yet (links), every file of
// every build followed, and of a package outside the workspace those of the
// tests' own. The closure may act at start (why) when the source of a package
// of it is not at hand (packageAt) or does something at start by acts; the
// walk ends there.
func (s *selection) linkedAnew(links func(importPath string) bool, imported string, acts func(*startFacts) string) closureJudgement {
	var judged closureJudgement
	seen := map[string]bool{imported: true, "unsafe": true}
	for queue := []string{imported}; len(queue) > 0; queue = queue[1:] {
		inner, ok := s.packageAt(queue[0])
		if !ok {
			judged.why = queue[0] + " is no package of the workspace, and the binary does not link it yet"
			break
		}
		judged.members = append(judged.members, inner)
		facts := s.startFacts(inner)
		if judged.why = acts(facts); judged.why != "" {
			break
		}
		for _, next := range facts.imports {
			if !seen[next] {
				seen[next] = true
				if !links(next) {
					queue = append(queue, next)
				}
			}
		}
	}
	return judged
}

// testImport judges an import that a test file of the package in dir gained:
// what it links anew into the test binary of the package (linkedAnew), and
// why the import may act on a test that does not name it, "" when it does
// not. external says that the file is of the package's external test
// package, whose files the go command builds as a package of their own into
// the same binary.
//
// An import that the test file's package waited for already, through
// another of its files or another package, changes nothing, nor does one of
// unsafe, which holds no code. One that the binary links and that package
// did not wait for runs nothing more, but it makes the package start later
// than it did: after what it imports now, and so after whatever starts
// before that. It is quiet only where no package waited for the test
// file's, which is itself new to the binary. What a package linked anew does
// at start is judged by startFacts.acts: a pure initialiser registers nothing
// and changes no state another package reads (pure.go), so that only a test
// that names the import can see what it made. Where one of them is outside the
// workspace, the order is judged by what starts later (movers). None of this
// matters where those that act at start do so in the order they did (inOrder).
func (s *selection) testImport(dir, importPath string, external bool) closureJudgement {
	if importPath == "unsafe" || s.testWalk(dir, external, true)[importPath] {
		return closureJudgement{}
	}
	importer, _ := s.testImporter(dir, external)
	linked, unknown := s.testLinks(dir, external)
	if testBinaryStd[importPath] || unknown == "" && linked[importPath] {
		if !s.importerIn(dir, external, true) || unknown == "" && s.testWaits(dir, external)[importPath] {
			return closureJudgement{}
		}
		return closureJudgement{linked: true, why: s.inOrder(dir, later, func() string { return moved + importer + " is not known to have waited for it" })}
	}
	if unknown != "" {
		return closureJudgement{why: unknown}
	}
	judged := s.linkedAnew(func(importPath string) bool { return linked[importPath] }, importPath, func(facts *startFacts) string { return facts.acts })
	switch {
	case judged.why != "":
	case !slices.ContainsFunc(judged.members, outsidePath):
		judged.why = s.inOrder(dir, later, func() string { return s.testOrder(dir, external, judged.members) })
	case !external:
		judged.why = s.inOrder(dir, later, func() string { return s.movers(dir, false, later, dir) })
	case s.importerIn(dir, true, true):
		judged.why = s.inOrder(dir, later, func() string { return s.movers(dir, true, later) })
	}
	if judged.why == "" {
		judged.why = s.modulesTold(dir, judged.members)
	}
	return judged
}

// testLinks returns the import paths that the test binary of dir linked
// before the change, by the map's list, and why that does not say, "" when it
// does; external is as testImport has it.
func (s *selection) testLinks(dir string, external bool) (linked map[string]bool, unknown string) {
	linked, listed := s.ix.linked[dir]
	if !listed || s.in.Map.Imported {
		// An imported map's lists are of the program its tests ran against.
		return nil, "the map does not say what the test binary of " + dir + " links"
	}
	return linked, cmp.Or(s.joinedLinks(dir), s.landedLinks(dir, external, linked))
}

// landedLinks says why the map's list of what the test binary of dir links
// (linked) may be of another binary than the one the change comes to, "" where
// it is not. A landing since the map's commit may have had a Go file of the
// binary import a package that the list does not hold: that one may start
// between two others. Or it took an import from one, and the package of the
// test file is not seen to wait for what that named any more (testWalk): it
// may be gone from the binary, with what it ran at start. Of a module whose
// version a landing may have moved (decidesLinks), no import is read.
func (s *selection) landedLinks(dir string, external bool, linked map[string]bool) string {
	return s.landedImports(dir, linked, s.testWalk(dir, external, true))
}

// landedImports is landedLinks by what the package of the test file is seen to
// wait for (waits); nil asks only for what may have come to the binary.
func (s *selection) landedImports(dir string, linked, waits map[string]bool) string {
	for _, c := range s.in.Since {
		of, test := path.Dir(c.Path), strings.HasSuffix(c.Path, "_test.go")
		if s.decidesLinks(c.Path) {
			return "the map does not say what the test binary of " + dir + " links since a landing after the map's commit changed " + c.Path
		}
		if !strings.HasSuffix(c.Path, ".go") || test && of != dir || !test && !linked[s.in.Config.ImportPath(of)] {
			continue
		}
		was, _ := importSpecs(s.in.Source.Old(c.Path))
		is, _ := importSpecs(s.before(c.Path))
		for _, spec := range slices.Concat(was, is) {
			came, went := !importsPath(was, spec.path), !importsPath(is, spec.path)
			if came && !linked[spec.path] || went && waits != nil && !waits[spec.path] {
				return "the map does not say what the test binary of " + dir + " links since a landing after the map's commit changed the import of " + spec.path + " in " + c.Path
			}
		}
	}
	return ""
}

// decidesLinks reports whether a landing that changed a file, which is no Go
// file, may have changed which packages a test binary links. go.work and its
// sums may, and so may the go.mod and go.sum of any module. The go command
// reads those of the modules alone that the tests are built with. But another
// module may pin a tool that generates code, which the binaries link and the
// repository does not hold: nothing shows what a new version of it writes, nor
// into which package.
//
// One does not count of which the config says that it decides merely how the
// tests run (onlyOnce), such as the pin of the selector, unless the tests are
// built with its module (workspace.Decides), at the map's commit or in the tree
// under test. Where a landing between the two changed which modules those are,
// it changed a file that counts, and where the change under test did, every
// test runs. Source.New may follow a symbolic link to such a module; Source.Old
// does not, and then every module counts.
func (s *selection) decidesLinks(file string) bool {
	if base := path.Base(file); base == "go.work" || base == "go.work.sum" {
		return true
	}
	if !moduleFile(file) {
		return false
	}
	if !s.in.Config.onlyOnce(file) {
		return true
	}
	if s.start.decides == nil {
		old, updated := workspace.Decides(s.in.Source.Old, s.in.Map.Module), workspace.Decides(s.in.Source.New, s.in.Map.Module)
		s.start.decides = func(dir string) bool { return old(dir) || updated(dir) }
	}
	return s.start.decides(path.Dir(file))
}

// before returns a Go file as the change comes to it: as the change's base
// has it or, while the landings since the map's commit are judged themselves
// (sinceBase), as the map's commit does.
func (s *selection) before(file string) []byte {
	if s.sinceBase {
		return s.in.Source.Old(file)
	}
	return s.atBase(file)
}

// atBase returns a Go file as the change's base has it, whichever pass asks.
func (s *selection) atBase(file string) []byte {
	in := func(changes []Change) bool {
		return slices.ContainsFunc(changes, func(c Change) bool { return c.Path == file })
	}
	switch {
	case !in(s.in.Since):
		return s.in.Source.Old(file)
	case s.twice[file]:
		return s.in.Source.(BaseSource).Base(file)
	case in(s.in.Changes):
		// The source does not read the base.
		return s.in.Source.Old(file)
	}
	return s.in.Source.New(file)
}

// moved starts the reason of an import that may change the order the
// packages of a test binary start in.
const moved = "the packages may start in another order: "

// testLeft says why the packages of the test binary of dir may start in
// another order once a test file no longer imports a package that the
// binary still links: the file's package then starts as soon as what it
// still waits for has. "" where it still waits for that one in the tree
// under test, and where the file was the last of its package, which the
// binary no longer holds and no other package waited for, or where those that act
// at start do so in the order they did (inOrder).
func (s *selection) testLeft(dir, importPath string, external bool) string {
	importer, _ := s.testImporter(dir, external)
	if !s.importerIn(dir, external, false) || importPath == "unsafe" || s.testWalk(dir, external, false)[importPath] {
		return ""
	}
	return s.inOrder(dir, earlier, func() string { return moved + importer + " is not known to wait for it any more" })
}

// testImporter returns the package of a test file of dir, as a reason names
// it and by its import path: the package in dir, or its external test
// package.
func (s *selection) testImporter(dir string, external bool) (name, importPath string) {
	if external {
		return dir + "_test", s.in.Config.ImportPath(dir) + "_test"
	}
	return dir, s.in.Config.ImportPath(dir)
}

// importerIn reports whether a tree has a file of the package of a test file
// of dir (testImporter). Where the one before the change has none, the
// package is itself new to the binary, and no package waited for it.
func (s *selection) importerIn(dir string, external, old bool) bool {
	return len(s.testFilesOf(dir, external, old)) > 0 || !external && slices.ContainsFunc(s.filesAtMap(dir, false), func(file string) bool {
		return s.reader(old)(file) != nil
	})
}

// testOrder says why the packages of the test binary of dir may start in
// another order once the package of a test file waits for the packages
// linked anew (members), none of which does anything at start; "" when they
// start as they did.
//
// The linker starts the packages one at a time, always the first by its key
// (initKey) among those whose imports have all started. Only the importer
// waits for a new package. Where it waited already for every other import of
// the new ones, those are ready no later than it was, and it starts once
// the last of them has: until then the linker starts, of the packages that
// were there, only such as sort before a new one. That changes the order
// only where one of them sorts after the importer, is ready before it, and
// so is none it waits for and none that waits for it. An importer that the
// binary did not hold, such as a first external test package, is itself new,
// and no package waits for it. Every claim is of the binary before the
// change (before), without the importer's other new edges (testWaits).
func (s *selection) testOrder(dir string, external bool, members []string) string {
	if !s.importerIn(dir, external, true) {
		return ""
	}
	cfg := s.in.Config
	linked, own := s.ix.linked[dir], cfg.ImportPath(dir)
	importer, at := s.testImporter(dir, external)
	key := pathToPrefix(at) + "..inittask"
	waits, anew, last := s.testWaits(dir, external), map[string]bool{}, members[0]
	for _, member := range members {
		anew[cfg.ImportPath(member)] = true
		if initKey(cfg, member) > initKey(cfg, last) {
			last = member
		}
	}
	for _, member := range members {
		for _, imp := range s.startFacts(member).imports {
			if !anew[imp] && !waits[imp] {
				return moved + member + " waits for " + imp + ", which " + importer + " is not known to wait for"
			}
		}
	}
	for _, other := range sortedKeys(linked) {
		at := pathToPrefix(other) + "..inittask"
		if at <= key || at >= initKey(cfg, last) || waits[other] {
			continue
		}
		if inner, ok := cfg.PackageDir(other); !external && ok {
			if other == own+"_test" && s.testWaits(dir, true)[own] || s.packageWalk(inner, true)[own] && s.packageWalk(inner, false)[own] {
				continue
			}
		}
		return moved + other + " sorts between " + importer + " and " + last + " in the linker's order, and neither " + importer + " is known to wait for it nor it for " + importer
	}
	return ""
}

// testWaits returns the import paths that the package of a test file of dir,
// its external test package where external is set, is sure to have waited
// for when the test binary started before the change: those the source shows
// (testWalk) and those the binary does (testLinks).
//
// What packages outside the workspace import is not read. But all the
// binary links came with the package, with its external test package, or
// with the main program of go test (mainLinks). So an external test package
// that waits for the package waits for everything the binary links but for
// what that main program does, and so does the package where the binary has
// no external test package.
func (s *selection) testWaits(dir string, external bool) map[string]bool {
	waits := maps.Clone(s.testWalk(dir, external, true))
	own, linked := s.in.Config.ImportPath(dir), s.ix.linked[dir]
	if external && waits[own] || !external && !linked[own+"_test"] {
		for importPath := range linked {
			if !s.mainLinks(importPath) {
				waits[importPath] = true
			}
		}
	}
	return waits
}

// testWalk returns the import paths that the source before the change, or
// of the tree under test where old is not set, shows the package of a test
// file of dir to wait for: those its files import that every build compiles
// (its test files and, where it is not the external one, the package's own),
// and what each waits for in turn (packageWalk). The go command builds the
// package into its test binary with its test files: an external test
// package that waits for it waits for their imports too. What waits for the
// testing package starts after every one of testBinaryStd.
func (s *selection) testWalk(dir string, external, old bool) map[string]bool {
	key := s.treeName(old) + " test " + dir
	if external {
		key += "_test"
	}
	if walk, ok := s.start.walks[key]; ok {
		return walk
	}
	var imports []string
	for _, file := range s.testFilesOf(dir, external, old) {
		if src := s.reader(old)(file); unconstrained(file, src) {
			specs, _ := importSpecs(src)
			for _, spec := range specs {
				imports = append(imports, spec.path)
			}
		}
	}
	if !external {
		for _, file := range s.countedAt(dir, old) {
			imports = append(imports, file.imports...)
		}
	}
	walk := map[string]bool{}
	for _, importPath := range imports {
		walk[importPath] = true
		if inner, ok := s.in.Config.PackageDir(importPath); ok {
			maps.Copy(walk, s.packageWalk(inner, old))
		}
	}
	if external && walk[s.in.Config.ImportPath(dir)] {
		maps.Copy(walk, s.testWalk(dir, false, old))
	}
	if walk["testing"] {
		maps.Copy(walk, testBinaryStd)
	}
	s.start.walks[key] = walk
	return walk
}

// testFilesOf returns the test files of the package in dir, or of its
// external test package where external is set, that a tree has: the one
// before the change where old is set, and the one under test where it is not.
func (s *selection) testFilesOf(dir string, external, old bool) []string {
	return slices.DeleteFunc(s.filesAtMap(dir, true), func(file string) bool {
		src := s.reader(old)(file)
		return src == nil || s.externalTest(dir, src) != external
	})
}

// packageWalk returns the import paths that the source of a tree, the one
// before the change where old is set, shows the package in dir to wait for:
// what its files import that every build compiles (counted), and what each
// package of the workspace among those waits for in turn.
func (s *selection) packageWalk(dir string, old bool) map[string]bool {
	key := s.treeName(old) + " " + dir
	if walk, ok := s.start.walks[key]; ok {
		return walk
	}
	walk := map[string]bool{}
	for queue := []string{dir}; len(queue) > 0; queue = queue[1:] {
		for _, file := range s.countedAt(queue[0], old) {
			for _, importPath := range file.imports {
				if walk[importPath] {
					continue
				}
				walk[importPath] = true
				if inner, ok := s.in.Config.PackageDir(importPath); ok {
					queue = append(queue, inner)
				}
			}
		}
	}
	s.start.walks[key] = walk
	return walk
}

// reader reads the files of the tree under test, or of the one before the
// change (before) where old is set.
func (s *selection) reader(old bool) func(file string) []byte {
	if old {
		return s.before
	}
	return s.in.Source.New
}

// treeName names a tree in the keys of startState: the one under test, or the
// one before the change (before).
func (s *selection) treeName(old bool) string {
	switch {
	case !old:
		return "new"
	case s.sinceBase:
		return "map"
	}
	return "base"
}

// countedAt returns the counted files (counted) of the package in dir as
// the tree under test has them or, where old is set, the one before the
// change: the two hold the same, but of a package a Go file of which changed
// since the map's commit.
func (s *selection) countedAt(dir string, old bool) []countedFile {
	if !old || !s.goChanged(dir) {
		return s.countedIn(dir, "")
	}
	key := s.treeName(old) + " " + dir
	if files, ok := s.start.was[key]; ok {
		return files
	}
	var files []countedFile
	for _, file := range s.filesAtMap(dir, false) {
		if was, ok := s.countedOnce(file, s.before(file)); ok {
			files = append(files, was)
		}
	}
	s.start.was[key] = files
	return files
}

// goChanged reports whether a Go file of the package in dir changed since the
// map's commit.
func (s *selection) goChanged(dir string) bool {
	if s.start.changed == nil {
		s.start.changed = map[string]bool{}
		for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
			if strings.HasSuffix(c.Path, ".go") {
				s.start.changed[path.Dir(c.Path)] = true
			}
		}
	}
	return s.start.changed[dir]
}

// joinedLinks says why the map's list of what the test binary of dir links
// may not be what every pass of the tests links, "" where it is. The list
// joins the passes (Merge), and a variant with build tags may link what the
// plain pass does not, or the reverse: what a file imports that not every
// pass builds, and that no file of every build is seen to bring (testWalk).
func (s *selection) joinedLinks(dir string) string {
	cfg := s.in.Config
	if !slices.ContainsFunc(cfg.Variants, func(v Variant) bool { return len(v.Tags) > 0 }) {
		return ""
	}
	key := s.treeName(true) + " " + dir
	if why, ok := s.start.joined[key]; ok {
		return why
	}
	files := s.filesAtMap(dir, true)
	for _, importPath := range sortedKeys(s.ix.linked[dir]) {
		if inner, ok := cfg.PackageDir(importPath); ok {
			files = append(files, s.filesAtMap(inner, false)...)
		}
	}
	// seen are the imports that files of every build bring, walked for the
	// first file that not every pass builds: most binaries hold none.
	var seen map[string]bool
	judge := func() string {
		for _, file := range files {
			// One the map's commit does not hold reads as of every build.
			src := s.in.Source.Old(file)
			if cfg.everyPass(file, src) {
				continue
			}
			if seen == nil {
				seen = maps.Clone(s.testWalk(dir, false, true))
				maps.Copy(seen, s.testWalk(dir, true, true))
				seen[cfg.ImportPath(dir)] = true
			}
			specs, _ := importSpecs(src)
			for _, spec := range specs {
				if !seen[spec.path] {
					return "the map joins what the test binary of " + dir + " links in every pass of the tests, and " + file + ", which not every pass builds, imports " + spec.path + ", which no file of every build is seen to bring"
				}
			}
		}
		return ""
	}
	why := judge()
	s.start.joined[key] = why
	return why
}

// mainLinks reports whether the main program that go test makes for every
// test binary may be what links a package into them: that program imports
// the standard library alone, so one whose path starts with no domain, and
// that every test binary of the map links.
func (s *selection) mainLinks(importPath string) bool {
	if domain(importPath) {
		return false
	}
	for _, linked := range s.ix.linked {
		if !linked[importPath] {
			return false
		}
	}
	return true
}

// externalTest reports whether a test file of the package in dir is of its
// external test package: its package clause is another than the package's,
// and ends in _test.
func (s *selection) externalTest(dir string, src []byte) bool {
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.PackageClauseOnly)
	return err == nil && strings.HasSuffix(file.Name.Name, "_test") && file.Name.Name != s.clauseOf(dir, false)
}

// startFacts reads the package in dir of the tree under test, every file
// of every build: what it imports, and why it may do something when a
// process starts, "" when it does nothing (no init function, no
// initialiser that can run code or fail, but for one that besideListed
// leaves out, no link directive, no cgo, no linked file but Go). Of a package
// outside the workspace it is every file the tests are built from, and all
// it imports, directly or through others (OutsideSource).
func (s *selection) startFacts(dir string) *startFacts {
	if facts, ok := s.start.facts[dir]; ok {
		return facts
	}
	files := s.in.Source.GoFiles(dir)
	facts := &startFacts{readable: len(files) > 0}
	parsed := map[string]*ast.File{}
	imports := map[string]bool{}
	// own is set for values that ownStart lists.
	values, own := false, false
	for _, file := range files {
		src := s.in.Source.New(file)
		tree, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution|parser.ParseComments)
		if src == nil || err != nil {
			facts.readable = false
			continue
		}
		parsed[file] = tree
		values = values || len(valued(tree)) > 0
		for _, value := range valued(tree) {
			if outsidePath(dir) && slices.Contains(ownStart[dir[1:]], value.Names[0].Name) {
				value.Values, own = nil, true
			}
		}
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
	if outsidePath(dir) {
		facts.imports, _ = s.in.Source.(OutsideSource).Outside(dir[1:])
	}
	facts.why, facts.acts, facts.fails = s.startWork(dir, files, parsed, false)
	s.start.facts[dir] = facts
	if facts.why != "" {
		facts.why, facts.probe = s.besideListed(dir, files, parsed)
	}
	facts.probe, facts.fails = facts.probe || own, facts.fails || own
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
// workspace, so that its calls are those of pureCalls, onceCalls,
// pureTypeReads and descriptorReads and conversions that cannot fail. probe is
// set when one of those left out may panic.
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
	known.uncalled = true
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
	why, _, _ = s.startWork(dir, files, parsed, false)
	return why, probe
}

// startWork says why the package in dir of the tree under test, or of the one
// before the change where old is set, its Go files as parsed (a file that does
// not parse is missing), may do something when a process starts, or why that
// cannot be told; "" when it does nothing. acts and fails are as startFacts
// has them.
func (s *selection) startWork(dir string, files []string, parsed map[string]*ast.File, old bool) (why, acts string, fails bool) {
	unknown := func(why string) (string, string, bool) { return why, why, false }
	if s.in.Config.GeneratedDir(dir) {
		// The plan's tree holds no generated code (Generated.Dirs of the
		// config), and generated code registers what it declares when a
		// process starts.
		return unknown(dir + " is generated code, which the tree under test does not hold")
	}
	if len(files) == 0 {
		return unknown(dir + " has no Go file in the tree under test")
	}
	lister, ok := s.in.Source.(DirSource)
	if !ok {
		return unknown("the directory listing of " + dir + " cannot be read")
	}
	for _, file := range lister.Files(dir) {
		if notGoSource[path.Ext(file)] {
			return unknown(dir + " holds " + file + ", which is linked but not Go")
		}
	}
	known := s.resolver(dir, old)
	// A pure initialiser may call a function of the workspace (pureFunc), but
	// not here (startFacts.acts); why asks of no function.
	known.uncalled = true
	for _, file := range files {
		tree, ok := parsed[file]
		if !ok {
			return cmp.Or(why, file+" does not parse"), file + " does not parse", false
		}
		first, does, may := fileStartWork(file, tree, known)
		why, fails = cmp.Or(why, first), fails || may
		if does != "" {
			return why, does, false
		}
	}
	return why, "", fails
}

// fileStartWork says what one file of a package does when a process
// starts: an init function, cgo, a link directive, or an initialiser that
// can run code or fail; "" for nothing. acts is the same, but that an
// initialiser counts only where it is not pure by what known says, and
// fails is set when a pure one may still fail.
func fileStartWork(file string, parsed *ast.File, known *typeResolver) (why, acts string, fails bool) {
	for _, decl := range parsed.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Name.Name == "init" {
			why = file + " has an init function"
			return why, why, false
		}
	}
	for _, spec := range parsed.Imports {
		if spec.Path.Value == `"C"` {
			why = file + " uses cgo"
			return why, why, false
		}
	}
	for _, group := range parsed.Comments {
		for _, comment := range group.List {
			for _, directive := range []string{"//go:linkname", "//go:cgo_"} {
				if strings.HasPrefix(comment.Text, directive) && !(outsidePath(file) && quietLink(parsed, comment.Text)) {
					why = file + " has a " + strings.Fields(comment.Text)[0] + " directive"
					return why, why, false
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
			if !ok || inertStrict(value, scope) {
				continue
			}
			initialiser := "the initialiser of " + value.Names[0].Name + " in " + file
			why = cmp.Or(why, initialiser+" can run code or fail at start")
			impure, may := pureInit(value, scope)
			if impure != "" {
				return why, initialiser + " is not pure: " + impure, false
			}
			fails = fails || may
		}
	}
	return why, "", fails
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
// What it says of the imports that came is about the order alone: where that can
// be worked out (inOrder), firstLink takes no more from here than what went
// (lostEdge).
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
	return s.lostEdge(importer)
}

// lostEdge is judgeEdges for the imports that the files of importer lost.
func (s *selection) lostEdge(importer string) string {
	delta, waits := s.importerDelta(importer), s.depsFrom(importer, importer, "", "").deps
	if delta.why != "" {
		return delta.why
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
	// A type that gained a method is one that differs here, as it always was:
	// whether code may see the method (methodGain) is asked of the change, or of
	// what landed, and this answer is one for both.
	newTypes.gain = nil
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
		now, ok := s.countedOnce(file, s.in.Source.New(file))
		if !ok {
			continue
		}
		if dir == importer {
			was, ok := s.countedOnce(file, s.in.Source.Old(file))
			if !ok {
				continue
			}
			now.imports = slices.DeleteFunc(slices.Clone(now.imports), func(imp string) bool { return !slices.Contains(was.imports, imp) })
			now.init = now.init && was.init
		}
		files = append(files, now)
	}
	cache[dir] = files
	return files
}

// countedOnce is counted, which parses each version of a file once for the plan:
// the trees mostly hold the same one, and more than one rule asks. The caller
// leaves the imports as they are.
func (s *selection) countedOnce(file string, src []byte) (countedFile, bool) {
	for _, was := range s.start.versions[file] {
		if bytes.Equal(was.src, src) {
			return was.file, was.ok
		}
	}
	read := countedVersion{src: src}
	read.file, read.ok = counted(file, src)
	s.start.versions[file] = append(s.start.versions[file], read)
	return read.file, read.ok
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
	if !everyBuild(file, src) {
		return countedFile{}, false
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

// everyBuild reports whether the go command builds a Go file for every
// system and processor of countedBuilds. What it says of one it says of all,
// but for what the file's name (_linux.go) or a build constraint tells: a
// text that can hold no constraint is read for the first alone, and for the
// others the name is asked for, where it can tell any.
func everyBuild(file string, src []byte) bool {
	builds := func(on [2]string, src []byte) bool {
		ctx := build.Default
		ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled, ctx.BuildTags = on[0], on[1], false, nil
		ctx.OpenFile = func(string) (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(src)), nil }
		match, err := ctx.MatchFile(path.Dir(file), path.Base(file))
		return err == nil && match
	}
	if !builds(countedBuilds[0], src) {
		return false
	}
	others := src
	if !bytes.Contains(src, []byte("+build")) && !bytes.Contains(src, []byte("go:build")) {
		if !strings.Contains(path.Base(file), "_") {
			return true
		}
		others = []byte("package p\n")
	}
	return !slices.ContainsFunc(countedBuilds[1:], func(on [2]string) bool { return !builds(on, others) })
}

// keptInit reports whether the compiler surely keeps an init function, and
// so gives its package an inittask: its body holds a call as a statement of
// its own, at the top. The compiler drops an init function whose body comes
// to nothing once dead code is cut (cmd/compile/internal/pkginit, MakeTask:
// "func init() {}", "if false { ... }", a constant or a type alone), and a
// package with nothing else to initialise then has no inittask. A call
// statement is never cut; checked with go1.27.3 for calls of functions,
// methods, generic functions, function literals, inlined empty functions
// and the builtins a statement may call. Nor is a value given to something with
// a name (log.Order = append(log.Order, "a")), where no statement stands before
// it that may have the compiler cut what follows, as a return under a constant
// condition does.
func keptInit(fn *ast.FuncDecl) bool {
	if fn.Body == nil {
		return false
	}
	certain := true
	for _, stmt := range fn.Body.List {
		switch stmt := stmt.(type) {
		case *ast.ExprStmt:
			if _, call := stmt.X.(*ast.CallExpr); call {
				return true
			}
		case *ast.AssignStmt:
			if name, ok := stmt.Lhs[0].(*ast.Ident); certain && stmt.Tok == token.ASSIGN && !(ok && name.Name == "_") {
				return true
			}
		default:
			certain = false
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
	oldSrc, newSrc := s.in.Source.Old(c.Path), s.judged(c.Path)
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
		if refused := s.refusedOnCall(r); refused != "" {
			return nil, "its binary links the package " + dir + ", whose init function in " + c.Path + " registers into " + r.Var + ": " + refusal(r, refused), false
		}
		if key := s.readerLost(r); key != "" {
			return nil, "its binary links the package " + dir + ", whose init function in " + c.Path + " registers into " + r.Var + ", whose reader " + key + " the map does not hold", false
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
// without "...", whose arguments cannot fail (registryArg; for a registry
// whose entries act on call a composite literal of such values as well, by
// inertStrict). ok is false for any other statement.
func registryCall(stmt ast.Stmt, dir string, scope initScope, cfg *Config) (int, bool) {
	expr, ok := stmt.(*ast.ExprStmt)
	if !ok {
		return 0, false
	}
	call, ok := expr.X.(*ast.CallExpr)
	if !ok || call.Ellipsis.IsValid() {
		return 0, false
	}
	at := slices.IndexFunc(cfg.Registries, func(r Registry) bool {
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			return dir == r.Package && slices.Contains(r.Writers, fun.Name)
		case *ast.SelectorExpr:
			q, ok := fun.X.(*ast.Ident)
			return ok && slices.Contains(r.Writers, fun.Sel.Name) && importNamed(scope.imports, q.Name) == cfg.ImportPath(r.Package)
		}
		return false
	})
	if at < 0 || slices.ContainsFunc(call.Args, func(arg ast.Expr) bool {
		return !registryArg(arg, scope) && !(cfg.Registries[at].OnCall && scope.inert(arg, nil))
	}) {
		return 0, false
	}
	return at, true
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
// cheapest test of each binary shows, except at the levels
// registration=readers and on-call, where that probe is withheld (withhold).
//
// Of a registry whose entries act on call the tests that look at the entries
// are picked beside them, at every level (pickLookers). At the level
// registration=on-call an init function that only gained entries (cameTo)
// reaches no reader's test of such a registry for being one: the probes stay
// for it, and one more for each reader (pickReaderProbes).
func (s *selection) pickRegistry(c Change, touched []Registry) bool {
	dir, into := path.Dir(c.Path), "into which the init function of "+c.Path+", new or changed, only registers"
	came := cameEntries{}
	if slices.ContainsFunc(touched, func(r Registry) bool { return r.OnCall }) {
		if came = s.cameTo(c); came.more != "" {
			into += " (what came may act as the program starts: " + came.more + ")"
		}
	}
	onCall := s.narrowed(RuleRegistration, levelOnCall)
	reached, probed := false, !onCall && !s.narrowed(RuleRegistration, levelReaders)
	for _, r := range touched {
		if r.OnCall {
			reached = s.pickLookers(r, into, "") || reached
		}
		if onCall && r.OnCall && came.only && came.more == "" {
			s.withhold(func() bool { return s.pickReadersOf(r, into, "") })
			reached, probed = s.pickReaderProbes(r, dir, into) || reached, true
			continue
		}
		reached = s.pickReadersOf(r, into, "") || reached
	}
	if !probed {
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
			s.standsForOthers(best)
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
