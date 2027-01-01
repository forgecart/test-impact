// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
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

// restFlagsOf are the flags of the plan of a run after a merge that leaves
// a rest to run plainly.
var restFlagsOf = []string{"-rest", "-full-after", "20h", "-full-landings", "10", "-shards", "12"}

// recordingOf reads a plan of a recording.
func recordingOf(t *testing.T, file string) *recordingPlan {
	t.Helper()
	p, _, err := readRecordingPlan(file)
	if err != nil {
		t.Fatalf("read the plan: %v", err)
	}
	return p
}

// plan -rest records what the rules pick and deals every other test over the
// same shards, by the time each takes; it says since which commit the
// landings count.
func TestPlanRestRecordsThePicksAndRunsTheOthersPlainly(t *testing.T) {
	t.Parallel()
	r, m := twoTests(t)
	m.CoverVersion = testimpact.CoverVersion
	args := append([]string{"-module", "e2e", "-map", r.writeMap("map", m)}, restFlagsOf...)
	_, file := r.plan(args...)
	p := recordingOf(t, file)
	if p.Mode != testimpact.ModePicked || !slices.Equal(names(p.Picks), []string{"TestF"}) || p.Picks[0].Reason != "executed libs/p/p.go F, which changed" || p.Since != firstCommit || p.Reasons != nil {
		t.Errorf("plan -rest = %s %+v since %q, want TestF picked with its reason, since the map's commit", p.Mode, p.Picks, p.Since)
	}
	// TestF took 400 s when it was recorded: a shard of its own. TestG took
	// 500 s, a quarter of which is what its plain run is taken for.
	want := &restPlan{Recorded: 1, Tests: 1, Millis: 125_000, Shards: []restShard{{}, {Millis: 125_000, Tests: map[string][]string{"e2e/a": {"TestG"}}}}}
	if got, _ := json.Marshal(p.Rest); string(got) != string(must(json.Marshal(want))) {
		t.Errorf("the rest = %s, want %s", got, must(json.Marshal(want)))
	}
	if !slices.Equal(p.Shards, []int{0, 1}) || !slices.Equal(p.ShardLoads, []testimpact.ShardLoad{{Tests: 1, Millis: 400_000}, {}}) {
		t.Errorf("the shards %v record %+v, want two of which the first records TestF", p.Shards, p.ShardLoads)
	}
	// The plain time of the map is taken before a quarter of the recorded.
	m.Tests[1].PlainMillis = 40_000
	_, file = r.plan(append([]string{"-map", r.writeMap("map", m)}, args[4:]...)...)
	if p := recordingOf(t, file); p.Rest.Millis != 40_000 {
		t.Errorf("TestG ran plainly in 40 s, and its next plain run is taken for %d ms", p.Rest.Millis)
	}
	// A landing that reaches no test records none, and every test runs.
	r.changed = ""
	var stdout bytes.Buffer
	if err := r.do(&stdout, append([]string{"plan", "-root", r.root, "-out", file, "-map", r.writeMap("map", m)}, restFlagsOf...)...); err != nil {
		t.Fatalf("plan -rest: %v", err)
	}
	p = recordingOf(t, file)
	if p.Mode != testimpact.ModeEmpty || p.Rest.Recorded != 0 || p.Rest.Tests != 2 || !slices.Equal(p.Shards, []int{0}) || p.Since != firstCommit {
		t.Errorf("a landing that reaches no test: %s, %d shards of which %d record, %d tests of the rest, since %q; want both tests to run plainly in one", p.Mode, len(p.Shards), p.Rest.Recorded, p.Rest.Tests, p.Since)
	}
	if want := "testimpact: e2e: the rest, 2 of 2 tests, run plainly beside the recording (testimpact run -rest), taken for 140 s; 0 of the 1 shards record\n"; !strings.Contains(stdout.String(), want) {
		t.Errorf("plan -rest printed\n%s\nwant the line %q", stdout.String(), want)
	}
	// Without -shards the plan still says what the rest is, in one shard.
	_, file = r.plan(append([]string{"-map", r.writeMap("map", m)}, restFlagsOf[:5]...)...)
	if p := recordingOf(t, file); p.Shards != nil || len(p.Rest.Shards) != 1 || p.Rest.Shards[0].count() != 2 {
		t.Errorf("plan -rest without -shards: shards %v, rest %+v; want no shard numbers and the rest in one", p.Shards, p.Rest)
	}
	// The gate's plan, and that of any other recording, says nothing of it.
	for _, other := range [][]string{nil, {"-every"}, {"-full-after", "20h", "-full-landings", "10"}} {
		_, file := r.plan(append([]string{"-map", r.writeMap("map", m)}, other...)...)
		if strings.Contains(string(mustRead(t, file)), `"rest"`) {
			t.Errorf("plan %q writes a rest", other)
		}
	}
}

func must(data []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return data
}

