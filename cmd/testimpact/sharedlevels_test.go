// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// gitHubOfLandingKeeping answers as gitHubOfLanding does, with plan as the
// plan the e2e job of #22's merge-queue run kept.
func gitHubOfLandingKeeping(t *testing.T, plan []byte) *httptest.Server {
	t.Helper()
	var archive bytes.Buffer
	zipped := zip.NewWriter(&archive)
	file, err := zipped.Create("e2e.plan.json")
	if err != nil {
		t.Fatalf("zip: %v", err)
	}
	if _, err := file.Write(plan); err != nil {
		t.Fatalf("zip: %v", err)
	}
	if err := zipped.Close(); err != nil {
		t.Fatalf("zip: %v", err)
	}
	runs, artifacts := recordedFile(t, "runs.json"), recordedFile(t, "artifacts.json")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/owner/repo/actions/runs":
			if r.URL.Query().Get("head_sha") == landedFirst && r.URL.Query().Get("event") == "merge_group" {
				_, _ = w.Write(runs)
				return
			}
			_, _ = io.WriteString(w, `{"total_count": 0, "workflow_runs": []}`)
		case "/repos/owner/repo/actions/runs/" + runOfFirst + "/artifacts":
			_, _ = w.Write(artifacts)
		case "/repos/owner/repo/actions/artifacts/" + artifactOfFirst + "/zip":
			_, _ = w.Write(archive.Bytes())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// selections keeps, for each landing, the levels block of the plan its gate
// kept: the levels it was judged at, what they left out by rule, and each
// rule's next level with what it would leave out. A plan kept before the
// levels has none, and is read as before.
func TestSelectionsKeepsEachLandingsLevels(t *testing.T) {
	t.Parallel()
	read := func(server *httptest.Server) gateSelection {
		t.Helper()
		r := newClone(t)
		r.log = trunkLog
		dir := t.TempDir()
		planOfEveryTest(t, dir, recordingPlan{Plan: testimpact.Plan{Module: "e2e", Tests: 240}, afterMerge: afterMerge{Since: landedBefore}})
		out := filepath.Join(dir, "selections.json")
		if err := r.withGitHub(io.Discard, "selections", "-root", r.root, "-repo", "owner/repo", "-api", server.URL, "-dir", dir, "-out", out); err != nil {
			t.Fatalf("selections: %v", err)
		}
		var got selectionsRead
		if err := json.Unmarshal(mustRead(t, out), &got); err != nil || len(got.Landings) != 2 {
			t.Fatalf("read the selections: %v, %+v", err, got.Landings)
		}
		return got.Landings[0].Selections["e2e"]
	}
	e2e := read(gitHubOfLandingKeeping(t, recordedFile(t, "e2e-levels.plan.json")))
	if len(e2e.Picks) != 23 || e2e.Levels == nil {
		t.Fatalf("what run 9000000001 selected of e2e = %+v, want its 23 picks and its levels", e2e)
	}
	if got := e2e.Levels.Effective[testimpact.RuleSometimes]; got != "function" || len(e2e.Levels.Effective) != 5 {
		t.Errorf("the levels it was judged at = %v, want every rule, sometimes at function", e2e.Levels.Effective)
	}
	if got, want := e2e.Levels.Dropped, map[string][]string{"sometimes": {"e2e/boot TestNoWaitOfTheModuleIsLongerThanTheCeiling"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("levels.dropped = %v, want %v", got, want)
	}
	next := e2e.Levels.Next[testimpact.RuleStale]
	if next.Level != "came" || next.Picks != 21 || !slices.Equal(next.Dropped, []string{"e2e/boot/routes TestNoTestBinaryStandsInForAPublicRoute"}) || next.BeyondFloor {
		t.Errorf("levels.next.stale = %+v, want came, 21 picks, leaving out the routes test", next)
	}
	if startup := e2e.Levels.Next[testimpact.RuleStartup]; startup.Level != "probe" || !startup.BeyondFloor || len(e2e.Levels.Next) != 4 {
		t.Errorf("levels.next = %+v, want the four rules not at their end, startup past its floor", e2e.Levels.Next)
	}
	var asked []string
	if old := read(gitHubOfLanding(t, &asked)); len(old.Picks) != 23 || old.Levels != nil {
		t.Errorf("a plan kept before the levels = %+v, want its 23 picks and no levels", old)
	}
}

// The commits of a full run's fixture: the map before, two landings since
// it, and the recording of every test after them, of the second.
var (
	landingOne = strings.Repeat("6", 40)
	landingTwo = strings.Repeat("7", 40)
)

// fullRunRecordedAt is the RecordedAt of the full run's map: the time the
// shared level moves at.
const fullRunRecordedAt = "2026-11-18T11:30:00Z"

// fullRun is the inputs of levels for a recording of every test of e2e at
// landingTwo, after the map of firstCommit: TestF executed F, TestG
// executed G. Each landing changed F and added New in libs/p/p.go, and its
// gate plan was judged at every rule's widest level.
type fullRun struct {
	t     *testing.T
	clone *clone
	dir   string
	// before and fresh are the maps before and after; gNew makes TestG's
	// new record execute New too.
	before, fresh *testimpact.Map
	gNew          bool
	// plan is the recording's plan; done what its shards hold.
	plan recordingPlan
	done recordedTests
	// landings are the gate's selections of each landing; levelsBefore
	// the level file published with the map before, or nil for none;
	// levelsBeforeText, where set, the bytes of that file instead.
	landings         []landing
	levelsBefore     *testimpact.LevelFile
	levelsBeforeText string
	// head and after, where set, are the selections' head and the landings
	// after e2e's recording before: by default the recording's commit and
	// every landing.
	head  string
	after map[string]int
	// args are more arguments of levels, after the fixture's.
	args []string
}

func newFullRun(t *testing.T, trust string) *fullRun {
	t.Helper()
	r := &fullRun{t: t, clone: newClone(t), dir: t.TempDir()}
	r.clone.config = shadowConfig(t, trust)
	r.before = testimpact.Build(firstCommit, "e2e", []string{"libs/p/p.go#Unused"}, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true}, Funcs: []string{"libs/p/p.go#F"}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true}, Funcs: []string{"libs/p/p.go#G"}},
	}, nil)
	r.plan = recordingPlan{
		Plan:       testimpact.Plan{Module: "e2e", MapCommit: firstCommit, Mode: testimpact.ModeFull, Full: []string{everyTest}, Tests: 2},
		afterMerge: afterMerge{Since: firstCommit},
	}
	r.done = recordedTests{Commit: landingTwo, Recorded: []string{"e2e/a TestF", "e2e/a TestG"}}
	for _, commit := range []string{landingOne, landingTwo} {
		r.clone.blobs[commit+"^:libs/p/p.go"] = libraryBefore
		r.clone.blobs[commit+":libs/p/p.go"] = libraryAfter
		if r.clone.diffs == nil {
			r.clone.diffs = map[string]string{}
		}
		r.clone.diffs[commit+"^ "+commit] = "M\x00libs/p/p.go\x00"
		r.landings = append(r.landings, landing{Commit: commit, Runs: []int64{1}, Selections: map[string]gateSelection{"e2e": {
			Run: 1, Mode: testimpact.ModePicked, MapCommit: firstCommit, Tests: 2, Picks: []string{"e2e/a TestF", "e2e/a TestG"},
			Levels: &gateLevels{
				Effective: widestLevels(),
				Next:      map[testimpact.RuleID]testimpact.NextLevel{testimpact.RuleSometimes: {Level: "function", Picks: 1, Dropped: []string{"e2e/a TestG"}}},
			},
		}}})
	}
	return r
}

