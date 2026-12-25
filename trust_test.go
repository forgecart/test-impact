// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
)

// fullRunAt is the RecordedAt of the new map of the full runs of these
// tests: the time every step of a level is judged at.
var fullRunAt = time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

// stampBefore is the time d before fullRunAt, as a level file holds it.
func stampBefore(d time.Duration) string {
	return fullRunAt.Add(-d).Format(time.RFC3339)
}

// sharedTrust is a trust section in shadow whose sometimes and stale may
// narrow one level, with a window of three exposures, no reach miss
// allowed, a step at most each day and a cooldown of a week.
func sharedTrust() testimpact.Trust {
	return testimpact.Trust{
		Mode:  testimpact.TrustShadow,
		Scope: testimpact.ScopeModule,
		Ladders: map[testimpact.RuleID][]string{
			testimpact.RuleSometimes: {"package", "function"},
			testimpact.RuleStale:     {"db+came", "came"},
		},
		Shared: testimpact.SharedTrust{
			Narrow:   testimpact.Narrow{Window: 3, MaxReachMisses: 0, FewRunners: 50, Step: 1, Every: 24 * time.Hour},
			OnMiss:   testimpact.MoveReset,
			Steps:    1,
			RuleGap:  testimpact.MoveNone,
			Cooldown: 7 * 24 * time.Hour,
		},
	}
}

// exposedLandings are n landings, each judged at every rule's widest level
// but rule at level, whose next level of rule left out a test; misses are
// the reach misses of each, by its place.
func exposedLandings(n int, rule testimpact.RuleID, level string, misses map[int][]string) []testimpact.LevelLanding {
	var out []testimpact.LevelLanding
	for i := range n {
		effective := map[testimpact.RuleID]string{}
		for _, l := range testimpact.Rules() {
			effective[l.Rule] = l.Levels[0]
		}
		effective[rule] = level
		out = append(out, testimpact.LevelLanding{
			Commit:    fmt.Sprintf("%040d", i+1),
			Effective: effective,
			Exposed:   map[testimpact.RuleID][]string{rule: misses[i]},
		})
	}
	return out
}

// exposures are the exposures of the landings, n from first, as a level
// file holds them.
func exposures(first, n int) []testimpact.LevelExposure {
	var out []testimpact.LevelExposure
	for i := first; i < first+n; i++ {
		out = append(out, testimpact.LevelExposure{Landing: fmt.Sprintf("%040d", i+1)})
	}
	return out
}

