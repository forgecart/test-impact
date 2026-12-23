// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are what the plan of a recording that carries the
// tests it does not pick (Input.Carries, Carry) picks beside the gate's: a
// carried record stands for the landing's commit, so a test whose process
// does more at start than its record says is recorded again, though nothing
// it could see changed yet.

// landed is a landing, from the tree before it to the one after, as Select
// reads it. atStart are the functions of the workspace that every test of
// each binary executes at start once it has landed, and links what each
// binary links then.
type landed struct {
	src     source
	changes []testimpact.Change
	atStart []string
	links   map[string][]string
}

// testsOf are the tests of a map by package, as the tree has them.
func testsOf(m *testimpact.Map) map[string][]string {
	tests := map[string][]string{}
	for _, t := range m.Tests {
		tests[t.Package] = append(tests[t.Package], t.Name)
	}
	return tests
}

// mapAfter returns the map of a landing as merge makes it of the map before
// and the recording of the landing's plan: the tests the plan picks execute
// what they did and what runs at start now, and with one of them the
// recording reads what every binary links.
func mapAfter(t *testing.T, cfg *testimpact.Config, before *testimpact.Map, l landed) *testimpact.Map {
	t.Helper()
	plan := selectPlan(t, testimpact.Input{Config: cfg, Map: before, Tests: testsOf(before), Source: l.src, Changes: l.changes, Carries: true})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the recording is of every test: %q", plan.Full)
	}
	picked := pickedIDs(plan)
	var recorded []testimpact.Recorded
	for _, was := range before.Tests {
		if !picked[was.ID()] {
			continue
		}
		rec := testimpact.Recorded{Test: testimpact.Test{Package: was.Package, Name: was.Name, Passed: true, Millis: was.Millis}, Funcs: slices.Clone(l.atStart)}
		for _, at := range was.Executed {
			rec.Funcs = append(rec.Funcs, before.Funcs[at])
		}
		recorded = append(recorded, rec)
	}
	fresh := testimpact.Build("c1", before.Module, nil, recorded, nil)
	if len(recorded) > 0 {
		fresh.SetLinked(l.links)
	}
	m, err := testimpact.Carry(cfg, before, fresh, false, testsOf(before), func(string) bool { return false }, nil)
	if err != nil {
		t.Fatalf("carry: %v", err)
	}
	return m
}

// gatePicks are the picks of the gate for a change on a map, sorted.
func gatePicks(t *testing.T, cfg *testimpact.Config, m *testimpact.Map, l landed) []string {
	t.Helper()
	got, _ := picksOf(t, selectPlan(t, testimpact.Input{Config: cfg, Map: m, Tests: testsOf(m), Source: l.src, Changes: l.changes, Blocks: true}))
	return got
}

