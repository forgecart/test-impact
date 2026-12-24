// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// timed is a map of tests that each took the seconds given, by "<package>
// <test>", recorded alone, and the tests by package.
func timed(seconds map[string]float64) (*testimpact.Map, map[string][]string) {
	m, tests := &testimpact.Map{Module: "m"}, map[string][]string{}
	for _, id := range slices.Sorted(maps.Keys(seconds)) {
		dir, name, _ := strings.Cut(id, " ")
		m.Tests = append(m.Tests, testimpact.Test{Package: dir, Name: name, Millis: int64(seconds[id] * 1000), Passed: true, Executed: []int{0}})
		tests[dir] = append(tests[dir], name)
	}
	return m, tests
}

// addTests adds n tests to a package, each of the seconds given.
func addTests(seconds map[string]float64, dir string, n int, each float64) {
	for i := range n {
		seconds[fmt.Sprintf("%s Test%04d", dir, i)] = each
	}
}

// planOfAll is the plan plan -every makes of the tests with the map m.
func planOfAll(m *testimpact.Map, tests map[string][]string) testimpact.Plan {
	p := testimpact.Plan{Module: "m", Mode: testimpact.ModeFull}
	for _, names := range tests {
		p.Tests += len(names)
	}
	if m != nil {
		p.Costs = m.Costs(tests)
		for _, cost := range p.Costs {
			p.Millis += cost.Millis
		}
	}
	return p
}

// A recording is dealt over as many shards as its tests' own recordings
// fill at 300 s each, however many tests these are: 400 tests of 160 s
// together are one shard, where ten seconds for each filled fourteen. Ten
// seconds count for a test no recording has a time of, and for no other.
func TestARecordingIsDealtOverAsManyShardsAsItsRecordedTimeFills(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		// a and b are the numbers of tests of two packages, and what each
		// test took; fresh are tests of the first the map does not hold.
		a, b         int
		eachA, eachB float64
		fresh        int
		noMap        bool
		most, want   int
	}{
		{name: "many quick tests", a: 240, b: 160, eachA: 0.4, eachB: 0.4, most: 12, want: 1},
		{name: "the same without a map", a: 240, b: 160, noMap: true, most: 12, want: 12},
		{name: "the same without a map and without a bound near", a: 240, b: 160, noMap: true, most: 100, want: 14},
		{name: "the same and twenty tests that are new", a: 240, b: 160, eachA: 0.4, eachB: 0.4, fresh: 20, most: 12, want: 2},
		// 299.9 s of tests, and 20 ms beside each for its process.
		{name: "the processes count", a: 50, b: 50, eachA: 2.999, eachB: 2.999, most: 12, want: 2},
		{name: "few slow tests", a: 10, b: 5, eachA: 200, eachB: 100, most: 12, want: 12},
		{name: "no more than most", a: 1000, eachA: 9, most: 3, want: 3},
		{name: "no test", most: 12, want: 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			seconds := map[string]float64{}
			addTests(seconds, "m/a", c.a, c.eachA)
			addTests(seconds, "m/b", c.b, c.eachB)
			m, tests := timed(seconds)
			if c.noMap {
				m = nil
			}
			for i := range c.fresh {
				tests["m/a"] = append(tests["m/a"], fmt.Sprintf("TestNew%02d", i))
			}
			plan := planOfAll(m, tests)
			shards, loads := recordingShards(plan, m, tests, c.most)
			if len(shards) != c.want {
				t.Errorf("%d shards, want %d", len(shards), c.want)
			}
			held := 0
			for i, load := range loads {
				held += load.Tests
				if i < len(shards) && shards[i] != i {
					t.Errorf("the shards are numbered %v, want from 0 up", shards)
				}
			}
			if len(loads) != len(shards) || held != plan.Tests {
				t.Errorf("%d loads of %d tests, want one for each of the %d shards, of all %d tests", len(loads), held, len(shards), plan.Tests)
			}
		})
	}
}