// A rule's shared level narrows one step after a whole window of exposures
// at its level without a reach miss, once each every, never within the
// cooldown after a widening, never past its floor; a failed test its level
// left out widens it by onMiss; and nothing moves but the rule the
// evidence is of.
func TestTheSharedLevelMovesByItsEvidence(t *testing.T) {
	t.Parallel()
	sometimes, stale := testimpact.RuleSometimes, testimpact.RuleStale
	now := fullRunAt.Format(time.RFC3339)
	cases := []struct {
		name   string
		trust  func(*testimpact.Trust)
		before map[testimpact.RuleID]testimpact.RuleState
		ev     testimpact.LevelEvidence
		// want are the states of the rules that move or keep history; every
		// other rule is at its widest with none.
		want map[testimpact.RuleID]testimpact.RuleState
		// why is a part of what the move of sometimes says.
		why string
	}{
		{
			name: "two exposures of a window of three hold it",
			ev:   testimpact.LevelEvidence{Landings: exposedLandings(2, sometimes, "package", nil)},
			want: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", Exposures: exposures(0, 2)}},
			why:  "held: 2 of 3 exposures",
		},
		{
			name: "three exposures without a reach miss narrow it, and its window starts empty",
			ev:   testimpact.LevelEvidence{Landings: exposedLandings(3, sometimes, "package", nil)},
			want: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function", LastNarrow: now}},
			why:  "narrowed: 3 exposures, 0 reach misses",
		},
		{
			name:   "the exposures of the runs before count, each landing once",
			before: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", Exposures: exposures(0, 2)}},
			ev:     testimpact.LevelEvidence{Landings: exposedLandings(2, sometimes, "package", nil)},
			want:   map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", Exposures: exposures(0, 2)}},
			why:    "held: 2 of 3 exposures",
		},
		{
			name: "a landing twice in one run, as by a plan made again and by its gate's plan, counts once",
			ev:   testimpact.LevelEvidence{Landings: append(exposedLandings(2, sometimes, "package", nil), exposedLandings(1, sometimes, "package", nil)...)},
			want: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", Exposures: exposures(0, 2)}},
			why:  "held: 2 of 3 exposures",
		},
		{
			name:   "a third landing after two counted before narrows it",
			before: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", Exposures: exposures(0, 2)}},
			ev:     testimpact.LevelEvidence{Landings: exposedLandings(3, sometimes, "package", nil)},
			want:   map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function", LastNarrow: now}},
			why:    "narrowed",
		},
		{
			name: "one reach miss in the window holds it",
			ev:   testimpact.LevelEvidence{Landings: exposedLandings(3, sometimes, "package", map[int][]string{1: {"e2e/a TestG"}})},
			want: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", Exposures: []testimpact.LevelExposure{
				{Landing: fmt.Sprintf("%040d", 1)}, {Landing: fmt.Sprintf("%040d", 2), ReachMisses: []string{"e2e/a TestG"}}, {Landing: fmt.Sprintf("%040d", 3)},
			}}},
			why: "held: 1 reach misses in its last 3 exposures, more than 0",
		},
		{
			name: "the window keeps the last exposures: the reach miss falls out of it",
			ev:   testimpact.LevelEvidence{Landings: exposedLandings(4, sometimes, "package", map[int][]string{0: {"e2e/a TestG"}})},
			want: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function", LastNarrow: now}},
			why:  "narrowed: 3 exposures, 0 reach misses",
		},
		{
			name: "a landing judged at another level is no exposure of this one",
			ev:   testimpact.LevelEvidence{Landings: exposedLandings(3, sometimes, "function", nil)},
			want: map[testimpact.RuleID]testimpact.RuleState{},
			why:  "held: 0 of 3 exposures",
		},
		{
			name:   "every: no step within a day of the last",
			before: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", LastNarrow: stampBefore(23 * time.Hour)}},
			ev:     testimpact.LevelEvidence{Landings: exposedLandings(3, sometimes, "package", nil)},
			want:   map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", Exposures: exposures(0, 3), LastNarrow: stampBefore(23 * time.Hour)}},
			why:    "held: it narrowed at " + stampBefore(23*time.Hour) + ", less than 1d before",
		},
		{
			name:   "every: a step a day after the last",
			before: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", LastNarrow: stampBefore(24 * time.Hour)}},
			ev:     testimpact.LevelEvidence{Landings: exposedLandings(3, sometimes, "package", nil)},
			want:   map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function", LastNarrow: now}},
			why:    "narrowed",
		},
		{
			name:   "cooldown: no step within a week of a widening",
			before: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", LastWiden: stampBefore(6 * 24 * time.Hour)}},
			ev:     testimpact.LevelEvidence{Landings: exposedLandings(3, sometimes, "package", nil)},
			want:   map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", Exposures: exposures(0, 3), LastWiden: stampBefore(6 * 24 * time.Hour)}},
			why:    "held: it widened at " + stampBefore(6*24*time.Hour) + ", less than 7d before",
		},
		{
			name:   "cooldown: a step a week after it",
			before: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", LastWiden: stampBefore(7 * 24 * time.Hour)}},
			ev:     testimpact.LevelEvidence{Landings: exposedLandings(3, sometimes, "package", nil)},
			want:   map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function", LastNarrow: now, LastWiden: stampBefore(7 * 24 * time.Hour)}},
			why:    "narrowed",
		},
		{
			name:   "the floor: a rule at its floor does not narrow",
			before: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function"}},
			ev:     testimpact.LevelEvidence{Landings: exposedLandings(3, sometimes, "function", nil)},
			want:   map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function", Exposures: exposures(0, 3)}},
			why:    "held: at its floor",
		},
		{
			name:  "the floor: a locked rule does not narrow",
			trust: func(t *testimpact.Trust) { delete(t.Ladders, testimpact.RuleSometimes) },
			ev:    testimpact.LevelEvidence{Landings: exposedLandings(3, sometimes, "package", nil)},
			want:  map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", Exposures: exposures(0, 3)}},
			why:   "held: at its floor",
		},
		{
			name:   "the floor: a level narrower than the floor is put back to it",
			trust:  func(t *testimpact.Trust) { delete(t.Ladders, testimpact.RuleSometimes) },
			before: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function", Exposures: exposures(0, 2)}},
			want:   map[testimpact.RuleID]testimpact.RuleState{},
			why:    "put back to its floor package",
		},
		{
			name:   "onMiss reset: a failed test its level left out widens it to its widest",
			before: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function", Exposures: exposures(0, 2), LastNarrow: stampBefore(30 * 24 * time.Hour)}},
			ev:     testimpact.LevelEvidence{Missed: map[testimpact.RuleID][]string{sometimes: {"e2e/a TestG"}}},
			want:   map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", LastNarrow: stampBefore(30 * 24 * time.Hour), LastWiden: now}},
			why:    "widened: 1 failed tests its narrower level left out (e2e/a TestG)",
		},
		{
			name:   "onMiss step with steps 2: two levels toward the widest, no further than it",
			trust:  func(t *testimpact.Trust) { t.Shared.OnMiss, t.Shared.Steps = testimpact.MoveStep, 2 },
			before: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function"}},
			ev:     testimpact.LevelEvidence{Missed: map[testimpact.RuleID][]string{sometimes: {"e2e/a TestG"}}},
			want:   map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", LastWiden: now}},
			why:    "widened",
		},
		{
			name:   "a widened rule counts no exposure of its run and does not narrow in it",
			before: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function"}},
			ev: testimpact.LevelEvidence{
				Landings: exposedLandings(3, sometimes, "package", nil),
				Missed:   map[testimpact.RuleID][]string{sometimes: {"e2e/a TestG"}},
			},
			want: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "package", LastWiden: now}},
			why:  "widened",
		},
		{
			name: "only the named rule moves: a miss of stale leaves sometimes as it was",
			before: map[testimpact.RuleID]testimpact.RuleState{
				sometimes: {Level: "function", Exposures: exposures(0, 1), LastNarrow: stampBefore(48 * time.Hour)},
				stale:     {Level: "came", Exposures: exposures(0, 2)},
			},
			ev: testimpact.LevelEvidence{Missed: map[testimpact.RuleID][]string{stale: {"e2e/a TestG"}}},
			want: map[testimpact.RuleID]testimpact.RuleState{
				sometimes: {Level: "function", Exposures: exposures(0, 1), LastNarrow: stampBefore(48 * time.Hour)},
				stale:     {Level: "db+came", LastWiden: now},
			},
			why: "held: at its floor (1 exposures, 0 reach misses)",
		},
		{
			name: "only the named rule moves: exposures of sometimes narrow sometimes alone",
			ev:   testimpact.LevelEvidence{Landings: exposedLandings(3, sometimes, "package", nil)},
			want: map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function", LastNarrow: now}},
			why:  "narrowed",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			trust := sharedTrust()
			if c.trust != nil {
				c.trust(&trust)
			}
			got, moves := trust.MoveShared(c.before, c.ev, fullRunAt)
			want := map[testimpact.RuleID]testimpact.RuleState{}
			for _, l := range testimpact.Rules() {
				want[l.Rule] = testimpact.RuleState{Level: l.Levels[0]}
				if state, ok := c.want[l.Rule]; ok {
					want[l.Rule] = state
				}
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the states =\n%+v\nwant\n%+v", got, want)
			}
			if len(moves) != len(testimpact.Rules()) {
				t.Fatalf("%d moves, want one for each of the %d rules: %+v", len(moves), len(testimpact.Rules()), moves)
			}
			for i, l := range testimpact.Rules() {
				if moves[i].Rule != l.Rule || moves[i].To != got[l.Rule].Level {
					t.Errorf("move %d = %+v, want %s to %s", i, moves[i], l.Rule, got[l.Rule].Level)
				}
			}
			if !strings.Contains(moves[0].Why, c.why) {
				t.Errorf("sometimes: %q, want it to say %q", moves[0].Why, c.why)
			}
			// What it was handed it leaves as it was.
			if c.before[sometimes].Exposures != nil && len(got[sometimes].Exposures) > 0 && &got[sometimes].Exposures[0] == &c.before[sometimes].Exposures[0] {
				t.Errorf("the exposures after share their array with the state before")
			}
		})
	}
}