// widestLevels is every rule that a config judges without naming it at its
// widest, by rule.
func widestLevels() map[testimpact.RuleID]string {
	out := map[testimpact.RuleID]string{}
	for _, l := range (testimpact.Trust{}).Rules() {
		out[l.Rule] = l.Levels[0]
	}
	return out
}

func (r *fullRun) write(name string, v any) string {
	r.t.Helper()
	data, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		r.t.Fatalf("write %s: %v", name, err)
	}
	file := filepath.Join(r.dir, name)
	if err := os.WriteFile(file, append(data, '\n'), 0o600); err != nil {
		r.t.Fatalf("write %s: %v", name, err)
	}
	return file
}

// levels runs the command on the fixture's inputs and returns what it
// printed, the file it wrote (nil for none) and its error.
func (r *fullRun) levels(out string) (string, []byte, error) {
	r.t.Helper()
	fresh := r.fresh
	if fresh == nil {
		g := []string{"libs/p/p.go#G"}
		if r.gNew {
			g = append(g, "libs/p/p.go#New")
		}
		fresh = testimpact.Build(landingTwo, "e2e", nil, []testimpact.Recorded{
			{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true}, Funcs: []string{"libs/p/p.go#F", "libs/p/p.go#New"}},
			{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true}, Funcs: g},
		}, nil)
		fresh.RecordedAt = fullRunRecordedAt
	}
	before := filepath.Join(r.dir, "no-levels-before.json")
	if r.levelsBefore != nil {
		before = r.write("levels-before.json", r.levelsBefore)
	}
	if r.levelsBeforeText != "" {
		before = filepath.Join(r.dir, "levels-before.json")
		if err := os.WriteFile(before, []byte(r.levelsBeforeText), 0o600); err != nil {
			r.t.Fatalf("write the level file before: %v", err)
		}
	}
	head, after := r.head, r.after
	if head == "" {
		head = landingTwo
	}
	if after == nil {
		after = map[string]int{"e2e": len(r.landings)}
	}
	selections := r.write("selections.json", selectionsRead{Head: head, Landings: r.landings, After: after})
	var stdout bytes.Buffer
	args := []string{"levels", "-config", r.clone.config, "-root", r.clone.root, "-module", "e2e",
		"-before", before, "-selections", selections, "-plan", r.write("plan.json", r.plan), "-recorded", r.write("recorded.json", r.done),
		"-map-before", r.clone.writeMap("before.json.gz", r.before), "-map", r.clone.writeMap("map.json.gz", fresh), "-out", out}
	err := r.clone.do(&stdout, append(args, r.args...)...)
	data, readErr := os.ReadFile(out)
	if errors.Is(readErr, fs.ErrNotExist) {
		return stdout.String(), nil, err
	}
	if readErr != nil {
		r.t.Fatalf("read the level file: %v", readErr)
	}
	return stdout.String(), data, err
}

// readLevelFile reads a level file levels wrote.
func readLevelFile(t *testing.T, data []byte) *testimpact.LevelFile {
	t.Helper()
	f, err := testimpact.ReadLevelFile(data, "the level file written")
	if err != nil {
		t.Fatalf("read the level file: %v\n%s", err, data)
	}
	return f
}

// shadowNarrows is a trust section in shadow whose sometimes may narrow to
// function after two exposures.
const shadowNarrows = "{mode: shadow, ladders: {sometimes: [package, function]}, shared: {narrow: {window: 2}}}"

// Two landings whose plans' next level of sometimes left out TestG, which
// came to run no function the landings changed, are a window of two
// exposures: the full run narrows sometimes to function at the map's
// RecordedAt, every other rule stays at its widest, and the file is of the
// new map's commit. The same inputs write the same bytes.
func TestLevelsNarrowsARuleAfterAWindowOfExposures(t *testing.T) {
	t.Parallel()
	r := newFullRun(t, shadowNarrows)
	out := filepath.Join(t.TempDir(), "e2e.levels.json")
	printed, data, err := r.levels(out)
	if err != nil {
		t.Fatalf("levels: %v\n%s", err, printed)
	}
	f := readLevelFile(t, data)
	if f.Format != testimpact.LevelFormat || f.Module != "e2e" || f.MapCommit != landingTwo || len(f.Levels) != 1 {
		t.Errorf("the level file is of %s at %s, format %d, keys %v; want e2e at the new map's commit", f.Module, f.MapCommit, f.Format, f.Levels)
	}
	want := map[testimpact.RuleID]testimpact.RuleState{}
	for rule, level := range widestLevels() {
		want[rule] = testimpact.RuleState{Level: level}
	}
	want[testimpact.RuleSometimes] = testimpact.RuleState{Level: "function", LastNarrow: fullRunRecordedAt}
	if !reflect.DeepEqual(f.Levels["e2e"], want) {
		t.Errorf("the levels of e2e = %+v, want %+v", f.Levels["e2e"], want)
	}
	for _, line := range []string{
		"testimpact: e2e: levels (shadow): the recording of every test at " + short(landingTwo) + ", recorded " + fullRunRecordedAt + ": 2 landings whose plans said what the levels would do, 2 of them an exposure of some rule, 0 failed tests that the levels left out\n",
		"testimpact: e2e: levels (shadow): sometimes=function: narrowed: 2 exposures, 0 reach misses\n",
		"testimpact: e2e: levels (shadow): stale=db+came: held: at its floor (0 exposures, 0 reach misses)\n",
	} {
		if !strings.Contains(printed, line) {
			t.Errorf("levels printed\n%s\nwant the line\n%s", printed, line)
		}
	}
	for _, commit := range []string{landingOne, landingTwo} {
		if want := "git diff --name-status --no-renames -z " + commit + "^ " + commit; !slices.Contains(r.clone.calls, want) {
			t.Errorf("git was asked %q, want %q: the functions each landing changed", r.clone.calls, want)
		}
	}
	// The same inputs, again: the same bytes.
	again := filepath.Join(t.TempDir(), "e2e.levels.json")
	if _, data2, err := r.levels(again); err != nil || !bytes.Equal(data, data2) {
		t.Errorf("levels again: %v, wrote\n%s\nwant byte for byte\n%s", err, data2, data)
	}
}

