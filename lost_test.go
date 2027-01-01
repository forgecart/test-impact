// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are about a function that a test executed and that a
// landing took away (Test.Lost).

const (
	shipFile, labelFile = "libs/ship/ship.go", "libs/ship/label.go"
	quote, price        = shipFile + "#quote", shipFile + "#Price"
	lostReason          = labelFile + " changed, in a package a function of which it executed and the tree no longer has under that name"
)

// wentCase is a landing that took libs/ship/ship.go#quote, which TestPlaces
// executed, and the recording after it. TestOther executed nothing of libs/ship.
type wentCase struct {
	// end edits TestPlaces as the recording saw it, and others is set for a
	// recording of TestOther alone.
	end    func(t *testimpact.Test)
	others bool
	// sometimes marks quote in the map before, and sure is a function of libs/ship
	// that TestPlaces executed too, that went and that is not marked.
	sometimes bool
	sure      string
	// moved is where a function of quote's name is now.
	moved string
	// config and before edit the config and the map before.
	config func(cfg *testimpact.Config)
	before func(m *testimpact.Map)
}

// wentTests are the tests of a wentCase.
var wentTests = map[string][]string{"e2e/a": {"TestOther", "TestPlaces"}}

// carry makes the map of the landing.
func (c wentCase) carry(t *testing.T) (*testimpact.Config, *testimpact.Map) {
	t.Helper()
	places := []string{"libs/boot/boot.go#Start", quote}
	if c.sure != "" {
		places = append(places, c.sure)
	}
	before := testimpact.Build("c0", "e2e", []string{labelFile + "#Label"}, []testimpact.Recorded{
		passedTest("e2e/a", "TestPlaces", 2, places), passedTest("e2e/a", "TestOther", 1, []string{"libs/z/z.go#Z"}),
	}, nil)
	if c.sometimes {
		before.Sometimes = []int{slices.Index(before.Funcs, quote)}
	}
	now := passedTest("e2e/a", "TestPlaces", 2, []string{"libs/boot/boot.go#Start", price})
	if c.end != nil {
		c.end(&now.Test)
	}
	if c.others {
		now = passedTest("e2e/a", "TestOther", 1, []string{"libs/z/z.go#Z"})
	}
	fresh := testimpact.Build("c1", "e2e", nil, []testimpact.Recorded{now}, nil)
	cfg := fixtureConfig(t)
	if c.config != nil {
		c.config(cfg)
	}
	if c.before != nil {
		c.before(before)
	}
	known := []string{price}
	if c.moved != "" {
		known = append(known, c.moved)
	}
	m, err := testimpact.Carry(cfg, before, fresh, false, wentTests, func(key string) bool { return key == quote || key == c.sure }, known)
	if err != nil {
		t.Fatalf("carry: %v", err)
	}
	return cfg, m
}

// changing is a change of the body of a function of a file, judged by the map.
func changing(cfg *testimpact.Config, m *testimpact.Map, file, fn string) testimpact.Input {
	body := func(value string) string { return "package p\n\nfunc " + fn + "() int { return " + value + " }\n" }
	return testimpact.Input{
		Config: cfg, Map: m, Tests: wentTests, Changes: []testimpact.Change{{Path: file, Status: 'M'}},
		Source: source{old: map[string]string{file: body("1")}, updated: map[string]string{file: body("2")}},
	}
}

// placesOf returns the record of TestPlaces.
func placesOf(m *testimpact.Map) *testimpact.Test {
	return &m.Tests[slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == "TestPlaces" })]
}

