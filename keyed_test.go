// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are embedded files whose keys the code names
// (keyedEmbeds): a changed value reaches, of the tests that executed a
// reader, those that may have asked for its key.

// keyedMap: libs/text embeds data/<part>.json, which Load reads and Keys
// lists whole; libs/app names the key "app.late" through its constant
// CodeLate, in Late, in the holder table that Table reads, and in Shown of
// libs/web, which takes the constant from libs/app.
//
//	TestRules   (libs/text) executed Load
//	TestLate    executed Load and Late
//	TestTable   executed Load and Table
//	TestShown   executed Load and Shown
//	TestKeys    executed Load and Keys
//	TestEarly   executed Load and Early, which names "app.early"
//	TestNamed   (libs/web) executed Load; a test file of libs/web names "app.late"
//	TestHelper  executed only Helper
func keyedMap(funcs map[string][]string) *testimpact.Map {
	rec := func(pkg, name string, keys ...string) testimpact.Recorded {
		if more, ok := funcs[name]; ok {
			keys = more
		}
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: 100}, Funcs: keys}
	}
	const load = "libs/text/text.go#Load"
	return testimpact.Build("c0", "libs", nil, []testimpact.Recorded{
		rec("libs/text", "TestRules", load),
		rec("libs/app", "TestLate", load, "libs/app/app.go#Late"),
		rec("libs/app", "TestTable", load, "libs/app/app.go#Table"),
		rec("libs/app", "TestShown", load, "libs/web/web.go#Shown"),
		rec("libs/app", "TestKeys", load, "libs/text/text.go#Keys"),
		rec("libs/app", "TestEarly", load, "libs/app/app.go#Early"),
		rec("libs/web", "TestNamed", load, "libs/web/web.go#Other"),
		rec("libs/app", "TestHelper", "libs/text/text.go#Helper"),
	}, map[string]testimpact.Package{
		"libs/app":  {Imports: []string{"libs/text"}},
		"libs/web":  {Imports: []string{"libs/app", "libs/text"}},
		"libs/text": {Embeds: []string{"libs/text/data/app.json"}, Patterns: []string{"data"}},
	})
}

// keyedTree is the tree with app.go as given.
func keyedTree(app string) map[string]string {
	return map[string]string{
		"libs/text/text.go": "package text\n\nimport \"embed\"\n\n//go:embed data\nvar files embed.FS\n\n" +
			"func Load(name string) []byte {\n\tb, _ := files.ReadFile(\"data/\" + name)\n\treturn b\n}\n\n" +
			"func Keys() []string { b, _ := files.ReadDir(\".\"); return []string{b[0].Name()} }\n\n" +
			"func Helper() int { return 1 }\n",
		"libs/text/text_test.go":  "package text\n\nfunc TestRules(t *testing.T) { Load(\"app.json\") }\n",
		"libs/text/data/app.json": "{\n  \"app.early\": \"Too early.\",\n  \"app.late\": \"Too late.\"\n}\n",
		"libs/app/app.go":         app,
		"libs/app/app_test.go":    "package app\n\nfunc TestLate(t *testing.T) { Late() }\n",
		"libs/web/web.go": "package web\n\nimport \"example.com/repo/libs/app\"\n\n" +
			"func Shown() string { return string(app.CodeLate) }\n\nfunc Other() {}\n",
		"libs/web/web_test.go": "package web\n\nfunc TestNamed(t *testing.T) { want := \"app.late\"; _ = want }\n",
	}
}

// unexecuted are functions of keyedTree that a map of fewer tests than
// keyedMap's holds without a test that executed them.
var unexecuted = []string{"libs/text/text.go#Keys", "libs/app/app.go#Table"}

// appGo names "app.late" through CodeLate, a constant made of two parts.
const appGo = "package app\n\ntype Code string\n\nconst (\n\tprefix = \"app.\"\n\t// CodeLate is late.\n\tCodeLate Code = prefix + \"late\"\n)\n\n" +
	"var table = map[string]Code{\"late\": CodeLate}\n\n" +
	"func Late() Code { return CodeLate }\n\nfunc Table() Code { return table[\"late\"] }\n\nfunc Early() string { return \"app.early\" }\n"

// keyedConfig lists libs/text/data/ as keyed, with Keys reading every key.
func keyedConfig(t *testing.T) *testimpact.Config {
	t.Helper()
	cfg := fixtureConfig(t)
	cfg.KeyedEmbeds = []testimpact.KeyedEmbed{{Paths: []string{"libs/text/data/"}, Every: []string{"libs/text/text.go#Keys"}, Why: "the texts by key"}}
	return cfg
}

// keyedTests are the tests of keyedMap by package.
func keyedTests() map[string][]string {
	return map[string][]string{
		"libs/app":  {"TestEarly", "TestHelper", "TestKeys", "TestLate", "TestShown", "TestTable"},
		"libs/text": {"TestRules"},
		"libs/web":  {"TestNamed"},
	}
}

// selectKeyed selects over m for the change of libs/text/data/app.json to
// updated.
func selectKeyed(t *testing.T, cfg *testimpact.Config, m *testimpact.Map, tree map[string]string, updated string) ([]string, map[string]string) {
	t.Helper()
	after := maps.Clone(tree)
	after["libs/text/data/app.json"] = updated
	plan := planKeyed(t, cfg, m, keyedTests(), tree, after)
	got, reasons := picked(plan)
	slices.Sort(got)
	return got, reasons
}

// planKeyed plans over m for what differs between two trees, tests the
// tests of the second.
func planKeyed(t *testing.T, cfg *testimpact.Config, m *testimpact.Map, tests map[string][]string, old, updated map[string]string) testimpact.Plan {
	t.Helper()
	plan := selectPlan(t, testimpact.Input{Config: cfg, Map: m, Tests: tests, Source: source{old: old, updated: updated}, Changes: differing(old, updated, old)})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	return plan
}

// differing are the files that differ between the trees from and to, each
// with its status as from old, the tree of the map's commit.
func differing(from, to, old map[string]string) []testimpact.Change {
	files := maps.Clone(from)
	maps.Copy(files, to)
	var changes []testimpact.Change
	for _, file := range slices.Sorted(maps.Keys(files)) {
		was, had := from[file]
		is, has := to[file]
		if had == has && was == is {
			continue
		}
		status := byte('M')
		if _, held := old[file]; !held {
			status = 'A'
		} else if !has {
			status = 'D'
		}
		changes = append(changes, testimpact.Change{Path: file, Status: status})
	}
	return changes
}

// everyReason returns the picks of a plan, sorted, with every reason of
// each, one to a line.
func everyReason(plan testimpact.Plan) ([]string, map[string]string) {
	var names []string
	reasons := map[string]string{}
	for _, pick := range plan.Picks {
		names = append(names, pick.Name)
		var all []string
		for _, at := range pick.All {
			all = append(all, plan.PickReasons[at])
		}
		reasons[pick.Name] = strings.Join(all, "\n")
	}
	slices.Sort(names)
	return names, reasons
}

const lateChanged = "{\n  \"app.early\": \"Too early.\",\n  \"app.late\": \"Far too late.\"\n}\n"

// everyReader are the tests that executed Load or Keys.
var everyReader = []string{"TestEarly", "TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"}

func TestAChangedValueOfAKeyedFileReachesTheReadersThatMayHaveAskedForItsKey(t *testing.T) {
	t.Parallel()
	got, reasons := selectKeyed(t, keyedConfig(t), keyedMap(nil), keyedTree(appGo), lateChanged)
	want := []string{"TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	reader := "executed libs/text/text.go Load, which can read files of libs/text, whose //go:embed patterns take libs/text/data/app.json, which changed, and "
	wantReasons := map[string]string{
		"TestRules": reader + "is a test of libs/text, which holds the files to its rules",
		"TestLate":  reader + "executed libs/app/app.go Late, which names CodeLate, which holds \"app.late\"",
		"TestTable": reader + "executed libs/app/app.go Table, which names table, which holds \"app.late\"",
		"TestShown": reader + "executed libs/web/web.go Shown, which names libs/app.CodeLate, which holds \"app.late\"",
		// Keys reads the variable itself, and comes first.
		"TestKeys":  strings.Replace(reader, " Load,", " Keys,", 1) + "executed libs/text/text.go Keys, which can read every key (the texts by key)",
		"TestNamed": reader + "a test file of its package, libs/web/web_test.go, names \"app.late\"",
	}
	for name, reason := range wantReasons {
		if reasons[name] != reason {
			t.Errorf("%s: got reason %q, want %q", name, reasons[name], reason)
		}
	}
}

// earlyAlone and lateAlone hold one of the file's two keys each.
const (
	earlyAlone = "{\n  \"app.early\": \"Too early.\"\n}\n"
	lateAlone  = "{\n  \"app.late\": \"Too late.\"\n}\n"
)

// A key that came or went is judged by its name, as a changed value is: the
// tests that may ask for it see it come or go, and no other does, but those
// that read every key and those that hold the file to its rules.
func TestAKeyThatCameOrWentReachesTheReadersThatMayHaveAskedForIt(t *testing.T) {
	t.Parallel()
	const data, web = "libs/text/data/app.json", "libs/text/data/web.json"
	bothKeys := keyedTree(appGo)[data]
	// late are the readers that name "app.late", with those that see every
	// change of the file.
	late := []string{"TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"}
	reader := "executed libs/text/text.go Load, which can read files of libs/text, whose //go:embed patterns take libs/text/data/app.json, which changed, and "
	// appWithout names "app.late" nowhere: the constant went with its key.
	appWithout := edit(t, appGo,
		"\t// CodeLate is late.\n\tCodeLate Code = prefix + \"late\"\n", "",
		"\"late\": CodeLate", "", "return CodeLate", "return \"\"")
	cases := []struct {
		name string
		// old and updated are the files of the two trees that differ from
		// keyedTree(appGo); a file with an empty text is not in the tree.
		old, updated map[string]string
		want         []string
		// wantReasons are parts of the reasons of a test, by its name.
		wantReasons map[string]string
	}{
		{
			"a key came that the code names",
			map[string]string{data: earlyAlone}, map[string]string{data: bothKeys},
			late,
			map[string]string{
				"TestLate":  reader + "executed libs/app/app.go Late, which names CodeLate, which holds \"app.late\"",
				"TestRules": reader + "is a test of libs/text, which holds the files to its rules",
				"TestNamed": reader + "a test file of its package, libs/web/web_test.go, names \"app.late\"",
				"TestKeys":  reader + "executed libs/text/text.go Keys, which can read every key (the texts by key)",
			},
		},
		{
			"a key came that no code names yet",
			nil, map[string]string{data: "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\", \"app.new\": \"New.\"}\n"},
			[]string{"TestKeys", "TestRules"},
			nil,
		},
		{
			"a key came with its constant, which a function names from now on",
			nil,
			map[string]string{
				data:              "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\", \"app.new\": \"New.\"}\n",
				"libs/app/app.go": edit(t, appGo, "\t// CodeLate is late.\n", "\tCodeNew = prefix + \"new\"\n", "return \"app.early\"", "return CodeNew"),
			},
			[]string{"TestEarly", "TestKeys", "TestRules"},
			map[string]string{"TestEarly": reader + "executed libs/app/app.go Early, which names CodeNew, which holds \"app.new\""},
		},
		{
			"a key went that the code still names",
			nil, map[string]string{data: earlyAlone},
			late,
			map[string]string{"TestShown": reader + "executed libs/web/web.go Shown, which names libs/app.CodeLate, which holds \"app.late\""},
		},
		{
			"a key went with its constant, which only the map's commit names",
			nil,
			map[string]string{
				data:                   earlyAlone,
				"libs/app/app.go":      appWithout,
				"libs/web/web.go":      "package web\n\nfunc Shown() string { return \"\" }\n\nfunc Other() {}\n",
				"libs/web/web_test.go": "package web\n\nfunc TestNamed(t *testing.T) { want := \"\"; _ = want }\n",
			},
			late,
			map[string]string{
				"TestLate":  reader + "executed libs/app/app.go Late, which at the map's commit names CodeLate, which holds \"app.late\"",
				"TestTable": reader + "executed libs/app/app.go Table, which at the map's commit names table, which holds \"app.late\"",
				"TestShown": reader + "executed libs/web/web.go Shown, which at the map's commit names libs/app.CodeLate, which holds \"app.late\"",
				"TestNamed": reader + "a test file of its package, libs/web/web_test.go, at the map's commit names \"app.late\"",
			},
		},
		{
			"a key went with the file and the package that named it",
			nil,
			map[string]string{data: earlyAlone, "libs/app/app.go": appWithout, "libs/web/web.go": "", "libs/web/web_test.go": ""},
			[]string{"TestKeys", "TestLate", "TestRules", "TestShown", "TestTable"},
			map[string]string{"TestShown": reader + "executed libs/web/web.go Shown, which at the map's commit names libs/app.CodeLate"},
		},
		{
			"a key went, and a file of a package that names it came",
			nil, map[string]string{data: earlyAlone, "libs/app/more.go": "package app\n\nfunc More() {}\n"},
			late,
			nil,
		},
		{
			"a key that moved to another file",
			map[string]string{web: "{\"web.title\": \"Shop\"}\n"},
			map[string]string{data: earlyAlone, web: "{\"web.title\": \"Shop\", \"app.late\": \"Too late.\"}\n"},
			late,
			map[string]string{"TestLate": strings.Replace(reader, "app.json", "web.json", 1) + "executed libs/app/app.go Late, which names CodeLate"},
		},
		{
			"a key that came to a second file, beside the one that held it",
			map[string]string{web: "{\"web.title\": \"Shop\"}\n"}, map[string]string{web: "{\"web.title\": \"Shop\", \"app.late\": \"Later.\"}\n"},
			late,
			nil,
		},
		{
			"a key that went from one of the two files that held it",
			map[string]string{web: lateAlone}, map[string]string{data: earlyAlone, web: lateAlone},
			late,
			nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			trees := [2]map[string]string{keyedTree(appGo), keyedTree(appGo)}
			for i, edits := range []map[string]string{c.old, c.updated} {
				for file, body := range edits {
					trees[i][file] = body
					if body == "" {
						delete(trees[i], file)
					}
				}
			}
			tests := keyedTests()
			if trees[1]["libs/web/web_test.go"] == "" {
				delete(tests, "libs/web")
			}
			got, reasons := everyReason(planKeyed(t, keyedConfig(t), keyedMap(nil), tests, trees[0], trees[1]))
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			for name, part := range c.wantReasons {
				if !strings.Contains(reasons[name], part) {
					t.Errorf("the reasons of %s = %q, want one that holds %q", name, reasons[name], part)
				}
			}
		})
	}
}