// A landing that reaches no test today has every test's process run more at
// start: a package it links anew, a function of the workspace that a
// variable's initialiser calls, a writer of a registry. The gate leaves the
// tests out, and rightly so. When the package or the function comes to act
// on what other tests read, all of them are reached: the map of the first
// landing knows.
func TestAChangeOfWhatALandingBroughtToTheStartReachesEveryTest(t *testing.T) {
	t.Parallel()
	const (
		f       = "package f\n\nconst F = 1\n"
		names   = "package names\n\nfunc Of(kind string) string { return prefix(kind) }\n\nfunc prefix(kind string) string { return \"shop-\" + kind }\n"
		acting  = "package names\n\nvar Made int\n\nfunc Of(kind string) string { return prefix(kind) }\n\nfunc prefix(kind string) string {\n\tMade++\n\treturn \"shop-\" + kind\n}\n"
		worker  = "package i\n\nimport \"example.com/repo/libs/names\"\n\nvar worker = "
		toNames = mp + "libs/names"
	)
	with := func(tree map[string]string, files map[string]string) map[string]string {
		out := maps.Clone(tree)
		maps.Copy(out, files)
		return out
	}
	both := func(linked []string, more ...string) map[string][]string {
		linked = append(slices.Clone(linked), more...)
		return map[string][]string{"e2e/a": linked, "e2e/b": linked}
	}
	tree := startupTree()
	known := with(tree, map[string]string{"libs/names/names.go": names, "libs/i/names.go": "package i\n\nimport _ \"example.com/repo/libs/names\"\n"})
	registry := registryTree(nil)
	hook := registry["libs/rules/api/hook.go"]
	cases := []struct {
		name   string
		cfg    *testimpact.Config
		before *testimpact.Map
		first  landed
		// gate are the picks of the first landing's gate.
		gate []string
		// file changes to body in the second landing, which reaches every
		// test.
		file, body string
		want       []string
	}{
		{
			name: "a package that does nothing, linked for the first time, gets an init function",
			cfg:  fixtureConfig(t), before: startupMap(startupLinked),
			first: landed{
				src:     source{old: tree, updated: with(tree, map[string]string{"libs/f/f.go": f, "libs/i/a.go": importing(mp + "libs/f")})},
				changes: []testimpact.Change{{Path: "libs/f/f.go", Status: 'A'}, {Path: "libs/i/a.go", Status: 'M'}},
				links:   both(startupLinked, mp+"libs/f"),
			},
			file: "libs/f/f.go", body: f + "\nfunc init() { println() }\n", want: every,
		},
		{
			name: "a function of a new package that makes a variable's value writes another",
			cfg:  fixtureConfig(t), before: startupMap(startupLinked),
			first: landed{
				src:     source{old: tree, updated: with(tree, map[string]string{"libs/names/names.go": names, "libs/i/w.go": worker + "names.Of(\"worker\")\n"})},
				changes: []testimpact.Change{{Path: "libs/i/w.go", Status: 'A'}, {Path: "libs/names/names.go", Status: 'A'}},
				atStart: []string{"libs/names/names.go#Of", "libs/names/names.go#prefix"},
				links:   both(startupLinked, toNames),
			},
			file: "libs/names/names.go", body: acting, want: every,
		},
		{
			name: "a function of a linked package that makes a variable's value writes another",
			cfg:  fixtureConfig(t), before: startupMap(append(slices.Clone(startupLinked), toNames)),
			first: landed{
				src:     source{old: known, updated: with(known, map[string]string{"libs/i/w.go": worker + "names.Of(\"worker\")\n"})},
				changes: []testimpact.Change{{Path: "libs/i/w.go", Status: 'A'}},
				atStart: []string{"libs/names/names.go#Of", "libs/names/names.go#prefix"},
				links:   both(startupLinked, toNames),
			},
			file: "libs/names/names.go", body: acting, want: every,
		},
		{
			name: "a constant has an initialiser that did not change call a function, which writes a variable",
			cfg:  fixtureConfig(t), before: startupMap(append(slices.Clone(startupLinked), toNames)),
			first: landed{
				src: source{
					old:     with(known, map[string]string{"libs/i/w.go": worker + "on && names.Yes()\n", "libs/i/on.go": "package i\n\nconst on = false\n", "libs/names/yes.go": "package names\n\nfunc Yes() bool { return true }\n"}),
					updated: with(known, map[string]string{"libs/i/w.go": worker + "on && names.Yes()\n", "libs/i/on.go": "package i\n\nconst on = true\n", "libs/names/yes.go": "package names\n\nfunc Yes() bool { return true }\n"}),
				},
				changes: []testimpact.Change{{Path: "libs/i/on.go", Status: 'M'}},
				atStart: []string{"libs/names/yes.go#Yes"},
				links:   both(startupLinked, toNames),
			},
			file: "libs/names/yes.go", body: "package names\n\nvar Asked int\n\nfunc Yes() bool {\n\tAsked++\n\treturn true\n}\n", want: every,
		},
		{
			name: "the writer of a registry an init function registers into writes another variable",
			cfg:  exampleConfig(t), before: registryMap(t, true, false),
			first: landed{
				src:     source{old: registry, updated: with(registry, map[string]string{"libs/i/w.go": registering("", "", pass)})},
				changes: []testimpact.Change{{Path: "libs/i/w.go", Status: 'A'}},
				atStart: []string{"libs/i/w.go#init", "libs/rules/api/hook.go#RegisterHook", "libs/rules/api/hook.go#registerHook"},
				links:   map[string][]string{"e2e/a": {mp + "libs/i"}, "e2e/b": {mp + "libs/i"}},
			},
			gate: narrowed,
			file: "libs/rules/api/hook.go", body: strings.Replace(hook, "\tregisteredHooks.list = append", "\tHooks++\n\tregisteredHooks.list = append", 1) + "\nvar Hooks int\n", want: everyRegistryTest,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := gatePicks(t, c.cfg, c.before, c.first); !slices.Equal(got, c.gate) {
				t.Errorf("the gate of the first landing picks %q, want %q", got, c.gate)
			}
			m := mapAfter(t, c.cfg, c.before, c.first)
			second := landed{src: source{old: c.first.src.updated, updated: with(c.first.src.updated, map[string]string{c.file: c.body})}, changes: []testimpact.Change{{Path: c.file, Status: 'M'}}}
			if second.src.old[c.file] == c.body {
				t.Fatalf("the second landing changes nothing")
			}
			if got := gatePicks(t, c.cfg, m, second); !slices.Equal(got, c.want) {
				t.Errorf("the gate of the second landing picks %q, want %q", got, c.want)
			}
		})
	}
}

