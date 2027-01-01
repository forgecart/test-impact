// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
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

// A block that a test executed in one recording and not in another may be missing
// from the next recording by chance too. The map marks it at its function, so where
// that function went, nobody knows that the test left it: the package stays with the
// test, and a change of the block under its new name picks the test at every level,
// as it does where the function was edited and kept its name.
func TestABlockExecutedSometimesKeepsThePackageOfAFunctionThatWent(t *testing.T) {
	t.Parallel()
	const route, wayto, runs = routePath + "#Route", routePath + "#Wayto", routePath + "#run"
	head := map[string][]string{"libs/p": {"TestMint"}}
	recorded := func(commit, src, run string) *testimpact.Map {
		tests, layouts := recordRoute(t, src, map[string]string{"TestMint": routeRuns[run]})
		return testimpact.BuildBlocks(commit, "libs/p", nil, tests, routePackages, layouts)
	}
	carried := func(before, fresh *testimpact.Map, gone string, known ...string) *testimpact.Map {
		m, err := testimpact.Carry(fixtureConfig(t), before, fresh, false, head, func(key string) bool { return key == gone }, known)
		if err != nil {
			t.Fatalf("carry: %v", err)
		}
		return m
	}
	same := recorded("c0", routeFile, "TestMint")
	// The case "end" ran in the second of the two recordings alone.
	apart := carried(same, recorded("c1", routeFile, "TestEnd"), "")
	// Of these two the function itself is marked, and a block of it in the second.
	flickers, both := *same, *apart
	flickers.Sometimes, both.Sometimes = []int{slices.Index(same.Funcs, route)}, []int{slices.Index(apart.Funcs, route)}
	renamed := strings.ReplaceAll(routeFile, "Route", "Wayto")
	edited := strings.Replace(routeFile, `"none"`, `"nil!"`, 1)
	for _, c := range []struct {
		name, src, gone string
		before          *testimpact.Map
		known           []string
		// lost and sometimes are what the map lists, and wide and narrow say
		// whether a change of the case "end" picks the test at sometimes=package
		// and at sometimes=function.
		lost, sometimes string
		wide, narrow    bool
	}{
		{"edited, a block of it sometimes", edited, "", apart, []string{route, runs}, "", "", true, true},
		{"renamed, a block of it sometimes", renamed, route, apart, []string{wayto, runs}, "libs/p", "", true, true},
		{"renamed, all of it sometimes", renamed, route, &flickers, []string{wayto, runs}, "libs/p", "libs/p", true, false},
		{"renamed, all of it sometimes and a block of it too", renamed, route, &both, []string{wayto, runs}, "libs/p", "", true, true},
		{"renamed, every block of it each time", renamed, route, same, []string{wayto, runs}, "", "", false, false},
	} {
		// This recording does not take the case "end".
		m := carried(c.before, recorded("c2", c.src, "TestMint"), c.gone, c.known...)
		if test := m.Tests[0]; strings.Join(test.Lost, " ") != c.lost || strings.Join(test.LostSometimes, " ") != c.sometimes {
			t.Errorf("%s: the test lost %q, %q of it sometimes, want %q and %q", c.name, test.Lost, test.LostSometimes, c.lost, c.sometimes)
		}
		for level, want := range map[string]bool{"": c.wide, "function": c.narrow} {
			in := testimpact.Input{
				Config: fixtureConfig(t), Map: m, Blocks: true, Tests: head, Changes: []testimpact.Change{{Path: routePath, Status: 'M'}},
				Source: source{old: map[string]string{routePath: c.src}, updated: map[string]string{routePath: strings.Replace(c.src, `out = "end"`, `out = "broken"`, 1)}},
			}
			in.Levels.Sometimes = level
			if got, reasons := everyReason(selectPlan(t, in)); slices.Contains(got, "TestMint") != want {
				t.Errorf("%s, at the level %q: a change of the case \"end\" picks %q for %q, want TestMint: %t", c.name, level, got, reasons["TestMint"], want)
			}
		}
	}
}

// passesCase are two recordings of TestPlaces in two passes, the plain one and that
// of the variant proxy, with a landing between them that took libs/ship/ship.go#quote
// and brought Price in its place. Each of the four says how the test ended in it.
type passesCase struct {
	name                                 string
	plain, proxy, plainAfter, proxyAfter passEnd
	// kept says that the test keeps libs/ship.
	kept bool
}

