// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// withTrust is a copy of in whose config is in shadow with the ladders
// given, every other rule locked at its widest.
func withTrust(in testimpact.Input, ladders map[testimpact.RuleID][]string) testimpact.Input {
	cfg := *in.Config
	cfg.Trust.Mode = testimpact.TrustShadow
	cfg.Trust.Scope = testimpact.ScopeModule
	cfg.Trust.Ladders = ladders
	in.Config = &cfg
	return in
}

// everyRuleNarrows are ladders that let every rule narrow to its last
// level.
func everyRuleNarrows() map[testimpact.RuleID][]string {
	ladders := map[testimpact.RuleID][]string{}
	for _, l := range testimpact.Rules() {
		ladders[l.Rule] = l.Levels
	}
	return ladders
}

// shadowOf selects in at the widest levels, and works out the levels of
// that plan from the shared levels text.
func shadowOf(t *testing.T, in testimpact.Input, shared, problem string) (testimpact.Plan, *testimpact.PlanLevels) {
	t.Helper()
	levels, err := testimpact.ParseLevels(shared)
	if err != nil {
		t.Fatalf("levels %q: %v", shared, err)
	}
	plan := selectPlan(t, in)
	pl, _ := testimpact.ShadowLevels(in, plan, levels, problem, nil)
	return plan, pl
}

// widestByRule is every rule that a config judges without naming it at its
// widest, by rule.
func widestByRule() map[testimpact.RuleID]string {
	out := map[testimpact.RuleID]string{}
	for _, l := range (testimpact.Trust{}).Rules() {
		out[l.Rule] = l.Levels[0]
	}
	return out
}

// Without a level file every rule is at its widest: the levels pick what
// the plan picks, and the next level of every rule is worked out with what
// it would leave out, past the floor of a rule that is locked.
func TestShadowWithoutALevelFileJudgesEveryRulesNextLevel(t *testing.T) {
	t.Parallel()
	// Each knob's fixture, and the rule whose next level leaves out its
	// tests.
	fixtures := []struct {
		rule    testimpact.RuleID
		in      testimpact.Input
		dropped []string
	}{
		{testimpact.RuleSometimes, sometimesFixture(t), []string{"e2e/a TestG"}},
		{testimpact.RuleStale, staleFixture(t, map[string]string{"db/migrations/team/2.sql": "CREATE TABLE marks (id int PRIMARY KEY);\n", "libs/q/q.go": "package q\n\nfunc G() int { return 2 }\n"}, nil), []string{"e2e/a TestStale"}},
		{testimpact.RuleRegistration, registryKnobInput(t, registryKnobMap(t), map[string][2]string{"libs/i/w.go": {"", registering("", "", pass)}}), []string{"e2e/a TestB", "e2e/b TestC"}},
		{testimpact.RuleStartup, registryKnobInput(t, registryKnobMap(t), map[string][2]string{"libs/i/w.go": {"", registering("", "", pass+"\tprintln(\"registered\")\n")}}), []string{"e2e/a TestA", "e2e/a TestD", "e2e/b TestE"}},
		{testimpact.RuleDeclUses, declUsesFixture(t, false, map[string]string{"libs/d/d.go": limits(6, false)}), []string{"e2e/d TestRead", "e2e/d TestTwice", "e2e/d TestVars", "e2e/t TestOne"}},
	}
	for _, f := range fixtures {
		t.Run(string(f.rule), func(t *testing.T) {
			t.Parallel()
			// The neutral trust: every rule locked at its widest.
			in := withTrust(f.in, nil)
			plan, pl := shadowOf(t, in, "", "no level file was given")
			if pl.Problem != "no level file was given" || pl.From != nil {
				t.Errorf("problem %q, from %+v", pl.Problem, pl.From)
			}
			if !reflect.DeepEqual(pl.Effective, widestByRule()) || !reflect.DeepEqual(pl.Shared, widestByRule()) {
				t.Errorf("effective %v, shared %v; want every rule at its widest", pl.Effective, pl.Shared)
			}
			if pl.Picked != len(plan.Picks) || pl.PickedMillis != plan.PickedMillis || len(pl.Dropped) != 0 {
				t.Errorf("picked %d (%d ms), dropped %v; want the plan's %d (%d ms) and nothing dropped", pl.Picked, pl.PickedMillis, pl.Dropped, len(plan.Picks), plan.PickedMillis)
			}
			if len(pl.Next) != len(in.Config.Trust.Rules()) {
				t.Errorf("next %+v, want every rule", pl.Next)
			}
			for _, l := range in.Config.Trust.Rules() {
				next, ok := pl.Next[l.Rule]
				if !ok || next.Level != l.Levels[1] || !next.BeyondFloor {
					t.Errorf("next %s: %+v, want %s beyond the floor", l.Rule, next, l.Levels[1])
				}
				if next.Picks+len(next.Dropped) != len(plan.Picks) {
					t.Errorf("next %s: %d picks and %d dropped of the plan's %d", l.Rule, next.Picks, len(next.Dropped), len(plan.Picks))
				}
			}
			if got := pl.Next[f.rule].Dropped; !slices.Equal(got, f.dropped) {
				t.Errorf("next %s dropped %q, want %q", f.rule, got, f.dropped)
			}
		})
	}
}

