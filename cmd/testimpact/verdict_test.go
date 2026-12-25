// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// What a run of a test again does, as the fake go test answers it.
const (
	rerunPasses = "passes"
	rerunFails  = "fails"
	// rerunMatchesNone: the -run pattern matched no test, rerunSkips: the
	// test skipped itself, rerunNoTestFiles: the build found no test file;
	// go test ended well in each.
	rerunMatchesNone = "matches none"
	rerunSkips       = "skips"
	rerunNoTestFiles = "no test files"
	// rerunCancels: the command is stopped while the test runs, and
	// rerunPassesAtTheStop: as the test passes.
	rerunCancels         = "cancels"
	rerunPassesAtTheStop = "passes at the stop"
	// rerunIsKilled: a signal ends go test, and the command does not know
	// yet that it is stopped.
	rerunIsKilled = "is killed"
	// rerunTimesOut: go test's own time limit cuts the package, which then
	// names no failed test; rerunFailsPrintingLimit: the test fails, and
	// the output holds the time limit of a test binary it ran itself.
	rerunTimesOut           = "times out"
	rerunFailsPrintingLimit = "fails printing a limit"
	// rerunDies: the test's process dies by itself, and names no failed
	// test either.
	rerunDies = "dies"
	// rerunTimesOutMidLine: go test's limit cuts the package behind a line
	// the test left open; rerunOutlivesLimit: the test passes, and go test
	// ends its process, which runs on after the limit; rerunIsOutOfMemory:
	// the system kills it.
	rerunTimesOutMidLine = "times out in the middle of a line"
	rerunOutlivesLimit   = "outlives the limit"
	rerunIsOutOfMemory   = "is out of memory"
	// The test never begins. rerunDoesNotBuild: the package does not build;
	// rerunSetUpFails: its TestMain ends the process first; rerunHasNoGo:
	// the go command does not start.
	rerunDoesNotBuild = "does not build"
	rerunSetUpFails   = "set-up fails"
	rerunHasNoGo      = "has no go"
)

// timedOutText is what a test binary prints when it passes go test's time
// limit while the test runs.
func timedOutText(test string) string {
	return "panic: test timed out after 5m0s\n\trunning tests:\n\t\t" + test + " (5m0s)\n\ngoroutine 34 [running]:\ntesting.(*M).startAlarm.func1()\n"
}

// reruns are the programs of verdict's tests: go test runs of a test again,
// answered by what the test says each run in turn does, and nothing else.
// No real go test runs.
type reruns struct {
	t    *testing.T
	root string
	// outcomes are what each run of a test again does in turn, by
	// "<package> <name>".
	outcomes map[string][]string
	// calls are the programs started, each "<directory under root>: <name>
	// <arguments>".
	calls []string
	// cancel stops the command.
	cancel context.CancelFunc
	// running, where set, is called while each test runs again.
	running func(id string)
}

func (r *reruns) output(ctx context.Context, dir string, _ bool, name string, args ...string) ([]byte, error) {
	rel, err := filepath.Rel(r.root, dir)
	if err != nil {
		r.t.Errorf("verdict ran a program in %s, outside the root %s", dir, r.root)
	}
	pkg := filepath.ToSlash(rel)
	line := pkg + ": " + name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, line)
	refused := fail.New(codeProgram, "refused: "+line)
	at := slices.Index(args, "-run")
	if name != "go" || len(args) < 3 || args[0] != "test" || args[2] != "-v" || at < 0 || at+2 != len(args)-1 || args[len(args)-1] != "." {
		r.t.Errorf("verdict started %q, which is no run of one test again in its package", line)
		return nil, refused
	}
	test := strings.TrimSuffix(strings.TrimPrefix(args[at+1], "^"), "$")
	id := pkg + " " + test
	left := r.outcomes[id]
	if len(left) == 0 {
		r.t.Errorf("verdict ran %s again more often than the test says what it does", id)
		return nil, refused
	}
	r.outcomes[id] = left[1:]
	if r.running != nil {
		r.running(id)
	}
	ran := "=== RUN   " + test + "\n"
	ok := "ok  \t" + fixturePrefix + pkg + "\t0.010s\n"
	cut := "FAIL\t" + fixturePrefix + pkg + "\t300.010s\nFAIL\n"
	switch left[0] {
	case rerunPassesAtTheStop:
		r.cancel()
		fallthrough
	case rerunPasses:
		return []byte(ran + "--- PASS: " + test + " (0.00s)\nPASS\n" + ok), nil
	case rerunSkips:
		return []byte(ran + "    a_test.go:5: the server is not there\n--- SKIP: " + test + " (0.00s)\nPASS\n" + ok), nil
	case rerunMatchesNone:
		return []byte("testing: warning: no tests to run\nPASS\nok  \t" + fixturePrefix + pkg + "\t0.010s [no tests to run]\n"), nil
	case rerunNoTestFiles:
		return []byte("?   \t" + fixturePrefix + pkg + "\t[no test files]\n"), nil
	case rerunCancels:
		r.cancel()
		return []byte(ran), ctx.Err()
	case rerunIsKilled:
		// Of a process a signal ended, the exit code is -1, as here.
		return []byte(ran), &exec.ExitError{}
	case rerunDies:
		return []byte(ran + "fatal error: concurrent map writes\n" + cut), fail.New(codeProgram, "go: exit status 1")
	case rerunTimesOut:
		return []byte(ran + timedOutText(test) + cut), fail.New(codeProgram, "go: exit status 1")
	case rerunTimesOutMidLine:
		return []byte(ran + "waiting" + timedOutText(test) + cut), fail.New(codeProgram, "go: exit status 1")
	case rerunOutlivesLimit:
		return []byte(ran + "--- PASS: " + test + " (0.00s)\nPASS\nSIGQUIT: quit\n*** Test killed with quit: ran too long (6m0s).\n" + cut), fail.New(codeProgram, "go: exit status 1")
	case rerunIsOutOfMemory:
		return []byte(ran + "signal: killed\n" + cut), fail.New(codeProgram, "go: exit status 1")
	case rerunDoesNotBuild:
		return []byte("# " + fixturePrefix + pkg + " [" + fixturePrefix + pkg + ".test]\n./a_test.go:9:2: undefined: nothing\nFAIL\t" + fixturePrefix + pkg + " [build failed]\nFAIL\n"), fail.New(codeProgram, "go: exit status 1")
	case rerunSetUpFails:
		return []byte("the server did not start\nFAIL\t" + fixturePrefix + pkg + "\t0.010s\nFAIL\n"), fail.New(codeProgram, "go: exit status 1")
	case rerunHasNoGo:
		return nil, &exec.Error{Name: "go", Err: exec.ErrNotFound}
	case rerunFailsPrintingLimit:
		return []byte(ran + timedOutText("TestOfTheChild") + "--- FAIL: " + test + " (0.00s)\nFAIL\n" + cut), fail.New(codeProgram, "go: exit status 1")
	}
	return []byte(ran + "--- FAIL: " + test + " (0.00s)\nFAIL\nFAIL\t" + fixturePrefix + pkg + "\t0.010s\nFAIL\n"), fail.New(codeProgram, "go: exit status 1")
}

