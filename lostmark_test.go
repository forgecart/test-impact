// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// Why a recording does not clear the mark of a function that went (Test.Lost) at once.
//
// A landing renames or moves a function, and the recording of that landing runs the
// test again, which passes. Its record looks complete, so the mark seems to say nothing
// that the record does not. But a record holds what one run did, and a test may come to
// a function in one run and not in the next. In each case below the recording of the
// landing is the run without, and the function stands under a name that no record has:
// the mark alone picks the test. A rule that cleared it was written once, and left the
// test out in every one of these cases, in two of them at sometimes=function alone; the
// conditions that would have saved one did not save the next. What the mark costs is the
// picks until the next recording of the test, which clears it.
func TestARecordingKeepsTheMarkOfAFunctionThatWentWithItsLanding(t *testing.T) {
	t.Parallel()
	const start, quote, price, moved, steady = "libs/boot/boot.go#Start", "libs/ship/ship.go#quote", "libs/ship/ship.go#Price", "libs/ship/moved.go#quote", "libs/ship/ship.go#Steady"
	head := map[string][]string{"e2e/a": {"TestOther", "TestPlaces"}}
	// pass is a pass of a recording in which TestPlaces executed some functions.
	pass := func(variant string, edit func(test *testimpact.Recorded), funcs ...string) *testimpact.Map {
		places := passedTest("e2e/a", "TestPlaces", 2, funcs)
		if edit != nil {
			edit(&places)
		}
		m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{places, passedTest("e2e/a", "TestOther", 1, []string{"libs/z/z.go#Z"})}, nil)
		m.Variant = variant
		return m
	}
	failed := func(test *testimpact.Recorded) { test.Passed = false }
	skipped := func(test *testimpact.Recorded) { test.Skipped = true }
	type recording []*testimpact.Map
	for _, c := range []struct {
		name string
		// before are the recordings up to the landing, and landing is its own.
		before  []recording
		landing recording
		// went are the functions that went with it, and came where quote is now.
		went []string
		came string
		// variants are those of the config at the landing.
		variants []string
	}{
		{
			name:    "a background pass fired in the first recording alone",
			before:  []recording{{pass("", nil, start, quote)}},
			landing: recording{pass("", nil, start)},
			went:    []string{quote}, came: price,
		},
		{
			name: "two recordings lack the function, and it has no mark of one executed only sometimes, for the test failed in the first",
			before: []recording{
				{pass("", nil, start, quote)}, {pass("", failed, start)}, {pass("", nil, start)},
			},
			landing: recording{pass("", nil, start)},
			went:    []string{quote}, came: price,
		},
		{
			name: "it has that mark",
			before: []recording{
				{pass("", nil, start, quote)}, {pass("", nil, start)},
			},
			landing: recording{pass("", nil, start)},
			went:    []string{quote}, came: price,
		},
		{
			name: "it has that mark, and its file moved with another function, which the test always executes",
			before: []recording{
				{pass("", nil, start, steady, quote)}, {pass("", nil, start, steady)},
			},
			landing: recording{pass("", nil, start, "libs/ship/moved.go#Steady")},
			went:    []string{quote, steady}, came: moved,
		},
		{
			// One of its subtests always skips itself in that pass, by which each record of
			// it says that the test did: that another one did too, once, is not told.
			name:    "the subtest that executes it skipped itself in the variant's pass, where another always does",
			before:  []recording{{pass("", nil, start), pass("proxy", skipped, start, quote)}},
			landing: recording{pass("", nil, start), pass("proxy", skipped, start)},
			went:    []string{quote}, came: price, variants: []string{"proxy"},
		},
		{
			// Such a process ends with 0, and every test of its package counts as passed.
			name:    "the TestMain of its package left before the tests",
			before:  []recording{{pass("", nil, start, quote)}},
			landing: recording{pass("", nil)},
			went:    []string{quote}, came: price,
		},
		{
			name:    "the variant whose pass executes it has another name since the landing, and the test skipped itself there",
			before:  []recording{{pass("", nil, start), pass("proxy", nil, start, quote)}},
			landing: recording{pass("", nil, start), pass("viaproxy", skipped)},
			went:    []string{quote}, came: price, variants: []string{"viaproxy"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg := fixtureConfig(t)
			for _, name := range c.variants {
				cfg.Variants = append(cfg.Variants, testimpact.Variant{Name: name, Tags: []string{"via" + name}})
			}
			merged := func(passes recording) *testimpact.Map {
				m, err := testimpact.Merge(passes)
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			carried := func(before *testimpact.Map, passes recording, went []string, came ...string) *testimpact.Map {
				m, err := testimpact.Carry(cfg, before, merged(passes), false, head, func(key string) bool { return slices.Contains(went, key) }, came)
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			lost := func(m *testimpact.Map) []string {
				return m.Tests[slices.IndexFunc(m.Tests, func(test testimpact.Test) bool { return test.Name == "TestPlaces" })].Lost
			}
			m := merged(c.before[0])
			for _, passes := range c.before[1:] {
				m = carried(m, passes, nil)
			}
			m = carried(m, c.landing, c.went, c.came)
			if got, want := lost(m), []string{"libs/ship"}; !slices.Equal(got, want) {
				t.Errorf("after the landing the test lost a function of %q, want %q", got, want)
			}
			file, fn, _ := strings.Cut(c.came, "#")
			body := func(value string) map[string]string {
				return map[string]string{file: "package ship\n\nfunc " + fn + "() int { return " + value + " }\n"}
			}
			for _, level := range []string{"", "function"} {
				picked, _ := picksOf(t, selectPlan(t, testimpact.Input{
					Config: cfg, Map: m, Tests: head, Changes: []testimpact.Change{{Path: file, Status: 'M'}}, Levels: testimpact.Levels{Sometimes: level},
					Source: source{old: body("1"), updated: body("2")},
				}))
				if want := []string{"e2e/a TestPlaces"}; !slices.Equal(picked, want) {
					t.Errorf("at sometimes=%q a change of the function picks %q, want %q", level, picked, want)
				}
			}
			if got := lost(carried(m, recording{pass("", nil, start)}, nil)); len(got) > 0 {
				t.Errorf("after one recording more the test still lost a function of %q", got)
			}
		})
	}
}
