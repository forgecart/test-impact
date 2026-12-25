// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"cmp"
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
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
// embeds, a helper of e2e/b's test file, a test function of e2e/c's, a key of an
// embedded file, which libs/w names and, since the landing, libs/b, and libs/n,
// a package that came with a landing. For the last two alone the plan asks what
// the landings reach (stale). It also gives a list of nx.json, which runs every
// test for any other change, one more input.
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
	put("nx.json", workspaceText, workspaceText, edit(t, workspaceText, `tools/check.sh"]`, `tools/check.sh", "{workspaceRoot}/libs/u0"]`))
	in.Config.FullRun = append(in.Config.FullRun, testimpact.Rule{Pattern: "nx.json", Why: "how every task runs"})
	for _, file := range []string{
		"libs/a/a.go", "libs/b/b.go", "libs/c/c.go", "libs/c/c.txt",
		"e2e/b/b_test.go", "e2e/c/c_test.go", "libs/text/data/app.json", "nx.json",
	} {
		in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: 'M'})
	}
	base["libs/n/n.go"], updated["libs/n/n.go"] = "package n\n\nfunc N() int { return 1 }\n", "package n\n\nfunc N() int { return 2 }\n"
	came := testimpact.Change{Path: "libs/n/n.go", Status: 'A'}
	in.Changes, in.Since = append(in.Changes, came), append(in.Since, came)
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
	if first["new libs/u7/u.go"] == 0 || first["old nx.json"] == 0 {
		t.Fatal("a selection does not read the users of a changed name, or what nx.json said")
	}
	levels, err := testimpact.ParseLevels("sometimes=function")
	if err != nil {
		t.Fatalf("levels: %v", err)
	}
	since := testimpact.SinceRead(one)
	if since == nil || first["old libs/l7/l.go"] == 0 {
		t.Fatal("a selection does not read what landed since the map's commit for a change of a package that came since")
	}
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

// askCase is a change behind a landing that changed libs/p's F, which TestOld
// executed: TestOld's record is older than its code.
type askCase struct {
	name string
	// landed are other files as the landing left them, and change the files of
	// the change as the tree under test has them, "" for one that is gone.
	landed, change map[string]string
	// edit changes the map.
	edit func(m *testimpact.Map)
	// asks is part of the reason for which TestOld runs, and asksAtCame the
	// same at the level stale=came: "" where nothing asks which records are
	// old, and what landed is not read.
	asks, asksAtCame string
}