func (r *reruns) stream(_ context.Context, _ string, _, _ io.Writer, name string, args ...string) error {
	r.t.Errorf("verdict streamed %s %q, which the test does not answer", name, args)
	return fail.New(codeProgram, "refused")
}

func (r *reruns) blob(_ context.Context, _, rev, file string) ([]byte, error) {
	r.t.Errorf("verdict asked git for %s:%s, which the test does not answer", rev, file)
	return nil, fail.New(codeGit, "refused")
}

// gateJob is a gate job whose tests failed: the config it ran by, the plan
// and the map the plan read, what go test printed, and what each run of a
// test again does.
type gateJob struct {
	t                     *testing.T
	root, config          string
	plan, mapFile, log    string
	programs              *reruns
	stdout, stderr, wrote string
	// env is the job's environment, by variable; nil for none.
	env map[string]string
}

// The tests of the map the gate's plan read, in the package e2e/a.
const (
	// heldPassed passed when the map was recorded, heldFailed failed and
	// heldSkipped skipped itself; the map does not hold heldNot.
	heldPassed  = "TestHeldAsPassed"
	heldFailed  = "TestHeldAsFailed"
	heldSkipped = "TestHeldAsSkipped"
	heldNot     = "TestNotHeld"
)

// effectiveLevels are the levels the gate's plan was judged at.
var effectiveLevels = map[testimpact.RuleID]string{
	testimpact.RuleSometimes: "function", testimpact.RuleStale: "db+came", testimpact.RuleRegistration: "readers+probe",
	testimpact.RuleStartup: "every-linker", testimpact.RuleDeclUses: "transitive",
}

// gatePlan is the plan of the gate's job: of the map of the first commit,
// in shadow at effectiveLevels, the three tests the map holds of e2e/a
// picked, and heldNot not.
func gatePlan() testimpact.Plan {
	return testimpact.Plan{
		Module: "e2e", MapCommit: firstCommit, Mode: testimpact.ModePicked, Tests: 4,
		Picks: []testimpact.Pick{
			{Package: "e2e/a", Name: heldFailed}, {Package: "e2e/a", Name: heldPassed}, {Package: "e2e/a", Name: heldSkipped},
		},
		Levels: &testimpact.PlanLevels{Mode: testimpact.TrustShadow, Scope: testimpact.ScopeModule, Effective: effectiveLevels},
	}
}

// failedLog is what go test prints when the tests named failed in e2e/a.
func failedLog(names ...string) string {
	var log strings.Builder
	log.WriteString("=== RUN   " + heldPassed + "\n")
	for _, name := range names {
		log.WriteString("--- FAIL: " + name + " (0.01s)\n    a_test.go:9: it failed\n")
	}
	log.WriteString("FAIL\nFAIL\t" + fixturePrefix + "e2e/a\t0.020s\nok  \t" + fixturePrefix + "e2e/z\t0.010s\nFAIL\n")
	return log.String()
}

// newGateJob writes the job's config (the fixtures' with the trust section
// given, none for ""), the plan, the map and the log beside a root.
func newGateJob(t *testing.T, trust string, p testimpact.Plan, log string, outcomes map[string][]string) *gateJob {
	t.Helper()
	dir := t.TempDir()
	j := &gateJob{t: t, root: t.TempDir(), config: fixtureConfigFile(t)}
	if trust != "" {
		j.config = shadowConfig(t, trust)
	}
	j.programs = &reruns{t: t, root: j.root, outcomes: outcomes}
	if err := os.MkdirAll(filepath.Join(j.root, "e2e", "a"), 0o755); err != nil {
		t.Fatalf("make the package's directory: %v", err)
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	j.plan = filepath.Join(dir, "e2e.plan.json")
	j.log = filepath.Join(dir, "test.log")
	j.mapFile = writeHeldMap(t, dir, "e2e")
	for file, body := range map[string][]byte{j.plan: data, j.log: []byte(log)} {
		if err := os.WriteFile(file, body, 0o600); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
	}
	return j
}

// writeHeldMap writes into dir the map of module at the first commit that
// the gate's plan read, and returns the file.
func writeHeldMap(t *testing.T, dir, module string) string {
	t.Helper()
	m := testimpact.Build(firstCommit, module, nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: heldPassed, Passed: true}},
		{Test: testimpact.Test{Package: "e2e/a", Name: heldFailed}},
		{Test: testimpact.Test{Package: "e2e/a", Name: heldSkipped, Passed: true, Skipped: true}},
	}, map[string]testimpact.Package{"e2e/a": {}})
	var gz bytes.Buffer
	if err := m.Write(&gz); err != nil {
		t.Fatalf("write the map: %v", err)
	}
	file := filepath.Join(dir, testimpact.Slug(module)+".json.gz")
	if err := os.WriteFile(file, gz.Bytes(), 0o600); err != nil {
		t.Fatalf("write the map: %v", err)
	}
	return file
}

