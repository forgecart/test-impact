// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/forgecart/test-impact"
)

// marked returns the functions a map marks as executed only sometimes.
func marked(m *testimpact.Map) []string {
	var out []string
	for _, at := range m.Sometimes {
		out = append(out, m.Funcs[at])
	}
	return out
}

// A test recorded again that executes a function it did not before marks
// the function only where the recording before could have seen it: the
// map before holds the function, and was recorded at the same coverage
// version. A function the landing added, or more of the test that a newer
// recorder sees, says nothing of what the test does from run to run. A
// function the test no longer executes is marked whatever the versions.
func TestOnlyAFunctionTheRecordingBeforeCouldHaveSeenIsMarkedWhenGained(t *testing.T) {
	t.Parallel()
	const (
		always = "libs/p/p.go#Always"
		late   = "libs/p/p.go#Late"
		added  = "libs/p/p.go#Added"
		pass   = "libs/p/p.go#Pass"
	)
	rec := func(funcs ...string) []testimpact.Recorded {
		return []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: true}, Funcs: funcs}}
	}
	head := map[string][]string{"e2e/a": {"TestF"}}
	never := func(string) bool { return false }
	cases := []struct {
		name          string
		known         []string
		before, after int
		was, now      []string
		want          []string
	}{
		{"a function the map before held, at the same version", []string{late}, testimpact.CoverVersion, testimpact.CoverVersion,
			[]string{always}, []string{always, late}, []string{late}},
		{"a function the landing added", nil, testimpact.CoverVersion, testimpact.CoverVersion,
			[]string{always}, []string{always, added}, nil},
		{"a function a recorder of a newer version saw", []string{late}, 0, testimpact.CoverVersion,
			[]string{always}, []string{always, late}, nil},
		{"a function a recorder of an older version did not see", []string{late}, testimpact.CoverVersion, 0,
			[]string{always}, []string{always, late}, nil},
		{"a function the test no longer executes, at the same version", nil, testimpact.CoverVersion, testimpact.CoverVersion,
			[]string{always, pass}, []string{always}, []string{pass}},
		{"a function the test no longer executes, at another version", nil, 0, testimpact.CoverVersion,
			[]string{always, pass}, []string{always}, []string{pass}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			before := testimpact.Build("c0", "e2e", c.known, rec(c.was...), nil)
			before.CoverVersion = c.before
			fresh := testimpact.Build("c1", "e2e", nil, rec(c.now...), nil)
			fresh.CoverVersion = c.after
			m, err := testimpact.Carry(fixtureConfig(t), before, fresh, false, head, never, nil)
			if err != nil {
				t.Fatalf("Carry: %v", err)
			}
			if got := marked(m); !slices.Equal(got, c.want) {
				t.Errorf("marked %q, want %q", got, c.want)
			}
			// What the test executed in either recording stays its own.
			want := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(c.was), c.now...))))
			var got []string
			for _, at := range m.Tests[0].Executed {
				got = append(got, m.Funcs[at])
			}
			if !slices.Equal(got, want) {
				t.Errorf("TestF executed %q, want %q", got, want)
			}
		})
	}
}

// A map's coverage version is that of its oldest test: a recording of
// every test makes it the recording's, one of some tests the older of the
// two, one of no test leaves it the map before's. Merge takes the oldest
// of the shards'.
func TestAMapsCoverVersionIsThatOfItsOldestTest(t *testing.T) {
	t.Parallel()
	rec := func(name string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: true}, Funcs: []string{"libs/p/p.go#F"}}
	}
	head := map[string][]string{"e2e/a": {"TestF", "TestG"}}
	never := func(string) bool { return false }
	before := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{rec("TestF"), rec("TestG")}, nil)
	for _, c := range []struct {
		name  string
		tests []testimpact.Recorded
		all   bool
		want  int
	}{
		{"every test recorded", []testimpact.Recorded{rec("TestF"), rec("TestG")}, true, testimpact.CoverVersion},
		{"one test recorded, the other carried", []testimpact.Recorded{rec("TestF")}, false, 0},
		{"no test recorded", nil, false, 0},
	} {
		fresh := testimpact.Build("c1", "e2e", nil, c.tests, nil)
		fresh.CoverVersion = testimpact.CoverVersion
		m, err := testimpact.Carry(fixtureConfig(t), before, fresh, c.all, head, never, nil)
		if err != nil {
			t.Fatalf("%s: Carry: %v", c.name, err)
		}
		if m.CoverVersion != c.want {
			t.Errorf("%s: the map's version = %d, want %d", c.name, m.CoverVersion, c.want)
		}
	}
	newer := testimpact.Build("c0", "e2e", nil, nil, nil)
	newer.CoverVersion = testimpact.CoverVersion
	idle := testimpact.Build("c1", "e2e", nil, nil, nil)
	if m, err := testimpact.Carry(fixtureConfig(t), newer, idle, false, head, never, nil); err != nil || m.CoverVersion != testimpact.CoverVersion {
		t.Errorf("a recording of no test: the map's version = %d (%v), want the map before's %d", m.CoverVersion, err, testimpact.CoverVersion)
	}
	a := testimpact.Build("c1", "e2e", nil, []testimpact.Recorded{rec("TestF")}, nil)
	a.CoverVersion = testimpact.CoverVersion
	b := testimpact.Build("c1", "e2e", nil, []testimpact.Recorded{rec("TestG")}, nil)
	m, err := testimpact.Merge([]*testimpact.Map{a, b})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if m.CoverVersion != 0 {
		t.Errorf("merged with a shard without a version: %d, want 0", m.CoverVersion)
	}
	b.CoverVersion = testimpact.CoverVersion
	if m, err = testimpact.Merge([]*testimpact.Map{a, b}); err != nil || m.CoverVersion != testimpact.CoverVersion {
		t.Errorf("merged shards of one version: %d (%v), want %d", m.CoverVersion, err, testimpact.CoverVersion)
	}
}

