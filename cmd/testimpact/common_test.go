// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
)

// commonClone is a clone whose 200 tests of e2e/a all executed Start of
// libs/p, which the change since the base touches: the first alone executed Few,
// which stands behind it. It returns the clone and the map's file.
func commonClone(t *testing.T) (*clone, string) {
	t.Helper()
	const before = "package p\n\nfunc Start() int { return 1 }\n\nfunc Few() int { return 2 }\n"
	c := newClone(t)
	c.commits, c.ancestors = []string{firstCommit, "trunk", secondCommit}, []string{firstCommit + " trunk"}
	c.history = []string{firstCommit, secondCommit}
	var tests strings.Builder
	tests.WriteString("package a\n\nimport \"testing\"\n")
	var recorded []testimpact.Recorded
	for at := range 200 {
		name := fmt.Sprintf("Test%03d", at)
		tests.WriteString("\nfunc " + name + "(t *testing.T) {}\n")
		funcs := []string{"libs/p/p.go#Start"}
		if at == 0 {
			funcs = append(funcs, "libs/p/p.go#Few")
		}
		recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: true, Millis: 10}, Funcs: funcs})
	}
	c.blobs[firstCommit+":libs/p/p.go"], c.blobs[firstCommit+":e2e/a/a_test.go"] = before, tests.String()
	c.write("libs/p/p.go", strings.Replace(before, "return 1", "return 3", 1))
	c.write("e2e/a/a_test.go", tests.String())
	c.changed = "M\x00libs/p/p.go\x00"
	c.diffs = map[string]string{firstCommit: c.changed, secondCommit: c.changed, firstCommit + " " + secondCommit: ""}
	m := testimpact.Build(firstCommit, "e2e", nil, recorded, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}})
	m.FullCommit, m.FullAt = firstCommit, theDay.Add(-time.Hour).Format(time.RFC3339)
	return c, c.writeMap("e2e.json.gz", m)
}

// atCommonCover is a level file of the map's commit with common=cover for e2e.
var atCommonCover = `{"format": 1, "module": "e2e", "mapCommit": "` + firstCommit + `", "levels": {"e2e": {"common": {"level": "cover"}}}}`

// In mode on the plan judged from its base is the sample of the tests of common
// code, where the config names the rule and lets it narrow, and the level file
// says cover; where one of these is not so, each test runs.
func TestPlanAtCommonCoverRunsItsSample(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		ladders, levels string
		picks           int
		named           bool
	}{
		"at cover":                     {"{common: [every, cover]}", atCommonCover, 1, true},
		"without a level file":         {"{common: [every, cover]}", "", 200, true},
		"locked":                       {"{common: [every]}", atCommonCover, 200, true},
		"where no ladder names common": {"{sometimes: [package, function]}", atCommonCover, 200, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cl, file := commonClone(t)
			cl.config = shadowConfig(t, "{mode: on, ladders: "+c.ladders+"}")
			args := []string{"-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit}
			if c.levels != "" {
				args = append(args, "-levels", levelFile(t, c.levels))
			}
			printed, written := planBytes(t, cl, args...)
			var p testimpact.Plan
			if err := json.Unmarshal(written, &p); err != nil {
				t.Fatalf("read the plan: %v", err)
			}
			if len(p.Picks) != c.picks || p.Levels == nil {
				t.Fatalf("the plan picks %d tests, want %d\n%s", len(p.Picks), c.picks, printed)
			}
			if named := bytes.Contains(written, []byte(`"common"`)); named != c.named {
				t.Errorf("the plan names common: %v, want %v", named, c.named)
			}
			switch {
			case c.picks == 1:
				if len(p.Levels.Dropped["common"]) != 199 || !strings.HasSuffix(p.Picks[0].Reason, " [level common=cover]") {
					t.Errorf("%d tests dropped under common, the pick's reason %q", len(p.Levels.Dropped["common"]), p.Picks[0].Reason)
				}
			case c.named:
				if next := p.Levels.Next[testimpact.RuleCommon]; next.Level != "cover" || next.Picks != 1 || len(next.Dropped) != 199 {
					t.Errorf("next common = %s, %d picks, %d dropped; want cover, 1 and 199", next.Level, next.Picks, len(next.Dropped))
				}
			}
		})
	}
}