// Every test is recorded again now and then, and the plan says why: by the
// time and by the landings since every test was last recorded, where neither
// can be told, and where the recorder records otherwise than it did. The
// plan then keeps what the rules picked, as plan -every does, and has an
// empty rest.
func TestPlanRestAsksForARecordingOfEveryTestInTime(t *testing.T) {
	t.Parallel()
	landed := func(c *clone, n int) {
		c.history = []string{firstCommit}
		for i := range n {
			c.history = append(c.history, landingCommit(i))
		}
		c.commits = append([]string{c.history[n]}, c.commits...)
	}
	for _, c := range []struct {
		name string
		set  func(c *clone, m *testimpact.Map)
		// full is why every test is recorded; "" where it is not.
		full string
	}{
		{name: "ten landings are not more than ten", set: func(c *clone, _ *testimpact.Map) { landed(c, 10) }},
		{name: "eleven are", set: func(c *clone, _ *testimpact.Map) { landed(c, 11) }, full: "every test was last recorded together 11 landings ago (at " + firstCommit + "): more than 10"},
		{name: "a day has passed", set: func(_ *clone, m *testimpact.Map) { m.FullAt = theDay.Add(-24 * time.Hour).Format(time.RFC3339) }, full: "every test was last recorded together 24h0m0s ago"},
		{name: "nineteen hours have", set: func(_ *clone, m *testimpact.Map) { m.FullAt = theDay.Add(-19 * time.Hour).Format(time.RFC3339) }},
		{name: "the map does not say when", set: func(_ *clone, m *testimpact.Map) { m.FullAt = "" }, full: "does not say when"},
		{name: "nor at which commit", set: func(_ *clone, m *testimpact.Map) { m.FullCommit = "" }, full: "the map does not say when every test was last recorded together"},
		{name: "the coverage records more now", set: func(_ *clone, m *testimpact.Map) { m.CoverVersion = testimpact.CoverVersion - 1 }, full: fmt.Sprintf("the map holds tests recorded at coverage version %d, and this version records at %d", testimpact.CoverVersion-1, testimpact.CoverVersion)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r, m := twoTests(t)
			m.CoverVersion = testimpact.CoverVersion
			c.set(r, m)
			_, file := r.plan(append([]string{"-map", r.writeMap("map", m)}, restFlagsOf...)...)
			p := recordingOf(t, file)
			if c.full == "" {
				if p.Mode != testimpact.ModePicked || p.Rest.Tests != 1 {
					t.Errorf("plan -rest = %s %q with %d tests of the rest, want the one pick, and the other test plainly", p.Mode, p.Full, p.Rest.Tests)
				}
				return
			}
			if p.Mode != testimpact.ModeFull || len(p.Full) != 1 || !strings.Contains(p.Full[0], c.full) {
				t.Errorf("plan -rest = %s %q, want every test, for %q", p.Mode, p.Full, c.full)
			}
			if p.Rest == nil || p.Rest.Tests != 0 || p.Rest.Recorded != len(p.Shards) || len(p.Rest.Shards) != len(p.Shards) || len(p.Shards) == 0 {
				t.Errorf("the rest of a recording of every test = %+v in the shards %v, want none, and every shard one that records", p.Rest, p.Shards)
			}
			if p.Instead == nil || !slices.Equal(p.Instead.Picks, []string{"e2e/a TestF"}) || p.Reasons["e2e/a TestF"] == "" || p.Since != firstCommit {
				t.Errorf("the recording takes the place of %+v, reasons %q, since %q; want what the rules picked kept", p.Instead, p.Reasons, p.Since)
			}
		})
	}
	// A commit the clone cannot count from, and a plan that is of every test
	// for a reason of its own: the first says so, the second keeps its own.
	r, m := twoTests(t)
	m.CoverVersion, m.FullCommit = testimpact.CoverVersion, sideCommit
	r.uncounted = true
	_, file := r.plan(append([]string{"-map", r.writeMap("map", m)}, restFlagsOf...)...)
	if p := recordingOf(t, file); p.Mode != testimpact.ModeFull || !strings.Contains(p.Full[0], "the landings since cannot be counted") {
		t.Errorf("landings git does not count: %s %q, want every test recorded", p.Mode, p.Full)
	}
	r, _ = twoTests(t)
	_, file = r.plan(append([]string{"-map", filepath.Join(t.TempDir(), "none")}, restFlagsOf...)...)
	if p := recordingOf(t, file); p.Mode != testimpact.ModeFull || p.Rest == nil || p.Rest.Tests != 0 || p.Since != "" || len(p.Shards) != 1 {
		t.Errorf("without a map: %s, rest %+v, since %q, shards %v; want every test recorded, and no rest", p.Mode, p.Rest, p.Since, p.Shards)
	}
	// A map of an older layout is not carried any further either.
	if why := recordedOtherwise(&testimpact.Map{CoverVersion: testimpact.CoverVersion, Format: testimpact.Format - 1}); !strings.Contains(why, fmt.Sprintf("the map is of format %d, and this version writes format %d", testimpact.Format-1, testimpact.Format)) {
		t.Errorf("a map of an older format: %q, want it named as the reason", why)
	}
	if why := recordedOtherwise(&testimpact.Map{CoverVersion: testimpact.CoverVersion, Format: testimpact.Format}); why != "" {
		t.Errorf("a map as this version writes it: %q, want no reason", why)
	}
	// The bound of landings holds for any recording that carries tests.
	r, m = twoTests(t)
	landed(r, 3)
	_, file = r.plan("-map", r.writeMap("map", m), "-full-landings", "2")
	if p := recordingOf(t, file); p.Mode != testimpact.ModeFull || p.Rest != nil || !strings.Contains(p.Full[0], "3 landings ago") {
		t.Errorf("plan -full-landings 2 after three landings: %s %q, want every test, and no rest", p.Mode, p.Full)
	}
}

// plan -rest -instead=false asks the rules nothing where every test is
// recorded anyway: no changed file is read, and the plan is the same but for
// what the rules would have picked. A plan that is not of every test stays as
// it is.
func TestAPlanOfEveryTestNeedNotAskTheRules(t *testing.T) {
	t.Parallel()
	due := []string{"-rest", "-full-after", "30m", "-full-landings", "10", "-shards", "12"}
	planned := func(broken string, args ...string) (*recordingPlan, error) {
		t.Helper()
		r, m := twoTests(t)
		m.CoverVersion, r.brokenFile = testimpact.CoverVersion, broken
		file := filepath.Join(t.TempDir(), "plan.json")
		if err := r.do(io.Discard, append([]string{"plan", "-root", r.root, "-map", r.writeMap("map", m), "-out", file}, args...)...); err != nil {
			return nil, err
		}
		return recordingOf(t, file), nil
	}
	whole := func(broken string, args ...string) *recordingPlan {
		t.Helper()
		p, err := planned(broken, args...)
		if err != nil {
			t.Fatalf("plan %q: %v", args, err)
		}
		return p
	}
	asked := whole("", due...)
	if asked.Mode != testimpact.ModeFull || asked.Instead == nil || !slices.Equal(asked.Instead.Picks, []string{"e2e/a TestF"}) {
		t.Fatalf("a recording that is due is %s in place of %+v, want every test in place of TestF", asked.Mode, asked.Instead)
	}
	// Git hands over no text of the changed file: who asks the rules fails.
	const changed = "libs/p/p.go"
	if _, err := planned(changed, due...); err == nil {
		t.Error("a plan that asks the rules is made without the changed file, want git's failure")
	}
	unasked := whole(changed, append(slices.Clone(due), "-instead=false")...)
	if unasked.Instead != nil || unasked.Reasons != nil {
		t.Errorf("with -instead=false the plan says %+v for %q, want nothing of what the rules would have picked", unasked.Instead, unasked.Reasons)
	}
	asked.Instead, asked.Reasons = nil, nil
	if got, want := string(must(json.Marshal(unasked))), string(must(json.Marshal(asked))); got != want {
		t.Errorf("with -instead=false the plan is\n%s\nwant the one without it, but for what the rules would have picked:\n%s", got, want)
	}
	picked, still := whole("", restFlagsOf...), whole("", append(slices.Clone(restFlagsOf), "-instead=false")...)
	if got, want := string(must(json.Marshal(still))), string(must(json.Marshal(picked))); got != want || still.Mode != testimpact.ModePicked {
		t.Errorf("where not every test is due, -instead=false plans\n%s\nwant what the rules pick:\n%s", got, want)
	}
}

// A landing that changes the gate's workflow asks for no recording of every
// test where the config says that the gate alone reads it: every test runs,
// recorded or plainly. Without the mark it does, and so does any plan that
// leaves no rest: the gate's own, and that of a recording beside which nothing
// runs.
func TestPlanRestRecordsNoTestForWhatTheGateAloneReads(t *testing.T) {
	t.Parallel()
	const workflow = ".github/workflows/ci.yml"
	config := func(mark string) string {
		file := filepath.Join(t.TempDir(), "gate.testimpact.yaml")
		text := string(mustRead(t, fixtureConfigFile(t))) + "fullRun:\n  - {path: " + workflow + ", why: \"it runs the tests\"" + mark + "}\n"
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatalf("write the config: %v", err)
		}
		return file
	}
	for _, c := range []struct {
		name, mark string
		args       []string
		full       bool
	}{
		{"marked", ", gateOnly: true", restFlagsOf, false},
		{"marked, and every test is due", ", gateOnly: true", []string{"-rest", "-full-after", "30m", "-full-landings", "10", "-shards", "12"}, true},
		{"not marked", "", restFlagsOf, true},
		{"marked, and no rest runs", ", gateOnly: true", nil, true},
		{"marked, for the gate", ", gateOnly: true", []string{"-base", firstCommit}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r, m := twoTests(t)
			m.CoverVersion = testimpact.CoverVersion
			r.config = config(c.mark)
			r.changed += "M\x00" + workflow + "\x00"
			_, file := r.plan(append([]string{"-map", r.writeMap("map", m)}, c.args...)...)
			p := recordingOf(t, file)
			noted := slices.ContainsFunc(p.Notes, func(note string) bool {
				return strings.HasPrefix(note, workflow+" changed, which the gate alone reads")
			})
			if (p.Mode == testimpact.ModeFull) != c.full || noted != (c.mark != "" && slices.Contains(c.args, "-rest")) {
				t.Errorf("the plan = %s for %q, notes %q; want every test: %v", p.Mode, p.Full, p.Notes, c.full)
			}
			if !c.full && (!slices.Equal(names(p.Picks), []string{"TestF"}) || p.Rest.Tests != 1) {
				t.Errorf("the plan records %q and leaves %d tests, want TestF, which the changed code reaches, and one", names(p.Picks), p.Rest.Tests)
			}
			// A recording of every test is held against what the rules pick, as
			// without the mark. (With it a test that opened the file is a pick
			// too.)
			if c.full && (p.Instead == nil || !slices.Equal(p.Instead.Picks, []string{"e2e/a TestF"})) {
				t.Errorf("a plan of every test for %q takes the place of %+v, want TestF", p.Full, p.Instead)
			}
			if c.name == "marked, and every test is due" && !strings.Contains(p.Full[0], "every test was last recorded together") {
				t.Errorf("a recording that is due for its age says %q", p.Full)
			}
		})
	}
}

