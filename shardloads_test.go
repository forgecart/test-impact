// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// recorded is a map before that holds these tests, each "<package> <name>"
// with the milliseconds it took.
func recorded(millis map[string]int64) *testimpact.Map {
	m := &testimpact.Map{Module: "m"}
	for _, key := range slices.Sorted(maps.Keys(millis)) {
		dir, name, _ := strings.Cut(key, " ")
		m.Tests = append(m.Tests, testimpact.Test{Package: dir, Name: name, Millis: millis[key], Passed: true})
	}
	return m
}

// A shard's load is the time the map before recorded of the tests it is
// dealt: the package that is slow is cut over the shards, so that no shard
// carries it alone, and every other package is whole in one.
func TestAShardsLoadIsOfTheTestsItIsDealt(t *testing.T) {
	t.Parallel()
	tests := map[string][]string{
		"m/slow":  {"TestA", "TestB", "TestC", "TestD", "TestE", "TestF"},
		"m/b":     {"TestG", "TestH", "TestI"},
		"m/c":     {"TestJ", "TestK"},
		"m/d":     {"TestL"},
		"m/empty": {},
	}
	m := recorded(map[string]int64{
		"m/slow TestA": 100_000, "m/slow TestB": 100_000, "m/slow TestC": 100_000,
		"m/slow TestD": 100_000, "m/slow TestE": 100_000, "m/slow TestF": 100_000,
		"m/b TestG": 1_000, "m/b TestH": 1_000, "m/b TestI": 1_000,
		"m/c TestJ": 2_000, "m/c TestK": 2_000,
		"m/d TestL": 500,
	})
	got := testimpact.ShardLoads(m, tests, 3)
	// A third of the 607.5 s is 202.5 s: m/slow, 600 s, is cut into three
	// parts of two tests; then m/c goes to the first shard, m/b to the
	// second and m/d to the third.
	want := []testimpact.ShardLoad{{Tests: 4, Millis: 204_000}, {Tests: 5, Millis: 203_000}, {Tests: 3, Millis: 200_500}}
	if !slices.Equal(got, want) {
		t.Errorf("the loads of three shards = %+v, want %+v", got, want)
	}
}

func TestATestWithoutARecordedTimeCountsAsTheMeanOfItsPackageThenOfItsModule(t *testing.T) {
	t.Parallel()
	tests := map[string][]string{"m/a": {"TestA1", "TestA2", "TestA3"}, "m/b": {"TestB1", "TestB2"}}
	for _, c := range []struct {
		name string
		m    *testimpact.Map
		want testimpact.ShardLoad
	}{
		{"the map holds a time of every test", recorded(map[string]int64{"m/a TestA1": 100, "m/a TestA2": 300, "m/a TestA3": 50, "m/b TestB1": 7, "m/b TestB2": 9}), testimpact.ShardLoad{Tests: 5, Millis: 466}},
		// TestA3 counts as the 200 ms of its package's mean.
		{"a test the map does not hold", recorded(map[string]int64{"m/a TestA1": 100, "m/a TestA2": 300, "m/b TestB1": 7, "m/b TestB2": 9}), testimpact.ShardLoad{Tests: 5, Millis: 616}},
		// The same for a test the map holds without a time.
		{"a test the map holds no time of", recorded(map[string]int64{"m/a TestA1": 100, "m/a TestA2": 300, "m/a TestA3": 0, "m/b TestB1": 7, "m/b TestB2": 9}), testimpact.ShardLoad{Tests: 5, Millis: 616}},
		// m/b has no time: its two tests count as the 150 ms of the
		// module's mean, (100 + 300 + 50) / 3.
		{"a package the map holds no time of", recorded(map[string]int64{"m/a TestA1": 100, "m/a TestA2": 300, "m/a TestA3": 50}), testimpact.ShardLoad{Tests: 5, Millis: 750}},
		// A test the tree no longer has is not recorded: it counts for
		// nothing.
		{"a test the tree no longer has", recorded(map[string]int64{"m/a TestA1": 100, "m/a TestA2": 300, "m/a TestA3": 50, "m/b TestB1": 7, "m/b TestB2": 9, "m/gone TestZ": 90_000}), testimpact.ShardLoad{Tests: 5, Millis: 466}},
		{"a map without a time", recorded(map[string]int64{"m/a TestA1": 0}), testimpact.ShardLoad{Tests: 5}},
		{"no map", nil, testimpact.ShardLoad{Tests: 5}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got, want := testimpact.ShardLoads(c.m, tests, 1), []testimpact.ShardLoad{c.want}; !slices.Equal(got, want) {
				t.Errorf("the load of the one shard = %+v, want %+v", got, want)
			}
		})
	}
}

// The tests are dealt by their weights and, where those are the same, by
// their names, so the loads are the same however often they are asked for.
func TestTheSameTestsAndMapGiveTheSameShardLoadsEveryTime(t *testing.T) {
	t.Parallel()
	tests := map[string][]string{"m/a": {"TestA", "TestB"}, "m/b": {"TestA", "TestB"}, "m/c": {"TestA", "TestB"}, "m/d": {"TestA", "TestB"}}
	m := recorded(map[string]int64{
		"m/a TestA": 10, "m/a TestB": 10, "m/b TestA": 20, "m/b TestB": 20,
		"m/c TestA": 30, "m/c TestB": 30, "m/d TestA": 40, "m/d TestB": 40,
	})
	// m/d and m/a in the first shard, m/c and m/b in the second: the
	// heaviest first, each to the shard that carries least.
	want := []testimpact.ShardLoad{{Tests: 4, Millis: 100}, {Tests: 4, Millis: 100}}
	for range 50 {
		if got := testimpact.ShardLoads(m, tests, 2); !slices.Equal(got, want) {
			t.Fatalf("the loads of two shards = %+v, want %+v every time", got, want)
		}
	}
	if got := testimpact.ShardLoads(m, tests, 0); len(got) != 0 {
		t.Errorf("the loads of no shard = %+v, want none", got)
	}
}
