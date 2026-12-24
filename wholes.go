// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"fmt"
	"go/token"
	"maps"
	"path"
	"slices"
	"strings"
)

// A struct type that gained or lost fields.
//
// Every function that names the type, and every type that holds it, changed
// with it. But a function reads the fields it names, and none that was there
// names a field that came or went: it did not compile before, or would not
// now. So a test can tell the difference only where one of these runs:
//
//   - code that reads a value of the type whole, whatever its fields are: by
//     reflection, as fmt and encoding/json do; code outside the workspace,
//     which is not read here; a comparison of interfaces, or a map with keys
//     of an interface type, which fails where the value cannot be compared any
//     more; unsafe, and what measures memory;
//   - code that selects the name of the field where it had a meaning before:
//     the type, or one that embeds it, has a field or a method of that name
//     from a type that it embeds too;
//   - another process, whose functions no recording holds: one that a test
//     starts to run other tests in, or a program.
//
// What reads a value whole need not know the type. But the value got there
// from a function of the workspace that did, and that gave it away. The types
// of the workspace's own source, in the tree under test, tell which functions
// do (typereader.go). So of the tests that a change of the type reaches
// (users), those stay that executed such a function for the type, or for one
// that holds it (fieldReaders).
//
// And one test runs of each package that they reach (compile). A literal
// without keys, a conversion between two struct types or a comparison may
// compile no more: any test of the package shows that.

// fieldsChange picks the tests that may tell that struct types of the package
// in dir gained or lost fields in the file origin, and changed in nothing
// else (GoChange.Fields).
func (s *selection) fieldsChange(dir, pkg string, fields map[string][]string, origin string) bool {
	names := slices.Sorted(maps.Keys(fields))
	what := strings.Join(names, ", ")
	readers, open := s.fieldReaders(fields, origin)
	if open != "" {
		s.notes = append(s.notes, origin+" only gives fields to "+what+" or takes some: every test that a change of a type reaches is picked, for "+open)
		return s.users(dir, pkg, names, nil, origin)
	}
	// What a change of the types reaches is found apart, by the same rule:
	// codeReached holds every test of it, at any level the same.
	all := s.aside()
	reached := all.users(dir, pkg, names, nil, origin)
	for _, note := range all.notes {
		s.note(note)
	}
	tests := slices.Sorted(maps.Keys(all.codeReached))
	left := 0
	for _, at := range tests {
		t, pick := s.in.Map.Tests[at], all.picks[at]
		if s.compiles == nil {
			s.compiles = map[string]compiling{}
		}
		one, ok := s.compiles[t.Package]
		if !ok {
			one = compiling{at: at, why: "compiles its package, of which a test executed or holds code that uses " + what + ", changed in " + origin}
		} else if t.Millis < s.in.Map.Tests[one.at].Millis {
			one.at = at
		}
		one.asked = one.asked || pick != nil
		s.compiles[t.Package] = one
		switch {
		case !readers[at]:
			left++
		case pick == nil:
			s.withhold(func() bool { return s.pick(at, one.why) })
		default:
			for _, reason := range pick.All {
				s.pick(at, all.texts[reason])
			}
		}
	}
	if left > 0 {
		s.notes = append(s.notes, fmt.Sprintf("%s only gives fields to %s or takes some: of %d tests that a change of a type reaches, %d executed no code that may read a value of it whole", origin, what, len(tests), left))
	}
	// A record older than its code may lack such code: the stale pass
	// follows the types to those tests.
	s.recent = append(s.recent, recentNames{dir: dir, pkg: pkg, file: origin, types: names})
	return reached
}

// compiling is a package that may compile no more since a struct type gained
// or lost fields: at is the cheapest of its tests that a change of the type
// reaches, and asked says whether it reaches one at the levels of the rules.
type compiling struct {
	at    int
	why   string
	asked bool
}

// compile picks one test of each package that may compile no more
// (fieldsChange), once every rule of the change has picked: where one runs
// anyway, none is added. A level that leaves out what the widest one picks in
// the package gets one of these, for a narrower level adds no test. So the
// stale pass is not waited for: what it picks hangs on the level.
func (s *selection) compile() {
	reached, runs := map[string]int{}, map[string]bool{}
	for at, t := range s.in.Map.Tests {
		if !s.codeReached[at] {
			continue
		}
		if best, ok := reached[t.Package]; !ok || t.Millis < s.in.Map.Tests[best].Millis {
			reached[t.Package] = at
		}
		runs[t.Package] = runs[t.Package] || s.picks[at] != nil
	}
	for _, dir := range slices.Sorted(maps.Keys(s.compiles)) {
		one := s.compiles[dir]
		if at, ok := reached[dir]; ok {
			one.at = at
		}
		pick := func() bool { return s.pick(one.at, one.why) }
		switch {
		case runs[dir]:
		case one.asked:
			pick()
		default:
			s.withhold(pick)
		}
	}
}

// aside returns a selection for the same change that has picked nothing.
func (s *selection) aside() *selection {
	apart := s.read.selection(s.in)
	apart.landings, apart.sinceBase = s.landings, s.sinceBase
	return apart
}