// The flags that cannot go together, and a rest without a bound.
func TestPlanRestRefusesWhatItCannotAnswer(t *testing.T) {
	t.Parallel()
	r, m := twoTests(t)
	file := r.writeMap("map", m)
	for _, c := range []struct {
		args  []string
		words string
	}{
		{[]string{"-rest"}, "-full-after and -full-landings"},
		{[]string{"-rest", "-full-after", "20h"}, "-full-after and -full-landings"},
		{[]string{"-rest", "-full-landings", "10"}, "-full-after and -full-landings"},
		{append(slices.Clone(restFlagsOf), "-every"), "-rest and -every"},
		{append(slices.Clone(restFlagsOf), "-base", "trunk"), "-rest and -base"},
		{append(slices.Clone(restFlagsOf), "-variant", "proxy"), "-rest and -variant"},
		{append(slices.Clone(restFlagsOf), "-tests", "tests.json"), "-rest and -tests"},
		{[]string{"-full-landings", "-1"}, "-full-landings takes a number"},
		{[]string{"-instead=false"}, "-instead=false with -rest alone"},
	} {
		err := r.do(io.Discard, append([]string{"plan", "-root", r.root, "-map", file}, c.args...)...)
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.words) {
			t.Errorf("plan %q: %v, want %s for %q", c.args, err, entry.CodeUsage, c.words)
		}
	}
}

// The shards after those that record write a map of no test, and nothing is
// listed or built for them; those that record deal the picks over themselves
// alone. Another number of shards is refused: its shards would record what
// no other leaves out.
func TestRecordOfAShardOfTheRestAloneRecordsNothing(t *testing.T) {
	t.Parallel()
	r, m := twoTests(t)
	m.CoverVersion = testimpact.CoverVersion
	_, plan := r.plan(append([]string{"-map", r.writeMap("map", m)}, restFlagsOf...)...)
	out := filepath.Join(t.TempDir(), "shard.json.gz")
	r.calls = nil
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-plan", plan, "-shard", "1/2", "-out", out); err != nil {
		t.Fatalf("record -shard 1/2: %v", err)
	}
	if !slices.Equal(r.calls, []string{"git rev-parse HEAD"}) || !strings.Contains(stdout.String(), "shard 1/2 records no test: it only runs its part of the rest") {
		t.Errorf("record of a shard of the rest started %q and printed %q, want only the commit asked for", r.calls, stdout.String())
	}
	if m, problem := readMap(out); m == nil || m.Commit != firstCommit || m.Module != "e2e" || len(m.Tests) != 0 || m.CoverVersion != testimpact.CoverVersion || m.Shard != "1/2" {
		t.Errorf("the shard's map = %+v (%s), want one of e2e at HEAD without a test, of the shard 1/2", m, problem)
	}
	for _, shard := range []string{"0/1", "0/3", "2/3"} {
		if err := r.do(io.Discard, "record", "-root", r.root, "-plan", plan, "-shard", shard, "-out", out); !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), "the plan deals the run over 2 shards") {
			t.Errorf("record -shard %s of a plan of two: %v, want %s", shard, err, entry.CodeUsage)
		}
	}
	// Packages that are named, as for a variant's pass, are of no shard: they
	// are built whatever the plan's shards are.
	r.calls = nil
	if err := r.do(io.Discard, "record", "-root", r.root, "-plan", plan, "-packages", "e2e/a", "-out", out); err != nil || !slices.ContainsFunc(r.calls, func(call string) bool { return strings.HasPrefix(call, "go test -c ") }) {
		t.Errorf("record -packages of a plan of two shards: %v after %q, want the package built", err, r.calls)
	}
}

// The picks are dealt over the shards that record, not over all of the plan's:
// the first of two shards, the only one that records, records both.
func TestTheShardsThatRecordDealThePicksOverThemselves(t *testing.T) {
	t.Parallel()
	binary := map[string]testRun{}
	for _, name := range []string{"TestA", "TestB", "TestLeft"} {
		binary[name] = testRun{profile: profileOf("A"), prints: "PASS\n"}
	}
	r := onePackage(t, binary, []string{"TestA", "TestB", "TestLeft"}, nil)
	plan := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(plan, must(json.Marshal(recordingPlan{
		Plan: testimpact.Plan{Module: "e2e", Mode: testimpact.ModePicked, Shards: []int{0, 1}, Picks: []testimpact.Pick{{Package: "e2e/host", Name: "TestA", Millis: 500}, {Package: "e2e/host", Name: "TestB", Millis: 400}}},
		Rest: &restPlan{Recorded: 1, Tests: 1, Shards: []restShard{{}, {Tests: map[string][]string{"e2e/host": {"TestLeft"}}}}},
	})), 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	out := filepath.Join(t.TempDir(), "shard.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-shard", "0/2", "-out", out); err != nil {
		t.Fatalf("record -shard 0/2: %v\n%s", err, stdout.String())
	}
	if got, want := slices.Sorted(maps.Keys(recordedBy(t, out))), []string{"TestA", "TestB"}; !slices.Equal(got, want) {
		t.Errorf("the one shard that records recorded %q, want %q: no other shard does", got, want)
	}
}

// matrix weighs a shard by what it records and what it runs plainly, and a
// module that records nothing is no carried one where its tests run.
func TestMatrixPacksThePlainRunsWithTheRecording(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(p recordingPlan) {
		t.Helper()
		file := filepath.Join(dir, testimpact.Slug(p.Module), "plan.json")
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatalf("write the plan: %v", err)
		}
		if err := os.WriteFile(file, must(json.Marshal(p)), 0o600); err != nil {
			t.Fatalf("write the plan: %v", err)
		}
	}
	rest := func(recorded int, millis ...int64) *restPlan {
		r := &restPlan{Recorded: recorded}
		for i, m := range millis {
			r.Shards = append(r.Shards, restShard{Millis: m, Tests: map[string][]string{"p": {fmt.Sprintf("Test%d", i)}}})
			r.Tests, r.Millis = r.Tests+1, r.Millis+m
		}
		return r
	}
	write(recordingPlan{Plan: testimpact.Plan{Module: "both", Mode: testimpact.ModePicked, Tests: 3, PickedMillis: 100_000, Shards: []int{0, 1}, ShardLoads: []testimpact.ShardLoad{{Tests: 1, Millis: 100_000}, {}}}, Rest: rest(1, 150_000, 200_000)})
	write(recordingPlan{Plan: testimpact.Plan{Module: "plain", Mode: testimpact.ModeEmpty, Tests: 1, Shards: []int{0}, ShardLoads: []testimpact.ShardLoad{{}}}, Rest: rest(0, 30_000)})
	write(recordingPlan{Plan: testimpact.Plan{Module: "old", Mode: testimpact.ModeEmpty, Tests: 1}})
	out := filepath.Join(t.TempDir(), "out")
	var stdout bytes.Buffer
	if err := run(t.Context(), []string{"matrix", "-dir", dir, "-jobs", "2", "-out", out}, func(string) string { return "" }, nil, &stdout, io.Discard); err != nil {
		t.Fatalf("matrix: %v", err)
	}
	// 250 s in the first job, and 200 and 30 s in the second.
	want := `shards=[{"job":0,"items":"both:both:0:2","slug":""},{"job":1,"items":"both:both:1:2 plain:plain:0:1","slug":""}]` + "\n" +
		`modules=[{"module":"both","slug":"both"},{"module":"plain","slug":"plain"}]` + "\n" + `carried=[{"module":"old","slug":"old"}]` + "\njobs=2\n"
	if got := string(mustRead(t, out)); got != want {
		t.Errorf("matrix wrote\n%s\nwant\n%s", got, want)
	}
	for _, line := range []string{
		"testimpact: both: picked, 2 shards, 100 s of tests as recorded, 350 s of plain runs\n",
		"testimpact: old: empty, 0 shards, 0 s of tests as recorded\n",
		"testimpact: job 0: 250 s of tests as recorded, 2 tests: both:both:0:2\n",
	} {
		if !strings.Contains(stdout.String(), line) {
			t.Errorf("matrix printed\n%s\nwant the line %q", stdout.String(), line)
		}
	}
}