// A test the next level left out that now runs New, which a landing added,
// which it did not run before and which 2 tests of the new map run, is a
// reach miss of each landing: the rule holds, and keeps its exposures with
// them.
func TestLevelsHoldsARuleWhoseExposuresHoldAReachMiss(t *testing.T) {
	t.Parallel()
	r := newFullRun(t, shadowNarrows)
	r.gNew = true
	_, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil {
		t.Fatalf("levels: %v", err)
	}
	got := readLevelFile(t, data).Levels["e2e"][testimpact.RuleSometimes]
	want := testimpact.RuleState{Level: "package", Exposures: []testimpact.LevelExposure{
		{Landing: landingOne, ReachMisses: []string{"e2e/a TestG"}},
		{Landing: landingTwo, ReachMisses: []string{"e2e/a TestG"}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sometimes = %+v, want %+v", got, want)
	}
	// With fewRunners 2, two runners of New are not few: no reach miss.
	r = newFullRun(t, "{mode: shadow, ladders: {sometimes: [package, function]}, shared: {narrow: {window: 2, fewRunners: 2}}}")
	r.gNew = true
	_, data, err = r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil {
		t.Fatalf("levels: %v", err)
	}
	if got := readLevelFile(t, data).Levels["e2e"][testimpact.RuleSometimes]; got.Level != "function" {
		t.Errorf("with fewRunners 2, sometimes = %+v, want it narrowed", got)
	}
}

// A recording that is not of every test is no evidence: the level file
// before is carried on with the new map's commit, and nothing else of it
// changes, whatever the landings said; so is one a shard of which was lost.
func TestAPartialRecordingMovesOnlyTheMapCommit(t *testing.T) {
	t.Parallel()
	before := &testimpact.LevelFile{Format: testimpact.LevelFormat, Module: "e2e", MapCommit: firstCommit, Levels: map[string]map[testimpact.RuleID]testimpact.RuleState{
		"e2e": {
			testimpact.RuleSometimes: {Level: "package", Exposures: []testimpact.LevelExposure{{Landing: strings.Repeat("4", 40)}}, LastWiden: "2026-11-01T00:00:00Z"},
			testimpact.RuleStale:     {Level: "db+came"},
		},
		"libs/other": {testimpact.RuleSometimes: {Level: "function"}},
	}}
	cases := map[string]func(r *fullRun){
		"a recording of the plan's picks": func(r *fullRun) {
			r.plan.Mode, r.plan.Full, r.plan.Since = testimpact.ModePicked, nil, ""
			r.plan.Picks = []testimpact.Pick{{Package: "e2e/a", Name: "TestF"}}
		},
		"a recording of every test without -every": func(r *fullRun) { r.plan.Since = "" },
		"a recording of every test that lost a shard": func(r *fullRun) {
			r.done.Recorded = r.done.Recorded[:1]
			r.done.Failed = []string{"e2e/a TestG"}
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newFullRun(t, shadowNarrows)
			r.levelsBefore = before
			// The landings would narrow sometimes, and a failed test they
			// left out would widen it.
			r.landings[0].Selections["e2e"].Levels.Dropped = map[string][]string{"sometimes": {"e2e/a TestG"}}
			change(r)
			printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
			if err != nil {
				t.Fatalf("levels: %v", err)
			}
			carried := *before
			carried.MapCommit = landingTwo
			want, err := json.MarshalIndent(&carried, "", " ")
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, append(want, '\n')) {
				t.Errorf("wrote\n%s\nwant the file before with the new map's commit alone\n%s", data, want)
			}
			if !strings.Contains(printed, ": no evidence, the levels are carried on to "+short(landingTwo)) {
				t.Errorf("levels printed\n%s\nwant it to say the recording is no evidence", printed)
			}
			if slices.ContainsFunc(r.clone.calls, func(call string) bool { return strings.HasPrefix(call, "git ") }) {
				t.Errorf("git was asked %q, want nothing of a recording that is no evidence", r.clone.calls)
			}
		})
	}
}