// What the test binaries link is read with a recording, of however few
// tests. So a first-time import that no test runs for has one run, where
// nothing else is recorded: the cheapest of the binaries it links the
// package into anew.
func TestARecordingThatCarriesTestsRecordsOneWhereABinaryLinksAPackageAnew(t *testing.T) {
	t.Parallel()
	const (
		bare   = "package f\n\nconst F = 1\n"
		relink = "libs/i/a.go imports " + mp + "libs/f for the first time, and no other test runs: the next map learns what the test binaries link only from a recording, so one test runs"
	)
	both := []string{"e2e/a", "e2e/b"}
	listed := func() (source, []testimpact.Change) {
		return listedCall("libs/f", "package f\n\nimport \"regexp\"\n\nvar shape = regexp.MustCompile(\"^a$\")\n", nil)
	}
	cases := []struct {
		name string
		src  func() (source, []testimpact.Change)
		// linksA and linksB are what the two binaries link before.
		linksA, linksB []string
		tests          map[string][]string
		gate, want     []string
		reason         string
		// relinked are the binaries that link the package anew, as the plan
		// of the recording names them.
		relinked []string
	}{
		{name: "nothing else is recorded", linksA: startupLinked, linksB: startupLinked, want: []string{"e2e/b TestC"}, reason: relink, relinked: both},
		{name: "one binary links it already", linksA: startupLinked, linksB: append(slices.Clone(startupLinked), mp+"libs/f"), want: []string{"e2e/a TestB"}, reason: relink, relinked: []string{"e2e/a"}},
		{
			name: "two files import a package each",
			src: func() (source, []testimpact.Change) {
				src, changes := firstImport(map[string]string{"libs/f/f.go": bare, "libs/e/e.go": "package e\n\nconst E = 1\n"}, mp+"libs/f")
				src.updated["libs/i/b.go"] = "package i\n\nimport _ \"" + mp + "libs/e\"\n"
				return src, append(changes, testimpact.Change{Path: "libs/e/e.go", Status: 'A'}, testimpact.Change{Path: "libs/i/b.go", Status: 'A'})
			},
			linksA: startupLinked, linksB: startupLinked, want: []string{"e2e/b TestC"}, reason: relink, relinked: both,
		},
		{
			name: "every binary links it already", linksA: append(slices.Clone(startupLinked), mp+"libs/f"), linksB: append(slices.Clone(startupLinked), mp+"libs/f"),
		},
		{
			name: "a test is recorded for another reason",
			src: func() (source, []testimpact.Change) {
				src, changes := firstImport(map[string]string{"libs/f/f.go": bare}, mp+"libs/f")
				src.updated["libs/i/i.go"] = strings.Replace(src.old["libs/i/i.go"], "return q.Const", "return 2*q.Const", 1)
				return src, append(changes, testimpact.Change{Path: "libs/i/i.go", Status: 'M'})
			},
			linksA: startupLinked, linksB: startupLinked, gate: []string{"e2e/a TestA"}, want: []string{"e2e/a TestA"}, reason: "executed libs/i/i.go I, which changed", relinked: both,
		},
		{
			name: "a test the map does not hold is recorded", linksA: startupLinked, linksB: startupLinked,
			tests: map[string][]string{"e2e/a": {"TestA", "TestB"}, "e2e/b": {"TestC", "TestNew"}},
			gate:  []string{"e2e/b TestNew"}, want: []string{"e2e/b TestNew"}, reason: "the map does not hold it: new, or never recorded", relinked: both,
		},
		{
			name: "a listed call picks one test of each binary", src: listed, linksA: listedLinked, linksB: listedLinked,
			gate: []string{"e2e/a TestB", "e2e/b TestC"}, want: []string{"e2e/a TestB", "e2e/b TestC"},
			reason: "its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/a.go: " + listedProbe, relinked: both,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			src, changes := firstImport(map[string]string{"libs/f/f.go": bare}, mp+"libs/f")
			if c.src != nil {
				src, changes = c.src()
			}
			m := startupMap(nil)
			m.SetLinked(map[string][]string{"e2e/a": c.linksA, "e2e/b": c.linksB})
			tests := c.tests
			if tests == nil {
				tests = testsOf(m)
			}
			for _, carries := range []bool{false, true} {
				plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Source: src, Changes: changes, Carries: carries})
				want, relinked := c.gate, []string(nil)
				if carries {
					want, relinked = c.want, c.relinked
				}
				got, reasons := picksOf(t, plan)
				if !slices.Equal(got, want) {
					t.Errorf("a plan that carries tests = %v: picked %q (%q), want %q", carries, got, reasons, want)
				}
				if !slices.Equal(plan.Relinked, relinked) {
					t.Errorf("a plan that carries tests = %v: the binaries that link a package anew are %q, want %q", carries, plan.Relinked, relinked)
				}
				for _, reason := range reasons {
					if reason != c.reason {
						t.Errorf("a plan that carries tests = %v: reason %q, want %q", carries, reason, c.reason)
					}
				}
			}
		})
	}
}

