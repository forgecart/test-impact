// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/forgecart/test-impact"
)

// countedSource is a source that counts what is asked of it: each reading of
// a version of a file, "old <file>", "new <file>" and "base <file>", and each
// listing of a directory, "list <directory>".
type countedSource struct {
	source
	base  map[string]string
	asked map[string]int
}

func (s countedSource) Old(file string) []byte {
	s.asked["old "+file]++
	return s.source.Old(file)
}

func (s countedSource) New(file string) []byte {
	s.asked["new "+file]++
	return s.source.New(file)
}

func (s countedSource) Base(file string) []byte {
	s.asked["base "+file]++
	return content(s.base, file)
}

func (s countedSource) GoFiles(dir string) []string {
	s.asked["list "+dir]++
	return s.source.GoFiles(dir)
}

func (s countedSource) TestFiles(dir string) []string {
	s.asked["list "+dir]++
	return s.source.TestFiles(dir)
}

// readingFixture is a change behind many landings: libs/l0 to libs/l19 landed
// since the map's commit, each a body and a constant that a package beside it
// names; the change edits libs/a, whose constant twenty packages name, libs/b,
// which a landing changed too, libs/c with a file that only its test file
// embeds, a helper of e2e/b's test file, a test function of e2e/c's, and a key
// of an embedded file, which libs/w names and, since the landing, libs/b.
func readingFixture(t *testing.T) (testimpact.Input, map[string]int) {
	t.Helper()
	old, base, updated := map[string]string{}, map[string]string{}, map[string]string{}
	put := func(file, was, landed, is string) { old[file], base[file], updated[file] = was, landed, is }
	packages := map[string]testimpact.Package{
		"libs/a": {}, "libs/b": {}, "e2e/a": {}, "e2e/b": {}, "e2e/c": {},
		"libs/text": {Embeds: []string{"libs/text/data/app.json"}, Patterns: []string{"data"}}, "libs/w": {Imports: []string{"libs/text"}},
	}
	var funcs []string
	in := testimpact.Input{Config: keyedConfig(t), Module: "e2e", Blocks: true}
	for i := range 20 {
		landed, user := fmt.Sprintf("libs/l%d", i), fmt.Sprintf("libs/u%d", i)
		body := func(n int) string {
			return fmt.Sprintf("package l%d\n\nconst Most = %d\n\nfunc Landed() int { return %d }\n", i, n, n)
		}
		put(landed+"/l.go", body(1), body(2), body(2))
		names := fmt.Sprintf("package u%d\n\nimport (\n\t\"example.com/repo/libs/a\"\n\t\"example.com/repo/%s\"\n)\n\nvar both = a.Limit + l%d.Most\n\nfunc User() int { return both + a.Limit }\n", i, landed, i)
		put(user+"/u.go", names, names, names)
		packages[landed], packages[user] = testimpact.Package{}, testimpact.Package{Imports: []string{"libs/a", landed}}
		packages["e2e/a"] = testimpact.Package{Imports: append(packages["e2e/a"].Imports, user, "libs/b")}
		funcs = append(funcs, landed+"/l.go#Landed", user+"/u.go#User")
		in.Since = append(in.Since, testimpact.Change{Path: landed + "/l.go", Status: 'M'})
	}
	limit := func(n int) string {
		return fmt.Sprintf("package a\n\nconst Limit = %d\n\nfunc A() int { return %d }\n", n, n)
	}
	put("libs/a/a.go", limit(1), limit(1), limit(2))
	both := func(first, second int) string {
		return fmt.Sprintf("package b\n\nfunc First() int { return %d }\n\nfunc Second() int { return %d }\n", first, second)
	}
	const later = "\nfunc Later() string { return \"app.late\" }\n"
	put("libs/b/b.go", both(1, 1), both(2, 1)+later, both(2, 2)+later)
	in.Since = append(in.Since, testimpact.Change{Path: "libs/b/b.go", Status: 'M'})
	put("libs/c/c.go", "package c\n\nconst C = 1\n", "package c\n\nconst C = 1\n", "package c\n\nconst C = 2\n")
	put("libs/c/c.txt", "one\n", "one\n", "two\n")
	const embeds = "package c\n\nimport _ \"embed\"\n\n//go:embed c.txt\nvar text string\n"
	put("libs/c/c_test.go", embeds, embeds, embeds)
	packages["libs/c"] = testimpact.Package{Patterns: []string{"c.txt"}}
	helper := "package b\n\nfunc help() int { return %d }\n\nfunc TestHelps(t *testing.T) { help() }\n\nfunc TestAlone(t *testing.T) {}\n"
	put("e2e/b/b_test.go", fmt.Sprintf(helper, 1), fmt.Sprintf(helper, 1), fmt.Sprintf(helper, 2))
	own := "package c\n\nfunc TestOwn(t *testing.T) { _ = %d }\n\nfunc TestOther(t *testing.T) {}\n"
	put("e2e/c/c_test.go", fmt.Sprintf(own, 1), fmt.Sprintf(own, 1), fmt.Sprintf(own, 2))
	text, late := keyedTree("")["libs/text/text.go"], "package w\n\nfunc Late() string { return \"app.late\" }\n"
	put("libs/text/text.go", text, text, text)
	put("libs/w/w.go", late, late, late)
	put("libs/text/data/app.json", `{"app.late": "Late."}`, `{"app.late": "Late."}`, `{"app.late": "Too late."}`)
	for _, file := range []string{
		"libs/a/a.go", "libs/b/b.go", "libs/c/c.go", "libs/c/c.txt",
		"e2e/b/b_test.go", "e2e/c/c_test.go", "libs/text/data/app.json",
	} {
		in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: 'M'})
	}
	funcs = append(funcs, "libs/a/a.go#A", "libs/b/b.go#First", "libs/b/b.go#Second")
	const load = "libs/text/text.go#Load"
	recorded := []testimpact.Recorded{
		passedTest("e2e/a", "TestEvery", 10, funcs), passedTest("e2e/a", "TestLate", 10, []string{load, "libs/w/w.go#Late"}),
		passedTest("e2e/a", "TestLoads", 10, []string{load}), passedTest("libs/text", "TestRules", 10, []string{load}),
		passedTest("e2e/b", "TestHelps", 10, nil), passedTest("e2e/b", "TestAlone", 10, nil),
		passedTest("e2e/c", "TestOwn", 10, nil), passedTest("e2e/c", "TestOther", 10, nil),
	}
	names := []string{"TestEvery", "TestLate", "TestLoads"}
	for i := range 20 {
		name := fmt.Sprintf("TestUser%d", i)
		names = append(names, name)
		recorded = append(recorded, passedTest("e2e/a", name, 10, []string{fmt.Sprintf("libs/l%d/l.go#Landed", i), fmt.Sprintf("libs/u%d/u.go#User", i)}))
	}
	in.Map = testimpact.Build("c0", "e2e", []string{"libs/text/text.go#Keys"}, recorded, packages)
	in.Tests = map[string][]string{"e2e/a": names, "e2e/b": {"TestAlone", "TestHelps"}, "e2e/c": {"TestOther", "TestOwn"}, "libs/text": {"TestRules"}}
	in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, "libs/a/a.go#A")}
	asked := map[string]int{}
	in.Source = countedSource{source: source{old: old, updated: updated}, base: base, asked: asked}
	return in, asked
}