// Until each failure is classified, a failed test of the recording that a
// landing's levels left out widens the rule that left it out: by onMiss,
// at the map's RecordedAt, and no other rule. A failed test no level left
// out widens nothing.
func TestAFailedTestALandingsLevelsLeftOutWidensItsRule(t *testing.T) {
	t.Parallel()
	before := &testimpact.LevelFile{Format: testimpact.LevelFormat, Module: "e2e", MapCommit: firstCommit, Levels: map[string]map[testimpact.RuleID]testimpact.RuleState{
		"e2e": {
			testimpact.RuleSometimes: {Level: "function", Exposures: []testimpact.LevelExposure{{Landing: strings.Repeat("4", 40)}}},
			testimpact.RuleStale:     {Level: "came", LastNarrow: "2026-11-01T00:00:00Z"},
		},
	}}
	trust := "{mode: shadow, ladders: {sometimes: [package, function], stale: [db+came, came]}, shared: {narrow: {window: 2}}}"
	judged := func(r *fullRun) {
		for _, l := range r.landings {
			l.Selections["e2e"].Levels.Effective[testimpact.RuleSometimes] = "function"
			l.Selections["e2e"].Levels.Effective[testimpact.RuleStale] = "came"
			l.Selections["e2e"].Levels.Next = nil
		}
	}
	r := newFullRun(t, trust)
	r.levelsBefore = before
	judged(r)
	r.landings[1].Selections["e2e"].Levels.Dropped = map[string][]string{"sometimes": {"e2e/a TestG"}}
	r.done.Failed = []string{"e2e/a TestG"}
	printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil {
		t.Fatalf("levels: %v", err)
	}
	f := readLevelFile(t, data)
	if got, want := f.Levels["e2e"][testimpact.RuleSometimes], (testimpact.RuleState{Level: "package", LastWiden: fullRunRecordedAt}); !reflect.DeepEqual(got, want) {
		t.Errorf("sometimes = %+v, want %+v", got, want)
	}
	if got, want := f.Levels["e2e"][testimpact.RuleStale], before.Levels["e2e"][testimpact.RuleStale]; !reflect.DeepEqual(got, want) {
		t.Errorf("stale = %+v, want it as it was, %+v", got, want)
	}
	if line := "testimpact: e2e: levels (shadow): sometimes=package: widened: 1 failed tests its narrower level left out (e2e/a TestG)\n"; !strings.Contains(printed, line) {
		t.Errorf("levels printed\n%s\nwant the line\n%s", printed, line)
	}
	// A failed test that no landing's levels left out moves nothing, and
	// neither does a test they left out that passed.
	r = newFullRun(t, trust)
	r.levelsBefore = before
	judged(r)
	r.landings[1].Selections["e2e"].Levels.Dropped = map[string][]string{"sometimes": {"e2e/a TestG"}}
	r.done.Failed = []string{"e2e/a TestF"}
	_, data, err = r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil {
		t.Fatalf("levels: %v", err)
	}
	if got := readLevelFile(t, data).Levels["e2e"]; !reflect.DeepEqual(got[testimpact.RuleSometimes], before.Levels["e2e"][testimpact.RuleSometimes]) || !reflect.DeepEqual(got[testimpact.RuleStale], before.Levels["e2e"][testimpact.RuleStale]) {
		t.Errorf("after a failed test no level left out: %+v, want the levels before", got)
	}
}

// A level file of another map commit than the one the recording's plan was
// made from holds no levels of it: every rule starts at its widest, and
// levels says why.
func TestALevelFileBeforeOfAnotherMapStartsAtTheWidest(t *testing.T) {
	t.Parallel()
	r := newFullRun(t, shadowNarrows)
	r.levelsBefore = &testimpact.LevelFile{Format: testimpact.LevelFormat, Module: "e2e", MapCommit: sideCommit, Levels: map[string]map[testimpact.RuleID]testimpact.RuleState{
		"e2e": {testimpact.RuleSometimes: {Level: "function"}},
	}}
	r.landings = r.landings[:1]
	printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil {
		t.Fatalf("levels: %v", err)
	}
	if got := readLevelFile(t, data).Levels["e2e"][testimpact.RuleSometimes]; got.Level != "package" || len(got.Exposures) != 1 {
		t.Errorf("sometimes = %+v, want the widest with the one exposure of this run", got)
	}
	if want := "every rule starts at its widest: the level file before is of the map commit \"" + sideCommit + "\""; !strings.Contains(printed, want) {
		t.Errorf("levels printed\n%s\nwant it to say %q", printed, want)
	}
}

// A level file before that this version cannot use (not JSON, or naming a
// rule or a level it does not know, as a newer version's may) is set
// aside, as fetch -levels-out sets it aside: every rule starts at its
// widest, levels says why, and the next level file is written.
func TestALevelFileBeforeThisVersionCannotUseStartsAtTheWidest(t *testing.T) {
	t.Parallel()
	ofTheMap := `{"format": 1, "module": "e2e", "mapCommit": "` + firstCommit + `", "levels": {"e2e": {"sometimes": {"level": "function"}}}}`
	for _, c := range []struct{ name, text, why string }{
		{"a rule it does not know", strings.Replace(ofTheMap, `"sometimes"`, `"flaky"`, 1),
			`the level file %s names the rule "flaky" under "e2e": the rules are sometimes, stale, registration, startup, declUses, common` + "\n"},
		{"a level it does not know", strings.Replace(ofTheMap, `"function"`, `"block"`, 1),
			`the level file %s gives sometimes under "e2e" the level "block": its levels are package, function` + "\n"},
		{"not JSON", `{"format": 1, "module": "e2e",`, "read the level file %s: "},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newFullRun(t, shadowNarrows)
			r.levelsBeforeText = c.text
			r.landings = r.landings[:1]
			printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
			if err != nil {
				t.Fatalf("levels: %v", err)
			}
			if got := readLevelFile(t, data).Levels["e2e"][testimpact.RuleSometimes]; got.Level != "package" || len(got.Exposures) != 1 {
				t.Errorf("sometimes = %+v, want the widest with the one exposure of this run", got)
			}
			before := filepath.Join(r.dir, "levels-before.json")
			want := "testimpact: e2e: levels: every rule starts at its widest: the level file before (" + before + ") is set aside: " + string(testimpact.CodeLevels) + ": " + fmt.Sprintf(c.why, before)
			if !strings.Contains(printed, want) {
				t.Errorf("levels printed\n%s\nwant it to say %q", printed, want)
			}
		})
	}
}

// In mode off levels writes nothing and says so; inputs that do not fit
// together are the caller's fault.
func TestLevelsInModeOffWritesNothing(t *testing.T) {
	t.Parallel()
	r := newFullRun(t, "{mode: off}")
	printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil || data != nil || printed != "testimpact: e2e: levels: trust.mode is off: no level file is written\n" {
		t.Errorf("in mode off: %v, wrote %q, printed %q; want nothing written, and the reason", err, data, printed)
	}
	r = newFullRun(t, shadowNarrows)
	r.done.Commit = sideCommit
	if _, _, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json")); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("recorded tests of another commit than the map: %v, want %s", err, entry.CodeUsage)
	}
}

