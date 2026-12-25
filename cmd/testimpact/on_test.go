// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
)

// onSometimes is a trust section in mode on whose sometimes may narrow to
// function.
const onSometimes = "{mode: on, ladders: {sometimes: [package, function]}}"

// shadowSometimes is onSometimes in shadow.
const shadowSometimes = "{mode: shadow, ladders: {sometimes: [package, function]}}"

// planIn runs plan in the clone under the trust section given, and returns
// the plan, what it printed and the plan's file.
func planIn(t *testing.T, c *clone, trust string, args ...string) (testimpact.Plan, string, string) {
	t.Helper()
	c.config = shadowConfig(t, trust)
	printed, written := planBytes(t, c, args...)
	var p testimpact.Plan
	if err := json.Unmarshal(written, &p); err != nil {
		t.Fatalf("read the plan: %v", err)
	}
	file := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(file, written, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	return p, string(printed), file
}

// fromBase are plan's arguments for the change of sometimesClone from its
// base, with the map's file.
func fromBase(file string, more ...string) []string {
	return append([]string{"-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit}, more...)
}

// noneAtFunctionClone is sometimesClone where no test executed F: at the
// widest the change to F picks TestF and TestG by F's package, which both
// executed G, and at sometimes=function it picks none.
func noneAtFunctionClone(t *testing.T) (*clone, string) {
	t.Helper()
	c, _ := twoTests(t)
	m := testimpact.Build(firstCommit, "e2e", []string{"libs/p/p.go#F", "libs/p/p.go#Unused"}, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true, Millis: 400_000}, Funcs: []string{"libs/p/p.go#G"}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true, Millis: 500_000}, Funcs: []string{"libs/p/p.go#G"}},
	}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}})
	m.FullCommit, m.FullAt = firstCommit, theDay.Add(-time.Hour).Format(time.RFC3339)
	m.Sometimes = []int{slices.Index(m.Funcs, "libs/p/p.go#F")}
	file := c.writeMap("e2e.json.gz", m)
	c.commits = append(c.commits, secondCommit)
	c.history = []string{firstCommit, secondCommit}
	c.diffs = map[string]string{
		firstCommit:                      "M\x00libs/p/p.go\x00",
		secondCommit:                     "M\x00libs/p/p.go\x00",
		firstCommit + " " + secondCommit: "",
	}
	return c, file
}

// droppedIDs are every test a plan's levels left out, of every rule.
func droppedIDs(l *testimpact.PlanLevels) map[string]bool {
	out := map[string]bool{}
	for _, tests := range l.Dropped {
		for _, id := range tests {
			out[id] = true
		}
	}
	return out
}

// ids are a plan's picks, each "<package> <name>".
func ids(p testimpact.Plan) []string {
	var out []string
	for _, pick := range p.Picks {
		out = append(out, pick.Package+" "+pick.Name)
	}
	return out
}