// A recording that ran the test to its end on the tree without the function says
// what the test executes now. Every other leaves the package of the function with
// the test, and so does the mark of one that a test executes only sometimes.
func TestARecordingToTheEndSaysWhatATestExecutesInPlaceOfAFunctionThatWent(t *testing.T) {
	t.Parallel()
	const gone = labelFile + "#gone"
	proxy := func(cfg *testimpact.Config) {
		cfg.Variants = []testimpact.Variant{{Name: "proxy", Tags: []string{"viaproxy"}}}
	}
	for _, c := range []struct {
		name string
		wentCase
		// lost and sometimes are what the map lists, and wide and narrow say
		// whether a change of label.go picks the test for the package at
		// sometimes=package and at sometimes=function.
		lost, flickers string
		wide, narrow   bool
	}{
		{name: "it passed"},
		{name: "it failed", wentCase: wentCase{end: func(t *testimpact.Test) { t.Passed = false }}, lost: "libs/ship", wide: true, narrow: true},
		{name: "it skipped itself", wentCase: wentCase{end: func(t *testimpact.Test) { t.Skipped = true }}, lost: "libs/ship", wide: true, narrow: true},
		{name: "it lost a process", wentCase: wentCase{end: func(t *testimpact.Test) { t.ChildLost = true }}, lost: "libs/ship", wide: true, narrow: true},
		{name: "another test was recorded", wentCase: wentCase{others: true}, lost: "libs/ship", wide: true, narrow: true},
		{name: "another was, and the function is one executed only sometimes", wentCase: wentCase{others: true, sometimes: true}, lost: "libs/ship", wide: true, narrow: true},
		{name: "another was, and the function moved", wentCase: wentCase{others: true, moved: "libs/rate/rate.go#quote"}, lost: "libs/ship libs/rate", wide: true, narrow: true},
		{name: "it failed, and the function is one executed only sometimes", wentCase: wentCase{sometimes: true, end: func(t *testimpact.Test) { t.Passed = false }}, lost: "libs/ship", wide: true, narrow: true},
		{name: "the function is one executed only sometimes", wentCase: wentCase{sometimes: true}, lost: "libs/ship", flickers: "libs/ship", wide: true},
		{name: "it is, and moved", wentCase: wentCase{sometimes: true, moved: "libs/rate/rate.go#quote"}, lost: "libs/ship libs/rate", flickers: "libs/ship libs/rate", wide: true},
		{name: "it is, and another went that is not", wentCase: wentCase{sometimes: true, sure: gone}, lost: "libs/ship", flickers: "libs/ship", wide: true},
		{name: "the recording lacks a pass", wentCase: wentCase{config: proxy, before: func(m *testimpact.Map) { m.Variants = []string{"proxy"} }}, lost: "libs/ship", wide: true, narrow: true},
		{name: "the map before lacks it too", wentCase: wentCase{config: proxy}},
	} {
		cfg, m := c.carry(t)
		test := placesOf(m)
		if got, flickers := strings.Join(test.Lost, " "), strings.Join(test.LostSometimes, " "); got != c.lost || flickers != c.flickers {
			t.Errorf("%s: the test lost %q, %q of it sometimes, want %q and %q", c.name, got, flickers, c.lost, c.flickers)
		}
		for level, want := range map[string]bool{"": c.wide, "function": c.narrow} {
			in := changing(cfg, m, labelFile, "Label")
			in.Levels.Sometimes = level
			_, reasons := everyReason(selectPlan(t, in))
			if got := strings.Contains(reasons["TestPlaces"], lostReason); got != want {
				t.Errorf("%s, at the level %q: picked for %q, want it picked for the package: %t", c.name, level, reasons["TestPlaces"], want)
			}
		}
	}
	// What the test executes now is in its record.
	cfg, m := wentCase{}.carry(t)
	if got, reasons := picked(selectPlan(t, changing(cfg, m, shipFile, "Price"))); !slices.Equal(got, []string{"TestPlaces"}) || !strings.HasPrefix(reasons["TestPlaces"], "executed "+shipFile+" Price") {
		t.Errorf("a change of what it executes now picked %q (%q)", got, reasons)
	}
}