// passEnd is how a test ended in one pass of a recording: what it executed there,
// and whether it skipped itself. absent is set where no shard of the pass holds the
// test, and none where the recording has no shard of the pass. part is what the
// pass's one shard that is there says of itself (Map.Shard).
type passEnd struct {
	funcs                 []string
	skipped, absent, none bool
	part                  string
}

var (
	passStart  = passEnd{funcs: []string{"libs/boot/boot.go#Start"}}
	passQuote  = passEnd{funcs: []string{"libs/boot/boot.go#Start", quote}}
	passPrice  = passEnd{funcs: []string{"libs/boot/boot.go#Start", price}}
	passSkip   = passEnd{funcs: []string{"libs/boot/boot.go#Start"}, skipped: true}
	passAbsent = passEnd{absent: true}
	passNone   = passEnd{none: true}
)

// recordPasses makes the map of a recording of two passes, as merge does. Each holds
// TestOther.
func recordPasses(t *testing.T, commit string, plain, proxy passEnd) *testimpact.Map {
	t.Helper()
	var shards []*testimpact.Map
	for variant, end := range map[string]passEnd{"": plain, "proxy": proxy} {
		if end.none {
			continue
		}
		tests := []testimpact.Recorded{passedTest("e2e/a", "TestOther", 1, []string{"libs/z/z.go#Z"})}
		if !end.absent {
			places := passedTest("e2e/a", "TestPlaces", 2, end.funcs)
			places.Skipped = end.skipped
			tests = append(tests, places)
		}
		shard := testimpact.Build(commit, "e2e", nil, tests, nil)
		shard.Variant, shard.Shard = variant, end.part
		shards = append(shards, shard)
	}
	m, err := testimpact.Merge(shards)
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	return m
}

// proxyConfig declares the variant proxy.
func proxyConfig(t *testing.T) *testimpact.Config {
	t.Helper()
	cfg := fixtureConfig(t)
	cfg.Variants = []testimpact.Variant{{Name: "proxy", Tags: []string{"viaproxy"}}}
	return cfg
}

// carryPasses makes the map of a landing that took quote, or nothing where went is
// false.
func carryPasses(t *testing.T, before, fresh *testimpact.Map, went bool) *testimpact.Map {
	t.Helper()
	m, err := testimpact.Carry(proxyConfig(t), before, fresh, false, wentTests, func(key string) bool { return went && key == quote }, []string{price})
	if err != nil {
		t.Fatalf("carry: %v", err)
	}
	return m
}

// check carries the case over its landing. A test that keeps the package is picked
// for a change of what came in the place of the function that went.
func (c passesCase) check(t *testing.T) {
	t.Helper()
	m := carryPasses(t, recordPasses(t, "c0", c.plain, c.proxy), recordPasses(t, "c1", c.plainAfter, c.proxyAfter), true)
	_, reasons := everyReason(selectPlan(t, changing(proxyConfig(t), m, labelFile, "Label")))
	if test, kept := placesOf(m), strings.Contains(reasons["TestPlaces"], lostReason); kept != c.kept || slices.Equal(test.Lost, []string{"libs/ship"}) != c.kept || len(test.LostSometimes) != 0 {
		t.Errorf("%s: the test lost %q, %q of it sometimes, and is picked for %q; want it picked for the package: %t", c.name, test.Lost, test.LostSometimes, reasons["TestPlaces"], c.kept)
	}
}

// A test that skipped itself in one of two passes did not run to its end in that
// one: what it executes there in place of a function that went is not known, whatever
// the other pass says.
func TestAPassThatATestSkippedKeepsWhatItLost(t *testing.T) {
	t.Parallel()
	for _, c := range []passesCase{
		{"both passes ran it", passStart, passQuote, passStart, passPrice, false},
		{"the variant's pass skipped it", passStart, passQuote, passStart, passSkip, true},
		{"the plain pass skipped it", passQuote, passStart, passSkip, passStart, true},
	} {
		c.check(t)
	}
}