// levelArtifact is a map of e2e at commit published by a push to main,
// with the level file levels beside it where it is not "".
func levelArtifact(t *testing.T, id int64, commit, levels string) fakeArtifact {
	t.Helper()
	var archive bytes.Buffer
	zipped := zip.NewWriter(&archive)
	files := [][2]string{{"e2e.json.gz", string(mapBytes(t, commit))}}
	if levels != "" {
		files = append(files, [2]string{"e2e.levels.json", levels})
	}
	for _, f := range files {
		file, err := zipped.Create(f[0])
		if err != nil {
			t.Fatalf("zip: %v", err)
		}
		if _, err := io.WriteString(file, f[1]); err != nil {
			t.Fatalf("zip: %v", err)
		}
	}
	if err := zipped.Close(); err != nil {
		t.Fatalf("zip: %v", err)
	}
	return fakeArtifact{id: id, created: publishedAt(0), commit: commit, headRepository: 1, run: runFor("push", commit), zip: archive.Bytes()}
}

// fetch -levels-out writes the level file of the trusted artifact beside
// the map. An artifact without one still gives the map, says so, and
// succeeds; a level file of another commit is refused the same way. Either
// leaves no level file behind.
func TestFetchHandsTheLevelFileOverWithTheMap(t *testing.T) {
	t.Parallel()
	ofTheMap := `{"format": 1, "module": "e2e", "mapCommit": "` + commitOfTheMap + `", "levels": {"e2e": {"sometimes": {"level": "function"}}}}`
	cases := []struct {
		name, levels string
		want         string
		said         string
	}{
		{"the level file of the map's commit", ofTheMap, ofTheMap, "testimpact: fetched the level file of e2e at " + commitOfTheMap},
		{"no level file", "", "", "testimpact: fetched no level file of e2e: the artifact holds no e2e.levels.json; none is written to"},
		{"a level file of another commit", strings.Replace(ofTheMap, commitOfTheMap, firstCommit, 1), "", "testimpact: fetched no level file of e2e: the artifact's e2e.levels.json is of e2e at " + firstCommit + ", its map of e2e at " + commitOfTheMap + ": refused"},
		{"a level file of another module", strings.Replace(ofTheMap, `"module": "e2e"`, `"module": "libs/other"`, 1), "", "is of libs/other at " + commitOfTheMap + ", its map of e2e at " + commitOfTheMap + ": refused"},
		{"a level file of another format", `{"format": 2, "module": "e2e", "mapCommit": "` + commitOfTheMap + `"}`, "", "testimpact: fetched no level file of e2e: the artifact's e2e.levels.json is of format 2, and this version reads format 1"},
		{"a level file this version cannot read", `{"format": 1, "module": "e2e", "mapCommit": "` + commitOfTheMap + `", "levels": {"e2e": {"nope": {"level": "x"}}}}`, "", "testimpact: fetched no level file of e2e: testimpact.levels: the level file e2e.levels.json names the rule \"nope\""},
		{"a level file of a level this version does not know", strings.Replace(ofTheMap, `"function"`, `"block"`, 1), "", "testimpact: fetched no level file of e2e: testimpact.levels: the level file e2e.levels.json gives sometimes under \"e2e\" the level \"block\""},
		{"a level file that is not JSON", `{"format": 1,`, "", "testimpact: fetched no level file of e2e: testimpact.levels: read the level file e2e.levels.json: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			server := serve(t, &fakeArtifacts{listed: []fakeArtifact{levelArtifact(t, 1, commitOfTheMap, c.levels)}})
			dir := t.TempDir()
			out, levelsOut := filepath.Join(dir, "e2e.json.gz"), filepath.Join(dir, "e2e.levels.json")
			// A level file of an earlier fetch is never left to be read.
			if err := os.WriteFile(levelsOut, []byte("an earlier fetch's"), 0o600); err != nil {
				t.Fatal(err)
			}
			getenv := func(name string) string {
				if name == tokenVariable {
					return "token-of-the-test"
				}
				return ""
			}
			var stdout bytes.Buffer
			err := run(context.Background(), withConfig([]string{"fetch", "-repo", "o/r", "-api", server.URL, "-out", out, "-levels-out", levelsOut}, fixtureConfigFile(t)), getenv, http.DefaultTransport, &stdout, io.Discard)
			if err != nil {
				t.Fatalf("fetch: %v", err)
			}
			if m, problem := readMap(out); m == nil || m.Commit != commitOfTheMap {
				t.Errorf("the map fetched: %v (%s), want the map of %s", m, problem, commitOfTheMap)
			}
			data, readErr := os.ReadFile(levelsOut)
			switch {
			case c.want == "" && !errors.Is(readErr, fs.ErrNotExist):
				t.Errorf("the level file = %q, %v; want none", data, readErr)
			case c.want != "" && string(data) != c.want:
				t.Errorf("the level file = %q, %v; want the artifact's %q", data, readErr, c.want)
			}
			if !strings.Contains(stdout.String(), c.said) {
				t.Errorf("fetch printed\n%s\nwant it to say %q", stdout.String(), c.said)
			}
		})
	}
}

// The time a level moves at is the new map's RecordedAt alone: the same
// run judged on two days of the command's clock writes the same bytes.
func TestLevelsReadsNoClock(t *testing.T) {
	t.Parallel()
	var written [][]byte
	for _, day := range []time.Time{theDay, theDay.Add(400 * 24 * time.Hour)} {
		r := newFullRun(t, shadowNarrows)
		r.clone.now = day
		_, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
		if err != nil {
			t.Fatalf("levels: %v", err)
		}
		written = append(written, data)
	}
	if !bytes.Equal(written[0], written[1]) || !bytes.Contains(written[0], []byte(`"lastNarrow": "`+fullRunRecordedAt+`"`)) {
		t.Errorf("on two days of the clock levels wrote\n%s\nand\n%s\nwant the same bytes, stamped with the map's RecordedAt", written[0], written[1])
	}
}

// shadowTwoRules is a trust section in shadow whose sometimes and stale may
// narrow, after two exposures.
const shadowTwoRules = "{mode: shadow, ladders: {sometimes: [package, function], stale: [db+came, came]}, shared: {narrow: {window: 2}}}"

