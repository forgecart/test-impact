// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// sideBySide is a map of two tests recorded beside each other and one
// recorded alone: TestWide opened one file itself in an earlier recording
// and was handed two more while it ran beside TestNear.
func sideBySide() *testimpact.Map {
	return testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{
			Package: "e2e/x", Name: "TestWide", Passed: true, Millis: 900, PeakKiB: 204800, CPUMillis: 450, Beside: 2,
			Read: []string{"e2e/x/testdata/own.json", "schemas/a.json", "e2e/x/testdata/"}, ReadBeside: []string{"schemas/a.json", "e2e/x/testdata/", "never/read.txt"},
		}},
		{Test: testimpact.Test{Package: "e2e/x", Name: "TestNear", Passed: true, Millis: 300, Beside: 1, Alone: true, Read: []string{"schemas/a.json"}, ReadBeside: []string{"schemas/a.json"}}},
		{Test: testimpact.Test{Package: "e2e/x", Name: "TestAlone", Passed: true, Millis: 100, Read: []string{"schemas/b.json"}}},
	}, nil)
}

func testNamed(t *testing.T, m *testimpact.Map, name string) testimpact.Test {
	t.Helper()
	for _, test := range m.Tests {
		if test.Name == name {
			return test
		}
	}
	t.Fatalf("the map holds no test %s", name)
	return testimpact.Test{}
}

// What a test was only seen to open beside other tests is part of what it
// opened, marked: a selector that knows nothing of the mark reads Read and
// misses no open; the mark names only files Read holds.
func TestWhatWasOpenedBesideOtherTestsStaysAmongWhatATestOpened(t *testing.T) {
	t.Parallel()
	m := sideBySide()
	wide := testNamed(t, m, "TestWide")
	if want := []string{"e2e/x/testdata/", "e2e/x/testdata/own.json", "schemas/a.json"}; !slices.Equal(wide.Read, want) {
		t.Errorf("TestWide opened %q, want %q", wide.Read, want)
	}
	if want := []string{"e2e/x/testdata/", "schemas/a.json"}; !slices.Equal(wide.ReadBeside, want) {
		t.Errorf("TestWide's opens beside others = %q, want %q: those of what it opened, sorted, and not a file Read does not hold", wide.ReadBeside, want)
	}

	// Written and read again the map holds the same, with each test's cost.
	var buf bytes.Buffer
	if err := m.Write(&buf); err != nil {
		t.Fatalf("Write: %v", err)
	}
	read, err := testimpact.ReadBytes(buf.Bytes())
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if got := testNamed(t, read, "TestWide"); !reflect.DeepEqual(got, wide) {
		t.Errorf("TestWide read back = %+v, want %+v", got, wide)
	}

	// A selector from before the mark reads the same file with a Test that
	// has no such field: what it knows the test opened lacks nothing.
	unzipped, err := gzip.NewReader(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("unzip the map: %v", err)
	}
	var older struct {
		Format int `json:"format"`
		Tests  []struct {
			Name string   `json:"name"`
			Read []string `json:"read"`
		} `json:"tests"`
	}
	if err := json.NewDecoder(unzipped).Decode(&older); err != nil {
		t.Fatalf("read the map as an older selector does: %v", err)
	}
	if older.Format != 3 {
		t.Errorf("the map's format = %d, want 3: a selector from before this change still reads it", older.Format)
	}
	for _, test := range older.Tests {
		if test.Name == "TestWide" && !slices.Equal(test.Read, wide.Read) {
			t.Errorf("an older selector reads TestWide's opens as %q, want all of %q", test.Read, wide.Read)
		}
	}
}