// In on, with the ladder sometimes: [package, function] and a level file
// at sometimes=function, the plan picks what the shadow run picks less
// what its levels left out, and records the shadow run's size as the
// widest plan's; everything else the levels say is the shadow run's.
func TestPlanInModeOnRunsThePicksOfTheEffectiveLevels(t *testing.T) {
	t.Parallel()
	c, file := sometimesClone(t)
	levels := levelFile(t, atFunction)
	shadow, _, _ := planIn(t, c, shadowSometimes, fromBase(file, "-levels", levels)...)
	on, printed, _ := planIn(t, c, onSometimes, fromBase(file, "-levels", levels)...)
	dropped := droppedIDs(shadow.Levels)
	var want []string
	for _, id := range ids(shadow) {
		if !dropped[id] {
			want = append(want, id)
		}
	}
	if len(dropped) == 0 || !slices.Equal(ids(on), want) || on.Mode != testimpact.ModePicked {
		t.Fatalf("on picked %s %q, want the shadow run's %q less its dropped %v", on.Mode, ids(on), ids(shadow), dropped)
	}
	if !slices.Equal(ids(on), []string{"e2e/a TestF"}) || on.PickedMillis != 400_000 {
		t.Errorf("on picked %q (%d ms), want TestF alone (400000 ms)", ids(on), on.PickedMillis)
	}
	l := on.Levels
	if l == nil || l.Widest == nil {
		t.Fatalf("levels %+v, want the widest plan's size in them", l)
	}
	if *l.Widest != (testimpact.WidestPlan{Picks: len(shadow.Picks), Millis: shadow.PickedMillis}) || l.Widest.Picks != 2 {
		t.Errorf("levels.widest = %+v, want the shadow run's %d picks (%d ms)", *l.Widest, len(shadow.Picks), shadow.PickedMillis)
	}
	if l.Mode != testimpact.TrustOn || l.Picked != len(on.Picks) || l.PickedMillis != on.PickedMillis {
		t.Errorf("levels %+v, want mode on, picked the plan's own %d", l, len(on.Picks))
	}
	// Dropped, combinedBy, next, the levels and their file are the shadow
	// run's.
	same := *shadow.Levels
	same.Mode, same.Widest = l.Mode, l.Widest
	if !reflect.DeepEqual(*l, same) {
		t.Errorf("levels\n%+v\nwant the shadow run's\n%+v", *l, same)
	}
	if want := []testimpact.Run{{Packages: []string{"./a"}, Pattern: "^(TestF)$"}}; !reflect.DeepEqual(on.Runs, want) {
		t.Errorf("runs %+v, want %+v: the effective plan's", on.Runs, want)
	}
	if on.MapCommit != shadow.MapCommit || on.MapRecordedAt != shadow.MapRecordedAt || !reflect.DeepEqual(on.MapCommitsBehind, shadow.MapCommitsBehind) || on.Tests != shadow.Tests || on.Millis != shadow.Millis || on.Changed != shadow.Changed {
		t.Errorf("on %+v\nwant the map, its age, the tests and the change of the shadow run %+v", on, shadow)
	}
	for _, want := range []string{
		"testimpact: e2e: 1 of 2 tests run (400 s of 900 s as recorded, each test in a process of its own)\n",
		"    TestF: ",
		"testimpact: e2e: levels (on): sometimes=function: 1 of 2 tests run (400 s of 900 s as recorded), 1 left out of the 2 the widest levels pick (900 s)\n",
		"testimpact: e2e: levels (on): next stale=came, narrower than its floor: ",
	} {
		if !strings.Contains(printed, want) {
			t.Errorf("printed\n%s\nwant %q in it", printed, want)
		}
	}
	if strings.Contains(printed, "TestG:") || strings.Contains(printed, "would run (400 s of 900 s") {
		t.Errorf("printed\n%s\nwant no TestG among the picks, and the plan's line in the words of on", printed)
	}
}

// Where the effective levels are every rule's widest, the plan in on is
// the shadow plan, byte for byte but for the levels' mode and the widest
// plan's size.
func TestPlanInModeOnAtTheWidestLevelsIsTheShadowPlan(t *testing.T) {
	t.Parallel()
	for name, args := range map[string][]string{
		"no level file":            nil,
		"a level file at widest":   {"-levels", "widest"},
		"a level file of no rules": {"-levels", "empty"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, file := sometimesClone(t)
			files := map[string]string{
				"widest": levelFile(t, `{"format": 1, "module": "e2e", "mapCommit": "`+firstCommit+`", "levels": {"e2e": {"sometimes": {"level": "package"}}}}`),
				"empty":  levelFile(t, `{"format": 1, "module": "e2e", "mapCommit": "`+firstCommit+`", "levels": {"e2e": {}}}`),
			}
			if len(args) == 2 {
				args = []string{args[0], files[args[1]]}
			}
			shadow, _, _ := planIn(t, c, shadowSometimes, fromBase(file, args...)...)
			on, _, _ := planIn(t, c, onSometimes, fromBase(file, args...)...)
			if on.Levels == nil || on.Levels.Widest == nil || *on.Levels.Widest != (testimpact.WidestPlan{Picks: 2, Millis: 900_000}) {
				t.Fatalf("levels %+v, want the widest plan's 2 picks", on.Levels)
			}
			on.Levels.Mode, on.Levels.Widest = testimpact.TrustShadow, nil
			a, _ := json.Marshal(on)
			b, _ := json.Marshal(shadow)
			if !bytes.Equal(a, b) {
				t.Errorf("on\n%s\nwant the shadow plan\n%s", a, b)
			}
		})
	}
}