// On a ladder longer than any rule has yet, onMiss step widens by steps
// levels and reset to the widest, and a narrowing never passes the floor.
func TestALevelMovesAlongItsLadderByItsSteps(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name                     string
		move                     testimpact.Move
		place, steps, floor      int
		wantWidened, wantNarrows int
	}{
		{"reset from the third level", testimpact.MoveReset, 2, 1, 2, 0, 2},
		{"step 1 from the third level", testimpact.MoveStep, 2, 1, 2, 1, 2},
		{"step 2 from the third level", testimpact.MoveStep, 2, 2, 2, 0, 2},
		{"step 2 from the second level stops at the widest", testimpact.MoveStep, 1, 2, 2, 0, 2},
		{"step 2 from the widest stays", testimpact.MoveStep, 0, 2, 2, 0, 2},
		{"step 1 from the widest narrows one, short of the floor", testimpact.MoveStep, 0, 1, 2, 0, 1},
		{"a narrowing by 3 stops at the floor", testimpact.MoveStep, 0, 3, 1, 0, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := testimpact.Widened(c.place, c.move, c.steps); got != c.wantWidened {
				t.Errorf("widened to %d, want %d", got, c.wantWidened)
			}
			if got := testimpact.Narrowed(c.place, c.steps, c.floor); got != c.wantNarrows {
				t.Errorf("narrowed to %d, want %d", got, c.wantNarrows)
			}
		})
	}
}

