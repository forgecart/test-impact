// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// seedBroken is how a renamed column fails a test in Seed, as a recording
// reads it from what the test printed (testimpact.SeedFailure).
const seedBroken = "host/1.sql: ERROR: column \"state\" of relation \"holds\" does not exist (SQLSTATE 42703)"

// The recording of every test that took the place of a plan answers a
// failed test the plan left out only because a stand-in answered for its
// Seed, when the two failed in Seed alike in that recording: merge keeps
// how each failed there, and writes no map that holds it.
func TestBackstopAnswersAFailureInSeedTheStandInShares(t *testing.T) {
	t.Parallel()
	r, before := twoTests(t)
	previous := r.writeMap("before", before)
	dir := t.TempDir()
	plan, out, recorded, summary := filepath.Join(dir, "plan.json"), filepath.Join(dir, "map.json.gz"), filepath.Join(dir, "recorded.json"), filepath.Join(dir, "summary.md")
	writePlan := func(dropped []string) {
		instead := &testimpact.Instead{Since: firstCommit, Mode: testimpact.ModePicked, Picks: []string{"e2e/a TestF"}, SeedStandIns: []string{"e2e/a TestF"}, SeedDropped: dropped}
		data, err := json.Marshal(testimpact.Plan{Module: "e2e", Mode: testimpact.ModeFull, Instead: instead})
		if err != nil {
			t.Fatalf("write the plan: %v", err)
		}
		if err := os.WriteFile(plan, data, 0o600); err != nil {
			t.Fatalf("write the plan: %v", err)
		}
	}
	test := func(name string, passed bool, seed string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: passed, SeedFailure: seed}, Funcs: []string{"libs/p/p.go#" + name[4:]}}
	}
	run := func(tests ...testimpact.Recorded) (string, error) {
		t.Helper()
		var stdout bytes.Buffer
		shard := r.writeMap("shard", testimpact.Build(secondCommit, "e2e", nil, tests, nil))
		if err := r.do(&stdout, "merge", "-root", r.root, "-previous", previous, "-plan", plan, "-recorded", recorded, "-out", out, shard); err != nil {
			t.Fatalf("merge: %v", err)
		}
		err := r.do(&stdout, "backstop", "-root", r.root, "-plan", plan, "-recorded", recorded, "-summary", summary)
		return stdout.String(), err
	}

	writePlan([]string{"e2e/a TestG"})
	printed, err := run(test("TestF", false, seedBroken), test("TestG", false, seedBroken))
	const answered = "testimpact: ANSWERED e2e/a TestG: it failed in Seed as the stand-in e2e/a TestF did: " + seedBroken
	if err != nil || !strings.Contains(printed, answered) || !strings.Contains(printed, "; 0 MISS") {
		t.Errorf("a dropped test that failed in Seed as the stand-in did: %v, printed %q, want %q and no MISS", err, printed, answered)
	}
	if text, _ := os.ReadFile(summary); !strings.Contains(string(text), "- ANSWERED `e2e/a TestG`") {
		t.Errorf("the summary %q, want TestG answered", text)
	}
	var done recordedTests
	if err := json.Unmarshal(mustRead(t, recorded), &done); err != nil || done.SeedFailures["e2e/a TestG"] != seedBroken || done.SeedFailures["e2e/a TestF"] != seedBroken {
		t.Errorf("the recorded tests' failures in Seed = %q (%v), want both tests' %q", done.SeedFailures, err, seedBroken)
	}
	if m, _ := readMap(out); m == nil || len(m.Tests) != 2 || m.Tests[0].SeedFailure != "" || m.Tests[1].SeedFailure != "" {
		t.Errorf("the map merge wrote: %+v, want its tests without their failures in Seed", m)
	}

	for _, c := range []struct {
		name    string
		dropped []string
		tests   []testimpact.Recorded
	}{
		{"they failed in Seed differently", []string{"e2e/a TestG"}, []testimpact.Recorded{test("TestF", false, seedBroken), test("TestG", false, "team/1.sql: ERROR: other")}},
		{"the stand-in passed", []string{"e2e/a TestG"}, []testimpact.Recorded{test("TestF", true, ""), test("TestG", false, seedBroken)}},
		{"the test failed outside Seed", []string{"e2e/a TestG"}, []testimpact.Recorded{test("TestF", false, seedBroken), test("TestG", false, "")}},
		{"no stand-in answered for the test", nil, []testimpact.Recorded{test("TestF", false, seedBroken), test("TestG", false, seedBroken)}},
	} {
		writePlan(c.dropped)
		printed, err := run(c.tests...)
		if !fail.Has(err, codeFailed) || !strings.Contains(printed, "testimpact: MISS e2e/a TestG: it failed in the recording of every test") || strings.Contains(printed, "ANSWERED") {
			t.Errorf("%s: %v, printed %q, want the MISS of TestG and no answer", c.name, err, printed)
		}
	}

	// A file merge wrote before it kept the failures in Seed holds none:
	// every failure the plan left out is a miss, as before.
	writePlan([]string{"e2e/a TestG"})
	old := filepath.Join(dir, "old.json")
	if err := os.WriteFile(old, []byte(`{"commit":"`+secondCommit+`","recorded":["e2e/a TestF","e2e/a TestG"],"failed":["e2e/a TestF","e2e/a TestG"]}`), 0o600); err != nil {
		t.Fatalf("write the recorded tests: %v", err)
	}
	var stdout bytes.Buffer
	err = r.do(&stdout, "backstop", "-root", r.root, "-plan", plan, "-recorded", old)
	if !fail.Has(err, codeFailed) || !strings.Contains(stdout.String(), "testimpact: MISS e2e/a TestG") || strings.Contains(stdout.String(), "ANSWERED") {
		t.Errorf("an older file of the recorded tests: %v, printed %q, want the MISS of TestG", err, stdout.String())
	}
}

