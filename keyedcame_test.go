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

// The cases of this file are a key that a change adds to a keyed file, and tests
// whose record is older than the code they run. libs/text embeds data/app.json,
// which Load reads; Keys and the method Names of Table see every key of it.
//
//	TestRules  (libs/text) executed Load
//	TestAll    (libs/app)  executed Load, Keys and Table.Names, and names both
//	TestShow   (libs/web)  executed Load and Show
//	TestPlain  (libs/web)  executed Load and Show
//	TestWords  (libs/ad)   executed Load and Words
//
// A landing changed Show, so the records of the tests of libs/web are older than
// their code. The code of libs/web imports libs/app, and that of libs/ad libs/text
// alone.

const (
	cameData = "libs/text/data/app.json"
	cameText = "example.com/repo/libs/text"
	// cameShow is web.go as the landing leaves it.
	cameShow = "package web\n\nimport \"example.com/repo/libs/app\"\n\nfunc Show() string { return app.Label() + \".\" }\n"
	// cameKept and cameNew are the file at the change's base, and with a key more.
	cameKept = "{\"kept\": \"Kept.\", \"more\": \"More.\"}\n"
	cameNew  = "{\"kept\": \"Kept.\", \"more\": \"More.\", \"new\": \"New.\"}\n"
)

// cameTree is the tree of the map's commit.
func cameTree() map[string]string {
	return map[string]string{
		"libs/text/text.go": "package text\n\nimport \"embed\"\n\n//go:embed data\nvar files embed.FS\n\ntype Table struct{}\n\n" +
			"func Load() Table { files.ReadFile(\"data/app.json\"); return Table{} }\n\nfunc (Table) Names() []string { return nil }\n\nfunc Keys() []string { return nil }\n",
		"libs/text/text_test.go": "package text\n\nfunc TestRules(t *testing.T) { Load() }\n",
		cameData:                 cameKept,
		"libs/app/app.go":        "package app\n\nimport \"" + cameText + "\"\n\nfunc Label() string { text.Load(); return \"label\" }\n",
		"libs/app/app_test.go":   "package app\n\nimport \"" + cameText + "\"\n\nfunc TestAll(t *testing.T) { text.Keys(); text.Load().Names() }\n",
		"libs/ad/ad.go":          "package ad\n\nimport \"" + cameText + "\"\n\nfunc Words() { text.Load() }\n",
		"libs/ad/ad_test.go":     "package ad\n\nfunc TestWords(t *testing.T) { Words() }\n",
		"libs/web/web.go":        strings.Replace(cameShow, " + \".\"", "", 1),
		"libs/web/web_test.go":   "package web\n\nfunc TestShow(t *testing.T) { Show() }\n\nfunc TestPlain(t *testing.T) { Show() }\n",
	}
}

// cameMap is the map of cameTree, in which the tests of libs/web executed show. It
// holds the functions more too, which no test executed, and packages.
func cameMap(show string, more []string, packages map[string]testimpact.Package) *testimpact.Map {
	rec := func(pkg, name string, keys ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: 100}, Funcs: keys}
	}
	const load = "libs/text/text.go#Load"
	all := map[string]testimpact.Package{
		"libs/ad":   {Imports: []string{"libs/text"}},
		"libs/app":  {Imports: []string{"libs/text"}},
		"libs/web":  {Imports: []string{"libs/app"}},
		"libs/text": {Embeds: []string{cameData}, Patterns: []string{"data"}},
	}
	maps.Copy(all, packages)
	return testimpact.Build("c0", "libs", append([]string{"libs/app/app.go#Label"}, more...), []testimpact.Recorded{
		rec("libs/text", "TestRules", load), rec("libs/ad", "TestWords", load, "libs/ad/ad.go#Words"), rec("libs/app", "TestAll", load, "libs/text/text.go#Keys", "libs/text/text.go#Table.Names"),
		rec("libs/web", "TestShow", load, show), rec("libs/web", "TestPlain", load, show),
	}, all)
}

// cameCase is a change that adds a key to the file, unless it says otherwise.
type cameCase struct {
	name string
	// stood are files of the map's commit beside those of cameTree, landed what
	// the landing makes of files beside web.go, and changed what the change makes
	// of files beside the keyed one. A file without a text is not there.
	stood, landed, changed map[string]string
	// held are functions that the map holds beside those of cameMap, and packages
	// what it says of more packages.
	held     []string
	packages map[string]testimpact.Package
	// every are the functions that the config lists beside Keys and Table.Names.
	every []string
	// want are the tests of libs/web that the plan picks, and reason a part of
	// the first one's.
	want   []string
	reason string
}