// On a ladder of three levels, MoveShared widens by onMiss as the config
// says (reset to the widest, step by steps levels) and narrows by
// narrow.step levels, never past the floor.
func TestMoveSharedStepsAlongALadderOfThreeLevels(t *testing.T) {
	t.Parallel()
	sometimes := testimpact.RuleSometimes
	three := []string{"package", "middle", "function"}
	cases := []struct {
		name   string
		trust  func(*testimpact.Trust)
		level  string
		missed bool
		want   string
	}{
		{"onMiss reset from the third level", func(t *testimpact.Trust) { t.Shared.OnMiss = testimpact.MoveReset }, "function", true, "package"},
		{"onMiss step, steps 1, from the third level", func(t *testimpact.Trust) { t.Shared.OnMiss, t.Shared.Steps = testimpact.MoveStep, 1 }, "function", true, "middle"},
		{"onMiss step, steps 2, from the third level", func(t *testimpact.Trust) { t.Shared.OnMiss, t.Shared.Steps = testimpact.MoveStep, 2 }, "function", true, "package"},
		{"narrow.step 1", func(t *testimpact.Trust) { t.Shared.Narrow.Step = 1 }, "package", false, "middle"},
		{"narrow.step 2", func(t *testimpact.Trust) { t.Shared.Narrow.Step = 2 }, "package", false, "function"},
		{"narrow.step 2 stops at a floor of middle", func(t *testimpact.Trust) {
			t.Shared.Narrow.Step = 2
			t.Ladders[testimpact.RuleSometimes] = []string{"package", "middle"}
		}, "package", false, "middle"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			trust := sharedTrust()
			trust.Ladders = map[testimpact.RuleID][]string{sometimes: three}
			c.trust(&trust)
			ev := testimpact.LevelEvidence{Landings: exposedLandings(3, sometimes, c.level, nil)}
			if c.missed {
				ev = testimpact.LevelEvidence{Missed: map[testimpact.RuleID][]string{sometimes: {"e2e/a TestG"}}}
			}
			got, _ := testimpact.MoveSharedOn(trust, []testimpact.Ladder{{Rule: sometimes, Levels: three}}, map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: c.level}}, ev, fullRunAt)
			if got[sometimes].Level != c.want {
				t.Errorf("sometimes = %+v, want %s", got[sometimes], c.want)
			}
		})
	}
}