// restRunOf is a run after a merge over twoTests: TestF is recorded, TestG
// runs plainly.
type restRunOf struct {
	*clone
	before         *testimpact.Map
	previous, plan string
	// shards are the shards' maps.
	shards []string
}

func newRestRun(t *testing.T, change ...func(c *clone, m *testimpact.Map)) *restRunOf {
	t.Helper()
	c, m := twoTests(t)
	m.CoverVersion = testimpact.CoverVersion
	// The recording is of the second commit, one landing after the map's.
	c.commits = append([]string{secondCommit}, c.commits...)
	c.history = []string{firstCommit, secondCommit}
	c.ancestors = append(c.ancestors, firstCommit+" "+secondCommit, secondCommit+" trunk")
	for _, set := range change {
		set(c, m)
	}
	r := &restRunOf{clone: c, before: m, previous: c.writeMap("before", m)}
	_, r.plan = c.plan(append([]string{"-map", r.previous}, restFlagsOf...)...)
	recorded := testimpact.Build(secondCommit, "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true, Millis: 7}, Funcs: []string{"libs/p/p.go#F", "libs/p/p.go#New"}},
	}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}})
	recorded.CoverVersion = testimpact.CoverVersion
	none := testimpact.Build(secondCommit, "e2e", nil, nil, nil)
	none.CoverVersion = testimpact.CoverVersion
	r.shards = []string{c.writeMap("0.json.gz", recorded), c.writeMap("1.json.gz", none)}
	return r
}

// results writes what run -rest wrote of a shard and returns the file.
func (r *restRunOf) results(shard, variant string, tests ...ranTest) string {
	r.t.Helper()
	file := filepath.Join(r.t.TempDir(), "ran.json.gz")
	f := &ranFile{Ran: ranFormat, Commit: secondCommit, Module: "e2e", Variant: variant, Shard: shard, Tests: tests}
	if err := f.write(file); err != nil {
		r.t.Fatalf("write the results: %v", err)
	}
	return file
}

// merge folds the shards and the files given, and returns the map, what
// -recorded says and what was printed.
func (r *restRunOf) merge(files ...string) (*testimpact.Map, recordedTests, string, error) {
	r.t.Helper()
	dir := r.t.TempDir()
	out, recorded := filepath.Join(dir, "map.json.gz"), filepath.Join(dir, "recorded.json")
	var stdout bytes.Buffer
	err := r.do(&stdout, append([]string{"merge", "-root", r.root, "-previous", r.previous, "-plan", r.plan, "-recorded", recorded, "-out", out}, files...)...)
	if err != nil {
		if _, stat := os.Stat(out); stat == nil {
			r.t.Errorf("merge failed (%v) and wrote a map all the same", err)
		}
		return nil, recordedTests{}, stdout.String(), err
	}
	m, problem := readMap(out)
	if m == nil {
		r.t.Fatalf("read the map: %s", problem)
	}
	var done recordedTests
	if err := json.Unmarshal(mustRead(r.t, recorded), &done); err != nil {
		r.t.Fatalf("read the recorded tests: %v", err)
	}
	return m, done, stdout.String(), nil
}

// recordOf is a map's record of a test.
func recordOf(t *testing.T, m *testimpact.Map, name string) testimpact.Test {
	t.Helper()
	for _, test := range m.Tests {
		if test.Name == name {
			return test
		}
	}
	t.Fatalf("the map holds no %s", name)
	return testimpact.Test{}
}

const testG = "e2e/a TestG"

// How each end of a plain run is folded into the map: the test keeps its
// record, one that failed or skipped itself is picked by every later plan,
// and the map says that every test ran at its commit only where each did.
func TestMergeFoldsThePlainRunsIntoTheMap(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		// ends are the results of TestG; nil for a shard whose file is lost.
		ends           []ranTest
		passed, skips  bool
		failed         bool
		unjudged, pick string
	}{
		{name: "passed", ends: []ranTest{{ID: testG, Ended: ranPassed, Millis: 3000}}, passed: true},
		{name: "failed", ends: []ranTest{{ID: testG, Ended: ranFailed, Millis: 3000, Skip: []string{"TestF"}}}, failed: true, pick: "it failed when it last ran, after its recording"},
		{name: "skipped itself", ends: []ranTest{{ID: testG, Ended: ranSkipped}}, passed: true, skips: true, pick: "it skipped itself when it last ran, after its recording: what it executes now is not known"},
		{name: "no result", ends: []ranTest{{ID: testG, Ended: ranNone, Why: "the run was stopped before it ran"}}, passed: true, unjudged: "the run was stopped before it ran"},
		{name: "go test ran none", ends: []ranTest{{ID: testG, Ended: ranAbsent, Why: "go test ended its package well and ran no such test"}}, passed: true, unjudged: "go test ended its package well and ran no such test"},
		{name: "a job that died", passed: true, unjudged: "no result of shard 1 of 2 is there: its job died, never started or did not run testimpact run -rest"},
		{name: "a file that says nothing of it", ends: []ranTest{}, passed: true, unjudged: "no result of shard 1 of 2 is there: its job died, never started or did not run testimpact run -rest"},
		{name: "of two results the worse counts", ends: []ranTest{{ID: testG, Ended: ranFailed}, {ID: testG, Ended: ranPassed}}, failed: true, pick: "it failed when it last ran, after its recording"},
		{name: "a run that was stopped is worse than one that passed", ends: []ranTest{{ID: testG, Ended: ranPassed}, {ID: testG, Ended: ranNone, Why: "the run was stopped before it ran"}}, passed: true, unjudged: "the run was stopped before it ran"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRestRun(t)
			files := append(slices.Clone(r.shards), r.results("0/2", ""))
			for _, end := range c.ends {
				files = append(files, r.results("1/2", "", end))
			}
			if c.ends != nil && len(c.ends) == 0 {
				files = append(files, r.results("1/2", ""))
			}
			m, done, printed, err := r.merge(files...)
			if err != nil {
				t.Fatalf("merge: %v", err)
			}
			g := recordOf(t, m, "TestG")
			if g.Passed != c.passed || g.Skipped != c.skips || g.Plain != (c.pick != "") {
				t.Errorf("the map holds TestG as passed %v, skipped %v, by a plain run %v; want %v, %v, %v", g.Passed, g.Skipped, g.Plain, c.passed, c.skips, c.pick != "")
			}
			if took := g.PlainMillis; (took == 3000) != (len(c.ends) == 1 && c.ends[0].Millis == 3000) {
				t.Errorf("TestG's plain run took %d ms by the map", took)
			}
			if len(g.Executed) != 1 || m.Funcs[g.Executed[0]] != "libs/p/p.go#G" || g.Millis != 500_000 {
				t.Errorf("the record of TestG is not the one of before: %+v", g)
			}
			// The records are of before; only the tests' ends are of now.
			if m.Commit != secondCommit || m.FullCommit != firstCommit {
				t.Errorf("the map is of %s, every test recorded at %s", short(m.Commit), short(m.FullCommit))
			}
			ran := secondCommit
			if c.unjudged != "" {
				ran = firstCommit
			}
			if m.RanCommit != ran {
				t.Errorf("every test last ran at %s by the map, want %s", short(m.RanCommit), short(ran))
			}
			// What backstop reads.
			if done.Rest == nil || !slices.Equal(done.Recorded, []string{"e2e/a TestF"}) || slices.Contains(done.Failed, testG) != c.failed || (len(done.Rest.Failed) > 0) != c.failed {
				t.Errorf("the recording says %+v, rest %+v; want TestG failed: %v", done, done.Rest, c.failed)
			}
			if got := done.Rest.Unjudged[c.unjudged]; c.unjudged != "" && !slices.Equal(got, []string{testG}) {
				t.Errorf("not judged: %v, want TestG for %q", done.Rest.Unjudged, c.unjudged)
			}
			if done.Rest.whole() != (c.unjudged == "") || slices.Contains(done.Rest.Ran, testG) != (c.unjudged == "") {
				t.Errorf("whole = %v, ran %v; want whole: %v", done.Rest.whole(), done.Rest.Ran, c.unjudged == "")
			}
			if says := strings.Contains(printed, "not every test ran"); says != (c.unjudged != "") {
				t.Errorf("merge printed\n%s", printed)
			}
			// The next landing changes nothing TestG executes.
			r.changed = ""
			_, next := r.clone.plan(append([]string{"-map", r.writeMap("next", m)}, restFlagsOf...)...)
			p := recordingOf(t, next)
			reason := ""
			for _, pick := range p.Picks {
				if pick.Name == "TestG" {
					reason = pick.Reason
				}
			}
			if reason != c.pick || p.Since != ran {
				t.Errorf("the next plan picks TestG for %q, since %s; want %q, since %s", reason, short(p.Since), c.pick, short(ran))
			}
			// The gate's plan picks it for the same.
			gate, _ := r.clone.plan("-map", r.writeMap("next", m))
			if picked := slices.Contains(names(gate.Picks), "TestG"); picked != (c.pick != "") {
				t.Errorf("the gate's plan picks TestG: %v, want %v", picked, c.pick != "")
			}
		})
	}
}