// Without a map before (a recording of every test merged afresh) the map
// merge writes is the recording itself: the recorded tests still keep how
// each test failed in Seed, and the map does not.
func TestARecordingOfEveryTestWithoutAMapBeforeKeepsHowTestsFailedInSeed(t *testing.T) {
	t.Parallel()
	r, _ := twoTests(t)
	dir := t.TempDir()
	plan, out, recorded := filepath.Join(dir, "plan.json"), filepath.Join(dir, "map.json.gz"), filepath.Join(dir, "recorded.json")
	instead := &testimpact.Instead{Since: firstCommit, Mode: testimpact.ModePicked, Picks: []string{"e2e/a TestF"}, SeedStandIns: []string{"e2e/a TestF"}, SeedDropped: []string{"e2e/a TestG"}}
	data, err := json.Marshal(testimpact.Plan{Module: "e2e", Mode: testimpact.ModeFull, Instead: instead})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if err := os.WriteFile(plan, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	test := func(name string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, SeedFailure: seedBroken}, Funcs: []string{"libs/p/p.go#" + name[4:]}}
	}
	shard := r.writeMap("shard", testimpact.Build(secondCommit, "e2e", nil, []testimpact.Recorded{test("TestF"), test("TestG")}, nil))
	var stdout bytes.Buffer
	if err := r.do(&stdout, "merge", "-root", r.root, "-plan", plan, "-recorded", recorded, "-out", out, shard); err != nil {
		t.Fatalf("merge: %v", err)
	}
	var done recordedTests
	if err := json.Unmarshal(mustRead(t, recorded), &done); err != nil || done.SeedFailures["e2e/a TestF"] != seedBroken || done.SeedFailures["e2e/a TestG"] != seedBroken {
		t.Errorf("the recorded tests' failures in Seed = %q (%v), want both tests' %q", done.SeedFailures, err, seedBroken)
	}
	if m, _ := readMap(out); m == nil || len(m.Tests) != 2 || m.Tests[0].SeedFailure != "" || m.Tests[1].SeedFailure != "" {
		t.Errorf("the map merge wrote: %+v, want its tests without their failures in Seed", m)
	}
	stdout.Reset()
	err = r.do(&stdout, "backstop", "-root", r.root, "-plan", plan, "-recorded", recorded)
	const answered = "testimpact: ANSWERED e2e/a TestG: it failed in Seed as the stand-in e2e/a TestF did: " + seedBroken
	if err != nil || !strings.Contains(stdout.String(), answered) {
		t.Errorf("backstop: %v, printed %q, want %q", err, stdout.String(), answered)
	}
}