// A map from before recordings measured a test's cost reads as one that
// measured nothing, and every file its tests opened as their own.
func TestAMapWithoutCostsReadsAsNotMeasured(t *testing.T) {
	t.Parallel()
	const before = `{"format":3,"commit":"c0","module":"e2e","funcs":["a.go#A"],"packages":{},
"tests":[{"package":"e2e/x","name":"TestOld","millis":1200,"passed":true,"executed":[0],"read":["schemas/a.json","schemas/b.json"]}]}`
	var zipped bytes.Buffer
	w := gzip.NewWriter(&zipped)
	if _, err := w.Write([]byte(before)); err != nil {
		t.Fatalf("zip the map: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("zip the map: %v", err)
	}
	m, err := testimpact.ReadBytes(zipped.Bytes())
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	got := m.Costs(map[string][]string{"e2e/x": {"TestOld"}})
	if want := map[string]testimpact.Cost{"e2e/x TestOld": {Millis: 1200, Reads: 2}}; !maps.Equal(got, want) {
		t.Errorf("costs = %+v, want %+v: the time and the two files it opened itself, no memory and no processor time", got, want)
	}
}

// The costs a plan hands a recording are those of the tests the tree has:
// what each took and held, how many files it opened itself, and whether it
// is one to run alone.
func TestTheCostsOfAMapAreOfTheTestsTheTreeHas(t *testing.T) {
	t.Parallel()
	m := sideBySide()
	m.Tests = append(m.Tests,
		testimpact.Test{Package: "e2e/x", Name: "TestFailed", Millis: 50, Read: []string{"a", "b"}},
		testimpact.Test{Package: "e2e/x", Name: "TestLost", Passed: true, ReadsLost: true, Millis: 60},
		testimpact.Test{Package: "e2e/gone", Name: "TestGone", Passed: true, Millis: 70},
	)
	got := m.Costs(map[string][]string{"e2e/x": {"TestWide", "TestNear", "TestAlone", "TestFailed", "TestLost", "TestNew"}})
	want := map[string]testimpact.Cost{
		// One of its three files it opened itself; the two others it was
		// only seen to open beside other tests.
		"e2e/x TestWide":   {Millis: 900, PeakKiB: 204800, CPUMillis: 450, Reads: 1},
		"e2e/x TestNear":   {Millis: 300, Alone: true},
		"e2e/x TestAlone":  {Millis: 100, Reads: 1},
		"e2e/x TestFailed": {Millis: 50, Reads: 2, Failed: true},
		"e2e/x TestLost":   {Millis: 60, Failed: true},
	}
	if !maps.Equal(got, want) {
		t.Errorf("costs = %+v, want %+v", got, want)
	}
}

// A changed file selects every test that may have opened it, and the
// reason says which the map knows: the test opened it, or it was opened
// while the test ran beside others.
func TestAFileOpenedBesideOtherTestsSelectsTheTest(t *testing.T) {
	t.Parallel()
	m := sideBySide()
	tests := map[string][]string{"e2e/x": {"TestWide", "TestNear", "TestAlone"}}
	reasons := func(file string, status byte) map[string]string {
		plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
			Map: m, Tests: tests, Source: source{old: map[string]string{file: "{}"}, updated: map[string]string{file: "{ }"}},
			Changes: []testimpact.Change{{Path: file, Status: status}},
		})
		got := map[string]string{}
		for _, pick := range plan.Picks {
			got[pick.Name] = pick.Reason
		}
		return got
	}
	beside := "ran beside other tests while schemas/a.json was opened, by it or by one of them, which changed"
	if got, want := reasons("schemas/a.json", 'M'), map[string]string{"TestWide": beside, "TestNear": beside}; !maps.Equal(got, want) {
		t.Errorf("a file opened beside others picked %q, want %q", got, want)
	}
	if got, want := reasons("e2e/x/testdata/own.json", 'M'), map[string]string{"TestWide": "opened e2e/x/testdata/own.json, which changed"}; !maps.Equal(got, want) {
		t.Errorf("a file one test opened itself picked %q, want %q", got, want)
	}
	added := "ran beside other tests while the directory e2e/x/testdata/ was opened, by it or by one of them, under which e2e/x/testdata/new.json was added or removed"
	if got := reasons("e2e/x/testdata/new.json", 'A'); got["TestWide"] != added {
		t.Errorf("a file added under a directory opened beside others picked TestWide for %q, want %q", got["TestWide"], added)
	}
}

// The shards of a recording fold into a map that keeps each test's cost
// and what it opened beside others; and the map of a landing keeps, of a
// test recorded again, what either recording saw it open, its own opens
// for good: a file it opened alone once is its own from then on. A file it
// was only handed leaves it where this recording shows it to be another
// test's (TestAFileAnotherTestWasSeenToOpenIsTakenBack).
func TestMergeAndCarryKeepCostsAndWhatWasOpenedBesideOthers(t *testing.T) {
	t.Parallel()
	previous := sideBySide()
	merged, err := testimpact.Merge([]*testimpact.Map{previous})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if got, want := testNamed(t, merged, "TestWide"), testNamed(t, previous, "TestWide"); !reflect.DeepEqual(got, want) {
		t.Errorf("merged TestWide = %+v, want %+v", got, want)
	}

	// The landing's recording ran TestWide beside one other test: it saw a
	// new file opened, and schemas/a.json no more. TestNear ran alone and
	// opened schemas/a.json itself. TestAlone was not recorded.
	fresh := testimpact.Build("c1", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{
			Package: "e2e/x", Name: "TestWide", Passed: true, Millis: 1000, PeakKiB: 307200, CPUMillis: 500, Beside: 1,
			Read: []string{"e2e/x/testdata/own.json", "schemas/c.json"}, ReadBeside: []string{"e2e/x/testdata/own.json", "schemas/c.json"},
		}},
		{Test: testimpact.Test{Package: "e2e/x", Name: "TestNear", Passed: true, Millis: 350, Alone: true, Read: []string{"schemas/a.json"}}},
	}, nil)
	tests := map[string][]string{"e2e/x": {"TestWide", "TestNear", "TestAlone"}}
	m, err := testimpact.Carry(fixtureConfig(t), previous, fresh, false, tests, func(string) bool { return false }, nil)
	if err != nil {
		t.Fatalf("Carry: %v", err)
	}
	wide := testNamed(t, m, "TestWide")
	// schemas/a.json was TestNear's, which opened it while TestWide did not
	// run; the directory no test opened this time, so it may be TestWide's.
	if want := []string{"e2e/x/testdata/", "e2e/x/testdata/own.json", "schemas/c.json"}; !slices.Equal(wide.Read, want) {
		t.Errorf("carried TestWide opened %q, want %q: what either recording saw, but for the file that was TestNear's", wide.Read, want)
	}
	// own.json it opened itself before: seen beside others now, it stays
	// its own.
	if want := []string{"e2e/x/testdata/", "schemas/c.json"}; !slices.Equal(wide.ReadBeside, want) {
		t.Errorf("carried TestWide's opens beside others = %q, want %q", wide.ReadBeside, want)
	}
	if wide.PeakKiB != 307200 || wide.CPUMillis != 500 || wide.Beside != 1 || wide.Millis != 1000 {
		t.Errorf("carried TestWide's cost = %d KiB, %d ms of processor, beside %d, %d ms; want the new recording's 307200, 500, 1, 1000", wide.PeakKiB, wide.CPUMillis, wide.Beside, wide.Millis)
	}
	near := testNamed(t, m, "TestNear")
	if !slices.Equal(near.Read, []string{"schemas/a.json"}) || len(near.ReadBeside) != 0 || !near.Alone {
		t.Errorf("carried TestNear = %+v, want schemas/a.json its own now (it opened the file alone) and the mark kept", near)
	}
	if got, want := testNamed(t, m, "TestAlone"), testNamed(t, previous, "TestAlone"); !reflect.DeepEqual(got, want) {
		t.Errorf("the test that was not recorded again = %+v, want as before, %+v", got, want)
	}
	if got, want := m.Costs(tests)["e2e/x TestWide"], (testimpact.Cost{Millis: 1000, PeakKiB: 307200, CPUMillis: 500, Reads: 1}); got != want {
		t.Errorf("the carried map's cost of TestWide = %+v, want %+v", got, want)
	}
}