// verdict runs testimpact verdict on the job's files, with the arguments
// given after them, and reads the verdict it wrote.
func (j *gateJob) verdict(args ...string) (verdictFile, error) {
	j.t.Helper()
	j.wrote = filepath.Join(j.t.TempDir(), "e2e.verdict.json")
	all := append([]string{"verdict", "-root", j.root, "-config", j.config, "-plan", j.plan, "-log", j.log, "-map", j.mapFile, "-out", j.wrote}, args...)
	var stdout, stderr bytes.Buffer
	w := world{getenv: func(name string) string { return j.env[name] }, programs: j.programs, clock: clock.NewFake(theDay)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	j.programs.cancel = cancel
	err := command(ctx, all, w, &stdout, &stderr)
	j.stdout, j.stderr = stdout.String(), stderr.String()
	if err != nil {
		return verdictFile{}, err
	}
	return j.kept(), nil
}

// kept is the verdict in the job's file, as the command has written it so
// far.
func (j *gateJob) kept() verdictFile {
	j.t.Helper()
	var v verdictFile
	if err := json.Unmarshal(mustRead(j.t, j.wrote), &v); err != nil {
		j.t.Fatalf("read the verdict: %v", err)
	}
	return v
}

// classes returns each failure's id with its class, picked, and how often
// it ran again.
func classes(v verdictFile) map[string]verdictTest {
	out := map[string]verdictTest{}
	for _, t := range v.Tests {
		t.Why = ""
		out[t.ID] = t
	}
	return out
}

// A failure that passes on a run again is a flake, also where the map
// holds the test as failed: a flake is checked for before an inherited
// failure. A run again that matches no test, skips it or finds no test
// file proves nothing: no flake. Each run again is go test -count=1 -v -run
// '^<name>$' in the test's package, through the command's programs: no
// real go test runs here.
func TestAFailureThatPassesOnARunAgainIsAFlake(t *testing.T) {
	t.Parallel()
	j := newGateJob(t, "", gatePlan(), failedLog(heldFailed, heldPassed, heldNot), map[string][]string{
		"e2e/a " + heldPassed: {rerunFails, rerunPasses},
		"e2e/a " + heldFailed: {rerunPasses},
		"e2e/a " + heldNot:    {rerunMatchesNone, rerunSkips, rerunNoTestFiles},
	})
	v, err := j.verdict("-rerun", "3")
	if err != nil {
		t.Fatalf("verdict: %v\n%s", err, j.stderr)
	}
	want := map[string]verdictTest{
		"e2e/a " + heldFailed: {ID: "e2e/a " + heldFailed, Class: classFlake, Picked: true, Reruns: 1},
		"e2e/a " + heldPassed: {ID: "e2e/a " + heldPassed, Class: classFlake, Picked: true, Reruns: 2},
		"e2e/a " + heldNot:    {ID: "e2e/a " + heldNot, Class: classOwn, Picked: false, Reruns: 3},
	}
	if got := classes(v); !reflect.DeepEqual(got, want) {
		t.Errorf("the classes = %+v, want %+v", got, want)
	}
	run := func(name string) string { return "e2e/a: go test -count=1 -v -run ^" + name + "$ ." }
	wantCalls := []string{run(heldFailed), run(heldPassed), run(heldPassed), run(heldNot), run(heldNot), run(heldNot)}
	if !slices.Equal(j.programs.calls, wantCalls) {
		t.Errorf("the programs started = %q, want %q: each failed test again in its package, up to the first run that passes", j.programs.calls, wantCalls)
	}
	if v.Counts != (verdictCounts{Flake: 2, Own: 1}) || v.Green {
		t.Errorf("counts %+v, green %v, want 2 flakes and 1 own: red", v.Counts, v.Green)
	}
	for _, line := range []string{
		"testimpact: e2e: verdict: in e2e/a: go test -count=1 -v -run '^" + heldFailed + "$' .\n",
		"testimpact: e2e: verdict: FLAKE e2e/a " + heldPassed + ": it passed on run 2 of 3 again\n",
		"testimpact: e2e: verdict: OWN e2e/a " + heldNot + " (not picked): it passed on none of 3 runs again, and the map of " + short(firstCommit) + " does not hold it: new, or never recorded\n",
	} {
		if !strings.Contains(j.stdout, line) {
			t.Errorf("verdict printed\n%s\nwant the line %q", j.stdout, line)
		}
	}
}

// A failure that fails again while the map the plan read holds the test as
// failed, or as skipped, is inherited: no red of the pull request.
func TestAFailureThatFailsAgainWhileTheMapHoldsItAsFailedIsInherited(t *testing.T) {
	t.Parallel()
	j := newGateJob(t, "", gatePlan(), failedLog(heldFailed, heldSkipped), map[string][]string{
		"e2e/a " + heldFailed:  {rerunFails},
		"e2e/a " + heldSkipped: {rerunFails},
	})
	v, err := j.verdict()
	if err != nil {
		t.Fatalf("verdict: %v", err)
	}
	want := map[string]verdictTest{
		"e2e/a " + heldFailed:  {ID: "e2e/a " + heldFailed, Class: classInherited, Picked: true, Reruns: 1},
		"e2e/a " + heldSkipped: {ID: "e2e/a " + heldSkipped, Class: classInherited, Picked: true, Reruns: 1},
	}
	if got := classes(v); !reflect.DeepEqual(got, want) {
		t.Errorf("the classes = %+v, want %+v", got, want)
	}
	if v.Counts != (verdictCounts{Inherited: 2}) || !v.Green {
		t.Errorf("counts %+v, green %v, want 2 inherited: green", v.Counts, v.Green)
	}
	for _, why := range []string{
		"testimpact: e2e: verdict: INHERITED e2e/a " + heldFailed + ": it did not pass again, and the map of " + short(firstCommit) + " holds it as failed\n",
		"testimpact: e2e: verdict: INHERITED e2e/a " + heldSkipped + ": it did not pass again, and the map of " + short(firstCommit) + " holds it as skipped\n",
	} {
		if !strings.Contains(j.stdout, why) {
			t.Errorf("verdict printed\n%s\nwant the line %q", j.stdout, why)
		}
	}
}

// A failure that fails again while the map holds the test as passed is the
// pull request's own: the verdict is red, and the command still ends well.
// The verdict holds the plan's module, map commit and effective levels.
func TestAFailureThatFailsAgainWhileTheMapHoldsItAsPassedIsOwn(t *testing.T) {
	t.Parallel()
	j := newGateJob(t, "", gatePlan(), failedLog(heldPassed), map[string][]string{"e2e/a " + heldPassed: {rerunFails}})
	v, err := j.verdict()
	if err != nil {
		t.Fatalf("verdict of an own red: %v, want success: the job has failed on its own", err)
	}
	want := verdictFile{
		Format: verdictFormat, Module: "e2e", MapCommit: firstCommit, Effective: effectiveLevels, Rerun: 1, Base: testimpact.BaseKnown,
		Tests: []verdictTest{{ID: "e2e/a " + heldPassed, Class: classOwn, Picked: true, Reruns: 1,
			Why: "it did not pass again, and the map of " + short(firstCommit) + " holds it as passed"}},
		Counts: verdictCounts{Own: 1},
	}
	if !reflect.DeepEqual(v, want) {
		t.Errorf("the verdict = %+v, want %+v", v, want)
	}
	if line := "testimpact: e2e: verdict: 1 failed: 1 own, 0 flake, 0 inherited, 0 nontest; red: the pull request's own\n"; !strings.Contains(j.stdout, line) {
		t.Errorf("verdict printed\n%s\nwant the line %q", j.stdout, line)
	}
	// The file as #10 reads it: these keys, by these names.
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(mustRead(t, j.wrote), &keys); err != nil {
		t.Fatalf("read the verdict: %v", err)
	}
	for _, key := range []string{"format", "module", "mapCommit", "effective", "tests", "counts", "green"} {
		if _, ok := keys[key]; !ok {
			t.Errorf("the verdict file holds %s, want the key %q in it", mustRead(t, j.wrote), key)
		}
	}
	var tests []map[string]json.RawMessage
	if err := json.Unmarshal(keys["tests"], &tests); err != nil || len(tests) != 1 {
		t.Fatalf("read the verdict's tests: %v, %d tests, want 1", err, len(tests))
	}
	for _, key := range []string{"id", "class", "picked", "reruns"} {
		if _, ok := tests[0][key]; !ok {
			t.Errorf("a test of the verdict holds %q, want the key %q in it", slices.Sorted(maps.Keys(tests[0])), key)
		}
	}
}

// -rerun 0 with trust.checks.base off runs no test again and asks nothing
// of the base: every failed test is the pull request's own, one the map
// holds as failed too, and the command says that is unsafe; so does its
// help. The config's trust.checks.rerun 0 does the same.
func TestRerunZeroWithBaseOffIsOwnAndTheHelpSaysItIsUnsafe(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, trust string
		args        []string
	}{
		{"-rerun 0", "{checks: {base: off}}", []string{"-rerun", "0"}},
		{"-rerun 0 without the packages' directories", "{checks: {base: off}}", []string{"-rerun", "0", "-root", t.TempDir()}},
		{"trust.checks.rerun 0", "{checks: {rerun: 0, base: off}}", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			j := newGateJob(t, c.trust, gatePlan(), failedLog(heldFailed, heldPassed, heldSkipped), nil)
			v, err := j.verdict(c.args...)
			if err != nil {
				t.Fatalf("verdict: %v", err)
			}
			want := map[string]verdictTest{
				"e2e/a " + heldFailed:  {ID: "e2e/a " + heldFailed, Class: classOwn, Picked: true},
				"e2e/a " + heldPassed:  {ID: "e2e/a " + heldPassed, Class: classOwn, Picked: true},
				"e2e/a " + heldSkipped: {ID: "e2e/a " + heldSkipped, Class: classOwn, Picked: true},
			}
			if got := classes(v); !reflect.DeepEqual(got, want) || v.Rerun != 0 || v.Base != testimpact.BaseOff || v.Green {
				t.Errorf("the classes = %+v, rerun %d, base %s, green %v, want every failure own, red, by rerun 0 and base off", got, v.Rerun, v.Base, v.Green)
			}
			if len(j.programs.calls) != 0 {
				t.Errorf("the programs started = %q, want none", j.programs.calls)
			}
			if !strings.Contains(j.stdout, "every failed test is the pull request's own, flakes and failures inherited from the trunk among them (unsafe)") {
				t.Errorf("verdict printed\n%s\nwant it to say that this is unsafe", j.stdout)
			}
		})
	}
	j := newGateJob(t, "", gatePlan(), "", nil)
	if _, err := j.verdict("-h"); !fail.Has(err, entry.CodeUsage) {
		t.Fatalf("verdict -h: %v, want %s", err, entry.CodeUsage)
	}
	if !regexp.MustCompile(`(?s)-rerun int\s.*0 runs none, and with trust\.checks\.base off every failed test is then the pull request's own: unsafe`).MatchString(j.stderr) {
		t.Errorf("verdict -h printed\n%s\nwant the help of -rerun to say that 0 with trust.checks.base off is unsafe", j.stderr)
	}
}