// A variable's initialiser that calls a function of the workspace has every
// test of the binary execute it. A pure one is seen by none that does not
// read the variable, which is all the gate asks; a recording that carries
// tests records them all, and says why. One that calls none, or no longer,
// has no test execute more than its record says.
func TestARecordingThatCarriesTestsRecordsWhoeverRunsAFunctionOfTheWorkspaceAtStart(t *testing.T) {
	t.Parallel()
	const pattern = "var pattern = regexp.MustCompile(digits)"
	calls := func(variable, name string) string {
		return "its binary links the package libs/v, and the initialiser of " + variable + " in libs/v/v.go changed or is new, and the initialiser of " + variable + " is not pure: it calls " + name +
			", which every test of the binary executes from now on: a record carried to the next map would not say so"
	}
	cases := []struct {
		name, old, new string
		gate, want     []string
		reason         string
	}{
		{
			name: "a new variable that a function of another package makes",
			old:  pattern, new: pattern + "\n\nvar errBound = g.New(g.NotFound, \"bound\")",
			want: everyPureTest, reason: calls("errBound", "g.New"),
		},
		{
			name: "a new variable that a function of the package makes",
			old:  pattern, new: pattern + "\n\nvar errBad = newError(\"bad\")",
			want: everyPureTest, reason: calls("errBad", "newError"),
		},
		{
			name: "a pattern that a function of the workspace compiles",
			old:  pattern, new: "var pattern = g.Compile()",
			gate: []string{"e2e/a TestFast", "e2e/a TestRead", "e2e/b TestQuick"}, want: everyPureTest, reason: calls("pattern", "g.Compile"),
		},
		{
			name: "an initialiser that calls functions of the standard library alone",
			old:  pattern, new: "var pattern = regexp.MustCompile(digits + `x`)",
			gate: []string{"e2e/a TestFast", "e2e/a TestRead", "e2e/b TestQuick"}, want: []string{"e2e/a TestFast", "e2e/a TestRead", "e2e/b TestQuick"},
		},
		{
			name: "an initialiser that no longer calls a function of the workspace",
			old:  pattern + "\n\nvar errBad = newError(\"bad\")", new: pattern + "\n\nvar errBad = errors.New(\"bad\")",
		},
		{
			name: "a variable that goes, which a function of the workspace made",
			old:  pattern + "\n\nvar errBound = g.New(g.NotFound, \"bound\")", new: pattern,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := pureTree(pureFile("", c.old)), pureTree(pureFile("", c.new))
			for _, carries := range []bool{false, true} {
				plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: pureMap(), Tests: testsOf(pureMap()),
					Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: "libs/v/v.go", Status: 'M'}}, Carries: carries,
				})
				want := c.gate
				if carries {
					want = c.want
				}
				got, reasons := picksOf(t, plan)
				if !slices.Equal(got, want) {
					t.Errorf("a plan that carries tests = %v: picked %q (%q), want %q", carries, got, reasons, want)
				}
				if carries && c.reason != "" && !slices.Contains(slices.Collect(maps.Values(reasons)), c.reason) {
					t.Errorf("reasons %q, want %q among them", reasons, c.reason)
				}
			}
		})
	}
}