// A file a test was only seen to open beside other tests (Test.ReadBeside)
// is taken back by a recording that ran the test to its end without it and
// saw another test of the package open it. Whatever that recording does not
// show stays: the map before is then all that is known.
func TestAFileAnotherTestWasSeenToOpenIsTakenBack(t *testing.T) {
	t.Parallel()
	const handed = "schemas/a.json"
	// before is the map before: TestWide was handed the file, or opened it
	// itself, while TestNear, which always opens it, ran beside it.
	before := func(own bool) *testimpact.Map {
		wide := testimpact.Test{Package: "e2e/x", Name: "TestWide", Passed: true, Beside: 1, Read: []string{handed}, ReadBeside: []string{handed}}
		if own {
			wide.ReadBeside = nil
		}
		return testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
			{Test: wide},
			{Test: testimpact.Test{Package: "e2e/x", Name: "TestNear", Passed: true, Beside: 1, Read: []string{handed}, ReadBeside: []string{handed}}},
		}, nil)
	}
	// ran is TestWide as this recording saw it, near a test that opened the
	// file while it did not run.
	ran := testimpact.Test{Package: "e2e/x", Name: "TestWide", Passed: true, Beside: 1, Read: []string{"schemas/c.json"}, ReadBeside: []string{"schemas/c.json"}}
	near := testimpact.Test{Package: "e2e/x", Name: "TestNear", Passed: true, Beside: 1, Read: []string{handed}, ReadBeside: []string{handed}}
	with := func(test testimpact.Test, change func(*testimpact.Test)) testimpact.Test {
		change(&test)
		return test
	}
	proxied := func(cfg *testimpact.Config) {
		cfg.Variants = []testimpact.Variant{{Name: "proxy", Tags: []string{"viaproxy"}}}
	}
	cases := []struct {
		name     string
		own      bool
		recorded []testimpact.Test
		config   func(*testimpact.Config)
		// held are the variants the map before holds, now those this
		// recording does.
		held, now []string
		want      []string
		marked    bool
	}{
		{name: "another test opened it beside others", recorded: []testimpact.Test{ran, near}},
		{name: "another test opened it alone", recorded: []testimpact.Test{ran, with(near, func(n *testimpact.Test) { n.Beside, n.ReadBeside = 0, nil })}},
		{name: "the other test failed", recorded: []testimpact.Test{ran, with(near, func(n *testimpact.Test) { n.Passed = false })}},
		{
			name:     "every pass the map before holds was recorded",
			recorded: []testimpact.Test{ran, near}, config: proxied, held: []string{"proxy"}, now: []string{"proxy"},
		},
		{
			name:     "a pass neither the map before nor this recording holds",
			recorded: []testimpact.Test{ran, near}, config: proxied,
		},
		{
			name:     "a pass the config no longer declares was not recorded",
			recorded: []testimpact.Test{ran, near}, held: []string{"proxy"},
		},
		{
			name:     "no test of the package opened it this time",
			recorded: []testimpact.Test{ran, with(near, func(n *testimpact.Test) { n.Read, n.ReadBeside = nil, nil })},
			want:     []string{handed}, marked: true,
		},
		{
			name:     "a test of another package opened it",
			recorded: []testimpact.Test{ran, with(near, func(n *testimpact.Test) { n.Package = "e2e/y" })},
			want:     []string{handed}, marked: true,
		},
		{
			name:     "it was opened while the test ran again",
			recorded: []testimpact.Test{with(ran, func(r *testimpact.Test) { r.Read, r.ReadBeside = []string{handed}, []string{handed} }), near},
			want:     []string{handed}, marked: true,
		},
		{
			name: "the test opened it itself once",
			own:  true, recorded: []testimpact.Test{ran, near},
			want: []string{handed},
		},
		{
			name:     "the test failed",
			recorded: []testimpact.Test{with(ran, func(r *testimpact.Test) { r.Passed = false }), near},
			want:     []string{handed}, marked: true,
		},
		{
			name:     "the test skipped itself",
			recorded: []testimpact.Test{with(ran, func(r *testimpact.Test) { r.Skipped = true }), near},
			want:     []string{handed}, marked: true,
		},
		{
			name:     "opens of the test were lost",
			recorded: []testimpact.Test{with(ran, func(r *testimpact.Test) { r.ReadsLost = true }), near},
			want:     []string{handed}, marked: true,
		},
		{
			name:     "the test was not recorded",
			recorded: []testimpact.Test{near},
			want:     []string{handed}, marked: true,
		},
		{
			name:     "a pass the map before holds was not recorded",
			recorded: []testimpact.Test{ran, near}, config: proxied, held: []string{"proxy"},
			want: []string{handed}, marked: true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg := fixtureConfig(t)
			if c.config != nil {
				c.config(cfg)
			}
			var recorded []testimpact.Recorded
			for _, test := range c.recorded {
				recorded = append(recorded, testimpact.Recorded{Test: test})
			}
			previous, fresh := before(c.own), testimpact.Build("c1", "e2e", nil, recorded, nil)
			previous.Variants, fresh.Variants = c.held, c.now
			tests := map[string][]string{"e2e/x": {"TestWide", "TestNear"}, "e2e/y": {"TestNear"}}
			m, err := testimpact.Carry(cfg, previous, fresh, false, tests, func(string) bool { return false }, nil)
			if err != nil {
				t.Fatalf("Carry: %v", err)
			}
			wide := testNamed(t, m, "TestWide")
			among := func(files []string) []string {
				return slices.DeleteFunc(slices.Clone(files), func(file string) bool { return file != handed })
			}
			if got := among(wide.Read); !slices.Equal(got, c.want) {
				t.Errorf("TestWide opened %q, %q of it named %s, want %q", wide.Read, got, handed, c.want)
			}
			if got := len(among(wide.ReadBeside)) > 0; got != c.marked {
				t.Errorf("TestWide's opens beside others = %q: %s marked %v, want %v", wide.ReadBeside, handed, got, c.marked)
			}
		})
	}
}