// sometimesFixture is the change of TestSometimesAtFunctionPicksOnlyTheFunctionsOwnTests:
// F, which a test executes only sometimes, changed in libs/p.
func sometimesFixture(t *testing.T) testimpact.Input {
	t.Helper()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/a", "TestF", 10, []string{"libs/p/p.go#F"}),
		passedTest("e2e/a", "TestG", 20, []string{"libs/p/q.go#G"}),
		passedTest("e2e/b", "TestZ", 30, []string{"libs/z/z.go#Z"}),
	}, nil)
	m.Sometimes = []int{slices.Index(m.Funcs, "libs/p/p.go#F")}
	old := map[string]string{"libs/p/p.go": "package p\n\nfunc F() int { return 1 }\n", "libs/p/q.go": "package p\n\nfunc G() int { return 1 }\n"}
	updated := maps.Clone(old)
	updated["libs/p/p.go"] = "package p\n\nfunc F() int { return 2 }\n"
	return testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: map[string][]string{"e2e/a": {"TestF", "TestG"}, "e2e/b": {"TestZ"}},
		Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: "libs/p/p.go", Status: 'M'}}, Blocks: true}
}

// At sometimes=function, with a ladder that lets it narrow so far, the
// plan is the widest one, and the levels say which tests sometimes left
// out and what the narrower plan would run.
func TestShadowAtALevelNamesWhatItLeavesOutByItsRule(t *testing.T) {
	t.Parallel()
	in := withTrust(sometimesFixture(t), map[testimpact.RuleID][]string{testimpact.RuleSometimes: {"package", "function"}})
	plan, pl := shadowOf(t, in, "sometimes=function", "")
	if want := []string{"e2e/a TestF", "e2e/a TestG"}; !slices.Equal(slices.Sorted(maps.Keys(pickedIDs(plan))), want) {
		t.Errorf("the plan picks %q, want the widest plan's %q", slices.Sorted(maps.Keys(pickedIDs(plan))), want)
	}
	if want := map[string][]string{"sometimes": {"e2e/a TestG"}}; !reflect.DeepEqual(pl.Dropped, want) {
		t.Errorf("dropped %v, want %v", pl.Dropped, want)
	}
	if pl.Picked != 1 || pl.PickedMillis != 10 || pl.Picked >= len(plan.Picks) {
		t.Errorf("picked %d (%d ms), want 1 (10 ms), below the plan's %d", pl.Picked, pl.PickedMillis, len(plan.Picks))
	}
	if pl.Shared[testimpact.RuleSometimes] != "function" || pl.Effective[testimpact.RuleSometimes] != "function" {
		t.Errorf("shared %v, effective %v; want sometimes=function in both", pl.Shared, pl.Effective)
	}
	// sometimes is at the end of its ladder: no next level of it.
	if _, ok := pl.Next[testimpact.RuleSometimes]; ok || len(pl.Next) != len(in.Config.Trust.Rules())-1 {
		t.Errorf("next %+v, want every rule but sometimes", pl.Next)
	}
}