// An init function that only registers has every test of the binary execute
// the registry's writers: a recording that carries tests records them all.
// One that calls no writer has none do more than its record says.
func TestARecordingThatCarriesTestsRecordsWhoeverRunsARegistrysWriter(t *testing.T) {
	t.Parallel()
	const reason = "its binary links the package libs/i, whose init function in libs/i/w.go registers into registeredHooks: every test of the binary executes the registry's writers from now on, and a record carried to the next map would not say so"
	old := registryTree(nil)
	for _, c := range []struct {
		name, body string
		want       []string
	}{
		{"an init function that registers", registering("", "", pass), everyRegistryTest},
		{"an init function that does nothing", "package i\n\nfunc init() {}\n", []string{"e2e/a TestB", "e2e/b TestC"}},
	} {
		m := registryMap(t, true, false)
		plan := selectPlan(t, testimpact.Input{Config: exampleConfig(t), Map: m, Tests: testsOf(m),
			Source: source{old: old, updated: registryTree(map[string]string{"libs/i/w.go": c.body})}, Changes: []testimpact.Change{{Path: "libs/i/w.go", Status: 'A'}}, Carries: true,
		})
		got, reasons := picksOf(t, plan)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: picked %q (%q), want %q", c.name, got, reasons, c.want)
		}
		if len(got) == len(everyRegistryTest) && reasons["e2e/a TestB"] != reason {
			t.Errorf("%s: reason %q, want %q", c.name, reasons["e2e/a TestB"], reason)
		}
	}
}

// Where a file runs every test, none is carried: what the recording's
// failures are held against (Plan.Instead) is what the gate's rules pick.
func TestARecordingOfEveryTestIsHeldAgainstWhatTheGatesRulesPick(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	src, changes := firstImport(map[string]string{"libs/f/f.go": "package f\n\nconst F = 1\n", "libs/k/k.go": "package k\n\nconst K = 1\n\nvar kind = kinds(\"k\")\n\nfunc kinds(s string) string { return s }\n\nfunc init() { println() }\n"}, mp+"libs/f")
	changes = append(changes, testimpact.Change{Path: "libs/k/k.go", Status: 'M'}, testimpact.Change{Path: "go.work", Status: 'M'})
	m := startupMap(startupLinked)
	plan := selectPlan(t, testimpact.Input{Config: cfg, Map: m, Tests: testsOf(m), Source: src, Changes: changes, Carries: true})
	if plan.Mode != testimpact.ModeFull || plan.Instead == nil || len(plan.Instead.Picks) != 0 {
		t.Errorf("the plan is %s in place of %+v, want every test in place of a plan of none", plan.Mode, plan.Instead)
	}
}