// A package that weighs more than a shard's share is cut over the shards,
// its tests dealt heaviest first; a package that fits stays whole.
func TestDealPartsCutsAPackageHeavierThanAShardsShare(t *testing.T) {
	t.Parallel()
	tests := map[string][]string{
		"m/boot":  {"TestA", "TestB", "TestC", "TestD", "TestE"},
		"m/small": {"TestS", "TestT"},
		"m/tiny":  {"TestU"},
		"m/none":  {},
	}
	weights := map[string]int64{
		"m/boot TestA": 500, "m/boot TestB": 400, "m/boot TestC": 300, "m/boot TestD": 200, "m/boot TestE": 100,
		"m/small TestS": 60, "m/small TestT": 30, "m/tiny TestU": 10,
	}
	// 1600 in all, 800 a shard: m/boot, 1500, is cut into two parts.
	// TestA to the first, TestB and TestC to the second, TestD to the
	// first, and TestE, with both at 700, to the first: 800 and 700. The
	// first part goes to the first shard, the second to the second, and
	// m/small and m/tiny to the second, which carries less.
	got := testimpact.DealParts(tests, weights, 2)
	want := [][]testimpact.Part{
		{{Package: "m/boot", Not: []string{"TestB", "TestC"}}},
		{{Package: "m/boot", Tests: []string{"TestB", "TestC"}}, {Package: "m/small"}, {Package: "m/tiny"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DealParts over two shards = %+v, want %+v", got, want)
	}
	// The part that names the others' tests records every other test of the
	// package: one no test file declares among them.
	rest := want[0][0]
	if !rest.Holds("TestA") || !rest.Holds("TestD") || !rest.Holds("TestListedOnly") || rest.Holds("TestB") {
		t.Errorf("the part %+v holds TestA %v, TestD %v, a test only the binary lists %v, TestB %v; want true, true, true, false",
			rest, rest.Holds("TestA"), rest.Holds("TestD"), rest.Holds("TestListedOnly"), rest.Holds("TestB"))
	}
	if named := want[1][0]; !named.Holds("TestB") || named.Holds("TestA") || named.Holds("TestListedOnly") {
		t.Errorf("the part %+v holds TestB %v, TestA %v, a test only the binary lists %v; want true, false, false",
			named, named.Holds("TestB"), named.Holds("TestA"), named.Holds("TestListedOnly"))
	}

	// One shard records every package whole; no shard records nothing.
	if got, want := testimpact.DealParts(tests, weights, 1), [][]testimpact.Part{{{Package: "m/boot"}, {Package: "m/small"}, {Package: "m/tiny"}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("DealParts over one shard = %+v, want %+v", got, want)
	}
	if got := testimpact.DealParts(tests, weights, 0); got != nil {
		t.Errorf("DealParts over no shard = %+v, want none", got)
	}
}

// Whatever the tests and their weights, every test is recorded by one shard
// and no other, a test the binary lists and the plan does not name too, and
// the deal is the same every time it is made.
func TestDealPartsDealsEveryTestToOneShard(t *testing.T) {
	t.Parallel()
	many := func(n int) []string {
		names := make([]string, n)
		for i := range names {
			names[i] = "Test" + string(rune('A'+i/26)) + string(rune('a'+i%26))
		}
		return names
	}
	heavyFirst := map[string]int64{}
	for i, name := range many(40) {
		heavyFirst["m/big "+name] = int64(1000 - 20*i)
	}
	cases := []struct {
		name    string
		tests   map[string][]string
		weights map[string]int64
		count   int
	}{
		{"one test", map[string][]string{"m/a": {"TestOne"}}, map[string]int64{"m/a TestOne": 9000}, 4},
		{"no weights at all", map[string][]string{"m/a": many(7), "m/b": many(3)}, nil, 3},
		{"zero and negative weights", map[string][]string{"m/a": many(5)}, map[string]int64{"m/a TestAa": 0, "m/a TestAb": -7}, 2},
		{"more shards than tests", map[string][]string{"m/a": many(3), "m/b": many(1)}, nil, 12},
		{"one heavy package among light ones", map[string][]string{"m/big": many(40), "m/c": many(2), "m/d": many(1)}, heavyFirst, 5},
		{"a test named twice", map[string][]string{"m/a": {"TestX", "TestX", "TestY", "TestZ"}}, map[string]int64{"m/a TestX": 50, "m/a TestY": 50, "m/a TestZ": 50}, 3},
		{"one test far heavier than a share", map[string][]string{"m/a": many(4)}, map[string]int64{"m/a TestAa": 1_000_000, "m/a TestAb": 1, "m/a TestAc": 1, "m/a TestAd": 1}, 4},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			deal := testimpact.DealParts(c.tests, c.weights, c.count)
			if len(deal) != c.count {
				t.Fatalf("DealParts dealt %d shards, want %d", len(deal), c.count)
			}
			for dir, names := range c.tests {
				for _, name := range append(slices.Clone(names), "TestOnlyTheBinaryLists") {
					holders := 0
					for _, parts := range deal {
						packages := 0
						for _, part := range parts {
							if part.Package != dir {
								continue
							}
							packages++
							if part.Holds(name) {
								holders++
							}
						}
						if packages > 1 {
							t.Errorf("a shard holds %d parts of %s, want one at most: its binary is built once a shard", packages, dir)
						}
					}
					if holders != 1 {
						t.Errorf("%s %s is recorded by %d shards, want 1 (the deal: %+v)", dir, name, holders, deal)
					}
				}
			}
			for range 20 {
				if again := testimpact.DealParts(c.tests, c.weights, c.count); !reflect.DeepEqual(again, deal) {
					t.Fatalf("DealParts = %+v, then %+v: want the same deal every time", deal, again)
				}
			}
		})
	}
}

// A test without a recorded time weighs the mean of its package's recorded
// tests, then of all the recorded tests; where none has a time each weighs
// 1, and the shards are dealt by the number of their tests.
func TestATestWeighsWhatItTookWhenRecorded(t *testing.T) {
	t.Parallel()
	tests := map[string][]string{"m/a": {"TestA1", "TestA2", "TestA3"}, "m/b": {"TestB1"}}
	costs := map[string]testimpact.Cost{"m/a TestA1": {Millis: 100}, "m/a TestA2": {Millis: 300}, "m/gone TestZ": {Millis: 90_000}}
	got, timed := testimpact.Weights(costs, tests)
	if want := map[string]int64{"m/a TestA1": 100, "m/a TestA2": 300, "m/a TestA3": 200, "m/b TestB1": 200}; !timed || !maps.Equal(got, want) {
		t.Errorf("weights = %v (timed %v), want %v and true", got, timed, want)
	}
	got, timed = testimpact.Weights(nil, tests)
	if want := map[string]int64{"m/a TestA1": 1, "m/a TestA2": 1, "m/a TestA3": 1, "m/b TestB1": 1}; timed || !maps.Equal(got, want) {
		t.Errorf("weights without any time = %v (timed %v), want %v and false", got, timed, want)
	}
}

// The shards of a recording that cut a package between them fold into one
// map that holds every test of it once; a test two shards recorded is
// refused.
func TestMergeFoldsAPackageCutOverTwoShards(t *testing.T) {
	t.Parallel()
	packages := map[string]testimpact.Package{"apps/boot": {Imports: []string{"libs/p"}}, "libs/p": {}}
	shard := func(names ...string) *testimpact.Map {
		var tests []testimpact.Recorded
		for _, name := range names {
			tests = append(tests, testimpact.Recorded{Test: testimpact.Test{Package: "apps/boot", Name: name, Passed: true, Millis: 10}, Funcs: []string{"libs/p/p.go#" + name}})
		}
		m := testimpact.Build("c1", "apps", []string{"libs/p/p.go#Never"}, tests, packages)
		m.SetLinked(map[string][]string{"apps/boot": {testimpact.FixturePrefix + "libs/p", "testing"}})
		return m
	}
	merged, err := testimpact.Merge([]*testimpact.Map{shard("TestB", "TestD"), shard("TestA", "TestC")})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	var names []string
	for _, test := range merged.Tests {
		names = append(names, test.Name+" "+merged.Funcs[test.Executed[0]])
	}
	if want := []string{"TestA libs/p/p.go#TestA", "TestB libs/p/p.go#TestB", "TestC libs/p/p.go#TestC", "TestD libs/p/p.go#TestD"}; !slices.Equal(names, want) {
		t.Errorf("merged tests = %q, want %q", names, want)
	}
	if want := []string{testimpact.FixturePrefix + "libs/p", "testing"}; !slices.Equal(merged.Paths, want) || len(merged.Linked["apps/boot"]) != 2 {
		t.Errorf("merged link list = %q with %v for apps/boot, want %q, both linked", merged.Paths, merged.Linked["apps/boot"], want)
	}
	if !slices.Contains(merged.Funcs, "libs/p/p.go#Never") || !reflect.DeepEqual(merged.Packages, packages) {
		t.Errorf("merged map holds the functions %q and the packages %+v, want the one no test executed among them and %+v", merged.Funcs, merged.Packages, packages)
	}
	if _, err := testimpact.Merge([]*testimpact.Map{shard("TestA", "TestB"), shard("TestB")}); !fail.Has(err, testimpact.CodeMap) {
		t.Errorf("a test two shards of a cut package recorded: %v, want %s", err, testimpact.CodeMap)
	}
}

// A test on the shared database whose record names no object runs for
// every migration. An SQL file it was only handed, because it was opened
// while the test ran beside others, may be another test's: what it names
// is no name of the test's own, and does not make it a test judged by its
// names. Beside names of its own it counts, as a file the test opened
// itself does: a test never names less for it.
func TestAnSQLFileATestWasOnlyHandedGivesItNoNamesOfItsOwn(t *testing.T) {
	t.Parallel()
	const migration = "db/migrations/team/9.sql"
	tree := textSource{
		migration: "INSERT INTO tasks VALUES (1);\n",
		"e2e/db/db_test.go": "package db\n\nfunc TestBare(t *testing.T) {}\n\nfunc TestItsOwn(t *testing.T) {}\n\n" +
			"func TestNamer(t *testing.T) { exec(t, \"DELETE FROM watched\") }\n",
	}
	onShared := func() *testimpact.DBUse {
		return testimpact.FoldUse([]testimpact.UseLine{{Database: "app_db_3c23c23f", Shared: true}})
	}
	fixture, _ := dbFixture()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/db", Name: "TestBare", Passed: true, Read: []string{migration}, ReadBeside: []string{migration}, DB: onShared()}},
		{Test: testimpact.Test{Package: "e2e/db", Name: "TestItsOwn", Passed: true, Read: []string{migration}, DB: onShared()}},
		{Test: testimpact.Test{Package: "e2e/db", Name: "TestNamer", Passed: true, Read: []string{migration}, ReadBeside: []string{migration}, DB: onShared()}},
	}, nil)
	m.Catalog = fixture.Catalog
	testimpact.NameUse(fixtureConfig(t), m, tree)
	want := map[string][]string{
		"TestBare":   nil,
		"TestItsOwn": {"table public.tasks"},
		"TestNamer":  {"table public.tasks", "table public.watched"},
	}
	for _, test := range m.Tests {
		if got := test.DB.Named; !slices.Equal(got, want[test.Name]) {
			t.Errorf("%s names %q, want %q", test.Name, got, want[test.Name])
		}
	}
}