// A plan of every test stays one in on: the levels never turn a reason to
// run every test into picks.
func TestAFullPlanStaysFullInModeOn(t *testing.T) {
	t.Parallel()
	c, file := sometimesClone(t)
	levels := levelFile(t, atFunction)
	// Every test was last recorded together an hour before: a minute is
	// too long ago.
	args := fromBase(file, "-levels", levels, "-full-after", "1m")
	shadow, _, _ := planIn(t, c, shadowSometimes, args...)
	on, printed, _ := planIn(t, c, onSometimes, args...)
	if on.Mode != testimpact.ModeFull || len(on.Picks) != 0 || len(on.Runs) != 0 || len(on.Full) == 0 || !slices.Equal(on.Full, shadow.Full) {
		t.Fatalf("on %s, picks %q, runs %+v, full %q; want the shadow run's plan of every test %q", on.Mode, ids(on), on.Runs, on.Full, shadow.Full)
	}
	if on.Instead == nil || !reflect.DeepEqual(on.Instead, shadow.Instead) {
		t.Errorf("instead %+v, want the shadow run's %+v: what the plan would have picked is kept", on.Instead, shadow.Instead)
	}
	l := on.Levels
	if l == nil || l.Widest == nil || *l.Widest != (testimpact.WidestPlan{Picks: 2, Millis: 900_000}) || l.Picked != 2 || len(l.Dropped) != 0 {
		t.Fatalf("levels %+v, want every test picked at every level, and none left out", l)
	}
	if l.Problem != "the plan runs every test, which no level narrows" {
		t.Errorf("problem %q, want that no level narrows a plan of every test", l.Problem)
	}
	if !strings.Contains(printed, "testimpact: e2e: ALL 2 tests run\n") {
		t.Errorf("printed\n%s\nwant every test run", printed)
	}
	// So does a plan without a map, which the levels do not judge.
	c, _ = sometimesClone(t)
	none, _, _ := planIn(t, c, onSometimes, "-module", "e2e", "-map", filepath.Join(t.TempDir(), "none.json.gz"), "-base", secondCommit, "-levels", levels)
	if none.Mode != testimpact.ModeFull || none.MapCommit != "" || none.Levels == nil || !strings.HasPrefix(none.Levels.Problem, "no map: ") {
		t.Errorf("without a map: %s, levels %+v; want a plan of every test, which says there is no map", none.Mode, none.Levels)
	}
}

// When the level file is in doubt, every rule is at its widest in on, the
// plan picks what the widest levels pick, and its levels say why: no file,
// one of another map commit or module, and an own level file the plan
// cannot take or that fell back to the shared level for any reason; a
// pull request no run of which was read may be a fork's, whose runs GitHub
// ties to no pull request.
func TestModeOnRunsTheWidestPlanWhenALevelFileIsInDoubt(t *testing.T) {
	t.Parallel()
	own := func(t *testing.T, module, fallback string, levels map[string]string) string {
		t.Helper()
		data, err := json.Marshal(map[string]any{"format": 1, "pr": 7, "module": module, "mapCommit": firstCommit, "levels": map[string]any{module: levels}, "fallback": fallback})
		if err != nil {
			t.Fatal(err)
		}
		return levelFile(t, string(data))
	}
	atShared := map[string]string{"sometimes": "function"}
	for _, c := range []struct {
		name    string
		args    func(t *testing.T) []string
		problem string
		// narrow is set where the plan takes the narrower level.
		narrow bool
	}{
		{"no -levels", func(*testing.T) []string { return nil }, "no level file was given (-levels)", false},
		{"no file there", func(t *testing.T) []string {
			return []string{"-levels", filepath.Join(t.TempDir(), "none.json")}
		}, "is not there", false},
		{"another map commit", func(t *testing.T) []string {
			return []string{"-levels", levelFile(t, strings.Replace(atFunction, firstCommit, secondCommit, 1))}
		}, "the level file is of the map commit \"" + secondCommit + "\"", false},
		{"another module", func(t *testing.T) []string {
			return []string{"-levels", levelFile(t, strings.ReplaceAll(atFunction, `"e2e"`, `"web"`))}
		}, "the level file is of the module \"web\", not e2e", false},
		{"another format", func(t *testing.T) []string {
			return []string{"-levels", levelFile(t, strings.Replace(atFunction, `"format": 1`, `"format": 2`, 1))}
		}, "the level file is of format 2", false},
		{"no own file there", func(t *testing.T) []string {
			return []string{"-levels", levelFile(t, atFunction), "-own", filepath.Join(t.TempDir(), "none.json")}
		}, "in mode on the pull request's own level is in doubt: the own level file ", false},
		{"an own file of another module", func(t *testing.T) []string {
			return []string{"-levels", levelFile(t, atFunction), "-own", own(t, "web", "", atShared)}
		}, "in mode on the pull request's own level is in doubt: the own level file is of the module \"web\", not e2e", false},
		{"an own file that fell back at the request limit", func(t *testing.T) []string {
			return []string{"-levels", levelFile(t, atFunction), "-own", own(t, "e2e", "the limit of 60 requests to GitHub was reached before every gate run of the pull request was read", atShared)}
		}, "in mode on the pull request's own level is in doubt: the own level file fell back to the shared level: the limit of 60 requests", false},
		{"an own file that read no run of the pull request", func(t *testing.T) []string {
			return []string{"-levels", levelFile(t, atFunction), "-own", own(t, "e2e", "no gate run of the pull request can be read: none of the gate's runs of its head branch or of the merge queue is its", atShared)}
		}, "in mode on the pull request's own level is in doubt: the own level file fell back to the shared level: no gate run of the pull request can be read", false},
		{"an own file that replayed the runs", func(t *testing.T) []string {
			return []string{"-levels", levelFile(t, atFunction), "-own", own(t, "e2e", "", atShared)}
		}, "", true},
		{"an own file wider than shared", func(t *testing.T) []string {
			return []string{"-levels", levelFile(t, atFunction), "-own", own(t, "e2e", "", map[string]string{"sometimes": "package"})}
		}, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cl, file := sometimesClone(t)
			p, printed, _ := planIn(t, cl, onSometimes, fromBase(file, c.args(t)...)...)
			l := p.Levels
			if l == nil || !strings.Contains(l.Problem, c.problem) || (c.problem == "") != (l.Problem == "") {
				t.Fatalf("levels %+v, want the problem %q", l, c.problem)
			}
			want, effective := []string{"TestF", "TestG"}, "package"
			if c.narrow {
				want, effective = []string{"TestF"}, "function"
			}
			if !slices.Equal(names(p.Picks), want) || l.Effective[testimpact.RuleSometimes] != effective || l.Widest == nil || l.Widest.Picks != 2 {
				t.Errorf("picked %q at %v, widest %+v; want %q at sometimes=%s", names(p.Picks), l.Effective, l.Widest, want, effective)
			}
			if c.problem != "" && !strings.Contains(printed, "testimpact: e2e: levels (on): every rule is at its widest: ") {
				t.Errorf("printed\n%s\nwant why every rule is at its widest", printed)
			}
		})
	}
	// In shadow an own file in doubt changes nothing it did before: the own
	// level is the shared one, and the plan says so.
	cl, file := sometimesClone(t)
	p, _, _ := planIn(t, cl, shadowSometimes, fromBase(file, "-levels", levelFile(t, atFunction), "-own", filepath.Join(t.TempDir(), "none.json"))...)
	if l := p.Levels; l == nil || l.Problem != "" || l.Effective[testimpact.RuleSometimes] != "function" || l.OwnFrom == nil || !strings.Contains(l.OwnFrom.Problem, "is not there") || l.Widest != nil {
		t.Errorf("shadow with no own file: levels %+v, want the shared level, the own file's problem and no widest", p.Levels)
	}
}