// A package that failed without naming a test (it did not build, its
// process died, a time limit cut it while a test ran) is nontest, and so is
// an empty log: neither runs again, and neither is the pull request's own
// red.
func TestAPackageFailureWithoutATestNameIsNontestAndSoIsAnEmptyLog(t *testing.T) {
	t.Parallel()
	log := "panic: the server did not start\nFAIL\t" + fixturePrefix + "e2e/a\t0.010s\n" +
		"# " + fixturePrefix + "e2e/b\nb_test.go:3:2: undefined: nothing\nFAIL\t" + fixturePrefix + "e2e/b [build failed]\nFAIL\n" +
		"=== RUN   TestSlow\n" + timedOutText("TestSlow") + "FAIL\t" + fixturePrefix + "e2e/c\t300.010s\nFAIL\n"
	j := newGateJob(t, "", gatePlan(), log, nil)
	v, err := j.verdict()
	if err != nil {
		t.Fatalf("verdict: %v", err)
	}
	want := map[string]verdictTest{
		"e2e/a": {ID: "e2e/a", Class: classNontest, Picked: true},
		"e2e/b": {ID: "e2e/b", Class: classNontest, Picked: false},
		"e2e/c": {ID: "e2e/c", Class: classNontest, Picked: false},
	}
	if got := classes(v); !reflect.DeepEqual(got, want) || v.Counts != (verdictCounts{Nontest: 3}) || !v.Green {
		t.Errorf("the classes = %+v, counts %+v, green %v, want each package nontest, e2e/a picked: green", got, v.Counts, v.Green)
	}
	for _, empty := range []string{"", "\n \n"} {
		j := newGateJob(t, "", gatePlan(), empty, nil)
		v, err := j.verdict()
		if err != nil {
			t.Fatalf("verdict of the log %q: %v", empty, err)
		}
		if want := []verdictTest{{Class: classNontest, Why: "the log is empty: nothing says which test failed"}}; !slices.Equal(v.Tests, want) || v.Counts != (verdictCounts{Nontest: 1}) || !v.Green {
			t.Errorf("the log %q: tests %+v, counts %+v, green %v, want one nontest failure: green", empty, v.Tests, v.Counts, v.Green)
		}
		if !strings.Contains(j.stdout, "testimpact: e2e: verdict: NONTEST the log: the log is empty") {
			t.Errorf("verdict of the log %q printed\n%s\nwant the nontest line", empty, j.stdout)
		}
	}
	if len(j.programs.calls) != 0 {
		t.Errorf("the programs started = %q, want none", j.programs.calls)
	}
}

