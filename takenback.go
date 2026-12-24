// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"fmt"
	"path"
	"slices"
	"strings"
)

// What a change takes back.
//
// A changed file is compared from the map's commit, for the records are of
// it. Where a landing changed the file since, the change may take that back:
// a revert, an edit that ends at the old text, a file that a landing brought
// and the change takes away, one that a landing took away and the change
// brings back. From the map's commit nothing changed there, so no rule of a
// change reaches a test by it, while a test that has come to rest on the
// landing fails.
//
// What the change took back is read from its base (takenBack), by the grain
// in which a change is judged: a function, a block of one, a declaration, a
// typed query, a file that holds none of these. Which tests may fail for it,
// the landings say. A test whose record is no older than the code it runs
// executes what it executed at the map's commit, where it passed. So one that
// fails for what is gone came after that commit, and runs in any case, or a
// landing changed what it executes: what is taken back itself, or what leads
// to it by now, which its record does not say. All of these run
// (selection.stale), at every level. A file that is as at the map's commit
// again makes no record older by itself (stillLanded). What landed and
// decides how every test runs, as a module's version or a workflow, makes
// none older either: a test that comes to the code taken back by that alone
// is not known. Where all that landed is as at the map's commit again, no
// test rests on any of it, and no record is older than its code (allBack).
//
// A test file's code is in no record: what of it was taken back reaches the
// tests that name it, as a change to the base's version of the file does
// (testFile). So does what a rule reads off a file's text or its coming and
// going: the output of an example (changedChecks), a file in a directory
// (asSince), the statements of a migration (former), and the versions that
// the binaries are built from (Input.BuildList).

// allBack reports whether each file that landed since the map's commit is as
// that commit has it. Where the change holds all of them, it took back all that
// landed: the tree under test is the one the map was recorded at, but for what
// the change does beside, and is judged from there alone.
func allBack(in Input) bool {
	return !slices.ContainsFunc(in.Since, func(c Change) bool { return !bytes.Equal(in.Source.Old(c.Path), in.Source.New(c.Path)) })
}

// againstBase reports whether a changed file is held against the change's base
// as well as against the map's commit: a landing changed it too, of which
// something is left (allBack), and it is the change that is judged here, not
// what landed (sinceBase).
func (s *selection) againstBase(file string) bool {
	return s.twice[file] && !s.read.undone && !s.sinceBase
}

// former returns the versions of a file that the change is held against,
// each nil where its tree has none: the map's commit's and, for a file that a
// landing changed too, the one of the change's base (againstBase).
func (s *selection) former(file string) [][]byte {
	versions := [][]byte{s.in.Source.Old(file)}
	if s.againstBase(file) {
		versions = append(versions, s.in.Source.(BaseSource).Base(file))
	}
	return versions
}

// from returns one of the versions of a file that a landing changed too: the
// map's commit's or, with base set, the one of the change's base.
func (s *selection) from(file string, base bool) []byte {
	if base {
		return s.in.Source.(BaseSource).Base(file)
	}
	return s.in.Source.Old(file)
}

// judged returns the version of a changed file that is held against those: the
// one of the tree under test, or, where the stale pass judges what landed in a
// file of the change, the one of the change's base.
func (s *selection) judged(file string) []byte {
	if s.sinceBase && s.twice[file] {
		return s.in.Source.(BaseSource).Base(file)
	}
	return s.in.Source.New(file)
}

// asSince returns the changed file c with what became of it since the
// change's base, where it did not come or go since the map's commit: a file
// that a landing brought and the change takes away went, and one that a
// landing took away and the change brings back came.
func (s *selection) asSince(c Change) Change {
	if !s.againstBase(c.Path) {
		return c
	}
	c.Status = once(s, "status", c, func() byte {
		versions, updated := s.former(c.Path), s.in.Source.New(c.Path)
		if (versions[0] == nil) == (updated == nil) {
			return became(versions[1], updated)
		}
		return c.Status
	})
	return c
}

// became is the status of a file by whether each of two versions of it is
// there (Change.Status).
func became(before, after []byte) byte {
	switch {
	case before == nil:
		return 'A'
	case after == nil:
		return 'D'
	}
	return 'M'
}

// wholeBack reports whether the change took back all that landed in a file: the
// tree under test has it byte for byte as the map's commit does, or neither has
// a byte of it.
func (s *selection) wholeBack(file string) bool {
	return s.twice[file] && bytes.Equal(s.in.Source.Old(file), s.in.Source.New(file))
}

// stillLanded returns the files that landed since the map's commit without
// those the change took back as a whole: every record says what the tree under
// test has of these. Where another one decides how every test runs, it returns
// all of them: no recording ran the old code that way, and the tests that
// executed it are all that is known of who does.
func (s *selection) stillLanded() []Change {
	left := slices.DeleteFunc(slices.Clone(s.in.Since), func(c Change) bool { return s.wholeBack(c.Path) })
	if slices.ContainsFunc(left, func(c Change) bool { return s.forEveryTest(c.Path) }) {
		return slices.Clone(s.in.Since)
	}
	return left
}

// forEveryTest reports whether a file decides how every test runs, or no rule
// says which tests it reaches. One that landed makes no record older than the
// code its test runs.
func (s *selection) forEveryTest(file string) bool {
	if _, tool := s.in.Config.toolOf(file); tool {
		return false
	}
	_, rule := s.in.Config.FullRule(file)
	return rule || s.in.Config.IsProjectFile(file) || s.unlisted(file)
}

