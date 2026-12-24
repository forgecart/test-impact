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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// The functions of the library every test binary of these tests is built
// with coverage of, as a profile names them: each profile names all of
// them, executed or not, as a binary's profile does.
func profileOf(executed ...string) string {
	file := fixturePrefix + "e2e/lib/lib.go:"
	count := func(name string) int {
		if slices.Contains(executed, name) {
			return 1
		}
		return 0
	}
	return fmt.Sprintf("%s3.14,3.25 1 %d\n%s5.14,5.25 1 %d\n%s7.14,7.25 1 %d\n", file, count("A"), file, count("B"), file, count("C"))
}

// onePackage is a clone with one library and one package of tests,
// e2e/host, whose test file declares the tests named and whose binary does
// what binary says; files are further tracked files, each with its body.
func onePackage(t *testing.T, binary map[string]testRun, declared []string, files map[string]string) *clone {
	t.Helper()
	r := newClone(t)
	r.commits = []string{firstCommit}
	r.write("e2e/lib/lib.go", "package lib\n\nfunc A() int { return 1 }\n\nfunc B() int { return 2 }\n\nfunc C() int { return 3 }\n")
	source := "package host\n"
	for _, name := range declared {
		source += "\nfunc " + name + "(t *testing.T) {}\n"
	}
	r.write("e2e/host/host_test.go", source)
	tracked := []string{"e2e/lib/lib.go", "e2e/host/host_test.go"}
	for file, body := range files {
		r.write(file, body)
		tracked = append(tracked, file)
	}
	slices.Sort(tracked)
	r.tracked = strings.Join(tracked, "\x00") + "\x00"
	prefix := fixturePrefix
	r.listed = `{"ImportPath": "` + prefix + `e2e/lib", "Dir": "` + filepath.Join(r.root, "e2e", "lib") + `"}
{"ImportPath": "` + prefix + `e2e/host [` + prefix + `e2e/host.test]", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `",
 "TestImports": ["` + prefix + `e2e/lib", "testing"], "TestGoFiles": ["host_test.go"]}
{"ImportPath": "` + prefix + `e2e/host.test", "Dir": "` + filepath.Join(r.root, "e2e", "host") + `"}
`
	r.binary = binary
	return r
}

// planOfEvery writes a plan of every test of e2e that says what each test
// cost when it was recorded before, and returns the file.
func planOfEvery(t *testing.T, costs map[string]testimpact.Cost) string {
	t.Helper()
	data, err := json.Marshal(testimpact.Plan{Module: "e2e", Mode: testimpact.ModeFull, Costs: costs})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	file := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	return file
}

// light is the cost of a test the map before measured as small: such tests
// fit side by side into the container of these tests.
func light(millis int64) testimpact.Cost {
	return testimpact.Cost{Millis: millis, PeakKiB: 100 * mib, CPUMillis: millis / 2}
}

// recordedBy returns the tests of the map a recording wrote, by name.
func recordedBy(t *testing.T, file string) map[string]testimpact.Test {
	t.Helper()
	m, problem := readMap(file)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	tests := map[string]testimpact.Test{}
	for _, test := range m.Tests {
		executed := make([]int, 0, len(test.Executed))
		executed = append(executed, test.Executed...)
		test.Executed = executed
		tests[test.Name] = test
	}
	return tests
}

// executedBy returns the functions a test of the map executed.
func executedBy(t *testing.T, file, name string) []string {
	t.Helper()
	m, problem := readMap(file)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	var funcs []string
	for _, test := range m.Tests {
		if test.Name == name {
			for _, at := range test.Executed {
				funcs = append(funcs, m.Funcs[at])
			}
		}
	}
	return funcs
}

// runsOf returns the processes the recorder started for a test.
func (c *clone) runsOf(test string) []processRun {
	c.mu.Lock()
	defer c.mu.Unlock()
	var runs []processRun
	for _, run := range c.runs {
		if run.test == test {
			runs = append(runs, run)
		}
	}
	return runs
}

// In a container with room, tests run side by side, each in a process of
// its own with its own profile and its own file of what it used of its
// databases. Each is handed what was opened while it ran, its own opening
// and the other's, marked as seen beside others; a test that ran alone is
// handed its own, unmarked. The map keeps what each cost.
func TestRecordRunsTestsSideBySideWithinTheBudget(t *testing.T) {
	t.Parallel()
	r := onePackage(t, map[string]testRun{
		// By its record it opens more files than a test may be handed of
		// others: it runs alone, first, and its profile opens the pool.
		"TestWalks": {profile: profileOf("C"), opens: []string{"data/c.txt"}, prints: "--- PASS: TestWalks (0.00s)\nPASS\n", peakKiB: 300 * mib, cpuMillis: 40},
		// The two run side by side for certain: each waits for the other
		// before it opens its file, and stays until the other has opened
		// its own.
		"TestA": {
			profile: profileOf("A"), opens: []string{"data/a.txt"}, with: []string{"TestB"}, until: []string{"TestB"}, prints: "--- PASS: TestA (0.00s)\nPASS\n",
			uses: `{"database":"a","tables":{"public.tasks":{"scans":2}}}` + "\n", peakKiB: 150 * mib, cpuMillis: 700,
		},
		"TestB": {
			profile: profileOf("B"), opens: []string{"data/b.txt"}, with: []string{"TestA"}, until: []string{"TestA"}, prints: "--- PASS: TestB (0.00s)\nPASS\n",
			uses: `{"database":"b","tables":{"public.holds":{"inserted":1}}}` + "\n", peakKiB: 120 * mib, cpuMillis: 90,
		},
	}, []string{"TestWalks", "TestA", "TestB"}, map[string]string{"e2e/host/data/a.txt": "a", "e2e/host/data/b.txt": "b", "e2e/host/data/c.txt": "c"})
	r.budget = roomy()
	walks := light(100)
	walks.Reads = 65
	plan := planOfEvery(t, map[string]testimpact.Cost{"e2e/host TestWalks": walks, "e2e/host TestA": light(900), "e2e/host TestB": light(800)})
	out := filepath.Join(t.TempDir(), "map.json.gz")
	// This test may itself run under a recording, which sets the three
	// variables for its process: what counts is that record leaves them
	// as they were.
	envBefore := os.Getenv(r.kitVar("use")) + "\x00" + os.Getenv(r.kitVar("catalog")) + "\x00" + os.Getenv(r.kitVar("dir"))
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	got := recordedBy(t, out)
	both := []string{"e2e/host/data/a.txt", "e2e/host/data/b.txt"}
	for _, name := range []string{"TestA", "TestB"} {
		test := got[name]
		if !test.Passed || test.Beside != 1 || !slices.Equal(test.Read, both) || !slices.Equal(test.ReadBeside, both) {
			t.Errorf("%s: passed %v beside %d, opened %q, of them beside others %q; want passed beside 1, and both files in both lists: no notice says which test opened which",
				name, test.Passed, test.Beside, test.Read, test.ReadBeside)
		}
	}
	if a, b := got["TestA"], got["TestB"]; a.PeakKiB != 150*mib || a.CPUMillis != 700 || b.PeakKiB != 120*mib || b.CPUMillis != 90 {
		t.Errorf("the costs kept = %d KiB and %d ms for TestA, %d KiB and %d ms for TestB; want 153600 and 700, 122880 and 90", a.PeakKiB, a.CPUMillis, b.PeakKiB, b.CPUMillis)
	}
	if a, b := got["TestA"].DB, got["TestB"].DB; a == nil || b == nil || !slices.Equal(a.Scanned, []string{"public.tasks"}) || len(a.Inserted) != 0 || !slices.Equal(b.Inserted, []string{"public.holds"}) || len(b.Scanned) != 0 {
		t.Errorf("what the two used of their databases = %+v and %+v, want each its own: a scan of public.tasks, an insert into public.holds", a, b)
	}
	if a, b := executedBy(t, out, "TestA"), executedBy(t, out, "TestB"); !slices.Equal(a, []string{"e2e/lib/lib.go#A"}) || !slices.Equal(b, []string{"e2e/lib/lib.go#B"}) {
		t.Errorf("TestA executed %q and TestB %q, want each its own function: each process writes its own profile", a, b)
	}
	if alone := got["TestWalks"]; !alone.Passed || alone.Beside != 0 || !slices.Equal(alone.Read, []string{"e2e/host/data/c.txt"}) || len(alone.ReadBeside) != 0 || alone.Alone {
		t.Errorf("TestWalks = %+v, want recorded alone with its one file its own, and no mark: it never failed beside others", alone)
	}
	if first := r.runsOf("TestWalks"); len(first) != 1 || first[0].beside != 0 {
		t.Errorf("TestWalks ran as %+v, want once with no other process running", first)
	}
	a, b := r.runsOf("TestA"), r.runsOf("TestB")
	if len(a) != 1 || len(b) != 1 {
		t.Fatalf("TestA ran %d times and TestB %d times, want once each", len(a), len(b))
	}
	if useA, useB := valueOf(a[0].env, r.kitVar("use")), valueOf(b[0].env, r.kitVar("use")); useA == "" || useA == useB {
		t.Errorf("the two processes were told to write their database use to %q and %q, want a file each", useA, useB)
	}
	if catalogA, catalogB := valueOf(a[0].env, r.kitVar("catalog")), valueOf(b[0].env, r.kitVar("catalog")); catalogA == "" || catalogA != catalogB {
		t.Errorf("the two processes were told to write the catalog to %q and %q, want one file for the recording", catalogA, catalogB)
	}
	for _, line := range []string{
		"testimpact: recording up to 8 tests at one time (a test's container: 4.00 CPUs, 4096 MiB, of which 512 MiB stay free)\n",
		"testimpact: recorded e2e/host TestWalks: ok, 0 ms, 1 functions, 1 files opened, alone, 300 MiB, 40 ms of processor\n",
		"testimpact: recorded e2e/host TestA: ok, 0 ms, 1 functions, 2 files opened, beside 1, 150 MiB, 700 ms of processor\n",
		"testimpact: recorded e2e/host TestB: ok, 0 ms, 1 functions, 2 files opened, beside 1, 120 MiB, 90 ms of processor\n",
		"testimpact: 2 tests were recorded beside others, at most 2 at one time; 0 were recorded again alone (never), 0 of them passed alone after failing beside others; a waiting test could not start (never); the kernel killed for memory 0 times; 0 Go files were read while tests ran side by side\n",
	} {
		if !strings.Contains(stdout.String(), line) {
			t.Errorf("printed %q, want %q in it", stdout.String(), line)
		}
	}
	// The recorder's own environment is as it was: each process was told
	// its own.
	if after := os.Getenv(r.kitVar("use")) + "\x00" + os.Getenv(r.kitVar("catalog")) + "\x00" + os.Getenv(r.kitVar("dir")); after != envBefore {
		t.Errorf("the recorder's own environment names %q after record, want %q as before it: each process is told its own", after, envBefore)
	}
}

// What the tests' kit reads of db/ for its own setup, it reads from a copy
// the recorder made outside the repository: no test is handed it. What a
// test opens of db/ itself, in the repository, is the test's.
func TestTheKitsDatabaseReadsAreNoTestsReading(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"db/roles.sql": "CREATE ROLE r;\n", "db/migrations/team/20260101000000_tasks.sql": "CREATE TABLE tasks ();\n",
		"db/fixtures/team/20260101000000_tasks.sql": "INSERT INTO tasks DEFAULT VALUES;\n", "db/catalog/team.json": "{}\n",
	}
	kit := []string{"roles.sql", "migrations/team/20260101000000_tasks.sql", "fixtures/team/20260101000000_tasks.sql"}
	r := onePackage(t, map[string]testRun{
		"TestKitOnly": {profile: profileOf("A"), kit: kit, prints: "PASS\n"},
		"TestReads":   {profile: profileOf("B"), kit: kit, opens: []string{"../../db/fixtures/team/20260101000000_tasks.sql", "../../db/catalog/team.json"}, prints: "PASS\n"},
	}, []string{"TestKitOnly", "TestReads"}, files)
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", out); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	got := recordedBy(t, out)
	if only := got["TestKitOnly"]; !only.Passed || len(only.Read) != 0 {
		t.Errorf("the test whose kit read db/ opened %q (passed %v), want nothing: the kit read a copy", only.Read, only.Passed)
	}
	if want := []string{"db/catalog/team.json", "db/fixtures/team/20260101000000_tasks.sql"}; !slices.Equal(got["TestReads"].Read, want) {
		t.Errorf("the test that opened files of db/ itself opened %q, want %q", got["TestReads"].Read, want)
	}
	// The copy holds what the tree holds, byte for byte.
	want := map[string]string{kit[0]: files["db/roles.sql"], kit[1]: files["db/migrations/team/20260101000000_tasks.sql"], kit[2]: files["db/fixtures/team/20260101000000_tasks.sql"]}
	if !maps.Equal(r.kitRead, want) {
		t.Errorf("the kit read %q of the copy, want %q", r.kitRead, want)
	}
	for _, run := range r.runsOf("TestReads") {
		if dir := valueOf(run.env, r.kitVar("dir")); dir == "" || !filepath.IsAbs(dir) || strings.HasPrefix(dir, r.root) {
			t.Errorf("the process was told to read db/ from %q, want a directory outside the repository %s", dir, r.root)
		}
	}

	// A tree without db/migrations has no kit that reads them: no process
	// is told of a copy.
	bare := onePackage(t, map[string]testRun{"TestPlain": {profile: profileOf("A"), prints: "PASS\n"}}, []string{"TestPlain"}, nil)
	if err := bare.do(&stdout, "record", "-root", bare.root, "-module", "e2e", "-out", out); err != nil {
		t.Fatalf("record in a tree without db/: %v", err)
	}
	for _, run := range bare.runsOf("TestPlain") {
		if dir := valueOf(run.env, r.kitVar("dir")); dir != "" {
			t.Errorf("in a tree without db/ the process was told to read db/ from %q, want nothing said", dir)
		}
	}
}

// A test that fails while others run beside it is recorded again alone
// before anything of it is kept. Passing alone, it is recorded as passed
// and marked to run alone from then on; failing alone too, it is recorded
// as failed. A test that failed with nothing beside it is not run again.
func TestATestThatFailsBesideOthersIsRecordedAgainAlone(t *testing.T) {
	t.Parallel()
	r := onePackage(t, map[string]testRun{
		// Marked by the map before: it runs alone, first, and keeps the mark.
		"TestMarked": {profile: profileOf("C"), prints: "PASS\n"},
		// Marked too, and failing alone: run once, and the mark is gone.
		"TestBroken": {profile: profileOf("C"), fails: true, prints: "--- FAIL: TestBroken (0.00s)\nFAIL\n"},
		// Fails only while another test runs.
		"TestCrowded": {profile: profileOf("A"), opens: []string{"data/a.txt"}, failsBeside: true, with: []string{"TestSteady"}, prints: "--- FAIL: TestCrowded (0.00s)\nFAIL\n"},
		// Killed only while another test runs.
		"TestSquashed": {profile: profileOf("A", "B"), failsBeside: true, killed: true, with: []string{"TestSteady"}, prints: "signal: killed\n"},
		// Fails beside others and alone.
		"TestHopeless": {profile: profileOf("B"), fails: true, with: []string{"TestSteady"}, prints: "--- FAIL: TestHopeless (0.00s)\nFAIL\n"},
		// Runs beside the three until each has opened what it opens.
		"TestSteady": {profile: profileOf("B"), with: []string{"TestCrowded", "TestSquashed", "TestHopeless"}, until: []string{"TestCrowded", "TestSquashed", "TestHopeless"}, prints: "PASS\n"},
	}, []string{"TestMarked", "TestBroken", "TestCrowded", "TestSquashed", "TestHopeless", "TestSteady"}, map[string]string{"e2e/host/data/a.txt": "a"})
	r.budget = roomy()
	marked, broken := light(50), light(40)
	marked.Alone, broken.Alone = true, true
	plan := planOfEvery(t, map[string]testimpact.Cost{
		"e2e/host TestMarked": marked, "e2e/host TestBroken": broken, "e2e/host TestCrowded": light(900),
		"e2e/host TestSquashed": light(800), "e2e/host TestHopeless": light(700), "e2e/host TestSteady": light(600),
	})
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout, stderr bytes.Buffer
	r.stderr = &stderr
	err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out)
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "2 of 6 tests failed when recorded (") || !strings.Contains(err.Error(), "e2e/host TestBroken") || !strings.Contains(err.Error(), "e2e/host TestHopeless") {
		t.Fatalf("record: %v, want %s naming the two tests that failed alone\n%s", err, codeFailed, stdout.String())
	}
	got := recordedBy(t, out)
	// Of a test that ran twice the record is of its second run alone (partial): what
	// the first opened, and the second may have found in a cache, it does not say.
	type kept struct {
		passed, alone, partial bool
		beside                 int
		read                   string
	}
	want := map[string]kept{
		"TestMarked":   {true, true, false, 0, ""},
		"TestBroken":   {false, false, false, 0, ""},
		"TestCrowded":  {true, true, true, 0, "e2e/host/data/a.txt"},
		"TestSquashed": {true, true, true, 0, ""},
		"TestHopeless": {false, false, true, 0, ""},
		"TestSteady":   {true, false, false, 3, "e2e/host/data/a.txt"},
	}
	for name, w := range want {
		test := got[name]
		if g := (kept{test.Passed, test.Alone, test.Partial, test.Beside, strings.Join(test.Read, " ")}); g != w {
			t.Errorf("%s: recorded %+v, want %+v", name, g, w)
		}
	}
	if len(got) != len(want) {
		t.Errorf("recorded %d tests, want %d", len(got), len(want))
	}
	// What the test opened beside others is not kept with its record of the
	// run alone: that record is its own.
	if crowded := got["TestCrowded"]; len(crowded.ReadBeside) != 0 {
		t.Errorf("TestCrowded's opens beside others = %q, want none: its record is of its run alone", crowded.ReadBeside)
	}
	for name, times := range map[string]int{"TestMarked": 1, "TestBroken": 1, "TestCrowded": 2, "TestSquashed": 2, "TestHopeless": 2, "TestSteady": 1} {
		runs := r.runsOf(name)
		if len(runs) != times {
			t.Errorf("%s ran %d times, want %d", name, len(runs), times)
			continue
		}
		if times == 2 && runs[1].beside != 0 {
			t.Errorf("%s ran again while %d other processes ran, want alone", name, runs[1].beside)
		}
	}
	for _, line := range []string{
		"testimpact: e2e/host TestCrowded ran 0 ms beside 3 other tests and is recorded again alone: it failed\n",
		"testimpact: e2e/host TestSquashed ran 0 ms beside 3 other tests and is recorded again alone: it was killed\n",
		"testimpact: e2e/host TestHopeless ran 0 ms beside 3 other tests and is recorded again alone: it failed\n",
		// How often a waiting test could not start is not said here: it
		// depends on whether the test before it had ended when it was asked.
		"testimpact: 1 tests were recorded beside others, at most 4 at one time; 3 were recorded again alone (2 times: it failed; 1 times: it was killed), 2 of them passed alone after failing beside others; a waiting test could not start (",
	} {
		if !strings.Contains(stdout.String(), line) {
			t.Errorf("printed %q, want %q in it", stdout.String(), line)
		}
	}
	for _, line := range []string{
		"testimpact: e2e/host TestCrowded failed beside 3 other tests and passed alone; it is recorded alone, and from now on run alone\n",
		"testimpact: e2e/host TestSquashed failed beside 3 other tests and passed alone; it is recorded alone, and from now on run alone\n",
		"testimpact: e2e/host TestHopeless failed when recorded:",
		"testimpact: e2e/host TestBroken failed when recorded:",
	} {
		if !strings.Contains(stderr.String(), line) {
			t.Errorf("printed on standard error %q, want %q in it", stderr.String(), line)
		}
	}
	if strings.Contains(stderr.String(), "TestHopeless failed beside") {
		t.Errorf("printed on standard error %q, want no word of TestHopeless passing alone: it did not", stderr.String())
	}
}

// A test that saw more files opened while it ran beside others than a test
// may be handed of them is recorded again alone, and so is the test beside
// it: the record of each is then its own, and the one that opened them is
// known as a test to run alone.
func TestATestThatSeesMoreOpensThanItMayBeHandedIsRecordedAgainAlone(t *testing.T) {
	t.Parallel()
	files := map[string]string{}
	var opens, read []string
	for i := range 65 {
		name := fmt.Sprintf("data/%02d.txt", i)
		files["e2e/host/"+name] = "x"
		opens = append(opens, name)
		read = append(read, "e2e/host/"+name)
	}
	r := onePackage(t, map[string]testRun{
		"TestFirst": {profile: profileOf("C"), prints: "PASS\n"},
		"TestWalks": {profile: profileOf("A"), opens: opens, with: []string{"TestQuiet"}, until: []string{"TestQuiet"}, prints: "PASS\n"},
		"TestQuiet": {profile: profileOf("B"), with: []string{"TestWalks"}, until: []string{"TestWalks"}, prints: "PASS\n"},
	}, []string{"TestFirst", "TestWalks", "TestQuiet"}, files)
	r.budget = roomy()
	plan := planOfEvery(t, map[string]testimpact.Cost{"e2e/host TestFirst": light(10), "e2e/host TestWalks": light(900), "e2e/host TestQuiet": light(800)})
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	got := recordedBy(t, out)
	if walks := got["TestWalks"]; !walks.Passed || walks.Beside != 0 || walks.Alone || !slices.Equal(walks.Read, read) || len(walks.ReadBeside) != 0 {
		t.Errorf("TestWalks: passed %v beside %d marked %v, %d files opened, %d of them beside others; want its 65 files its own, from a run alone, and no mark", walks.Passed, walks.Beside, walks.Alone, len(walks.Read), len(walks.ReadBeside))
	}
	if quiet := got["TestQuiet"]; !quiet.Passed || quiet.Beside != 0 || len(quiet.Read) != 0 {
		t.Errorf("TestQuiet: passed %v beside %d, opened %q; want recorded alone with nothing opened: the 65 files were never its own", quiet.Passed, quiet.Beside, quiet.Read)
	}
	if walks, quiet := r.runsOf("TestWalks"), r.runsOf("TestQuiet"); len(walks) != 2 || len(quiet) != 2 || walks[1].beside != 0 || quiet[1].beside != 0 {
		t.Errorf("TestWalks ran as %+v and TestQuiet as %+v, want each twice, the second time alone", walks, quiet)
	}
	if want := "2 were recorded again alone (2 times: more files were opened while it ran than a test is handed of the tests beside it), 0 of them passed alone after failing beside others"; !strings.Contains(stdout.String(), want) {
		t.Errorf("printed %q, want %q in it", stdout.String(), want)
	}
}

// Until a profile of a package's binary has been folded, its tests run one
// at a time: the recorder reads a Go file when a profile first shows it,
// and what it opens while two tests run would be taken for theirs. A test
// whose process leaves no profile opens the pool for no other.
func TestTheTestsOfABinaryRunOneAtATimeUntilAProfileIsFolded(t *testing.T) {
	t.Parallel()
	r := onePackage(t, map[string]testRun{
		"TestNoProfileOne": {noProfile: true, prints: "PASS\n"},
		"TestNoProfileTwo": {noProfile: true, prints: "PASS\n"},
		"TestProfile":      {profile: profileOf("C"), prints: "PASS\n"},
		"TestA":            {profile: profileOf("A"), with: []string{"TestB"}, until: []string{"TestB"}, prints: "PASS\n"},
		"TestB":            {profile: profileOf("B"), with: []string{"TestA"}, until: []string{"TestA"}, prints: "PASS\n"},
	}, []string{"TestNoProfileOne", "TestNoProfileTwo", "TestProfile", "TestA", "TestB"}, nil)
	r.budget = roomy()
	plan := planOfEvery(t, map[string]testimpact.Cost{
		"e2e/host TestNoProfileOne": light(10), "e2e/host TestNoProfileTwo": light(20), "e2e/host TestProfile": light(30),
		"e2e/host TestA": light(900), "e2e/host TestB": light(800),
	})
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	got := recordedBy(t, out)
	for _, name := range []string{"TestNoProfileOne", "TestNoProfileTwo", "TestProfile"} {
		runs := r.runsOf(name)
		if len(runs) != 1 || runs[0].beside != 0 || got[name].Beside != 0 || !got[name].Passed {
			t.Errorf("%s ran as %+v and was recorded beside %d (passed %v), want once, alone, passed", name, runs, got[name].Beside, got[name].Passed)
		}
	}
	if got["TestA"].Beside != 1 || got["TestB"].Beside != 1 {
		t.Errorf("TestA and TestB were recorded beside %d and %d, want 1 and 1: a profile was folded before them", got["TestA"].Beside, got["TestB"].Beside)
	}
	if !strings.Contains(stdout.String(), "0 Go files were read while tests ran side by side") {
		t.Errorf("printed %q, want no Go file read while tests ran side by side", stdout.String())
	}
}

// Every other test of a binary waits until its first one has ended, so that
// one is the shortest by what the map before says, and not the longest.
func TestTheTestsOfABinaryWaitForItsShortestOne(t *testing.T) {
	t.Parallel()
	costs := map[string]testimpact.Cost{"e2e/host TestLong": light(9000), "e2e/host TestMid": light(800), "e2e/host TestShort": light(20)}
	binary := map[string]testRun{}
	for id := range costs {
		binary[strings.TrimPrefix(id, "e2e/host ")] = testRun{profile: profileOf("A"), prints: "PASS\n"}
	}
	r := onePackage(t, binary, slices.Sorted(maps.Keys(binary)), nil)
	r.budget = roomy()
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", planOfEvery(t, costs), "-out", filepath.Join(t.TempDir(), "map.json.gz")); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	if len(r.runs) != 3 || r.runs[0].test != "TestShort" {
		t.Errorf("the tests ran as %+v, want TestShort first and each once", r.runs)
	}
}

// Which test starts where none runs. The order of the queue is that of
// inOrder: the tests that run alone, the tests without a time, the others,
// longest first.
func TestTheTestThatStartsWhereNoneRuns(t *testing.T) {
	t.Parallel()
	alone, wide, failed, blank, briefer := light(700), light(600), light(500), light(5), light(3)
	alone.Alone, wide.Reads, failed.Failed, blank.Blank, briefer.Blank = true, spillLimit+1, true, true, true
	for _, c := range []struct {
		name   string
		queue  map[string]testimpact.Cost
		folded bool
		lanes  int
		want   string
	}{
		{name: "the shortest", queue: map[string]testimpact.Cost{"TestA": light(900), "TestB": light(30), "TestC": light(20), "TestD": light(40)}, lanes: 2, want: "TestC"},
		{name: "of two as short the first by name", queue: map[string]testimpact.Cost{"TestA": light(900), "TestC": light(20), "TestB": light(20)}, lanes: 2, want: "TestB"},
		{name: "the longest once a profile is folded", queue: map[string]testimpact.Cost{"TestA": light(20), "TestB": light(900)}, folded: true, lanes: 2, want: "TestB"},
		{name: "as listed in one lane", queue: map[string]testimpact.Cost{"TestA": light(900), "TestB": light(20)}, lanes: 1, want: "TestA"},
		{name: "a test that runs alone waits for none", queue: map[string]testimpact.Cost{"TestA": light(20), "TestB": alone}, lanes: 2, want: "TestB"},
		{name: "one that opens many files runs alone", queue: map[string]testimpact.Cost{"TestA": light(20), "TestB": wide}, lanes: 2, want: "TestB"},
		{name: "one that failed runs alone", queue: map[string]testimpact.Cost{"TestA": light(20), "TestB": failed}, lanes: 2, want: "TestB"},
		{name: "no test without a time while one has one", queue: map[string]testimpact.Cost{"TestA": {}, "TestB": light(900), "TestC": light(20)}, lanes: 2, want: "TestC"},
		{name: "the first where none has a time", queue: map[string]testimpact.Cost{"TestB": {}, "TestA": {}}, lanes: 2, want: "TestA"},
		{name: "one whose record shows a profile before one whose does not", queue: map[string]testimpact.Cost{"TestA": light(900), "TestB": blank, "TestC": light(20)}, lanes: 2, want: "TestC"},
		{name: "in whichever order they come", queue: map[string]testimpact.Cost{"TestA": light(4), "TestB": blank, "TestC": briefer}, lanes: 2, want: "TestA"},
		{name: "the shortest where no record shows one", queue: map[string]testimpact.Cost{"TestB": blank, "TestC": briefer}, lanes: 2, want: "TestC"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			budget := roomy()
			rec := &recorder{config: fixtureConfig(t), clock: clock.NewFake(theDay), budget: budget, limits: budget.l, lanes: c.lanes, state: &poolState{lanes: c.lanes}, stderr: io.Discard, counts: counts{again: map[string]int{}, waited: map[string]int{}}}
			p := &pool{r: rec, ledger: newLedger(), running: map[int]*active{}, folded: c.folded}
			cost := func(name string) testimpact.Cost { return c.queue[name] }
			var queue []*waiting
			for _, name := range inOrder(slices.Sorted(maps.Keys(c.queue)), cost, budget.l, c.lanes) {
				queue = append(queue, &waiting{name: name, cost: cost(name)})
			}
			if at, ok := p.next(queue); !ok || queue[at].name != c.want {
				t.Errorf("the test at %d starts (%v), %s; want %s", at, ok, queue[at].name, c.want)
			}
			for _, w := range queue {
				if w.passed != 0 {
					t.Errorf("%s was passed %d times, want none: a test that waits for a profile waits for no lane", w.name, w.passed)
				}
			}
		})
	}
}

// The pool starts no second test before a profile is folded, and a first
// waiting test that others were started past twice a lane is waited for.
func TestTheNextTestToStart(t *testing.T) {
	t.Parallel()
	r := newClone(t)
	r.budget = roomy()
	// 2560 MiB free: with the reserve of 512 MiB, a test of 189 MiB starts
	// beside one that has grown to its size, and one of 2564 MiB does not.
	r.budget.u.FreeKiB = 2560 * mib
	rec := &recorder{config: fixtureConfig(t), clock: clock.NewFake(theDay), budget: r.budget, limits: r.budget.l, lanes: 2, state: &poolState{lanes: 2}, stderr: io.Discard, counts: counts{again: map[string]int{}, waited: map[string]int{}}}
	p := &pool{r: rec, ledger: newLedger(), running: map[int]*active{}}
	heavy := &waiting{name: "TestHeavy", cost: testimpact.Cost{Millis: 100, PeakKiB: 2000 * mib, CPUMillis: 10}}
	queue := []*waiting{heavy, {name: "TestLightOne", cost: light(100)}, {name: "TestLightTwo", cost: light(100)}}

	// No test runs: the first starts, whatever it needs.
	if at, ok := p.next(queue); !ok || at != 0 {
		t.Fatalf("with no test running the next = %d (%v), want the first of the queue", at, ok)
	}
	p.running[0] = &active{test: &waiting{name: "TestRuns"}, need: need{memKiB: 189 * mib, cores: 0.5}, grownKiB: 189 * mib}
	if at, ok := p.next(queue); ok {
		t.Errorf("before a profile is folded the next = %d, want none beside the running test", at)
	}
	p.folded = true
	// The heavy first test does not fit; the light one behind it does,
	// four times: twice for each of the two lanes.
	for round := range 4 {
		at, ok := p.next(queue)
		if !ok || at != 1 {
			t.Fatalf("round %d: the next = %d (%v), want the light test behind the heavy one", round, at, ok)
		}
	}
	if heavy.passed != 4 {
		t.Errorf("the heavy test was passed %d times, want 4", heavy.passed)
	}
	if at, ok := p.next(queue); ok {
		t.Errorf("after four tests started past the heavy one the next = %d, want none: the heavy test is waited for", at)
	}
	if want := map[string]int{"the memory is taken": 5}; !maps.Equal(rec.counts.waited, want) {
		t.Errorf("the reasons the first test waited = %v, want %v", rec.counts.waited, want)
	}
	delete(p.running, 0)
	if at, ok := p.next(queue); !ok || at != 0 {
		t.Errorf("with the pool empty the next = %d (%v), want the heavy test", at, ok)
	}
	if at, ok := p.next(nil); ok {
		t.Errorf("the next of an empty queue = %d, want none", at)
	}
}

// -jobs 1 runs the tests one after another in the order the binary lists
// them, whatever the container has room for, and hands each what it opened
// as its own; a -jobs that is no number of tests is refused.
func TestJobsOneRecordsTheTestsOneAfterAnotherAsListed(t *testing.T) {
	t.Parallel()
	r := onePackage(t, map[string]testRun{
		"TestC": {profile: profileOf("C"), opens: []string{"data/a.txt"}, prints: "PASS\n"},
		"TestA": {profile: profileOf("A"), opens: []string{"data/a.txt"}, prints: "PASS\n"},
		"TestB": {profile: profileOf("B"), prints: "PASS\n"},
	}, []string{"TestC", "TestA", "TestB"}, map[string]string{"e2e/host/data/a.txt": "a"})
	r.budget = roomy()
	plan := planOfEvery(t, map[string]testimpact.Cost{"e2e/host TestA": light(100), "e2e/host TestB": light(9000), "e2e/host TestC": light(500)})
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-jobs", "1", "-out", out); err != nil {
		t.Fatalf("record -jobs 1: %v\n%s", err, stdout.String())
	}
	var order []string
	for _, run := range r.runs {
		order = append(order, run.test)
		if run.beside != 0 {
			t.Errorf("%s started while %d other processes ran, want none with -jobs 1", run.test, run.beside)
		}
	}
	// The binary lists its tests sorted; the longest is not first.
	if want := []string{"TestA", "TestB", "TestC"}; !slices.Equal(order, want) {
		t.Errorf("the tests ran in the order %q, want as listed, %q", order, want)
	}
	for name, test := range recordedBy(t, out) {
		if test.Beside != 0 || len(test.ReadBeside) != 0 {
			t.Errorf("%s was recorded beside %d with %q opened beside others, want alone", name, test.Beside, test.ReadBeside)
		}
	}
	if !strings.Contains(stdout.String(), "testimpact: recording up to 1 tests at one time (") || strings.Contains(stdout.String(), "were recorded beside others") {
		t.Errorf("printed %q, want one test at one time said and no count of tests beside others", stdout.String())
	}
	for _, jobs := range []string{"0", "-2", "some", ""} {
		if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-jobs", jobs, "-out", out); !fail.Has(err, entry.CodeUsage) {
			t.Errorf("record -jobs %q: %v, want %s", jobs, err, entry.CodeUsage)
		}
	}
}

// A plan made for a recording says what every test cost when the map
// recorded it, also where it is a plan of every test and picks none: each
// test's limit is ten times what it took, and never under five minutes.
func TestRecordReadsWhatEachTestCostFromThePlan(t *testing.T) {
	t.Parallel()
	r := onePackage(t, map[string]testRun{
		"TestSlow": {profile: profileOf("A"), prints: "PASS\n"},
		"TestFast": {profile: profileOf("B"), prints: "PASS\n"},
		"TestNew":  {profile: profileOf("C"), prints: "PASS\n"},
	}, []string{"TestSlow", "TestFast", "TestNew"}, nil)
	plan := planOfEvery(t, map[string]testimpact.Cost{"e2e/host TestSlow": {Millis: 90_000}, "e2e/host TestFast": {Millis: 20}})
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	limits := map[string]string{}
	for _, call := range r.calls {
		fields := strings.Fields(call)
		for at, field := range fields {
			if field == "-test.run" {
				for _, other := range fields {
					if limit, ok := strings.CutPrefix(other, "-test.timeout="); ok {
						limits[strings.Trim(fields[at+1], "^$")] = limit
					}
				}
			}
		}
	}
	if want := map[string]string{"TestSlow": "15m0s", "TestFast": "5m0s", "TestNew": "5m0s"}; !maps.Equal(limits, want) {
		t.Errorf("the limits given = %v, want %v", limits, want)
	}
}

// Each shard of a recording records its part of a package that was cut
// over the shards, by what the plan says the tests cost: every test once
// between them, one that the binary lists and no test file declares too,
// and the shards fold into one map.
func TestRecordTakesItsPartOfACutPackage(t *testing.T) {
	t.Parallel()
	binary := map[string]testRun{}
	for _, name := range []string{"TestA", "TestB", "TestC", "TestD", "TestE", "TestListedOnly"} {
		binary[name] = testRun{profile: profileOf("A"), prints: "PASS\n"}
	}
	r := onePackage(t, binary, []string{"TestA", "TestB", "TestC", "TestD", "TestE"}, nil)
	plan := planOfEvery(t, map[string]testimpact.Cost{
		"e2e/host TestA": {Millis: 500}, "e2e/host TestB": {Millis: 400}, "e2e/host TestC": {Millis: 300}, "e2e/host TestD": {Millis: 200}, "e2e/host TestE": {Millis: 100},
	})
	dir := t.TempDir()
	shards := []string{filepath.Join(dir, "0.json.gz"), filepath.Join(dir, "1.json.gz")}
	var stdout bytes.Buffer
	for shard, file := range shards {
		if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-shard", fmt.Sprintf("%d/2", shard), "-out", file); err != nil {
			t.Fatalf("record -shard %d/2: %v\n%s", shard, err, stdout.String())
		}
	}
	names := func(file string) []string {
		return slices.Sorted(maps.Keys(recordedBy(t, file)))
	}
	// 750 a shard: the package, 1500, is cut in two. TestA, TestD and TestE
	// (800) are the part that takes what no part names; TestB and TestC
	// (700) the other.
	if got, want := names(shards[0]), []string{"TestA", "TestD", "TestE", "TestListedOnly"}; !slices.Equal(got, want) {
		t.Errorf("shard 0 of 2 recorded %q, want %q", got, want)
	}
	if got, want := names(shards[1]), []string{"TestB", "TestC"}; !slices.Equal(got, want) {
		t.Errorf("shard 1 of 2 recorded %q, want %q", got, want)
	}
	merged := filepath.Join(dir, "map.json.gz")
	if err := r.do(&stdout, "merge", "-out", merged, shards[0], shards[1]); err != nil {
		t.Fatalf("merge: %v", err)
	}
	if got, want := names(merged), []string{"TestA", "TestB", "TestC", "TestD", "TestE", "TestListedOnly"}; !slices.Equal(got, want) {
		t.Errorf("the shards fold into %q, want %q", got, want)
	}

	// A plan that picks records only its picks, dealt the same way.
	picks := []testimpact.Pick{{Package: "e2e/host", Name: "TestA", Millis: 500}, {Package: "e2e/host", Name: "TestB", Millis: 400}, {Package: "e2e/host", Name: "TestC", Millis: 300}}
	data, err := json.Marshal(testimpact.Plan{Module: "e2e", Mode: testimpact.ModePicked, Picks: picks})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	picked := filepath.Join(dir, "picked.json")
	if err := os.WriteFile(picked, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	var both []string
	for shard, file := range shards {
		if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", picked, "-shard", fmt.Sprintf("%d/2", shard), "-out", file); err != nil {
			t.Fatalf("record of the picks -shard %d/2: %v", shard, err)
		}
		both = append(both, strings.Join(names(file), " "))
	}
	// 600 a shard: TestA is one part, TestB and TestC the other.
	if want := []string{"TestB TestC", "TestA"}; !slices.Equal(both, want) {
		t.Errorf("the two shards recorded %q of the three picks, want %q: no test the plan did not pick", both, want)
	}
	// -packages names whole packages, whatever the shard.
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-shard", "1/2", "-packages", "e2e/host", "-out", merged); err != nil {
		t.Fatalf("record -packages: %v", err)
	}
	if got, want := names(merged), []string{"TestA", "TestB", "TestC", "TestD", "TestE", "TestListedOnly"}; !slices.Equal(got, want) {
		t.Errorf("record -packages e2e/host recorded %q, want the whole package, %q", got, want)
	}
}

// A recording that is stopped starts no further test, waits for those that
// run, writes no map and says that it was stopped.
func TestAStoppedRecordingWritesNoMap(t *testing.T) {
	t.Parallel()
	r := onePackage(t, map[string]testRun{
		"TestA": {profile: profileOf("A"), prints: "PASS\n"},
		"TestB": {profile: profileOf("B"), stops: true, prints: "PASS\n"},
		"TestC": {profile: profileOf("C"), prints: "PASS\n"},
	}, []string{"TestA", "TestB", "TestC"}, nil)
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", out)
	if !fail.Has(err, codeProgram) {
		t.Fatalf("a stopped recording: %v, want %s", err, codeProgram)
	}
	if len(r.runsOf("TestA")) != 1 || len(r.runsOf("TestB")) != 1 || len(r.runsOf("TestC")) != 0 {
		t.Errorf("the tests ran %d, %d and %d times; want TestA and TestB once and TestC, after the stop, not at all", len(r.runsOf("TestA")), len(r.runsOf("TestB")), len(r.runsOf("TestC")))
	}
	if _, err := os.Stat(out); err == nil {
		t.Errorf("the stopped recording wrote the map %s, want none", out)
	}
}

// Every profile of one binary lists every block the binary was built with
// coverage of. One that lists another number did not arrive whole: its
// test is held as failed and always selected, never recorded as a test
// that passed and executed less.
func TestAProfileThatIsNotWholeIsNoRecordOfATestThatPassed(t *testing.T) {
	t.Parallel()
	whole := profileOf("A")
	short := strings.Join(strings.SplitAfter(whole, "\n")[:2], "")
	r := onePackage(t, map[string]testRun{
		"TestA": {profile: whole, prints: "PASS\n"},
		"TestB": {profile: short, prints: "PASS\n"},
		"TestC": {profile: profileOf("C"), prints: "PASS\n"},
	}, []string{"TestA", "TestB", "TestC"}, nil)
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout, stderr bytes.Buffer
	r.stderr = &stderr
	err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", out)
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "1 of 3 tests failed when recorded (e2e/host TestB)") {
		t.Fatalf("record: %v, want %s naming TestB alone", err, codeFailed)
	}
	got := recordedBy(t, out)
	if got["TestB"].Passed || !got["TestA"].Passed || !got["TestC"].Passed {
		t.Errorf("passed: TestA %v, TestB %v, TestC %v; want only the test whose profile was short held as failed", got["TestA"].Passed, got["TestB"].Passed, got["TestC"].Passed)
	}
	if want := "the coverage profile lists 2 blocks, the binary's profile 3: it is not whole"; !strings.Contains(stderr.String(), want) {
		t.Errorf("printed on standard error %q, want %q in it", stderr.String(), want)
	}
}

// A profile that did not arrive whole in its file opens the pool for no
// other test, though what is there of it reads as a profile: the binary's
// blocks are counted from a profile that came whole.
func TestAProfileCutShortOpensThePoolForNoOtherTest(t *testing.T) {
	t.Parallel()
	r := onePackage(t, map[string]testRun{
		"TestCut": {profile: profileOf("C"), cut: true, prints: "PASS\n"},
		// It stays until a beat of the recorder has asked what its processes
		// hold, and the recorder beats only when it can start no test: were
		// TestCut's profile taken for the binary's whole one, TestA and
		// TestB would start beside it before that, for certain.
		"TestNext": {profile: profileOf("C"), measured: true, prints: "PASS\n"},
		"TestA":    {profile: profileOf("A"), with: []string{"TestB"}, until: []string{"TestB"}, prints: "PASS\n"},
		"TestB":    {profile: profileOf("B"), with: []string{"TestA"}, until: []string{"TestA"}, prints: "PASS\n"},
	}, []string{"TestCut", "TestNext", "TestA", "TestB"}, nil)
	r.budget = roomy()
	r.budget.read = make(chan struct{}, 1)
	plan := planOfEvery(t, map[string]testimpact.Cost{
		"e2e/host TestCut": light(10), "e2e/host TestNext": light(20), "e2e/host TestA": light(900), "e2e/host TestB": light(800),
	})
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out)
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "1 of 4 tests failed when recorded (e2e/host TestCut)") {
		t.Fatalf("record: %v, want %s naming TestCut alone\n%s", err, codeFailed, stdout.String())
	}
	got := recordedBy(t, out)
	if got["TestCut"].Passed {
		t.Errorf("TestCut is recorded as passed, want failed: its profile did not arrive whole")
	}
	for _, name := range []string{"TestCut", "TestNext"} {
		if runs := r.runsOf(name); len(runs) != 1 || runs[0].beside != 0 || got[name].Beside != 0 {
			t.Errorf("%s ran as %+v and was recorded beside %d, want once and alone: no whole profile was folded before it ended", name, runs, got[name].Beside)
		}
	}
	if got["TestA"].Beside != 1 || got["TestB"].Beside != 1 {
		t.Errorf("TestA and TestB were recorded beside %d and %d, want 1 and 1: TestNext's profile came whole", got["TestA"].Beside, got["TestB"].Beside)
	}
}

// A test whose end has been said when the next one is to begin leaves
// first: it is recorded as it ran, alone, and the next begins beside no
// test. Otherwise both would count as beside each other, though the one
// was over before the other began.
func TestATestThatHasEndedLeavesBeforeTheNextBegins(t *testing.T) {
	t.Parallel()
	watch, err := newWatcher(t.TempDir(), nil)
	if err != nil {
		t.Fatalf("watch a directory: %v", err)
	}
	defer watch.close()
	budget := roomy()
	fake := clock.NewFake(theDay)
	rec := &recorder{
		config: fixtureConfig(t), clock: fake, budget: budget, limits: budget.l, lanes: 2, jobs: "2", state: &poolState{lanes: 2},
		stdout: io.Discard, stderr: io.Discard, counts: counts{again: map[string]int{}, waited: map[string]int{}},
	}
	p := &pool{
		r: rec, ctx: t.Context(), watch: watch, dir: "e2e/host", scratch: t.TempDir(),
		ledger: newLedger(), running: map[int]*active{}, done: make(chan ended, 2),
	}
	first, _ := p.begin(&waiting{name: "TestFirst"})
	fake.Advance(3 * time.Second)
	// Its process has ended and its worker has said so; the pool has not
	// taken that yet when the next test is to begin.
	p.done <- ended{lane: first, millis: 3000}
	second, _ := p.begin(&waiting{name: "TestSecond"})
	if len(p.tests) != 1 || p.tests[0].Name != "TestFirst" {
		t.Fatalf("when the second test began the pool had recorded %d tests, want TestFirst alone: its end had been said", len(p.tests))
	}
	if got := p.tests[0]; !got.Passed || got.Beside != 0 || got.Share != 0 || len(got.ReadBeside) != 0 {
		t.Errorf("TestFirst is recorded as passed %v, beside %d, with a share of %d ms and %d files seen beside others; want passed, beside none, no share, none", got.Passed, got.Beside, got.Share, len(got.ReadBeside))
	}
	if len(p.running) != 1 || p.running[second] == nil || p.running[second].test.name != "TestSecond" {
		t.Fatalf("%d tests run after the second began, want TestSecond alone", len(p.running))
	}
	if _, _, beside := p.ledger.end(second); beside != 0 {
		t.Errorf("TestSecond ran beside %d tests, want none: TestFirst was over before it began", beside)
	}
}

// Two tests recorded beside each other are each recorded with their share
// of the time they took together, and a test recorded alone with none: its
// own time is the time it took.
func TestTestsRecordedBesideEachOtherAreRecordedWithTheirSharesOfTheTime(t *testing.T) {
	t.Parallel()
	r := onePackage(t, map[string]testRun{
		"TestFirst": {profile: profileOf("C"), takes: 2 * time.Second, prints: "PASS\n"},
		"TestA":     {profile: profileOf("A"), with: []string{"TestB"}, until: []string{"TestB"}, takes: 4 * time.Second, prints: "PASS\n"},
		"TestB":     {profile: profileOf("B"), with: []string{"TestA"}, until: []string{"TestA"}, takes: 4 * time.Second, prints: "PASS\n"},
	}, []string{"TestFirst", "TestA", "TestB"}, nil)
	r.budget = roomy()
	plan := planOfEvery(t, map[string]testimpact.Cost{
		"e2e/host TestFirst": light(10), "e2e/host TestA": light(900), "e2e/host TestB": light(800),
	})
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", plan, "-out", out); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	got := recordedBy(t, out)
	// TestFirst ran its two seconds alone. TestA and TestB each started
	// when it had ended and ended when both had taken their four seconds:
	// eight seconds each, of which half is each one's share.
	want := map[string][3]int64{"TestFirst": {2000, 0, 0}, "TestA": {8000, 4000, 1}, "TestB": {8000, 4000, 1}}
	for name, w := range want {
		if test := got[name]; test.Millis != w[0] || test.Share != w[1] || int64(test.Beside) != w[2] {
			t.Errorf("%s is recorded with %d ms, a share of %d ms, beside %d; want %d ms, %d ms, beside %d", name, test.Millis, test.Share, test.Beside, w[0], w[1], w[2])
		}
	}
}

// A recording of one test at a time still reads what the processes of a
// test hold together while it runs, and keeps the most of it where that is
// more than the kernel says of the largest of them: the map's measure of a
// test with processes of its own beside its binary.
func TestARecordingOfOneTestAtATimeStillMeasuresWhatItsProcessesHoldTogether(t *testing.T) {
	t.Parallel()
	r := onePackage(t, map[string]testRun{
		// Four of the recorder's beats: the fourth reads each test's
		// processes.
		"TestServers": {profile: profileOf("A"), peakKiB: 100 * mib, beats: 4, prints: "PASS\n"},
		"TestQuick":   {profile: profileOf("B"), peakKiB: 100 * mib, prints: "PASS\n"},
	}, []string{"TestServers", "TestQuick"}, nil)
	r.budget = roomy()
	r.budget.holdsKiB = 700 * mib
	r.budget.read = make(chan struct{}, 1)
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-jobs", "1", "-out", out); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	got := recordedBy(t, out)
	if peak := got["TestServers"].PeakKiB; peak != 716800 {
		t.Errorf("TestServers is recorded with a peak of %d KiB, want 716800: the 700 MiB its processes held together", peak)
	}
	if peak := got["TestQuick"].PeakKiB; peak != 102400 {
		t.Errorf("TestQuick is recorded with a peak of %d KiB, want 102400: its process's own, no beat read more", peak)
	}
	if got["TestServers"].Beside != 0 || got["TestQuick"].Beside != 0 {
		t.Errorf("the tests were recorded beside %d and %d, want each alone", got["TestServers"].Beside, got["TestQuick"].Beside)
	}
}

// The time that passes while tests run is shared out among them in equal
// parts, stretch by stretch: the shares add up to the time that passed.
func TestTheTimeIsSharedAmongTheTestsThatRan(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(theDay)
	p := &pool{r: &recorder{config: fixtureConfig(t), clock: fake}, running: map[int]*active{}}
	one, two, three := &active{}, &active{}, &active{}
	p.share()
	p.running[0] = one
	fake.Advance(4 * time.Second)
	// One test ran alone for four seconds; a second joins it.
	p.share()
	p.running[1] = two
	fake.Advance(6 * time.Second)
	// Two ran for six seconds; a third joins them.
	p.share()
	p.running[2] = three
	fake.Advance(9 * time.Second)
	// Three ran for nine seconds; the first leaves.
	p.share()
	delete(p.running, 0)
	fake.Advance(2 * time.Second)
	// Two ran for two seconds; nothing passes before the next one leaves.
	p.share()
	delete(p.running, 1)
	p.share()
	if one.share != 10*time.Second || two.share != 7*time.Second || three.share != 4*time.Second {
		t.Errorf("the shares = %s, %s and %s, want 10s, 7s and 4s: 21 seconds passed", one.share, two.share, three.share)
	}
}

// A recording follows limits that move while it runs: with -jobs auto as
// many tests at one time as the new limits give, less what the kernel's
// kills for memory took off before; a number of -jobs stays.
func TestARecordingFollowsLimitsThatMove(t *testing.T) {
	t.Parallel()
	four := limits{Cores: 4, MemoryKiB: 4096 * mib, Source: "a pod: 4.00 CPUs, 4096 MiB"}
	eight := limits{Cores: 8, MemoryKiB: 8192 * mib, Source: "a pod: 8.00 CPUs, 8192 MiB"}
	cases := []struct {
		name        string
		jobs        string
		lanes, left int
		to          limits
		wantLanes   int
		wantLeft    int
		wantPrinted string
	}{
		{"nothing moved", "auto", 8, 8, four, 8, 8, ""},
		{
			"a pod grown to twice its size", "auto", 8, 8, eight, 16, 16,
			"testimpact: the container's limits changed: from now on up to 16 tests at one time (a pod: 8.00 CPUs, 8192 MiB, of which 1024 MiB stay free)\n",
		},
		{
			"grown after a kill for memory halved the lanes", "auto", 8, 4, eight, 16, 8,
			"testimpact: the container's limits changed: from now on up to 8 (16 by the limits, less after the kernel killed for memory) tests at one time (a pod: 8.00 CPUs, 8192 MiB, of which 1024 MiB stay free)\n",
		},
		{
			"shrunk to one processor", "auto", 8, 2,
			limits{Cores: 1, MemoryKiB: 1024 * mib, Source: "a pod: 1.00 CPUs, 1024 MiB"},
			1, 1,
			"testimpact: the container's limits changed: from now on up to 1 tests at one time (a pod: 1.00 CPUs, 1024 MiB, of which 512 MiB stay free)\n",
		},
		{
			"a number of -jobs stays", "3", 3, 3, eight, 3, 3,
			"testimpact: the container's limits changed: from now on up to 3 tests at one time (a pod: 8.00 CPUs, 8192 MiB, of which 1024 MiB stay free)\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var stdout bytes.Buffer
			b := &fakeBudget{l: four}
			r := &recorder{config: fixtureConfig(t), budget: b, limits: four, jobs: c.jobs, lanes: c.lanes, state: &poolState{lanes: c.left}, stdout: &stdout}
			b.l = c.to
			r.refit()
			if r.lanes != c.wantLanes || r.state.lanes != c.wantLeft || r.limits != c.to {
				t.Errorf("after the limits moved: %d lanes, %d of them left, limits %+v; want %d, %d and %+v", r.lanes, r.state.lanes, r.limits, c.wantLanes, c.wantLeft, c.to)
			}
			if stdout.String() != c.wantPrinted {
				t.Errorf("printed %q, want %q", stdout.String(), c.wantPrinted)
			}
		})
	}
}

// A recording of tests that ran side by side is counted in shards by what
// the tests took together, not by the sum of what each took.
func TestARecordingIsCountedByTheTimeItsTestsTookTogether(t *testing.T) {
	t.Parallel()
	costs := map[string]testimpact.Cost{
		// Recorded alone: its own time.
		"e2e/host TestAlone": {Millis: 400_000},
		// Recorded beside others: each took 600 s, the three together 600 s.
		"e2e/host TestA": {Millis: 600_000, Share: 200_000},
		"e2e/host TestB": {Millis: 600_000, Share: 200_000},
		"e2e/host TestC": {Millis: 600_000, Share: 200_000},
	}
	every := testimpact.Plan{Mode: testimpact.ModeFull, Tests: 4, Millis: 2_200_000, Costs: costs}
	if got := recordingMillis(every); got != 1_000_080 {
		t.Errorf("a plan of every test counts %d ms, want 1000080: 400 s alone, 600 s together, and 20 ms for each process", got)
	}
	every.Costs = maps.Clone(costs)
	every.Costs["e2e/host TestUntimed"], every.Tests = testimpact.Cost{Reads: 1}, 5
	if got := recordingMillis(every); got != 1_010_080 {
		t.Errorf("the same with a test the map holds no time of counts %d ms, want ten seconds more", got)
	}
	every.Costs, every.Tests = nil, 4
	if got := recordingMillis(every); got != 2_200_000 {
		t.Errorf("a plan that does not say what each test cost counts %d ms, want the 2200 s the map holds", got)
	}
	picked := testimpact.Plan{
		Mode: testimpact.ModePicked, PickedMillis: 1_000_000, Costs: costs,
		Picks: []testimpact.Pick{
			{Package: "e2e/host", Name: "TestAlone", Millis: 400_000},
			{Package: "e2e/host", Name: "TestA", Millis: 600_000},
			{Package: "e2e/host", Name: "TestNew"},
		},
	}
	// 400 alone, 200 as TestA's share, and 10 for the test never recorded.
	if got := recordingMillis(picked); got != 610_040 {
		t.Errorf("a plan of three picks counts %d ms, want 610040", got)
	}
	picked.Costs = nil
	if got := recordingMillis(picked); got != 1_010_040 {
		t.Errorf("the same plan without the tests' costs counts %d ms, want 1010040", got)
	}
}

// The copy of db/ the tests' kit reads holds the roles, the migrations and
// the fixtures of the tree, byte for byte, and nothing else of db/; a tree
// without db/migrations has no kit to copy for.
func TestTheKitsCopyOfTheDatabaseFilesIsTheTrees(t *testing.T) {
	t.Parallel()
	kit := fixtureConfig(t).Kit.Copy
	root := t.TempDir()
	tree := map[string]string{
		"db/roles.sql": "CREATE ROLE app_api;\n",
		"db/migrations/team/20260101000000_a.sql":   "-- +goose Up\nCREATE TABLE tasks ();\n",
		"db/migrations/host/20260102000000_b.sql":   "-- +goose Up\nCREATE TABLE holds ();\n",
		"db/fixtures/team/20260101000000_a.sql":     "INSERT INTO tasks DEFAULT VALUES;\n",
		"db/catalog/team.json":                      "{}\n",
		"db/embed.go":                               "package db\n",
		"libs/team/internal/store/gen/tasks.sql.go": "package gen\n",
	}
	for file, body := range tree {
		full := filepath.Join(root, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("make the directory of %s: %v", file, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
	}
	dir := filepath.Join(t.TempDir(), "db")
	copied, err := copyKitFiles(root, dir, kit)
	if err != nil || !copied {
		t.Fatalf("copy the database files: %v, copied %v; want a copy", err, copied)
	}
	got := map[string]string{}
	err = filepath.WalkDir(dir, func(file string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, file)
		got[filepath.ToSlash(rel)] = string(body)
		return err
	})
	if err != nil {
		t.Fatalf("read the copy: %v", err)
	}
	want := map[string]string{
		"roles.sql":                            "CREATE ROLE app_api;\n",
		"migrations/team/20260101000000_a.sql": "-- +goose Up\nCREATE TABLE tasks ();\n",
		"migrations/host/20260102000000_b.sql": "-- +goose Up\nCREATE TABLE holds ();\n",
		"fixtures/team/20260101000000_a.sql":   "INSERT INTO tasks DEFAULT VALUES;\n",
	}
	if !maps.Equal(got, want) {
		t.Errorf("the copy holds %q, want %q", got, want)
	}

	// Without the roles and the fixtures: the migrations alone.
	bare := t.TempDir()
	if err := os.MkdirAll(filepath.Join(bare, "db", "migrations", "team"), 0o755); err != nil {
		t.Fatalf("make the tree: %v", err)
	}
	if copied, err := copyKitFiles(bare, filepath.Join(t.TempDir(), "db"), kit); err != nil || !copied {
		t.Errorf("a tree with migrations and neither roles nor fixtures: %v, copied %v; want a copy", err, copied)
	}
	// Without db/migrations, and with a file of that name: nothing to copy.
	empty := t.TempDir()
	if err := os.MkdirAll(filepath.Join(empty, "db"), 0o755); err != nil {
		t.Fatalf("make the tree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(empty, "db", "migrations"), []byte("no directory"), 0o600); err != nil {
		t.Fatalf("make the tree: %v", err)
	}
	for _, root := range []string{empty, t.TempDir()} {
		if copied, err := copyKitFiles(root, filepath.Join(t.TempDir(), "db"), kit); err != nil || copied {
			t.Errorf("a tree without a directory db/migrations: %v, copied %v; want no copy and no failure", err, copied)
		}
	}
}