// A failure of a test the plan did not pick is classified as any other,
// with picked false; in a plan of every test, every test was picked.
func TestAFailureOfATestThePlanDidNotPickIsClassifiedWithPickedFalse(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{testimpact.ModePicked, testimpact.ModeEmpty, testimpact.ModeFull} {
		p := gatePlan()
		p.Mode = mode
		if mode != testimpact.ModePicked {
			p.Picks = nil
		}
		j := newGateJob(t, "", p, failedLog(heldNot, heldFailed), map[string][]string{
			"e2e/a " + heldNot:    {rerunFails},
			"e2e/a " + heldFailed: {rerunFails},
		})
		v, err := j.verdict()
		if err != nil {
			t.Fatalf("verdict: %v", err)
		}
		want := map[string]verdictTest{
			"e2e/a " + heldNot:    {ID: "e2e/a " + heldNot, Class: classOwn, Picked: mode == testimpact.ModeFull, Reruns: 1},
			"e2e/a " + heldFailed: {ID: "e2e/a " + heldFailed, Class: classInherited, Picked: mode != testimpact.ModeEmpty, Reruns: 1},
		}
		if got := classes(v); !reflect.DeepEqual(got, want) {
			t.Errorf("a plan %s: the classes = %+v, want %+v", mode, got, want)
		}
		notPicked := strings.Contains(j.stdout, "OWN e2e/a "+heldNot+" (not picked): it did not pass again, and the map of "+short(firstCommit)+" does not hold it")
		if notPicked == (mode == testimpact.ModeFull) {
			t.Errorf("a plan %s: verdict printed\n%s\nwant the own line of %s to say (not picked): %v", mode, j.stdout, heldNot, mode != testimpact.ModeFull)
		}
	}
}

// verdict fails only for an input it cannot read, or one that does not
// fit: a map that is not the one the plan read. A plan that read no map
// asks nothing of a map and makes no failure inherited.
func TestVerdictFailsOnlyForAnInputItCannotRead(t *testing.T) {
	t.Parallel()
	j := newGateJob(t, "", gatePlan(), failedLog(heldFailed), map[string][]string{"e2e/a " + heldFailed: {rerunFails}})
	for _, c := range []struct {
		name string
		args []string
		code fail.Code
	}{
		{"no log", []string{"-log", filepath.Join(t.TempDir(), "none.log")}, codeRead},
		{"no plan", []string{"-plan", filepath.Join(t.TempDir(), "none.json")}, codeRead},
		{"no map file", []string{"-map", filepath.Join(t.TempDir(), "none.json.gz")}, codeRead},
		{"no map", []string{"-map", ""}, entry.CodeUsage},
		{"a map of another module", []string{"-map", writeHeldMap(t, t.TempDir(), "libs/other")}, entry.CodeUsage},
		{"a negative count", []string{"-rerun", "-1"}, entry.CodeUsage},
		{"no -out", []string{"-out", ""}, entry.CodeUsage},
		{"a root that is not the workspace's", []string{"-root", t.TempDir()}, codeRead},
	} {
		if _, err := j.verdict(c.args...); !fail.Has(err, c.code) {
			t.Errorf("%s: verdict: %v, want %s", c.name, err, c.code)
		}
		if _, err := os.Stat(j.wrote); err == nil {
			t.Errorf("%s: verdict wrote %s, want no verdict", c.name, j.wrote)
		}
	}
	other := newGateJob(t, "", gatePlan(), "", nil)
	p := gatePlan()
	p.MapCommit = secondCommit
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if err := os.WriteFile(other.plan, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if _, err := other.verdict(); !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), "the plan read the map of e2e at "+short(secondCommit)) {
		t.Errorf("a map of another commit than the plan's: %v, want %s naming both", err, entry.CodeUsage)
	}

	// The plan read no map: nothing is inherited, and the map is not read.
	none := gatePlan()
	none.MapCommit, none.Mode, none.Picks = "", testimpact.ModeFull, nil
	j = newGateJob(t, "", none, failedLog(heldFailed), map[string][]string{"e2e/a " + heldFailed: {rerunFails}})
	v, err := j.verdict("-map", filepath.Join(t.TempDir(), "none.json.gz"))
	if err != nil {
		t.Fatalf("verdict of a plan without a map: %v", err)
	}
	if v.Problem != "the plan read no map" || len(v.Tests) != 1 || v.Tests[0].Class != classOwn || v.Tests[0].Why != "it did not pass again, and nothing says how it ended on the base" {
		t.Errorf("a plan without a map: %+v, want the failure own and the problem said", v)
	}
	if !strings.Contains(j.stdout, "testimpact: e2e: verdict: no failed test is inherited: the plan read no map\n") {
		t.Errorf("verdict printed\n%s\nwant the problem", j.stdout)
	}
}

