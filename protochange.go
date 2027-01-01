// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/forgecart/test-impact/internal/protofile"
)

// Which tests a changed proto file reaches.
//
// It reached every test that executed code generated from it, whichever
// message changed. A program that asks its generated messages for their
// descriptors as it starts executes some of every file, so a value more in one
// enum reached nearly every end-to-end test.
//
// Now the two versions of the file are held against each other, statement by
// statement (protofile.Compare), and the file reaches:
//
//   - the tests that executed code generated for a message, an enum or a
//     service that changed, came or went, or for one that holds such a one, to
//     the end: a message with a field, a oneof or a map of it, or in which it
//     is declared, in this file or in one that imports it, an rpc that takes
//     or returns it, and either of them whose option names it in a text, as the
//     rule of a validator does (protofile.Holders). A message is handled by its
//     holder's code too, and an enum's values are read through the message
//     that holds them, without a call of the enum's own code;
//   - the tests that read its descriptor by its variable (descriptorReaders);
//   - of the other tests that executed code generated from it, or from another
//     proto file that the change touches, and of those of a package where a
//     helper of the test files reads the descriptor of one, the ones that can
//     meet what changed without executing its code (protoreach.go), and those
//     whose record is older than the code they run, which does not say what
//     they execute by now (stale; at the level stale=came such a record is
//     trusted, as for a key of a keyed file);
//   - where none of a binary runs that may not be built any more, one test
//     that shows whether it is (compileProtos).
//
// The other tests cannot tell the two versions apart. What a generator writes
// for one message into the code of another of the same file is the raw
// descriptor, which all of them share and which is read when the process
// starts, and the places in its lists: what asks for either is found by the
// third rule. A message that crosses to a process no recording follows is
// written or read in the recorded one by the message's own code: the wire
// changes for no test that did not execute it, but for one that writes the
// message by hand, whose call the third rule finds. And a function that went by
// another name is one of those that no declaration of the file explains, which
// count as changed (protogo.go).
//
// Every test that executed code generated from the file runs, as before, and
// every one of a package where such a helper stands, where that cannot be shown
// (protoChange.whole says why):
//
//   - the file came, went or does not parse, or what changed says something of
//     all of it: its syntax, its package, an import, an option, an extension
//     (protofile.Compare);
//   - an extension is of what changed, or holds it;
//   - a name that came is one that another file registers too, which fails
//     every process at its start;
//   - a file that imports it does not parse, or hands on all it declares
//     (import public), or the files of the tree cannot be listed;
//   - a landing changed the file since the map's commit, and the change's base
//     cannot be read; or code that landed since then can meet what changed,
//     which no record shows (landedSight);
//   - the generated code is part of what one test process builds for the
//     others (Shared), or a generator nobody knows wrote some that runs as the
//     process starts, and may note anything of the file there;
//   - the map is imported, whose tests run code that no recording follows.
//
// A change in comments and spacing alone changes no code that runs and no
// descriptor, which holds no comment: it reaches the tests that opened the
// file (change), and of those that executed code generated from it the ones
// that read what was generated as a text (textReaders).
//
// None of this reads the generated code. A repository may commit it, and then
// its changed Go files are judged as any others are: the raw descriptor in them
// is read as a process starts, and reaches every binary that links the package.
// Or a job may make it, and then the map holds the functions of the code made at
// the map's commit and nothing in the tree has them. So a function is told by
// its name alone, and by the declarations of the file at the map's commit and
// now: whichever of the two the map was recorded with, its function is found.

// protoChange is what a changed proto file does to the code generated from it.
type protoChange struct {
	// file is the proto file, dir the directory its Go code goes to, and pkg
	// the name in that package's clause.
	file, dir, pkg string
	// whole says why every test that executed code generated from it runs, ""
	// where only those that what changed reaches do; same is set where nothing
	// changed but comments.
	whole string
	same  bool
	// change is what differs, names are the names of the messages and the enums
	// that changed or hold one that did, and files the versions of the file and
	// the ones that import it, with the declarations of each that are among
	// them (protofile.Holders).
	change protofile.Comparison
	names  map[string]bool
	files  map[string][]protofile.File
	held   map[string]map[string]bool
	// every are the versions of every proto file of the tree, dirs the
	// directories their Go code goes to, and holds those of what changed or
	// holds it, each with the name in the package's clause.
	every       map[string][]protofile.File
	dirs, holds map[string]string
	// funcs are the recorded functions generated for them, each with the proto
	// file it is of.
	funcs map[int]string
	// sources are what the search for other code that can meet them shares
	// between the levels of a plan (protoreach.go), places what that for code
	// which has the file at hand does (protohand.go), and readers the tests that
	// read the file's descriptor by its variable, by package directory
	// (descriptorReaders).
	sources *protoSources
	places  []*protoSources
	readers map[string]descriptorTests
	// passes are the functions that have the file at hand by no list of the
	// registry's files (inHand.passes).
	passes map[string]bool
	// declares is set where only what the file declares is held against what it
	// did (asDeclared).
	declares bool
}