// A level file this version cannot use, one fetch -levels-out would not
// have written (not JSON, or naming a rule or a level it does not know, as
// a newer version's may), is set aside by plan as fetch sets it aside: the
// plan does not fail, every rule is at its widest in on, and one line says
// why. An own level file of the same kind puts the own level in doubt, and
// in on every rule is at its widest too.
func TestModeOnSetsAsideALevelFileThisVersionCannotUse(t *testing.T) {
	t.Parallel()
	ownOf := func(levels string) string {
		return `{"format": 1, "pr": 7, "module": "e2e", "mapCommit": "` + firstCommit + `", "levels": {"e2e": ` + levels + `}}`
	}
	for _, c := range []struct {
		name string
		// own is set where the file is the own level file, beside a shared
		// one at sometimes=function.
		own        bool
		text, why  string
		whyIsWhole bool
	}{
		{"a rule this version does not know", false, strings.Replace(atFunction, `"sometimes"`, `"flaky"`, 1),
			`the level file %s names the rule "flaky" under "e2e": the rules are sometimes, stale, registration, startup, declUses, common`, true},
		{"a level this version does not know", false, strings.Replace(atFunction, `"function"`, `"block"`, 1),
			`the level file %s gives sometimes under "e2e" the level "block": its levels are package, function`, true},
		{"not JSON", false, `{"format": 1, "module": "e2e", "mapCommit": "` + firstCommit + `", "levels": {`,
			"read the level file %s: ", false},
		{"an own file of a rule this version does not know", true, ownOf(`{"flaky": "all"}`),
			`the own level file %s names the rule "flaky" under "e2e"`, true},
		{"an own file of a level this version does not know", true, ownOf(`{"sometimes": "block"}`),
			`the own level file %s gives sometimes under "e2e" the level "block": its levels are package, function`, true},
		{"an own file that is not JSON", true, `{"format": 1, "pr": 7,`,
			"read the own level file %s: ", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cl, file := sometimesClone(t)
			bad := levelFile(t, c.text)
			args, want := []string{"-levels", bad}, "the level file "+bad+" is set aside: "
			if c.own {
				args = []string{"-levels", levelFile(t, atFunction), "-own", bad}
				want = "in mode on the pull request's own level is in doubt: the own level file " + bad + " is set aside: "
			}
			want += string(testimpact.CodeLevels) + ": " + fmt.Sprintf(c.why, bad)
			p, printed, _ := planIn(t, cl, onSometimes, fromBase(file, args...)...)
			l := p.Levels
			if l == nil || !strings.HasPrefix(l.Problem, want) || (c.whyIsWhole && l.Problem != want) {
				t.Fatalf("levels %+v, want the problem %q", l, want)
			}
			if !slices.Equal(names(p.Picks), []string{"TestF", "TestG"}) || l.Effective[testimpact.RuleSometimes] != "package" || l.Widest == nil || l.Widest.Picks != 2 || len(l.Dropped) != 0 {
				t.Errorf("picked %q at %v, widest %+v, dropped %v; want the widest levels' picks, TestF and TestG", names(p.Picks), l.Effective, l.Widest, l.Dropped)
			}
			if (l.From != nil) != c.own {
				t.Errorf("from %+v; want a file read from only where the shared file was taken", l.From)
			}
			line := "testimpact: e2e: levels (on): every rule is at its widest: " + want
			if c.whyIsWhole {
				line += "\n"
			}
			if !strings.Contains(printed, line) || strings.Count(printed, "every rule is at its widest") != 1 {
				t.Errorf("printed\n%s\nwant the one line %q", printed, line)
			}
		})
	}
}

