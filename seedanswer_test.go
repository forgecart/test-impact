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

// The kit fails a test in Seed with one message; how it failed is the
// fixture, as every copy of db/ names it, and the server's error.
func TestASeedFailureIsReadAsItsFixtureAndError(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, text, want string
	}{
		{
			"from a recording's copy of db/",
			"    helpers.go:516: dbtest: apply fixture /tmp/testimpact123/db/fixtures/host/20261101000000_holds.sql: ERROR: column \"state\" of relation \"holds\" does not exist (SQLSTATE 42703)\n",
			"host/20261101000000_holds.sql: ERROR: column \"state\" of relation \"holds\" does not exist (SQLSTATE 42703)",
		},
		{
			"from the repository's db/",
			"helpers.go:516: dbtest: apply fixture /home/ci/work/db/fixtures/host/20261101000000_holds.sql: ERROR: column \"state\" of relation \"holds\" does not exist (SQLSTATE 42703)",
			"host/20261101000000_holds.sql: ERROR: column \"state\" of relation \"holds\" does not exist (SQLSTATE 42703)",
		},
		{"Seed's note that it applies the fixtures", "    seed.go:250: dbtest: Seed applies the fixtures, as their rows could not be read: dbtest: apply fixture x.sql: boom\n", ""},
		{"the message without go test's place", "dbtest: apply fixture /tmp/db/fixtures/host/1.sql: boom", ""},
		{"another failure", "    host_test.go:12: not held\n", ""},
	} {
		if got := exampleConfig(t).SeedFailure(c.text); got != c.want {
			t.Errorf("%s: SeedFailure = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestFailuresReadEachTestsFailureInSeed(t *testing.T) {
	t.Parallel()
	const seed = "    helpers.go:516: dbtest: apply fixture /tmp/testimpact1/db/fixtures/host/1.sql: ERROR: no column (SQLSTATE 42703)\n"
	want := []testimpact.Failure{
		{Package: "e2e/host", Name: "TestA", Seed: "host/1.sql: ERROR: no column (SQLSTATE 42703)"},
		{Package: "e2e/host", Name: "TestB"},
		{Package: "e2e/team", Name: "TestC", Seed: "host/1.sql: ERROR: no column (SQLSTATE 42703)"},
	}
	for _, c := range []struct{ name, log string }{
		{"without -v", "--- FAIL: TestA (0.10s)\n" + seed + "--- FAIL: TestB (0.00s)\n    host_test.go:9: not held\nFAIL\nFAIL\texample.com/repo/e2e/host\t0.2s\n" +
			"--- FAIL: TestC (0.10s)\n    --- FAIL: TestC/one (0.00s)\n    " + seed + "FAIL\nFAIL\texample.com/repo/e2e/team\t0.2s\n"},
		{"with -v and tests side by side", "=== RUN   TestA\n=== PAUSE TestA\n=== RUN   TestB\n=== PAUSE TestB\n=== CONT  TestA\n=== CONT  TestB\n=== NAME  TestA\n" + seed +
			"=== NAME  TestB\n    host_test.go:9: not held\n--- FAIL: TestB (0.00s)\n--- FAIL: TestA (0.10s)\nFAIL\nFAIL\texample.com/repo/e2e/host\t0.2s\n" +
			"=== RUN   TestC\n=== RUN   TestC/one\n" + seed + "--- FAIL: TestC (0.10s)\n    --- FAIL: TestC/one (0.10s)\nFAIL\nFAIL\texample.com/repo/e2e/team\t0.2s\n"},
	} {
		if got := exampleConfig(t).Failures([]byte(c.log)); !slices.Equal(got, want) {
			t.Errorf("%s: Failures = %+v, want %+v", c.name, got, want)
		}
	}
}

// A failed test the plan left out only because a stand-in answered for its
// Seed, that failed in Seed as the stand-in did in the same run, is
// answered: the selection's run would have been red for that very failure.
// Every other failed test it left out is a miss.
func TestCompareAnswersAFailureInSeedByTheStandInsAlike(t *testing.T) {
	t.Parallel()
	const fail = "host/1.sql: ERROR: no column (SQLSTATE 42703)"
	plan := testimpact.Plan{
		Module: "e2e", MapCommit: "c0", Mode: testimpact.ModePicked, Tests: 9,
		Picks:        []testimpact.Pick{{Package: "e2e/seed", Name: "TestStandIn"}, {Package: "e2e/host", Name: "TestHold"}},
		SeedStandIns: []string{"e2e/seed TestStandIn"},
		SeedDropped:  []string{"e2e/team TestDropped", "e2e/team TestOther", "e2e/team TestUnlike"},
	}
	standIn := testimpact.Failure{Package: "e2e/seed", Name: "TestStandIn", Seed: fail}
	dropped := testimpact.Failure{Package: "e2e/team", Name: "TestDropped", Seed: fail}
	for _, c := range []struct {
		name     string
		plan     func(p testimpact.Plan) testimpact.Plan
		failures []testimpact.Failure
		answered []string
		missed   []string
	}{
		{name: "alike", failures: []testimpact.Failure{standIn, dropped}, answered: []string{"e2e/team TestDropped"}},
		{
			// Two recordings' copies of db/ name the fixture alike.
			name: "alike from two copies of db/",
			failures: []testimpact.Failure{
				{Package: "e2e/seed", Name: "TestStandIn", Seed: exampleConfig(t).SeedFailure("a.go:1: dbtest: apply fixture /tmp/testimpact123/db/fixtures/host/1.sql: ERROR: no column (SQLSTATE 42703)")},
				{Package: "e2e/team", Name: "TestDropped", Seed: exampleConfig(t).SeedFailure("a.go:1: dbtest: apply fixture /tmp/testimpact987/db/fixtures/host/1.sql: ERROR: no column (SQLSTATE 42703)")},
			},
			answered: []string{"e2e/team TestDropped"},
		},
		{name: "another failure in Seed", failures: []testimpact.Failure{standIn, {Package: "e2e/team", Name: "TestUnlike", Seed: "team/1.sql: ERROR: other"}}, missed: []string{"e2e/team TestUnlike"}},
		{name: "the stand-in passed", failures: []testimpact.Failure{dropped}, missed: []string{"e2e/team TestDropped"}},
		{name: "a failure outside Seed", failures: []testimpact.Failure{standIn, {Package: "e2e/team", Name: "TestOther"}}, missed: []string{"e2e/team TestOther"}},
		{
			name:     "a plan without stand-ins",
			plan:     func(p testimpact.Plan) testimpact.Plan { p.SeedStandIns, p.SeedDropped = nil, nil; return p },
			failures: []testimpact.Failure{standIn, dropped},
			missed:   []string{"e2e/team TestDropped"},
		},
		{
			name:     "a test no stand-in answered for",
			failures: []testimpact.Failure{standIn, {Package: "e2e/team", Name: "TestLeftOut", Seed: fail}},
			missed:   []string{"e2e/team TestLeftOut"},
		},
		{name: "a package that failed whole", failures: []testimpact.Failure{standIn, {Package: "e2e/team"}}, missed: []string{"e2e/team (the package failed without naming a test)"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := plan
			if c.plan != nil {
				p = c.plan(p)
			}
			shadow := testimpact.Compare(p, c.failures)
			var answered, missed []string
			for _, a := range shadow.Answered {
				answered = append(answered, a.Package+" "+a.Name)
				if a.StandIn != "e2e/seed TestStandIn" {
					t.Errorf("%s is answered by %q, want the stand-in", a.Failure, a.StandIn)
				}
			}
			for _, f := range shadow.Missed {
				missed = append(missed, f.String())
			}
			if !slices.Equal(answered, c.answered) || !slices.Equal(missed, c.missed) {
				t.Errorf("answered %q and missed %q, want %q and %q", answered, missed, c.answered, c.missed)
			}
		})
	}
	shadow := testimpact.Compare(plan, []testimpact.Failure{standIn, dropped})
	var printed, summary bytes.Buffer
	shadow.Print(&printed)
	shadow.Markdown(&summary)
	for _, want := range []string{
		"testimpact: ANSWERED e2e/team TestDropped: it failed in Seed as the stand-in e2e/seed TestStandIn did: " + fail,
		"testimpact: e2e: shadow: 2 tests failed, 0 MISS",
		"1 failed tests the plan had not picked are answered by a stand-in for Seed that failed alike: no MISS",
	} {
		if !strings.Contains(printed.String(), want) {
			t.Errorf("printed\n%s\nwant %q in it", printed.String(), want)
		}
	}
	for _, want := range []string{"**MISS: 0**", "- ANSWERED `e2e/team TestDropped`: it failed in Seed as the stand-in `e2e/seed TestStandIn` did: " + fail} {
		if !strings.Contains(summary.String(), want) {
			t.Errorf("the summary\n%s\nwant %q in it", summary.String(), want)
		}
	}
}