// input is what a plan of the case is made of.
func (c cameCase) input(t *testing.T) testimpact.Input {
	t.Helper()
	old := cameTree()
	maps.Copy(old, c.stood)
	maps.DeleteFunc(old, func(_, text string) bool { return text == "" })
	base := maps.Clone(old)
	base["libs/web/web.go"] = cameShow
	maps.Copy(base, c.landed)
	updated := maps.Clone(base)
	updated[cameData] = cameNew
	maps.Copy(updated, c.changed)
	for _, tree := range []map[string]string{base, updated} {
		maps.DeleteFunc(tree, func(_, text string) bool { return text == "" })
	}
	cfg := fixtureConfig(t)
	cfg.KeyedEmbeds = []testimpact.KeyedEmbed{{Paths: []string{"libs/text/data/"}, Every: append([]string{"libs/text/text.go#Keys", "libs/text/text.go#Table.Names"}, c.every...), Why: "the texts by key"}}
	return testimpact.Input{
		Config: cfg, Map: cameMap("libs/web/web.go#Show", c.held, c.packages),
		Tests:   map[string][]string{"libs/ad": {"TestWords"}, "libs/app": {"TestAll"}, "libs/text": {"TestRules"}, "libs/web": {"TestPlain", "TestShow"}},
		Source:  baseSource{source{old: old, updated: updated}, base},
		Changes: differing(base, updated, old), Since: differing(old, base, old),
	}
}

// check plans the case, and wants of libs/web the tests of c.want alone.
func (c cameCase) check(t *testing.T, in testimpact.Input) {
	t.Helper()
	plan := selectPlan(t, in)
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	got, reasons := everyReason(plan)
	want := slices.Sorted(slices.Values(append([]string{"TestAll", "TestRules"}, c.want...)))
	if !slices.Equal(got, want) {
		t.Fatalf("picked %q, want %q; the reasons: %q", got, want, reasons)
	}
	if len(c.want) > 0 && !strings.Contains(reasons[c.want[0]], c.reason) {
		t.Errorf("the reasons of %s = %q, want one that holds %q", c.want[0], reasons[c.want[0]], c.reason)
	}
	for _, name := range c.want {
		if strings.Count(reasons[name], cameRead) > 1 {
			t.Errorf("the reasons of %s = %q, want one alone for the key", name, reasons[name])
		}
	}
}

func runCame(t *testing.T, cases []cameCase) {
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.check(t, c.input(t))
		})
	}
}

// both are the tests of libs/web, whose records are older than their code.
var both = []string{"TestPlain", "TestShow"}

const (
	cameRead  = "since the map's commit), and the change touches " + cameData + ", which it read and of which a key came or went: "
	cameEvery = ", which can read every key (the texts by key)"
	// cameBlind starts the reason where the code that may see the key is not told.
	cameBlind = cameRead + "it may ask for that through a function its record does not hold"
)

// inApp is a file of libs/app, which imports libs/text, with the code given.
func inApp(code string) string {
	return "package app\n\nimport \"" + cameText + "\"\n\n" + code + "\n"
}

// What the change does to the file, and what is known of its base.
func TestOnlyAKeyThatCameLeavesTheOlderRecordsAlone(t *testing.T) {
	t.Parallel()
	runCame(t, []cameCase{
		{name: "a key came"},
		{name: "a key came, and one that a landing brought stays", landed: map[string]string{cameData: strings.Replace(cameNew, "new", "other", 1)}, changed: map[string]string{cameData: strings.Replace(cameNew, "{", "{\"other\": \"New.\", ", 1)}},
		{name: "a key came, and another has a new value", changed: map[string]string{cameData: strings.Replace(cameNew, "Kept.", "Newer.", 1)}},
		{
			name:  "a key came, and another has a new value, which code of the binary names",
			stood: map[string]string{"libs/app/code.go": "package app\n\nfunc Has() string { return \"kept\" }\n"}, held: []string{"libs/app/code.go#Has"}, changed: map[string]string{cameData: strings.Replace(cameNew, "Kept.", "Newer.", 1)},
			want: both, reason: cameRead + "its test binary may hold libs/app/code.go Has, which names \"kept\"",
		},
		{name: "a key came, and another went", changed: map[string]string{cameData: "{\"kept\": \"Kept.\", \"new\": \"New.\"}\n"}, want: both, reason: cameBlind},
	})
	t.Run("the source does not read the base", func(t *testing.T) {
		t.Parallel()
		c := cameCase{want: both, reason: cameBlind}
		in := c.input(t)
		in.Source = in.Source.(baseSource).source
		c.check(t, in)
	})
}