// A level narrower than the rule's floor is clamped to the floor: the
// shared level is kept as the file says, and the plan is judged at the
// floor.
func TestALevelNarrowerThanItsFloorIsClampedToTheFloor(t *testing.T) {
	t.Parallel()
	trust := testimpact.Trust{Ladders: map[testimpact.RuleID][]string{testimpact.RuleStale: {"db+came", "came"}}}
	shared, err := testimpact.ParseLevels("sometimes=function,stale=came,startup=probe")
	if err != nil {
		t.Fatalf("levels: %v", err)
	}
	if got := trust.Clamp(shared); got != (testimpact.Levels{Stale: "came"}) {
		t.Errorf("Clamp(%s) = %+v, want stale=came alone: sometimes and startup are locked", shared, got)
	}
	in := withTrust(sometimesFixture(t), nil)
	plan, pl := shadowOf(t, in, "sometimes=function", "")
	if pl.Shared[testimpact.RuleSometimes] != "function" || pl.Effective[testimpact.RuleSometimes] != "package" {
		t.Errorf("shared %v, effective %v; want sometimes shared at function and effective at package", pl.Shared, pl.Effective)
	}
	if pl.Picked != len(plan.Picks) || len(pl.Dropped) != 0 {
		t.Errorf("picked %d, dropped %v; want the plan's %d and nothing dropped", pl.Picked, pl.Dropped, len(plan.Picks))
	}
	if next := pl.Next[testimpact.RuleSometimes]; next.Level != "function" || !next.BeyondFloor || !slices.Equal(next.Dropped, []string{"e2e/a TestG"}) {
		t.Errorf("next sometimes %+v, want function beyond the floor, dropping TestG", next)
	}
}

// A test that two narrowed rules each reach on their own is left out only
// by both together: putting either back picks it again, so no single rule
// owns it, and it goes under combined.
func TestATestOnlyTwoRulesTogetherDropIsCombined(t *testing.T) {
	t.Parallel()
	// TestA executed F, which a test executes only sometimes; TestB
	// executed G of the same package; TestC, the cheapest, executed
	// neither. One binary links libs/i, whose initialiser changes too.
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/a", "TestA", 30, []string{"libs/i/f.go#F"}),
		passedTest("e2e/a", "TestB", 20, []string{"libs/i/g.go#G"}),
		passedTest("e2e/a", "TestC", 10, nil),
	}, nil)
	m.Sometimes = []int{slices.Index(m.Funcs, "libs/i/f.go#F")}
	m.SetLinked(map[string][]string{"e2e/a": {mp + "libs/i", "expvar"}})
	old := map[string]string{
		"libs/i/f.go": "package i\n\nfunc F() int { return 1 }\n", "libs/i/g.go": "package i\n\nfunc G() int { return 1 }\n",
		"libs/i/v.go": "package i\n\nimport \"expvar\"\n\nvar _ = expvar.NewInt(\"x\")\n",
	}
	updated := maps.Clone(old)
	updated["libs/i/f.go"] = "package i\n\nfunc F() int { return 2 }\n"
	updated["libs/i/v.go"] = "package i\n\nimport \"expvar\"\n\nvar _ = expvar.NewInt(\"y\")\n"
	in := withTrust(testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: map[string][]string{"e2e/a": {"TestA", "TestB", "TestC"}},
		Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: "libs/i/f.go", Status: 'M'}, {Path: "libs/i/v.go", Status: 'M'}}},
		map[testimpact.RuleID][]string{testimpact.RuleSometimes: {"package", "function"}, testimpact.RuleStartup: {"every-linker", "probe"}})
	plan, pl := shadowOf(t, in, "sometimes=function,startup=probe", "")
	if len(plan.Picks) != 3 {
		t.Fatalf("the plan picks %q, want every test", slices.Sorted(maps.Keys(pickedIDs(plan))))
	}
	if want := map[string][]string{testimpact.Combined: {"e2e/a TestB"}}; !reflect.DeepEqual(pl.Dropped, want) {
		t.Errorf("dropped %v, want %v", pl.Dropped, want)
	}
	if want := map[string][]testimpact.RuleID{"e2e/a TestB": {testimpact.RuleSometimes, testimpact.RuleStartup}}; !reflect.DeepEqual(pl.CombinedBy, want) {
		t.Errorf("combined by %v, want %v", pl.CombinedBy, want)
	}
	// Each rule alone leaves it in.
	for _, shared := range []string{"sometimes=function", "startup=probe"} {
		_, alone := shadowOf(t, in, shared, "")
		for key, tests := range alone.Dropped {
			if slices.Contains(tests, "e2e/a TestB") {
				t.Errorf("%s alone drops TestB under %s", shared, key)
			}
		}
	}
}

