// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"testing"

	"github.com/forgecart/test-impact"
)

// way says how a use says Seed went: "rows", "fixtures", "both" or "".
func way(u *testimpact.DBUse) string {
	switch {
	case u == nil:
		return "no use"
	case u.SeededFromRows && u.SeededByFixtures:
		return "both"
	case u.SeededFromRows:
		return "rows"
	case u.SeededByFixtures:
		return "fixtures"
	}
	return ""
}

// A test's use says how Seed went on its databases: by the fixtures' rows
// only where every line of a seeded database says so. A line of an older
// kit, which does not say, and a pair of the shared database count as the
// fixtures.
func TestTheUseOfATestSaysHowSeedWent(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, lines, want string
	}{
		{"one database seeded by the rows", `{"database":"a","seeded":true,"seededFromRows":true}`, "rows"},
		{"one database seeded by the fixtures", `{"database":"a","seeded":true}`, "fixtures"},
		{"a line of an older kit, which does not say", `{"database":"a","seeded":true,"tables":{"public.tasks":{"scans":1}}}`, "fixtures"},
		{"a pair of the shared database", `{"database":"app_shared","shared":true}`, "fixtures"},
		{"two databases, one by the rows and one by the fixtures", `{"database":"a","seeded":true,"seededFromRows":true}` + "\n" + `{"database":"b","seeded":true}`, "both"},
		{"a database that was not seeded", `{"database":"a","seededFromRows":true}`, ""},
		{"one by the rows beside one not seeded", `{"database":"a","seeded":true,"seededFromRows":true}` + "\n" + `{"database":"b"}`, "rows"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			lines, err := testimpact.ReadUseLines([]byte(c.lines + "\n"))
			if err != nil {
				t.Fatalf("read the lines: %v", err)
			}
			if got := way(testimpact.FoldUse(lines)); got != c.want {
				t.Errorf("Seed went by %q, want %q", got, c.want)
			}
		})
	}
}

// seedLayout is where the blocks of the kit's DB.Seed stand at the text of
// the sum the selection reads them at: seven blocks.
var seedLayout = testimpact.Layout{Sum: "5eedb10cca11", At: []int{14, 11, 1, 7, 1, 29, 1, 32, 1, 36, 1, 23, 1, 13}}

const seedFunc = "libs/pkg/dbtest/dbtest.go#DB.Seed"

// seededBefore is a test of a map before the kit said how Seed went: it
// seeded, executed DB.Seed's blocks set (as FuncBlocks.Seen holds them;
// "" for not known), and its use says neither way.
func seededBefore(name, set string) testimpact.Recorded {
	rec := testimpact.Recorded{Test: testimpact.Test{Package: "e2e/db", Name: name, Passed: true, Millis: 100, DB: &testimpact.DBUse{Seeded: true, Scanned: []string{"public.tasks"}}}}
	if set != "-" {
		rec.Funcs, rec.Seen = []string{seedFunc}, []string{set}
	}
	return rec
}

// The first recording after the kit said how Seed went reads it, for every
// test of the map before whose record says it seeded and not how, from the
// blocks the test executed of DB.Seed at the one text whose blocks are
// known: the rows' block alone is the rows, anything else the fixtures. A
// record of another text, or without the blocks, counts as the fixtures.
func TestARecordOfAnOlderKitIsReadFromSeedsBlocks(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	before := []testimpact.Recorded{
		seededBefore("TestRows", "0d"),
		seededBefore("TestPair", "03"),
		seededBefore("TestApplied", "31"),
		seededBefore("TestBothWays", "1d"),
		seededBefore("TestNotKnown", ""),
		seededBefore("TestNoSeed", "-"),
		seededBefore("TestAgainRows", "0d"),
		seededBefore("TestAgainPair", "03"),
		{Test: testimpact.Test{Package: "e2e/db", Name: "TestUnseeded", Passed: true, DB: &testimpact.DBUse{Scanned: []string{"public.tasks"}}}},
		{Test: testimpact.Test{Package: "e2e/db", Name: "TestSaid", Passed: true, DB: &testimpact.DBUse{Seeded: true, SeededFromRows: true}}},
	}
	tests := map[string][]string{"e2e/db": nil}
	for _, rec := range before {
		tests["e2e/db"] = append(tests["e2e/db"], rec.Name)
	}
	// Recorded again by the new kit: by the rows each time.
	fresh := testimpact.Build("c1", "e2e", []string{seedFunc}, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/db", Name: "TestAgainRows", Passed: true, DB: &testimpact.DBUse{Seeded: true, SeededFromRows: true}}},
		{Test: testimpact.Test{Package: "e2e/db", Name: "TestAgainPair", Passed: true, DB: &testimpact.DBUse{Seeded: true, SeededFromRows: true}}},
		{Test: testimpact.Test{Package: "e2e/db", Name: "TestUnseeded", Passed: true, DB: &testimpact.DBUse{Seeded: true, SeededFromRows: true}}},
	}, nil)
	carried := func(sum string) map[string]string {
		layout := seedLayout
		layout.Sum = sum
		previous := testimpact.BuildBlocks("c0", "e2e", []string{seedFunc}, before, nil, map[string]testimpact.Layout{seedFunc: layout})
		m, err := testimpact.Carry(cfg, previous, fresh, false, tests, func(string) bool { return false }, nil)
		if err != nil {
			t.Fatalf("carry: %v", err)
		}
		ways := map[string]string{}
		for _, test := range m.Tests {
			ways[test.Name] = way(test.DB)
		}
		return ways
	}
	want := map[string]string{
		"TestRows": "rows", "TestPair": "fixtures", "TestApplied": "fixtures", "TestBothWays": "fixtures",
		"TestNotKnown": "fixtures", "TestNoSeed": "fixtures", "TestAgainRows": "rows", "TestAgainPair": "both",
		"TestUnseeded": "rows", "TestSaid": "rows",
	}
	got := carried(seedLayout.Sum)
	for name, w := range want {
		if got[name] != w {
			t.Errorf("at the known text, %s seeded by %q, want %q", name, got[name], w)
		}
	}
	other := carried("0123456789ab")
	for name, w := range map[string]string{"TestRows": "fixtures", "TestAgainRows": "both", "TestUnseeded": "rows", "TestSaid": "rows"} {
		if other[name] != w {
			t.Errorf("at another text, %s seeded by %q, want %q: its blocks are not read", name, other[name], w)
		}
	}
	for _, rec := range before {
		if rec.Name == "TestRows" && (rec.DB.SeededFromRows || rec.DB.SeededByFixtures) {
			t.Errorf("the carry wrote into the map before's use of TestRows: %+v", rec.DB)
		}
	}
}