// Every form in which the code of a test binary comes to a function that sees
// every key, and what only looks like one.
func TestAKeyThatCameReachesTheBinariesWithCodeThatSeesEveryKey(t *testing.T) {
	t.Parallel()
	const list = "libs/app/list.go"
	// uses is the reason for a declaration of list.go that uses the function.
	uses := func(decl, fn string) string {
		return cameRead + "its test binary may hold " + list + " " + decl + ", which uses libs/text/text.go " + fn + cameEvery
	}
	// config is a struct with a field that has the name of the method.
	const config = "type config struct{ Names []string }\n\n"
	// words adds to files a package that sees every key by its function all.
	const all = "libs/word-list/all.go#All"
	words := func(files map[string]string) map[string]string {
		files["libs/word-list/all.go"] = "package words\n\nfunc All() []string { return nil }\n"
		files["libs/word-list/gen.go"] = "//go:build ignore\n\npackage main\n\nfunc main() {}\n"
		return files
	}
	runCame(t, []cameCase{
		{name: "a function of the package", stood: map[string]string{list: inApp("func List() int { return len(text.Keys()) }")}, held: []string{list + "#List"}, want: both, reason: uses("List", "Keys")},
		{name: "a function that a landing brought", landed: map[string]string{list: inApp("func List() int { return len(text.Keys()) }")}, want: both, reason: uses("List", "Keys")},
		{name: "a function of another build", stood: map[string]string{"libs/app/list_windows.go": inApp("func List() int { return len(text.Keys()) }")}, want: both, reason: "its test binary may hold libs/app/list_windows.go List"},
		{name: "a variable that holds the function", stood: map[string]string{list: inApp("var list = text.Keys")}, want: both, reason: uses("list", "Keys")},
		{name: "a function literal of a variable", stood: map[string]string{list: inApp("var one, list = 1, func() int { return len(text.Keys()) }")}, want: both, reason: uses("one", "Keys")},
		{name: "an import with a name", stood: map[string]string{list: strings.Replace(inApp("func List() int { return len(words.Keys()) }"), "import ", "import words ", 1)}, want: both, reason: uses("List", "Keys")},
		{name: "a dot import", stood: map[string]string{list: strings.Replace(inApp("func List() int { return len(Keys()) }"), "import ", "import . ", 1)}, want: both, reason: uses("List", "Keys")},
		{name: "a function of the embedding package", stood: map[string]string{"libs/text/size.go": "package text\n\nfunc Size() int { return len(Keys()) }\n"}, want: both, reason: "its test binary may hold libs/text/size.go Size, which uses libs/text/text.go Keys"},
		{name: "a function of a package with another name than its directory, beside a program that no build holds", stood: words(map[string]string{
			list: strings.Replace(inApp("func List() int { return len(words.All()) }"), cameText, "example.com/repo/libs/word-list", 1),
		}), every: []string{all}, held: []string{all}, want: both, reason: "its test binary may hold " + list + " List, which uses libs/word-list/all.go All" + cameEvery},
		{name: "a function of such a package, in the package itself", stood: words(map[string]string{
			"libs/word-list/size.go": "package words\n\nfunc Size() int { return len(All()) }\n",
			list:                     "package app\n\nimport _ \"example.com/repo/libs/word-list\"\n",
		}), every: []string{all}, held: []string{all}, want: both, reason: "its test binary may hold libs/word-list/size.go Size, which uses libs/word-list/all.go All" + cameEvery},
		{name: "a function in what a method is called on", stood: map[string]string{list: inApp("type table []string\n\nfunc (t table) size() int { return len(t) }\n\nfunc List() int { return table(text.Keys()).size() }")}, want: both, reason: uses("List", "Keys")},
		{name: "a method", stood: map[string]string{list: inApp("func List() []string { return text.Load().Names() }")}, want: both, reason: uses("List", "Table.Names")},
		{name: "a method as a value of a variable that has the name of an import", stood: map[string]string{list: inApp("func List() func() []string { text := text.Load(); return text.Names }")}, want: both, reason: uses("List", "Table.Names")},
		{name: "a method of a variable of the package", stood: map[string]string{list: inApp("var all = text.Load()\n\nfunc List() []string { return all.Names() }")}, want: both, reason: uses("List", "Table.Names")},
		{name: "a method through an interface", stood: map[string]string{list: "package app\n\ntype namer interface{ Names() []string }\n\nfunc List(all namer) int { return len(all.Names()) }\n"}, want: both, reason: uses("List", "Table.Names")},
		{name: "a method in the value of a field", stood: map[string]string{list: inApp(config + "func List() config { return config{Names: text.Load().Names()} }")}, want: both, reason: uses("List", "Table.Names")},
		{name: "a method in a key of a map", stood: map[string]string{list: inApp("func List() map[string]int { return map[string]int{text.Load().Names()[0]: 1} }")}, want: both, reason: uses("List", "Table.Names")},
		{name: "a function that the config lists, by another", stood: map[string]string{
			"libs/text/text.go":    edit(t, cameTree()["libs/text/text.go"], "func Keys() []string { return nil }", "func Keys() []string { return Load().Names() }"),
			"libs/app/app_test.go": "package app\n\nimport \"" + cameText + "\"\n\nfunc TestAll(t *testing.T) { text.Keys() }\n",
		}},
		{name: "a method that is not exported", stood: map[string]string{
			"libs/text/text.go": cameTree()["libs/text/text.go"] + "\nfunc (Table) all() []string { return nil }\n\nfunc (all Table) Size() int { return len(all.all()) }\n",
		}, every: []string{"libs/text/text.go#Table.all"}, held: []string{"libs/text/text.go#Table.all"}, want: both, reason: "its test binary may hold libs/text/text.go Table.Size, which uses libs/text/text.go Table.all" + cameEvery},
		{name: "a method that is not exported, by the name of another package's", stood: map[string]string{
			"libs/text/text.go": cameTree()["libs/text/text.go"] + "\nfunc (Table) all() []string { return nil }\n",
			list:                "package app\n\ntype list []string\n\nfunc (l list) all() int { return len(l) }\n\nfunc List() int { return list{}.all() }\n",
		}, every: []string{"libs/text/text.go#Table.all"}, held: []string{"libs/text/text.go#Table.all"}},
		{name: "a field that a literal sets", stood: map[string]string{list: inApp(config + "func List() config { return config{Names: nil} }")}},
		{name: "a function of another package", stood: map[string]string{list: "package app\n\nimport \"example.com/other/words\"\n\nfunc List() []string { return words.Names() }\n"}},
		{name: "a function of the same name", stood: map[string]string{list: "package app\n\nfunc Keys() []string { return nil }\n\nfunc List() []string { return Keys() }\n"}},
		{name: "a test file of another package alone"},

		{name: "a field of a parameter", stood: map[string]string{list: inApp(config + "func List(all *config) []string { return all.Names }")}},
		{name: "a field of the receiver", stood: map[string]string{list: inApp(config + "func (all config) List() []string { return all.Names }")}},
		{name: "a field of a variable", stood: map[string]string{list: inApp(config + "func List() []string { var all config; return all.Names }")}, want: both, reason: uses("List", "Table.Names")},
		{name: "a parameter that a block of the body hides", stood: map[string]string{list: inApp(config + "func List(all config) []string { if all := text.Load(); true { return all.Names() }; return nil }")}, want: both, reason: uses("List", "Table.Names")},
		{name: "a parameter of a type parameter's type", stood: map[string]string{list: inApp(config + "func List[config interface{ Names() []string }](all config) []string { return all.Names() }")}, want: both, reason: uses("List", "Table.Names")},
		{name: "a parameter of a type parameter of the receiver", stood: map[string]string{list: inApp(config + "type tree[config interface{ Names() []string }] struct{}\n\nfunc (tree[config]) List(all config) []string { return all.Names() }")}, want: both, reason: uses("tree.List", "Table.Names")},
		{name: "a parameter whose type holds the table", stood: map[string]string{list: inApp("type config struct {\n\ttext.Table\n\ttitle string\n}\n\nfunc List(all config) []string { return all.Names() }")}, want: both, reason: uses("List", "Table.Names")},
		{name: "a parameter whose type is no struct type", stood: map[string]string{list: inApp("type config = text.Table\n\nfunc List(all config) []string { return all.Names() }")}, want: both, reason: uses("List", "Table.Names")},
		{name: "a parameter whose type holds the table in another build", stood: map[string]string{
			list: "package app\n\nfunc List(all config) { _ = all.Names }\n", "libs/app/config_linux.go": "package app\n\n" + config,
			"libs/app/config_windows.go": inApp("type config struct{ text.Table }"),
		}, want: both, reason: uses("List", "Table.Names")},
		{name: "a parameter of another package's type", stood: map[string]string{list: inApp("func List(all text.Table) []string { return all.Names() }")}, want: both, reason: uses("List", "Table.Names")},
	})
}