// The level sometimes=function leaves the test out, and the plan says by which
// rule. The next recording of other tests keeps what the map says, until a landing
// takes another function of the package that the test executed; the next of the
// test clears it. A version that does not know the field picks for the package.
func TestAFunctionThatWentAndWasExecutedSometimesIsOfThatRule(t *testing.T) {
	t.Parallel()
	cfg, m := wentCase{sometimes: true}.carry(t)
	in := withTrust(changing(cfg, m, labelFile, "Label"), everyRuleNarrows())
	_, levels := shadowOf(t, in, "sometimes=function", "")
	if want := map[string][]string{"sometimes": {"e2e/a TestPlaces"}}; levels.Picked != 0 || !maps.EqualFunc(levels.Dropped, want, slices.Equal) {
		t.Errorf("the levels pick %d tests and drop %q, want none and %q", levels.Picked, levels.Dropped, want)
	}

	again := func(name string, gone string, funcs ...string) *testimpact.Test {
		fresh := testimpact.Build("c2", "e2e", nil, []testimpact.Recorded{passedTest("e2e/a", name, 1, funcs)}, nil)
		next, err := testimpact.Carry(cfg, m, fresh, false, wentTests, func(key string) bool { return key == gone }, nil)
		if err != nil {
			t.Fatalf("carry: %v", err)
		}
		return placesOf(next)
	}
	if test := again("TestOther", "", "libs/z/z.go#Z"); !slices.Equal(test.Lost, []string{"libs/ship"}) || !slices.Equal(test.LostSometimes, test.Lost) {
		t.Errorf("carried, it lost %q, %q of it sometimes", test.Lost, test.LostSometimes)
	}
	if test := again("TestOther", price, "libs/z/z.go#Z"); !slices.Equal(test.Lost, []string{"libs/ship"}) || len(test.LostSometimes) != 0 {
		t.Errorf("carried after another function went, it lost %q, %q of it sometimes", test.Lost, test.LostSometimes)
	}
	if test := again("TestPlaces", "", price); len(test.Lost)+len(test.LostSometimes) != 0 {
		t.Errorf("recorded again, it lost %q, %q of it sometimes", test.Lost, test.LostSometimes)
	}

	placesOf(m).LostSometimes = nil
	in.Levels.Sometimes = "function"
	if got := ids(selectPlan(t, in)); !slices.Equal(got, []string{"e2e/a TestPlaces"}) {
		t.Errorf("without the field the plan picks %q", got)
	}
}