// action -mode on prints picked for a plan in on that picks a test, and
// none for one that picks none; run then calls go test for the effective
// plan's picks alone.
func TestActionPrintsPickedOrNoneForAnOnPlan(t *testing.T) {
	t.Parallel()
	action := func(t *testing.T, file, mode string) string {
		t.Helper()
		var stdout bytes.Buffer
		if err := run(context.Background(), []string{"action", "-plan", file, "-mode", mode}, os.Getenv, nil, &stdout, io.Discard); err != nil {
			t.Fatalf("action: %v", err)
		}
		return strings.TrimSuffix(stdout.String(), "\n")
	}
	c, file := sometimesClone(t)
	picked, _, pickedFile := planIn(t, c, onSometimes, fromBase(file, "-levels", levelFile(t, atFunction))...)
	if got := action(t, pickedFile, "on"); picked.Mode != testimpact.ModePicked || got != testimpact.ActionPicked {
		t.Errorf("action -mode on of a picked plan in on: %q, want %q", got, testimpact.ActionPicked)
	}
	var stdout bytes.Buffer
	if err := c.do(&stdout, "run", "-n", "-root", c.root, "-plan", pickedFile); err != nil || !strings.Contains(stdout.String(), "go test -count=1 -run '^(TestF)$' ./a\n") || strings.Contains(stdout.String(), "TestG") {
		t.Errorf("run -n: %v\n%s\nwant go test of TestF alone", err, stdout.String())
	}
	n, file := noneAtFunctionClone(t)
	none, printed, noneFile := planIn(t, n, onSometimes, fromBase(file, "-levels", levelFile(t, atFunction))...)
	if none.Mode != testimpact.ModeEmpty || len(none.Picks) != 0 || len(none.Runs) != 0 {
		t.Fatalf("the plan in on = %s %q, runs %+v; want empty", none.Mode, names(none.Picks), none.Runs)
	}
	if l := none.Levels; l == nil || l.Widest == nil || l.Widest.Picks != 2 || !reflect.DeepEqual(l.Dropped, map[string][]string{"sometimes": {"e2e/a TestF", "e2e/a TestG"}}) {
		t.Errorf("levels %+v, want both tests left out by sometimes of the widest plan's 2", l)
	}
	if !strings.Contains(printed, "testimpact: e2e: no test runs: the change reaches none of 2\n") {
		t.Errorf("printed\n%s\nwant that no test runs", printed)
	}
	if got := action(t, noneFile, "on"); got != testimpact.ActionNone {
		t.Errorf("action -mode on of an empty plan in on: %q, want %q", got, testimpact.ActionNone)
	}
	// The step's own mode still decides whether a plan keeps a test from
	// running.
	if got := action(t, noneFile, "shadow"); got != testimpact.ActionShadow {
		t.Errorf("action -mode shadow of an empty plan in on: %q, want %q", got, testimpact.ActionShadow)
	}
}