// fieldReaders returns the tests that executed code which may tell that struct
// types of the file origin gained or lost fields. fields holds the types by
// name, each with the names of these fields. open says why the tests cannot be
// told, "" where they can.
func (s *selection) fieldReaders(fields map[string][]string, origin string) (readers map[int]bool, open string) {
	if s.in.Map.Imported {
		return nil, "the map holds no Go tests"
	}
	facts := s.typeFacts(path.Dir(origin))
	if open := facts.unreadable(); open != "" {
		return nil, open
	}
	var types []token.Pos
	moved := map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		at, found := facts.declared[codeAt{file: origin, fn: name}]
		if !found {
			return nil, "no test binary holds the declaration of " + name
		}
		stays := func(field string) bool { return !slices.Contains(fields[name], field) }
		if !slices.ContainsFunc(slices.Collect(maps.Keys(facts.room[at])), stays) {
			// Pointers to two values that take none may be equal.
			return nil, "no field of " + name + " is known to stay that takes room in memory"
		}
		types = append(types, at)
		for _, field := range fields[name] {
			moved[field] = true
		}
	}
	h := facts.holders(types)
	if open := facts.lacks(h); open != "" {
		return nil, open
	}
	readers = map[int]bool{}
	asked := map[codeAt]bool{}
	for at := range facts.tell(h, moved) {
		if !asked[at] {
			asked[at] = true
			for _, test := range s.whoRuns(at) {
				readers[test] = true
			}
		}
	}
	return readers, ""
}

// whoRuns returns the tests that may run a function of the workspace: those
// that executed it when they were recorded, and those whose record cannot say.
func (s *selection) whoRuns(at codeAt) []int {
	dir := path.Dir(at.file)
	if strings.HasSuffix(at.file, "_test.go") {
		return s.testsNaming(dir, at)
	}
	// One that lost a function of the package may execute this one now.
	tests := slices.Clone(s.ix.lost[dir])
	// What one process builds for others is in the record of that one alone.
	for _, share := range s.in.Config.sharesOf(at.file) {
		if entry, ok := s.ix.place[share.Entry]; ok {
			tests = append(tests, s.ix.byFunc[entry]...)
		} else {
			tests = append(tests, s.funcsTests(s.ix.packageFuncs(share.Package))...)
		}
	}
	place, recorded := s.ix.place[FuncKey(at.file, at.fn)]
	switch {
	case at.fn == "" || at.fn == "init":
		return append(tests, s.ix.linkers[dir]...)
	case !recorded && slices.Contains(ParseFuncs(s.in.Source.Old(at.file)).Names(), at.fn):
		// It was there, and no recording could see it.
		return append(tests, s.ix.linkers[dir]...)
	case !recorded:
		// It came since: who runs it runs code that changed.
		return tests
	}
	for _, h := range s.in.Map.Holders {
		if _, held := slices.BinarySearch(h.Executed, place); held || h.Version != HolderVersion || slices.Contains(h.Lost, dir) {
			tests = append(tests, s.testsOf(h.Package)...)
		}
	}
	tests = append(tests, s.ix.byFunc[place]...)
	if !s.ix.sometimes[place] {
		return tests
	}
	// A test may come to it on a way that it took in no recording: such a way
	// turns off in a function that does not always run the same blocks, or in
	// a package of which a function does not always run.
	tests = append(tests, s.funcsTests(s.ix.byDir[dir])...)
	turns := s.turnsOff()
	for _, test := range s.ix.linkers[dir] {
		if turns[test] {
			tests = append(tests, test)
		}
	}
	return tests
}

// turnsOff returns the tests that may take another way than the one they were
// recorded on: those that executed a function of which a block was executed in
// one recording and not in another (FuncBlocks.Sometimes), or a package with a
// function of which that is so (Map.Sometimes).
func (s *selection) turnsOff() map[int]bool {
	if s.wholes.turns != nil {
		return s.wholes.turns
	}
	turns, packages := map[int]bool{}, map[string]bool{}
	note := func(funcs ...int) {
		for _, test := range s.funcsTests(funcs) {
			turns[test] = true
		}
	}
	for at := range s.ix.sometimes {
		file, _ := splitKey(s.in.Map.Funcs[at])
		packages[path.Dir(file)] = true
	}
	for dir := range packages {
		note(s.ix.byDir[dir]...)
	}
	for at, blocks := range s.in.Map.Blocks {
		if blocks != nil && blocks.Sometimes != "" {
			note(at)
		}
	}
	s.wholes.turns = turns
	return turns
}

// testsOf returns the recorded tests of the package in dir.
func (s *selection) testsOf(dir string) []int {
	var tests []int
	for at, t := range s.in.Map.Tests {
		if t.Package == dir {
			tests = append(tests, at)
		}
	}
	return tests
}

// testsNaming returns the recorded tests of the package in dir that come to a
// function of its test files: the test it is, and those that come to it by
// the names that their code holds, directly or through other declarations of
// the test files (testRefs.reach); every test of the package for a function
// that is no test itself where names do not tell, as they do of none where
// other files use what the test files declare (typeFacts.lent).
func (s *selection) testsNaming(dir string, fn codeAt) []int {
	every := s.testsOf(dir)
	if s.wholes.lent[dir] {
		return every
	}
	var naming []int
	if own, ok := s.place[dir+" "+fn.fn]; ok {
		every, naming = []int{own}, []int{own}
	}
	refs := s.testRefsOf(dir)
	receiver, _, method := strings.Cut(fn.fn, ".")
	reach := refs.reach([]changedDecl{{key: fn.fn, triggers: []string{receiver}}})
	known := refs.why == "" && refs.lent(reach) == ""
	for at, d := range refs.decls {
		_, reached := reach.next[at]
		switch itself := d.key == fn.fn && d.file == fn.file; {
		case itself && (d.start || method && !refs.own[d.pkg+"."+receiver]), reached && d.start:
			known = false
		case reached:
			if test, ok := s.place[dir+" "+d.key]; ok {
				naming = append(naming, test)
			}
		}
	}
	if fn.fn == "" || !known {
		return every
	}
	return naming
}