// A test that holds a database of its own is judged by the tables it used
// and the names of its statements, and never runs for every migration: a
// name taken from it is a change that no longer runs it. So the names of an
// SQL file it opened beside other tests, which may be the file it ran
// itself, stay with it, as they do recorded alone; and so does the mark of
// a file that reads the catalogs.
func TestAnSQLFileOpenedBesideOthersStillNamesForATestWithItsOwnDatabase(t *testing.T) {
	t.Parallel()
	const script, walker = "libs/unit/internal/x/testdata/fill.sql", "libs/unit/internal/x/testdata/walk.sql"
	tree := textSource{
		script: "ALTER TABLE tasks ADD COLUMN note text;\n",
		walker: "SELECT relname FROM pg_class;\n",
		"libs/unit/internal/x/x_test.go": "package x\n\nfunc TestAlone(t *testing.T) {}\n\nfunc TestBeside(t *testing.T) {}\n\n" +
			"func TestWalksBeside(t *testing.T) {}\n\nfunc TestUnknownBeside(t *testing.T) {}\n",
	}
	own := func(unsure string) *testimpact.DBUse {
		return testimpact.FoldUse([]testimpact.UseLine{{Database: "app_t_1", Unsure: unsure}})
	}
	fixture, _ := dbFixture()
	m := testimpact.Build("c0", "libs/unit", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "libs/unit/internal/x", Name: "TestAlone", Passed: true, Read: []string{script}, DB: own("")}},
		{Test: testimpact.Test{Package: "libs/unit/internal/x", Name: "TestBeside", Passed: true, Read: []string{script}, ReadBeside: []string{script}, DB: own("")}},
		{Test: testimpact.Test{Package: "libs/unit/internal/x", Name: "TestWalksBeside", Passed: true, Read: []string{walker}, ReadBeside: []string{walker}, DB: own("")}},
		{Test: testimpact.Test{Package: "libs/unit/internal/x", Name: "TestUnknownBeside", Passed: true, Read: []string{script}, ReadBeside: []string{script}, DB: own("its sessions had not ended")}},
	}, nil)
	m.Catalog = fixture.Catalog
	testimpact.NameUse(fixtureConfig(t), m, tree)
	wantNamed := map[string][]string{
		"TestAlone":         {"table public.tasks"},
		"TestBeside":        {"table public.tasks"},
		"TestWalksBeside":   nil,
		"TestUnknownBeside": {"table public.tasks"},
	}
	wantCatalog := map[string]bool{"TestAlone": false, "TestBeside": false, "TestWalksBeside": true, "TestUnknownBeside": false}
	for _, test := range m.Tests {
		if got := test.DB.Named; !slices.Equal(got, wantNamed[test.Name]) {
			t.Errorf("%s names %q, want %q", test.Name, got, wantNamed[test.Name])
		}
		if got := test.DB.Catalog != ""; got != wantCatalog[test.Name] {
			t.Errorf("%s reads the catalogs: %v (%q), want %v", test.Name, got, test.DB.Catalog, wantCatalog[test.Name])
		}
	}
}