// The value of a key may be any JSON value, such as the declaration of a
// key: what differs in it is the key's change, whichever member of it
// differs, and a member is no key of the file.
func TestAKeyWhoseValueIsAnObjectIsJudgedByItsName(t *testing.T) {
	t.Parallel()
	const declared = "{\n  \"app.early\": {\"class\": \"input\"},\n  \"app.late\": {\"class\": \"input\", \"values\": [\"at\", \"by\"]}\n}\n"
	late := []string{"TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"}
	cases := []struct {
		name, updated string
		want          []string
	}{
		{"a member of its value changed", edit(t, declared, "[\"at\", \"by\"]", "[\"at\"]"), late},
		{"the order within its value changed", edit(t, declared, "[\"at\", \"by\"]", "[\"by\", \"at\"]"), late},
		{"a member of its value came that has the name of a key", edit(t, declared, "\"values\"", "\"app.early\": 1, \"values\""), late},
		{"a declaration came", edit(t, declared, "{\n", "{\n  \"app.new\": {\"class\": \"input\"},\n"), []string{"TestKeys", "TestRules"}},
		{"a declaration went", "{\"app.early\": {\"class\": \"input\"}}\n", late},
		{"only the space in it changed", strings.ReplaceAll(declared, ": ", ":"), []string{"TestKeys", "TestRules"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tree := keyedTree(appGo)
			tree["libs/text/data/app.json"] = declared
			got, _ := selectKeyed(t, keyedConfig(t), keyedMap(nil), tree, c.updated)
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
		})
	}
}

func TestAKeyedFileReachesEveryReaderWhereItsKeysCannotBeFollowed(t *testing.T) {
	t.Parallel()
	const data, unheld = "libs/text/data/app.json", "no test of libs/text executed it when recorded, which would hold the file to its rules"
	// inputs is what a case changes of what the plan is made of.
	type inputs struct {
		cfg   *testimpact.Config
		m     *testimpact.Map
		tests map[string][]string
		old   map[string]string
	}
	// rules is the record of TestRules, the one test of the package that
	// embeds the file.
	rules := func(in inputs) *testimpact.Test {
		return &in.m.Tests[slices.IndexFunc(in.m.Tests, func(t testimpact.Test) bool { return t.Name == "TestRules" })]
	}
	// others are the readers of the other packages.
	others := slices.DeleteFunc(slices.Clone(everyReader), func(name string) bool { return name == "TestRules" })
	cases := []struct {
		name, updated string
		edit          func(in inputs)
		want          []string
		// problem is part of why the keys cannot be followed.
		problem string
	}{
		{"no JSON object", "[\"app.late\"]\n", nil, everyReader, "it is no JSON object in the tree under test"},
		{"no JSON object at the map's commit", lateChanged, func(in inputs) { in.old[data] = "[\"app.late\"]\n" }, everyReader, "it is no JSON object at the map's commit"},
		{"a broken file", "{\"app.early\": \"Too early.\", \"app.late\": \n", nil, everyReader, "it is no JSON object in the tree under test"},
		{"a file that lost a key and is broken", "{\"app.early\": \"Too early.\",}\n", nil, everyReader, "it is no JSON object in the tree under test"},
		{"a key twice", "{\"app.early\": \"Too early.\", \"app.late\": \"Late.\", \"app.late\": \"Later.\"}\n", nil, everyReader, "it gives the key \"app.late\" twice in the tree under test"},
		{"a key that came twice", "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\", \"app.new\": \"New.\", \"app.new\": \"Newer.\"}\n", nil, everyReader, "it gives the key \"app.new\" twice in the tree under test"},
		{"a second value", "{\"app.early\": \"Too early.\", \"app.late\": \"Far too late.\"} {}\n", nil, everyReader, "it holds more than one JSON value in the tree under test"},
		{
			"a value changed, and no test of its package executed the reader",
			lateChanged, func(in inputs) { rules(in).Executed = nil }, others, unheld,
		},
		{
			"a key came, and no test of its package executed the reader",
			edit(t, lateChanged, "{\n", "{\n  \"app.new\": \"New.\",\n"), func(in inputs) { rules(in).Executed = nil }, others, unheld,
		},
		{
			"the test of its package that executed the reader failed when recorded",
			lateChanged, func(in inputs) { rules(in).Passed = false }, everyReader, unheld,
		},
		{
			"the test of its package that executed the reader skipped itself when recorded",
			lateChanged, func(in inputs) { rules(in).Skipped = true }, everyReader, unheld,
		},
		{
			"the test of its package that executed the reader is gone",
			lateChanged, func(in inputs) { in.tests["libs/text"] = []string{"TestOther"} }, append([]string{"TestOther"}, others...), unheld,
		},
		{
			"the reader is one a test executes in one run and not in another",
			lateChanged, func(in inputs) {
				in.m.Sometimes = []int{slices.Index(in.m.Funcs, "libs/text/text.go#Load")}
			}, append([]string{"TestHelper"}, everyReader...), // as that rule spreads it
			"a test executes it in one run and not in another, and no test of libs/text is known to execute it in every run, which would hold the file to its rules",
		},
		{
			"a function that reads every key is none of the map",
			lateChanged, func(in inputs) { in.cfg.KeyedEmbeds[0].Every = []string{"libs/text/text.go#All"} }, everyReader,
			"the map does not hold libs/text/text.go All, which reads every key",
		},
		{
			"one of two functions that read every key is none of the map",
			lateChanged, func(in inputs) {
				in.cfg.KeyedEmbeds[0].Every = append(in.cfg.KeyedEmbeds[0].Every, "libs/text/text.go#All")
			}, everyReader,
			"the map does not hold libs/text/text.go All, which reads every key",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := inputs{cfg: keyedConfig(t), m: keyedMap(nil), tests: keyedTests(), old: keyedTree(appGo)}
			if c.edit != nil {
				c.edit(in)
			}
			updated := maps.Clone(in.old)
			updated[data] = c.updated
			got, reasons := everyReason(planKeyed(t, in.cfg, in.m, in.tests, in.old, updated))
			if want := slices.Sorted(slices.Values(c.want)); !slices.Equal(got, want) {
				t.Fatalf("picked %q, want %q", got, want)
			}
			if !strings.Contains(reasons["TestEarly"], "(its keys cannot be followed: "+c.problem) {
				t.Errorf("the reasons of TestEarly = %q, want them to say %q", reasons["TestEarly"], c.problem)
			}
		})
	}
}

// Where a Go file that may name a key cannot be read, no reader's test is
// left out. The map's commit is read for a key that went alone.
func TestAKeyedFileReachesEveryReaderWhereAGoFileDoesNotParse(t *testing.T) {
	t.Parallel()
	const data, test, broken = "libs/text/data/app.json", "libs/web/web_test.go", "package web\n\nfunc TestNamed(t *testing.T) {\n"
	late := []string{"TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"}
	whole := keyedTree(appGo)[test]
	cases := []struct {
		name string
		// was and is are the test file of libs/web in the two trees, and
		// updated the keyed file.
		was, is, updated string
		want             []string
		problem          string // what the reasons of TestEarly end with
	}{
		{"in the tree under test", whole, broken, lateChanged, everyReader, test + " does not parse"},
		{"at the map's commit, and a key went", broken, whole, earlyAlone, everyReader, test + " does not parse at the map's commit"},
		{"at the map's commit, and a value changed", broken, whole, lateChanged, late, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := keyedTree(appGo), keyedTree(appGo)
			old[test], updated[test], updated[data] = c.was, c.is, c.updated
			got, reasons := everyReason(planKeyed(t, keyedConfig(t), keyedMap(nil), keyedTests(), old, updated))
			if !slices.Equal(got, c.want) {
				t.Fatalf("picked %q, want %q", got, c.want)
			}
			if c.problem != "" && !strings.HasSuffix(reasons["TestEarly"], "(its keys cannot be followed: "+c.problem+")") {
				t.Errorf("the reasons of TestEarly = %q, want them to end with %q", reasons["TestEarly"], c.problem)
			}
		})
	}
}

func TestAKeyedFileTheConfigDoesNotListReachesEveryReader(t *testing.T) {
	t.Parallel()
	got, reasons := selectKeyed(t, fixtureConfig(t), keyedMap(nil), keyedTree(appGo), lateChanged)
	if !slices.Equal(got, everyReader) {
		t.Fatalf("got %v, want %v", got, everyReader)
	}
	if want := "executed libs/text/text.go Load, which can read files of libs/text, whose //go:embed patterns take libs/text/data/app.json, which changed"; reasons["TestEarly"] != want {
		t.Errorf("got reason %q, want %q", reasons["TestEarly"], want)
	}
}

// Where no key changed, the order of the keys or the space between them did:
// a function that hands on the file as it is hands on that too, and only the
// config says which one does.
func TestAKeyedFileWhoseValuesAreTheSameReachesTheTestsOfItsPackageAndOfEveryKey(t *testing.T) {
	t.Parallel()
	for name, updated := range map[string]string{
		"the space":             "{\"app.early\":\"Too early.\",\"app.late\":\"Too late.\"}",
		"the order of the keys": "{\n  \"app.late\": \"Too late.\",\n  \"app.early\": \"Too early.\"\n}\n",
	} {
		got, reasons := selectKeyed(t, keyedConfig(t), keyedMap(nil), keyedTree(appGo), updated)
		if want := []string{"TestKeys", "TestRules"}; !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
		if part := "executed libs/text/text.go Keys, which can read every key (the texts by key)"; !strings.Contains(reasons["TestKeys"], part) {
			t.Errorf("%s: got reason %q, want it to hold %q", name, reasons["TestKeys"], part)
		}
	}
}