// A level file is read with its digest; one that is not JSON, or names a
// rule or a level this version does not know, fails with CodeLevels. Its
// levels apply only to its own module and map commit, by the scope's key.
func TestALevelFileAppliesOnlyToItsModuleAndMapCommit(t *testing.T) {
	t.Parallel()
	const file = `{"format": 1, "module": "e2e", "mapCommit": "c0", "levels": {"e2e": {"sometimes": {"level": "function"}, "stale": {"level": "came"}}, "": {"stale": {"level": "came"}}}}`
	f, err := testimpact.ReadLevelFile([]byte(file), "levels.json")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(f.Digest) != 12 || strings.Trim(f.Digest, "0123456789abcdef") != "" {
		t.Errorf("digest %q, want 12 hex digits", f.Digest)
	}
	for _, c := range []struct {
		module, commit string
		scope          testimpact.TrustScope
		want           testimpact.Levels
		problem        string
	}{
		{"e2e", "c0", testimpact.ScopeModule, testimpact.Levels{Sometimes: "function", Stale: "came"}, ""},
		{"e2e", "c0", testimpact.ScopeRepo, testimpact.Levels{Stale: "came"}, ""},
		{"e2e", "c1", testimpact.ScopeModule, testimpact.Levels{}, "the level file is of the map commit \"c0\", and the plan's map is of \"c1\""},
		{"web", "c0", testimpact.ScopeModule, testimpact.Levels{}, "the level file is of the module \"e2e\", not web"},
	} {
		got, problem := f.Shared(c.module, c.commit, c.scope)
		if got != c.want || problem != c.problem {
			t.Errorf("%s at %s, scope %s: %+v, %q; want %+v, %q", c.module, c.commit, c.scope, got, problem, c.want, c.problem)
		}
	}
	none, err := testimpact.ReadLevelFile([]byte(`{"format": 1, "module": "e2e", "mapCommit": "c0", "levels": {"web": {}}}`), "levels.json")
	if _, problem := none.Shared("e2e", "c0", testimpact.ScopeModule); err != nil || !strings.Contains(problem, "no levels for the scope key \"e2e\"") {
		t.Errorf("a file without the module's key: %q, %v", problem, err)
	}
	other, err := testimpact.ReadLevelFile([]byte(`{"format": 2, "module": "e2e", "mapCommit": "c0", "levels": {"e2e": {"sometimes": {"level": "block"}}}}`), "levels.json")
	if _, problem := other.Shared("e2e", "c0", testimpact.ScopeModule); err != nil || !strings.Contains(problem, "format 2") {
		t.Errorf("a file of another format: %q, %v", problem, err)
	}
	for _, bad := range []string{"", "not json", `[1]`, `{"format": 1, "levels": {"e2e": {"flaky": {"level": "all"}}}}`, `{"format": 1, "levels": {"e2e": {"sometimes": {"level": "block"}}}}`} {
		if _, err := testimpact.ReadLevelFile([]byte(bad), "levels.json"); !fail.Has(err, testimpact.CodeLevels) {
			t.Errorf("ReadLevelFile(%q): %v, want %s", bad, err, testimpact.CodeLevels)
		}
	}
}

