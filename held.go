// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
)

// What a package's holder executed.
//
// A kit that holds one fixture for the test processes of a package (the
// config's kit.hold) makes it in a process of its own, the package's
// holder, which is no test: what it executes is in no test's record. The
// config declares the code that builds the fixture as shared state
// (Share.Held), and a change to that code reaches every test that executed
// the share's entry. Where the recording kept what the holder of each
// package executed (Map.Holders, the config's kit.hold.coverVar), the change
// reaches a test only where it touches what the holder of the test's own
// package executed: a function whose body changed in a block the holder
// executed, as pickBlocks judges a test, or of which the map does not say
// which blocks the holder executed. A change beyond the bodies of functions
// (a declaration, an import, an init function, a directive) is judged as
// before, and so is every test whose package's holder the map holds no
// record of: a map recorded before holders were kept is read as before.
//
// What a run of the tests without the hold executes of the kit is in no
// record: the kit promises that its holder executes what such a run
// executes to make, migrate and remove the fixture (docs/kit.md).

// pickShared picks the tests that a change to a Go file of shared state
// reaches (Share): those that executed its entry, where the map holds the
// entry, whether or not a test executed it; only where it does not, every
// test that executed a function of its package, and the reason says so. Of
// a held fixture (Share.Held), a test whose package's holder the map holds
// is picked only where the change touches what that holder executed
// (holderReached). what says for the reason what happened to the file.
func (s *selection) pickShared(share Share, c Change, change GoChange, what string) bool {
	why := "executed the package " + share.Package + ", and " + what + ": " + share.Why
	var places []int
	if at, ok := s.ix.place[share.Entry]; ok {
		places = []int{at}
	} else {
		places = s.ix.packageFuncs(share.Package)
		why += " (the map does not hold its entry " + show(share.Entry) + ": every test that executed the package)"
	}
	holders := map[string]Holder{}
	if share.Held {
		for _, h := range s.in.Map.Holders {
			if h.Version == HolderVersion {
				holders[h.Package] = h
			}
		}
	}
	if len(holders) == 0 {
		return s.pickFuncs(places, func(string) string { return why })
	}
	type verdict struct {
		reached bool
		why     string
	}
	verdicts := map[string]verdict{}
	left := map[string]bool{}
	leftTests := map[int]bool{}
	picked := false
	for _, f := range places {
		for _, at := range s.ix.byFunc[f] {
			pkg := s.in.Map.Tests[at].Package
			h, ok := holders[pkg]
			if !ok {
				picked = s.pick(at, why) || picked
				continue
			}
			v, judged := verdicts[pkg]
			if !judged {
				v.reached, v.why = s.holderReached(h, c, change)
				verdicts[pkg] = v
			}
			if !v.reached {
				left[pkg], leftTests[at] = true, true
				continue
			}
			picked = s.pick(at, why+v.why) || picked
		}
	}
	if len(left) > 0 {
		pkgs := slices.Sorted(maps.Keys(left))
		named := strings.Join(pkgs[:min(len(pkgs), 3)], ", ")
		if len(pkgs) > 3 {
			named += fmt.Sprintf(" and %d more", len(pkgs)-3)
		}
		s.notes = append(s.notes, fmt.Sprintf("%s changed (%s): the holders of %d packages (%s) executed nothing it changed: %d tests of theirs that stand on what their holder holds are not picked for it",
			c.Path, share.Why, len(pkgs), named, len(leftTests)))
	}
	return picked
}

// holderReached reports whether a change to a Go file touches what a
// package's holder executed, with what a pick's reason adds for it: a
// function of the file whose body changed and that the holder executed, at
// a block it executed where the map says which (and the selection judges by
// blocks, Input.Blocks), or a package of a function it executed that the
// tree no longer has under that name (Holder.Lost). A change beyond the
// bodies of functions, but for an import of a package the holder's binary
// links already, or to a function the map does not hold, reaches it.
func (s *selection) holderReached(h Holder, c Change, change GoChange) (bool, string) {
	if dir := path.Dir(c.Path); slices.Contains(h.Lost, dir) {
		return true, "; its package's holder executed a function of " + dir + " that the tree no longer has under that name"
	}
	if change.Unreadable || change.File || change.Directives || change.InitChanged || change.NewInit || change.Live ||
		len(change.Names)+len(change.Members)+len(change.Vars) > 0 {
		return true, ""
	}
	// An import new to the file brings nothing new into a holder whose
	// binary, the package's test binary, links the imported package
	// already: its initialisation ran there before. Where the map cannot
	// say, it reaches the holder.
	for _, imported := range change.Imports {
		if !s.ix.linked[h.Package][imported] {
			return true, ""
		}
	}
	record := h.record()
	for _, fn := range change.Funcs {
		at, ok := s.ix.place[FuncKey(c.Path, fn)]
		if !ok {
			return true, ""
		}
		i := sort.SearchInts(h.Executed, at)
		if i == len(h.Executed) || h.Executed[i] != at {
			continue
		}
		what := "; its package's holder executed " + c.Path + " " + fn + ", which changed"
		var blocks *FuncBlocks
		if len(s.in.Map.Blocks) > 0 {
			blocks = s.in.Map.Blocks[at]
		}
		set := s.in.Map.seen(record, i)
		if !s.in.Blocks || change.File || blocks == nil {
			return true, what
		}
		if set == "" {
			return true, what + ", and the map does not say which of its blocks the holder executed"
		}
		versions := s.versions(c.Path)
		hit, ok := touched(versions[0], versions[1], fn, blocks)
		if !ok || (blocks.Sometimes != "" && meets(blocks.Sometimes, hit)) {
			return true, what
		}
		if meets(set, hit) {
			return true, what + " in a block the holder executed"
		}
	}
	return false, ""
}