// A key is a text, and the code names it by any constant expression that
// comes to it: a function that does may ask for the key. Every form stands
// for the key both where its value changed and where it went.
func TestAFunctionNamesAKeyByAnyFormOfAStringConstant(t *testing.T) {
	t.Parallel()
	const codes = "example.com/repo/libs/codes"
	// imports gives libs/app the import of libs/codes, by a name or none.
	imports := func(name string) string {
		return edit(t, appGo, "package app\n", "package app\n\nimport "+name+"\""+codes+"\"\n")
	}
	cases := []struct {
		name string
		// app is app.go, appGo where it is "", and early the body of its
		// function Early; files are the others that differ from keyedTree.
		app, early string
		files      map[string]string
		// how is how the function names "app.late", "" where it does not.
		how string
	}{
		{name: "a literal", early: "return \"app.late\"", how: "names \"app.late\""},
		{name: "a raw literal", early: "return `app.late`", how: "names \"app.late\""},
		{name: "a sum of literals", early: "return \"app.\" + \"late\"", how: "names \"app.late\""},
		{name: "a sum with a constant", early: "return prefix + \"late\"", how: "names \"app.late\""},
		{name: "a sum of three, one in parentheses", early: "return prefix + (\"la\" + \"te\")", how: "names \"app.late\""},
		{name: "a sum with a character", early: "return prefix + \"lat\" + string('e')", how: "names \"app.late\""},
		{name: "a sum with a converted constant", early: "return string(Code(prefix) + \"late\")", how: "names \"app.late\""},
		{name: "a constant of its own", early: "const code = \"app.late\"\n\treturn code", how: "names \"app.late\""},
		{name: "a constant of its own made of another of its own", early: "const own = \"app.\"\n\tconst code = own + \"late\"\n\treturn code", how: "names \"app.late\""},
		{name: "a sum with a constant of its own", early: "const own = \"app.\"\n\treturn own + \"late\"", how: "names \"app.late\""},
		{name: "a constant of its own that repeats the one before", early: "const (\n\t\town = \"app.\"\n\t\tagain\n\t)\n\treturn again + \"late\"", how: "names \"app.late\""},
		{name: "a constant of its own under the name of the package's", early: "const prefix = prefix + \"la\"\n\treturn prefix + \"te\"", how: "names \"app.late\""},
		{name: "a constant of the function a literal stands in", early: "const own = \"app.\"\n\treturn func() string { return own + \"late\" }()", how: "names \"app.late\""},
		{name: "a constant of the function a literal of which holds another of its name", early: "const own = \"app.\"\n\t_ = func() string { const own = \"web.\"; return own }\n\treturn own + \"late\"", how: "names \"app.late\""},
		{
			name: "a constant that repeats the one before",
			app:  edit(t, appGo, "\tCodeLate Code = prefix + \"late\"\n", "\tCodeLate Code = prefix + \"late\"\n\tCodeAgain\n"), early: "return string(CodeAgain)", how: "names CodeAgain, which holds \"app.late\"",
		},
		{
			name: "a converted constant",
			app:  appGo + "\nconst CodeMade = Code(prefix + \"late\")\n", early: "return string(CodeMade)", how: "names CodeMade, which holds \"app.late\"",
		},
		{
			name: "the greater of two texts",
			app:  appGo + "\nconst most = max(\"app.\", prefix+\"late\")\n", early: "return most", how: "names most, which holds \"app.late\"",
		},
		{name: "a sum with the lesser of two texts", early: "return min(prefix, \"b\") + \"late\"", how: "names \"app.late\""},
		{
			name:  "a constant that each build declares, one of them as the key",
			early: "return perBuild",
			files: map[string]string{
				"libs/app/code_linux.go": "package app\n\nconst perBuild = \"app.late\"\n",
				"libs/app/code_other.go": "//go:build !linux\n\npackage app\n\nconst perBuild = \"app.none\"\n",
			},
			how: "names perBuild, which holds \"app.late\"",
		},
		{
			name:  "a constant that each build declares, the last of them as the key and the first as a part of it",
			early: "return perBuild",
			files: map[string]string{
				"libs/app/code_linux.go": "package app\n\nconst perBuild = \"app.\"\n",
				"libs/app/code_other.go": "//go:build !linux\n\npackage app\n\nconst perBuild = \"app.late\"\n",
			},
			how: "names perBuild, which holds \"app.late\"",
		},
		{
			name:  "a part that each build declares",
			early: "return perBuild + \"late\"",
			files: map[string]string{
				"libs/app/code_linux.go": "package app\n\nconst perBuild = \"app.\"\n",
				"libs/app/code_other.go": "//go:build !linux\n\npackage app\n\nconst perBuild = \"web.\"\n",
			},
			how: "names \"app.late\"",
		},
		{
			name:  "a sum with a part before it that each build declares, the last as the key's",
			early: "return perBuild + \"ate\"",
			files: map[string]string{
				"libs/app/code_linux.go": "package app\n\nconst perBuild = \"app.\"\n",
				"libs/app/code_other.go": "//go:build !linux\n\npackage app\n\nconst perBuild = \"app.l\"\n",
			},
			how: "names \"app.late\"",
		},
		{
			name:  "a sum with a part after it that each build declares, the last as the key's",
			early: "return \"app.\" + perBuild",
			files: map[string]string{
				"libs/app/code_linux.go": "package app\n\nconst perBuild = \"la\"\n",
				"libs/app/code_other.go": "//go:build !linux\n\npackage app\n\nconst perBuild = \"late\"\n",
			},
			how: "names \"app.late\"",
		},
		{
			name: "the second of two constants of one line",
			app:  appGo + "\nconst none, both = \"\", prefix + \"late\"\n", early: "return both", how: "names both, which holds \"app.late\"",
		},
		{
			name: "the first of two constants given one value, which no build takes",
			app:  appGo + "\nconst one, two = \"app.late\"\n", early: "return one", how: "names one, which holds \"app.late\"",
		},
		{
			name: "one of two constants that two builds make of each other, where a function before it names the other",
			app:  edit(t, appGo, "func Late() Code { return CodeLate }", "func Late() Code { return two }"), early: "return one",
			files: map[string]string{
				"libs/app/code_linux.go": "package app\n\nconst (\n\tone = two\n\ttwo = prefix + \"late\"\n)\n",
				"libs/app/code_other.go": "//go:build !linux\n\npackage app\n\nconst (\n\tone = \"app.none\"\n\ttwo = one\n)\n",
			},
			how: "names one, which holds \"app.late\"",
		},
		{
			name: "a literal, beside a function without a body",
			app:  appGo + "\nfunc now() int64\n", early: "return \"app.late\"", how: "names \"app.late\"",
		},
		{
			name:  "two constants that two builds make of each other",
			early: "return one",
			files: map[string]string{
				"libs/app/code_linux.go": "package app\n\nconst (\n\tone = two\n\ttwo = prefix + \"late\"\n)\n",
				"libs/app/code_other.go": "//go:build !linux\n\npackage app\n\nconst (\n\tone = \"app.none\"\n\ttwo = one\n)\n",
			},
			how: "names one, which holds \"app.late\"",
		},
		{
			name: "a constant of another package",
			app:  imports(""), early: "return codes.Late",
			files: map[string]string{"libs/codes/codes.go": "package codes\n\nconst Late = \"app.late\"\n"},
			how:   "names libs/codes.Late, which holds \"app.late\"",
		},
		{
			name: "a constant of another package under a name of the file's",
			app:  imports("c "), early: "return c.Late",
			files: map[string]string{"libs/codes/codes.go": "package codes\n\nconst Late = \"app.late\"\n"},
			how:   "names libs/codes.Late, which holds \"app.late\"",
		},
		{
			name: "a constant of another package that has another name than its directory",
			app:  imports(""), early: "return refusal.Late",
			files: map[string]string{"libs/codes/codes.go": "package refusal\n\nconst Late = \"app.late\"\n"},
			how:   "names libs/codes.Late, which holds \"app.late\"",
		},
		{
			name: "a constant of another package, the first file of which no build holds",
			app:  imports(""), early: "return codes.Late",
			files: map[string]string{
				"libs/codes/a_gen.go": "//go:build ignore\n\npackage main\n\nfunc main() {}\n",
				"libs/codes/codes.go": "package codes\n\nconst Late = \"app.late\"\n",
			},
			how: "names libs/codes.Late, which holds \"app.late\"",
		},
		{
			name: "a constant of a package whose name a file of another has, which no build holds",
			app:  edit(t, imports(""), "package app\n", "package app\n\nimport \"example.com/repo/libs/words\"\n"), early: "_ = words.First\n\treturn codes.Late",
			files: map[string]string{
				"libs/codes/codes.go": "package codes\n\nconst Late = \"app.late\"\n",
				"libs/words/gen.go":   "//go:build ignore\n\npackage codes\n\nfunc main() {}\n",
				"libs/words/words.go": "package words\n\nconst First = \"app.none\"\n",
			},
			how: "names libs/codes.Late, which holds \"app.late\"",
		},
		{
			name: "a sum with a constant of a package whose name a file of another has, which no build holds",
			app:  edit(t, imports(""), "package app\n", "package app\n\nimport \"example.com/repo/libs/words\"\n"), early: "_ = words.First\n\treturn codes.App + \"late\"",
			files: map[string]string{
				"libs/codes/codes.go": "package codes\n\nconst App = \"app.\"\n",
				"libs/words/gen.go":   "//go:build ignore\n\npackage codes\n\nfunc main() {}\n",
				"libs/words/words.go": "package words\n\nconst First = \"app.none\"\n",
			},
			how: "names \"app.late\"",
		},
		{
			name: "a sum with a constant of another package",
			app:  imports(""), early: "return codes.App + \"late\"",
			files: map[string]string{"libs/codes/codes.go": "package codes\n\nconst App = \"app.\"\n"},
			how:   "names \"app.late\"",
		},
		{
			name: "a constant that a dot import brings",
			app:  imports(". "), early: "return Late",
			files: map[string]string{"libs/codes/codes.go": "package codes\n\nconst Late = \"app.late\"\n"},
			how:   "names libs/codes.Late, which holds \"app.late\"",
		},
		{
			name: "a sum with a constant that a dot import brings",
			app:  imports(". "), early: "return App + \"late\"",
			files: map[string]string{"libs/codes/codes.go": "package codes\n\nconst App = \"app.\"\n"},
			how:   "names \"app.late\"",
		},
		{
			name: "a variable that a dot import brings",
			app:  imports(". "), early: "return All[0]",
			files: map[string]string{"libs/codes/codes.go": "package codes\n\nvar All = []string{\"app.late\"}\n"},
			how:   "names libs/codes.All, which holds \"app.late\"",
		},
		{
			name: "a field of a variable",
			app:  appGo + "\nvar codes = struct{ late string }{late: \"app.late\"}\n", early: "return codes.late",
			how: "names codes, which holds \"app.late\"",
		},
		{
			name: "a variable made of a sum",
			app:  appGo + "\nvar made = prefix + \"late\"\n", early: "return made", how: "names made, which holds \"app.late\"",
		},
		{
			name: "the last variable of the last line of a declaration",
			app:  appGo + "\nvar (\n\tnone = \"\"\n\tfirst, second = \"\", \"app.late\"\n)\n", early: "return second", how: "names second, which holds \"app.late\"",
		},
		{
			name: "a variable made of one declared after it, which is made of one of another package",
			app:  imports("") + "\nvar first = second\n\nvar second = codes.All\n", early: "return first[0]",
			files: map[string]string{"libs/codes/codes.go": "package codes\n\nvar All = []string{\"app.late\"}\n"},
			how:   "names first, which holds \"app.late\"",
		},
		{
			name: "a variable that two packages of two builds hand each other",
			app:  imports(""), early: "return codes.Second",
			files: map[string]string{
				"libs/codes/codes_linux.go": "package codes\n\nimport \"example.com/repo/libs/words\"\n\nvar Second = words.First\n",
				"libs/codes/codes_other.go": "//go:build !linux\n\npackage codes\n\nvar Late = \"app.late\"\n\nvar Second = Late\n",
				"libs/words/words_linux.go": "package words\n\nvar First = \"app.none\"\n",
				"libs/words/words_other.go": "//go:build !linux\n\npackage words\n\nimport \"example.com/repo/libs/codes\"\n\nvar First = codes.Late\n",
			},
			how: "names libs/codes.Second, which holds \"app.late\"",
		},
		{name: "a sum that comes to another text", early: "return prefix + \"lat\" + \"er\""},
		{name: "a difference of no text", early: "n := 3 - 1\n\t_ = n\n\treturn prefix"},
		{name: "a sum with a variable, which every is for", early: "late := \"late\"\n\treturn prefix + late"},
		{name: "a sum with a variable of a declaration", early: "var late = \"late\"\n\treturn prefix + late"},
		{name: "a blank variable, beside a blank assignment", app: appGo + "\nvar _ = []Code{CodeLate}\n", early: "_ = 1\n\treturn \"\""},
		{
			name: "a constant of another function",
			app:  appGo + "\nfunc Other() string { const own = \"app.\"; return own }\n", early: "own := \"web.\"\n\treturn own + \"late\"",
		},
	}
	went := keyedTree(appGo)["libs/text/data/app.json"]
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.app == "" {
				c.app = appGo
			}
			tree := keyedTree(edit(t, c.app, "func Early() string { return \"app.early\" }", "func Early() string {\n\t"+c.early+"\n}"))
			maps.Copy(tree, c.files)
			for change, files := range map[string][2]string{"changed": {went, lateChanged}, "went": {went, earlyAlone}} {
				tree["libs/text/data/app.json"] = files[0]
				_, reasons := selectKeyed(t, keyedConfig(t), keyedMap(nil), tree, files[1])
				reason, asks := reasons["TestEarly"]
				if asks != (c.how != "") || !strings.HasSuffix(reason, "which "+c.how) && c.how != "" {
					t.Errorf("the key %s: the reason of TestEarly = %q, want one that ends with %q", change, reason, c.how)
				}
			}
		})
	}
}

// The test files of a package and those of its external test package may each
// declare a constant of one name, and so may the package itself and the
// latter: each stands for the code it is declared beside.
func TestATestFileNamesAKeyByWhatItsPackageDeclares(t *testing.T) {
	t.Parallel()
	const inside, outside = "libs/web/web_test.go", "libs/web/out_test.go"
	const named = "func TestNamed(t *testing.T) { _ = prefix + \"late\" }\n"
	cases := []struct {
		name string
		// web is what web.go holds beside its two functions, body what
		// Other returns, and files are the test files.
		web, body string
		files     map[string]string
		// why is part of the reasons of TestNamed, "" where no code of the
		// package names the key.
		why string
	}{
		{
			"one that the package declares", "const prefix = \"app.\"\n", "",
			map[string]string{inside: "package web\n\n" + named}, "a test file of its package, " + inside + ", names \"app.late\"",
		},
		{
			"a variable that the package declares", "var codes = []string{\"app.late\"}\n", "",
			map[string]string{inside: "package web\n\nfunc TestNamed(t *testing.T) { _ = codes[0] }\n"}, "a test file of its package, " + inside + ", names codes, which holds \"app.late\"",
		},
		{
			"one that two test files declare, the first as the key's",
			"", "",
			map[string]string{outside: "package web_test\n\nconst prefix = \"app.\"\n\n" + named, inside: "package web\n\nconst prefix = \"web.\"\n"},
			"a test file of its package, " + outside + ", names \"app.late\"",
		},
		{
			"one that two test files declare, the last as the key's",
			"", "",
			map[string]string{outside: "package web_test\n\nconst prefix = \"web.\"\n", inside: "package web\n\nconst prefix = \"app.\"\n\n" + named},
			"a test file of its package, " + inside + ", names \"app.late\"",
		},
		{
			"one that the package declares, and the external test package another of its name",
			"const prefix = \"app.\"\n", "",
			map[string]string{outside: "package web_test\n\nconst prefix = \"web.\"\n", inside: "package web\n\n" + named},
			"a test file of its package, " + inside + ", names \"app.late\"",
		},
		{
			"a part of it that a test file of the package hands to the external test package",
			"const prefix = \"app.\"\n", "",
			map[string]string{
				"libs/web/export_test.go": "package web\n\nconst Prefix = prefix\n",
				outside:                   "package web_test\n\nimport \"example.com/repo/libs/web\"\n\nfunc TestNamed(t *testing.T) { _ = web.Prefix + \"late\" }\n",
			},
			"a test file of its package, " + outside + ", names \"app.late\"",
		},
		{
			"a part of it that a test file hands to the external test package, of a package that holds test files alone",
			"", "",
			map[string]string{
				"libs/web/web.go":         "",
				"libs/web/export_test.go": "package web\n\nconst Prefix = \"app.\"\n",
				outside:                   "package web_test\n\nimport \"example.com/repo/libs/web\"\n\nfunc TestNamed(t *testing.T) { _ = web.Prefix + \"late\" }\n",
			},
			"a test file of its package, " + outside + ", names \"app.late\"",
		},
		{
			"one of another function's own",
			"", "",
			map[string]string{inside: "package web\n\nfunc other() string {\n\tconst own = \"app.\"\n\treturn own\n}\n\nfunc TestNamed(t *testing.T) {\n\town := other()\n\t_ = own + \"late\"\n}\n"}, "",
		},
		{
			"one of the package's name, which a function of the package does not see",
			"const prefix = \"web.\"\n", "prefix + \"late\"",
			map[string]string{outside: "package web_test\n\nconst prefix = \"app.\"\n\nfunc TestNamed(t *testing.T) { _ = web.Other() + prefix }\n"}, "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tree := keyedTree(appGo)
			delete(tree, inside)
			tree["libs/web/web.go"] = "package web\n\n" + c.web + "\nfunc Shown() string { return \"\" }\n\nfunc Other() string { return " + cmp.Or(c.body, "\"\"") + " }\n"
			maps.Copy(tree, c.files)
			maps.DeleteFunc(tree, func(_, body string) bool { return body == "" })
			_, reasons := selectKeyed(t, keyedConfig(t), keyedMap(nil), tree, lateChanged)
			if reason, asks := reasons["TestNamed"]; asks != (c.why != "") || !strings.Contains(reason, c.why) {
				t.Errorf("the reason of TestNamed = %q, want one that holds %q", reason, c.why)
			}
			// It executed a function of the package, whose tests it is none of.
			if reason, asks := reasons["TestShown"]; asks {
				t.Errorf("picked TestShown for %q", reason)
			}
		})
	}
}

