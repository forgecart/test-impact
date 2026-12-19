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

// selectKeyed selects over m for the change of libs/text/data/app.json to
// updated.
func selectKeyed(t *testing.T, cfg *testimpact.Config, m *testimpact.Map, tree map[string]string, updated string) ([]string, map[string]string) {
	t.Helper()
	after := maps.Clone(tree)
	after["libs/text/data/app.json"] = updated
	plan := selectPlan(t, testimpact.Input{
		Config: cfg,
		Map:    m,
		Tests: map[string][]string{
			"libs/app":  {"TestEarly", "TestHelper", "TestKeys", "TestLate", "TestShown", "TestTable"},
			"libs/text": {"TestRules"},
			"libs/web":  {"TestNamed"},
		},
		Source:  source{old: tree, updated: after},
		Changes: []testimpact.Change{{Path: "libs/text/data/app.json", Status: 'M'}},
	})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	got, reasons := picked(plan)
	slices.Sort(got)
	return got, reasons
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

func TestAKeyedFileReachesEveryReaderWhereItsKeysCannotBeFollowed(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, updated, problem string
	}{
		{"a key came", "{\"app.early\": \"Too early.\", \"app.late\": \"Too late.\", \"app.new\": \"New.\"}\n", "a key came or went"},
		{"a key went", "{\"app.late\": \"Far too late.\"}\n", "a key came or went"},
		{"no JSON object", "[\"app.late\"]\n", "it is no JSON object in the tree under test"},
		{"a broken file", "{\"app.early\": \"Too early.\", \"app.late\": \n", "it is no JSON object in the tree under test"},
		{"a key twice", "{\"app.early\": \"Too early.\", \"app.late\": \"Late.\", \"app.late\": \"Later.\"}\n", "it gives the key \"app.late\" twice in the tree under test"},
		{"a second value", "{\"app.early\": \"Too early.\", \"app.late\": \"Far too late.\"} {}\n", "it holds more than one JSON value in the tree under test"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons := selectKeyed(t, keyedConfig(t), keyedMap(nil), keyedTree(appGo), c.updated)
			if !slices.Equal(got, everyReader) {
				t.Fatalf("got %v, want %v", got, everyReader)
			}
			if !strings.Contains(reasons["TestEarly"], "(its keys cannot be followed: "+c.problem) {
				t.Errorf("got reason %q, want it to say %q", reasons["TestEarly"], c.problem)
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