// descriptorTests are the tests of a package that read a descriptor, each with
// how, or why every one may. helper is set where a declaration of its test
// files that is no test function reads it, and says so.
type descriptorTests struct {
	all, helper string
	tests       map[string]string
}

// protoFile: a changed proto file code is generated from (ProtoSource) reaches
// the tests that executed the code generated for what changed in it, those
// that can meet that otherwise, and those that read its descriptor. Where its
// go_package names no directory of the workspace, nothing says which code it
// makes, and every test runs. judged is false where the map holds no code
// generated from it, so that nothing says who uses it.
func (s *selection) protoFile(c Change, plan *Plan) (reached, judged bool) {
	src := s.judged(c.Path)
	if src == nil {
		src = s.in.Source.Old(c.Path)
	}
	gen, pkg, ok := goPackage(src, s.in.Config)
	if !ok {
		plan.Full = append(plan.Full, c.Path+" changed: a proto file whose go_package names no directory of the workspace")
		return true, true
	}
	every := s.generatedFuncs(c.Path, gen)
	judged = len(every) > 0
	of := s.protoChange(c.Path, gen, pkg)
	s.protoReads = append(s.protoReads, protoRead{of, every})
	if of.same {
		return s.textReaders(of, every), judged
	}
	if of.whole != "" {
		reached = s.byExecution(func() bool {
			return s.pickFuncs(every, func(key string) string {
				return "executed " + show(key) + ", generated from " + c.Path + ", which changed"
			})
		})
		return s.descriptorReaders(of) || reached, judged
	}
	what := of.what()
	for _, at := range slices.Sorted(maps.Keys(of.funcs)) {
		key, from := s.in.Map.Funcs[at], c.Path+", which changed in "+what
		if of.funcs[at] != c.Path {
			from = of.funcs[at] + ", which holds what changed in " + c.Path + " (" + what + ")"
		}
		reached = s.byExecution(func() bool {
			return s.pickFuncs([]int{at}, func(string) string { return "executed " + show(key) + ", generated from " + from })
		}) || reached
		if !s.ix.sometimes[at] {
			continue
		}
		// Another test of the file may execute it the next time.
		spread := func() bool {
			return s.pickFuncs(every, func(other string) string {
				return "executed " + show(other) + ", generated from " + c.Path + ", which changed in " + what + ", and " + show(key) + ", generated for that, is one a test executes in one run and not in another"
			})
		}
		if s.narrowed(RuleSometimes, levelFunction) {
			s.withhold(spread)
		} else {
			reached = spread() || reached
		}
	}
	// The others are asked once every changed file is read (meetProtos).
	return s.descriptorReaders(of) || reached, judged
}

// protoRead is a changed proto file as protoFile judged it, with the functions
// generated from it.
type protoRead struct {
	of    *protoChange
	every []int
}

// what names what changed in a proto file.
func (of *protoChange) what() string {
	return strings.Join(slices.Sorted(maps.Keys(of.change.Changed)), ", ")
}

// protoChange works out what a changed proto file does to the code generated
// from it, once for all the levels of a plan. The selection of stale, which
// asks which records are older than their code, asks at the widest: every
// record that holds code of the file is, unless comments alone landed.
func (s *selection) protoChange(file, dir, pkg string) *protoChange {
	return once(s, "proto file", Change{Path: file}, func() *protoChange {
		of := newProtoChange(file, dir, pkg)
		of.whole = s.readProtoChange(of)
		switch {
		case s.sinceBase:
			of.whole = "a record that holds code of it is older than that code"
		case of.whole != "":
			s.note(file + " changed: every test that executed code generated from it runs: " + of.whole)
		}
		return of
	})
}

func newProtoChange(file, dir, pkg string) *protoChange {
	return &protoChange{file: file, dir: dir, pkg: pkg, names: map[string]bool{}, files: map[string][]protofile.File{}, dirs: map[string]string{}, holds: map[string]string{}, funcs: map[int]string{}}
}