func TestAKeyNamedWhereTheMapCannotFollowItReachesMore(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		extra      string
		want       []string
		wantReason string // "<test>: <part of its reason>"
	}{
		{
			"a function the map does not hold stands for its package",
			"\nfunc Later() Code { return CodeLate + \"r\" }\n",
			[]string{"TestEarly", "TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"},
			"TestEarly: executed the package libs/app, whose libs/app/app.go Later, which the map does not hold, names CodeLate",
		},
		{
			"an init function stands for every test that links the package",
			"\nfunc init() { _ = CodeLate }\n",
			[]string{"TestEarly", "TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"},
			"TestEarly: links libs/app, whose init function in libs/app/app.go names CodeLate",
		},
		{
			"an initialiser that calls stands for every test that links the package",
			"\nfunc register(c Code) bool { return c != \"\" }\n\nvar _ = register(CodeLate)\n",
			[]string{"TestEarly", "TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"},
			"TestEarly: links libs/app, whose initialiser in libs/app/app.go names CodeLate, which holds \"app.late\" when every process that links the package starts",
		},
		{
			"an initialiser that calls, the last of several",
			"\nfunc register(c Code) bool { return c != \"\" }\n\nvar (\n\tfirst       = 1\n\tsecond, third = 2, register(CodeLate)\n)\n",
			[]string{"TestEarly", "TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"},
			"TestEarly: links libs/app, whose initialiser in libs/app/app.go names CodeLate, which holds \"app.late\" when every process that links the package starts",
		},
		{
			"an initialiser that calls, after one of its line that only names the key",
			"\nfunc register(c Code) bool { return c != \"\" }\n\nvar code, known = CodeLate, register(CodeLate)\n",
			[]string{"TestEarly", "TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"},
			"TestEarly: links libs/app, whose initialiser in libs/app/app.go names CodeLate, which holds \"app.late\" when every process that links the package starts",
		},
		{
			"an initialiser that calls, of a key that a variable holds",
			"\nfunc register(c map[string]Code) bool { return c != nil }\n\nvar _ = register(table)\n",
			[]string{"TestEarly", "TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"},
			"TestEarly: links libs/app, whose initialiser in libs/app/app.go names table, which holds \"app.late\"",
		},
		{
			"an initialiser that only makes a value stands for no test",
			"\nvar codes = []Code{CodeLate}\n",
			[]string{"TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"},
			"TestLate: executed libs/app/app.go Late, which names CodeLate",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons := selectKeyed(t, keyedConfig(t), keyedMap(nil), keyedTree(appGo+c.extra), lateChanged)
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			name, part, _ := strings.Cut(c.wantReason, ": ")
			if !strings.Contains(reasons[name], part) {
				t.Errorf("%s: got reason %q, want it to hold %q", name, reasons[name], part)
			}
		})
	}
}

// A function that a test executes in one run and not in another may be
// executed next time by any test that executed its package. What it names,
// and every key where the config lists it, reaches them as a change of the
// function itself would, unless the level leaves them out. Which function a
// test executes in the place of one the tree no longer has under its name is
// not known: one that asks for the key may be it.
func TestAFunctionThatATestMayExecuteNextTimeReachesTheTestsOfItsPackage(t *testing.T) {
	t.Parallel()
	const data, late, table = "libs/text/data/app.json", "libs/app/app.go#Late", "libs/app/app.go#Table"
	const withNew = "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\", \"app.new\": \"New.\"}\n"
	asked := []string{"TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"}
	sometimes := func(key string) func(*testimpact.Config, *testimpact.Map) {
		return func(_ *testimpact.Config, m *testimpact.Map) { m.Sometimes = []int{slices.Index(m.Funcs, key)} }
	}
	cases := []struct {
		name string
		edit func(*testimpact.Config, *testimpact.Map)
		// updated are the files that differ from keyedTree(appGo).
		updated map[string]string
		// want are the picks, and narrow those at the level
		// sometimes=function.
		want, narrow []string
		wantReason   string // "<test>: <part of its reasons>"
	}{
		{
			"one that names a key whose value changed",
			sometimes(late), map[string]string{data: lateChanged},
			everyReader, asked,
			"TestEarly: executed the package libs/app, and libs/app/app.go Late, which a test executes in one run and not in another, names CodeLate, which holds \"app.late\"",
		},
		{
			"one that named a key that went",
			sometimes(late),
			map[string]string{data: earlyAlone, "libs/app/app.go": edit(t, appGo, "return CodeLate", "return \"\"")},
			everyReader, asked,
			"TestEarly: executed the package libs/app, and libs/app/app.go Late, which a test executes in one run and not in another, at the map's commit names CodeLate, which holds \"app.late\"",
		},
		{
			"one the config lists as reading every key",
			func(cfg *testimpact.Config, m *testimpact.Map) {
				cfg.KeyedEmbeds[0].Every = append(cfg.KeyedEmbeds[0].Every, table)
				sometimes(table)(cfg, m)
			},
			map[string]string{data: withNew},
			[]string{"TestEarly", "TestKeys", "TestLate", "TestRules", "TestTable"}, []string{"TestKeys", "TestRules", "TestTable"},
			"TestLate: executed the package libs/app, and libs/app/app.go Table, which a test executes in one run and not in another, can read every key (the texts by key)",
		},
		{
			"one that a test may execute in the place of one that is gone",
			func(_ *testimpact.Config, m *testimpact.Map) {
				at := slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == "TestEarly" })
				m.Tests[at].Lost = []string{"libs/app"}
			},
			map[string]string{data: lateChanged},
			everyReader, everyReader,
			"TestEarly: executed a function of libs/app the tree no longer has under that name, which may be libs/app/app.go Late now, which names CodeLate, which holds \"app.late\"",
		},
		{
			"one the config lists, in the place of one that is gone",
			func(cfg *testimpact.Config, m *testimpact.Map) {
				cfg.KeyedEmbeds[0].Every = append(cfg.KeyedEmbeds[0].Every, table)
				at := slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == "TestEarly" })
				m.Tests[at].Lost = []string{"libs/app"}
			},
			map[string]string{data: withNew},
			[]string{"TestEarly", "TestKeys", "TestRules", "TestTable"}, []string{"TestEarly", "TestKeys", "TestRules", "TestTable"},
			"TestEarly: executed a function of libs/app the tree no longer has under that name, which may be libs/app/app.go Table now, which can read every key (the texts by key)",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg, m, old, updated := keyedConfig(t), keyedMap(nil), keyedTree(appGo), keyedTree(appGo)
			c.edit(cfg, m)
			maps.Copy(updated, c.updated)
			in := testimpact.Input{Config: cfg, Map: m, Tests: keyedTests(), Source: source{old: old, updated: updated}}
			for _, file := range slices.Sorted(maps.Keys(c.updated)) {
				in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: 'M'})
			}
			got, reasons := everyReason(selectPlan(t, in))
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if name, part, _ := strings.Cut(c.wantReason, ": "); !strings.Contains(reasons[name], part) {
				t.Errorf("the reasons of %s = %q, want one that holds %q", name, reasons[name], part)
			}
			in.Levels = testimpact.Levels{Sometimes: "function"}
			if got, _ := everyReason(selectPlan(t, in)); !slices.Equal(got, c.narrow) {
				t.Errorf("at the level sometimes=function: picked %q, want %q", got, c.narrow)
			}
		})
	}
}

// landedKeyed is what a plan over m is made of for the change from base to
// updated, where a landing made base of old, the tree of the map's commit.
func landedKeyed(t *testing.T, m *testimpact.Map, old, base, updated map[string]string) testimpact.Input {
	t.Helper()
	return testimpact.Input{
		Config: keyedConfig(t), Map: m, Tests: keyedTests(), Source: baseSource{source{old: old, updated: updated}, base},
		Changes: differing(base, updated, old), Since: differing(old, base, old),
	}
}

// A function that names a key and that the change itself adds stands for no
// other of its package: no recorded test executed it, and one comes to it
// only through code that changed with it, which its own rule judges. One
// that a landing added since the map's commit does, for a record older than
// it may hold its caller alone.
func TestAFunctionTheChangeAddsThatNamesAKeyReachesNoOtherTestOfItsPackage(t *testing.T) {
	t.Parallel()
	const data, app = "libs/text/data/app.json", "libs/app/app.go"
	const withNew = "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\", \"app.new\": \"New.\"}\n"
	const refuse = "\nconst CodeNew = \"app.new\"\n\nfunc Refuse() string { return CodeNew }\n"
	calls := edit(t, appGo, "return \"app.early\"", "return Refuse()") + refuse
	own := []string{"TestKeys", "TestRules"}
	spread := []string{"TestEarly", "TestKeys", "TestLate", "TestRules", "TestTable"}
	cases := []struct {
		name string
		// base and updated are the files that differ from keyedTree(appGo),
		// the tree of the map's commit; base is nil without a base.
		base, updated map[string]string
		// want are the picks, blind those of a source that does not read
		// the base, which cannot tell what a landing did to a file.
		want, blind []string
		wantReason  string // "<test>: <part of its reasons>"
	}{
		{
			"a new function of a file that was there",
			nil, map[string]string{data: withNew, app: appGo + refuse},
			own, own, "",
		},
		{
			"a new function that a changed one calls",
			nil, map[string]string{data: withNew, app: calls},
			append([]string{"TestEarly"}, own...), append([]string{"TestEarly"}, own...), "TestEarly: executed libs/app/app.go Early, which changed",
		},
		{
			"a new file with a function and a function literal",
			nil, map[string]string{data: withNew, "libs/app/refuse.go": "package app\n" + refuse + "\nvar refused = func() string { return CodeNew }\n"},
			own, own, "",
		},
		{
			"a new function of a file a landing changed",
			map[string]string{app: appGo + "\nfunc Landed() {}\n"}, map[string]string{data: withNew, app: appGo + "\nfunc Landed() {}\n" + refuse},
			own, spread, "",
		},
		{
			"a function a landing added",
			map[string]string{app: appGo + refuse}, map[string]string{data: withNew, app: appGo + refuse},
			spread, spread, "TestLate: executed the package libs/app, whose libs/app/app.go Refuse, which the map does not hold, names CodeNew",
		},
		{
			"a function a landing added to a file the change edits too",
			map[string]string{app: appGo + refuse}, map[string]string{data: withNew, app: calls},
			spread, spread, "TestLate: executed the package libs/app, whose libs/app/app.go Refuse, which the map does not hold, names CodeNew",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, base, updated := keyedTree(appGo), keyedTree(appGo), keyedTree(appGo)
			maps.Copy(base, c.base)
			maps.Copy(updated, c.updated)
			in := landedKeyed(t, keyedMap(nil), old, base, updated)
			for _, trees := range []struct {
				source testimpact.Source
				want   []string
			}{{in.Source, c.want}, {source{old: old, updated: updated}, c.blind}} {
				in.Source = trees.source
				got, reasons := everyReason(selectPlan(t, in))
				if !slices.Equal(got, trees.want) {
					t.Errorf("picked %q with a source %T, want %q", got, in.Source, trees.want)
				}
				if name, part, _ := strings.Cut(c.wantReason, ": "); !strings.Contains(reasons[name], part) {
					t.Errorf("the reasons of %s = %q with a source %T, want one that holds %q", name, reasons[name], in.Source, part)
				}
			}
		})
	}
}

// One that stood at the map's commit and that the map does not hold is not
// what the change adds, whatever else the change does to its file.
func TestAFunctionThatStoodStandsForItsPackageWhereTheChangeEditsItsFile(t *testing.T) {
	t.Parallel()
	const stood = "libs/app/stood.go"
	old := keyedTree(appGo)
	old[stood] = "package app\n\nfunc Refuse() string { return \"app.new\" }\n"
	updated := maps.Clone(old)
	updated[stood] += "\nfunc More() {}\n"
	updated["libs/text/data/app.json"] = "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\", \"app.new\": \"New.\"}\n"
	got, reasons := everyReason(planKeyed(t, keyedConfig(t), keyedMap(nil), keyedTests(), old, updated))
	if want := []string{"TestEarly", "TestKeys", "TestLate", "TestRules", "TestTable"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q", got, want)
	}
	if part := "executed the package libs/app, whose " + stood + " Refuse, which the map does not hold, names \"app.new\""; !strings.Contains(reasons["TestLate"], part) {
		t.Errorf("the reasons of TestLate = %q, want one that holds %q", reasons["TestLate"], part)
	}
}