// After the merge no failure is answered by a stand-in: the gate's run that
// left the test out passed, its stand-in with it. A stand-in that failed
// alike in the recording is named with the miss.
func TestTheRunAfterAMergeNamesAStandInThatFailedAlikeAndKeepsTheMiss(t *testing.T) {
	t.Parallel()
	const head = "c2c2c2c2c2c2c2c2c2c2c2c2c2c2c2c2c2c2c2c2"
	read := selectionsRead{
		Head:  head,
		After: map[string]int{"e2e": 1},
		Landings: []landing{{
			Commit: head, PullRequest: 7, Runs: []int64{11}, Conclusion: "success",
			Selections: map[string]gateSelection{"e2e": selectionOf(11, testimpact.Plan{
				Module: "e2e", Mode: testimpact.ModePicked, Tests: 2, Changed: 1,
				Picks: []testimpact.Pick{{Package: "e2e/a", Name: "TestF"}}, SeedStandIns: []string{"e2e/a TestF"}, SeedDropped: []string{"e2e/a TestG"},
			})},
		}},
	}
	data, err := json.Marshal(read)
	if err != nil {
		t.Fatalf("write the selections: %v", err)
	}
	file := filepath.Join(t.TempDir(), "selections.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatalf("write the selections: %v", err)
	}
	whole := &recordingPlan{Plan: testimpact.Plan{Module: "e2e", MapCommit: firstCommit}, afterMerge: afterMerge{Since: firstCommit}}
	for _, c := range []struct {
		name  string
		seeds map[string]string
		note  bool
	}{
		{"alike", map[string]string{"e2e/a TestF": seedBroken, "e2e/a TestG": seedBroken}, true},
		{"differently", map[string]string{"e2e/a TestF": seedBroken, "e2e/a TestG": "team/1.sql: ERROR: other"}, false},
		{"without the failures in Seed", nil, false},
	} {
		held, unread := holdAgainst(file, whole, recordedTests{Commit: head, Failed: []string{"e2e/a TestF", "e2e/a TestG"}, SeedFailures: c.seeds}, fixtureConfig(t).GateName())
		if held == nil {
			t.Fatalf("%s: the selections were not read: %s", c.name, unread)
		}
		if got := held.missed(); len(got) != 1 || got[0] != "e2e/a TestG" {
			t.Errorf("%s: missed %q, want TestG: after the merge a stand-in answers for nothing", c.name, got)
		}
		var text, mark strings.Builder
		held.print(&text, &mark)
		const note = "The stand-in e2e/a TestF failed alike in the recording but passed in the gate (#7): " + seedBroken + "."
		if got := strings.Contains(text.String(), note); got != c.note {
			t.Errorf("%s: the miss names the stand-in: %v, want %v; printed %q", c.name, got, c.note, text.String())
		}
	}
}

// A recording keeps, of a test that failed in Seed, how it failed there:
// merge hands it on to backstop. A test that failed otherwise, or passed,
// keeps none.
func TestARecordingKeepsHowATestFailedInSeed(t *testing.T) {
	t.Parallel()
	const seedLine = "    helpers.go:516: dbtest: apply fixture /tmp/testimpact1/db/fixtures/host/1.sql: ERROR: column \"state\" of relation \"holds\" does not exist (SQLSTATE 42703)\n"
	r := onePackage(t, map[string]testRun{
		"TestSeedBroken": {profile: profileOf("A"), fails: true, prints: "--- FAIL: TestSeedBroken (0.00s)\n" + seedLine + "FAIL\n"},
		"TestOtherwise":  {profile: profileOf("B"), fails: true, prints: "--- FAIL: TestOtherwise (0.00s)\n    host_test.go:9: not held\nFAIL\n"},
		"TestFine":       {profile: profileOf("C"), prints: "=== RUN   TestFine\n" + seedLine + "PASS\n"},
	}, []string{"TestSeedBroken", "TestOtherwise", "TestFine"}, nil)
	r.config = exampleConfigFile(t)
	r.budget = roomy()
	plan := planOfEvery(t, map[string]testimpact.Cost{"e2e/host TestSeedBroken": light(10), "e2e/host TestOtherwise": light(10), "e2e/host TestFine": light(10)})
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out); !fail.Has(err, codeFailed) {
		t.Fatalf("record: %v, want %s for the two tests that failed", err, codeFailed)
	}
	got := recordedBy(t, out)
	for name, want := range map[string]string{"TestSeedBroken": seedBroken, "TestOtherwise": "", "TestFine": ""} {
		if got[name].SeedFailure != want {
			t.Errorf("%s failed in Seed as %q, want %q", name, got[name].SeedFailure, want)
		}
	}
}