// asDeclared returns a changed proto file as the tests are asked that executed none
// of the code generated from it: the same, but for one that is judged as a whole
// for no other reason than that it is new or that it imports other files than it
// did, of which such a test sees no more than what the file declares by now and
// did not, or otherwise.
func (s *selection) asDeclared(of *protoChange) *protoChange {
	if of.whole == "" {
		return of
	}
	return once(s, "proto file's declarations", Change{Path: of.file}, func() *protoChange {
		apart := newProtoChange(of.file, of.dir, of.pkg)
		apart.declares = true
		apart.whole = s.readProtoChange(apart)
		return apart
	})
}

// readProtoChange reads the versions of a changed proto file into of, and says
// why every test that executed code generated from it runs, "" where only
// those that what changed reaches do.
func (s *selection) readProtoChange(of *protoChange) (whole string) {
	old, updated := s.in.Source.Old(of.file), s.judged(of.file)
	switch {
	case old == nil && !of.declares:
		return "it is new since the map's commit"
	case updated == nil:
		return "it is gone"
	}
	is, ok := protofile.Parse(updated)
	if !ok {
		return "it cannot be read"
	}
	if !s.sinceBase && !s.twice[of.file] && slices.ContainsFunc(s.in.Since, func(c Change) bool { return c.Path == of.file }) {
		return "it changed before the change too, and the change's base cannot be read"
	}
	versions := []protofile.File{is}
	of.change = protofile.NewComparison()
	// What a landing changed since the map's commit and the change took back is
	// the change's too: it differs from the base, and not from the map's commit.
	for _, src := range s.former(of.file) {
		was, ok := protofile.Parse(src)
		if src == nil && of.declares {
			was, ok = is.Undeclared(), true
		} else if src == nil || !ok {
			return "a version of it cannot be read"
		}
		versions = append(versions, was)
		if of.declares {
			of.change.Add(protofile.Compare(was.WithoutImports(), is.WithoutImports()))
		} else {
			of.change.Add(protofile.Compare(was, is))
		}
	}
	if of.change.Whole != "" {
		return of.change.Whole
	}
	of.files[of.file], of.holds[of.dir] = versions, of.pkg
	if of.same = of.change.Same(); s.sinceBase {
		return ""
	}
	if of.same {
		// The others are read for what the code generated from them is called.
		s.readImporters(of, is, versions[1:])
		return ""
	}
	if s.in.Map.Imported {
		return "the map is imported, and its tests run code no recording follows"
	}
	for _, f := range versions {
		for _, d := range f.Declared() {
			if of.change.Changed[d.Name()] {
				of.names[d.Path[len(d.Path)-1]] = true
			}
		}
	}
	if whole := s.readImporters(of, is, versions[1:]); whole != "" {
		return whole
	}
	of.held = protofile.Holders(of.files, of.names)
	for _, file := range slices.Sorted(maps.Keys(of.files)) {
		if slices.ContainsFunc(of.files[file], func(f protofile.File) bool { return f.Extends(of.names) }) {
			return "an extension of " + file + " is of what changed, or holds it"
		}
		if whole := s.generatedFor(of, file); whole != "" {
			return whole
		}
	}
	return ""
}