// A plan without -base, one with -every and one with -rest are what they are
// where no ladder names common, byte for byte.
func TestPlanOfNoGateDoesNotKnowCommon(t *testing.T) {
	t.Parallel()
	for name, more := range map[string][]string{"without -base": nil, "-every": {"-every"}, "-rest": {"-rest", "-full-after", "20h", "-full-landings", "10"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var plans [][]byte
			for _, ladders := range []string{"{}", "{common: [every, cover]}"} {
				cl, file := commonClone(t)
				cl.config = shadowConfig(t, "{mode: on, ladders: "+ladders+"}")
				args := []string{"-module", "e2e", "-map", file, "-trunk", "trunk", "-levels", levelFile(t, atCommonCover)}
				_, written := planBytes(t, cl, append(args, more...)...)
				plans = append(plans, written)
			}
			if !bytes.Equal(plans[0], plans[1]) {
				t.Errorf("with the rule named the plan is\n%.2000s\nwant\n%.2000s", plans[1], plans[0])
			}
		})
	}
}

// commonRun is a full run after two landings, whose gate plans picked TestF,
// TestG, TestH and TestNew, which the map before does not hold, and whose next
// level of common left out dropped. runs are the tests whose new record executes
// New, which each landing added to the common code.
func commonRun(t *testing.T, dropped, runs []string) *fullRun {
	t.Helper()
	r := newFullRun(t, "{mode: shadow, ladders: {sometimes: [package, function], common: [every, cover]}, shared: {narrow: {window: 3}}}")
	id := func(names []string) []string {
		var out []string
		for _, name := range names {
			out = append(out, "e2e/a "+name)
		}
		return out
	}
	r.before = testimpact.Build(firstCommit, "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true}, Funcs: []string{"libs/p/p.go#F"}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true}, Funcs: []string{"libs/p/p.go#F"}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestH", Passed: true}, Funcs: []string{"libs/p/p.go#F"}},
	}, nil)
	every := []string{"TestF", "TestG", "TestH", "TestNew"}
	var recorded []testimpact.Recorded
	for _, name := range every {
		funcs := []string{"libs/p/p.go#F"}
		if slices.Contains(runs, name) {
			funcs = append(funcs, "libs/p/p.go#New")
		}
		recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: true}, Funcs: funcs})
	}
	r.fresh = testimpact.Build(landingTwo, "e2e", nil, recorded, nil)
	r.fresh.RecordedAt = fullRunRecordedAt
	r.done.Recorded, r.plan.Tests = id(every), len(every)
	for at := range r.landings {
		selection := r.landings[at].Selections["e2e"]
		selection.Picks, selection.Tests = id(every), len(every)
		selection.Levels.Effective[testimpact.RuleCommon] = "every"
		selection.Levels.Next = map[testimpact.RuleID]testimpact.NextLevel{testimpact.RuleCommon: {Level: "cover", Picks: len(every) - len(dropped), Dropped: id(dropped)}}
		r.landings[at].Selections["e2e"] = selection
	}
	return r
}