// narrowBoth is a level file of the map before with sometimes and stale at
// their narrower levels.
func narrowBoth() *testimpact.LevelFile {
	return &testimpact.LevelFile{Format: testimpact.LevelFormat, Module: "e2e", MapCommit: firstCommit, Levels: map[string]map[testimpact.RuleID]testimpact.RuleState{
		"e2e": {testimpact.RuleSometimes: {Level: "function"}, testimpact.RuleStale: {Level: "came"}},
	}}
}

// planFrom makes the gate's plan of the landing at place i one of the map
// of commit.
func (r *fullRun) planFrom(i int, commit string) {
	selection := r.landings[i].Selections["e2e"]
	selection.MapCommit = commit
	r.landings[i].Selections["e2e"] = selection
}

// judgedNarrow makes the gate's plans of the landings judged at
// sometimes=function and stale=came, with no next level left.
func judgedNarrow(r *fullRun) {
	r.levelsBefore = narrowBoth()
	for _, l := range r.landings {
		l.Selections["e2e"].Levels.Effective[testimpact.RuleSometimes] = "function"
		l.Selections["e2e"].Levels.Effective[testimpact.RuleStale] = "came"
		l.Selections["e2e"].Levels.Next = nil
	}
}

// What makes a landing an exposure or none, what makes a full run no
// evidence, and which inputs levels refuses.
func TestLevelsJudgesEachLandingAndInput(t *testing.T) {
	t.Parallel()
	level := func(f *testimpact.LevelFile, rule testimpact.RuleID) testimpact.RuleState {
		return f.Levels["e2e"][rule]
	}
	exposedBy := func(f *testimpact.LevelFile) []string {
		var commits []string
		for _, e := range level(f, testimpact.RuleSometimes).Exposures {
			commits = append(commits, e.Landing)
		}
		return commits
	}
	cases := []struct {
		name   string
		change func(r *fullRun)
		// exposed are the landings sometimes counts, where the run moves
		// nothing else; levels, where set, the level of each rule after.
		exposed []string
		levels  map[testimpact.RuleID]string
		said    string
		err     fail.Code
	}{
		{
			name: "a landing whose next level left out no test is no exposure",
			change: func(r *fullRun) {
				r.landings[0].Selections["e2e"].Levels.Next[testimpact.RuleSometimes] = testimpact.NextLevel{Level: "function", Picks: 2}
			},
			exposed: []string{landingTwo},
		},
		{
			name:    "a landing whose plan was made from another map, and that came before the map before, is no exposure",
			change:  func(r *fullRun) { r.planFrom(0, sideCommit) },
			exposed: []string{landingTwo},
			said:    "testimpact: e2e: levels: commit " + short(landingOne) + " (" + short(landingOne) + ") is no exposure: its plan was made from the map of " + short(sideCommit) + ", not from the map before the recording, " + short(firstCommit) + ", and it cannot be planned again from that map: the landing's first parent does not descend from the map's commit in this clone\n",
		},
		{
			name: "a landing planned from another map that git cannot answer for is no exposure",
			change: func(r *fullRun) {
				replannable(r)
				r.clone.brokenFile = "e2e/a/a_test.go"
			},
			exposed: []string{landingTwo},
			said:    "is no exposure: its plan was made from the map of " + short(sideCommit) + ", not from the map before the recording, " + short(firstCommit) + ", and it cannot be planned again from that map: git gave no answer about a file of the landing: ",
		},
		{
			name: "a landing planned from another map still widens by a failed test its levels left out",
			change: func(r *fullRun) {
				judgedNarrow(r)
				r.planFrom(0, sideCommit)
				r.landings[0].Selections["e2e"].Levels.Dropped = map[string][]string{"sometimes": {"e2e/a TestG"}}
				r.done.Failed = []string{"e2e/a TestG"}
			},
			levels: map[testimpact.RuleID]string{testimpact.RuleSometimes: "package", testimpact.RuleStale: "came"},
		},
		{
			name: "a landing whose selections were not read is no exposure",
			change: func(r *fullRun) {
				r.landings[0].Problem, r.landings[0].Selections = "no merge-queue run of the gate has the commit as its head", nil
			},
			exposed: []string{landingTwo},
			said:    "is no exposure: its selections were not read: no merge-queue run of the gate has the commit as its head\n",
		},
		{
			name:    "a landing before the module's recording of every test before is not read",
			change:  func(r *fullRun) { r.after = map[string]int{"e2e": 1} },
			exposed: []string{landingTwo},
		},
		{
			name:    "a landing git cannot tell the changes of is no exposure",
			change:  func(r *fullRun) { r.clone.brokenFile = "libs/p/p.go" },
			exposed: nil,
			said:    "is no exposure: what it changed was not read: ",
		},
		{
			name:    "selections of another commit than the recording are no evidence",
			change:  func(r *fullRun) { r.head = sideCommit },
			exposed: nil,
			said:    "the selections are of " + short(sideCommit) + ", the recording of " + short(landingTwo) + ": no evidence",
		},
		{
			name: "a map that does not say when it was recorded is no evidence",
			change: func(r *fullRun) {
				r.fresh = testimpact.Build(landingTwo, "e2e", nil, []testimpact.Recorded{
					{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true}, Funcs: []string{"libs/p/p.go#F"}},
					{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true}, Funcs: []string{"libs/p/p.go#G"}},
				}, nil)
			},
			exposed: nil,
			said:    "the map does not say when it was recorded (\"\"): no evidence",
		},
		{
			name: "combined widens the rules combinedBy names",
			change: func(r *fullRun) {
				judgedNarrow(r)
				levels := r.landings[1].Selections["e2e"].Levels
				levels.Dropped = map[string][]string{testimpact.Combined: {"e2e/a TestG"}}
				levels.CombinedBy = map[string][]testimpact.RuleID{"e2e/a TestG": {testimpact.RuleStale}}
				r.done.Failed = []string{"e2e/a TestG"}
			},
			levels: map[testimpact.RuleID]string{testimpact.RuleSometimes: "function", testimpact.RuleStale: "db+came"},
		},
		{
			name: "combined without combinedBy widens every rule its plan was judged narrower at",
			change: func(r *fullRun) {
				judgedNarrow(r)
				r.landings[1].Selections["e2e"].Levels.Dropped = map[string][]string{testimpact.Combined: {"e2e/a TestG"}}
				r.done.Failed = []string{"e2e/a TestG"}
			},
			levels: map[testimpact.RuleID]string{testimpact.RuleSometimes: "package", testimpact.RuleStale: "db+came"},
		},
		{
			name: "a level file before of another module starts at the widest",
			change: func(r *fullRun) {
				r.levelsBefore = narrowBoth()
				r.levelsBefore.Module = "libs/other"
				r.landings = r.landings[:1]
			},
			exposed: []string{landingOne},
			said:    "every rule starts at its widest: the level file before is of the module \"libs/other\", not e2e",
		},
		{
			name: "a level file before of another format starts at the widest",
			change: func(r *fullRun) {
				r.levelsBefore = narrowBoth()
				r.levelsBefore.Format = 2
				r.landings = r.landings[:1]
			},
			exposed: []string{landingOne},
			said:    "every rule starts at its widest: the level file before is of format 2, and this version reads format 1",
		},
		{
			name:   "a map before of another commit than the plan's is the caller's fault",
			change: func(r *fullRun) { r.before.Commit = sideCommit },
			err:    entry.CodeUsage,
		},
		{
			name: "a map of another module is the caller's fault",
			change: func(r *fullRun) {
				r.fresh = testimpact.Build(landingTwo, "libs/other", nil, nil, nil)
				r.fresh.RecordedAt = fullRunRecordedAt
			},
			err: entry.CodeUsage,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newFullRun(t, shadowTwoRules)
			c.change(r)
			printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
			if c.err != "" {
				if !fail.Has(err, c.err) || data != nil {
					t.Errorf("levels: %v, wrote %q; want %s and no file", err, data, c.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("levels: %v\n%s", err, printed)
			}
			f := readLevelFile(t, data)
			if c.levels != nil {
				for rule, want := range c.levels {
					if got := level(f, rule).Level; got != want {
						t.Errorf("%s = %q, want %q", rule, got, want)
					}
				}
			} else if got := exposedBy(f); !slices.Equal(got, c.exposed) || level(f, testimpact.RuleSometimes).Level != "package" {
				t.Errorf("sometimes = %+v, want it at package with the exposures of %q", level(f, testimpact.RuleSometimes), c.exposed)
			}
			if !strings.Contains(printed, c.said) {
				t.Errorf("levels printed\n%s\nwant it to say %q", printed, c.said)
			}
		})
	}
}