// input is the change of c over the map's commit, which holds TestOld and
// TestRules; TestGone went from the tree.
func (c askCase) input(t *testing.T) testimpact.Input {
	t.Helper()
	const landed = "libs/p/p.go"
	cfg := exampleConfig(t)
	cfg.KeyedEmbeds = keyedConfig(t).KeyedEmbeds
	embeds := func(pkg, test string) string {
		return fmt.Sprintf("package %s\n\nimport (\n\t_ \"embed\"\n\n\t\"example.com/repo/libs/p\"\n)\n\n//go:embed data.txt\nvar data string\n\nfunc %s(t *testing.T) { _ = data; p.F(nil) }\n\nfunc jobs(q interface{ Jobs() int }) int { return q.Jobs() }\n", pkg, test)
	}
	old := map[string]string{
		landed:                "package p\n\nfunc F(any) int { return 1 }\n",
		"libs/q/q.go":         "package q\n\nfunc G() int { return 1 }\n",
		"libs/queue/fast.go":  fastWith,
		"libs/stood/stood.go": "package stood\n",
		"db/roles.sql":        "CREATE ROLE app_runtime;\n",
		"e2e/project.json":    projectText,
		"nx.json":             workspaceText,
		"e2e/a/a_test.go":     embeds("a", "TestOld"),
		"e2e/a/data.txt":      "one\n",
		"e2e/b/b_test.go":     embeds("b", "TestNew"),
		"e2e/b/data.txt":      "one\n",
	}
	for file, body := range keyedTree(appGo) {
		if strings.HasPrefix(file, "libs/text/") {
			old[file] = body
		}
	}
	m := testimpact.Build("c0", "e2e", []string{"libs/text/text.go#Keys"}, []testimpact.Recorded{
		passedTest("e2e/a", "TestOld", 10, []string{landed + "#F", "libs/text/text.go#Load"}),
		passedTest("e2e/b", "TestGone", 10, []string{landed + "#F"}),
	}, map[string]testimpact.Package{
		"e2e/a": {Imports: []string{"libs/p", "libs/text"}, Patterns: []string{"data.txt"}}, "e2e/b": {Imports: []string{"libs/p"}, Patterns: []string{"data.txt"}},
		"libs/p": {Imports: []string{"libs/queue"}}, "libs/q": {}, "libs/queue": {},
		"libs/text": {Embeds: []string{"libs/text/data/app.json"}, Patterns: []string{"data"}},
	})
	if c.edit != nil {
		c.edit(m)
	}
	base := maps.Clone(old)
	base[landed] = "package p\n\nfunc F(q interface{ Jobs() int }) int { return q.Jobs() }\n"
	maps.Copy(base, c.landed)
	updated := maps.Clone(base)
	in := testimpact.Input{Config: cfg, Map: m, Tests: map[string][]string{"e2e/a": {"TestOld"}, "e2e/b": {"TestNew"}}, Since: []testimpact.Change{{Path: landed, Status: 'M'}}}
	status := func(file, body string) byte {
		_, stood := old[file]
		switch {
		case body == "":
			return 'D'
		case !stood:
			return 'A'
		}
		return 'M'
	}
	for _, file := range slices.Sorted(maps.Keys(c.landed)) {
		if file != landed {
			in.Since = append(in.Since, testimpact.Change{Path: file, Status: status(file, base[file])})
		}
	}
	for _, file := range slices.Sorted(maps.Keys(c.change)) {
		in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: status(file, c.change[file])})
		if updated[file] = c.change[file]; updated[file] == "" {
			delete(updated, file)
		}
	}
	in.Source = baseSource{source: source{old: old, updated: updated}, base: base}
	return in
}

