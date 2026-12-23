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
	files := maps.Clone(old)
	maps.Copy(files, updated)
	var changes []testimpact.Change
	for _, file := range slices.Sorted(maps.Keys(files)) {
		was, had := old[file]
		is, has := updated[file]
		switch {
		case !had:
			changes = append(changes, testimpact.Change{Path: file, Status: 'A'})
		case !has:
			changes = append(changes, testimpact.Change{Path: file, Status: 'D'})
		case was != is:
			changes = append(changes, testimpact.Change{Path: file, Status: 'M'})
		}
	}
	plan := selectPlan(t, testimpact.Input{Config: cfg, Map: m, Tests: tests, Source: source{old: old, updated: updated}, Changes: changes})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	return plan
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
		{"only the space in it changed", strings.ReplaceAll(declared, ": ", ":"), []string{"TestRules"}},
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

func TestAKeyedFileWhoseValuesAreTheSameReachesTheTestsOfItsPackage(t *testing.T) {
	t.Parallel()
	got, _ := selectKeyed(t, keyedConfig(t), keyedMap(nil), keyedTree(appGo), "{\"app.early\":\"Too early.\",\"app.late\":\"Too late.\"}")
	if want := []string{"TestRules"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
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
// updated, where a landing made base of old, the tree of the map's commit;
// each tree has every file of the one before it.
func landedKeyed(t *testing.T, m *testimpact.Map, old, base, updated map[string]string) testimpact.Input {
	t.Helper()
	in := testimpact.Input{Config: keyedConfig(t), Map: m, Tests: keyedTests(), Source: baseSource{source{old: old, updated: updated}, base}}
	for _, file := range slices.Sorted(maps.Keys(updated)) {
		status := byte('M')
		if _, had := old[file]; !had {
			status = 'A'
		}
		if updated[file] != base[file] {
			in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: status})
		}
		if base[file] != old[file] {
			in.Since = append(in.Since, testimpact.Change{Path: file, Status: status})
		}
	}
	return in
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
	calls := edit(t, tree[app], "import _ ", "import \"example.com/repo/libs/refusal\"\nimport _ ", "return \"app.early\"", "return refusal.Text()")
	blank := edit(t, tree[app], "import _ ", "import _ \"example.com/repo/libs/refusal\"\nimport _ ")
	landed := map[string]string{refusal: names, app: calls, data: withNew}
	newer := edit(t, withNew, "New.", "Newer.")
	own := []string{"TestKeys", "TestRules"}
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
			map[string]string{refusal: strings.ReplaceAll(names, "app.new", "app.other"), app: calls, data: withNew}, map[string]string{data: newer},
			own, "",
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

// A keyed file that came or went as a whole keeps the rule of embedded
// files: every test that executed the package. It brings or takes its name
// too, which a function that lists the files hands on and no key says.
func TestAKeyedFileThatCameOrWentReachesThePackage(t *testing.T) {
	t.Parallel()
	const web = "libs/text/data/web.json"
	with := keyedTree(appGo)
	with[web] = "{\"web.title\": \"Shop\"}\n"
	want := append([]string{"TestHelper"}, everyReader...)
	slices.Sort(want)
	for name, trees := range map[string][2]map[string]string{"came": {keyedTree(appGo), with}, "went": {with, keyedTree(appGo)}} {
		got, reasons := everyReason(planKeyed(t, keyedConfig(t), keyedMap(nil), keyedTests(), trees[0], trees[1]))
		if !slices.Equal(got, want) {
			t.Errorf("a file %s: picked %q, want every test that executed the package, %q", name, got, want)
		}
		if reason := "executed the package libs/text, one of whose //go:embed patterns takes " + web + ", which changed"; reasons["TestHelper"] != reason {
			t.Errorf("a file %s: the reason of TestHelper = %q, want %q", name, reasons["TestHelper"], reason)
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
	cases := []struct {
		name string
		// text is text.go, and test the package's test file, "" for none.
		text, test string
		narrow     bool
	}{
		{"a test that names the reader", text, "package text\n\nfunc TestRules(t *testing.T) { Load(\"app.json\") }\n", true},
		{"a test of the external test package that names it", text, "package text_test\n\nfunc TestRules(t *testing.T) { text.Load(\"app.json\") }\n", true},
		{"a test that names a helper that names it", text, "package text\n\nfunc all() { Load(\"app.json\") }\n\nfunc TestRules(t *testing.T) { all() }\n", true},
		{"a test that names a function of the package that names it", text + "\nfunc Check() { Load(\"app.json\") }\n", "package text_test\n\nfunc TestRules(t *testing.T) { text.Check() }\n", true},
		{"no test file", text, "", false},
		{"a test that names another function", text, "package text\n\nfunc TestHelper(t *testing.T) { Helper() }\n", false},
		{"a helper that names it, and no test that names the helper", text, "package text\n\nfunc all() { Load(\"app.json\") }\n\nfunc TestHelper(t *testing.T) { Helper() }\n", false},
		{"a test of a build the gate leaves out", text, "//go:build integration\n\npackage text\n\nfunc TestRules(t *testing.T) { Load(\"app.json\") }\n", false},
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
			old["libs/text/text.go"], old["libs/text/text_test.go"] = c.text, c.test
			if c.test == "" {
				delete(old, "libs/text/text_test.go")
			}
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