// A package that a landing added since the map's commit is code no record
// knows. Where it names a changed key, a test whose code changed since may
// ask for the key through it, as it may execute the package's own code when
// that changes; a test whose code did not cannot.
func TestAKeyNamedByAPackageThatCameAfterTheMapReachesTheTestsWithAnOlderRecord(t *testing.T) {
	t.Parallel()
	const data, web = "libs/text/data/app.json", "libs/text/data/web.json"
	const app, refusal, broken = "libs/app/app.go", "libs/refusal/refusal.go", "libs/refusal/broken.go"
	const withNew = "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\", \"app.old\": \"Old.\", \"app.new\": \"New.\"}\n"
	const names = "package refusal\n\nconst Code = \"app.new\"\n\nfunc Text() string { return Code }\n"
	// libs/app waits in every tree for libs/text, which starts after
	// libs/refusal: that package's coming changes no order.
	tree := keyedTree(edit(t, appGo, "package app\n", "package app\n\nimport _ \"example.com/repo/libs/text\"\n"))
	tree["libs/text/text.go"] += "\nfunc init() { println() }\n"
	tree[data], tree[web] = edit(t, withNew, ", \"app.new\": \"New.\"", ""), "{\"web.title\": \"Shop\"}\n"
	tree["libs/text/data/an.json"] = "{\"an.title\": \"Shop\"}\n"
	calls := edit(t, tree[app], "import _ ", "import \"example.com/repo/libs/refusal\"\nimport _ ", "return \"app.early\"", "return refusal.Text()")
	blank := edit(t, tree[app], "import _ ", "import _ \"example.com/repo/libs/refusal\"\nimport _ ")
	landed := map[string]string{refusal: names, app: calls, data: withNew}
	newer := edit(t, withNew, "New.", "Newer.")
	older := []string{"TestEarly", "TestKeys", "TestRules"}
	// everyTest are the tests whose binary the landing made start more.
	everyTest := slices.Sorted(slices.Values(append([]string{"TestHelper"}, everyReader...)))
	cases := []struct {
		name string
		// landed are the files of the change's base that differ from tree,
		// that of the map's commit, and changed those the change edits.
		landed, changed map[string]string
		want            []string
		wantReason      string // part of the reasons of TestEarly
	}{
		{
			"the value of the key changed, and that of a key of another file",
			landed, map[string]string{data: newer, web: "{\"web.title\": \"Store\"}\n"},
			older, "its record is older than the code it runs (executed libs/app/app.go Early, which changed, since the map's commit), and the change touches " + data + ", of which libs/refusal/refusal.go Text, in a package that came after the map's commit, names Code, which holds \"app.new\"",
		},
		{
			"the value of the key changed, and that of a key of a file before it",
			landed, map[string]string{data: newer, "libs/text/data/an.json": "{\"an.title\": \"Store\"}\n"},
			older, "and the change touches " + data + ", of which libs/refusal/refusal.go Text, in a package that came after the map's commit, names Code, which holds \"app.new\"",
		},
		{
			"the key went",
			map[string]string{refusal: strings.ReplaceAll(names, "app.new", "app.old"), app: calls},
			map[string]string{data: "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\"}\n"},
			older, "libs/refusal/refusal.go Text, in a package that came after the map's commit, names Code, which holds \"app.old\"",
		},
		{
			"the package names it as the binary starts",
			map[string]string{refusal: "package refusal\n\nconst Code = \"app.new\"\n\nfunc init() { println(Code) }\n", app: blank, data: withNew},
			map[string]string{data: newer},
			everyTest, "of which the init function in libs/refusal/refusal.go, in a package that came after the map's commit, names Code, which holds \"app.new\"",
		},
		{
			"the package has a function that the config lists as reading every key",
			map[string]string{refusal: "package refusal\n\nfunc All() string { return \"\" }\n", app: strings.ReplaceAll(calls, "refusal.Text()", "refusal.All()"), data: withNew},
			map[string]string{data: newer},
			older, "of which libs/refusal/refusal.go All, in a package that came after the map's commit, can read every key (the texts by key)",
		},
		{
			"a file of the package does not parse",
			map[string]string{refusal: names, broken: "package refusal\n\nfunc {\n", app: calls, data: withNew}, map[string]string{data: newer},
			everyReader, "(its keys cannot be followed: " + broken + " does not parse)",
		},
		{
			"a file of the package does not parse, and no code of another package names it",
			map[string]string{refusal: names, broken: "package refusal\n\nfunc {\n", app: blank, data: withNew},
			map[string]string{data: newer},
			everyTest, "the change touches " + data + ", and " + broken + " does not parse, in a package that came after the map's commit, and may name a key of it",
		},
		{
			"the package names no changed key",
			map[string]string{refusal: strings.ReplaceAll(names, "app.new", "app.other"), app: calls}, map[string]string{data: edit(t, tree[data], "Too late.", "Later.")},
			[]string{"TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"}, "",
		},
		{
			"the change adds the package itself",
			nil, landed,
			older, "executed libs/app/app.go Early, which changed",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			base, updated := maps.Clone(tree), maps.Clone(tree)
			maps.Copy(base, c.landed)
			maps.Copy(updated, c.landed)
			maps.Copy(updated, c.changed)
			m := keyedMap(nil)
			// Every binary says what it links, so that the package's coming
			// is a reason for no test that does not execute it.
			text := []string{mp + "libs/text", "embed", "testing"}
			app := append([]string{mp + "libs/app"}, text...)
			m.SetLinked(map[string][]string{"libs/text": text, "libs/app": app, "libs/web": append([]string{mp + "libs/web"}, app...)})
			in := landedKeyed(t, m, tree, base, updated)
			if strings.Contains(updated[refusal], "func All(") {
				in.Config.KeyedEmbeds[0].Every = append(in.Config.KeyedEmbeds[0].Every, refusal+"#All")
			}
			for _, level := range []testimpact.Levels{{}, {Stale: "came"}} {
				in.Levels = level
				got, reasons := everyReason(selectPlan(t, in))
				if !slices.Equal(got, c.want) {
					t.Errorf("at the levels %q: picked %q, want %q", level, got, c.want)
				}
				if !strings.Contains(reasons["TestEarly"], c.wantReason) || strings.Contains(reasons["TestEarly"], web) {
					t.Errorf("at the levels %q: the reasons of TestEarly = %q, want one that holds %q, and none for %s", level, reasons["TestEarly"], c.wantReason, web)
				}
			}
		})
	}
}

// A function that a landing added, to a package the map knows or to one it
// does not, is no more in a record than a package that came. Where it names a
// changed key, a test whose code changed since may ask for the key through
// it; the package rule alone finds only those that executed its package.
func TestAKeyNamedByAFunctionThatLandedReachesTheTestsWithAnOlderRecord(t *testing.T) {
	t.Parallel()
	const data, app, web = "libs/text/data/app.json", "libs/app/app.go", "libs/web/web.go"
	const words, more = "libs/words/words.go", "libs/more/more.go"
	const withNew = "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\", \"app.new\": \"New.\"}\n"
	const names = "\nconst CodeNew = \"app.new\"\n\nfunc Refuse() string { return CodeNew }\n"
	// The test files of libs/web name no key, and libs/words and libs/more
	// are packages that no test binary linked. A file of libs/app names
	// "app.late" as the binary starts, and in a function of another build.
	tree := keyedTree(appGo)
	tree["libs/app/stood.go"] = "package app\n\nfunc init() { println(CodeLate) }\n"
	tree["libs/app/stood_windows.go"] = "package app\n\nfunc Stood() string { return string(CodeLate) }\n"
	tree[data], tree["libs/web/web_test.go"] = withNew, "package web\n\nfunc TestNamed(t *testing.T) {}\n"
	tree[words] = "package words\n\nimport \"example.com/repo/libs/more\"\n\nfunc First() string { return more.Second() }\n"
	tree[more] = "package more\n\nfunc Second() string { return \"app.new\" }\n\nfunc All() {}\n"
	// calls is web.go, whose Other calls what is given, of a package of libs
	// that it imports beside libs/app.
	calls := func(pkg, call string) string {
		const imports = "import \"example.com/repo/libs/app\"\n"
		return edit(t, tree[web], imports, imports+"import \"example.com/repo/libs/"+pkg+"\"\n", "func Other() {}", "func Other() { "+call+" }")
	}
	newer := edit(t, withNew, "New.", "Newer.")
	reordered := edit(t, withNew, "\"app.early\": \"Too early.\", \"app.late\": \"Too late.\"", "\"app.late\": \"Too late.\", \"app.early\": \"Too early.\"")
	own := []string{"TestKeys", "TestRules"}
	inApp := []string{"TestEarly", "TestKeys", "TestLate", "TestRules", "TestTable"}
	older := func(picks []string) []string {
		return slices.Sorted(slices.Values(append([]string{"TestNamed"}, picks...)))
	}
	const record = "its record is older than the code it runs (executed libs/web/web.go Other, which changed, since the map's commit), and the change touches " + data + ", "
	cases := []struct {
		name string
		// landed are the files of the change's base that differ from tree,
		// that of the map's commit, and changed those the change edits.
		landed, changed map[string]string
		// every are the functions the config lists beside Keys.
		every      []string
		want       []string
		wantReason string // part of the reasons of TestNamed
	}{
		{
			"of a package the map knows",
			map[string]string{app: appGo + names, web: calls("app", "app.Refuse()")}, map[string]string{data: newer}, nil,
			older(inApp), record + "of which libs/app/app.go Refuse, which the map does not hold, names CodeNew, which holds \"app.new\"",
		},
		{
			"of a new file of a package the map knows",
			map[string]string{"libs/app/refuse.go": "package app\n" + names, web: calls("app", "app.Refuse()")}, map[string]string{data: newer}, nil,
			older(inApp), record + "of which libs/app/refuse.go Refuse, which the map does not hold, names CodeNew",
		},
		{
			"of a package the map knows, and no test's code changed",
			map[string]string{app: appGo + names}, map[string]string{data: newer}, nil,
			inApp, "",
		},
		{
			"which the change adds",
			map[string]string{app: appGo + "\nfunc Landed() {}\n", web: calls("app", "app.Landed()")},
			map[string]string{app: appGo + "\nfunc Landed() {}\n" + names, data: newer}, nil,
			own, "",
		},
		{
			"which names it as the binary starts",
			map[string]string{app: appGo + "\nfunc init() { println(\"app.new\") }\n", web: calls("app", "app.Late()")}, map[string]string{data: newer}, nil,
			// Every binary that links libs/app starts otherwise since: the
			// record of each of its tests is older than its code.
			append([]string{"TestHelper"}, everyReader...), "of which the init function in libs/app/app.go, which the map does not hold, names \"app.new\"",
		},
		{
			"that calls a package no test linked, which stood",
			map[string]string{web: calls("more", "more.Second()")}, map[string]string{data: newer}, nil,
			older(own), record + "of which libs/more/more.go Second, which the map does not hold, names \"app.new\"",
		},
		{
			"that calls a package no test linked, beside another landed file",
			map[string]string{app: appGo + "\nfunc Landed() {}\n", web: calls("more", "more.Second()")}, map[string]string{data: newer}, nil,
			older(own), record + "of which libs/more/more.go Second, which the map does not hold, names \"app.new\"",
		},
		{
			"a test alone, of a package no test linked, which names the key",
			map[string]string{"libs/more/more_test.go": "package more\n\nfunc TestSecond(t *testing.T) {}\n", web: calls("app", "app.Late()")}, map[string]string{data: newer}, nil,
			own, "",
		},
		{
			"that calls a package no test linked, through another",
			map[string]string{web: calls("words", "words.First()")}, map[string]string{data: newer}, nil,
			older(own), record + "of which libs/more/more.go Second, which the map does not hold, names \"app.new\"",
		},
		{
			"that calls a package no test linked, one function of which the config lists",
			map[string]string{web: calls("more", "more.All()"), more: "package more\n\nfunc All() {}\n"}, map[string]string{data: newer}, []string{more + "#All"},
			older(own), record + "of which libs/more/more.go All, which the map does not hold, can read every key (the texts by key)",
		},
		{
			"that calls a function the config lists, and no key changed",
			map[string]string{web: calls("more", "more.All()")}, map[string]string{data: reordered}, []string{more + "#All"},
			older(own), record + "of which libs/more/more.go All, which the map does not hold, can read every key (the texts by key)",
		},
		{
			"beside one the map holds, which names the key since",
			map[string]string{app: edit(t, appGo, "return \"app.early\"", "return \"app.new\""), web: calls("app", "app.Early()")}, map[string]string{data: newer}, nil,
			append([]string{"TestEarly"}, own...), "",
		},
		{
			"beside code that stood in another file: what the map does not hold of it, and what runs as the binary starts",
			map[string]string{app: appGo + "\nfunc Landed() {}\n", web: calls("app", "app.Landed()")}, map[string]string{data: edit(t, withNew, "Too late.", "Later.")}, nil,
			slices.DeleteFunc(slices.Clone(everyReader), func(name string) bool { return name == "TestNamed" }), "",
		},
		{
			"beside a function the config lists, which the map holds",
			map[string]string{app: appGo + "\nfunc Landed() {}\n", web: calls("app", "app.Landed()")}, map[string]string{data: newer}, []string{app + "#Table"},
			append([]string{"TestTable"}, own...), "",
		},
		{
			"that calls a package no test linked, and a key came that it does not name",
			map[string]string{web: calls("words", "words.First()")}, map[string]string{data: edit(t, withNew, "\"app.new\": \"New.\"", "\"app.new\": \"New.\", \"app.other\": \"Other.\"")}, nil,
			older(own), record + "which it read and of which a key came or went",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			base, updated := maps.Clone(tree), maps.Clone(tree)
			maps.Copy(base, c.landed)
			maps.Copy(updated, c.landed)
			maps.Copy(updated, c.changed)
			m := keyedMap(nil)
			text := []string{mp + "libs/text", "embed", "testing"}
			m.SetLinked(map[string][]string{"libs/text": text, "libs/app": append([]string{mp + "libs/app"}, text...), "libs/web": append([]string{mp + "libs/web"}, text...)})
			in := landedKeyed(t, m, tree, base, updated)
			in.Config.KeyedEmbeds[0].Every = append(in.Config.KeyedEmbeds[0].Every, c.every...)
			got, reasons := everyReason(selectPlan(t, in))
			if want := slices.Sorted(slices.Values(c.want)); !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q", got, want)
			}
			if !strings.Contains(reasons["TestNamed"], c.wantReason) {
				t.Errorf("the reasons of TestNamed = %q, want one that holds %q", reasons["TestNamed"], c.wantReason)
			}
		})
	}
}

// A package without a function is one the map holds nothing of but that the
// test binaries link it: a registry's rows, each a variable whose initialiser
// calls. Every process that links the package runs them.
func TestAKeyNamedInAPackageOfWhichTheMapHoldsNoFunctionReachesTheBinariesThatLinkIt(t *testing.T) {
	t.Parallel()
	const data, decl = "libs/text/data/app.json", "libs/decl/decl.go"
	const withNew = "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\", \"app.new\": \"New.\"}\n"
	const row = "package decl\n\nimport \"example.com/repo/libs/reg\"\n\nvar _ = reg.Add(\"app.new\")\n"
	own := []string{"TestKeys", "TestRules"}
	// linked are the readers whose binary links libs/decl: TestHelper's does
	// too, but it executed no reader.
	linked := []string{"TestEarly", "TestKeys", "TestLate", "TestRules", "TestShown", "TestTable"}
	const starts = "links libs/decl, whose initialiser in " + decl + " names \"app.new\" when every process that links the package starts"
	cases := []struct {
		name string
		// old, base and updated are decl.go and the file of the texts, as
		// the map's commit has them, as the landings left them and as the
		// change does.
		old, base, updated [2]string
		want               []string
		wantReason         string // part of the reasons of TestEarly
	}{
		{"a value changed", [2]string{row, withNew}, [2]string{row, withNew}, [2]string{row, edit(t, withNew, "New.", "Newer.")}, linked, starts},
		{"the key went", [2]string{row, withNew}, [2]string{row, withNew}, [2]string{row, edit(t, withNew, ", \"app.new\": \"New.\"", "")}, linked, starts},
		{
			"the key went with what named it", [2]string{row, withNew}, [2]string{row, withNew},
			[2]string{edit(t, row, "app.new", "app.other"), edit(t, withNew, ", \"app.new\": \"New.\"", "")},
			linked, "links libs/decl, whose initialiser in " + decl + " at the map's commit names \"app.new\" when",
		},
		{
			"a variable that calls nothing", [2]string{"package decl\n\nvar Codes = []string{\"app.new\"}\n", withNew}, [2]string{"package decl\n\nvar Codes = []string{\"app.new\"}\n", withNew},
			[2]string{"package decl\n\nvar Codes = []string{\"app.new\"}\n", edit(t, withNew, "New.", "Newer.")}, own, "",
		},
		{
			"a landing added a function that names it", [2]string{"package decl\n\nconst Code = \"app.new\"\n", withNew},
			[2]string{"package decl\n\nconst Code = \"app.new\"\n\nfunc Text() string { return Code }\n", withNew},
			[2]string{"package decl\n\nconst Code = \"app.new\"\n\nfunc Text() string { return Code }\n", edit(t, withNew, "New.", "Newer.")},
			linked, "links libs/decl, whose " + decl + " Text, which the map does not hold, names Code, which holds \"app.new\"",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var trees [3]map[string]string
			for i, files := range [][2]string{c.old, c.base, c.updated} {
				trees[i] = keyedTree(appGo)
				trees[i]["libs/reg/reg.go"] = "package reg\n\nvar names []string\n\nfunc Add(name string) bool { names = append(names, name); return true }\n"
				trees[i][decl], trees[i][data] = files[0], files[1]
			}
			m := keyedMap(nil)
			text := []string{mp + "libs/text", "embed", "testing"}
			m.SetLinked(map[string][]string{"libs/text": text, "libs/app": append([]string{mp + "libs/app", mp + "libs/decl", mp + "libs/reg"}, text...), "libs/web": append([]string{mp + "libs/web"}, text...)})
			got, reasons := everyReason(selectPlan(t, landedKeyed(t, m, trees[0], trees[1], trees[2])))
			// The change of decl.go itself is another rule's.
			if trees[2][decl] != trees[1][decl] {
				got = slices.DeleteFunc(got, func(name string) bool { return name == "TestHelper" })
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if !strings.Contains(reasons["TestEarly"], c.wantReason) {
				t.Errorf("the reasons of TestEarly = %q, want one that holds %q", reasons["TestEarly"], c.wantReason)
			}
		})
	}
}