// What the files since the map's commit reach is read only where a rule asks
// for it, for it costs a plan behind many landings more than all the rest of
// it. Each such rule asks, and nothing else does: neither a rule that takes no
// test the map and the tree both have.
func TestWhatLandedIsReadOnlyForAChangeThatAsksForIt(t *testing.T) {
	t.Parallel()
	const (
		older  = "its record is older than the code it runs (executed libs/p/p.go F, which changed, since the map's commit), and the change touches "
		opened = ", which reaches a test by what its record says it opened"
		used   = ", which reaches a test by what its record says it used of its database"
		data   = "libs/text/data/app.json"
	)
	back := strings.Replace(older, "touches ", "takes back what landed in ", 1)
	gives := func(n int) map[string]string {
		return map[string]string{"libs/q/q.go": fmt.Sprintf("package q\n\nfunc G() int { return %d }\n", n)}
	}
	// gave is the file that landed in every case, as the map's commit has it.
	gave := map[string]string{"libs/p/p.go": "package p\n\nfunc F(any) int { return 1 }\n"}
	fresh := map[string]string{"libs/n/n.go": "package n\n\nfunc N() int { return 1 }\n"}
	names := map[string]string{"libs/n/n.go": "package n\n\nfunc N() string { return \"app.late\" }\n"}
	opens := map[string]string{"libs/p/p.go": "package p\n\nimport \"database/sql\"\n\nfunc F(q interface{ Jobs() int }) int { _, _ = sql.Open(\"pgx\", \"\"); return q.Jobs() }\n"}
	reads := func(file string) map[string]string {
		return map[string]string{"libs/p/p.go": "package p\n\nimport \"os\"\n\nfunc F(q interface{ Jobs() int }) int { _, _ = os.ReadFile(\"" + file + "\"); return q.Jobs() }\n"}
	}
	inN := " in libs/n, a package that came after the map's commit"
	text := keyedTree(appGo)
	later := edit(t, text[data], "Too late.", "Later.")
	grown := edit(t, workspaceText, `tools/check.sh"]`, `tools/check.sh", {"runtime": "go version"}]`)
	cases := []askCase{
		{name: "a Go file of a package the map knows", change: map[string]string{"libs/q/q.go": "package q\n\nfunc G() int { return 2 }\n"}},
		{name: "a function its record executed", change: map[string]string{"libs/text/text.go": edit(t, text["libs/text/text.go"], "return b\n", "return b[:len(b)]\n")}},
		{
			name: "a type that went with its method", change: map[string]string{"libs/queue/fast.go": ""},
			asks: "executed libs/p/p.go F, which uses Jobs, changed in libs/queue/fast.go", asksAtCame: "executed libs/p/p.go F, which uses Jobs, changed in libs/queue/fast.go",
		},
		{name: "a migration", landed: opens, change: map[string]string{"db/migrations/team/2.sql": "CREATE TABLE marks (id int PRIMARY KEY);\n"}, asks: older + "db/migrations/team/2.sql" + used},
		{name: "a fixture", landed: opens, change: map[string]string{"db/fixtures/team/2.sql": "INSERT INTO marks VALUES (1);\n"}, asks: older + "db/fixtures/team/2.sql" + used},
		{name: "the roles", landed: opens, change: map[string]string{"db/roles.sql": "CREATE ROLE app_more;\n"}, asks: older + "db/roles.sql" + used},
		{
			name: "a project file whose targets run as before", landed: reads("project.json"), change: map[string]string{"e2e/project.json": edit(t, projectText, `"lint": {}`, `"lint": {"inputs": ["source"]}`)},
			asks: older + "e2e/project.json" + opened, asksAtCame: older + "e2e/project.json" + opened,
		},
		{name: "a project file whose targets run otherwise", change: map[string]string{"e2e/project.json": edit(t, projectText, `"-short"`, `"-long"`)}},
		{
			name: "nx.json whose inputs only grew, which a test opened", landed: reads("nx.json"), change: map[string]string{"nx.json": grown},
			edit: func(m *testimpact.Map) { m.Tests[0].Read = []string{"nx.json"} },
			asks: older + "nx.json" + opened, asksAtCame: older + "nx.json" + opened,
		},
		{name: "nx.json whose inputs only grew, which no test opened", change: map[string]string{"nx.json": grown}},
		{
			name: "a file of a package that came", landed: fresh, change: map[string]string{"libs/n/m.go": "package n\n"},
			asks: older + "libs/n/m.go" + inN, asksAtCame: older + "libs/n/m.go" + inN,
		},
		{
			name: "a file below a package that came", landed: fresh, change: map[string]string{"libs/n/data/x.txt": "x\n"},
			asks: older + "libs/n/data/x.txt" + inN, asksAtCame: older + "libs/n/data/x.txt" + inN,
		},
		{name: "a test file of a package that came", landed: fresh, change: map[string]string{"libs/n/n_test.go": "package n\n"}},
		{
			name: "a test file of a package that came, beside a test that opens Go files", landed: fresh, change: map[string]string{"libs/n/n_test.go": "package n\n"},
			edit: func(m *testimpact.Map) { m.Tests[0].Read = []string{"libs/q/q.go"} },
			asks: older + "libs/n/n_test.go" + inN, asksAtCame: older + "libs/n/n_test.go" + inN,
		},
		{
			name: "a file of a package that the map does not know, and that gained a file", landed: map[string]string{"libs/stood/more.go": "package stood\n"},
			change: map[string]string{"libs/stood/stood.go": "package stood\n\nconst Stood = 1\n"},
		},
		{name: "a keyed file, of which a value changed", change: map[string]string{data: later}},
		{
			name: "a keyed file, of which a value changed whose key a landing names", landed: names, change: map[string]string{data: later},
			asks: older + data + ", of which libs/n/n.go N, in a package that came after the map's commit, names \"app.late\"", asksAtCame: older + data + ", of which libs/n/n.go N",
		},
		{
			name: "a keyed file, of which a key went", change: map[string]string{data: earlyAlone},
			asks: older + data + ", which it read and of which a key came or went",
		},
		{
			name: "a keyed file, of which a key came that no code of the binary may see", change: map[string]string{data: edit(t, text[data], "{\n", "{\n  \"app.new\": \"New.\",\n")},
			// The binary holds all that TestOld executed: it started no program.
			edit: func(m *testimpact.Map) {
				m.SetLinked(map[string][]string{"e2e/a": {mp + "e2e/a", mp + "libs/p", mp + "libs/queue", mp + "libs/text"}})
			},
		},
		{
			name: "a data file that a test file embeds", change: map[string]string{"e2e/a/data.txt": "two\n"},
			asks: older + "e2e/a/data.txt" + opened, asksAtCame: older + "e2e/a/data.txt" + opened,
		},
		{name: "a data file that a test file embeds, of whose package no recorded test is left", change: map[string]string{"e2e/b/data.txt": "two\n"}},
		{name: "a file that landed too, changed again", landed: gives(2), change: gives(3)},
		{name: "a file that landed too, taken back", landed: gives(2), change: gives(1), asks: back + "libs/q/q.go (G)", asksAtCame: back + "libs/q/q.go (G)"},
		{
			name: "a type that landed too, changed again", landed: map[string]string{"libs/queue/fast.go": edit(t, fastWith, "struct{}", "struct{ N int }")},
			change: map[string]string{"libs/queue/fast.go": edit(t, fastWith, "struct{}", "struct{ N, M int }")},
		},
		{name: "all that landed, taken back", change: gave},
		{name: "all that landed, taken back, and a migration", change: treeWith(gave, map[string]string{"db/migrations/team/2.sql": "CREATE TABLE marks (id int PRIMARY KEY);\n"})},
		{
			name: "a constant that landed, changed again", landed: map[string]string{"libs/queue/fast.go": fastWith + "\nconst Extra = 1\n", "libs/p/p.go": "package p\n\nimport \"example.com/repo/libs/queue\"\n\nfunc F(any) int { return queue.Extra }\n"},
			change: map[string]string{"libs/queue/fast.go": fastWith + "\nconst Extra = 2\n"},
			asks:   "executed libs/p/p.go F, which uses Extra, changed in libs/queue/fast.go", asksAtCame: "executed libs/p/p.go F, which uses Extra, changed in libs/queue/fast.go",
		},
	}
	for _, c := range cases {
		for level, asks := range map[string]string{"": c.asks, "stale=came": c.asksAtCame} {
			t.Run(cmp.Or(level, "widest")+": "+c.name, func(t *testing.T) {
				t.Parallel()
				in := c.input(t)
				levels, err := testimpact.ParseLevels(level)
				if err != nil {
					t.Fatalf("levels: %v", err)
				}
				in.Levels = levels
				plan := selectPlan(t, in)
				if read := testimpact.SinceRead(plan) != nil; read != (asks != "") {
					t.Errorf("what landed is read: %v, want %v", read, asks != "")
				}
				reasons := attributed(t, plan)["e2e/a TestOld"][0]
				old := slices.ContainsFunc(reasons, func(reason string) bool { return strings.HasPrefix(reason, asks) })
				if asks == "" {
					old = !slices.ContainsFunc(reasons, func(reason string) bool { return strings.HasPrefix(reason, older) })
				}
				if !old {
					t.Errorf("TestOld runs because %q, want a reason that starts with %q (none by its older record where that is empty)", reasons, asks)
				}
			})
		}
	}
}