// A shard of a pass that was lost leaves the records of its tests in the other pass
// alone, beside the other shards of the pass: nobody knows what they execute in it.
func TestALostShardOfAPassKeepsWhatItsTestsLost(t *testing.T) {
	t.Parallel()
	for _, c := range []passesCase{
		{"the shard of the variant's pass is lost", passStart, passQuote, passStart, passAbsent, true},
		{"the shard of the plain pass is lost", passQuote, passStart, passAbsent, passStart, true},
		{"every shard of the variant's pass is lost", passStart, passQuote, passStart, passNone, true},
		{"every shard of the plain pass is lost", passQuote, passStart, passNone, passStart, true},
	} {
		c.check(t)
	}
}

// A test that one pass alone runs is not held for the other: its package goes with the
// function that went, as in a module of one pass. That a pass ran it once counts, for
// its record holds what it did there.
func TestAPassThatNeverRanATestIsNotWaitedFor(t *testing.T) {
	t.Parallel()
	for _, c := range []passesCase{
		{"no shard of the variant's pass ever held it", passQuote, passAbsent, passPrice, passAbsent, false},
		{"it skips itself in the variant's pass", passQuote, passSkip, passPrice, passSkip, false},
		{"no shard of the plain pass ever held it", passAbsent, passQuote, passAbsent, passPrice, false},
		{"it skips itself in the plain pass", passSkip, passQuote, passSkip, passPrice, false},
		{"the variant's pass runs it for the first time", passQuote, passAbsent, passPrice, passStart, false},
		{"the variant's pass is new, and it skips itself there", passQuote, passNone, passPrice, passSkip, false},
	} {
		c.check(t)
	}
	// It ran in the variant's pass, and has skipped itself there since a recording
	// before the landing that took the function.
	m := carryPasses(t, recordPasses(t, "c0", passStart, passQuote), recordPasses(t, "c1", passStart, passSkip), false)
	m = carryPasses(t, m, recordPasses(t, "c2", passStart, passSkip), true)
	if test := placesOf(m); !slices.Equal(test.Lost, []string{"libs/ship"}) || len(test.LostSometimes) != 0 {
		t.Errorf("skipped in two recordings after it ran: the test lost %q, %q of it sometimes, want libs/ship and none", test.Lost, test.LostSometimes)
	}
	// A variant that the config no longer declares has no recording to wait for.
	m, err := testimpact.Carry(fixtureConfig(t), recordPasses(t, "c0", passStart, passQuote), recordPasses(t, "c1", passStart, passNone), false, wentTests, func(key string) bool { return key == quote }, nil)
	if err != nil || len(placesOf(m).Lost) != 0 {
		t.Errorf("without the variant in the config: %v, the test lost %q, want nothing", err, placesOf(m).Lost)
	}
}