// A function that landed since the map runs a test whose record is older only
// where a process of the test may hold it: its test binary, or a program that
// its record shows it to have started, or the holder of its package.
func TestAKeyNamedByAFunctionThatLandedReachesOnlyTheTestsThatMayRunIt(t *testing.T) {
	t.Parallel()
	const data, web, webTest = "libs/text/data/app.json", "libs/web/web.go", "libs/web/web_test.go"
	const program, boot, more = "libs/app/cmd/main.go", "libs/boot/boot.go", "libs/more/more.go"
	const withNew = "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\", \"app.new\": \"New.\"}\n"
	const main, second = "package main\n\nfunc main() {}\n", "package more\n\nfunc Second() string { return \"app.new\" }\n"
	const load, other = "libs/text/text.go#Load", "libs/web/web.go#Other"
	tree := keyedTree(appGo)
	tree[data], tree[webTest] = withNew, "package web\n\nfunc TestNamed(t *testing.T) {}\n"
	tree[program], tree[more] = main, "package more\n"
	tree[boot] = "package boot\n\nimport \"os/exec\"\n\nfunc Boot() {}\n\nfunc Start() { exec.Command(\"app\").Run() }\n"
	// TestNamed's own code changed since: it calls a function that the map holds.
	late := edit(t, tree[web], "func Other() {}", "func Other() { app.Late() }")
	// calls is a file whose function calls Second, of a package that it did not import.
	calls := func(file, fn string) string {
		pkg, body, _ := strings.Cut(tree[file], "\n\n")
		return pkg + "\n\nimport \"example.com/repo/libs/more\"\n\n" + edit(t, body, fn+" {}", fn+" { more.Second() }")
	}
	booted := edit(t, tree[web], "import ", "import \"example.com/repo/libs/boot\"\nimport ", "func Other() {}", "func Other() { boot.Start() }")
	own, older := []string{"TestKeys", "TestRules"}, []string{"TestKeys", "TestNamed", "TestRules"}
	const reason = "the change touches " + data + ", of which libs/more/more.go Second, which the map does not hold, names \"app.new\""
	cases := []struct {
		name string
		// landed are the files of the change's base that differ from tree, that
		// of the map's commit.
		landed map[string]string
		// executed is what TestNamed did beside Load and Other, held what the
		// holder of its package did, and lost a package of which TestNamed
		// executed a function that is gone.
		executed, held []string
		lost           string
		want           []string
		// more is what the reason of TestNamed says further.
		more string
	}{
		{name: "in a program that no test started", landed: map[string]string{web: late, program: main + "\nfunc Refuse() string { return \"app.new\" }\n"}, want: own},
		{name: "in a package that only such a program links", landed: map[string]string{web: late, more: second, program: calls(program, "func main()")}, want: own},
		{name: "in a package that the test's file links since", landed: map[string]string{more: second, webTest: calls(webTest, "func TestNamed(t *testing.T)")}, want: older},
		{
			name:   "in a package that the code of the test links since",
			landed: map[string]string{more: second, web: edit(t, tree[web], "import ", "import \"example.com/repo/libs/more\"\nimport ", "func Other() {}", "func Other() { more.Second() }")}, want: older,
		},
		{
			name:   "in a package that code may link of which the tree has none",
			landed: map[string]string{more: second, web: edit(t, late, "import ", "import _ \"example.com/repo/libs/gen/calls\"\nimport ")}, want: older,
		},
		{
			name:   "in a package that a program links since, which the test started",
			landed: map[string]string{more: second, program: calls(program, "func main()")}, executed: []string{program + "#main"}, want: older,
		},
		{
			name:   "in a package that no program links that the test started",
			landed: map[string]string{web: late, more: second}, executed: []string{program + "#main"}, want: own,
		},
		{
			name:   "in a package that a program may link of which the record does not hold the main package",
			landed: map[string]string{web: late, more: second}, executed: []string{boot + "#Boot"}, want: older,
		},
		{
			name:   "in a package that a program may link beside the one whose main package the record holds",
			landed: map[string]string{web: late, more: second}, executed: []string{program + "#main", boot + "#Boot"}, want: older,
		},
		{
			name:   "in a package that a program links since, which the holder of the test's package started",
			landed: map[string]string{web: late, more: second, program: calls(program, "func main()")}, held: []string{program + "#main"}, want: older,
		},
		{
			name:   "in a package that a program may link of which the test executed a function that is gone",
			landed: map[string]string{web: late, more: second}, lost: "libs/boot", want: older,
		},
		{
			name:   "in a package that no program links that the test started, which may start another since",
			landed: map[string]string{more: second, web: booted, webTest: edit(t, tree[webTest], "{}", "{ Other() }")}, want: older,
			more: ", and its code can come to " + boot + " Start, which starts code of another binary (os/exec.Command)",
		},
		{
			name:   "in a package that no program links that the test started, in a binary whose other code starts one",
			landed: map[string]string{more: second, web: booted}, want: own,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			base, updated := maps.Clone(tree), maps.Clone(tree)
			maps.Copy(base, c.landed)
			maps.Copy(updated, c.landed)
			updated[data] = edit(t, withNew, "New.", "Newer.")
			m := keyedMap(map[string][]string{"TestNamed": append([]string{load, other}, c.executed...), "TestShown": {load, "libs/app/app.go#Late"}})
			for _, key := range c.held {
				m.Holders = append(m.Holders, testimpact.Holder{Version: testimpact.HolderVersion, Package: "libs/web", Executed: []int{len(m.Funcs)}})
				m.Funcs = append(m.Funcs, key)
			}
			for at, test := range m.Tests {
				if test.Name == "TestNamed" && c.lost != "" {
					m.Tests[at].Lost = []string{c.lost}
				}
			}
			text := []string{mp + "libs/text", "embed", "testing"}
			m.SetLinked(map[string][]string{"libs/text": text, "libs/app": append([]string{mp + "libs/app"}, text...), "libs/web": append([]string{mp + "libs/web", mp + "libs/app"}, text...)})
			in := landedKeyed(t, m, tree, base, updated)
			in.Config.Generated.Dirs = []string{"gen"}
			for _, level := range []testimpact.Levels{{}, {Stale: "came"}} {
				in.Levels = level
				got, reasons := everyReason(selectPlan(t, in))
				if !slices.Equal(got, c.want) {
					t.Errorf("at the levels %q: picked %q, want %q", level, got, c.want)
				}
				if slices.Contains(c.want, "TestNamed") && !strings.Contains(reasons["TestNamed"], reason+c.more) {
					t.Errorf("at the levels %q: the reasons of TestNamed = %q, want one that holds %q", level, reasons["TestNamed"], reason+c.more)
				}
			}
			if c.lost == "" {
				return
			}
			// One that a test executes only sometimes shows such a program at the
			// widest level of that rule alone.
			for at := range m.Tests {
				m.Tests[at].LostSometimes = m.Tests[at].Lost
			}
			for level, want := range map[string][]string{"": c.want, "function": own} {
				in.Levels = testimpact.Levels{Sometimes: level}
				if got, _ := everyReason(selectPlan(t, in)); !slices.Equal(got, want) {
					t.Errorf("at sometimes=%s: picked %q, want %q", level, got, want)
				}
			}
		})
	}
}

// A program that a test starts is code of a package that no test binary
// links: the map holds what the test executed of it.
func TestAKeyNamedInAProgramThatATestStartsReachesTheTest(t *testing.T) {
	t.Parallel()
	const load, program = "libs/text/text.go#Load", "libs/app/cmd/main.go"
	tree := keyedTree(edit(t, appGo, "return \"app.early\"", "return \"\""))
	tree[program] = "package main\n\nfunc main() { println(\"app.early\") }\n"
	m := keyedMap(map[string][]string{"TestEarly": {load, program + "#main"}, "TestHelper": {load}})
	text := []string{mp + "libs/text", "embed", "testing"}
	m.SetLinked(map[string][]string{"libs/text": text, "libs/app": append([]string{mp + "libs/app"}, text...), "libs/web": append([]string{mp + "libs/web"}, text...)})
	got, reasons := selectKeyed(t, keyedConfig(t), m, tree, lateAlone)
	if want := []string{"TestEarly", "TestKeys", "TestRules"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q", got, want)
	}
	if part := "executed " + program + " main, which names \"app.early\""; !strings.Contains(reasons["TestEarly"], part) {
		t.Errorf("the reason of TestEarly = %q, want one that holds %q", reasons["TestEarly"], part)
	}
}

// Which test asks for a key is read off the functions its record holds. A
// landing may have brought a test to a function that stood already, and a key
// that the change takes from the file may have come with a landing: the map
// knows of neither.
func TestAKeyThatCameOrWentReachesTheReadersWithAnOlderRecord(t *testing.T) {
	t.Parallel()
	const data, app, web = "libs/text/data/app.json", "libs/app/app.go", "libs/web/web.go"
	const older = "its record is older than the code it runs (executed libs/web/web.go Other, which changed, since the map's commit), and the change touches " + data + ", which it read and of which a key came or went: it may ask for that through a function its record does not hold"
	// The test files of libs/web name no key, and TestNamed executed Other,
	// which a landing has call Late. So did TestHelper, which read no key.
	m := keyedMap(map[string][]string{"TestHelper": {"libs/web/web.go#Other"}})
	tree := keyedTree(appGo)
	tree["libs/web/web_test.go"] = "package web\n\nfunc TestNamed(t *testing.T) {}\n"
	landed := map[string]string{web: edit(t, tree[web], "func Other() {}", "func Other() { app.Late() }")}
	const withNew = "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\", \"app.new\": \"New.\"}\n"
	own, late := []string{"TestKeys", "TestRules"}, []string{"TestKeys", "TestLate", "TestRules", "TestShown", "TestTable"}
	with := func(picks []string, more ...string) []string {
		return slices.Sorted(slices.Values(append(more, picks...)))
	}
	cases := []struct {
		name            string
		landed, changed map[string]string
		// want is what the plan picks at the widest level of stale, and at
		// the other where came is nil; reason is part of that of test.
		want, came   []string
		test, reason string
	}{
		{"the key went", landed, map[string]string{data: earlyAlone}, with(late, "TestNamed"), late, "TestNamed", older},
		{"another key came", landed, map[string]string{data: withNew}, with(own, "TestNamed"), own, "TestNamed", older},
		{"a value changed", landed, map[string]string{data: lateChanged}, late, nil, "", ""},
		{"the key went, and no test's code changed since", map[string]string{"libs/web/more.go": "package web\n\nfunc More() {}\n"}, map[string]string{data: earlyAlone}, late, nil, "", ""},
		{
			"a key went that a landing had brought with the code that asks for it",
			map[string]string{data: withNew, app: edit(t, appGo, "return \"app.early\"", "return \"app.new\"")}, map[string]string{data: tree[data]},
			with(own, "TestEarly"), nil, "TestEarly", "executed libs/app/app.go Early, which names \"app.new\"",
		},
		{
			"the file is as at the map's commit, and was no object at the base",
			map[string]string{data: "[]\n"}, map[string]string{data: tree[data]},
			everyReader, nil, "TestEarly", "(its keys cannot be followed: it is no JSON object at the change's base)",
		},
	}
	for _, c := range cases {
		base := maps.Clone(tree)
		maps.Copy(base, c.landed)
		updated := maps.Clone(base)
		maps.Copy(updated, c.changed)
		in := landedKeyed(t, m, tree, base, updated)
		for level, want := range map[string][]string{"": c.want, "came": c.came} {
			if want == nil {
				want = c.want
			}
			in.Levels = testimpact.Levels{Stale: level}
			got, reasons := everyReason(selectPlan(t, in))
			if !slices.Equal(got, want) {
				t.Errorf("%s, stale=%q: picked %q, want %q", c.name, level, got, want)
			}
			if level == "" && !strings.Contains(reasons[c.test], c.reason) {
				t.Errorf("%s: the reasons of %s = %q, want one that holds %q", c.name, c.test, reasons[c.test], c.reason)
			}
		}
	}
}