// Marks a change of the recorder made can be dropped once: the listed
// functions lose theirs, and every other mark stays.
func TestForgetSometimesDropsTheListedMarksAlone(t *testing.T) {
	t.Parallel()
	funcs := []string{"libs/p/p.go#A", "libs/p/p.go#B", "libs/p/p.go#C"}
	m := testimpact.Build("c0", "e2e", funcs, nil, nil)
	m.Sometimes = []int{0, 1, 2}
	if n := m.ForgetSometimes([]string{"libs/p/p.go#A", "libs/p/p.go#C", "libs/p/p.go#Absent"}); n != 2 {
		t.Errorf("dropped %d marks, want 2", n)
	}
	if got, want := marked(m), []string{"libs/p/p.go#B"}; !slices.Equal(got, want) {
		t.Errorf("marked %q, want %q", got, want)
	}
	if !slices.Equal(m.Funcs, funcs) {
		t.Errorf("the functions = %q, want them as they were", m.Funcs)
	}
	if n := m.ForgetSometimes([]string{"libs/p/p.go#B"}); n != 1 || m.Sometimes != nil {
		t.Errorf("dropped %d, left %v, want 1 and no mark", n, m.Sometimes)
	}
}

// A recording that did not run the test to its end, or a record before
// that did not, marks nothing: a test that failed early (a server it needs
// never started) executes a part of what it executes when it passes, and
// what it missed, or reached only on its way out, says nothing of what it
// does from run to run. The same holds of a test that skipped itself, and of
// one whose record lacks what a process that it started executed: whether
// that one is counted is no matter of what the test does. Its record still
// holds what either recording executed. Two recordings that passed mark as
// before.
func TestARecordingThatDidNotPassMarksNothing(t *testing.T) {
	t.Parallel()
	const (
		always = "libs/p/p.go#Always"
		serve  = "libs/p/p.go#Serve"
		report = "libs/p/p.go#Report"
	)
	type end struct{ passed, skipped, childLost bool }
	var (
		passed    = end{passed: true}
		failed    = end{}
		skipped   = end{passed: true, skipped: true}
		childLost = end{passed: true, childLost: true}
	)
	rec := func(e end, funcs ...string) []testimpact.Recorded {
		return []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/a", Name: "TestF", Passed: e.passed, Skipped: e.skipped, ChildLost: e.childLost}, Funcs: funcs}}
	}
	head := map[string][]string{"e2e/a": {"TestF"}}
	never := func(string) bool { return false }
	cases := []struct {
		name     string
		was, now end
		before   []string
		after    []string
		want     []string
	}{
		{"a passing recording loses a function", passed, passed,
			[]string{always, serve}, []string{always}, []string{serve}},
		{"a passing recording gains a function", passed, passed,
			[]string{always}, []string{always, serve}, []string{serve}},
		{"a failed recording loses a function", passed, failed,
			[]string{always, serve}, []string{always}, nil},
		{"a failed recording gains a function", passed, failed,
			[]string{always, serve}, []string{always, report}, nil},
		{"a skipped recording loses a function", passed, skipped,
			[]string{always, serve}, []string{always}, nil},
		{"a passing recording after a failed one loses a function", failed, passed,
			[]string{always, report}, []string{always, serve}, nil},
		{"a passing recording after a failed one gains a function", failed, passed,
			[]string{always}, []string{always, serve}, nil},
		{"a recording that lacks what a child executed loses a function", passed, childLost,
			[]string{always, serve}, []string{always}, nil},
		{"a whole recording after one that lacks what a child executed gains a function", childLost, passed,
			[]string{always}, []string{always, serve}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			before := testimpact.Build("c0", "e2e", []string{always, serve, report}, rec(c.was, c.before...), nil)
			before.CoverVersion = testimpact.CoverVersion
			fresh := testimpact.Build("c1", "e2e", nil, rec(c.now, c.after...), nil)
			fresh.CoverVersion = testimpact.CoverVersion
			m, err := testimpact.Carry(fixtureConfig(t), before, fresh, false, head, never, nil)
			if err != nil {
				t.Fatalf("Carry: %v", err)
			}
			if got := marked(m); !slices.Equal(got, c.want) {
				t.Errorf("marked %q, want %q", got, c.want)
			}
			want := slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(c.before), c.after...))))
			var got []string
			for _, at := range m.Tests[0].Executed {
				got = append(got, m.Funcs[at])
			}
			if !slices.Equal(got, want) {
				t.Errorf("TestF executed %q, want %q", got, want)
			}
			if m.Tests[0].Passed != c.now.passed || m.Tests[0].Skipped != c.now.skipped || m.Tests[0].ChildLost != c.now.childLost {
				t.Errorf("TestF passed %t, skipped %t, lacks a child %t, want those of the recording", m.Tests[0].Passed, m.Tests[0].Skipped, m.Tests[0].ChildLost)
			}
		})
	}
}