// The packages that a test binary may hold.
func TestAKeyThatCameAsksEveryPackageThatTheBinaryMayHold(t *testing.T) {
	t.Parallel()
	const list, gen = "libs/list/list.go", "libs/gen"
	const lists = "package list\n\nimport \"" + cameText + "\"\n\nfunc List() int { return len(text.Keys()) }\n"
	const holds = cameRead + "its test binary may hold "
	lacks := func(pkg string) string {
		return "code of " + pkg + " that the tree under test does not hold, and that may use libs/text/text.go Keys" + cameEvery
	}
	importing := func(pkg string) string { return "package app\n\nimport _ \"example.com/repo/" + pkg + "\"\n" }
	runCame(t, []cameCase{
		{name: "one that no code of the binary imports", stood: map[string]string{list: lists}},
		{name: "one imported through another", stood: map[string]string{list: lists, "libs/app/more.go": importing("libs/list")}, want: both, reason: holds + list + " List"},
		{name: "one that a landing had it import", stood: map[string]string{list: lists}, landed: map[string]string{"libs/app/more.go": importing("libs/list")}, want: both, reason: holds + list + " List"},
		{name: "one that a test file of the package imports", stood: map[string]string{list: lists, "libs/web/more_test.go": strings.Replace(importing("libs/list"), "app", "web_test", 1)}, want: both, reason: holds + list + " List"},
		{name: "one that a test file of another package imports", stood: map[string]string{list: lists, "libs/app/more_test.go": importing("libs/list")}},
		{name: "a file of one that does not parse", stood: map[string]string{list: "package list\n\nfunc {\n", "libs/app/more_windows.go": importing("libs/list")}, want: both, reason: holds + list + ", which does not parse"},

		// Code generated before the tests are built is in no tree.
		{name: "a generated one that the map does not know", landed: map[string]string{"libs/app/more.go": importing(gen)}, want: both, reason: holds + lacks(gen)},
		{name: "a generated one that linked the package of the function", stood: map[string]string{"libs/app/more.go": importing(gen)}, packages: map[string]testimpact.Package{gen: {Imports: []string{"libs/mid"}}, "libs/mid": {Imports: []string{"libs/text"}}}, want: both, reason: holds + lacks(gen)},
		{name: "a generated one that linked nothing", stood: map[string]string{"libs/app/more.go": importing(gen)}, packages: map[string]testimpact.Package{gen: {}}},
		{name: "one with a generated file beside the others", held: []string{"libs/app/made.go#Made"}, want: both, reason: holds + lacks("libs/app")},
		{name: "one that lost a file to a landing", stood: map[string]string{"libs/app/more.go": "package app\n\nfunc More() {}\n"}, landed: map[string]string{"libs/app/more.go": ""}, held: []string{"libs/app/more.go#More"}},
		{name: "one that a generated one imported", stood: map[string]string{list: lists, "libs/app/more.go": importing(gen), "libs/mid/mid.go": strings.Replace(importing("libs/list"), "app", "mid", 1)}, packages: map[string]testimpact.Package{gen: {Imports: []string{"libs/mid"}}, "libs/mid": {}}, want: both, reason: holds + list + " List"},
	})
	t.Run("one that the binary linked when it was recorded", func(t *testing.T) {
		t.Parallel()
		// A file that is generated beside the others imports it.
		c := cameCase{stood: map[string]string{list: lists}, want: both, reason: holds + list + " List"}
		in := c.input(t)
		in.Map.SetLinked(map[string][]string{"libs/web": {"example.com/repo/libs/web", "example.com/repo/libs/app", cameText, "example.com/repo/libs/list"}})
		c.check(t, in)
	})
	t.Run("its own external test package, which the map lists beside the packages", func(t *testing.T) {
		t.Parallel()
		c := cameCase{stood: map[string]string{"libs/web/out_test.go": "package web_test\n\nimport \"example.com/repo/libs/web\"\n\nvar show = web.Show\n"}}
		in := c.input(t)
		in.Map.SetLinked(map[string][]string{"libs/web": {"example.com/repo/libs/web", "example.com/repo/libs/web_test", "example.com/repo/libs/app", cameText}})
		c.check(t, in)
	})
	// The directory of the tests holds no other Go file.
	const tests = "libs/web/web_test.go"
	alone := cameCase{stood: map[string]string{"libs/web/web.go": ""}, landed: map[string]string{"libs/web/web.go": "", tests: "package web\n\nimport \"example.com/repo/libs/app\"\n\nfunc TestShow(t *testing.T) { app.Label(); app.Label() }\n\nfunc TestPlain(t *testing.T) { app.Label(); app.Label() }\n"}}
	t.Run("a directory that holds test files alone", func(t *testing.T) {
		t.Parallel()
		in := alone.input(t)
		in.Map = cameMap("libs/app/app.go#Label", nil, nil)
		alone.check(t, in)
	})
	t.Run("a directory of whose code the tree holds the test files alone", func(t *testing.T) {
		t.Parallel()
		c := alone
		c.want, c.reason = both, holds+lacks("libs/web")
		c.check(t, c.input(t))
	})
	t.Run("a directory of generated code that holds a file", func(t *testing.T) {
		t.Parallel()
		c := cameCase{
			stood:    map[string]string{gen + "/doc.go": "package gen\n", "libs/app/more.go": importing(gen)},
			packages: map[string]testimpact.Package{gen: {Imports: []string{"libs/text"}}},
			want:     both, reason: holds + lacks(gen),
		}
		in := c.input(t)
		in.Config.Generated.Dirs = []string{"gen"}
		c.check(t, in)
	})
}