// The levels of a plan are judged by a selection each, which differ in their
// levels alone: what one has read the others do not read again. So a plan of
// six selections reads what one of them reads, and lists what one lists,
// however many files landed since the map's commit. The count is of what is
// asked of the source, not of the time, which says nothing on a busy machine.
func TestTheSelectionsAtTheLevelsReadNothingAgain(t *testing.T) {
	t.Parallel()
	in, asked := readingFixture(t)
	in = withTrust(in, map[testimpact.RuleID][]string{testimpact.RuleSometimes: {"package", "function"}})
	plan := selectPlan(t, in)
	got, reasons := picked(plan)
	for _, left := range []string{"TestAlone", "TestOther", "TestLoads"} {
		if slices.Contains(got, left) {
			t.Errorf("the plan picks %s: %s", left, reasons[left])
		}
	}
	if len(got) != 25 {
		t.Fatalf("the plan picks %q, want every test but three", got)
	}
	clear(asked)
	one := testimpact.SelectAfter(testimpact.Plan{}, in)
	first := maps.Clone(asked)
	if got := first["new libs/u7/u.go"]; got == 0 {
		t.Fatal("a selection does not read the users of a changed name")
	}
	levels, err := testimpact.ParseLevels("sometimes=function")
	if err != nil {
		t.Fatalf("levels: %v", err)
	}
	since := testimpact.SinceRead(one)
	pl, selections := testimpact.ShadowLevels(in, one, levels, "", nil)
	if selections != 5 || len(pl.Next) != 4 {
		t.Fatalf("%d selections and %d next levels, want 5 (the effective levels and each rule's next one) and 4", selections, len(pl.Next))
	}
	for _, what := range slices.Sorted(maps.Keys(asked)) {
		if again := asked[what] - first[what]; again > 0 {
			t.Errorf("%s: asked %d times by the first selection and %d times more by the %d others", what, first[what], again, selections)
		}
	}
	if testimpact.SinceRead(one) != since {
		t.Error("the files since the map's commit were selected anew for another level: they are judged at the widest levels, whatever the plan's")
	}
	// Each of them reads as much where it shares nothing.
	clear(asked)
	narrow := in
	narrow.Levels = levels
	if _, reached := testimpact.SelectReached(narrow); len(reached) == 0 {
		t.Error("the plan at the levels reaches no test by code")
	}
	for _, what := range []string{"new libs/u7/u.go", "old libs/l7/l.go", "base libs/b/b.go"} {
		if asked[what] == 0 || asked[what] != first[what] {
			t.Errorf("%s: a selection by itself asks %d times, the first of a plan %d times", what, asked[what], first[what])
		}
	}
}