// A landing that reaches no test leaves no record older than its code: a type
// that went with its method reaches none by the method's name then, though a
// test file has a helper that names it.
func TestATypeThatWentReachesNoTestWhereNoRecordIsOld(t *testing.T) {
	t.Parallel()
	in := askCase{landed: map[string]string{"libs/p/p.go": "package p\n\nfunc F(any) int { return 1 }\n"}, change: map[string]string{"libs/queue/fast.go": ""}}.input(t)
	plan := selectPlan(t, in)
	if len(plan.Picks) != 1 || plan.Picks[0].Name != "TestNew" || !slices.Equal(plan.Unreached, []string{"libs/queue/fast.go"}) {
		t.Errorf("picks %+v, unreached %q, want TestNew alone, which the map does not hold, and the type's file unreached", plan.Picks, plan.Unreached)
	}
}

// What landed is read as the change's own rules left the files that a landing
// changed too, whatever a rule that asks for it reads of them first. A file
// that stands behind a package (Tool) is the change's own, with all that landed
// in it, though the rule of the keyed file looks there for what names the key.
func TestWhatLandedIsReadAsTheChangesOwnRulesLeftIt(t *testing.T) {
	t.Parallel()
	const tool, data = "tools/kit/kit.go", "libs/text/data/app.json"
	kit := func(n int, more string) string {
		return fmt.Sprintf("package kit\n\nfunc Kit() int { return %d }\n%s", n, more)
	}
	const late = "\nfunc Late() string { return \"app.late\" }\n"
	in := askCase{
		change: map[string]string{data: edit(t, keyedTree(appGo)[data], "Too late.", "Later.")},
		edit:   func(m *testimpact.Map) { addFunc(m, "libs/kit/kit.go#Use", "TestOld") },
	}.input(t)
	in.Config.Tooling = []testimpact.Tool{{Path: "tools/kit/", Package: "libs/kit", Why: "the kit"}}
	src := in.Source.(baseSource)
	src.old[tool], src.base[tool], src.updated[tool] = kit(1, ""), kit(1, late), kit(2, late)
	both := testimpact.Change{Path: tool, Status: 'M'}
	in.Changes, in.Since = append(in.Changes, both), append(in.Since, both)
	got := attributed(t, selectPlan(t, in))["e2e/a TestOld"]
	if want := "its record is older than the code it runs (executed libs/p/p.go F, which changed, since the map's commit), and the change touches " + data + ", of which " + tool + " Late, which the map does not hold, names \"app.late\""; !slices.Contains(got[0], want) {
		t.Errorf("TestOld runs because %q, want %q among them", got[0], want)
	}
	if want := []string{"executed libs/p/p.go F, which changed"}; !slices.Equal(got[1], want) {
		t.Errorf("TestOld's record is older than its code because %q, want %q", got[1], want)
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

// The selections of a plan are told what one of them read of a changed test
// file (once). Two files of one package are two questions: what one says is no
// answer for the other. So are two packages, and the two listings of one file
// that git makes where the index lacks it and the map's commit and the working
// tree have it: it is gone, and it is new.
func TestEachListingOfAChangedTestFileIsJudgedByItself(t *testing.T) {
	t.Parallel()
	const (
		one, two = "e2e/p/one_test.go", "e2e/p/two_test.go"
		other    = "e2e/q/q_test.go"
		head     = "package p\n\nimport \"testing\"\n\n"
		testOne  = head + "func TestOne(t *testing.T) {}\n"
		testTwo  = head + "func TestTwo(t *testing.T) {}\n"
		first    = head + "func first() int { return 1 }\n\nfunc TestOne(t *testing.T) { first() }\n"
		second   = head + "func second() int { return 1 }\n\nfunc TestTwo(t *testing.T) { second() }\n"
		shown    = "package p\n\nimport \"fmt\"\n\n// Example%s prints.\nfunc Example%[1]s() {\n\tfmt.Println(1)\n\t// Output: 1\n}\n"
		limits   = head + "func TestTwo(t *testing.T) { t.Log(limits.Max) }\n"
		starts   = "package q\n\nfunc TestLate(t *testing.T) {}\n\nfunc TestStarts(t *testing.T) { _ = exec.Command(os.Args[0], \"-test.run=^TestLate$\").Run() }\n"
	)
	every := []string{"ExampleOne", "ExampleTwo", "TestOne", "TestRest", "TestTwo"}
	tests := map[string][]string{"e2e/p": every, "e2e/q": {"TestLate", "TestStarts"}}
	tree := map[string]string{
		"e2e/p/p.go":         "package p\n\ntype Kind int\n\nfunc Own() Kind { return 1 }\n",
		"e2e/p/rest_test.go": head + "func TestRest(t *testing.T) { t.Log(Own()) }\n",
		"libs/limits/max.go": "package limits\n\nconst Max = 2\n",
		"libs/side/side.go":  "package side\n\nfunc Run() {}\n",
		"e2e/p/doc_test.go":  fmt.Sprintf(shown, "One") + strings.TrimPrefix(fmt.Sprintf(shown, "Two"), "package p\n\nimport \"fmt\"\n"),
		one:                  testOne,
		two:                  testTwo,
		other:                starts,
	}
	body := func(text, of string) string {
		return edit(t, text, of+"(t *testing.T) {", of+"(t *testing.T) { t.Log();")
	}
	cases := []struct {
		name string
		// old and updated are what the two trees hold beside tree.
		old, updated map[string]string
		// listed are the changed files, each as git lists it; nil for what
		// differs, each file once.
		listed []testimpact.Change
		want   []string
	}{
		{
			"an example's output changed in the second, and the first only says more",
			map[string]string{"e2e/p/doc_test.go": "", one: fmt.Sprintf(shown, "One"), two: fmt.Sprintf(shown, "Two")},
			map[string]string{"e2e/p/doc_test.go": "", one: edit(t, fmt.Sprintf(shown, "One"), "prints.", "prints one."), two: edit(t, fmt.Sprintf(shown, "Two"), "Output: 1", "Output: 2")},
			nil, []string{"ExampleTwo"},
		},
		{
			"an import went from the second with what named it, and a test function of the first changed",
			map[string]string{two: edit(t, testTwo, "import \"testing\"", "import (\n\t\"testing\"\n\n\t\"example.com/repo/libs/side\"\n)", "{}", "{ side.Run() }")},
			map[string]string{one: body(testOne, "TestOne")},
			nil, every,
		},
		{
			"a test function changed in each",
			nil, map[string]string{one: body(testOne, "TestOne"), two: body(testTwo, "TestTwo")},
			nil, []string{"TestOne", "TestTwo"},
		},
		{
			"a test function changed in each of two packages, and a test of the second starts it in a process of its own",
			nil, map[string]string{one: body(testOne, "TestOne"), other: body(starts, "TestLate")},
			nil, []string{"TestOne", "TestLate", "TestStarts"},
		},
		{
			"a helper changed in each",
			map[string]string{one: first, two: second},
			map[string]string{one: edit(t, first, "return 1", "return 2"), two: edit(t, second, "return 1", "return 2")},
			nil, []string{"TestOne", "TestTwo"},
		},
		{
			"an import that takes a name of the package came to the second, and a helper of the first changed",
			map[string]string{one: first, two: limits, "e2e/p/x.go": "package p\n\nvar limits = struct{ Max int }{4}\n"},
			map[string]string{one: edit(t, first, "return 1", "return 2"), two: edit(t, limits, "import \"testing\"", "import (\n\t\"testing\"\n\n\t\"example.com/repo/libs/limits\"\n)")},
			nil, every,
		},
		{
			// Of the file that is gone the tests that name it run, and of the
			// new one every test: the package's code has values of the type.
			"the second is gone and is new, with a method of a type of the package's own code",
			nil, map[string]string{two: testTwo + "\nfunc (Kind) String() string { return \"a kind\" }\n"},
			[]testimpact.Change{{Path: two, Status: 'D'}, {Path: two, Status: 'A'}}, every,
		},
		{
			// A test function that went did not change, though the file of
			// another build still declares one of its name.
			"a test function went from the first",
			map[string]string{"e2e/p/one_other_test.go": "//go:build other\n\n" + testOne},
			map[string]string{"e2e/p/one_other_test.go": "//go:build other\n\n" + testOne, one: head},
			nil, nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var recorded []testimpact.Recorded
			for _, pkg := range []string{"e2e/p", "e2e/q"} {
				for _, name := range tests[pkg] {
					recorded = append(recorded, passedTest(pkg, name, 10, nil))
				}
			}
			m := testimpact.Build("c0", "e2e", nil, recorded, nil)
			m.SetLinked(map[string][]string{"e2e/p": {mp + "e2e/p", mp + "libs/limits", mp + "libs/side"}, "e2e/q": {mp + "e2e/q"}})
			old, updated := treeWith(tree, c.old), treeWith(tree, c.updated)
			in := testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Source: source{old: old, updated: updated}, Changes: c.listed}
			if c.listed == nil {
				in.Changes = changesBetween(old, updated)
			}
			got, reasons := picked(selectPlan(t, in))
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q (%q), want %q", got, reasons, c.want)
			}
		})
	}
}