// A package whose TestMain runs no test has tests whose records name no
// function: the plain run says the same of them, and none is a missing result.
// Where one test of the package executed something when it was recorded, the
// TestMain does run them, and those without a result did not run this time, the
// one whose own record names nothing too. (A test that the map holds as skipped
// or failed is a pick, never of the rest.)
func TestATestThatItsTestMainNeverRunsIsNoMissingResult(t *testing.T) {
	t.Parallel()
	const one, two, why = "e2e/idle TestOne", "e2e/idle TestTwo", "go test ended its package well and ran no such test"
	for _, c := range []struct {
		name string
		// executed says that the record of TestOne names a function.
		executed bool
		ran      string
	}{
		{"no test of the package ever ran", false, secondCommit},
		{"one of them did", true, firstCommit},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRestRun(t, func(w *clone, m *testimpact.Map) {
				w.write("e2e/idle/idle_test.go", "package idle\n\nimport \"testing\"\n\nfunc TestOne(t *testing.T) {}\n\nfunc TestTwo(t *testing.T) {}\n")
				for _, name := range []string{"TestOne", "TestTwo"} {
					test := testimpact.Test{Package: "e2e/idle", Name: name, Passed: true, Millis: 10}
					if name == "TestOne" && c.executed {
						test.Executed = []int{slices.Index(m.Funcs, "libs/p/p.go#G")}
					}
					m.Tests = append(m.Tests, test)
				}
			})
			if p := recordingOf(t, r.plan); p.Rest.Tests != 3 || len(p.Rest.Shards) != 2 || p.Rest.Shards[1].count() != 3 {
				t.Fatalf("the plan picks %q and leaves %+v; want TestG and the tests of e2e/idle left, in the second shard", names(p.Picks), p.Rest)
			}
			absent := func(id string) ranTest { return ranTest{ID: id, Ended: ranAbsent, Why: why} }
			m, done, _, err := r.merge(append(slices.Clone(r.shards), r.results("0/2", ""), r.results("1/2", "", ranTest{ID: testG, Ended: ranPassed}, absent(one), absent(two)))...)
			if err != nil {
				t.Fatalf("merge: %v", err)
			}
			ran, missing := []string{testG}, []string{one, two}
			if !c.executed {
				ran, missing = append(ran, missing...), nil
			}
			if !slices.Equal(done.Rest.Ran, ran) || !slices.Equal(done.Rest.Unjudged[why], missing) || m.RanCommit != c.ran {
				t.Errorf("ran %q, not judged %v, every test at %s; want %q and %q, at %s", done.Rest.Ran, done.Rest.Unjudged, short(m.RanCommit), ran, missing, short(c.ran))
			}
		})
	}
}

// A run whose rest is not run, or whose files are of another run, must not
// make a map: the map before stays the newest.
func TestMergeRefusesARestThatWasNotRun(t *testing.T) {
	t.Parallel()
	r := newRestRun(t)
	passed := ranTest{ID: testG, Ended: ranPassed}
	other := func(change func(f *ranFile)) string {
		f := &ranFile{Ran: ranFormat, Commit: secondCommit, Module: "e2e", Shard: "1/2", Tests: []ranTest{passed}}
		change(f)
		file := filepath.Join(t.TempDir(), "ran.json.gz")
		if err := f.write(file); err != nil {
			t.Fatalf("write the results: %v", err)
		}
		return file
	}
	for _, c := range []struct {
		name, file, words string
	}{
		{"no file", "", "the plan leaves 1 tests to run plainly, and no file holds a result of them"},
		{"another commit", other(func(f *ranFile) { f.Commit = firstCommit }), "one run has one commit and one module"},
		{"another module", other(func(f *ranFile) { f.Module = "libs/other" }), "one run has one commit and one module"},
		{"another layout", other(func(f *ranFile) { f.Ran = ranFormat + 1 }), "this version reads format"},
	} {
		files := slices.Clone(r.shards)
		if c.file != "" {
			files = append(files, c.file)
		}
		if _, _, _, err := r.merge(files...); err == nil || !strings.Contains(err.Error(), c.words) {
			t.Errorf("%s: %v, want a refusal with %q", c.name, err, c.words)
		}
	}
	// Results for a plan that leaves none, and without a plan.
	_, r.plan = r.clone.plan("-map", r.previous)
	if _, _, _, err := r.merge(append(slices.Clone(r.shards), r.results("1/2", "", passed))...); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("results beside a plan made without -rest: %v, want %s", err, entry.CodeUsage)
	}
	if err := r.do(io.Discard, "merge", "-root", r.root, "-out", filepath.Join(t.TempDir(), "map"), r.shards[0], r.results("1/2", "", passed)); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("results without a plan: %v, want %s", err, entry.CodeUsage)
	}
	if err := r.do(io.Discard, "merge", "-root", r.root, "-out", filepath.Join(t.TempDir(), "map"), r.results("1/2", "", passed)); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("results alone: %v, want %s", err, entry.CodeUsage)
	}
}