// What a reading notes, each selection of the plan that takes it notes, once:
// the plan of a level says the same whether its selection read or not.
func TestASharedReadingIsNotedByEachSelection(t *testing.T) {
	t.Parallel()
	const note = "the type T of libs/p gained a method"
	first, second, reads := testimpact.KeptNotes(note)
	if reads != 1 {
		t.Errorf("read %d times for two selections of a plan", reads)
	}
	for _, notes := range [][]string{first, second} {
		if !slices.Equal(notes, []string{note}) {
			t.Errorf("a selection notes %q, want %q once", notes, note)
		}
	}
}

// A selection judges a file of the change apart from what landed in it, and
// has the stale pass judge the landing. So it knows of the landing where
// another selection of the plan read what asked for it.
func TestALandingAReadingCameByIsKnownToEachSelection(t *testing.T) {
	t.Parallel()
	in, _ := readingFixture(t)
	if first, second := testimpact.KeptLanding(in, "libs/b/b.go"); !first || !second {
		t.Errorf("the selection that read knows of the landing: %v, the one that takes the reading: %v, want both", first, second)
	}
	if first, second := testimpact.KeptLanding(in, "libs/a/a.go"); first || second {
		t.Errorf("a landing is known in a file only the change touched: %v, %v", first, second)
	}
}

// A reason of a whole package is given once to each test that executed the
// package: the index names each of them once, however many functions of the
// package it executed.
func TestTheTestsOfAPackageAreNamedOnce(t *testing.T) {
	t.Parallel()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/a", "TestTwo", 10, []string{"libs/p/p.go#F", "libs/p/q.go#G"}),
		passedTest("e2e/a", "TestOther", 10, []string{"libs/z/z.go#Z"}),
		passedTest("e2e/a", "TestG", 10, []string{"libs/p/q.go#G", "libs/p/q.go#H"}),
	}, nil)
	got := testimpact.Executors(fixtureConfig(t), m, "libs/p")
	var names []string
	for _, at := range got {
		names = append(names, m.Tests[at].Name)
	}
	slices.Sort(names)
	if want := []string{"TestG", "TestTwo"}; !slices.Equal(names, want) {
		t.Errorf("the tests of libs/p are %q, want %q, each once", names, want)
	}
	if got := testimpact.Executors(fixtureConfig(t), m, "libs/none"); len(got) != 0 {
		t.Errorf("a package no test executed has the tests %v", got)
	}
}