// A plan without levels is written and printed as before: no levels key,
// no levels line.
func TestAPlanWithoutLevelsIsWrittenAsBefore(t *testing.T) {
	t.Parallel()
	plan := selectPlan(t, sometimesFixture(t))
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var printed bytes.Buffer
	plan.Print(&printed)
	if bytes.Contains(data, []byte(`"levels"`)) || strings.Contains(printed.String(), "levels") {
		t.Errorf("a plan without levels:\n%s\n%s", data, printed.String())
	}
}

// The plan prints what the levels say: the effective levels, what they
// would run and leave out, why every rule is at its widest, and each next
// level.
func TestThePlanPrintsItsLevels(t *testing.T) {
	t.Parallel()
	in := withTrust(sometimesFixture(t), map[testimpact.RuleID][]string{testimpact.RuleSometimes: {"package", "function"}})
	plan, pl := shadowOf(t, in, "sometimes=function", "")
	plan.Levels = pl
	var printed bytes.Buffer
	plan.Print(&printed)
	for _, want := range []string{
		"testimpact: e2e: levels (shadow): sometimes=function: 1 of 3 tests would run (0 s of 0 s as recorded), 1 left out\n",
		"testimpact: e2e: levels (shadow): next stale=came, narrower than its floor: 1 of 3 tests would run (0 s as recorded), 0 more left out\n",
		"testimpact: e2e: levels (shadow): next declUses=direct, narrower than its floor: 1 of 3 tests would run (0 s as recorded), 0 more left out\n",
	} {
		if !strings.Contains(printed.String(), want) {
			t.Errorf("printed\n%s\nwant %q in it", printed.String(), want)
		}
	}
	if strings.Contains(printed.String(), "next sometimes") {
		t.Errorf("printed\n%s\nwant no next level of sometimes, at the end of its ladder", printed.String())
	}
	_, widest := shadowOf(t, withTrust(sometimesFixture(t), nil), "", "no level file was given (-levels)")
	plan.Levels = widest
	printed.Reset()
	plan.Print(&printed)
	for _, want := range []string{
		"testimpact: e2e: levels (shadow): widest: 2 of 3 tests would run (0 s of 0 s as recorded), 0 left out\n",
		"testimpact: e2e: levels (shadow): every rule is at its widest: no level file was given (-levels)\n",
		"testimpact: e2e: levels (shadow): next sometimes=function, narrower than its floor: 1 of 3 tests would run (0 s as recorded), 1 more left out\n",
	} {
		if !strings.Contains(printed.String(), want) {
			t.Errorf("printed\n%s\nwant %q in it", printed.String(), want)
		}
	}
}

