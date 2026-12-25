// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// A failure of the recording, not of the test. A test that failed in the
// recording of every test and that the selection had left out is a MISS
// only where the test itself fails: the recording builds each test binary
// with coverage and runs each test in a process of its own, and a test can
// fail there alone (a child of its own binary that writes a coverage
// warning to a closed standard error, say) while go test, as the gate runs
// it, passes. Before backstop counts such a test as a MISS it runs it again
// at the recording's commit, in the clone the recording was made from:
//
//  1. go test -run of it alone in its package, as the gate runs it, up to
//     confirmPlainRuns times. A run that fails, skips it or does not run it
//     ends the check: the test stays a MISS.
//  2. When each of those passed, once under the recorder (record -plan of
//     it alone). Only a failure there again makes it "failed only when
//     recorded": no MISS, and no pass either. The map still holds it as
//     failed when recorded, so every plan still selects it. A pass there
//     is a flake, which stays a MISS.
//
// Anything else keeps the MISS: a root at another commit than the
// recording's, a test past -confirm, a run past -confirm-budget, a run
// that could not tell. Only a stopped command fails the check.

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

const (
	// confirmMost is how many tests that would be a MISS backstop runs
	// again at most (-confirm); the others stay a MISS.
	confirmMost = 10
	// confirmBudget is the time all of those runs may take (-confirm-budget).
	confirmBudget = 10 * time.Minute
	// confirmPlainRuns is how often go test -run must pass before the test
	// runs again under the recorder.
	confirmPlainRuns = 2
	// recordedTailLines is how much of what the run again under the
	// recorder printed is shown with a test that failed only when recorded.
	recordedTailLines = 20
)

// recordedOnly is a test that would have been a MISS and that failed only
// when recorded: why says how it ran again, and tail is the end of what its
// run again under the recorder printed.
type recordedOnly struct {
	why, tail string
}

// confirmMisses runs each test that would be a MISS again (ids, at most
// most of them, within budget), in the clone at root, which must be at the
// recording's commit. It returns the tests that failed only when recorded,
// and a line for each other test that says why it stays a MISS. A test that
// failed in the pass of a variant alone (passes) runs again in it, and one that
// failed plainly (plain says how) stays one in any case: its run again says
// more of it (confirmPlain). It fails only for a command stopped mid-run.
func confirmMisses(ctx context.Context, w world, cfg *testimpact.Config, root, configFile, module, commit string, ids []string, plain map[string]plainFailure, passes func(id string) []string, most int, budget time.Duration, stdout io.Writer) (map[string]recordedOnly, []string, error) {
	if len(ids) == 0 {
		return nil, nil, nil
	}
	ids = slices.Compact(slices.Sorted(slices.Values(ids)))
	// Those that failed plainly come last: their run again changes no
	// verdict, and takes no other test's place among the most.
	slices.SortStableFunc(ids, func(x, y string) int {
		_, xPlain := plain[x]
		_, yPlain := plain[y]
		switch {
		case xPlain == yPlain:
			return 0
		case yPlain:
			return -1
		}
		return 1
	})
	if most <= 0 || budget <= 0 {
		return nil, []string{fmt.Sprintf("no test that would be a MISS runs again (-confirm %d, -confirm-budget %s): each stays a MISS", most, budget)}, nil
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, []string{"no test that would be a MISS runs again: the root is not found (" + err.Error() + "): each stays a MISS"}, nil
	}
	head, err := (&git{ctx: ctx, root: abs, programs: w.programs}).output("rev-parse", "HEAD")
	if ctx.Err() != nil {
		return nil, nil, fail.Wrap(ctx.Err(), codeProgram, "run the failed tests again")
	}
	if got := strings.TrimSpace(string(head)); err != nil || got != commit {
		at := "not read"
		if err == nil {
			at = short(got)
		}
		return nil, []string{fmt.Sprintf("no test that would be a MISS runs again: the root is at %s, the recording of %s: each stays a MISS", at, short(commit))}, nil
	}
	// The budget also ends a run that is under way.
	runCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	a := &attributor{ctx: runCtx, w: w, cfg: cfg, says: "backstop", root: abs, module: module, commit: commit, budget: budget, start: w.clock.Now(), stdout: stdout, worktrees: map[string]string{}, passes: passes}
	if configFile != "" {
		if a.configFile, err = filepath.Abs(configFile); err != nil {
			return nil, nil, fail.Wrap(err, codeRead, "find the config "+configFile)
		}
	}
	if a.scratch, err = os.MkdirTemp("", "testimpact-backstop"); err != nil {
		return nil, nil, fail.Wrap(err, codeRead, "make a scratch directory")
	}
	defer a.close()
	if a.self, err = os.Executable(); err != nil {
		a.self = "testimpact"
	}
	only := map[string]recordedOnly{}
	var stays []string
	for i, id := range ids {
		if i == most {
			stays = append(stays, fmt.Sprintf("%d more tests that would be a MISS do not run again (-confirm %d): each stays a MISS: %s", len(ids)-most, most, strings.Join(ids[most:], ", ")))
			break
		}
		pkg, name, _ := strings.Cut(id, " ")
		f := testimpact.Failure{Package: pkg, Name: name}
		var why string
		var isOnly recordedOnly
		if how, plainly := plain[id]; plainly {
			why, err = a.confirmPlain(f, how)
		} else {
			why, isOnly, err = a.confirm(f)
		}
		switch {
		case ctx.Err() != nil:
			return nil, nil, fail.Wrap(ctx.Err(), codeProgram, "run "+id+" again")
		case err != nil:
			// Only the budget's end ends a run here.
			why, isOnly = fmt.Sprintf("the budget of %s ended while it ran again", budget), recordedOnly{}
		}
		if isOnly.why != "" {
			only[id] = isOnly
			continue
		}
		stays = append(stays, id+" stays a MISS: "+why)
	}
	return only, stays, nil
}

