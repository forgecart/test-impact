// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

func TestFailuresReadsTheTestsThatFailedByPackage(t *testing.T) {
	t.Parallel()
	const log = `ok  	example.com/repo/e2e/fine	0.31s
--- FAIL: TestHold (0.02s)
    host_test.go:12: not held
--- FAIL: TestRelease (0.00s)
    --- FAIL: TestRelease/twice (0.00s)
        host_test.go:30: released twice
FAIL
FAIL	example.com/repo/e2e/host	0.512s
=== RUN   TestTask
--- FAIL: TestTask (0.00s)
FAIL	example.com/repo/e2e/team	0.1s
FAIL	example.com/repo/e2e/broken [build failed]
panic: test timed out after 10m0s
FAIL	example.com/repo/e2e/slow	600.1s
ok  	example.com/repo/e2e/last	0.2s
FAIL
`
	got := fixtureConfig(t).Failures([]byte(log))
	want := []testimpact.Failure{
		{Package: "e2e/broken"},
		{Package: "e2e/host", Name: "TestHold"},
		{Package: "e2e/host", Name: "TestRelease"},
		{Package: "e2e/slow"},
		{Package: "e2e/team", Name: "TestTask"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Failures = %+v, want %+v", got, want)
	}
}

func TestCompareNamesEachFailedTestThePlanHadNotPicked(t *testing.T) {
	t.Parallel()
	plan := testimpact.Plan{
		Module: "e2e", MapCommit: "c0", Mode: testimpact.ModePicked, Tests: 9, Millis: 90_000, PickedMillis: 20_000,
		Picks: []testimpact.Pick{{Package: "e2e/host", Name: "TestHold"}, {Package: "e2e/slow", Name: "TestSlow"}},
	}
	failures := []testimpact.Failure{
		{Package: "e2e/broken"}, {Package: "e2e/host", Name: "TestHold"}, {Package: "e2e/host", Name: "TestRelease"}, {Package: "e2e/slow"},
	}
	shadow := testimpact.Compare(plan, failures)
	// TestHold was picked; the package e2e/slow failed whole and a test of
	// it was picked, so the picked run would have failed the same.
	if want := []testimpact.Failure{{Package: "e2e/broken"}, {Package: "e2e/host", Name: "TestRelease"}}; !slices.Equal(shadow.Missed, want) {
		t.Errorf("missed = %+v, want %+v", shadow.Missed, want)
	}
	var printed, summary bytes.Buffer
	shadow.Print(&printed)
	shadow.Markdown(&summary)
	for _, want := range []string{
		"would have run 2 of 9 tests, 20 s of 90 s as recorded",
		"testimpact: MISS e2e/host TestRelease: it failed, and the plan had not picked it",
		"testimpact: MISS e2e/broken (the package failed without naming a test)",
		"4 tests failed, 2 MISS",
	} {
		if !strings.Contains(printed.String(), want) {
			t.Errorf("printed\n%s\nwant %q in it", printed.String(), want)
		}
	}
	if !strings.Contains(summary.String(), "**MISS: 2**") || !strings.Contains(summary.String(), "- MISS `e2e/host TestRelease`") {
		t.Errorf("the summary\n%s\nwant the two MISS in it", summary.String())
	}

	// A plan of every test, and a run without failures, miss nothing.
	plan.Mode = testimpact.ModeFull
	if all := testimpact.Compare(plan, failures); len(all.Missed) != 0 || all.Picked != 9 {
		t.Errorf("a plan of every test: %+v, want nothing missed and all 9 picked", all)
	}
	plan.Mode = testimpact.ModeEmpty
	plan.Picks = nil
	if none := testimpact.Compare(plan, nil); len(none.Missed) != 0 {
		t.Errorf("no failure: missed %+v", none.Missed)
	}
	if one := testimpact.Compare(plan, failures[1:2]); len(one.Missed) != 1 {
		t.Errorf("an empty plan and one failed test: missed %+v, want it", one.Missed)
	}
}