// compare names each failed test that the plan picked and the levels
// would have left out, by its rule; the plan's MISS lines are as before.
func TestCompareNamesTheFailuresTheLevelsWouldHaveLeftOut(t *testing.T) {
	t.Parallel()
	plan := testimpact.Plan{
		Module: "e2e", MapCommit: "c0", Mode: testimpact.ModePicked, Tests: 4,
		Picks: []testimpact.Pick{{Package: "e2e/a", Name: "TestF"}, {Package: "e2e/a", Name: "TestG"}, {Package: "e2e/a", Name: "TestH"}},
		Levels: &testimpact.PlanLevels{Mode: testimpact.TrustShadow, Dropped: map[string][]string{
			"sometimes": {"e2e/a TestG"}, testimpact.Combined: {"e2e/a TestH"},
		}},
	}
	plan.Levels.CombinedBy = map[string][]testimpact.RuleID{"e2e/a TestH": {testimpact.RuleSometimes, testimpact.RuleStartup}}
	failures := []testimpact.Failure{{Package: "e2e/a", Name: "TestF"}, {Package: "e2e/a", Name: "TestG"}, {Package: "e2e/a", Name: "TestH"}, {Package: "e2e/b", Name: "TestZ"}}
	shadow := testimpact.Compare(plan, failures)
	want := []testimpact.LevelsMiss{
		{Failure: testimpact.Failure{Package: "e2e/a", Name: "TestG"}, Rules: []string{"sometimes"}},
		{Failure: testimpact.Failure{Package: "e2e/a", Name: "TestH"}, Rules: []string{testimpact.Combined}, CombinedBy: []testimpact.RuleID{testimpact.RuleSometimes, testimpact.RuleStartup}},
	}
	if !reflect.DeepEqual(shadow.LevelsMissed, want) {
		t.Errorf("levels missed %+v, want %+v", shadow.LevelsMissed, want)
	}
	if wantMissed := []testimpact.Failure{{Package: "e2e/b", Name: "TestZ"}}; !slices.Equal(shadow.Missed, wantMissed) {
		t.Errorf("missed %+v, want %+v", shadow.Missed, wantMissed)
	}
	var printed, summary bytes.Buffer
	shadow.Print(&printed)
	shadow.Markdown(&summary)
	for _, want := range []string{
		"testimpact: LEVELS e2e/a TestG: it failed, and the levels would have left it out (sometimes)\n",
		"testimpact: LEVELS e2e/a TestH: it failed, and the levels would have left it out (combined: sometimes, startup)\n",
		"testimpact: e2e: shadow: 4 tests failed, 1 MISS\n",
	} {
		if !strings.Contains(printed.String(), want) {
			t.Errorf("printed\n%s\nwant %q in it", printed.String(), want)
		}
	}
	if !strings.Contains(summary.String(), "- LEVELS `e2e/a TestG`: it failed, and the levels would have left it out (sometimes)") {
		t.Errorf("summary\n%s\nwant the LEVELS line", summary.String())
	}
	// A package that failed as a whole is left out by the levels only
	// where they leave out every test of it the plan picked.
	plan.Picks = append(plan.Picks, testimpact.Pick{Package: "e2e/c", Name: "TestC"}, testimpact.Pick{Package: "e2e/d", Name: "TestD"}, testimpact.Pick{Package: "e2e/d", Name: "TestKept"})
	plan.Levels.Dropped["startup"] = []string{"e2e/c TestC", "e2e/d TestD"}
	whole := testimpact.Compare(plan, []testimpact.Failure{{Package: "e2e/c"}, {Package: "e2e/d"}})
	if want := []testimpact.LevelsMiss{{Failure: testimpact.Failure{Package: "e2e/c"}, Rules: []string{"startup"}}}; !reflect.DeepEqual(whole.LevelsMissed, want) {
		t.Errorf("packages that failed whole: levels missed %+v, want %+v", whole.LevelsMissed, want)
	}
	// A plan without levels names none, and its comparison is written as
	// before.
	plan.Levels = nil
	none := testimpact.Compare(plan, failures)
	data, err := json.Marshal(none)
	if err != nil || len(none.LevelsMissed) != 0 || bytes.Contains(data, []byte("levelsMissed")) {
		t.Errorf("without levels: %+v, %s, %v", none.LevelsMissed, data, err)
	}
}