// The same through the selection: a migration that touches a table the
// handed file does not name still runs the test whose record names
// nothing of its own.
func TestATestHandedAnotherTestsMigrationStillRunsForEveryMigration(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const handed = "db/migrations/host/1.sql"
	onShared := func() *testimpact.DBUse {
		return testimpact.FoldUse([]testimpact.UseLine{{Database: "app_db_3c23c23f", Shared: true}})
	}
	rec := func(name string, millis int64, read, beside []string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "libs/unit/internal/x", Name: name, Passed: true, Millis: millis, Read: read, ReadBeside: beside, DB: onShared()}}
	}
	m := testimpact.Build("c0", "libs/unit", nil, []testimpact.Recorded{
		// Opened the migration itself, alone: it may have run it.
		rec("TestReadsIt", 1000, []string{handed}, nil),
		// Was handed it while it ran beside TestReadsIt's like.
		rec("TestHanded", 1000, []string{handed}, []string{handed}),
		rec("TestNamesActors", 5, nil, nil),
	}, nil)
	m.Catalog = &testimpact.Catalog{
		Tables:      []string{"public.actors", "public.holds", "public.speed_targets"},
		ForeignKeys: [][2]string{{"public.holds", "public.actors"}, {"public.speed_targets", "public.actors"}},
	}
	tree := textSource{
		handed:                           "ALTER TABLE holds ADD COLUMN reason text;\n",
		"libs/unit/internal/x/x_test.go": "package x\n\nfunc TestReadsIt(t *testing.T) {}\n\nfunc TestHanded(t *testing.T) {}\n\nfunc TestNamesActors(t *testing.T) { exec(t, \"DELETE FROM actors\") }\n",
	}
	testimpact.NameUse(cfg, m, tree)
	const migration = "db/migrations/costs/2.sql"
	plan := selectPlan(t, testimpact.Input{Config: cfg,
		Map:     m,
		Tests:   map[string][]string{"libs/unit/internal/x": {"TestReadsIt", "TestHanded", "TestNamesActors"}},
		Changes: []testimpact.Change{{Path: migration, Status: 'A'}},
		Source:  listed{source{updated: map[string]string{migration: "-- +goose Up\n\nALTER TABLE speed_targets ADD COLUMN note text;\n"}}},
	})
	if plan.Mode != testimpact.ModePicked {
		t.Fatalf("mode = %q (%v), want %q", plan.Mode, plan.Full, testimpact.ModePicked)
	}
	reasons := map[string]string{}
	for _, pick := range plan.Picks {
		reasons[pick.Name] = pick.Reason
	}
	if want := "what it used of its database is not known (it works on the shared database"; !strings.Contains(reasons["TestHanded"], want) {
		t.Errorf("TestHanded runs because %q, want a reason that holds %q: the file it was handed names nothing of its own", reasons["TestHanded"], want)
	}
	// The test that opened the file itself is judged by what the file
	// names, the table holds, which this migration does not touch.
	if reason, picked := reasons["TestReadsIt"]; picked {
		t.Errorf("TestReadsIt runs because %q, want it left out: it names the table holds alone", reason)
	}
}