// A test runs the code of the programs that it starts too: of one that it started
// when it was recorded the record shows the main package, and what one holds that it
// starts since then nothing says.
func TestAKeyThatCameAsksThePrograms(t *testing.T) {
	t.Parallel()
	const program, list, web = "libs/cmd/main.go", "libs/list/list.go", "libs/web/web_test.go"
	const main = "package main\n\nimport \"example.com/repo/libs/list\"\n\nfunc main() { list.List() }\n"
	const process = cameRead + "its test binary or the program libs/cmd may hold "
	// starts is web.go as the landing leaves it, with a function Run that starts a
	// program by what it calls of the package imported, and with the code given.
	starts := func(imported, calls, code string) string {
		return strings.Replace(cameShow, "import ", "import "+imported+"\n\nimport ", 1) + "\nfunc Run() { " + calls + " }\n" + code
	}
	const command, calls, runs = `"os/exec"`, `exec.Command("list").Run()`, "its code can come to libs/web/web.go Run, which starts code of another binary "
	const comes = "package web\n\nfunc TestShow(t *testing.T) { Show(); Run() }\n\nfunc TestPlain(t *testing.T) { Show() }\n"
	show := []string{"TestShow"}
	type programCase struct {
		cameCase
		// ran is what TestShow executed beside Load and Show.
		ran []string
	}
	cases := []programCase{
		{cameCase{name: "one whose code names the key", stood: map[string]string{program: main, list: "package list\n\nfunc List() string { return \"new\" }\n"}, held: []string{program + "#main", list + "#List"}, want: show, reason: process + list + " List, which names \"new\""}, []string{program + "#main"}},
		{cameCase{name: "one whose code sees every key", stood: map[string]string{program: main, list: "package list\n\nimport \"" + cameText + "\"\n\nfunc List() int { return len(text.Keys()) }\n"}, held: []string{program + "#main", list + "#List"}, want: show, reason: process + list + " List, which uses libs/text/text.go Keys" + cameEvery}, []string{program + "#main"}},
		{cameCase{name: "one whose code does neither", stood: map[string]string{program: main, list: "package list\n\nfunc List() {}\n"}, held: []string{program + "#main", list + "#List"}}, []string{program + "#main"}},
		{cameCase{name: "one that no test started", stood: map[string]string{program: main, list: "package list\n\nfunc List() string { return \"new\" }\n"}, held: []string{program + "#main", list + "#List"}}, nil},
		{cameCase{name: "one of which the record does not hold the main package", stood: map[string]string{list: "package list\n\nfunc List() {}\n"}, held: []string{list + "#List"}, want: show, reason: cameRead + "a program that it started when it was recorded may hold any code"}, []string{list + "#List"}},
		// TestShow asked for every key when it was recorded, by a name that its own
		// binary does not hold: the names tell who else may.
		{cameCase{name: "one that saw every key", stood: map[string]string{program: strings.Replace(main, "libs/list", "libs/text", 1) + "\nfunc list() { text.Keys() }\n"}, held: []string{program + "#main", program + "#list"}, want: show, reason: "executed libs/text/text.go Keys" + cameEvery}, []string{program + "#main", program + "#list", "libs/text/text.go#Keys"}},

		{cameCase{name: "one that no test comes to start", landed: map[string]string{"libs/web/web.go": starts(command, calls, "\nfunc Again() { Run() }\n")}}, nil},
		{cameCase{name: "one that the binary may start before each test", landed: map[string]string{"libs/web/web.go": starts(command, calls, "\nfunc init() { Run() }\n")}, want: both, reason: cameRead + "every run of its binary starts with libs/web/web.go Run, which starts code of another binary (os/exec.Command)"}, nil},
	}
	for _, way := range [][3]string{
		{command, calls, "os/exec.Command"}, {`run "os/exec"`, `run.CommandContext(nil, "list").Run()`, "os/exec.CommandContext"}, {`"os"`, `os.StartProcess("list", nil, nil)`, "os.StartProcess"},
		{`"syscall"`, `syscall.Exec("list", nil, nil)`, "syscall.Exec"}, {`sys "syscall"`, `sys.ForkExec("list", nil, nil)`, "syscall.ForkExec"}, {`"plugin"`, `plugin.Open("list")`, "plugin.Open"},
		{`"net/http/cgi"`, `(&cgi.Handler{Path: "list"}).ServeHTTP(nil, nil)`, "net/http/cgi.Handler"},
		{"`os/exec`", `exec.Command("list").Start()`, "os/exec.Command"}, {"sys `syscall`", `sys.Exec("list", nil, nil)`, "syscall.Exec"}, {"`plugin`", `plugin.Open("other")`, "plugin.Open"},
	} {
		cases = append(cases, programCase{cameCase{name: "one that it may start since a landing by " + way[1], landed: map[string]string{"libs/web/web.go": starts(way[0], way[1], ""), web: comes}, want: show, reason: cameRead + runs + "(" + way[2] + ")"}, nil})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := c.input(t)
			at := slices.IndexFunc(in.Map.Tests, func(t testimpact.Test) bool { return t.Name == "TestShow" })
			for _, key := range c.ran {
				in.Map.Tests[at].Executed = append(in.Map.Tests[at].Executed, slices.Index(in.Map.Funcs, key))
			}
			slices.Sort(in.Map.Tests[at].Executed)
			c.check(t, in)
		})
	}
}