// A recording of imported tests notes what the program they ran against links
// for the packages of its own tests alone (testimpact import). The tests
// carried beside them, of whatever package, run against the program as it is
// now: what it links anew reaches them, once that does something at start.
func TestARecordingOfImportedTestsTellsTheMapWhatTheCarriedOnesRunAgainst(t *testing.T) {
	t.Parallel()
	cfg := fixtureConfig(t)
	// The program of e2e/admin is another one than that of the others.
	graph := func(serverLinks []string, tests ...string) map[string]testimpact.Package {
		packages := map[string]testimpact.Package{"apps/admin": {Imports: []string{"libs/i"}}, "apps/server": {Imports: serverLinks}, "libs/f": {}, "libs/i": {}}
		for _, dir := range tests {
			packages[dir] = testimpact.Package{Imports: []string{"apps/server"}}
		}
		packages["e2e/admin"] = testimpact.Package{Imports: []string{"apps/admin"}}
		return packages
	}
	admin := passedTest("e2e/admin", "admin.spec.ts", 10, []string{"libs/i/i.go#I"})
	basket := passedTest("e2e/basket", "basket.spec.ts", 10, []string{"libs/i/i.go#I"})
	inbox := passedTest("e2e/inbox", "inbox.spec.ts", 20, []string{"libs/i/i.go#I"})
	const f = "package f\n\nconst F = 1\n"
	src := source{old: map[string]string{"libs/f/f.go": f}, updated: map[string]string{"libs/f/f.go": f + "\nfunc init() { println() }\n"}}
	for _, listed := range []bool{true, false} {
		before := testimpact.Build("c0", "web", nil, []testimpact.Recorded{admin, basket, inbox}, graph([]string{"libs/i"}, "e2e/basket", "e2e/inbox"))
		fresh := testimpact.Build("c1", "web", nil, []testimpact.Recorded{admin, basket}, graph([]string{"libs/f", "libs/i"}, "e2e/basket"))
		before.Imported, fresh.Imported = true, true
		if listed {
			was := []string{mp + "apps/server", mp + "libs/i"}
			before.SetLinked(map[string][]string{"e2e/admin": {mp + "libs/i"}, "e2e/basket": was, "e2e/inbox": was})
			fresh.SetLinked(map[string][]string{"e2e/admin": {mp + "libs/i"}, "e2e/basket": append([]string{mp + "libs/f"}, was...)})
		}
		m, err := testimpact.Carry(cfg, before, fresh, false, testsOf(before), func(string) bool { return false }, nil)
		if err != nil {
			t.Fatalf("carry: %v", err)
		}
		if _, ok := m.Linked["e2e/inbox"]; ok != listed {
			t.Errorf("go list names the programs = %v: the map lists what a carried test's program links = %v", listed, ok)
		}
		if _, ok := fresh.Packages["e2e/inbox"]; ok {
			t.Errorf("go list names the programs = %v: Carry changed the recording", listed)
		}
		got, reasons := picksOf(t, selectPlan(t, testimpact.Input{Config: cfg, Map: m, Tests: testsOf(m), Source: src, Changes: []testimpact.Change{{Path: "libs/f/f.go", Status: 'M'}}}))
		if want := []string{"e2e/basket basket.spec.ts", "e2e/inbox inbox.spec.ts"}; !slices.Equal(got, want) {
			t.Errorf("go list names the programs = %v: a package one of them links gets an init function: picked %q (%q), want %q", listed, got, reasons, want)
		}
	}
}