// A test seen to seed by the fixtures in one recording never counts as one
// seeded by the rows alone, however often it seeds by the rows later; one
// that seeded by the rows alone keeps that.
func TestEveryRecordOfATestSaysHowSeedWent(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name       string
		was, fresh *testimpact.DBUse
		want       string
	}{
		{"by the rows, then by the fixtures", &testimpact.DBUse{Seeded: true, SeededFromRows: true}, &testimpact.DBUse{Seeded: true, SeededByFixtures: true}, "both"},
		{"by the fixtures, then by the rows", &testimpact.DBUse{Seeded: true, SeededByFixtures: true}, &testimpact.DBUse{Seeded: true, SeededFromRows: true}, "both"},
		{"by the rows twice", &testimpact.DBUse{Seeded: true, SeededFromRows: true}, &testimpact.DBUse{Seeded: true, SeededFromRows: true}, "rows"},
		{"an older kit's seeded record, then by the rows", &testimpact.DBUse{Seeded: true}, &testimpact.DBUse{Seeded: true, SeededFromRows: true}, "both"},
		{"an older kit's unseeded record, then by the rows", &testimpact.DBUse{}, &testimpact.DBUse{Seeded: true, SeededFromRows: true}, "rows"},
		{"by the rows, then a recording that seeded nothing", &testimpact.DBUse{Seeded: true, SeededFromRows: true}, &testimpact.DBUse{}, "rows"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tests := map[string][]string{"e2e/db": {"TestX", "TestKept"}}
			previous := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
				{Test: testimpact.Test{Package: "e2e/db", Name: "TestX", Passed: true, DB: c.was}},
				{Test: testimpact.Test{Package: "e2e/db", Name: "TestKept", Passed: true, DB: c.was}},
			}, nil)
			fresh := testimpact.Build("c1", "e2e", nil, []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/db", Name: "TestX", Passed: true, DB: c.fresh}}}, nil)
			m, err := testimpact.Carry(fixtureConfig(t), previous, fresh, false, tests, func(string) bool { return false }, nil)
			if err != nil {
				t.Fatalf("carry: %v", err)
			}
			for _, test := range m.Tests {
				if test.Name == "TestX" && way(test.DB) != c.want {
					t.Errorf("the joined record seeded by %q, want %q", way(test.DB), c.want)
				}
				if test.Name == "TestKept" && c.was.Seeded && (c.was.SeededFromRows || c.was.SeededByFixtures) && way(test.DB) != way(c.was) {
					t.Errorf("the carried record seeded by %q, want %q as the map before says", way(test.DB), way(c.was))
				}
			}
		})
	}
}

func TestTwoRecordingsAreComparedByHowSeedWent(t *testing.T) {
	t.Parallel()
	a, _ := dbFixture()
	b, _ := dbFixture()
	seedWays(a, nil)
	seedWays(b, map[string]string{"TestTasks": "fixtures", "TestNotes": "both"})
	lines, _ := testimpact.DiffUse(a, b)
	want := []string{
		"e2e/db TestNotes: seeded by the fixtures' rows in one recording only",
		"e2e/db TestTasks: seeded by the fixtures' rows in one recording only",
	}
	if !slices.Equal(lines, want) {
		t.Errorf("found %q, want %q", lines, want)
	}
}