// A test that common left out is a reach miss of a landing only where no test
// that the plan at that level picks executes, in its new record, the function
// that the landing brought it: the sample stands for the others.
func TestAReachMissOfCommonIsOneNoPickedTestStandsFor(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name          string
		dropped, runs []string
		// change is made to the full run, where it is set.
		change func(r *fullRun)
		misses []string
	}{
		{name: "one of the two old tests that execute it was picked", dropped: []string{"TestG", "TestF"}, runs: []string{"TestG", "TestH"}},
		{name: "only a new test executes it beside them", dropped: []string{"TestG", "TestH"}, runs: []string{"TestG", "TestH", "TestNew"}},
		{name: "no test that was picked executes it", dropped: []string{"TestG", "TestH"}, runs: []string{"TestG", "TestH"}, misses: []string{"e2e/a TestG", "e2e/a TestH"}},
		{
			// In shadow the plan picks what its levels leave out: that test does
			// not run at the next level either, and stands for no other.
			name: "one that another rule's level left out executes it", dropped: []string{"TestG"}, runs: []string{"TestG", "TestH"},
			change: func(r *fullRun) {
				for _, l := range r.landings {
					l.Selections["e2e"].Levels.Effective[testimpact.RuleSometimes] = "function"
					l.Selections["e2e"].Levels.Dropped = map[string][]string{"sometimes": {"e2e/a TestH"}}
				}
			},
			misses: []string{"e2e/a TestG"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := commonRun(t, c.dropped, c.runs)
			if c.change != nil {
				c.change(r)
			}
			printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
			if err != nil {
				t.Fatalf("levels: %v\n%s", err, printed)
			}
			want := testimpact.RuleState{Level: "every", Exposures: []testimpact.LevelExposure{{Landing: landingOne, ReachMisses: c.misses}, {Landing: landingTwo, ReachMisses: c.misses}}}
			if got := readLevelFile(t, data).Levels["e2e"][testimpact.RuleCommon]; !reflect.DeepEqual(got, want) {
				t.Errorf("common = %+v, want %+v\n%s", got, want, printed)
			}
		})
	}
}

// A failed test of the recording that common left out widens common, and no
// other rule.
func TestAFailedTestCommonLeftOutWidensCommonAlone(t *testing.T) {
	t.Parallel()
	r := commonRun(t, nil, nil)
	r.levelsBefore = &testimpact.LevelFile{Format: testimpact.LevelFormat, Module: "e2e", MapCommit: firstCommit, Levels: map[string]map[testimpact.RuleID]testimpact.RuleState{
		"e2e": {testimpact.RuleSometimes: {Level: "function"}, testimpact.RuleCommon: {Level: "cover"}},
	}}
	for _, l := range r.landings {
		levels := l.Selections["e2e"].Levels
		levels.Effective[testimpact.RuleSometimes], levels.Effective[testimpact.RuleCommon] = "function", "cover"
		levels.Next, levels.Dropped = nil, map[string][]string{"common": {"e2e/a TestG"}}
	}
	r.done.Failed = []string{"e2e/a TestG"}
	printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil {
		t.Fatalf("levels: %v\n%s", err, printed)
	}
	got := readLevelFile(t, data).Levels["e2e"]
	if common := got[testimpact.RuleCommon]; common.Level != "every" || common.LastWiden != fullRunRecordedAt {
		t.Errorf("common = %+v, want it widened to every", common)
	}
	if sometimes := got[testimpact.RuleSometimes]; sometimes.Level != "function" || sometimes.LastWiden != "" {
		t.Errorf("sometimes = %+v, want it left at function", sometimes)
	}
}

// prlevels names common in the own level file only where the config does: a
// version that does not know the rule would set the file aside.
func TestTheOwnLevelFileNamesCommonOnlyWhereTheConfigDoes(t *testing.T) {
	t.Parallel()
	for ladders, want := range map[string]string{"{common: [every]}": "every", "{}": ""} {
		cfg := loadConfig(t, shadowConfig(t, "{mode: shadow, ladders: "+ladders+"}"))
		levels := byRule(cfg.Trust, testimpact.Levels{Common: "every"})
		if got, named := levels[testimpact.RuleCommon]; got != want || named != (want != "") {
			t.Errorf("ladders %s: the own levels are %v, want common at %q", ladders, levels, want)
		}
	}
}