// takenBack says what the change took back of a file that a landing changed
// after the map's commit: what the tree under test has as the map's commit
// does and the change's base does not, by the grain in which a change to such
// a file is judged. "" where there is none.
func (s *selection) takenBack(file string) string {
	if !s.againstBase(file) {
		return ""
	}
	return once(s, "taken back", Change{Path: file}, func() (what string) {
		versions := s.former(file)
		names, whole := tookBack(file, versions[0], versions[1], s.in.Source.New(file))
		names = append(names, s.blocksBack(file, versions[1])...)
		if whole || len(names) > 0 {
			what = "what landed in " + file
		}
		if len(names) > 4 {
			names = append(names[:3], fmt.Sprintf("%d more", len(names)-3))
		}
		if len(names) > 0 {
			what += " (" + strings.Join(names, ", ") + ")"
		}
		return what
	})
}

// takesBack reports whether the change took something back of a changed file
// for which every test with an older record runs (stale): of any file but one
// that the go command builds into a test binary, whose tests testFile picks.
func (s *selection) takesBack(c Change) bool {
	return !packageTestFile(c.Path) && s.takenBack(c.Path) != ""
}

// tookBack says what a change took back of a file by the versions of it that
// the map's commit (old), the change's base and the tree under test (updated)
// have, which differ from the first to the second and from that to the third:
// the names of what it took back of a Go file or of a query file, or the whole
// of any other. Of a Go file, comments and where a declaration stands do not
// count, unless cgo reads them or the go command builds the file into no
// package (unbuilt).
func tookBack(file string, old, base, updated []byte) (names []string, whole bool) {
	whole = base == nil || bytes.Equal(old, updated)
	if strings.HasSuffix(file, ".sql") {
		for _, query := range sortedSet(likeBase(Queries(base), Queries(updated), Queries(old))) {
			names = append(names, "the query "+query)
		}
		return names, whole
	}
	was, ok := goVersion(old)
	landed, parses := goVersion(base)
	if !ok || !parses || !strings.HasSuffix(file, ".go") || unbuilt(file) {
		return nil, whole
	}
	names = landedOnly(base, updated, was)
	if clause := clauseOf(updated); len(names) == 0 && bytes.Equal(clauseOf(old), clause) && !bytes.Equal(clauseOf(base), clause) {
		names = []string{"its package clause"}
	}
	if now, parses := goVersion(updated); len(names) == 0 && parses && directiveBack(was, landed, now) {
		names = []string{"a //go: directive"}
	}
	return names, whole && slices.Contains(was.imports, ` "C"`)
}

// directiveBack reports whether a change took back one of the //go: directives
// of a file by its versions at the map's commit (was), at the change's base
// (landed) and in the tree under test (now), whatever became of the others:
// what one declaration has before it, or a link name, which acts wherever it
// stands.
func directiveBack(was, landed, now *goFile) bool {
	link := func(line string) bool {
		has := slices.Contains(now.directives, line)
		return strings.HasPrefix(line, "//go:linkname") && slices.Contains(landed.directives, line) != has && slices.Contains(was.directives, line) == has
	}
	return len(likeBase(landed.actsOn, now.actsOn, was.actsOn)) > 0 || slices.ContainsFunc(slices.Concat(landed.directives, now.directives), link)
}

// goVersion reads a version of a Go file (readGo), one that is not there as a
// file without a declaration.
func goVersion(src []byte) (*goFile, bool) {
	if src == nil {
		return &goFile{}, true
	}
	return readGo(src, nil)
}

// blocksBack names the functions of a Go file that the change left other than
// the map's commit has them, and of which it took a part back: a block that a
// landing touched and that nothing touches from the map's commit to the tree
// under test, so that no test is reached for having executed it (pickBlocks).
// One inside a statement whose place alone is touched by now, for the change
// put another before it, counts too, though it may be as the landing left it.
func (s *selection) blocksBack(file string, base []byte) []string {
	if !s.in.Blocks || len(s.in.Map.Blocks) == 0 {
		return nil
	}
	versions, landed := s.versions(file), readBodies(base)
	var names []string
	for _, at := range s.ix.byFile[file] {
		_, fn := splitKey(s.in.Map.Funcs[at])
		blocks := s.in.Map.Blocks[at]
		now, judged := touched(versions[0], versions[1], fn, blocks)
		if !judged || landed.sum(fn) == blocks.Sum {
			continue
		}
		then, told := touched(versions[0], landed, fn, blocks)
		back := !told
		for i := range then {
			back = back || then[i] && !now[i]
		}
		if back {
			names = append(names, fn)
		}
	}
	return names
}

// changedSince returns the declarations that the change changed since its base
// in the Go files that a landing changed too, those that no rule followed yet,
// to be followed to the code that names them (users) for the tests whose record
// is older than their code: one that a landing brought is new from the map's
// commit, whatever the change made of it, and code that names it came or
// changed since.
func (s *selection) changedSince(changes []Change) []changedNames {
	var found []changedNames
	for _, c := range changes {
		if !s.againstBase(c.Path) || strings.HasSuffix(c.Path, "_test.go") {
			continue
		}
		dir := path.Dir(c.Path)
		change := s.ownChange(c.Path, s.resolver(dir, false))
		anew := func(names []string, mark string) []string {
			return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return s.spread[dir+mark+name] })
		}
		if names, members := anew(change.Names, " "), anew(change.Members, " ."); len(names)+len(members) > 0 {
			found = append(found, changedNames{dir: dir, pkg: change.Package, file: c.Path, names: names, members: members})
		}
	}
	return found
}