// The map of a landing keeps what a test was ever seen to use of its
// database, but not the names of the map before for a test on the shared
// database that the new recording gave none. Recorded alone before, the
// test named what its SQL file named then. Recorded beside others now, the
// file's names are withheld; the names of before would judge the test by
// what the file named before it gained a table, and a migration of that
// table would run it no more. It runs for every migration instead. A test
// with names of its own keeps those of both recordings.
func TestNamesOfTheMapBeforeDoNotStandInForNamesWithheldNow(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const pkg, script = "libs/unit/internal/x", "libs/unit/internal/x/testdata/fill.sql"
	onShared := func() *testimpact.DBUse {
		return testimpact.FoldUse([]testimpact.UseLine{{Database: "app_db_3c23c23f", Shared: true}})
	}
	catalog := func() *testimpact.Catalog {
		return &testimpact.Catalog{
			Tables:      []string{"public.actors", "public.holds", "public.speed_targets"},
			ForeignKeys: [][2]string{{"public.holds", "public.actors"}, {"public.speed_targets", "public.actors"}},
		}
	}
	testFile := func(table string) string {
		return "package x\n\nfunc TestFills(t *testing.T) {}\n\nfunc TestNamesItsOwn(t *testing.T) { exec(t, \"DELETE FROM " + table + "\") }\n"
	}

	// Before: both recorded alone. The file names the table holds.
	previous := testimpact.Build("c0", "libs/unit", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: pkg, Name: "TestFills", Passed: true, Millis: 1000, Read: []string{script}, DB: onShared()}},
		{Test: testimpact.Test{Package: pkg, Name: "TestNamesItsOwn", Passed: true, Millis: 5, DB: onShared()}},
	}, nil)
	previous.Catalog = catalog()
	testimpact.NameUse(cfg, previous, textSource{script: "INSERT INTO holds VALUES (1);\n", pkg + "/x_test.go": testFile("actors")})
	if got, want := testNamed(t, previous, "TestFills").DB.Named, []string{"table public.holds"}; !slices.Equal(got, want) {
		t.Fatalf("recorded alone, TestFills names %q, want %q", got, want)
	}

	// The landing: the file fills speed_targets too, and the recording of
	// every test ran TestFills beside another, so the file is one it was
	// handed.
	fresh := testimpact.Build("c1", "libs/unit", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: pkg, Name: "TestFills", Passed: true, Millis: 1000, Beside: 1, Read: []string{script}, ReadBeside: []string{script}, DB: onShared()}},
		{Test: testimpact.Test{Package: pkg, Name: "TestNamesItsOwn", Passed: true, Millis: 5, Beside: 1, DB: onShared()}},
	}, nil)
	fresh.Catalog = catalog()
	testimpact.NameUse(cfg, fresh, textSource{
		script:             "INSERT INTO holds VALUES (1);\nINSERT INTO speed_targets VALUES (1);\n",
		pkg + "/x_test.go": testFile("holds"),
	})
	tests := map[string][]string{pkg: {"TestFills", "TestNamesItsOwn"}}
	m, err := testimpact.Carry(cfg, previous, fresh, true, tests, func(string) bool { return false }, nil)
	if err != nil {
		t.Fatalf("Carry: %v", err)
	}
	if got := testNamed(t, m, "TestFills").DB.Named; len(got) != 0 {
		t.Errorf("after the landing TestFills names %q, want nothing: its file's names were withheld, and those of before are not its names now", got)
	}
	if got, want := testNamed(t, m, "TestNamesItsOwn").DB.Named, []string{"table public.actors", "table public.holds"}; !slices.Equal(got, want) {
		t.Errorf("after the landing TestNamesItsOwn names %q, want %q: the names of both recordings", got, want)
	}

	const migration = "db/migrations/costs/2.sql"
	plan := selectPlan(t, testimpact.Input{Config: cfg,
		Map:     m,
		Tests:   tests,
		Changes: []testimpact.Change{{Path: migration, Status: 'A'}},
		Source:  listed{source{updated: map[string]string{migration: "-- +goose Up\n\nALTER TABLE speed_targets ADD COLUMN note text;\n"}}},
	})
	if plan.Mode != testimpact.ModePicked {
		t.Fatalf("mode = %q (%v), want %q", plan.Mode, plan.Full, testimpact.ModePicked)
	}
	reasons := map[string]string{}
	for _, pick := range plan.Picks {
		reasons[pick.Name] = pick.Reason
	}
	if got, want := reasons["TestFills"], "what it used of its database is not known (it works on the shared database app_db_3c23c23f, whose counts are no test's own), and db/migrations/costs/2.sql was added"; got != want {
		t.Errorf("a migration of speed_targets runs TestFills because %q, want %q", got, want)
	}
}