// Whatever else a plan was asked, it says of a changed test file what it says
// of that file alone. Fixed seeds write three test files of one package, change
// them, and leave some out of the index, which git then lists as gone and as
// new. The plan of all that is listed picks the tests that the plans of each
// listing alone pick, each for the reason that the first of them has.
func TestAPlanSaysOfEachListedTestFileWhatItSaysOfItAlone(t *testing.T) {
	t.Parallel()
	// slots are what a test file may hold: ME stands for its letter, ANY for
	// that of any of the files, and NOW for a number. often is the share, in
	// percent, of the files that hold it.
	slots := []struct {
		often int
		text  string
	}{
		{10, "import \"example.com/repo/libs/side\""},
		{10, "import \"example.com/repo/libs/limits\""},
		{80, "func TestME(t *testing.T) { t.Log(helpANY(), NOW) }"},
		{50, "func TestME2(t *testing.T) { t.Log(valueANY, NOW) }"},
		{40, "func ExampleME() {\n\tprintln(helpANY())\n\t// Output: NOW\n}"},
		{50, "func helpME() int { return NOW }"},
		{50, "var valueME = NOW"},
		{6, "func (Kind) IsME() int { return NOW }"},
		{4, "func init() { println(NOW) }"},
	}
	letters := []string{"A", "B", "C"}
	for seed := range uint64(150) {
		rnd := rand.New(rand.NewPCG(seed, 96))
		chance := func(percent int) bool { return rnd.IntN(100) < percent }
		slot := func(at int, letter string) string {
			if !chance(slots[at].often) {
				return ""
			}
			return strings.NewReplacer("ME", letter, "ANY", letters[rnd.IntN(3)], "NOW", fmt.Sprint(rnd.IntN(3))).Replace(slots[at].text)
		}
		old := map[string]string{
			"e2e/p/p.go":         "package p\n\ntype Kind int\n\nvar limits = struct{ Max int }{4}\n",
			"libs/limits/max.go": "package limits\n\nconst Max = 2\n",
			"libs/side/side.go":  "package side\n\nfunc init() { println() }\n",
		}
		updated := maps.Clone(old)
		var listed []testimpact.Change
		for _, letter := range letters {
			file := "e2e/p/" + strings.ToLower(letter) + "_test.go"
			was, is := []string{"package p"}, []string{"package p"}
			for at := range slots {
				text := slot(at, letter)
				was = append(was, text)
				if chance(35) {
					text = slot(at, letter)
				}
				is = append(is, text)
			}
			had, has := !chance(10), !chance(10)
			if had {
				old[file] = strings.Join(was, "\n\n") + "\n"
			}
			if has {
				updated[file] = strings.Join(is, "\n\n") + "\n"
			}
			switch {
			case had && has && chance(50):
				listed = append(listed, testimpact.Change{Path: file, Status: 'D'}, testimpact.Change{Path: file, Status: 'A'})
			case had && has && old[file] != updated[file]:
				listed = append(listed, testimpact.Change{Path: file, Status: 'M'})
			case had && !has:
				listed = append(listed, testimpact.Change{Path: file, Status: 'D'})
			case has && !had:
				listed = append(listed, testimpact.Change{Path: file, Status: 'A'})
			}
		}
		testsOf := func(tree map[string]string) []string {
			var names []string
			for _, file := range slices.Sorted(maps.Keys(tree)) {
				if strings.HasSuffix(file, "_test.go") {
					names = append(names, testimpact.TestsOf([]byte(tree[file]))...)
				}
			}
			return names
		}
		var recorded []testimpact.Recorded
		for _, name := range testsOf(old) {
			recorded = append(recorded, passedTest("e2e/p", name, 10, nil))
		}
		m := testimpact.Build("c0", "e2e", nil, recorded, nil)
		m.SetLinked(map[string][]string{"e2e/p": {mp + "e2e/p", mp + "libs/limits", mp + "libs/side"}})
		in := testimpact.Input{
			Config: fixtureConfig(t), Map: m, Tests: map[string][]string{"e2e/p": testsOf(updated)},
			Source: source{old: old, updated: updated}, Changes: listed,
		}
		got, reasons := picked(selectPlan(t, in))
		want := map[string]string{}
		for _, c := range listed {
			alone := in
			alone.Changes, alone.Levels = []testimpact.Change{c}, widestByName
			_, said := picked(selectPlan(t, alone))
			for name, reason := range said {
				if want[name] == "" {
					want[name] = reason
				}
			}
		}
		if !maps.Equal(reasons, want) {
			t.Errorf("seed %d: the plan of %q picks %q, for\n%q\nwant\n%q", seed, listed, got, reasons, want)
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