// Code may name a key before the file has it, and the change may have older code name
// it.
func TestAKeyThatCameReachesTheBinariesWhoseCodeNamesIt(t *testing.T) {
	t.Parallel()
	const code, more = "libs/app/code.go", "libs/more/more.go"
	const names = "package app\n\nfunc Has() string { return \"new\" }\n"
	const reason = cameRead + "its test binary may hold " + code + " Has, which names \"new\""
	held := []string{code + "#Has"}
	before := map[string]string{code: strings.Replace(names, "new", "kept", 1)}
	runCame(t, []cameCase{
		{name: "a function that stood", stood: map[string]string{code: names}, held: held, want: both, reason: reason},
		{name: "a function that stood, by a key that another file of the set has", stood: map[string]string{code: names, "libs/text/data/web.json": "{\"new\": \"New.\"}\n"}, held: held, want: both, reason: reason},
		{name: "an init function that stood", stood: map[string]string{code: "package app\n\nfunc init() { println(\"new\") }\n"}, want: both, reason: "links libs/app, whose init function in " + code + " names \"new\""},
		{
			name:  "an init function of a package that the binary links since a landing",
			stood: map[string]string{more: "package more\n\nfunc init() { println(\"new\") }\n", "libs/ad/more.go": "package ad\n\nimport _ \"example.com/repo/libs/more\"\n"}, packages: map[string]testimpact.Package{"libs/ad": {Imports: []string{"libs/more", "libs/text"}}},
			landed: map[string]string{"libs/app/more.go": "package app\n\nimport _ \"example.com/repo/libs/more\"\n"},
			want:   append([]string{"TestWords"}, both...), reason: "links libs/more, whose init function in " + more + " names \"new\"",
		},
		{name: "a function that the change wrote", changed: map[string]string{code: names}, want: both, reason: reason},
		{name: "a function that the change has name it", stood: before, held: held, changed: map[string]string{code: names}, want: both, reason: reason},
		{name: "a function that a landing had name it", stood: before, held: held, landed: map[string]string{code: names}, want: both, reason: reason},
		{name: "a function that the change moved to the package", stood: map[string]string{more: strings.Replace(names, "app", "more", 1)}, changed: map[string]string{more: "", code: names}, want: both, reason: reason},
		{name: "a function of a package that the binary does not hold", stood: map[string]string{more: strings.Replace(names, "app", "more", 1)}, held: []string{more + "#Has"}},
	})
}