// A test that was recorded beside others weighs its share of the time
// they took together where a recording is dealt over its shards; one that
// was recorded alone, its own time.
func TestATestRecordedBesideOthersWeighsItsShare(t *testing.T) {
	t.Parallel()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/host", Name: "TestAlone", Passed: true, Millis: 4000}},
		{Test: testimpact.Test{Package: "e2e/host", Name: "TestBeside", Passed: true, Millis: 6000, Beside: 2, Share: 2000}},
	}, nil)
	tests := map[string][]string{"e2e/host": {"TestAlone", "TestBeside", "TestNew"}}
	costs := m.Costs(tests)
	if got := costs["e2e/host TestBeside"]; got.Millis != 6000 || got.Share != 2000 || got.Wall() != 2000 {
		t.Errorf("the cost of the test recorded beside others = %+v with %d ms of the recording's time, want 6000 ms of its own, a share of 2000 and 2000", got, got.Wall())
	}
	if got := costs["e2e/host TestAlone"]; got.Share != 0 || got.Wall() != 4000 {
		t.Errorf("the cost of the test recorded alone = %+v with %d ms of the recording's time, want no share and 4000", got, got.Wall())
	}
	weights, timed := testimpact.Weights(costs, tests)
	// The test the map does not hold weighs the mean of the two: 3000.
	want := map[string]int64{"e2e/host TestAlone": 4000, "e2e/host TestBeside": 2000, "e2e/host TestNew": 3000}
	if !timed || !maps.Equal(weights, want) {
		t.Errorf("the weights = %v (timed %v), want %v", weights, timed, want)
	}
}