// A time limit around the command stops it while the failed tests run
// again. The answers it had stay: a test that passed again is a flake, one
// that failed as often as it was to run again is the pull request's own, and
// one the map holds as failed or skipped is inherited with or without a run.
// Any other test, one of its runs cut or never started, is not judged: it is
// not the pull request's own, and the verdict is not green. No further test
// starts, and the command fails, since its verdict is not whole.
func TestAStoppedVerdictKeepsTheAnswersItHad(t *testing.T) {
	t.Parallel()
	const passes, fails = "TestAPasses", "TestBFails"
	cutPackage := "=== RUN   TestSlow\n" + timedOutText("TestSlow") + "FAIL\t" + fixturePrefix + "e2e/b\t300.010s\nFAIL\n"
	of := func(name, class string, picked bool, reruns int) verdictTest {
		return verdictTest{ID: "e2e/a " + name, Class: class, Picked: picked, Reruns: reruns}
	}
	noAnswer := "no run of it again came to its end, and the map of " + short(firstCommit)
	for _, c := range []struct {
		name     string
		args     []string
		log      string
		outcomes map[string][]string
		want     []verdictTest
		counts   verdictCounts
		says     []string
	}{
		{
			name:     "half of the tests have an answer",
			log:      failedLog(passes, fails, heldFailed, heldPassed, heldSkipped, heldNot) + cutPackage,
			outcomes: map[string][]string{"e2e/a " + passes: {rerunPasses}, "e2e/a " + fails: {rerunFails}, "e2e/a " + heldFailed: {rerunFails}, "e2e/a " + heldPassed: {rerunCancels}},
			want: []verdictTest{
				of(passes, classFlake, false, 1), of(fails, classOwn, false, 1), of(heldFailed, classInherited, true, 1),
				of(heldPassed, classUnjudged, true, 1), of(heldSkipped, classInherited, true, 0), of(heldNot, classUnjudged, false, 0),
				{ID: "e2e/b", Class: classNontest},
			},
			counts: verdictCounts{Own: 1, Flake: 1, Inherited: 2, Nontest: 1, Unjudged: 2},
			says: []string{
				"UNJUDGED e2e/a " + heldPassed + ": " + noAnswer + " holds it as passed\n",
				"INHERITED e2e/a " + heldSkipped + ": " + noAnswer + " holds it as skipped\n",
				"UNJUDGED e2e/a " + heldNot + " (not picked): " + noAnswer + " does not hold it: new, or never recorded\n",
				"7 failed: 1 own, 1 flake, 2 inherited, 1 nontest, 2 unjudged; red: the pull request's own\n",
			},
		},
		{
			name:     "each answer it had is a flake",
			log:      failedLog(passes, heldPassed, heldNot),
			outcomes: map[string][]string{"e2e/a " + passes: {rerunPasses}, "e2e/a " + heldPassed: {rerunCancels}},
			want:     []verdictTest{of(passes, classFlake, false, 1), of(heldPassed, classUnjudged, true, 1), of(heldNot, classUnjudged, false, 0)},
			counts:   verdictCounts{Flake: 1, Unjudged: 2},
			says:     []string{"3 failed: 0 own, 1 flake, 0 inherited, 0 nontest, 2 unjudged; neither red nor green: an unjudged test may be the pull request's own\n"},
		},
		{
			name:     "the last answer came with the stop",
			log:      failedLog(heldPassed, heldNot),
			outcomes: map[string][]string{"e2e/a " + heldPassed: {rerunPassesAtTheStop}},
			want:     []verdictTest{of(heldPassed, classFlake, true, 1), of(heldNot, classUnjudged, false, 0)},
			counts:   verdictCounts{Flake: 1, Unjudged: 1},
			says:     []string{"FLAKE e2e/a " + heldPassed + ": it passed on run 1 of 1 again\n"},
		},
		{
			name:     "no test has an answer",
			log:      failedLog(heldPassed, heldNot) + cutPackage,
			outcomes: map[string][]string{"e2e/a " + heldPassed: {rerunCancels}},
			want:     []verdictTest{of(heldPassed, classUnjudged, true, 1), of(heldNot, classUnjudged, false, 0), {ID: "e2e/b", Class: classNontest}},
			counts:   verdictCounts{Nontest: 1, Unjudged: 2},
			says:     []string{"3 failed: 0 own, 0 flake, 0 inherited, 1 nontest, 2 unjudged; neither red nor green: an unjudged test may be the pull request's own\n"},
		},
		{
			name:     "a test that failed all of its three runs again, and one that failed the first",
			args:     []string{"-rerun", "3"},
			log:      failedLog(fails, heldPassed),
			outcomes: map[string][]string{"e2e/a " + fails: {rerunFails, rerunFails, rerunFails}, "e2e/a " + heldPassed: {rerunFails, rerunCancels}},
			want:     []verdictTest{of(fails, classOwn, false, 3), of(heldPassed, classUnjudged, true, 2)},
			counts:   verdictCounts{Own: 1, Unjudged: 1},
			says: []string{
				"OWN e2e/a " + fails + " (not picked): it passed on none of 3 runs again, and the map of " + short(firstCommit) + " does not hold it: new, or never recorded\n",
				"UNJUDGED e2e/a " + heldPassed + ": of 3 runs of it again 1 came to an end, and it passed on none, and the map of " + short(firstCommit) + " holds it as passed\n",
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			j := newGateJob(t, "", gatePlan(), c.log, c.outcomes)
			runs := 0
			for _, outcomes := range c.outcomes {
				runs += len(outcomes)
			}
			_, err := j.verdict(c.args...)
			if !fail.Has(err, codeProgram) || !strings.Contains(err.Error(), "context canceled") {
				t.Fatalf("verdict: %v, want %s: it was stopped", err, codeProgram)
			}
			v := j.kept()
			want := map[string]verdictTest{}
			for _, test := range c.want {
				want[test.ID] = test
			}
			if got := classes(v); !reflect.DeepEqual(got, want) {
				t.Errorf("the classes = %+v, want %+v", got, want)
			}
			if v.Counts != c.counts || v.Green {
				t.Errorf("counts %+v, green %v, want %+v, not green", v.Counts, v.Green, c.counts)
			}
			if len(j.programs.calls) != runs {
				t.Errorf("the programs started = %q, want %d: none after the stop", j.programs.calls, runs)
			}
			if got := strings.Count(j.stdout, ": go test -count=1 "); got != runs {
				t.Errorf("verdict printed %d calls of go test, want the %d it made\n%s", got, runs, j.stdout)
			}
			for _, says := range c.says {
				if line := "testimpact: e2e: verdict: " + says; !strings.Contains(j.stdout, line) {
					t.Errorf("verdict printed\n%s\nwant the line %q", j.stdout, line)
				}
			}
		})
	}
}