// A test that only two rules widened together reach is left out by both:
// putting either back alone does not pick it again, so it goes under
// combined, by every rule narrower than its widest.
func TestATestNoSingleRulePicksAgainIsCombined(t *testing.T) {
	t.Parallel()
	// UseTwice names Twice, whose initialiser names Limit, and a test
	// executes it only sometimes; TestOther executed Other of its package.
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/d", "TestTwice", 10, []string{"libs/d/d.go#UseTwice"}),
		passedTest("e2e/d", "TestOther", 10, []string{"libs/d/o.go#Other"}),
	}, map[string]testimpact.Package{"libs/d": {}, "e2e/d": {Imports: []string{"libs/d"}}})
	m.Sometimes = []int{slices.Index(m.Funcs, "libs/d/d.go#UseTwice")}
	body := func(limit string) string {
		return "package d\n\nconst Limit = " + limit + "\n\nvar Twice = Limit * 2\n\nfunc UseTwice() int { return Twice }\n"
	}
	old := map[string]string{"libs/d/d.go": body("5"), "libs/d/o.go": "package d\n\nfunc Other() {}\n"}
	updated := maps.Clone(old)
	updated["libs/d/d.go"] = body("6")
	in := withTrust(testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: map[string][]string{"e2e/d": {"TestOther", "TestTwice"}},
		Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: "libs/d/d.go", Status: 'M'}}},
		map[testimpact.RuleID][]string{testimpact.RuleSometimes: {"package", "function"}, testimpact.RuleDeclUses: {"transitive", "direct"}})
	plan, pl := shadowOf(t, in, "sometimes=function,declUses=direct", "")
	if len(plan.Picks) != 2 {
		t.Fatalf("the plan picks %q, want both tests", slices.Sorted(maps.Keys(pickedIDs(plan))))
	}
	want := map[string][]string{"declUses": {"e2e/d TestTwice"}, testimpact.Combined: {"e2e/d TestOther"}}
	if !reflect.DeepEqual(pl.Dropped, want) {
		t.Errorf("dropped %v, want %v", pl.Dropped, want)
	}
	if want := map[string][]testimpact.RuleID{"e2e/d TestOther": {testimpact.RuleSometimes, testimpact.RuleDeclUses}}; !reflect.DeepEqual(pl.CombinedBy, want) {
		t.Errorf("combined by %v, want %v", pl.CombinedBy, want)
	}
}

// A plan of every test is one at every level: the levels make no
// selection, and say so.
func TestAPlanOfEveryTestIsJudgedAtNoLevel(t *testing.T) {
	t.Parallel()
	in := withTrust(sometimesFixture(t), map[testimpact.RuleID][]string{testimpact.RuleSometimes: {"package", "function"}})
	plan := selectPlan(t, in)
	plan.Stead()
	levels, _ := testimpact.ParseLevels("sometimes=function")
	pl, selections := testimpact.ShadowLevels(in, plan, levels, "", nil)
	if selections != 0 || pl.Picked != plan.Tests || len(pl.Dropped)+len(pl.Next) != 0 || pl.Problem != "the plan runs every test, which no level narrows" {
		t.Errorf("levels %+v after %d selections, want every test picked, none dropped, no next level and the problem", pl, selections)
	}
}

// The plan at a narrower level is a selection of its own, and keeps what
// the caller set on the widest plan beside the selection: the variant whose
// pass it is for, without which run refuses it, and the map's age.
func TestThePlanAtANarrowerLevelKeepsWhatTheCallerSetOnTheWidest(t *testing.T) {
	t.Parallel()
	in := withTrust(sometimesFixture(t), map[testimpact.RuleID][]string{testimpact.RuleSometimes: {"package", "function"}})
	levels, err := testimpact.ParseLevels("sometimes=function")
	if err != nil {
		t.Fatalf("levels: %v", err)
	}
	behind := 3
	widest := selectPlan(t, in)
	widest.Variant, widest.MapRecordedAt, widest.MapCommitsBehind = "proxy", "2026-01-02T03:04:05Z", &behind
	plan, _ := testimpact.OnLevels(in, widest, levels, nil, "", nil)
	if got := slices.Sorted(maps.Keys(pickedIDs(plan))); !slices.Equal(got, []string{"e2e/a TestF"}) {
		t.Fatalf("the plan picks %q, want TestF alone: the plan at sometimes=function", got)
	}
	if plan.Variant != "proxy" {
		t.Errorf("the plan is of the variant %q, want the widest plan's proxy", plan.Variant)
	}
	if plan.MapRecordedAt != widest.MapRecordedAt || !reflect.DeepEqual(plan.MapCommitsBehind, &behind) {
		t.Errorf("the plan %+v does not keep the map's age: recorded %s, %d commits behind", plan, widest.MapRecordedAt, behind)
	}
}
