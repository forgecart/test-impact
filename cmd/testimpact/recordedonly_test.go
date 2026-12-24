// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// sigpipeTail is what the recorder prints of a test whose child of its
// own test binary, built with coverage, wrote a warning about GOCOVERDIR
// to the standard error the test had closed, and died of SIGPIPE in place
// of ending with its own code. go test builds the binary without coverage:
// there the child writes nothing, and the test passes.
const sigpipeTail = "testimpact: e2e/a TestBroken failed when recorded:\n" +
	"=== RUN   TestBroken\n" +
	"    child_test.go:41: the exit code: got -1, want 1 (-1 is an end by a signal)\n" +
	"--- FAIL: TestBroken (0.21s)\n"

// backstopRun is a recording of every test of e2e after two landings, #101
// and #102, whose gate runs picked none of its tests, held against them by
// backstop: each failed test was left out by both, and would be a MISS.
type backstopRun struct {
	*attributionRun
	tests string
}

func newBackstopRun(t *testing.T, failed ...string) *backstopRun {
	t.Helper()
	r := &backstopRun{attributionRun: newAttributionRun(t, 2, failed...)}
	names := []string{`"TestPasses"`}
	for _, id := range r.done.Failed {
		_, name, _ := strings.Cut(id, " ")
		names = append(names, `"`+name+`"`)
	}
	r.tests = filepath.Join(t.TempDir(), "tests.json")
	if err := os.WriteFile(r.tests, []byte(`{"e2e/a": [`+strings.Join(names, ", ")+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return r
}

// backstop runs backstop of the recording with more arguments, and returns
// what it printed, the summary and its error.
func (r *backstopRun) backstop(more ...string) (printed, summary string, err error) {
	r.t.Helper()
	files := r.files()
	at := func(flag string) string { return files[slices.Index(files, flag)+1] }
	file := filepath.Join(r.t.TempDir(), "summary.md")
	args := append([]string{"backstop", "-root", r.w.root, "-config", r.config, "-plan", at("-plan"), "-recorded", at("-recorded"), "-tests", r.tests, "-selections", at("-selections"), "-summary", file}, more...)
	var stdout bytes.Buffer
	w := world{getenv: func(string) string { return "" }, programs: r.w, clock: r.w.clock}
	err = command(context.Background(), args, w, &stdout, io.Discard)
	text, _ := os.ReadFile(file)
	return stdout.String(), string(text), err
}

func warningLines(printed string) []string {
	var lines []string
	for line := range strings.Lines(printed) {
		if strings.HasPrefix(line, "::warning") {
			lines = append(lines, strings.TrimSuffix(line, "\n"))
		}
	}
	return lines
}

// A failed test that the gate left out, and that fails only under the
// recorder: it passes under go test -run twice at the recording's commit,
// as the gate runs it, and fails again under the recorder. It is no MISS:
// a warning names it with what the recorder printed, it is counted apart,
// and the step is not red for it. It is no pass either: the warning says
// that the map holds it as failed when recorded.
func TestAFailureOnlyTheRecordingMakesIsNoMiss(t *testing.T) {
	t.Parallel()
	r := newBackstopRun(t)
	r.w.atHead[broken] = rerunPasses
	r.w.recorder[broken] = []string{rerunFails}
	r.w.recorderSays = map[string]string{broken: sigpipeTail}
	printed, summary, err := r.backstop()
	if err != nil {
		t.Fatalf("backstop: %v, want no MISS\n%s", err, printed)
	}
	head := short(r.w.head)
	if want := []string{"git rev-parse HEAD", "go test " + head + " " + broken, "go test " + head + " " + broken, "record " + head + " " + broken}; !slices.Equal(r.w.calls, want) {
		t.Errorf("runs %q, want %q: go test -run twice, then the recorder once", r.w.calls, want)
	}
	if got := errorLines(printed); len(got) != 0 {
		t.Errorf("error lines %q, want none", got)
	}
	warnings := warningLines(printed)
	said := "::warning title=Failed only when recorded::e2e: " + broken + " failed only when recorded, not a miss: it passed under go test -run 2 times at " + head +
		", and failed again under the recorder. The gate selected it for none of the pull requests of the push: #102, #101. The map holds it as failed when recorded, so every plan selects it. What the run again under the recorder printed last:%0A"
	if len(warnings) != 1 || !strings.HasPrefix(warnings[0], said) || !strings.Contains(warnings[0], commandData("got -1, want 1 (-1 is an end by a signal)\n--- FAIL: TestBroken")) {
		t.Errorf("warning lines %q, want one that starts %q and holds what the recorder printed", warnings, said)
	}
	if want := "held against what the gate's merge-queue runs selected: 0 MISS, 0 failed though selected, 0 not judged, 1 failed only when recorded\n"; !strings.Contains(printed, want) {
		t.Errorf("printed\n%s\nwant %q", printed, want)
	}
	if !strings.Contains(summary, "**MISS: 0**") || !strings.Contains(summary, "not judged: 0, 1 failed only when recorded.") ||
		!strings.Contains(summary, "- failed only when recorded, not a miss: `"+broken+"`: it passed under go test -run 2 times") || !strings.Contains(summary, "  ```\n  testimpact: e2e/a TestBroken failed when recorded:\n") {
		t.Errorf("summary\n%s\nwant MISS: 0 and the test named apart, with what the recorder printed", summary)
	}

	// Held against its own plan (no -selections): the same.
	r = newBackstopRun(t)
	r.w.atHead[broken] = rerunPasses
	r.w.recorder[broken] = []string{rerunFails}
	r.plan.Instead = &testimpact.Instead{Since: mapBeforeCommit, Mode: testimpact.ModeEmpty}
	files := r.files()
	at := func(flag string) string { return files[slices.Index(files, flag)+1] }
	var stdout bytes.Buffer
	w := world{getenv: func(string) string { return "" }, programs: r.w, clock: r.w.clock}
	err = command(context.Background(), []string{"backstop", "-root", r.w.root, "-config", r.config, "-plan", at("-plan"), "-recorded", at("-recorded"), "-tests", r.tests}, w, &stdout, io.Discard)
	if err != nil || !strings.Contains(stdout.String(), "; 0 MISS, 1 failed only when recorded\n") || len(warningLines(stdout.String())) != 1 || strings.Contains(stdout.String(), "testimpact: MISS") {
		t.Errorf("backstop against its own plan: %v\n%s\nwant 0 MISS, and the test failed only when recorded", err, stdout.String())
	}
}

// A real MISS stays one. Each case runs the left-out failed test again, and
// something says it may be the test's own failure, or nothing can tell:
// the MISS, its error line and the red step are as before, and a line says
// why it stays a MISS.
func TestAMissStaysOneUnlessOnlyTheRecordingFails(t *testing.T) {
	t.Parallel()
	head := short(landingCommit(1))
	for _, c := range []struct {
		name string
		set  func(r *backstopRun)
		args []string
		// runs are the runs again, why the line that says why it stays a
		// MISS.
		runs []string
		why  string
	}{
		{
			name: "it fails under go test",
			runs: []string{"git rev-parse HEAD", "go test " + head + " " + broken},
			why:  broken + " stays a MISS: under go test -run at " + head + " it failed: a failure of the test, not of the recording",
		},
		{
			name: "go test passes, then fails",
			set:  func(r *backstopRun) { r.w.headRuns = map[string][]string{broken: {rerunPasses, rerunFails}} },
			runs: []string{"git rev-parse HEAD", "go test " + head + " " + broken, "go test " + head + " " + broken},
			why:  broken + " stays a MISS: under go test -run at " + head + " it passed, then failed on run 2: it is not steady outside the recorder either",
		},
		{
			name: "go test skips it",
			set:  func(r *backstopRun) { r.w.atHead[broken] = rerunSkips },
			runs: []string{"git rev-parse HEAD", "go test " + head + " " + broken},
			why:  broken + " stays a MISS: under go test -run at " + head + " it did not run (not run): a failure of the test, not of the recording",
		},
		{
			name: "it passes under the recorder again",
			set: func(r *backstopRun) {
				r.w.atHead[broken] = rerunPasses
				r.w.recorder[broken] = []string{rerunPasses}
			},
			runs: []string{"git rev-parse HEAD", "go test " + head + " " + broken, "go test " + head + " " + broken, "record " + head + " " + broken},
			why:  broken + " stays a MISS: it passed under go test -run 2 times at " + head + ", and under the recorder again too: a flake",
		},
		{
			name: "the budget ends before the recorder",
			set: func(r *backstopRun) {
				r.w.atHead[broken] = rerunPasses
				r.w.takes = 6 * time.Minute
			},
			runs: []string{"git rev-parse HEAD", "go test " + head + " " + broken, "go test " + head + " " + broken},
			why:  broken + " stays a MISS: it passed under go test -run 2 times, and the budget of 10m0s ended before it ran again under the recorder",
		},
		{
			name: "the root is at another commit",
			set:  func(r *backstopRun) { r.w.head = sideCommit },
			runs: []string{"git rev-parse HEAD"},
			why:  "no test that would be a MISS runs again: the root is at " + short(sideCommit) + ", the recording of " + head + ": each stays a MISS",
		},
		{
			name: "-confirm 0",
			set:  func(r *backstopRun) { r.w.atHead[broken] = rerunPasses },
			args: []string{"-confirm", "0"},
			why:  "no test that would be a MISS runs again (-confirm 0, -confirm-budget 10m0s): each stays a MISS",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newBackstopRun(t)
			if c.set != nil {
				c.set(r)
			}
			printed, summary, err := r.backstop(c.args...)
			if !fail.Has(err, codeFailed) {
				t.Errorf("backstop: %v, want %s", err, codeFailed)
			}
			if !slices.Equal(r.w.calls, c.runs) {
				t.Errorf("runs %q, want %q", r.w.calls, c.runs)
			}
			miss := "::error title=Missed by the selection::MISS e2e: " + broken + " failed after the merge, and the gate selected it for none of the pull requests of the push: #102, #101."
			if got := errorLines(printed); len(got) != 1 || !strings.HasPrefix(got[0], miss) {
				t.Errorf("error lines %q, want the one MISS %q", got, miss)
			}
			if got := warningLines(printed); len(got) != 0 {
				t.Errorf("warning lines %q, want none", got)
			}
			if !strings.Contains(printed, "testimpact: e2e: backstop: "+c.why+"\n") || !strings.Contains(printed, ": 1 MISS, 0 failed though selected, 0 not judged\n") {
				t.Errorf("printed\n%s\nwant 1 MISS, and %q", printed, c.why)
			}
			if !strings.Contains(summary, "**MISS: 1**") {
				t.Errorf("summary\n%s\nwant MISS: 1", summary)
			}
		})
	}
}

// Only -confirm tests run again; the others stay a MISS, named.
func TestOnlyConfirmFailedTestsRunAgain(t *testing.T) {
	t.Parallel()
	const also = "e2e/a TestAlsoBroken"
	r := newBackstopRun(t, broken, also)
	for _, id := range []string{broken, also} {
		r.w.atHead[id] = rerunPasses
		r.w.recorder[id] = []string{rerunFails}
	}
	printed, _, err := r.backstop("-confirm", "1")
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "1 tests failed that the selection had not picked: "+broken) {
		t.Errorf("backstop -confirm 1: %v, want %s for %s alone", err, codeFailed, broken)
	}
	head := short(r.w.head)
	if want := []string{"git rev-parse HEAD", "go test " + head + " " + also, "go test " + head + " " + also, "record " + head + " " + also}; !slices.Equal(r.w.calls, want) {
		t.Errorf("runs %q, want %q: the first in order alone", r.w.calls, want)
	}
	if want := "testimpact: e2e: backstop: 1 more tests that would be a MISS do not run again (-confirm 1): each stays a MISS: " + broken + "\n"; !strings.Contains(printed, want) || len(errorLines(printed)) != 1 || len(warningLines(printed)) != 1 {
		t.Errorf("printed\n%s\nwant %q, one MISS and one warning", printed, want)
	}
}