// What ends the command without a word, a kill or the end of its machine,
// leaves the file as it was while a test ran again: it holds the answers
// had by then, and each other test as not judged, from the first run on. A
// test that failed the first of its two runs again has no answer yet.
func TestTheVerdictHoldsTheAnswersSoFarWhileATestRunsAgain(t *testing.T) {
	t.Parallel()
	j := newGateJob(t, "", gatePlan(), failedLog(heldFailed, heldPassed, heldNot), map[string][]string{
		"e2e/a " + heldFailed: {rerunPasses},
		"e2e/a " + heldPassed: {rerunFails, rerunPasses},
		"e2e/a " + heldNot:    {rerunFails, rerunFails},
	})
	var during []string
	j.programs.running = func(id string) {
		v := j.kept()
		var classes []string
		for _, test := range v.Tests {
			classes = append(classes, test.Class)
		}
		held := strings.Join(classes, " ")
		during = append(during, held)
		if v.Green || v.Counts.Unjudged != strings.Count(held, classUnjudged) {
			t.Errorf("while %s runs again the file has counts %+v, green %v, want its unjudged tests counted, not green", id, v.Counts, v.Green)
		}
	}
	v, err := j.verdict("-rerun", "2")
	if err != nil {
		t.Fatalf("verdict: %v", err)
	}
	want := []string{"inherited unjudged unjudged", "flake unjudged unjudged", "flake unjudged unjudged", "flake flake unjudged", "flake flake unjudged"}
	if !slices.Equal(during, want) {
		t.Errorf("while each test ran again the file held %q, want %q", during, want)
	}
	if v.Counts != (verdictCounts{Own: 1, Flake: 2}) {
		t.Errorf("counts %+v at the end, want 1 own and 2 flakes", v.Counts)
	}
}

// A stop that leaves no failed test without its class is no failure: the
// verdict is whole. Here the map says that the last test was red before.
func TestAStoppedVerdictThatIsWholeIsNoFailure(t *testing.T) {
	t.Parallel()
	j := newGateJob(t, "", gatePlan(), failedLog(heldFailed), map[string][]string{"e2e/a " + heldFailed: {rerunCancels}})
	v, err := j.verdict()
	if err != nil || !v.Green || v.Counts != (verdictCounts{Inherited: 1}) {
		t.Errorf("verdict: %v, counts %+v, green %v, want success and 1 inherited: green", err, v.Counts, v.Green)
	}
}

// A run again that was cut is no answer of the test: go test's own time
// limit or the system ended its process, which names no failed test then, a
// signal ended go test before the command knew that it is stopped, or the
// test never began. The test still runs again as often as it may, for a run
// that passes makes it a flake; without one it is not judged, whatever its
// other runs say. What failed by itself failed: a test whose output holds
// the limit of another, and one whose process died.
func TestARunAgainThatWasCutIsNoAnswer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name       string
		runs       []string
		class, why string
	}{
		{"go test's limit cuts each run", []string{rerunTimesOut, rerunTimesOut}, classUnjudged, "no run of it again came to its end"},
		{"a signal ends each run", []string{rerunIsKilled, rerunIsKilled}, classUnjudged, "no run of it again came to its end"},
		{"the limit cuts each run in the middle of a line", []string{rerunTimesOutMidLine, rerunTimesOutMidLine}, classUnjudged, "no run of it again came to its end"},
		{"go test ends each run's process after the limit", []string{rerunOutlivesLimit, rerunOutlivesLimit}, classUnjudged, "no run of it again came to its end"},
		{"the system kills each run's process", []string{rerunIsOutOfMemory, rerunIsOutOfMemory}, classUnjudged, "no run of it again came to its end"},
		{"its package does not build", []string{rerunDoesNotBuild, rerunDoesNotBuild}, classUnjudged, "no run of it again came to its end"},
		{"its package's set-up fails", []string{rerunSetUpFails, rerunSetUpFails}, classUnjudged, "no run of it again came to its end"},
		{"the go command does not start", []string{rerunHasNoGo, rerunHasNoGo}, classUnjudged, "no run of it again came to its end"},
		{"it passes after a run that was cut", []string{rerunTimesOut, rerunPasses}, classFlake, "it passed on run 2 of 2 again"},
		{"it fails after a run that was cut", []string{rerunTimesOut, rerunFails}, classUnjudged, "of 2 runs of it again 1 came to an end, and it passed on none"},
		{"it fails before a run that was cut", []string{rerunFails, rerunIsKilled}, classUnjudged, "of 2 runs of it again 1 came to an end, and it passed on none"},
		{"it fails and prints the limit of a test it ran", []string{rerunFailsPrintingLimit, rerunFailsPrintingLimit}, classOwn, "it passed on none of 2 runs again"},
		{"its process dies by itself", []string{rerunDies, rerunDies}, classOwn, "it passed on none of 2 runs again"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			j := newGateJob(t, "", gatePlan(), failedLog(heldPassed), map[string][]string{"e2e/a " + heldPassed: c.runs})
			v, err := j.verdict("-rerun", "2")
			if err != nil {
				t.Fatalf("verdict: %v, want success: nothing stopped the command", err)
			}
			if len(v.Tests) != 1 || v.Tests[0].Class != c.class || v.Tests[0].Reruns != 2 || !strings.HasPrefix(v.Tests[0].Why, c.why) {
				t.Errorf("the tests = %+v, want %s after 2 runs: %s", v.Tests, c.class, c.why)
			}
			if green := c.class == classFlake; v.Green != green {
				t.Errorf("green %v, want %v", v.Green, green)
			}
		})
	}
}

// A failure of a package of another module is that module's verdict's: it
// does not run again here, and is no red of this one.
func TestAFailureOfAnotherModuleIsNotJudged(t *testing.T) {
	t.Parallel()
	log := failedLog(heldPassed) + "--- FAIL: TestElsewhere (0.00s)\nFAIL\nFAIL\t" + fixturePrefix + "libs/other\t0.010s\n" +
		"--- FAIL: TestBeside (0.00s)\nFAIL\nFAIL\t" + fixturePrefix + "e2e2/a\t0.010s\n"
	j := newGateJob(t, "", gatePlan(), log, map[string][]string{"e2e/a " + heldPassed: {rerunPasses}})
	v, err := j.verdict()
	if err != nil {
		t.Fatalf("verdict: %v", err)
	}
	if want := map[string]verdictTest{"e2e/a " + heldPassed: {ID: "e2e/a " + heldPassed, Class: classFlake, Picked: true, Reruns: 1}}; !reflect.DeepEqual(classes(v), want) {
		t.Errorf("the classes = %+v, want %+v alone", classes(v), want)
	}
	for _, other := range []string{"libs/other TestElsewhere", "e2e2/a TestBeside"} {
		if line := "testimpact: e2e: verdict: " + other + " is not of the module: not judged here\n"; !strings.Contains(j.stdout, line) {
			t.Errorf("verdict printed\n%s\nwant the line %q", j.stdout, line)
		}
	}
}