// A key that a landing changed after the map's commit, in a file that the change
// edits too, is the landing's: the change reaches the tests that may ask for its
// own keys, and the landing's key alone marks the records of those that may ask
// for that one older than the code they run.
func TestAKeyThatLandedInAFileOfTheChangeIsNoneOfTheChange(t *testing.T) {
	t.Parallel()
	const data, app, web = "libs/text/data/app.json", "libs/app/app.go", "libs/web/web.go"
	const older = "its record is older than the code it runs (executed libs/text/text.go Load, which can read files of libs/text, whose //go:embed patterns take " + data + ", which changed, and executed " + app + " Early, which names \"app.early\", since the map's commit)"
	// No test file of libs/web names a key, and names show how TestKeys comes to
	// Keys. No code names "app.free".
	tree := keyedTree(appGo)
	tree["libs/web/web_test.go"] = "package web\n\nfunc TestNamed(t *testing.T) {}\n"
	tree["libs/app/app_test.go"] = "package app\n\nimport \"example.com/repo/libs/text\"\n\nfunc TestLate(t *testing.T) { Late() }\n\nfunc TestKeys(t *testing.T) { text.Keys() }\n"
	texts := func(early, late, free, more string) map[string]string {
		return map[string]string{data: fmt.Sprintf("{\"app.early\": %q, \"app.late\": %q, \"app.free\": %q%s}\n", early, late, free, more)}
	}
	maps.Copy(tree, texts("early", "late", "free", ""))
	const newKey = ", \"app.new\": \"new\""
	landed := texts("landed", "late", "free", "")
	withCode := texts("early", "late", "free", newKey)
	withCode[app] = edit(t, appGo, "func Early()", "func Newer() string { return \"app.new\" }\n\nfunc Early()")
	withNewest := maps.Clone(landed)
	withNewest[web] = edit(t, tree[web], "func Other() {}", "func Other() {}\n\nfunc Newest() string { return \"app.late\" }")
	own := []string{"TestKeys", "TestRules"}
	with := func(more ...string) []string { return slices.Sorted(slices.Values(append(more, own...))) }
	late := with("TestLate", "TestShown", "TestTable")
	const asked = "executed " + app + " Early, which names \"app.early\""
	for _, c := range []struct {
		name            string
		landed, changed map[string]string
		// want is what the plan picks at each level of stale but the widest, and
		// wide what that one picks, where it is more.
		want, wide []string
		// reason is a part of TestEarly's, where it is picked.
		reason string
	}{
		{"a key landed with the code that names it, and the change adds another", withCode, texts("early", "late", "free", newKey+", \"app.own\": \"own\""), own, nil, ""},
		{"a value landed, and the change edits one that no code names", landed, texts("landed", "late", "own", ""), own, nil, ""},
		{
			// By the value that landed Early may take another way, to Late,
			// which its record does not hold and its binary does.
			"a value landed, and the change edits another", landed, texts("landed", "own", "free", ""), late, with("TestEarly", "TestLate", "TestShown", "TestTable"),
			older + ", and the change touches " + data + ", which it read and of which a key changed its value: its test binary may hold " + app + " Late, which names CodeLate",
		},
		{"the change edits the value that landed", landed, texts("own", "late", "free", ""), with("TestEarly"), nil, asked},
		{"the change takes the value back, and edits another", landed, texts("early", "late", "own", ""), with("TestEarly"), nil, asked},
		// The binary of libs/app cannot hold libs/web, whose code names the key
		// since: TestEarly runs for Late alone, as above.
		{"code that landed names the key of the change", withNewest, texts("landed", "own", "free", ""), with("TestLate", "TestNamed", "TestShown", "TestTable"), everyReader, older},
	} {
		base := maps.Clone(tree)
		maps.Copy(base, c.landed)
		updated := maps.Clone(base)
		maps.Copy(updated, c.changed)
		for _, level := range []string{"", "came"} {
			in := landedKeyed(t, keyedMap(nil), tree, base, updated)
			in.Levels = testimpact.Levels{Stale: level}
			got, reasons := everyReason(selectPlan(t, in))
			want := c.want
			if level == "" && c.wide != nil {
				want = c.wide
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s, stale=%q: picked %q, want %q (reasons %q)", c.name, level, got, want, reasons)
			}
			if slices.Contains(want, "TestEarly") && !strings.Contains(reasons["TestEarly"], c.reason) {
				t.Errorf("%s, stale=%q: the reasons of TestEarly = %q, want one that holds %q", c.name, level, reasons["TestEarly"], c.reason)
			}
		}
	}
}

// At the level sometimes=function the plan trusts the record for a function that a
// test executes in one run and not in another. A record that is older than its code
// does not tell: what landed may lead its test to that function in every run now, so
// the level leaves out none that a changed key may reach.
func TestTheLevelOfWhatRunsSometimesTrustsNoOlderRecordForAKey(t *testing.T) {
	t.Parallel()
	const data, app, load, late = "libs/text/data/app.json", "libs/app/app.go", "libs/text/text.go#Load", "libs/app/app.go#Late"
	tree := keyedTree(appGo)
	tree["libs/web/web_test.go"] = "package web\n\nfunc TestNamed(t *testing.T) {}\n"
	tree["libs/app/app_test.go"] = "package app\n\nimport \"example.com/repo/libs/text\"\n\nfunc TestLate(t *testing.T) { Late() }\n\nfunc TestKeys(t *testing.T) { text.Keys() }\n"
	texts := func(early, late string) map[string]string {
		return map[string]string{data: fmt.Sprintf("{\"app.early\": %q, \"app.late\": %q}\n", early, late)}
	}
	maps.Copy(tree, texts("early", "late"))
	gone := map[string]string{data: "{\"app.early\": \"early\"}\n"}
	for _, c := range []struct {
		name, sometimes string
		// changed is what the change does over landed, and fresh the same
		// where nothing landed.
		landed, changed, fresh map[string]string
		// funcs are what a test executed where it is not as in keyedMap, and
		// alone says that the map is of a module without the tests of libs/text.
		funcs map[string][]string
		alone bool
		// test is picked at both levels, and at the narrow one it is not where
		// nothing landed.
		test string
	}{
		{"a value landed, and the change edits another", late, texts("landed", "late"), texts("landed", "own"), texts("early", "own"), nil, false, "TestEarly"},
		{"code landed, and a key went", late, map[string]string{app: edit(t, appGo, "return \"app.early\"", "return string(Late())")}, gone, gone, nil, false, "TestEarly"},
		{
			"the reader runs sometimes, and a value landed", load, texts("landed", "late"), texts("landed", "own"), texts("early", "own"),
			map[string][]string{"TestHelper": {"libs/text/text.go#Helper", "libs/app/app.go#Early", late}}, true, "TestHelper",
		},
	} {
		m, tests := keyedMap(c.funcs), keyedTests()
		m.Sometimes = []int{slices.Index(m.Funcs, c.sometimes)}
		if c.alone {
			delete(tests, "libs/text")
		}
		for _, since := range []bool{true, false} {
			base, change := maps.Clone(tree), c.fresh
			if since {
				maps.Copy(base, c.landed)
				change = c.changed
			}
			updated := maps.Clone(base)
			maps.Copy(updated, change)
			for _, level := range []string{"", "function"} {
				in := landedKeyed(t, m, tree, base, updated)
				in.Tests, in.Levels = tests, testimpact.Levels{Sometimes: level}
				got, reasons := everyReason(selectPlan(t, in))
				if want := since || level == ""; slices.Contains(got, c.test) != want {
					t.Errorf("%s (landed: %t), sometimes=%q: picked %q, want %s among them: %t (reasons %q)", c.name, since, level, got, c.test, want, reasons)
				}
			}
		}
	}
}

// What a key that went was named by may lie in a file that is gone: with
// the change, or with a landing before it.
func TestAKeyThatWentIsReadInTheFilesThatAreGone(t *testing.T) {
	t.Parallel()
	const data, codes = "libs/text/data/app.json", "libs/app/codes.go"
	old := keyedTree(edit(t, appGo, "\t// CodeLate is late.\n\tCodeLate Code = prefix + \"late\"\n", ""))
	old[codes] = "package app\n\n// CodeLate is late.\nconst CodeLate Code = prefix + \"late\"\n"
	old["libs/web/web_test.go"] = "package web\n\nfunc TestNamed(t *testing.T) {}\n"
	old["libs/web/late_test.go"] = "package web\n\nvar late = \"app.late\"\n"
	// A landing took a file of the package away that is not Go.
	landed := maps.Clone(old)
	old["libs/app/codes.txt"] = "codes\n"
	without := maps.Clone(landed)
	without["libs/app/app.go"] = edit(t, old["libs/app/app.go"], "\"late\": CodeLate", "", "return CodeLate", "return \"\"")
	without["libs/web/web.go"] = "package web\n\nfunc Shown() string { return \"\" }\n\nfunc Other() {}\n"
	delete(without, codes)
	delete(without, "libs/web/late_test.go")
	gone := maps.Clone(without)
	gone[data] = earlyAlone
	want := []string{"TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"}
	for name, base := range map[string]map[string]string{"with the change": landed, "with a landing": without} {
		in := landedKeyed(t, keyedMap(nil), old, base, gone)
		in.Levels = testimpact.Levels{Stale: "came"}
		got, reasons := everyReason(selectPlan(t, in))
		if !slices.Equal(got, want) {
			t.Errorf("%s: picked %q, want %q", name, got, want)
		}
		for test, part := range map[string]string{
			"TestLate":  "executed libs/app/app.go Late, which at the map's commit names CodeLate, which holds \"app.late\"",
			"TestNamed": "a test file of its package, libs/web/late_test.go, at the map's commit names \"app.late\"",
		} {
			if !strings.Contains(reasons[test], part) {
				t.Errorf("%s: the reasons of %s = %q, want one that holds %q", name, test, reasons[test], part)
			}
		}
	}
}

func TestAKeyedFileOfAFunctionLiteralOfAVariableReachesItsTests(t *testing.T) {
	t.Parallel()
	m := keyedMap(map[string][]string{"TestHelper": {"libs/text/text.go#Load", "libs/app/app.go#(vars)"}})
	got, reasons := selectKeyed(t, keyedConfig(t), m, keyedTree(appGo+"\nvar late = func() Code { return CodeLate }\n"), lateChanged)
	want := []string{"TestHelper", "TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if part := "executed libs/app/app.go (vars), which names CodeLate"; !strings.Contains(reasons["TestHelper"], part) {
		t.Errorf("got reason %q, want it to hold %q", reasons["TestHelper"], part)
	}
}

// A keyed file that went keeps the rule of embedded files: every test that
// executed the package, for a pattern that names it builds no more.
func TestAKeyedFileThatWentReachesThePackage(t *testing.T) {
	t.Parallel()
	const web = "libs/text/data/web.json"
	with := keyedTree(appGo)
	with[web] = "{\"web.title\": \"Shop\"}\n"
	got, reasons := everyReason(planKeyed(t, keyedConfig(t), keyedMap(nil), keyedTests(), with, keyedTree(appGo)))
	if !slices.Equal(got, everyUser) {
		t.Errorf("picked %q, want every test that executed the package, %q", got, everyUser)
	}
	if reason := "executed the package libs/text, one of whose //go:embed patterns takes " + web + ", which changed"; reasons["TestHelper"] != reason {
		t.Errorf("the reason of TestHelper = %q, want %q", reasons["TestHelper"], reason)
	}
}

// everyUser are the tests that executed libs/text.
var everyUser = []string{"TestEarly", "TestHelper", "TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"}

// A keyed file that came is judged by its keys, each of which came with it, and
// by its name: a test that looked for it in vain asked for it by that.
func TestAKeyedFileThatCameReachesTheReadersThatMayAskForIt(t *testing.T) {
	t.Parallel()
	const file = "libs/text/data/web.json"
	const title = "{\"web.title\": \"Shop\"}\n"
	own := []string{"TestKeys", "TestRules"}
	with := func(more ...string) []string { return slices.Sorted(slices.Values(append(more, own...))) }
	// early is app.go with the text that Early returns.
	early := func(text string) map[string]string {
		return map[string]string{"libs/app/app.go": edit(t, appGo, "\"app.early\"", text)}
	}
	reader := "executed libs/text/text.go Load, which can read files of libs/text, whose //go:embed patterns take " + file + ", which changed, and "
	for _, c := range []struct {
		name string
		// tree are the files that differ from keyedTree(appGo) in both trees,
		// and came the file that came.
		tree   map[string]string
		came   string
		want   []string
		reason string // "<test>: <part of its reasons>"
	}{
		{"no code names a key of it", nil, title, own, "TestRules: " + reader + "is a test of libs/text, which holds the files to its rules"},
		{"a function that lists the files", nil, title, own, "TestKeys: executed libs/text/text.go Keys, which can read every key (the texts by key)"},
		{"it has no key", nil, "{}\n", own, ""},
		{"code names a key of it", nil, lateAlone, with("TestLate", "TestNamed", "TestShown", "TestTable"), "TestLate: " + reader + "executed libs/app/app.go Late, which names CodeLate, which holds \"app.late\""},
		{"code names its name", early("\"web.json\""), title, with("TestEarly"), "TestEarly: " + reader + "executed libs/app/app.go Early, which names \"web.json\""},
		{"its name without the extension", early("\"web\""), title, with("TestEarly"), "TestEarly: names \"web\""},
		{"its path", early("\"data/\" + \"web\" + \".json\""), title, with("TestEarly"), "TestEarly: names \"data/web.json\""},
		{"its name behind a slash", early("prefix + \"/web.json\""), title, with("TestEarly"), "TestEarly: names \"/web.json\""},
		{"its name, and it has no key", early("\"web\""), "{}\n", with("TestEarly"), "TestEarly: names \"web\""},
		{"its directory alone", early("\"data/\" + prefix"), title, own, ""},
		{"a text that holds its name and more", early("\"cobweb\""), title, own, ""},
		{
			"a test file names its name",
			map[string]string{"libs/web/web_test.go": "package web\n\nfunc TestNamed(t *testing.T) { want := \"web.json\"; _ = want }\n"}, title,
			with("TestNamed"), "TestNamed: a test file of its package, libs/web/web_test.go, names \"web.json\"",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tree := keyedTree(appGo)
			maps.Copy(tree, c.tree)
			updated := maps.Clone(tree)
			updated[file] = c.came
			got, reasons := everyReason(planKeyed(t, keyedConfig(t), keyedMap(nil), keyedTests(), tree, updated))
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if test, part, _ := strings.Cut(c.reason, ": "); !strings.Contains(reasons[test], part) {
				t.Errorf("the reasons of %s = %q, want one that holds %q", test, reasons[test], part)
			}
		})
	}
}

// Of a file whose name has words of its own, code may put the name together of
// some of them: "app." + language + ".json".
func TestAKeyedFileThatCameIsNamedByAWordOfItsName(t *testing.T) {
	t.Parallel()
	const file = "libs/text/data/app.fr-CH.json"
	for text, want := range map[string]bool{"fr": true, "CH": true, "fr-CH": true, "app.fr-CH.json": true, "app.": true, ".json": false, "data": false, "f": false, "": false} {
		tree := keyedTree(edit(t, appGo, "\"app.early\"", fmt.Sprintf("%q", text)))
		updated := maps.Clone(tree)
		updated[file] = "{\"app.new\": \"Neuf.\"}\n"
		got, reasons := everyReason(planKeyed(t, keyedConfig(t), keyedMap(nil), keyedTests(), tree, updated))
		if slices.Contains(got, "TestEarly") != want {
			t.Errorf("a function that names %q: picked %q, want TestEarly among them: %t (reasons %q)", text, got, want, reasons["TestEarly"])
		}
	}
}