// A recording shard that is lost: its picks are not in the map and count as
// not run, a new test among them, which no map before holds. A new test in
// no binary of the run is no lost one.
func TestALostShardOfTheRecordingLeavesTheRunIncomplete(t *testing.T) {
	t.Parallel()
	passed := ranTest{ID: testG, Ended: ranPassed}
	r := newRestRun(t)
	m, done, printed, err := r.merge(r.shards[1], r.results("0/2", ""), r.results("1/2", "", passed))
	if err != nil || !slices.Equal(done.Rest.Lost, []string{"e2e/a TestF"}) || m.RanCommit != firstCommit || len(m.Tests) != 1 {
		t.Errorf("TestF's shard lost: %v, %+v, every test ran at %s", err, done.Rest, short(m.RanCommit))
	}
	if !strings.Contains(printed, "1 tests that were to be recorded were not (e2e/a TestF first)") {
		t.Errorf("merge printed\n%s", printed)
	}
	// Its shard's map is there and does not hold it: the shard was stopped.
	if m, done, _, err := r.merge(r.shards[1], r.shards[1], r.results("0/2", ""), r.results("1/2", "", passed)); err != nil || !slices.Equal(done.Rest.Lost, []string{"e2e/a TestF"}) || m.RanCommit != firstCommit {
		t.Errorf("TestF in no map: %v, lost %q; want it", err, done.Rest.Lost)
	}
	// TestNew came with the landing, in a file no binary of the run holds:
	// the second of the two shards that record has no test of it.
	r = newRestRun(t, func(c *clone, _ *testimpact.Map) {
		c.write("e2e/a/new_test.go", "package a\n\nimport \"testing\"\n\nfunc TestNew(t *testing.T) {}\n")
		c.changed += "A\x00e2e/a/new_test.go\x00"
	})
	if p := recordingOf(t, r.plan); !slices.Equal(names(p.Picks), []string{"TestF", "TestNew"}) || p.Rest.Recorded != 2 || len(p.Shards) != 3 {
		t.Fatalf("the plan picks %q in %d of %d shards, want TestF and TestNew in two of three", names(p.Picks), p.Rest.Recorded, len(p.Shards))
	}
	ran := []string{r.results("0/3", ""), r.results("1/3", ""), r.results("2/3", "", passed)}
	all := []string{r.shards[0], r.shards[1], r.shards[1]}
	if m, done, _, err := r.merge(append(slices.Clone(all), ran...)...); err != nil || len(done.Rest.Lost) != 0 || m.RanCommit != secondCommit {
		t.Errorf("a new test in no binary: %v, lost %q; want none lost", err, done.Rest.Lost)
	}
	if m, done, _, err := r.merge(append(slices.Clone(all[:2]), ran...)...); err != nil || !slices.Equal(done.Rest.Lost, []string{"e2e/a TestNew"}) || m.RanCommit != firstCommit {
		t.Errorf("a new test whose shard's map may be the lost one: %v, lost %q; want TestNew", err, done.Rest.Lost)
	}
	// A map of a variant's pass is there beside the two: it stands for no
	// shard of the plain pass.
	inVariant := testimpact.Build(secondCommit, "e2e", nil, nil, nil)
	inVariant.CoverVersion, inVariant.Variant = testimpact.CoverVersion, "proxy"
	if _, done, _, err := r.merge(append(append(slices.Clone(all[:2]), r.writeMap("variant", inVariant)), ran...)...); err != nil || !slices.Equal(done.Rest.Lost, []string{"e2e/a TestNew"}) {
		t.Errorf("the same beside a map of a variant's pass: %v, lost %q; want TestNew", err, done.Rest.Lost)
	}
}

// A recording of every test under plan -rest has no rest, and says that
// every test ran where no shard of it was lost.
func TestARecordingOfEveryTestHasAnEmptyRest(t *testing.T) {
	t.Parallel()
	r := newRestRun(t, func(_ *clone, m *testimpact.Map) {
		m.FullAt = theDay.Add(-48 * time.Hour).Format(time.RFC3339)
		m.RanCommit = firstCommit
	})
	p := recordingOf(t, r.plan)
	if p.Mode != testimpact.ModeFull || len(p.Shards) != 2 {
		t.Fatalf("the plan = %s in %d shards, want every test in two", p.Mode, len(p.Shards))
	}
	g := testimpact.Build(secondCommit, "e2e", nil, []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true}, Funcs: []string{"libs/p/p.go#G"}}}, nil)
	g.CoverVersion = testimpact.CoverVersion
	whole := []string{r.shards[0], r.writeMap("g", g)}
	// The files of an empty rest hold no test, and none need be there.
	for _, files := range [][]string{whole, append(slices.Clone(whole), r.results("0/2", ""), r.results("1/2", ""))} {
		m, done, _, err := r.merge(files...)
		if err != nil || m.FullCommit != secondCommit || m.RanCommit != secondCommit || !done.Rest.whole() {
			t.Errorf("a recording of every test: %v, recorded at %s, ran at %s, %+v", err, short(m.FullCommit), short(m.RanCommit), done.Rest)
		}
	}
	// With TestG's shard lost there is no map: the one before stays the newest.
	if _, _, _, err := r.merge(whole[0]); !fail.Has(err, codeRead) {
		t.Errorf("with TestG's shard lost: %v, want %s", err, codeRead)
	}
	// Its shard's map is there and does not hold it: not every test ran.
	m, done, _, err := r.merge(whole[0], r.shards[1])
	if err != nil || m.FullCommit != secondCommit || m.RanCommit != firstCommit || !slices.Equal(done.Rest.Lost, []string{testG}) {
		t.Errorf("with TestG in no shard: %v, ran at %s, lost %q; want since the run before", err, short(m.RanCommit), done.Rest.Lost)
	}
	// The next plan counts the landings from there.
	c := r.clone
	c.changed = ""
	_, next := c.plan(append([]string{"-map", c.writeMap("next", m)}, restFlagsOf...)...)
	if p := recordingOf(t, next); p.Since != firstCommit || !slices.Contains(names(p.Picks), "TestG") {
		t.Errorf("the plan after a lost test: since %s, picks %q; want since %s, and TestG", short(p.Since), names(p.Picks), short(firstCommit))
	}
}