// readImporters reads the proto files that import the changed one, or name what
// it declares in the text of an option, directly or through others, in the tree
// under test: what one held before, and no more, is a change of its own. It says
// why what changed cannot be followed: one that does not parse, or a name that
// came (is against before) that another file has too.
func (s *selection) readImporters(of *protoChange, is protofile.File, before []protofile.File) (whole string) {
	lister, ok := s.in.Source.(ListSource)
	var listed []string
	if ok {
		listed, ok = lister.List()
	}
	if !ok {
		return "the files of the tree cannot be listed"
	}
	came := map[string]bool{}
	for _, name := range is.Registers() {
		came[name] = true
	}
	for _, f := range before {
		for _, name := range f.Registers() {
			delete(came, name)
		}
	}
	of.every, of.dirs[of.file] = map[string][]protofile.File{of.file: of.files[of.file]}, of.dir
	texts := map[string]string{}
	for _, file := range slices.Sorted(slices.Values(listed)) {
		if file == of.file || !s.in.Config.ProtoSource(file) {
			continue
		}
		src := s.in.Source.New(file)
		f, ok := protofile.Parse(src)
		if !ok {
			return file + " cannot be read"
		}
		of.every[file], texts[file] = []protofile.File{f}, f.Texts()
		if dir, _, ok := goPackage(src, s.in.Config); ok {
			of.dirs[file] = dir
		}
		for _, name := range f.Registers() {
			if came[name] {
				return "it came to declare " + name + ", as " + file + " does"
			}
		}
	}
	for queue := []string{of.file}; len(queue) > 0; queue = queue[1:] {
		// A text with a letter that is written by its number may have any name.
		names := []string{`\`}
		for _, f := range of.every[queue[0]] {
			names = append(names, f.Registers()...)
		}
		for _, file := range slices.Sorted(maps.Keys(of.every)) {
			f := of.every[file][0]
			// A file is imported by its path from one of the directories the
			// generator was given.
			at := slices.IndexFunc(f.Imports, func(name string) bool { return strings.HasSuffix("/"+queue[0], "/"+name) })
			switch {
			case at < 0 && !slices.ContainsFunc(names, func(name string) bool { return strings.Contains(texts[file], name) }):
				continue
			case at >= 0 && f.PassesOn(f.Imports[at]):
				return file + " declares all of it again (import public)"
			}
			if of.files[file] == nil {
				of.files[file], queue = of.every[file], append(queue, file)
			}
		}
	}
	return ""
}

// generatedFor tells the recorded functions that were generated for what
// changed from those generated for anything else of a proto file, and says why
// that is not enough.
func (s *selection) generatedFor(of *protoChange, file string) (whole string) {
	dir, pkg, ok := goPackage(s.in.Source.New(file), s.in.Config)
	holds := file == of.file || len(of.held[file]) > 0
	switch {
	case !ok && holds:
		return file + ", which holds what changed, names no go_package of the workspace"
	case !ok:
		return ""
	case holds:
		of.holds[dir] = pkg
	}
	names := goNamesOf(of, file)
	for _, name := range slices.Sorted(maps.Keys(s.ix.byFile)) {
		by, ok := s.generatedFrom(name, dir, file)
		if !ok {
			continue
		}
		if shares := s.in.Config.sharesOf(name); len(shares) > 0 && holds {
			return name + ", generated from " + file + ", is part of what one test process builds for the others"
		}
		for _, at := range s.ix.byFile[name] {
			_, fn := splitKey(s.in.Map.Funcs[at])
			switch {
			case registration(fn):
				if by == anotherGenerator && holds {
					return name + ", generated from " + file + " by a generator nobody knows, runs code as the process starts"
				}
			case names.changed(by, fn):
				of.funcs[at] = file
			}
		}
	}
	return ""
}

// textReaders picks, for a proto file whose comments alone changed, the tests
// that executed code generated from it and read what was generated as a text:
// those that opened a file that neither tree holds, where a build may have
// written it, and those that executed code of another generator, which may
// write a comment into a text of its code. Whoever uses a constant or a
// variable that no known generator writes (dataUses) may read one there too.
// every are the functions generated from the file.
func (s *selection) textReaders(of *protoChange, every []int) bool {
	p, reached := s.protoSources(), false
	executed := map[int]bool{}
	for _, f := range every {
		for _, at := range s.ix.byFunc[f] {
			executed[at] = true
		}
	}
	for _, at := range slices.Sorted(maps.Keys(executed)) {
		for _, file := range s.in.Map.Tests[at].Read {
			if s.madeByABuild(p, file) {
				reached = s.pick(at, s.ix.opened(at, file)+", which the tree does not hold and may be generated from "+of.file+", a comment of which changed") || reached
				break
			}
		}
	}
	// By the file, for one test may have executed thousands of functions.
	for _, file := range slices.Sorted(maps.Keys(s.ix.byFile)) {
		if !s.unreadable(p, file) {
			continue
		}
		for _, f := range s.ix.byFile[file] {
			for _, at := range s.ix.byFunc[f] {
				if executed[at] {
					delete(executed, at)
					reached = s.pick(at, "executed "+show(s.in.Map.Funcs[f])+", generated code the tree does not hold, which may hold a comment of "+of.file+", which changed") || reached
				}
			}
		}
	}
	o := s.withoutProtos()
	for _, uses := range s.dataUses(of) {
		o.users(uses.dir, uses.pkg, uses.names, nil, of.file)
	}
	for _, at := range slices.Sorted(maps.Keys(o.codeReached)) {
		if pick := o.picks[at]; pick != nil {
			reached = s.pick(at, pick.Reason) || reached
		} else {
			s.withhold(func() bool { return s.pick(at, of.file+" changed") })
		}
	}
	return reached
}

// madeByABuild reports whether a file a test opened may be one that a build
// made: neither tree holds it, and it is no test's own.
func (s *selection) madeByABuild(p *protoSources, file string) bool {
	return !p.tree[file] && !inTestdata(file) && !strings.HasSuffix(file, "_test.go") && s.in.Source.Old(file) == nil
}

// unreadable reports whether a Go file is generated code that the tree does not
// hold, and that no generator wrote whose code is known: those of messages and
// services, and that of typed queries.
func (s *selection) unreadable(p *protoSources, file string) bool {
	if p.tree[file] || p.generates(file) || strings.HasSuffix(file, grpcFile) || s.queryPackages()[path.Dir(file)] {
		return false
	}
	return s.in.Source.Old(file) == nil
}

// queryPackages are the directories of the packages of typed queries.
func (s *selection) queryPackages() map[string]bool {
	p := s.protoSources()
	if p.queries == nil {
		p.queries = map[string]bool{}
		for file := range s.ix.byFile {
			if strings.HasSuffix(file, ".sql.go") {
				p.queries[path.Dir(file)] = true
			}
		}
	}
	return p.queries
}

// descriptorReaders: a test that reads what a proto file declares (its
// messages and their fields, its services, methods and options) from the
// file's descriptor executes no function of the generated code: the
// descriptor is built when the process starts, and the test reads it
// through the variable the generated code declares for it (DescriptorVars).
// A contract test that holds a message to its fields is such a test. A test
// function that names the variable is its reader, and so is one that names a
// declaration of its package's test files that does, directly or through
// others (testRefs.runners). Every test of the package is one where that
// cannot be told, or where what runs as its process starts names it; and, for a
// change of all of the file, where any declaration but a test function names
// it: the others of the package read descriptors more often than most, and are
// not asked how they can meet such a change (meetProtos). Only test files are
// read: the code that hands the descriptor to a server when it starts is the
// registration every process runs, and a test reaches a server's calls through
// the generated code it executes.
func (s *selection) descriptorReaders(of *protoChange) bool {
	reached, every := false, s.readersOf(of)
	for _, dir := range slices.Sorted(maps.Keys(every)) {
		readers := every[dir]
		if of.whole != "" {
			readers.all = cmp.Or(readers.all, readers.helper)
		}
		if readers.all != "" {
			reached = s.pickPackage(dir, readers.all) || reached
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(readers.tests)) {
			reached = s.pickTest(dir, name, readers.tests[name]) || reached
		}
	}
	return reached
}

// readersOf returns the tests that read the descriptor of a proto file by its
// variable, by the directory of their package, once for all levels.
func (s *selection) readersOf(of *protoChange) map[string]descriptorTests {
	if of.readers != nil {
		return of.readers
	}
	of.readers = map[string]descriptorTests{}
	names := map[string]bool{}
	for _, name := range DescriptorVars(of.file) {
		names[name] = true
	}
	for dir := range s.in.Tests {
		if tests := s.readDescriptor(of, dir, names); tests.all != "" || tests.helper != "" || len(tests.tests) > 0 {
			of.readers[dir] = tests
		}
	}
	return of.readers
}

// readDescriptor returns the tests of the package in dir that read the
// descriptor of a proto file by one of the names of its variable.
func (s *selection) readDescriptor(of *protoChange, dir string, names map[string]bool) descriptorTests {
	reads, helper := " reads the descriptor of "+of.file+", which changed", ""
	how := map[string]string{}
	for _, file := range s.in.Source.TestFiles(dir) {
		src := s.in.Source.New(file)
		if src == nil || !mentions(src, names, nil) {
			continue
		}
		uses, ok := FindUses(src, s.in.Config.ImportPath(of.dir), of.pkg, false, names, nil)
		if !ok {
			// A file that does not parse may read anything.
			return descriptorTests{all: "the test file " + file + " of its package does not parse and may read the descriptor of " + of.file + ", which changed"}
		}
		for _, name := range slices.Concat(uses.Funcs, uses.Decls) {
			if isTestName(name) {
				how[name] = "its test function in " + file + reads
				continue
			}
			how[name] = name + " of " + file + reads
			helper = cmp.Or(helper, "the test file "+file+" of its package reads the descriptor of "+of.file+" outside its test functions, which changed")
		}
	}
	if len(how) == 0 {
		return descriptorTests{}
	}
	refs := s.testRefsOf(dir)
	runners, why := refs.runners(how)
	if why != "" {
		return descriptorTests{all: "a test file of its package" + reads + ", and which of its tests run that cannot be told: " + why}
	}
	readers := descriptorTests{helper: helper, tests: map[string]string{}}
	for _, at := range slices.Sorted(maps.Keys(runners)) {
		switch d := refs.decls[at]; {
		case d.start:
			return descriptorTests{all: "what runs as the process of its package starts" + reads + ": " + runners[at]}
		case d.test:
			readers.tests[d.key] = runners[at]
		}
	}
	return readers
}

// startsWith returns the tests whose binary links the package in dir and that executed
// one of some functions, by their key, or all whose binary does where none did: the
// functions of a test file are in no record.
func (s *selection) startsWith(dir string, funcs map[string]bool) []int {
	linkers := s.ix.linkers[dir]
	executed := slices.DeleteFunc(slices.Clone(linkers), func(at int) bool {
		return !slices.ContainsFunc(s.in.Map.Tests[at].Executed, func(f int) bool { return funcs[s.in.Map.Funcs[f]] })
	})
	if len(executed) == 0 {
		return linkers
	}
	return executed
}

// packagesThatRan returns the packages of which a test executed one of some
// functions.
func (s *selection) packagesThatRan(funcs []int) map[string]bool {
	ran := map[string]bool{}
	for _, f := range funcs {
		for _, at := range s.ix.byFunc[f] {
			ran[s.in.Map.Tests[at].Package] = true
		}
	}
	return ran
}

// compileProtos picks tests for what only the compiler tells of the changed
// proto files, once every other rule has picked: any test shows it, so none is
// added where one runs anyway. Two names of a proto file can be one in Go, and
// so can one of it and one of the workspace's own code in the package: then no
// binary that links the generated code is built. And where something went, or
// is of another type, or a service has other rpcs (protofile.Comparison.Lost),
// code that uses it may not compile, in whichever package it stands: one test
// runs of each package of which some executed code generated from the file. A
// type written by hand that serves a service with other rpcs, or stands in for
// it, may stand in a binary none of whose tests executed such code: there one runs
// of each that holds such a type, whatever else changed in the file (unserved). Where
// the tests that read the services alone of every file are not asked for a new one
// (Proto.ServicesOnly), one of them runs: a process that registers the file may not
// start, for a library may have one of its names or its numbers. A narrower level
// takes a test that the widest one picks, where it picks any.
func (s *selection) compileProtos(plan *Plan) {
	for _, c := range s.protoReads {
		if c.of.same {
			continue
		}
		// shows are the tests of which one has to run, with why, by their
		// package, or by "" where one of all of them does.
		shows, why := map[string][]int{}, map[string]string{}
		// Of a file that is judged as a whole every one of these runs a test.
		if ran := s.packagesThatRan(c.every); c.of.change.Lost {
			for at, t := range s.in.Map.Tests {
				if ran[t.Package] {
					shows[t.Package] = append(shows[t.Package], at)
					why[t.Package] = "its package may use what " + c.of.file + ", which changed, declares no more or in another way, and no other test of it runs"
				}
			}
		} else if len(ran) > 0 {
			shows[""], why[""] = s.ix.linkers[c.of.dir], "it is built with the code generated from "+c.of.file+", which changed, and no other test that is runs"
		} else if passes := s.asDeclared(c.of).passes; len(passes) > 0 {
			shows[""], why[""] = s.startsWith(c.of.dir, passes), "its process starts with the code generated from "+c.of.file+", which is new, and no other test runs that reads the services of every file"
		}
		unserved, reasons := s.unserved(c.of)
		for name, tests := range unserved {
			shows[name], why[name] = append(shows[name], tests...), cmp.Or(why[name], reasons[name])
		}
		// The one of all comes last, for each of the others is one.
		for _, name := range slices.Backward(slices.Sorted(maps.Keys(shows))) {
			tests := shows[name]
			if slices.ContainsFunc(tests, func(at int) bool { return s.picks[at] != nil }) {
				if s.common != nil {
					// Common code alone may pick them: that one runs, the sample
					// sees to (sampleCommon).
					s.common.shows = append(s.common.shows, showing{tests: tests, why: why[name]})
				}
				continue
			}
			if widest := slices.DeleteFunc(slices.Clone(tests), func(at int) bool { return !s.codeReached[at] }); len(widest) > 0 {
				tests = widest
			}
			if at := s.cheapest(tests); at >= 0 {
				s.pick(at, why[name])
				plan.Unreached = slices.DeleteFunc(plan.Unreached, func(file string) bool { return file == c.of.file })
			}
		}
	}
}