// prune leaves out a tests-only job whose plan in on picks no test, as it
// does a job whose plan picks none at every level; the same job stays
// where its plan in on picks one.
func TestPruneLeavesOutAJobWhosePlanInOnIsEmpty(t *testing.T) {
	t.Parallel()
	const (
		e2e  = `{"project":"e2e:e2e","dir":"e2e","database":true,"envtest":true,"race":false}`
		lint = `{"project":"e2e","dir":"e2e","database":false,"envtest":false,"race":false}`
	)
	n, file := noneAtFunctionClone(t)
	_, _, empty := planIn(t, n, onSometimes, fromBase(file, "-levels", levelFile(t, atFunction))...)
	c, file := sometimesClone(t)
	_, _, picked := planIn(t, c, onSometimes, fromBase(file, "-levels", levelFile(t, atFunction))...)
	for _, c := range []struct {
		name, plan, mode, want, left string
	}{
		{"the plan in on picks none", empty, "on", "[" + lint + "]", "e2e:e2e: the change reaches none of 2 tests"},
		{"in shadow every test runs", empty, "shadow", "[" + e2e + "," + lint + "]", ""},
		{"the plan in on picks one", picked, "on", "[" + e2e + "," + lint + "]", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			matrix := filepath.Join(dir, "matrix.json")
			if err := os.WriteFile(matrix, []byte("["+e2e+","+lint+"]"), 0o600); err != nil {
				t.Fatalf("write the matrix: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, "e2e.plan.json"), mustRead(t, c.plan), 0o600); err != nil {
				t.Fatalf("write the plan: %v", err)
			}
			out := filepath.Join(dir, "outputs")
			var stdout bytes.Buffer
			if err := run(context.Background(), withConfig([]string{"prune", "-matrix", matrix, "-plans", dir, "-mode", c.mode, "-out", out}, exampleConfigFile(t)), os.Getenv, nil, &stdout, io.Discard); err != nil {
				t.Fatalf("prune: %v", err)
			}
			names, count := `["e2e:e2e","e2e"]`, "0"
			if c.left != "" {
				names, count = `["e2e"]`, "1"
			}
			want := "matrix=" + c.want + "\nprojects=" + names + "\nleftcount=" + count + "\nleft=" + c.left + "\n"
			if data, err := os.ReadFile(out); err != nil || string(data) != want {
				t.Errorf("the outputs = %q, %v\nwant %q", data, err, want)
			}
			if (c.left != "") != strings.Contains(stdout.String(), "left out of the matrix: "+c.left) || (c.left == "" && stdout.Len() != 0) {
				t.Errorf("printed %q, want the job left out said, and nothing else", stdout.String())
			}
		})
	}
}

// compare, given a plan in on and the log of a run of every test, names a
// failed test the levels left out, and a package that failed whole whose
// every test the levels left out, as LEVELS; each is a MISS too, since the
// plan did not pick it.
func TestCompareNamesAFailureAPlanInOnLeftOut(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, log, want, miss string
		clone                 func(*testing.T) (*clone, string)
	}{
		{"a failed test", "--- FAIL: TestG (0.01s)\nFAIL\nFAIL\t" + fixturePrefix + "e2e/a\t0.1s\n",
			"testimpact: LEVELS e2e/a TestG: it failed, and the levels would have left it out (sometimes)\n", "MISS e2e/a TestG", sometimesClone},
		{"a package that failed whole", "FAIL\t" + fixturePrefix + "e2e/a [build failed]\n",
			"testimpact: LEVELS e2e/a (the package failed without naming a test): it failed, and the levels would have left it out (sometimes)\n", "MISS e2e/a (the package", noneAtFunctionClone},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cl, file := c.clone(t)
			_, _, plan := planIn(t, cl, onSometimes, fromBase(file, "-levels", levelFile(t, atFunction))...)
			log := filepath.Join(t.TempDir(), "test.log")
			if err := os.WriteFile(log, []byte(c.log), 0o600); err != nil {
				t.Fatalf("write the log: %v", err)
			}
			var stdout bytes.Buffer
			if err := cl.do(&stdout, "compare", "-plan", plan, "-log", log); err != nil {
				t.Fatalf("compare: %v", err)
			}
			if !strings.Contains(stdout.String(), c.want) || !strings.Contains(stdout.String(), c.miss) {
				t.Errorf("printed\n%s\nwant %q and %q in it", stdout.String(), c.want, c.miss)
			}
		})
	}
}