// A package that fits into a shard is dealt whole, so three of 198 s make
// one of 396 s of the two shards they fill. The recording is then dealt over
// a third, and none holds more than it is given. A test that takes longer
// alone is no reason for one more, and none is made for no test: no deal
// makes the long one shorter.
func TestNoShardHoldsMoreThanItIsGivenWhereOneMoreHelps(t *testing.T) {
	t.Parallel()
	seconds := map[string]float64{}
	for _, dir := range []string{"m/a", "m/b", "m/c"} {
		addTests(seconds, dir, 2, 99)
	}
	m, tests := timed(seconds)
	whole := testimpact.ShardLoad{Tests: 2, Millis: 198_000}
	if shards, loads := recordingShards(planOfAll(m, tests), m, tests, 12); len(shards) != 3 || !slices.Equal(loads, []testimpact.ShardLoad{whole, whole, whole}) {
		t.Errorf("three packages of 198 s: %d shards of %+v, want three of one package each", len(shards), loads)
	}
	if shards, loads := recordingShards(planOfAll(m, tests), m, tests, 2); len(shards) != 2 || !slices.Equal(loads, []testimpact.ShardLoad{{Tests: 4, Millis: 396_000}, whole}) {
		t.Errorf("the same in two shards at most: %d of %+v, want two, one of them of two packages", len(shards), loads)
	}
	m, tests = timed(map[string]float64{"m/a TestLong": 900, "m/b TestB": 100, "m/c TestC": 100})
	if shards, loads := recordingShards(planOfAll(m, tests), m, tests, 12); len(shards) != 3 || loads[0] != (testimpact.ShardLoad{Tests: 1, Millis: 900_000}) {
		t.Errorf("a test of 900 s and two of 100 s: %d shards of %+v, want one for each, though their time fills four", len(shards), loads)
	}
	seconds = map[string]float64{"m/a TestLong": 310}
	addTests(seconds, "m/b", 5, 1)
	m, tests = timed(seconds)
	if shards, loads := recordingShards(planOfAll(m, tests), m, tests, 12); len(shards) != 2 || loads[0] != (testimpact.ShardLoad{Tests: 1, Millis: 310_000}) {
		t.Errorf("a test of 310 s and five quick ones: %d shards of %+v, want two: no third makes the long one shorter", len(shards), loads)
	}
	// 280 s of tests in two packages of a thousand each, and 40 s for their
	// processes.
	seconds = map[string]float64{}
	for _, dir := range []string{"m/a", "m/b", "m/c"} {
		addTests(seconds, dir, 1000, 0.14)
	}
	m, tests = timed(seconds)
	if shards, loads := recordingShards(planOfAll(m, tests), m, tests, 12); len(shards) != 3 {
		t.Errorf("three packages of 140 s and 1000 processes each: %d shards of %+v, want three", len(shards), loads)
	}
}

// The count of the shards was once ten seconds for each test at the least,
// whatever the map said it took. By what the tests took it is less, and the
// longest shard of no recording holds more than it did, but within what a
// shard is given.
func TestTheLongestShardOfARecordingDoesNotGrow(t *testing.T) {
	t.Parallel()
	longest := func(loads []testimpact.ShardLoad) int64 {
		var most int64
		for _, load := range loads {
			most = max(most, load.Millis)
		}
		return most
	}
	random := rand.New(rand.NewPCG(1, 2))
	before, now := 0, 0
	for round := range 400 {
		seconds := map[string]float64{}
		// Packages of a few tests and of hundreds, of tests of a hundredth
		// of a second and of minutes.
		for at := range 1 + random.IntN(12) {
			scale := []float64{0.02, 0.3, 2, 20, 120}[random.IntN(5)]
			for i := range 1 + random.IntN([]int{3, 20, 200}[random.IntN(3)]) {
				seconds[fmt.Sprintf("m/p%02d Test%03d", at, i)] = 0.01 + scale*random.Float64()
			}
		}
		m, tests := timed(seconds)
		plan, most := planOfAll(m, tests), 1+random.IntN(12)
		count := (max(plan.Millis/1000, int64(plan.Tests)*10) + 299) / 300
		old := testimpact.ShardLoads(m, tests, int(min(max(count, 1), int64(most))))
		shards, loads := recordingShards(plan, m, tests, most)
		if got := longest(loads); got > max(longest(old), shardSeconds*1000) {
			t.Errorf("round %d: %d tests of %d s in %d shards at most: the longest of %d holds %d ms, that of the %d before %d ms", round, plan.Tests, plan.Millis/1000, most, len(loads), got, len(old), longest(old))
		}
		if len(shards) > most || len(shards) < 1 {
			t.Errorf("round %d: %d shards, want 1 to %d", round, len(shards), most)
		}
		before, now = before+len(old), now+len(shards)
	}
	if now >= before {
		t.Errorf("%d shards for 400 recordings, want fewer than the %d before", now, before)
	}
}