// A full run moves the levels of its scope key alone: the module's own
// for scope module, the key "" for scope repo; every other key of the file
// stays as it was.
func TestAFullRunMovesOnlyItsScopeKey(t *testing.T) {
	t.Parallel()
	other := map[testimpact.RuleID]testimpact.RuleState{testimpact.RuleSometimes: {Level: "function", Exposures: exposures(0, 1)}}
	for scope, key := range map[testimpact.TrustScope]string{testimpact.ScopeModule: "e2e", testimpact.ScopeRepo: ""} {
		t.Run(string(scope), func(t *testing.T) {
			t.Parallel()
			trust := sharedTrust()
			trust.Scope = scope
			before := &testimpact.LevelFile{Format: testimpact.LevelFormat, Module: "e2e", MapCommit: "a", Levels: map[string]map[testimpact.RuleID]testimpact.RuleState{
				"libs/other": other, "e2e": {}, "": {},
			}}
			ev := testimpact.LevelEvidence{Landings: exposedLandings(3, testimpact.RuleSometimes, "package", nil)}
			next, _ := trust.NextLevels(before, "e2e", "b", ev, fullRunAt)
			if next.MapCommit != "b" || next.Module != "e2e" || next.Format != testimpact.LevelFormat {
				t.Errorf("the file is of %s at %s, format %d; want e2e at b, format %d", next.Module, next.MapCommit, next.Format, testimpact.LevelFormat)
			}
			if got := next.Levels[key][testimpact.RuleSometimes].Level; got != "function" {
				t.Errorf("sometimes under %q = %q, want it narrowed to function", key, got)
			}
			for _, untouched := range []string{"libs/other", "e2e", ""} {
				if untouched == key {
					continue
				}
				if want := before.Levels[untouched]; !reflect.DeepEqual(next.Levels[untouched], want) {
					t.Errorf("under %q = %+v, want it as it was, %+v", untouched, next.Levels[untouched], want)
				}
			}
		})
	}
}

// A test that a narrower level left out is a reach miss of a landing when
// its new record executes a function the landing changed or added that its
// record before did not, and fewer than fewRunners tests of the new map
// execute that function: with 3 runners it is one, with 60 it is not.
func TestAReachMissIsADroppedTestThatCameToRunAFunctionFewRun(t *testing.T) {
	t.Parallel()
	const dropped = "e2e/a TestG"
	maps := func(runners int, before bool) (*testimpact.Map, *testimpact.Map) {
		g := testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true}, Funcs: []string{"libs/p/p.go#G"}}
		if before {
			g.Funcs = append(g.Funcs, "libs/p/p.go#New")
		}
		old := testimpact.Build("a", "e2e", []string{"libs/p/p.go#New"}, []testimpact.Recorded{g}, nil)
		recorded := []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true}, Funcs: []string{"libs/p/p.go#G", "libs/p/p.go#New"}}}
		for i := range runners - 1 {
			recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/b", Name: fmt.Sprintf("TestRuns%02d", i), Passed: true}, Funcs: []string{"libs/p/p.go#New"}})
		}
		return old, testimpact.Build("b", "e2e", nil, recorded, nil)
	}
	cases := []struct {
		name    string
		runners int
		before  bool
		changed []string
		want    []string
	}{
		{"3 tests run the added function", 3, false, []string{"libs/p/p.go#F", "libs/p/p.go#New"}, []string{dropped}},
		{"60 tests run it", 60, false, []string{"libs/p/p.go#F", "libs/p/p.go#New"}, nil},
		{"49 tests run it, fewer than fewRunners", 49, false, []string{"libs/p/p.go#New"}, []string{dropped}},
		{"50 tests run it, as many as fewRunners", 50, false, []string{"libs/p/p.go#New"}, nil},
		{"its record before ran it too", 3, true, []string{"libs/p/p.go#New"}, nil},
		{"the landing did not change it", 3, false, []string{"libs/p/p.go#F"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			before, after := maps(c.runners, c.before)
			judge := testimpact.NewReachJudge(before, after)
			if got := judge.Misses(c.changed, []string{dropped, "e2e/a TestNotInTheMap"}, 50); !slices.Equal(got, c.want) {
				t.Errorf("the reach misses = %q, want %q", got, c.want)
			}
		})
	}
}