// replannable makes the gate's plan of landingOne one of an older map, and
// the clone able to plan it again from the map before: its first parent
// descends from the map's commit, its tree holds e2e's workspace and test
// file, and the map before holds F as a function a test executes only
// sometimes, so that at the widest the change to F picks TestF, and TestG by
// F's package, and sometimes=function leaves TestG out.
func replannable(r *fullRun) {
	r.planFrom(0, sideCommit)
	c := r.clone
	c.ancestors = append(c.ancestors, firstCommit+" "+landingOne+"^")
	c.tracked = "e2e/a/a_test.go\x00"
	c.blobs[firstCommit+":libs/p/p.go"] = libraryBefore
	c.blobs[landingOne+":e2e/a/a_test.go"] = testsOfA
	c.blobs[landingOne+":go.work"] = "go 1.27\n\nuse ./e2e\n"
	c.blobs[landingOne+":e2e/go.mod"] = "module " + fixturePrefix + "e2e\n\ngo 1.27\n"
	c.diffs[firstCommit+" "+landingOne] = "M\x00libs/p/p.go\x00"
	c.diffs[firstCommit+" "+landingOne+"^"] = ""
	r.before = testimpact.Build(firstCommit, "e2e", []string{"libs/p/p.go#Unused"}, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true}, Funcs: []string{"libs/p/p.go#F"}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true}, Funcs: []string{"libs/p/p.go#G"}},
	}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}})
	r.before.Sometimes = []int{slices.Index(r.before.Funcs, "libs/p/p.go#F")}
}

// A landing whose gate plan was made from an older map, because the merge
// queue's run started before the map before was published, is planned
// again from the map before, from its first parent, at the levels its plan
// was judged at: that plan is its exposure. With the landing after it,
// planned from the map before, the window of two is whole and sometimes
// narrows; each landing is counted once.
func TestLevelsPlansAgainALandingPlannedFromAnOlderMap(t *testing.T) {
	t.Parallel()
	r := newFullRun(t, shadowNarrows)
	replannable(r)
	printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil {
		t.Fatalf("levels: %v\n%s", err, printed)
	}
	if got := readLevelFile(t, data).Levels["e2e"][testimpact.RuleSometimes]; !reflect.DeepEqual(got, testimpact.RuleState{Level: "function", LastNarrow: fullRunRecordedAt}) {
		t.Errorf("sometimes = %+v, want narrowed to function", got)
	}
	for _, line := range []string{
		"testimpact: e2e: levels: commit " + short(landingOne) + " (" + short(landingOne) + ") is judged by its plan made again from the map before the recording, " + short(firstCommit) + ": its gate's plan was made from the map of " + short(sideCommit) + "\n",
		"2 landings whose plans said what the levels would do, 2 of them an exposure of some rule, 0 failed tests that the levels left out\n",
		"testimpact: e2e: levels (shadow): sometimes=function: narrowed: 2 exposures, 0 reach misses\n",
	} {
		if !strings.Contains(printed, line) {
			t.Errorf("levels printed\n%s\nwant the line\n%s", printed, line)
		}
	}
	if want := "git merge-base --is-ancestor " + firstCommit + " " + landingOne + "^"; !slices.Contains(r.clone.calls, want) {
		t.Errorf("git was asked %q, want %q: the landing came after the map before", r.clone.calls, want)
	}

	// The plan made again is what is judged: where it leaves nothing out
	// at a next level (no function of the map before runs only sometimes),
	// the landing is no exposure, whatever its gate's plan said.
	r = newFullRun(t, shadowNarrows)
	replannable(r)
	r.before.Sometimes = nil
	_, data, err = r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil {
		t.Fatalf("levels: %v", err)
	}
	if got := readLevelFile(t, data).Levels["e2e"][testimpact.RuleSometimes]; !reflect.DeepEqual(got.Exposures, []testimpact.LevelExposure{{Landing: landingTwo}}) {
		t.Errorf("sometimes = %+v, want the exposure of the landing planned from the map before alone", got)
	}
}