// Whether a pass leaves a test out or the shard with it is lost, the pass's shards say:
// over how many it was dealt. A map of a version that did not list the passes that do
// not run a test holds the test for each of them, until a recording tells that the pass
// leaves it out.
func TestTheShardsOfAPassSayWhetherItLeavesATestOut(t *testing.T) {
	t.Parallel()
	absent := func(part string) passEnd { return passEnd{absent: true, part: part} }
	for _, c := range []struct {
		name string
		// old is set for a map before that lists no such pass, proxy is how the
		// test ended in the variant's pass in the two recordings after it, and
		// first and second say whether the test keeps libs/ship for a function
		// that went before the one and before the other. idle says whether the
		// map of the first lists the pass as one that does not run the test.
		old                 bool
		proxy               passEnd
		first, second, idle bool
	}{
		{"every shard is there", false, absent("0/1"), false, false, true},
		{"one of two is there", false, absent("1/2"), true, true, false},
		{"its packages were named", false, absent(testimpact.ShardNamed), false, false, true},
		{"its shard says nothing", false, absent(""), false, false, true},
		{"its shard says what nobody can read", false, absent("2/2"), false, false, true},
		{"an old map, and every shard is there", true, absent("0/1"), true, false, true},
		{"an old map, and one of two is there", true, absent("1/2"), true, true, false},
		{"an old map, and its packages were named", true, absent(testimpact.ShardNamed), true, false, true},
		{"an old map, and its shard says nothing", true, absent(""), true, true, false},
		{"an old map, and its shard says what nobody can read", true, absent("2/2"), true, true, false},
		{"an old map, and the test skips itself", true, passEnd{funcs: passStart.funcs, skipped: true, part: "0/1"}, true, true, false},
		{"an old map, and the pass runs the test", true, passEnd{funcs: passStart.funcs, part: "0/1"}, false, false, false},
	} {
		before := recordPasses(t, "c0", passQuote, passAbsent)
		if want := []string{"proxy"}; !slices.Equal(placesOf(before).Idle, want) {
			t.Fatalf("%s: the passes that do not run the test are %q, want %q", c.name, placesOf(before).Idle, want)
		}
		if c.old {
			placesOf(before).Idle = nil
		}
		with, without := passEnd{funcs: passQuote.funcs, part: "0/1"}, passEnd{funcs: passStart.funcs, part: "0/1"}
		first := placesOf(carryPasses(t, before, recordPasses(t, "c1", without, c.proxy), true))
		if (len(first.Lost) != 0) != c.first || len(first.LostSometimes) != 0 {
			t.Errorf("%s: the test lost %q, %q of it sometimes, want libs/ship: %t", c.name, first.Lost, first.LostSometimes, c.first)
		}
		if slices.Contains(first.Idle, "proxy") != c.idle || slices.Contains(first.Idle, "") {
			t.Errorf("%s: the passes that do not run the test are %q, want the variant's among them: %t", c.name, first.Idle, c.idle)
		}
		between := carryPasses(t, before, recordPasses(t, "c1", with, c.proxy), false)
		second := placesOf(carryPasses(t, between, recordPasses(t, "c2", without, c.proxy), true))
		if (len(second.Lost) != 0) != c.second || len(second.LostSometimes) != 0 {
			t.Errorf("%s, and a second recording: the test lost %q, %q of it sometimes, want libs/ship: %t", c.name, second.Lost, second.LostSometimes, c.second)
		}
	}
}

// Two shards of a pass that say different numbers of them do not say whether one is
// lost: the one may be of a deal over more.
func TestShardsOfTwoDealsMayLackOne(t *testing.T) {
	t.Parallel()
	before := recordPasses(t, "c0", passQuote, passAbsent)
	shards := []*testimpact.Map{testimpact.Build("c1", "e2e", nil, []testimpact.Recorded{passedTest("e2e/a", "TestPlaces", 2, passStart.funcs)}, nil)}
	for _, part := range []string{"0/1", "1/2"} {
		shard := testimpact.Build("c1", "e2e", nil, nil, nil)
		shard.Variant, shard.Shard = "proxy", part
		shards = append(shards, shard)
		fresh, err := testimpact.Merge(shards)
		if err != nil {
			t.Fatalf("merge: %v", err)
		}
		if test := placesOf(carryPasses(t, before, fresh, true)); (len(test.Lost) != 0) != (part == "1/2") {
			t.Errorf("with the shard %s: the test lost %q, want libs/ship: %t", part, test.Lost, part == "1/2")
		}
	}
}

// A recording put together from both passes says which ran a test as long as Merge
// has it in hand. Read from a file, or put together once more, it does not, and the
// test keeps the package.
func TestARecordingThatDoesNotTellItsPassesKeepsWhatWentWithIt(t *testing.T) {
	t.Parallel()
	before := recordPasses(t, "c0", passStart, passQuote)
	whole := recordPasses(t, "c1", passStart, passPrice)
	var file bytes.Buffer
	if err := whole.Write(&file); err != nil {
		t.Fatalf("write: %v", err)
	}
	read, err := testimpact.Read(&file)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	again, err := testimpact.Merge([]*testimpact.Map{whole})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	for name, c := range map[string]struct {
		fresh *testimpact.Map
		lost  []string
	}{"as Merge made it": {whole, nil}, "read from a file": {read, []string{"libs/ship"}}, "merged once more": {again, []string{"libs/ship"}}} {
		m := carryPasses(t, before, c.fresh, true)
		if test := placesOf(m); !slices.Equal(test.Lost, c.lost) || len(test.Idle) != 0 {
			t.Errorf("%s: the test lost %q, want %q, and %q do not run it, want none", name, test.Lost, c.lost, test.Idle)
		}
	}
}