// The passes of a run: a test fails that failed in one of them, one that only
// a variant's build holds passes there, and a pass without a result is a
// missing one, whatever the others say.
func TestThePassesOfThePlainRunsAreJoined(t *testing.T) {
	t.Parallel()
	const variant = "pgbouncer"
	withVariant := func(c *clone, m *testimpact.Map) {
		c.config = filepath.Join(c.t.TempDir(), "variant.yaml")
		text := string(mustRead(c.t, fixtureConfigFile(c.t)))
		if !strings.Contains(text, "variants:") {
			text += "\nvariants:\n  - name: " + variant + "\n    tags: [viaproxy]\n    env: [PROXY_URL]\n"
		}
		if err := os.WriteFile(c.config, []byte(text), 0o600); err != nil {
			c.t.Fatalf("write the config: %v", err)
		}
		m.Variants = []string{variant}
	}
	end := func(ended, why string) ranTest { return ranTest{ID: testG, Ended: ended, Why: why} }
	for _, c := range []struct {
		name              string
		plain, inVariant  ranTest
		noPlain           bool
		noVariant         bool
		ran, red, skipped bool
		why               string
	}{
		{name: "both passed", plain: end(ranPassed, ""), inVariant: end(ranPassed, ""), ran: true},
		{name: "failed in the variant", plain: end(ranPassed, ""), inVariant: end(ranFailed, ""), ran: true, red: true},
		{name: "failed plainly", plain: end(ranFailed, ""), inVariant: end(ranPassed, ""), ran: true, red: true},
		{name: "in the variant's build alone", plain: end(ranAbsent, "no such test"), inVariant: end(ranPassed, ""), ran: true},
		{name: "in neither", plain: end(ranAbsent, "no such test"), inVariant: end(ranAbsent, "nor here"), why: "no such test"},
		{name: "skipped itself in one", plain: end(ranPassed, ""), inVariant: end(ranSkipped, ""), ran: true},
		{name: "skipped itself in both", plain: end(ranSkipped, ""), inVariant: end(ranSkipped, ""), ran: true, skipped: true},
		{name: "the variant's run was stopped", plain: end(ranPassed, ""), inVariant: end(ranNone, "the run was stopped before it ran"), why: "in the pass of the variant pgbouncer: the run was stopped before it ran"},
		{name: "the plain run was stopped", plain: end(ranNone, "the run was stopped before it ran"), inVariant: end(ranPassed, ""), why: "the run was stopped before it ran"},
		{name: "the variant's job died", plain: end(ranPassed, ""), noVariant: true, ran: true, why: "the pass"},
		{name: "the plain job died", noPlain: true, inVariant: end(ranPassed, ""), why: "no result of shard 1 of 2 is there: its job died, never started or did not run testimpact run -rest"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRestRun(t, withVariant)
			files := append(slices.Clone(r.shards), r.results("0/2", ""))
			if !c.noPlain {
				files = append(files, r.results("1/2", "", c.plain))
			}
			if !c.noVariant {
				files = append(files, r.results("", variant, c.inVariant))
			}
			m, done, _, err := r.merge(files...)
			if err != nil {
				t.Fatalf("merge: %v", err)
			}
			if got := slices.Contains(done.Rest.Ran, testG); got != c.ran {
				t.Errorf("TestG ran: %v, want %v (%+v)", got, c.ran, done.Rest)
			}
			if how, red := done.Rest.Failed[testG]; red != c.red || red && (how.Variant == variant) != (c.inVariant.Ended == ranFailed) {
				t.Errorf("TestG failed: %v in the pass %q, want %v", red, how.Variant, c.red)
			}
			if got := slices.Contains(done.Rest.Skipped, testG); got != c.skipped {
				t.Errorf("TestG skipped itself: %v, want %v", got, c.skipped)
			}
			switch {
			case c.noVariant:
				if !slices.Equal(done.Rest.LostPasses, []string{variant}) || done.Rest.whole() || m.RanCommit != firstCommit {
					t.Errorf("a variant without a result: %+v, ran at %s; want its pass named as lost", done.Rest, short(m.RanCommit))
				}
			case c.why != "":
				if !slices.Equal(done.Rest.Unjudged[c.why], []string{testG}) || m.RanCommit != firstCommit {
					t.Errorf("not judged: %v, want TestG for %q", done.Rest.Unjudged, c.why)
				}
			case !done.Rest.whole() || m.RanCommit != secondCommit:
				t.Errorf("the run is not whole: %+v", done.Rest)
			}
		})
	}
}

// A variant's pass over the plan's shards of which one is lost: the shard is
// named, and the run is no whole one. Where the pass names its packages,
// nothing says that another was to run. One that was recorded and never ran
// plainly is no whole one either, though the plain pass has every result: its
// workflow lacks a line, or its job died between the two commands.
func TestALostShardOfAVariantsPassIsNamed(t *testing.T) {
	t.Parallel()
	const variant = "proxy"
	r := newRestRun(t, func(c *clone, _ *testimpact.Map) {
		c.config = filepath.Join(c.t.TempDir(), "variant.yaml")
		if err := os.WriteFile(c.config, append(mustRead(c.t, fixtureConfigFile(c.t)), "\nvariants:\n  - name: "+variant+"\n    tags: [viaproxy]\n"...), 0o600); err != nil {
			c.t.Fatalf("write the config: %v", err)
		}
	})
	passed := ranTest{ID: testG, Ended: ranPassed}
	plain := append(slices.Clone(r.shards), r.results("0/2", ""), r.results("1/2", "", passed))
	inVariant := testimpact.Build(secondCommit, "e2e", nil, nil, nil)
	inVariant.CoverVersion, inVariant.Variant = testimpact.CoverVersion, variant
	recorded := r.writeMap("variant", inVariant)
	for _, c := range []struct {
		name  string
		files []string
		lost  []string
	}{
		{"both shards", []string{r.results("0/2", variant), r.results("1/2", variant, passed)}, nil},
		{"the second lost", []string{r.results("0/2", variant)}, []string{variant + " (shard 1 of 2)"}},
		{"the first lost, which had nothing to run", []string{r.results("1/2", variant, passed)}, []string{variant + " (shard 0 of 2)"}},
		{"by packages", []string{r.results("", variant, passed)}, nil},
		{"none, and no map before holds the variant", nil, nil},
		{"recorded, and none of its plain runs is there", []string{recorded}, []string{variant + " (its plain runs)"}},
		{"recorded in both shards, and neither ran plainly", []string{recorded, recorded}, []string{variant + " (its plain runs)"}},
		{"recorded, and it ran plainly", []string{recorded, r.results("", variant, passed)}, nil},
	} {
		m, done, printed, err := r.merge(append(slices.Clone(plain), c.files...)...)
		if err != nil || !slices.Equal(done.Rest.LostPasses, c.lost) || (m.RanCommit == secondCommit) != (c.lost == nil) {
			t.Errorf("%s: %v, lost %q, every test ran at %s; want lost %q", c.name, err, done.Rest.LostPasses, short(m.RanCommit), c.lost)
		}
		if c.lost != nil && !strings.Contains(printed, "nothing is there of the pass of "+c.lost[0]) {
			t.Errorf("%s: merge printed\n%s", c.name, printed)
		}
	}
}

// Of two variants the pass of one is there: it says nothing of the other. Its
// results alone say that it ran plainly, and a map of it that it was to, where
// the plan leaves a test to run so.
func TestTheLostPassOfOneOfTwoVariantsIsNamed(t *testing.T) {
	t.Parallel()
	before := &testimpact.Map{Variants: []string{"one", "two"}}
	plain := &testimpact.Map{}
	for _, c := range []struct {
		name     string
		left     int
		shards   []*testimpact.Map
		ran      []*ranFile
		one, two []string
	}{
		{"neither", 3, []*testimpact.Map{plain}, []*ranFile{{Shard: "0/1"}}, []string{"one"}, []string{"two"}},
		{"a map of the first", 3, []*testimpact.Map{plain, {Variant: "one"}}, []*ranFile{{Shard: "0/1"}}, []string{"one (its plain runs)"}, []string{"two"}},
		{"a map of the first, and no test is left to run plainly", 0, []*testimpact.Map{plain, {Variant: "one"}}, nil, nil, []string{"two"}},
		{"results of the first", 3, []*testimpact.Map{plain}, []*ranFile{{Shard: "0/1"}, {Variant: "one", Shard: "0/1"}}, nil, []string{"two"}},
		{"a map of the first and results of the second", 3, []*testimpact.Map{plain, {Variant: "one"}}, []*ranFile{{Variant: "two"}}, []string{"one (its plain runs)"}, nil},
		{"both of each", 3, []*testimpact.Map{plain, {Variant: "one"}, {Variant: "two"}}, []*ranFile{{Variant: "two"}, {Variant: "one"}}, nil, nil},
	} {
		if one, two := lostOfPass("one", before, c.left, 1, c.shards, c.ran), lostOfPass("two", before, c.left, 1, c.shards, c.ran); !slices.Equal(one, c.one) || !slices.Equal(two, c.two) {
			t.Errorf("%s: lost %q and %q, want %q and %q", c.name, one, two, c.one, c.two)
		}
	}
}