// The levels' whole round, with fakes for git, the recorder, go test and
// GitHub: the gate's plan in on leaves TestG out at sometimes=function and
// stale=came; the recording of every test after the landing fails TestG;
// attribute calls it a narrowing miss of sometimes; and levels widens
// sometimes alone, while stale stays narrow. A flake of TestG widens
// nothing.
func TestALevelThatLeftOutATestThatFailedLaterWidensOnlyItsRule(t *testing.T) {
	t.Parallel()
	const trust = "{mode: on, ladders: {sometimes: [package, function], stale: [db+came, came]}}"
	narrow := `{"format": 1, "module": "e2e", "mapCommit": "` + firstCommit + `", "levels": {"e2e": {"sometimes": {"level": "function"}, "stale": {"level": "came"}}}}`

	// 1. The gate: the plan in on of the pull request that lands as
	// landingTwo runs TestF alone.
	gate, file := sometimesClone(t)
	plan, _, planFile := planIn(t, gate, trust, fromBase(file, "-levels", levelFile(t, narrow))...)
	if !slices.Equal(names(plan.Picks), []string{"TestF"}) || !reflect.DeepEqual(plan.Levels.Dropped, map[string][]string{"sometimes": {"e2e/a TestG"}}) {
		t.Fatalf("the gate's plan picked %q, dropped %v; want TestF, and TestG left out by sometimes", names(plan.Picks), plan.Levels.Dropped)
	}
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"action", "-plan", planFile, "-mode", "on"}, os.Getenv, nil, &stdout, io.Discard); err != nil || stdout.String() != "picked\n" {
		t.Fatalf("action: %q, %v; want picked: the gate runs TestF alone", stdout.String(), err)
	}
	var kept testimpact.Plan
	if err := json.Unmarshal(mustRead(t, planFile), &kept); err != nil {
		t.Fatalf("read the gate's plan: %v", err)
	}
	selection := selectionOf(1, kept)
	landed := landing{Commit: landingTwo, PullRequest: 102, Runs: []int64{1}, Conclusion: "success", Selections: map[string]gateSelection{"e2e": selection}}

	// round is the map workflow after the landing: the recording of every
	// test at landingTwo fails TestG, and its run again under the recorder
	// does what rerun says; go test fails it at the head, and the map before
	// holds it as passed. It returns what attribute said of TestG, and the
	// level file levels wrote, with the attribution or without (bare).
	round := func(t *testing.T, rerun string, bare bool) (attributed, *testimpact.LevelFile, string) {
		t.Helper()
		r := newAttributionRun(t, 1, "e2e/a TestG")
		r.config = shadowConfig(t, trust)
		r.before = testimpact.Build(firstCommit, "e2e", nil, []testimpact.Recorded{
			{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true}},
			{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true}},
		}, nil)
		r.w.landings, r.w.head = []string{landingTwo}, landingTwo
		r.w.recorder["e2e/a TestG"] = []string{rerun}
		r.w.redFrom["e2e/a TestG"] = landingTwo
		r.read = selectionsRead{Head: landingTwo, Landings: []landing{landed}, After: map[string]int{"e2e": 1}}
		r.plan = recordingPlan{
			Plan:       testimpact.Plan{Module: "e2e", MapCommit: firstCommit, Mode: testimpact.ModeFull, Full: []string{everyTest}, Tests: 2},
			afterMerge: afterMerge{Since: firstCommit},
		}
		r.done = recordedTests{Commit: landingTwo, Recorded: []string{"e2e/a TestF", "e2e/a TestG"}, Failed: []string{"e2e/a TestG"}}
		files := r.files()
		w := world{getenv: func(string) string { return "" }, programs: r.w, clock: clock.NewFake(theDay)}
		var stdout bytes.Buffer
		if err := command(context.Background(), append([]string{"attribute"}, files...), w, &stdout, io.Discard); err != nil {
			t.Fatalf("attribute: %v\n%s", err, stdout.String())
		}
		attribution := files[1]
		var a attributionFile
		if err := json.Unmarshal(mustRead(t, attribution), &a); err != nil || len(a.Tests) != 1 {
			t.Fatalf("the attribution %+v, %v; want one test", a, err)
		}
		f := newFullRun(t, trust)
		f.levelsBefore = narrowBoth()
		f.landings = []landing{landed}
		f.done.Failed = []string{"e2e/a TestG"}
		if !bare {
			f.args = []string{"-attribution", attribution}
		}
		printed, data, err := f.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
		if err != nil {
			t.Fatalf("levels: %v\n%s", err, printed)
		}
		return a.Tests[0], readLevelFile(t, data), printed
	}

	// 2. attribute: TestG fails again, a narrowing miss of sometimes by #102.
	got, after, printed := round(t, rerunFails, false)
	if got.ID != "e2e/a TestG" || got.Class != testimpact.ClassNarrowingMiss || !slices.Equal(got.Rules, []testimpact.RuleID{testimpact.RuleSometimes}) || got.Landing != landingTwo || got.PullRequest != 102 {
		t.Fatalf("attributed %+v, want a narrowing miss of sometimes by #102 at %s", got, short(landingTwo))
	}

	// 3. levels: sometimes widens to package; stale stays at came.
	if got := after.Levels["e2e"][testimpact.RuleSometimes]; got.Level != "package" || got.LastWiden != fullRunRecordedAt {
		t.Errorf("sometimes = %+v, want widened to package at %s\n%s", got, fullRunRecordedAt, printed)
	}
	if got := after.Levels["e2e"][testimpact.RuleStale]; got.Level != "came" || got.LastWiden != "" {
		t.Errorf("stale = %+v, want it left at came, never widened\n%s", got, printed)
	}
	if after.MapCommit != landingTwo {
		t.Errorf("the level file is of %q, want the new map's %s", after.MapCommit, landingTwo)
	}

	// 4. It is the class that widens: where TestG passes its run again, it
	// is a flake and sometimes stays at function, though without the
	// attribution the same failure of a test the levels left out widens it.
	if got, flaky, printed := round(t, rerunPasses, false); got.Class != testimpact.ClassFlake || flaky.Levels["e2e"][testimpact.RuleSometimes].Level != "function" {
		t.Errorf("a flake: attributed %s, sometimes %+v; want a flake, and sometimes left at function\n%s", got.Class, flaky.Levels["e2e"][testimpact.RuleSometimes], printed)
	}
	if _, bare, printed := round(t, rerunPasses, true); bare.Levels["e2e"][testimpact.RuleSometimes].Level != "package" {
		t.Errorf("without -attribution: sometimes %+v, want widened by the levels' own rule\n%s", bare.Levels["e2e"][testimpact.RuleSometimes], printed)
	}

	// 5. The next gate plan in on, from the new level file, picks TestG again.
	data, err := json.Marshal(after)
	if err != nil {
		t.Fatalf("write the level file: %v", err)
	}
	next := strings.Replace(string(data), landingTwo, firstCommit, 1)
	again, _, _ := planIn(t, gate, trust, fromBase(file, "-levels", levelFile(t, next))...)
	if !slices.Equal(names(again.Picks), []string{"TestF", "TestG"}) || again.Levels.Effective[testimpact.RuleStale] != "came" {
		t.Errorf("the next plan picked %q at %v, want TestF and TestG, stale still at came", names(again.Picks), again.Levels.Effective)
	}
}