// A landing planned again is never a clean exposure by a failed test of
// the recording that its plan made again leaves out: at a rule's next level
// the test is a reach miss of the exposure, and the rule holds; at the
// plan's own levels the landing is no exposure, and the test widens the
// rule, though the gate's plan of the older map did not leave it out.
func TestALandingPlannedAgainCountsNoFailedTestItLeavesOutAsClean(t *testing.T) {
	t.Parallel()
	r := newFullRun(t, shadowNarrows)
	replannable(r)
	r.done.Failed = []string{"e2e/a TestG"}
	printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil {
		t.Fatalf("levels: %v\n%s", err, printed)
	}
	want := testimpact.RuleState{Level: "package", Exposures: []testimpact.LevelExposure{
		{Landing: landingOne, ReachMisses: []string{"e2e/a TestG"}},
		{Landing: landingTwo},
	}}
	if got := readLevelFile(t, data).Levels["e2e"][testimpact.RuleSometimes]; !reflect.DeepEqual(got, want) {
		t.Errorf("sometimes = %+v, want %+v", got, want)
	}
	if line := "sometimes=package: held: 1 reach misses in its last 2 exposures, more than 0"; !strings.Contains(printed, line) {
		t.Errorf("levels printed\n%s\nwant %q", printed, line)
	}

	// Judged at sometimes=function, the plan made again leaves the failed
	// TestG out at its own level: no exposure, and sometimes widens.
	r = newFullRun(t, shadowTwoRules)
	replannable(r)
	r.landings = r.landings[:1]
	r.levelsBefore = narrowBoth()
	r.levelsBefore.Levels["e2e"][testimpact.RuleStale] = testimpact.RuleState{Level: "db+came"}
	levels := r.landings[0].Selections["e2e"].Levels
	levels.Effective[testimpact.RuleSometimes] = "function"
	levels.Next = map[testimpact.RuleID]testimpact.NextLevel{testimpact.RuleStale: {Level: "came", Picks: 1, Dropped: []string{"e2e/a TestF"}}}
	r.done.Failed = []string{"e2e/a TestG"}
	printed, data, err = r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil {
		t.Fatalf("levels: %v\n%s", err, printed)
	}
	f := readLevelFile(t, data)
	if got := f.Levels["e2e"][testimpact.RuleSometimes]; got.Level != "package" || len(got.Exposures) > 0 {
		t.Errorf("sometimes = %+v, want widened to package by the failed TestG", got)
	}
	if got := f.Levels["e2e"][testimpact.RuleStale]; len(got.Exposures) > 0 {
		t.Errorf("stale = %+v, want no exposure", got)
	}
	if line := "sometimes=package: widened: 1 failed tests its narrower level left out (e2e/a TestG)"; !strings.Contains(printed, line) {
		t.Errorf("levels printed\n%s\nwant %q", printed, line)
	}
}

// The level file of a module in the map's artifact is named by its slug,
// as the map is.
func TestTheLevelFileIsNamedByTheModulesSlug(t *testing.T) {
	t.Parallel()
	for module, want := range map[string]string{"e2e": "e2e.levels.json", "libs/x": "libs-x.levels.json", "./libs/x/": "libs-x.levels.json"} {
		if got := levelFileName(module); got != want {
			t.Errorf("the level file of %q = %q, want %q", module, got, want)
		}
	}
}

// Only the merge queue's runs are read: a pull request's run of the same
// commit, with a plan whose levels say anything at all, is passed over,
// and its artifacts are never asked for.
func TestAPullRequestsRunIsNoSelection(t *testing.T) {
	t.Parallel()
	var runs map[string]any
	if err := json.Unmarshal(recordedFile(t, "runs.json"), &runs); err != nil {
		t.Fatal(err)
	}
	list := runs["workflow_runs"].([]any)
	pr := map[string]any{}
	for k, v := range list[0].(map[string]any) {
		pr[k] = v
	}
	pr["id"], pr["event"] = 9000000002, "pull_request"
	runs["workflow_runs"] = append(list, pr)
	answer, err := json.Marshal(runs)
	if err != nil {
		t.Fatal(err)
	}
	plan := recordedFile(t, "e2e-levels.plan.json")
	var asked []string
	server := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path)
		switch r.URL.Path {
		case "/repos/owner/repo/actions/runs":
			if r.URL.Query().Get("head_sha") == landedFirst {
				_, _ = w.Write(answer)
				return
			}
			_, _ = io.WriteString(w, `{"total_count": 0, "workflow_runs": []}`)
		case "/repos/owner/repo/actions/runs/" + runOfFirst + "/artifacts":
			_, _ = w.Write(recordedFile(t, "artifacts.json"))
		case "/repos/owner/repo/actions/artifacts/" + artifactOfFirst + "/zip":
			var archive bytes.Buffer
			zipped := zip.NewWriter(&archive)
			file, _ := zipped.Create("e2e.plan.json")
			_, _ = file.Write(plan)
			_ = zipped.Close()
			_, _ = w.Write(archive.Bytes())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	r := newClone(t)
	r.log = trunkLog
	dir := t.TempDir()
	planOfEveryTest(t, dir, recordingPlan{Plan: testimpact.Plan{Module: "e2e", Tests: 240}, afterMerge: afterMerge{Since: landedBefore}})
	out := filepath.Join(dir, "selections.json")
	if err := r.withGitHub(io.Discard, "selections", "-root", r.root, "-repo", "owner/repo", "-api", server.URL, "-dir", dir, "-out", out); err != nil {
		t.Fatalf("selections: %v", err)
	}
	var got selectionsRead
	if err := json.Unmarshal(mustRead(t, out), &got); err != nil || len(got.Landings) != 2 {
		t.Fatalf("read the selections: %v, %+v", err, got.Landings)
	}
	if first := got.Landings[0]; !slices.Equal(first.Runs, []int64{9000000001}) || first.Selections["e2e"].Run != 9000000001 {
		t.Errorf("the landing of #22 = %+v, want the merge queue's run 9000000001 alone", first)
	}
	if slices.Contains(asked, "/repos/owner/repo/actions/runs/9000000002/artifacts") {
		t.Errorf("GitHub was asked %q, want nothing of the pull request's run", asked)
	}
}