// Two runs after merges, the first of which lost a job: the second counts
// the landings since the last run in which every test ran, and then the map
// says the second one's commit.
func TestTheLandingsCountSinceEveryTestLastRan(t *testing.T) {
	t.Parallel()
	r := newRestRun(t)
	passed := r.results("1/2", "", ranTest{ID: testG, Ended: ranPassed})
	m, _, _, err := r.merge(append(slices.Clone(r.shards), r.results("0/2", ""))...)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if m.RanCommit != firstCommit || allRanAt(&git{ctx: t.Context(), root: r.root, programs: r.clone}, m) != firstCommit {
		t.Errorf("after a lost job every test last ran at %s, want %s", short(m.RanCommit), short(firstCommit))
	}
	if m, _, _, err = r.merge(append(slices.Clone(r.shards), r.results("0/2", ""), passed)...); err != nil || m.RanCommit != secondCommit {
		t.Errorf("after a whole run: %v, every test last ran at %s, want %s", err, short(m.RanCommit), short(secondCommit))
	}
	g := &git{ctx: t.Context(), root: r.root, programs: r.clone}
	for _, c := range []struct {
		name string
		m    testimpact.Map
		want string
	}{
		{"every test ran at the map's own commit, long after they were recorded", testimpact.Map{Commit: secondCommit, FullCommit: firstCommit, RanCommit: secondCommit}, secondCommit},
		{"a recording of a part after it keeps where they ran", testimpact.Map{Commit: "trunk", FullCommit: firstCommit, RanCommit: secondCommit}, secondCommit},
		{"a commit that is none of the trunk's says nothing", testimpact.Map{Commit: secondCommit, FullCommit: firstCommit, RanCommit: sideCommit}, firstCommit},
		{"a map whose tests never ran plainly", testimpact.Map{Commit: secondCommit, FullCommit: firstCommit}, firstCommit},
		{"nor was carried on", testimpact.Map{Commit: secondCommit, FullCommit: secondCommit}, secondCommit},
	} {
		if got := allRanAt(g, &c.m); got != c.want {
			t.Errorf("%s: since %s, want %s", c.name, short(got), short(c.want))
		}
	}
}

// What the map before says of the plain runs is carried on: how long a test
// took that is recorded again, and, by a recording of a part whose plan has
// no rest, which commit every test last ran on.
func TestWhatThePlainRunsSaidIsCarriedOn(t *testing.T) {
	t.Parallel()
	r := newRestRun(t, func(_ *clone, m *testimpact.Map) {
		m.Tests[0].PlainMillis, m.Tests[1].PlainMillis, m.RanCommit = 9000, 8000, firstCommit
	})
	m, _, _, err := r.merge(append(slices.Clone(r.shards), r.results("0/2", ""), r.results("1/2", "", ranTest{ID: testG, Ended: ranSkipped, Millis: 5}))...)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if f, g := recordOf(t, m, "TestF"), recordOf(t, m, "TestG"); f.PlainMillis != 9000 || g.PlainMillis != 8000 {
		t.Errorf("the plain runs of TestF and TestG took %d and %d ms by the map, want 9000 and 8000: one was recorded, and the other skipped itself", f.PlainMillis, g.PlainMillis)
	}
	// A recording of every test (plan -every) starts afresh: every test ran
	// at its commit.
	_, r.plan = r.clone.plan("-map", r.previous, "-every", "-shards", "2")
	g := testimpact.Build(secondCommit, "e2e", nil, []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true}, Funcs: []string{"libs/p/p.go#G"}}}, nil)
	g.CoverVersion = testimpact.CoverVersion
	if m, _, _, err := r.merge(r.shards[0], r.writeMap("g", g)); err != nil || m.RanCommit != "" || allRanAt(&git{ctx: t.Context(), root: r.root, programs: r.clone}, m) != secondCommit {
		t.Errorf("a recording of every test: %v, every test last ran at %q, want the recording's commit", err, m.RanCommit)
	}
	r.before.FullCommit = secondCommit
	r.previous = r.writeMap("before", r.before)
	_, r.plan = r.clone.plan("-map", r.previous)
	if m, _, _, err := r.merge(r.shards[0]); err != nil || m.RanCommit != firstCommit {
		t.Errorf("a recording of a part without a rest: %v, every test last ran at %s, want still %s", err, short(m.RanCommit), short(firstCommit))
	}
}

// A file that is no map and no result of a plain run is refused as before,
// and a shard's map is never taken for one.
func TestMergeTellsAMapFromAPlainRunsResult(t *testing.T) {
	t.Parallel()
	r := newRestRun(t)
	for file, want := range map[string]bool{r.shards[0]: false, r.results("1/2", ""): true} {
		if _, isRan, err := readRan(mustRead(t, file), file); isRan != want || err != nil {
			t.Errorf("%s is a plain run's result: %v (%v), want %v", filepath.Base(file), isRan, err, want)
		}
	}
	if _, isRan, _ := readRan([]byte("no file of ours"), "x"); isRan {
		t.Error("a file that is not zipped is taken for a plain run's result")
	}
}

// All that run -rest says of a failure reaches the recorded tests: attribute
// and backstop run the test again by it, in its pass, beside the same tests,
// and once for its whole package.
func TestHowATestFailedPlainlyReachesTheRecordedTests(t *testing.T) {
	t.Parallel()
	r := newRestRun(t)
	const seeded = "e2e/a TestSeeded"
	_, done, _, err := r.merge(append(slices.Clone(r.shards), r.results("0/2", ""),
		r.results("1/2", "", ranTest{ID: testG, Ended: ranFailed, Why: "no test was running", Package: true, Skip: []string{"TestF"}}, ranTest{ID: seeded, Ended: ranFailed, Seed: "fixture.go: no row", Output: "no row of it", Run: []string{"TestSeeded"}}))...)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	want := map[string]plainFailure{
		testG:  {Why: "no test was running", Package: true, Skip: []string{"TestF"}},
		seeded: {Seed: "fixture.go: no row", Output: "no row of it", Run: []string{"TestSeeded"}},
	}
	if got := done.Rest.Failed; !reflect.DeepEqual(got, want) {
		t.Errorf("the recorded tests say that they failed as %+v, want %+v", got, want)
	}
}

// foldRest writes nothing into a test that was recorded in this run, and
// names a test that no plan knows only where it failed.
func TestAPlainRunSaysNothingOfARecordedTest(t *testing.T) {
	t.Parallel()
	r := newRestRun(t)
	const undeclared = "e2e/a TestUndeclared"
	m, done, _, err := r.merge(append(slices.Clone(r.shards), r.results("0/2", ""),
		r.results("1/2", "", ranTest{ID: testG, Ended: ranPassed}, ranTest{ID: "e2e/a TestF", Ended: ranFailed}, ranTest{ID: undeclared, Ended: ranFailed}, ranTest{ID: undeclared + "Too", Ended: ranPassed}))...)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if f := recordOf(t, m, "TestF"); !f.Passed || f.Plain {
		t.Errorf("TestF was recorded and passed, and the map holds it as passed %v, plain %v", f.Passed, f.Plain)
	}
	if want := []string{"e2e/a TestF", undeclared}; !slices.Equal(slices.Sorted(maps.Keys(done.Rest.Failed)), want) || !slices.Equal(done.Failed, want) {
		t.Errorf("failed: %q and %q, want %q", done.Failed, slices.Sorted(maps.Keys(done.Rest.Failed)), want)
	}
}