// Of a package's own test files, what a test comes to by name counts.
func TestAKeyThatCameReachesTheTestsWhoseTestFilesSeeEveryKey(t *testing.T) {
	t.Parallel()
	const test = "libs/web/web_test.go"
	const imports = "package web\n\nimport \"" + cameText + "\"\n\n"
	const plain = "\nfunc TestPlain(t *testing.T) { Show() }\n"
	const all = "uses libs/text/text.go Keys, and "
	// files is web_test.go with the code given, whose TestShow calls count.
	files := func(code string) map[string]string {
		return map[string]string{test: imports + code + "\n\nfunc TestShow(t *testing.T) { Show(); count() }\n" + plain}
	}
	show := []string{"TestShow"}
	runCame(t, []cameCase{
		{name: "the test itself", landed: map[string]string{test: imports + "func TestShow(t *testing.T) { text.Keys() }\n" + plain}, want: show, reason: cameRead + "it references libs/text/text.go Keys" + cameEvery},
		{name: "the test itself, and another by a helper", landed: map[string]string{test: imports + "func count() int { return len(text.Keys()) }\n\nfunc TestShow(t *testing.T) { count() }\n\nfunc TestPlain(t *testing.T) { text.Keys() }\n"}, want: both, reason: cameRead + "it references libs/text/text.go Keys" + cameEvery},
		{name: "a helper", landed: files("func count() int { return len(text.Keys()) }"), want: show, reason: cameRead + "it references count, which references libs/text/text.go Keys" + cameEvery},
		{name: "a method of a type of the test files", landed: files("type table struct{}\n\nfunc (table) size() int { return len(text.Load().Names()) }\n\nfunc count() int { return table{}.size() }"), want: show, reason: cameRead + "it references count, which references table.size, which references libs/text/text.go Table.Names" + cameEvery},
		{
			name: "a parameter of a type that the external test package imports with a dot",
			stood: map[string]string{
				"libs/web/config.go": "package web\n\ntype Config struct{ Names []string }\n", "libs/list/list.go": "package list\n\nimport \"" + cameText + "\"\n\ntype Config = text.Table\n",
				"libs/web/out_test.go": "package web_test\n\nimport . \"example.com/repo/libs/list\"\n\nfunc count(all Config) int { return len(all.Names()) }\n",
			},
			landed: files("func more() {}"), want: show, reason: cameRead + "it references count, which references libs/text/text.go Table.Names" + cameEvery,
		},
		{name: "a helper that no test calls", landed: files("func size() int { return len(text.Keys()) }\n\nfunc count() {}")},
		{name: "a helper that no test calls, beside one with a field of the name", landed: files("type config struct{ Names []string }\n\nfunc size() int { return len(text.Load().Names()) }\n\nfunc list(all config) int { return len(all.Names) }\n\nfunc count() int { return list(config{}) }")},
		{name: "a variable that the binary fills as it starts", landed: files("var size = len(text.Keys())\n\nfunc count() int { return size }"), want: both, reason: cameRead + "a test file of its package " + all + "size of " + test + " " + all + "runs as every test's process starts" + cameEvery},
		{name: "a method of a type of the package", landed: files("func (Page) size() int { return len(text.Keys()) }\n\nfunc count() {}"), stood: map[string]string{"libs/web/page.go": "package web\n\ntype Page struct{}\n"}, want: both, reason: cameRead + "a test file of its package " + all + "Page.size of " + test + " " + all + "is a method of Page"},
		{name: "a test that another may start in a child process", landed: files("const flag = \"-test.run=Show\"\n\nfunc count() int { return len(text.Keys()) }"), want: both, reason: cameRead + "a test file of its package " + all + test + " holds the flag test.run"},
		{name: "such a test, where the test files of another package alone see every key", landed: files("const flag = \"-test.run=Show\"\n\nfunc count() {}")},
	})
}

