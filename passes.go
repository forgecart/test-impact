// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"slices"
	"strconv"
	"strings"
)

// The passes of a recording, test by test.
//
// Merge puts what a test did in every pass (Config.Variants) into one record, which
// says no more which pass did what. So where a landing takes a function that the
// record names, any pass that ran the test may have executed it, and the recording
// after the landing says what the test executes now (Test.Lost) only where each of
// these passes ran the test to its end. That is not every pass of the map: a test
// that only one build holds, that skips itself in the other pass or lies in a package
// the other pass leaves out runs in one pass by design, and nobody waits for the
// other. The map lists with each test the passes that do not run it (Test.Idle).
//
// Where the shards of a pass hold no record of a test, the pass does not run it, or
// the shard that had it is lost. The shards tell the one from the other: each says
// over how many its pass was dealt (Map.Shard).

// ShardNamed is Map.Shard of a shard that recorded packages it was given by name
// (testimpact record -packages): no part of a deal.
const ShardNamed = "packages"

// passRecords are what the shards of one recording say of its tests in each pass, by
// variant; "" is the plain pass. A pass that is not among them has no shard.
type passRecords map[string]*passRecord

// passRecord is what the shards of one pass say, its tests by Test.ID.
type passRecord struct {
	// held are the tests it holds a record of, and ran those among them that did
	// not skip themselves.
	held, ran map[string]bool
	// untold is set where a shard does not say which part of the pass it holds.
	untold bool
	// parts are the shards that are there of a pass that was dealt, and dealt is over
	// how many it was: 0 for one that was not, and -1 where nobody knows, as where
	// two shards say different numbers.
	parts map[int]bool
	dealt int
}

// of returns what the shards say of a pass, to add to.
func (p passRecords) of(pass string) *passRecord {
	if p[pass] == nil {
		p[pass] = &passRecord{held: map[string]bool{}, ran: map[string]bool{}, parts: map[int]bool{}}
	}
	return p[pass]
}

// add notes what a shard says of its pass. A map that Merge made of more than one
// pass does not say what it holds of each: a part of any of them may be lost.
func (p passRecords) add(shard *Map) {
	if len(shard.Variants) > 0 {
		for _, pass := range passNames(shard) {
			p.of(pass).dealt = -1
		}
		return
	}
	pass := p.of(shard.Variant)
	for _, t := range shard.Tests {
		pass.held[t.ID()] = true
		if !t.Skipped {
			pass.ran[t.ID()] = true
		}
	}
	if shard.Shard == ShardNamed {
		return
	}
	part, count, _ := strings.Cut(shard.Shard, "/")
	k, badPart := strconv.Atoi(part)
	n, badCount := strconv.Atoi(count)
	if badPart != nil || badCount != nil || k < 0 || k >= n {
		pass.untold = true
		return
	}
	if pass.dealt != 0 && pass.dealt != n {
		n = -1
	}
	pass.dealt, pass.parts[k] = n, true
}

// ran reports whether a pass ran the test and holds its record; that it ran to its
// end is for the joined record to say (Test.ranToItsEnd).
func (p passRecords) ran(pass, id string) bool { return p[pass] != nil && p[pass].ran[id] }

// lost reports whether the record of the test in a pass is, or may be, in a shard
// that is not there: the pass has none at all, or fewer than it was dealt over, and
// the others do not hold the test.
func (p passRecords) lost(pass, id string) bool {
	in := p[pass]
	return in == nil || !in.held[id] && in.dealt != 0 && len(in.parts) != in.dealt
}

// leavesOut reports whether a pass leaves the test out: each of its shards says which
// part it holds, none is lost, and none holds the test.
func (p passRecords) leavesOut(pass, id string) bool {
	return !p.lost(pass, id) && !p[pass].untold && !p[pass].held[id]
}

// passRecords returns what a recording says of its passes. That of one pass says it
// itself, and of more than one Merge noted it. A map of more passes that was read
// says it of none: each counts as lost.
func (m *Map) passRecords() passRecords {
	if m.passes == nil && len(m.Variants) == 0 {
		of := passRecords{}
		of.add(m)
		return of
	}
	return m.passes
}

// passNames returns the passes of the maps, sorted, each once: the plain one and the
// variants whose recordings they hold.
func passNames(of ...*Map) []string {
	names := []string{""}
	for _, m := range of {
		names = append(append(names, m.Variant), m.Variants...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// mayRun reports whether a pass that the map holds may have run the test when it was
// recorded: what it did there may be in its record. Every pass may that the map does
// not list as one that does not (Test.Idle), as in a map that a version wrote which
// did not list them.
func (m *Map) mayRun(t Test, pass string) bool {
	return (pass == "" || pass == m.Variant || slices.Contains(m.Variants, pass)) && !slices.Contains(t.Idle, pass)
}

// idle returns the passes of the map before and of a recording that do not run a test
// of the recording, as far as the two say (Test.Idle): those that never ran it, and
// those that leave it out now. A pass that ran it once and in which it skips itself
// now is none, for its record holds what it did there, and it may run again. nil where
// there is one pass alone. before is nil for a test that the map before does not hold.
func (p passRecords) idle(previous *Map, before *Test, id string, passes []string) []string {
	if len(passes) < 2 {
		return nil
	}
	var idle []string
	for _, pass := range passes {
		if p.ran(pass, id) || p.lost(pass, id) {
			continue
		}
		if before == nil || !previous.mayRun(*before, pass) || p.leavesOut(pass, id) {
			idle = append(idle, pass)
		}
	}
	return idle
}

// ranEverywhere reports whether the recording ran a test that the map before holds in
// every pass that may have run it then, and lost no shard that may have run it now.
// passes are those to ask.
func (p passRecords) ranEverywhere(previous *Map, before Test, passes []string) bool {
	id := before.ID()
	return !slices.ContainsFunc(passes, func(pass string) bool {
		return !p.ran(pass, id) && (p.lost(pass, id) || previous.mayRun(before, pass))
	})
}