// A package stands for functions executed only sometimes alone where the record
// of each pass that lists it says so.
func TestTwoPassesSayTogetherWhatWasLostSometimes(t *testing.T) {
	t.Parallel()
	shard := func(variant string, lost, sometimes []string) *testimpact.Map {
		return passShard(variant, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/host", Name: "TestQuery", Passed: true, Lost: lost, LostSometimes: sometimes}}, nil, nil)
	}
	plain := shard("", []string{"libs/a", "libs/b", "libs/c"}, []string{"libs/a", "libs/b"})
	proxy := shard("proxy", []string{"libs/a", "libs/b", "libs/d"}, []string{"libs/a", "libs/d"})
	for _, passes := range [][]*testimpact.Map{{plain, proxy}, {proxy, plain}} {
		merged, err := testimpact.Merge(passes)
		if err != nil {
			t.Fatalf("merge: %v", err)
		}
		if test := merged.Tests[0]; strings.Join(test.Lost, " ") != "libs/a libs/b libs/c libs/d" || strings.Join(test.LostSometimes, " ") != "libs/a libs/d" {
			t.Errorf("together they lost %q, %q of it sometimes", test.Lost, test.LostSometimes)
		}
	}
}

// Every rule that picks a test for a package of which it lost a function leaves it
// out at sometimes=function where that is one a test executes only sometimes, and
// picks it at sometimes=package.
func TestEveryRuleOfAFunctionThatWentFollowsTheLevel(t *testing.T) {
	t.Parallel()
	const text, appFile = "libs/text/text.go", "libs/app/app.go"
	lose := func(m *testimpact.Map, name string, sometimes bool, dir string) {
		test := &m.Tests[slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == name })]
		if test.Lost = []string{dir}; sometimes {
			test.LostSometimes = test.Lost
		}
	}
	tree, late := keyedTree(appGo), keyedTree(appGo)
	late["libs/text/data/app.json"] = lateChanged
	for _, c := range []struct {
		name, test string
		// plan plans with a test that lost a function, at some levels.
		plan func(t *testing.T, sometimes bool, levels testimpact.Levels) testimpact.Plan
	}{
		{"a key of an embedded file", "TestEarly", func(t *testing.T, sometimes bool, levels testimpact.Levels) testimpact.Plan {
			m := keyedMap(nil)
			lose(m, "TestEarly", sometimes, path.Dir(appFile))
			return selectPlan(t, testimpact.Input{Config: keyedConfig(t), Map: m, Tests: keyedTests(), Levels: levels, Source: source{old: tree, updated: late}, Changes: differing(tree, late, tree)})
		}},
		{"the readers of an embedded file", "TestHelper", func(t *testing.T, sometimes bool, levels testimpact.Levels) testimpact.Plan {
			m := keyedMap(nil)
			lose(m, "TestHelper", sometimes, path.Dir(text))
			return selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: keyedTests(), Levels: levels, Source: source{old: tree, updated: late}, Changes: differing(tree, late, tree)})
		}},
		{"what sees a newcomer of a proto file", "TestApart", func(t *testing.T, sometimes bool, levels testimpact.Levels) testimpact.Plan {
			_, _, plan := deskCase{desk: tracked, levels: levels, more: map[string]string{seeFile: seeing("count(name)", "func List() { types.RangeFiles(nil) }")}, change: func(in *testimpact.Input) {
				lose(in.Map, "TestApart", sometimes, path.Dir(seeFile))
			}}.plan(t)
			return plan
		}},
		{"the code of a proto file", "TestIdle", func(t *testing.T, sometimes bool, levels testimpact.Levels) testimpact.Plan {
			_, _, plan := deskCase{desk: deskEdit("string name = 1;", "string name = 1;\n  string row = 2;"), levels: levels, change: func(in *testimpact.Input) {
				lose(in.Map, "TestIdle", sometimes, deskGen)
			}}.plan(t)
			return plan
		}},
		{"a method that a type gained", "TestUse", func(t *testing.T, sometimes bool, levels testimpact.Levels) testimpact.Plan {
			const file = "libs/p/p.go"
			old := map[string]string{
				file:             "package p\n\ntype Step struct{ n int }\n\nfunc (s Step) Serve() int { return s.n }\n\nfunc Take(Step) {}\n",
				"libs/p/list.go": "package p\n\nimport \"reflect\"\n\nfunc Count(v any) int { return reflect.TypeOf(v).NumMethod() }\n",
			}
			updated := treeWith(old, map[string]string{file: old[file] + "\nfunc (s Step) Half() int { return s.n / 2 }\n"})
			m := testimpact.Build("c0", "e2e", []string{"libs/p/list.go#Count"}, []testimpact.Recorded{
				passedTest("e2e/a", "TestOther", 1, []string{file + "#Step.Serve"}), passedTest("e2e/a", "TestUse", 2, []string{file + "#Take"}),
			}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}})
			m.Methods = &testimpact.Methods{Version: testimpact.MethodsVersion}
			m.SetLinked(map[string][]string{"e2e/a": {mp + "libs/p"}})
			lose(m, "TestUse", sometimes, "libs/p")
			return selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: map[string][]string{"e2e/a": {"TestOther", "TestUse"}}, Levels: levels, Source: source{old: old, updated: updated}, Changes: changesBetween(old, updated)})
		}},
	} {
		for _, sometimes := range []bool{false, true} {
			for _, level := range []string{"", "function"} {
				got, reasons := everyReason(c.plan(t, sometimes, testimpact.Levels{Sometimes: level}))
				if want := !sometimes || level == ""; slices.Contains(got, c.test) != want {
					t.Errorf("%s, a function executed only sometimes: %t, at the level %q: %s is picked for %q, want it picked: %t", c.name, sometimes, level, c.test, reasons[c.test], want)
				}
			}
		}
	}
}