// Names are trusted where the tree and the recordings bear them out.
func TestAKeyThatCameReachesEveryOlderRecordWhereNamesDoNotShowWhoSeesEveryKey(t *testing.T) {
	t.Parallel()
	const text, all = "libs/text/text.go", "libs/app/app_test.go"
	const lists = "package list\n\nfunc List() []string { return nil }\n"
	t.Run("a test with an older record came to a method, and no name shows how", func(t *testing.T) {
		t.Parallel()
		c := cameCase{want: both, reason: cameBlind + ", for no name shows how libs/web TestShow came to " + text + " Table.Names" + cameEvery}
		in := c.input(t)
		at := slices.IndexFunc(in.Map.Tests, func(t testimpact.Test) bool { return t.Name == "TestShow" })
		in.Map.Tests[at].Executed = slices.Sorted(slices.Values(append([]int{slices.Index(in.Map.Funcs, text+"#Table.Names")}, in.Map.Tests[at].Executed...)))
		c.check(t, in)
	})
	t.Run("a test that came to a method has another name now", func(t *testing.T) {
		t.Parallel()
		// Which code it ran under the old one, no name shows.
		c := cameCase{landed: map[string]string{all: strings.Replace(cameTree()[all], "TestAll", "TestEvery", 1)}}
		in := c.input(t)
		in.Tests["libs/app"] = []string{"TestEvery"}
		if got, reasons := everyReason(selectPlan(t, in)); !slices.Equal(got, []string{"TestEvery", "TestRules"}) {
			t.Errorf("picked %q, want the new test and TestRules; the reasons: %q", got, reasons)
		}
	})
	const list = "libs/list/list.go"
	const unnamed = cameBlind + ", for no code of the tree under test can name " + list + " "
	const how = cameBlind + ", for no name shows how libs/app TestAll came to " + text + " Table.Names" + cameEvery
	// template is app_test.go whose TestAll comes to Table.Names without its name,
	// and whose binary holds libs/list, which names it in one way or another.
	const template = "package app\n\nimport (\n\t_ \"example.com/repo/libs/list\"\n\t\"" + cameText + "\"\n)\n\nfunc TestAll(t *testing.T) { text.Keys(); template.Execute(text.Load()) }\n"
	inList := func(code string) string { return strings.Replace(inApp(code), "app", "list", 1) }
	runCame(t, []cameCase{
		{name: "a test came to a method, and no name shows how", stood: map[string]string{all: template, list: lists}, want: both, reason: how},
		{name: "a test came to a method, and executed nothing that names it", stood: map[string]string{all: template, list: inList("func List() []string { return text.Load().Names() }")}, held: []string{list + "#List"}, want: both, reason: how},
		{name: "a test came to a method, and a landing brought what names it", stood: map[string]string{all: template, list: lists}, landed: map[string]string{list: inList("func List() []string { return text.Load().Names() }")}, want: both, reason: how},
		{name: "a test came to a method that names itself", stood: map[string]string{text: strings.Replace(cameTree()[text], "func (Table) Names() []string { return nil }", "func (all Table) Names() []string { return all.Names() }", 1), all: template, list: lists}, want: both, reason: how},
		{name: "a test came to a method as its binary started", stood: map[string]string{all: template, list: inList("var list = text.Load().Names()")}},
		{name: "the tree has no such function any more", stood: map[string]string{list: lists}, held: []string{list + "#List"}, landed: map[string]string{list: strings.Replace(lists, "List", "All", 1)}, every: []string{list + "#List"}, want: both, reason: unnamed + "List" + cameEvery},
		{name: "the tree has not its file any more", stood: map[string]string{list: lists}, held: []string{list + "#List"}, landed: map[string]string{list: "", "libs/list/all.go": lists}, every: []string{list + "#List"}, want: both, reason: unnamed + "List" + cameEvery},
		{name: "the function runs as the binary starts", stood: map[string]string{list: "package list\n\nfunc init() {}\n"}, held: []string{list + "#init"}, every: []string{list + "#init"}, want: both, reason: unnamed + "init" + cameEvery},
		{name: "the function is a literal of a variable", stood: map[string]string{list: "package list\n\nvar List = func() []string { return nil }\n"}, held: []string{list + "#(vars)"}, every: []string{list + "#(vars)"}, want: both, reason: unnamed + "(vars)" + cameEvery},
		{name: "the function is of a package that the map does not know", stood: map[string]string{list: lists}, every: []string{list + "#List"}},
	})
}