// docs/levels.md is linked from the README and docs/config.md, and the
// README's command table has a row of each command of the levels.
func TestTheLevelsDocIsLinkedAndTheCommandsHaveRows(t *testing.T) {
	t.Parallel()
	doc := string(mustRead(t, filepath.Join("..", "..", "docs", "levels.md")))
	if !strings.HasPrefix(doc, "# Impact levels\n") {
		t.Errorf("docs/levels.md starts %q, want its title", doc[:min(len(doc), 40)])
	}
	readme := string(mustRead(t, filepath.Join("..", "..", "README.md")))
	config := string(mustRead(t, filepath.Join("..", "..", "docs", "config.md")))
	if !strings.Contains(readme, "](docs/levels.md)") {
		t.Errorf("the README has no link to docs/levels.md")
	}
	if !strings.Contains(config, "](levels.md)") {
		t.Errorf("docs/config.md has no link to levels.md")
	}
	for _, name := range []string{"levels", "attribute", "verdict", "prlevels"} {
		if !strings.Contains(readme, "\n| `"+name+" ") {
			t.Errorf("the README's command table has no row of %s", name)
		}
	}
}

// Each testimpact call that docs/levels.md and docs/after-merge.md sketch names
// a command and flags that command has.
func TestTheDocsNameTheRealFlags(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"docs/levels.md", "docs/after-merge.md"} {
		namesRealFlags(t, name, string(mustRead(t, filepath.Join("..", "..", filepath.FromSlash(name)))))
	}
}

func namesRealFlags(t *testing.T, doc, text string) {
	t.Helper()
	calls := 0
	for _, line := range strings.Split(strings.ReplaceAll(text, "\\\n", " "), "\n") {
		at := strings.Index(line, "testimpact ")
		if at < 0 || !strings.Contains(line[at:], " -") {
			continue
		}
		fields := strings.Fields(line[at+len("testimpact "):])
		if len(fields) == 0 {
			continue
		}
		name := strings.Trim(fields[0], "`")
		var usage bytes.Buffer
		_ = command(context.Background(), []string{name, "-h"}, world{getenv: func(string) string { return "" }}, io.Discard, &usage)
		if usage.Len() == 0 {
			t.Errorf("%s calls testimpact %s, which prints no flags", doc, name)
			continue
		}
		calls++
		for _, field := range fields[1:] {
			flag, _, _ := strings.Cut(strings.Trim(field, "`\"'();|"), "=")
			if !strings.HasPrefix(flag, "-") || len(flag) < 2 || flag[1] == '-' || strings.ContainsAny(flag[1:2], "0123456789") {
				continue
			}
			if !strings.Contains(usage.String(), "\n  "+flag+" ") && !strings.Contains(usage.String(), "\n  "+flag+"\n") {
				t.Errorf("%s calls testimpact %s %s, a flag it does not have", doc, name, flag)
			}
		}
	}
	if calls < 8 {
		t.Errorf("%s sketches %d testimpact calls with flags, want those of its workflows", doc, calls)
	}
}