// Nor does a recording that did not pass mark blocks: the blocks its record
// holds of a function grow as they do, and none is marked as executed only
// sometimes.
func TestAFailedRecordingMarksNoBlocks(t *testing.T) {
	t.Parallel()
	head := map[string][]string{"libs/p": {"TestMint", "TestStep"}}
	never := func(string) bool { return false }
	tests, layouts := recordRoute(t, routeFile, map[string]string{"TestMint": routeRuns["TestMint"], "TestStep": routeRuns["TestStep"]})
	before := testimpact.BuildBlocks("c0", "libs/p", nil, tests, routePackages, layouts)
	tests, layouts = recordRoute(t, routeFile, map[string]string{"TestMint": routeRuns["TestEnd"]})
	tests[0].Passed = false
	fresh := testimpact.BuildBlocks("c1", "libs/p", nil, tests, routePackages, layouts)
	m, err := testimpact.Carry(fixtureConfig(t), before, fresh, false, head, never, nil)
	if err != nil {
		t.Fatalf("Carry: %v", err)
	}
	route := slices.Index(m.Funcs, "libs/p/p.go#Route")
	mint := m.Tests[slices.IndexFunc(m.Tests, func(test testimpact.Test) bool { return test.Name == "TestMint" })]
	if got, want := m.Blocks[route].Seen[mint.Seen[slices.Index(mint.Executed, route)]], "dd07"; got != want {
		t.Errorf("the blocks of TestMint = %s, want %s: those of both recordings", got, want)
	}
	if got := m.Blocks[route].Sometimes; got != "" {
		t.Errorf("the blocks executed only sometimes = %s, want none", got)
	}
	if got := marked(m); got != nil {
		t.Errorf("marked %q, want none", got)
	}
}

// A function executed only sometimes that did not change but uses a
// declaration that did reaches its package as one that changed would: the
// reason of that spread says the function uses the declaration, and names
// it, rather than that the function changed.
func TestTheSpreadOfAFunctionThatUsesAChangedDeclarationSaysSo(t *testing.T) {
	t.Parallel()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/d", "TestUse", 10, []string{"libs/d/u.go#UseLimit"}),
		passedTest("e2e/d", "TestOther", 10, []string{"libs/d/o.go#Other"}),
	}, map[string]testimpact.Package{"libs/d": {}, "e2e/d": {Imports: []string{"libs/d"}}})
	m.Sometimes = []int{slices.Index(m.Funcs, "libs/d/u.go#UseLimit")}
	old := map[string]string{
		"libs/d/d.go": "package d\n\nconst Limit = 5\n",
		"libs/d/u.go": "package d\n\nfunc UseLimit() int { return Limit }\n",
		"libs/d/o.go": "package d\n\nfunc Other() {}\n",
	}
	updated := map[string]string{"libs/d/d.go": "package d\n\nconst Limit = 6\n", "libs/d/u.go": old["libs/d/u.go"], "libs/d/o.go": old["libs/d/o.go"]}
	in := testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: map[string][]string{"e2e/d": {"TestOther", "TestUse"}},
		Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: "libs/d/d.go", Status: 'M'}}}
	const (
		uses   = "executed libs/d/u.go UseLimit, which uses Limit, changed in libs/d/d.go"
		spread = "executed the package libs/d, and libs/d/u.go UseLimit, which a test executes in one run and not in another, uses Limit, changed in libs/d/d.go"
	)
	want := map[string][]string{"e2e/d TestUse": {uses, spread}, "e2e/d TestOther": {spread}}
	if got := reasonsByTest(selectPlan(t, in)); !reflect.DeepEqual(got, want) {
		t.Errorf("reasons %q, want %q", got, want)
	}
}