// confirm runs a test that would be a MISS again: go test -run, then the
// recorder. It returns, for a test that failed only when recorded, what
// says so; for any other, why it stays a MISS.
func (a *attributor) confirm(f testimpact.Failure) (string, recordedOnly, error) {
	cfg, why := a.passOf(f)
	if why != "" {
		return why, recordedOnly{}, nil
	}
	for run := 1; run <= confirmPlainRuns; run++ {
		if a.spent() {
			return fmt.Sprintf("past the budget of %s, before it ran under go test -run", a.budget), recordedOnly{}, nil
		}
		ended, err := a.goTestOf(cfg, a.root, a.commit, f)
		if err != nil {
			return "", recordedOnly{}, err
		}
		switch {
		case ended == endPassed:
		case run == 1:
			return fmt.Sprintf("under go test -run at %s it %s: a failure of the test, not of the recording", short(a.commit), endedText(ended)), recordedOnly{}, nil
		default:
			return fmt.Sprintf("under go test -run at %s it passed, then %s on run %d: it is not steady outside the recorder either", short(a.commit), endedText(ended), run), recordedOnly{}, nil
		}
	}
	if a.spent() {
		return fmt.Sprintf("it passed under go test -run %d times, and the budget of %s ended before it ran again under the recorder", confirmPlainRuns, a.budget), recordedOnly{}, nil
	}
	ended, err := a.underRecorder(cfg, f)
	if err != nil {
		return "", recordedOnly{}, err
	}
	switch ended {
	case endFailed:
		return "", recordedOnly{
			why:  fmt.Sprintf("it passed under go test -run %d times at %s, and failed again under the recorder", confirmPlainRuns, short(a.commit)),
			tail: tail(string(a.recorded), recordedTailLines),
		}, nil
	case endPassed:
		return fmt.Sprintf("it passed under go test -run %d times at %s, and under the recorder again too: a flake", confirmPlainRuns, short(a.commit)), recordedOnly{}, nil
	}
	return fmt.Sprintf("it passed under go test -run %d times at %s, and the run again under the recorder did not run it", confirmPlainRuns, short(a.commit)), recordedOnly{}, nil
}

// endedText words how a run of a test again that did not pass ended.
func endedText(ended string) string {
	if ended == endFailed {
		return "failed"
	}
	return "did not run (" + ended + ")"
}

// onlyCount is what a count of failed tests adds for those that failed only
// when recorded: nothing where there are none.
func onlyCount(n int) string {
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(", %d failed only when recorded", n)
}

// printRecordedOnly writes a test that failed only when recorded: to text,
// one "::warning title=Failed only when recorded::" line, which GitHub
// shows on the run without failing it, with the end of what its run again
// under the recorder printed; to mark, the same for the job's summary.
// left says what had left it out.
func printRecordedOnly(text, mark *strings.Builder, module, id, class, left string, o recordedOnly) {
	said := fmt.Sprintf("%s: %s failed only when recorded%s, not a miss: %s. %s. The map holds it as failed when recorded, so every plan selects it. What the run again under the recorder printed last:\n%s", module, id, class, o.why, upperFirst(left), o.tail)
	_, _ = fmt.Fprintf(text, "::warning title=Failed only when recorded::%s\n", commandData(said))
	_, _ = fmt.Fprintf(mark, "- failed only when recorded%s, not a miss: `%s`: %s. %s.\n\n  ```\n%s\n  ```\n", class, id, o.why, upperFirst(left), indent(o.tail, "  "))
}

// upperFirst is text with its first letter upper case.
func upperFirst(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// indent puts prefix before each line of text.
func indent(text, prefix string) string {
	return prefix + strings.ReplaceAll(text, "\n", "\n"+prefix)
}