// Each run again is built as the gate builds the tests: with the config's
// build tags.
func TestARunAgainTakesTheConfigsBuildTags(t *testing.T) {
	t.Parallel()
	j := newGateJob(t, "", gatePlan(), failedLog(heldPassed), map[string][]string{"e2e/a " + heldPassed: {rerunPasses}})
	j.config = filepath.Join(t.TempDir(), "tags.testimpact.yaml")
	if err := os.WriteFile(j.config, []byte(strings.Replace(fixtureConfigText, "build: {constraints: gate}", "build: {constraints: gate, tags: [integration, slow]}", 1)), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	if _, err := j.verdict(); err != nil {
		t.Fatalf("verdict: %v", err)
	}
	if want := []string{"e2e/a: go test -count=1 -v -tags=integration,slow -run ^" + heldPassed + "$ ."}; !slices.Equal(j.programs.calls, want) {
		t.Errorf("the programs started = %q, want %q", j.programs.calls, want)
	}
}

// A failure of a variant's pass runs again in that pass: with the
// variant's build tags beside the config's, in the job's environment, which
// must set the variant's variables.
func TestARunAgainOfAVariantsPlanTakesTheVariantsTags(t *testing.T) {
	t.Parallel()
	p := gatePlan()
	p.Variant = "proxy"
	j := newGateJob(t, "", p, failedLog(heldPassed), map[string][]string{"e2e/a " + heldPassed: {rerunPasses}})
	j.config = filepath.Join(t.TempDir(), "variants.testimpact.yaml")
	text := strings.Replace(fixtureConfigText, "build: {constraints: gate}", "build: {constraints: gate, tags: [integration]}", 1) + variantsConfigText[len(fixtureConfigText):]
	if err := os.WriteFile(j.config, []byte(text), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	if _, err := j.verdict(); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("verdict of the variant's plan without its variable: %v, want %s", err, entry.CodeUsage)
	}
	j.env = map[string]string{"EXAMPLE_PROXY_URL": "the-proxy-address"}
	if _, err := j.verdict(); err != nil {
		t.Fatalf("verdict: %v", err)
	}
	if want := []string{"e2e/a: go test -count=1 -v -tags=integration,viaproxy -run ^" + heldPassed + "$ ."}; !slices.Equal(j.programs.calls, want) {
		t.Errorf("the programs started = %q, want %q", j.programs.calls, want)
	}
}

// selections reads a verdict kept beside a plan in the gate's selection
// artifact into that plan's selection, whether the archive holds it before
// or after the plan, and an artifact without one reads as it did, with no
// verdict. A verdict of another map commit than the plan's is not the
// plan's, and one that does not read or is of another format is passed
// over: the plan is read all the same.
func TestSelectionsReadAVerdictBesideItsPlanAndAnArtifactWithoutOne(t *testing.T) {
	t.Parallel()
	var fixture verdictFile
	if err := json.Unmarshal(recordedFile(t, "e2e.verdict.json"), &fixture); err != nil {
		t.Fatalf("read the fixture's verdict: %v", err)
	}
	for _, c := range []struct {
		name    string
		beside  []string
		verdict bool
	}{
		{"no verdict", nil, false},
		{"a verdict after the plan", []string{"e2e.verdict.json"}, true},
		{"a verdict before the plan", []string{"e2e.verdict.json", "e2e.plan.json"}, true},
		{"a verdict of another map commit", []string{"other-map.verdict.json"}, false},
		{"a verdict of another format", []string{"format-2.verdict.json"}, false},
		{"a verdict that does not read", []string{"broken.verdict.json"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var asked []string
			server := gitHubOfLanding(t, &asked, c.beside...)
			r := newClone(t)
			r.log = trunkLog
			dir := t.TempDir()
			planOfEveryTest(t, dir, recordingPlan{Plan: testimpact.Plan{Module: "e2e", Tests: 240}, afterMerge: afterMerge{Since: landedBefore}})
			out := filepath.Join(dir, "selections.json")
			if err := r.withGitHub(io.Discard, "selections", "-root", r.root, "-repo", "owner/repo", "-api", server.URL, "-dir", dir, "-most", "2", "-out", out); err != nil {
				t.Fatalf("selections: %v", err)
			}
			var read selectionsRead
			if err := json.Unmarshal(mustRead(t, out), &read); err != nil {
				t.Fatalf("read the selections: %v", err)
			}
			if len(read.Landings) != 2 || read.Landings[0].Problem != "" {
				t.Fatalf("the landings = %+v, want #22 read", read.Landings)
			}
			e2e := read.Landings[0].Selections["e2e"]
			if len(e2e.Picks) != 23 || e2e.MapCommit != fixture.MapCommit {
				t.Errorf("what run 9000000001 selected of e2e = %+v, want its 23 picks", e2e)
			}
			switch {
			case !c.verdict && e2e.Verdict != nil:
				t.Errorf("the selection holds the verdict %+v, want none", e2e.Verdict)
			case c.verdict && (e2e.Verdict == nil || !reflect.DeepEqual(*e2e.Verdict, fixture)):
				t.Errorf("the selection holds %+v, want %+v", e2e.Verdict, fixture)
			}
		})
	}
}

// Every subcommand has a row in the README's command table, verdict among
// them.
func TestTheReadmeCommandTableNamesEverySubcommand(t *testing.T) {
	t.Parallel()
	readme := string(mustRead(t, filepath.Join("..", "..", "README.md")))
	for _, name := range strings.FieldsFunc(subcommands, func(r rune) bool { return r == ',' || r == ' ' }) {
		if name == "or" {
			continue
		}
		if !strings.Contains(readme, "\n| `"+name+" ") && !strings.Contains(readme, "\n| `"+name+"`") {
			t.Errorf("the README's command table has no row of %s", name)
		}
	}
	if !strings.Contains(readme, "\n| `verdict -plan <plan> -log <file> -map <map> -out <file>` |") {
		t.Errorf("the README's command table has no row of verdict as it is called")
	}
}