// Where its keys do not say who sees it, a keyed file that came reaches every test
// that executed a reader, as a changed one does. One that no entry lists reaches
// every test that executed the package.
func TestAKeyedFileThatCameReachesEveryReaderWhereItsKeysDoNotTell(t *testing.T) {
	t.Parallel()
	const file = "libs/text/data/web.json"
	const title = "{\"web.title\": \"Shop\"}\n"
	const reader = "executed libs/text/text.go Load, which can read files of libs/text, whose //go:embed patterns take "
	for _, c := range []struct {
		name, file, text string
		edit             func(cfg *testimpact.Config, m *testimpact.Map)
		want             []string
		reason           string // of TestEarly
	}{
		{"it is no object", file, "[]\n", nil, everyReader, reader + file + ", which changed (its keys cannot be followed: it is no JSON object in the tree under test)"},
		{"it gives a key twice", file, "{\"a\": 1, \"a\": 2}\n", nil, everyReader, "(its keys cannot be followed: it gives the key \"a\" twice in the tree under test)"},
		{
			"it came with its directory", "libs/text/data/fr/app.json", title, nil, everyReader,
			reader + "libs/text/data/fr/app.json, which changed (its keys cannot be followed: it came with its directory, whose name a function may hand on)",
		},
		{
			"no test holds it to its rules", file, title,
			func(_ *testimpact.Config, m *testimpact.Map) {
				at := slices.IndexFunc(m.Tests, func(r testimpact.Test) bool { return r.Name == "TestRules" })
				m.Tests[at].Passed = false
			}, everyReader, "(its keys cannot be followed: no test of libs/text executed it when recorded",
		},
		{
			"the config does not list it", file, title,
			func(cfg *testimpact.Config, _ *testimpact.Map) { cfg.KeyedEmbeds = nil },
			everyUser, "executed the package libs/text, one of whose //go:embed patterns takes " + file + ", which changed",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg, m, tree := keyedConfig(t), keyedMap(nil), keyedTree(appGo)
			if c.edit != nil {
				c.edit(cfg, m)
			}
			updated := maps.Clone(tree)
			updated[c.file] = c.text
			got, reasons := everyReason(planKeyed(t, cfg, m, keyedTests(), tree, updated))
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if !strings.Contains(reasons["TestEarly"], c.reason) {
				t.Errorf("the reason of TestEarly = %q, want one that holds %q", reasons["TestEarly"], c.reason)
			}
		})
	}
}

// A directory that a landing emptied, and of which the map says that the package
// embedded a file, comes with the file as one that never was.
func TestAKeyedFileThatCameToAnEmptiedDirectoryReachesEveryReader(t *testing.T) {
	t.Parallel()
	const app, web = "libs/text/data/app.json", "libs/text/data/web/web.json"
	tree := keyedTree(appGo)
	m := keyedMap(nil)
	m.Packages["libs/text"] = testimpact.Package{Embeds: []string{app, "libs/text/data/web/old.json"}, Patterns: []string{"data"}}
	base, updated := maps.Clone(tree), maps.Clone(tree)
	tree["libs/text/data/web/old.json"] = "{\"old.title\": \"Shop\"}\n"
	updated[web] = "{\"web.title\": \"Shop\"}\n"
	got, reasons := everyReason(selectPlan(t, landedKeyed(t, m, tree, base, updated)))
	if !slices.Equal(got, everyReader) || !strings.Contains(reasons["TestEarly"], "it came with its directory") {
		t.Errorf("picked %q with %q, want %q", got, reasons["TestEarly"], everyReader)
	}
}

// A keyed file that a landing brought and that the change edits is judged by the
// keys that the change itself touches: its name and its other keys came with the
// landing, which makes the records of the tests that may ask for one of these older
// than their code.
func TestAKeyedFileThatLandedIsJudgedByTheKeysOfTheChange(t *testing.T) {
	t.Parallel()
	const file, app = "libs/text/data/web.json", "libs/app/app.go"
	const older = "its record is older than the code it runs (executed libs/text/text.go Load, which can read files of libs/text, whose //go:embed patterns take " + file + ", which changed, and executed " + app + " Early, which names \"web.json\", since the map's commit)"
	// Early names the file, no test file of libs/web a key, and names show how
	// TestKeys comes to Keys.
	tree := keyedTree(edit(t, appGo, "\"app.early\"", "\"web.json\""))
	tree["libs/web/web_test.go"] = "package web\n\nfunc TestNamed(t *testing.T) {}\n"
	tree["libs/app/app_test.go"] = "package app\n\nimport \"example.com/repo/libs/text\"\n\nfunc TestLate(t *testing.T) { Late() }\n\nfunc TestKeys(t *testing.T) { text.Keys() }\n"
	// The binary of each test linked all that the test executed: none started a program.
	m, linked := keyedMap(nil), []string{mp + "libs/app", mp + "libs/text", mp + "libs/web"}
	m.SetLinked(map[string][]string{"libs/app": linked, "libs/web": linked})
	own := []string{"TestKeys", "TestRules"}
	with := func(more ...string) []string { return slices.Sorted(slices.Values(append(more, own...))) }
	late := with("TestLate", "TestShown", "TestTable")
	const landed = "{\"web.title\": \"Shop\", \"app.late\": \"Late.\"}\n"
	for _, c := range []struct {
		name, changed string
		// want is what the plan picks at each level of stale but the widest, and
		// wide what that one picks, where it is more.
		want, wide []string
	}{
		{"a value that no code names", "{\"web.title\": \"Market\", \"app.late\": \"Late.\"}\n", own, nil},
		{"a key more that no code names", "{\"web.title\": \"Shop\", \"app.late\": \"Late.\", \"web.more\": \"More.\"}\n", own, nil},
		// Since the landing brought the file, Early may come to Late, which the
		// record of its test does not hold and its binary does.
		{"a value that code names", "{\"web.title\": \"Shop\", \"app.late\": \"Later.\"}\n", late, with("TestEarly", "TestLate", "TestShown", "TestTable")},
	} {
		base, updated := maps.Clone(tree), maps.Clone(tree)
		base[file], updated[file] = landed, c.changed
		for _, level := range []string{"", "came"} {
			in := landedKeyed(t, m, tree, base, updated)
			in.Levels = testimpact.Levels{Stale: level}
			want := c.want
			if level == "" && c.wide != nil {
				want = c.wide
			}
			got, reasons := everyReason(selectPlan(t, in))
			if !slices.Equal(got, want) {
				t.Errorf("%s, stale=%q: picked %q, want %q (reasons %q)", c.name, level, got, want, reasons)
			}
			if slices.Contains(want, "TestEarly") && !strings.Contains(reasons["TestEarly"], older) {
				t.Errorf("%s: the reasons of TestEarly = %q, want one that holds %q", c.name, reasons["TestEarly"], older)
			}
		}
	}
}

// The plan of one module says nothing of what the tests of another module's
// package executed: its map holds none of them. That a test of that package
// holds the file to its rules is then read from the package's source, by
// name.
func TestAKeyedFileOfAnotherModulesPackageIsJudgedByItsKeysWhereATestOfItNamesTheReader(t *testing.T) {
	t.Parallel()
	const load = "libs/text/text.go#Load"
	rec := func(name string, keys ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "apps/shop", Name: name, Passed: true, Millis: 100}, Funcs: append(keys, load)}
	}
	names := []string{"TestEarly", "TestLate"}
	text := keyedTree(appGo)["libs/text/text.go"]
	const other = "package text_test\n\nfunc TestRules(t *testing.T) {}\n"
	cases := []struct {
		name string
		// text is text.go, test the package's test file, "" for none, and
		// more another, which comes after it.
		text, test, more string
		narrow           bool
	}{
		{"a test that names the reader", text, "package text\n\nfunc TestRules(t *testing.T) { Load(\"app.json\") }\n", "", true},
		{"a test of the external test package that names it", text, "package text_test\n\nfunc TestRules(t *testing.T) { text.Load(\"app.json\") }\n", "", true},
		{"a test that names a helper that names it", text, "package text\n\nfunc all() { Load(\"app.json\") }\n\nfunc TestRules(t *testing.T) { all() }\n", "", true},
		{"a test that names a function of the package that names it", text + "\nfunc Check() { Load(\"app.json\") }\n", "package text_test\n\nfunc TestRules(t *testing.T) { text.Check() }\n", "", true},
		{"a test that calls a method that names it, on a value of another package's making", text + "\ntype Book struct{}\n\nfunc (Book) Check() { Load(\"app.json\") }\n", "package text_test\n\nfunc TestRules(t *testing.T) { shelf.First().Check() }\n", "", true},
		{"the second test of the file", text, "package text\n\nfunc TestHelper(t *testing.T) { Helper() }\n\nfunc TestRules(t *testing.T) { Load(\"app.json\") }\n", "", true},
		{"a test of the second file", text, "package text\n\nfunc TestHelper(t *testing.T) { Helper() }\n", "package text\n\nfunc TestRules(t *testing.T) { Load(\"app.json\") }\n", true},
		{"a test of the second file under the name of one of the first", text, other, "package text\n\nfunc TestRules(t *testing.T) { Load(\"app.json\") }\n", true},
		{"no test file", text, "", "", false},
		{"a test that names another function", text, "package text\n\nfunc TestHelper(t *testing.T) { Helper() }\n", "", false},
		{"a helper that names it, and no test that names the helper", text, "package text\n\nfunc all() { Load(\"app.json\") }\n\nfunc TestHelper(t *testing.T) { Helper() }\n", "", false},
		{"a method under the name of a test", text, other, "package text\n\ntype suite struct{}\n\nfunc (suite) TestRules() { Load(\"app.json\") }\n", false},
		{"a test of a build the gate leaves out", text, "//go:build integration\n\npackage text\n\nfunc TestRules(t *testing.T) { Load(\"app.json\") }\n", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := testimpact.Build("c0", "apps", unexecuted, []testimpact.Recorded{
				rec("TestEarly", "libs/app/app.go#Early"), rec("TestLate", "libs/app/app.go#Late"),
			}, map[string]testimpact.Package{
				"apps/shop": {Imports: []string{"libs/app", "libs/text"}},
				"libs/app":  {Imports: []string{"libs/text"}},
				"libs/text": {Embeds: []string{"libs/text/data/app.json"}, Patterns: []string{"data"}},
			})
			old := keyedTree(appGo)
			old["libs/text/text.go"], old["libs/text/text_test.go"], old["libs/text/xmore_test.go"] = c.text, c.test, c.more
			maps.DeleteFunc(old, func(_, body string) bool { return body == "" })
			updated := maps.Clone(old)
			updated["libs/text/data/app.json"] = lateChanged
			got, reasons := everyReason(planKeyed(t, keyedConfig(t), m, map[string][]string{"apps/shop": names}, old, updated))
			want := names
			if c.narrow {
				want = []string{"TestLate"}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("picked %q, want %q", got, want)
			}
			why := "(its keys cannot be followed: the map holds no test of libs/text, and no test in its test files names it, which would hold the file to its rules)"
			if !c.narrow && !strings.HasSuffix(reasons["TestEarly"], why) {
				t.Errorf("the reasons of TestEarly = %q, want them to end %q", reasons["TestEarly"], why)
			}
		})
	}
}

// A file that two packages embed is judged for each of them: the tests of
// either hold it to its own reader's rules.
func TestAKeyedFileThatTwoPackagesEmbedReachesTheTestsOfBoth(t *testing.T) {
	t.Parallel()
	const load, raw = "libs/text/text.go#Load", "libs/text/data/data.go#Raw"
	rec := func(pkg, name string, keys ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: 100}, Funcs: keys}
	}
	m := testimpact.Build("c0", "libs", unexecuted, []testimpact.Recorded{
		rec("libs/text", "TestRules", load),
		rec("libs/text/data", "TestRaw", raw),
		rec("libs/app", "TestEarly", load, raw, "libs/app/app.go#Early"),
		rec("libs/app", "TestLate", load, raw, "libs/app/app.go#Late"),
	}, map[string]testimpact.Package{
		"libs/app":       {Imports: []string{"libs/text", "libs/text/data"}},
		"libs/text":      {Embeds: []string{"libs/text/data/app.json"}, Patterns: []string{"data"}},
		"libs/text/data": {Embeds: []string{"libs/text/data/app.json"}, Patterns: []string{"*.json"}},
	})
	old := keyedTree(appGo)
	delete(old, "libs/web/web_test.go")
	old["libs/text/data/data.go"] = "package data\n\nimport \"embed\"\n\n//go:embed *.json\nvar all embed.FS\n\nfunc Raw() []byte { b, _ := all.ReadFile(\"app.json\"); return b }\n"
	old["libs/text/data/data_test.go"] = "package data\n\nfunc TestRaw(t *testing.T) { Raw() }\n"
	updated := maps.Clone(old)
	updated["libs/text/data/app.json"] = lateChanged
	tests := map[string][]string{"libs/app": {"TestEarly", "TestLate"}, "libs/text": {"TestRules"}, "libs/text/data": {"TestRaw"}}
	got, reasons := everyReason(planKeyed(t, keyedConfig(t), m, tests, old, updated))
	if want := []string{"TestLate", "TestRaw", "TestRules"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q", got, want)
	}
	for name, why := range map[string]string{"TestRaw": "is a test of libs/text/data, which holds", "TestRules": "is a test of libs/text, which holds"} {
		if !strings.Contains(reasons[name], why) {
			t.Errorf("the reasons of %s = %q, want one that holds %q", name, reasons[name], why)
		}
	}
}

// A reader that no test of the package executed reaches every test that
// executed it, beside another whose keys can be followed.
func TestAReaderNoTestOfThePackageExecutedReachesEveryTestThatExecutedIt(t *testing.T) {
	t.Parallel()
	const raw = "libs/text/text.go#Raw"
	m := keyedMap(map[string][]string{"TestHelper": {raw}})
	tree := keyedTree(appGo)
	tree["libs/text/text.go"] += "\nfunc Raw() []byte { b, _ := files.ReadFile(\"data/app.json\"); return b }\n"
	got, reasons := selectKeyed(t, keyedConfig(t), m, tree, lateChanged)
	want := []string{"TestHelper", "TestKeys", "TestLate", "TestNamed", "TestRules", "TestShown", "TestTable"}
	if !slices.Equal(got, want) {
		t.Fatalf("picked %q, want %q", got, want)
	}
	if why := "executed libs/text/text.go Raw, which can read files of libs/text, whose //go:embed patterns take libs/text/data/app.json, which changed (its keys cannot be followed: no test of libs/text executed it when recorded, which would hold the file to its rules)"; reasons["TestHelper"] != why {
		t.Errorf("the reason of TestHelper = %q, want %q", reasons["TestHelper"], why)
	}
}
