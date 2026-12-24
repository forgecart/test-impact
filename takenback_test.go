// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// What a change took back of a file is what the tree under test has as the
// map's commit does and the change's base does not: the functions and the
// declarations of a Go file, the queries of a query file, and any other file
// as a whole. What the change made anew, and what it left as the landing had
// it, is no such thing.
func TestWhatAChangeTakesBackOfAFile(t *testing.T) {
	t.Parallel()
	const (
		none = "\x00"
		// whole and nothing are answers beside names.
		whole, nothing = "the whole", ""
		code, sql      = "p/p.go", "q/q.sql"
		text           = "d/t.txt"
		p              = "package p\n\n"
	)
	fn := func(name, body string) string { return "func " + name + "() int { " + body + " }\n\n" }
	query := func(name, value string) string { return "-- name: " + name + " :one\nSELECT " + value + ";\n\n" }
	declared := func(value, field string) string {
		return p + "const c = " + value + "\n\nvar v = " + value + "\n\nvar _ = " + value + "\n\ntype T struct{ a " + field + " }\n"
	}
	embedding := func(first, second string) string {
		return p + "import \"embed\"\n\n//go:embed " + first + "\nvar x embed.FS\n\n//go:embed " + second + "\nvar y embed.FS\n"
	}
	link := func(name string) string { return "//go:linkname " + name + " q." + name + "\n\n" }
	cgo := func(comment, body string) string { return p + "// " + comment + "\nimport \"C\"\n\n" + fn("A", body) }
	for name, c := range map[string]struct {
		// A version that is none is not there.
		file, old, base, updated string
		want                     string
	}{
		"a function":                                    {code, p + fn("A", "return 1") + fn("B", "return 1"), p + fn("A", "return 2") + fn("B", "return 1"), p + fn("A", "return 1") + fn("B", "return 3"), "A"},
		"a function that the landing brought":           {code, p, p + fn("A", "return 1"), p, "A"},
		"a function that the landing took":              {code, p + fn("A", "return 1"), p, p + fn("A", "return 1"), "A"},
		"a function changed again":                      {code, p + fn("A", "return 1"), p + fn("A", "return 2"), p + fn("A", "return 3"), nothing},
		"a function that the landing brought, changed":  {code, p, p + fn("A", "return 1"), p + fn("A", "return 2"), nothing},
		"another function":                              {code, p + fn("A", "return 1"), p + fn("A", "return 2"), p + fn("A", "return 2") + fn("B", "return 1"), nothing},
		"declarations":                                  {code, declared("1", "int"), declared("2", "string"), declared("1", "int"), "T, _, c, v"},
		"a method":                                      {code, p + "type T int\n", p + "type T int\n\nfunc (T) String() string { return \"\" }\n", p + "type T int\n", "T.String"},
		"an import":                                     {code, p, p + "import _ \"os\"\n", p, `import _ "os"`},
		"a //go: directive":                             {code, p + fn("A", "return 1"), p + "//go:noinline\n" + fn("A", "return 1"), p + fn("A", "return 1"), "its //go: directives"},
		"one of two //go: directives":                   {code, embedding("a", "b"), embedding("c", "d"), embedding("a", "d"), "a //go: directive"},
		"one of two, and the other changed again":       {code, embedding("a", "b"), embedding("c", "d"), embedding("e", "b"), "a //go: directive"},
		"two //go: directives changed again":            {code, embedding("a", "b"), embedding("c", "d"), embedding("e", "f"), nothing},
		"the place of a //go: directive":                {code, embedding("a", "b"), embedding("b", "a"), embedding("a", "a"), "a //go: directive"},
		"a link name that the landing took":             {code, p + link("a") + link("b"), p, p + link("b"), "a //go: directive"},
		"a link name that the landing brought":          {code, p + link("a"), p + link("a") + link("b") + link("c"), p + link("a") + link("b"), "a //go: directive"},
		"a link name beside one that the landing took":  {code, p + link("a"), p, p + link("b"), nothing},
		"a generator's call that the landing brought":   {code, p, p + "//go:generate a\n\n//go:generate b\n", p + "//go:generate a\n", nothing},
		"a build constraint":                            {code, p, "// +build linux\n\n" + p, p, "its build constraints"},
		"the package clause":                            {code, p, "package q\n", p, "its package clause"},
		"the package clause changed again":              {code, p, "package q\n", "package r\n", nothing},
		"comments and where a function stands":          {code, p + "// A is one.\n" + fn("A", "return 1") + fn("B", "return 1"), p + fn("B", "return 1") + "// A is another.\n" + fn("A", "return 1"), p + "// A is one.\n" + fn("A", "return 1") + fn("B", "return 1"), nothing},
		"a Go file that the landing brought":            {code, none, p + fn("A", "return 1"), none, "A"},
		"a Go file of no code that the landing brought": {code, none, "// Package p is new.\n" + p, none, "its package clause"},
		"a Go file that the landing took":               {code, p + fn("A", "return 1"), none, p + fn("A", "return 1"), "A"},
		"a Go file that the landing broke":              {code, p + fn("A", "return 1"), p + "func {", p + fn("A", "return 1"), whole},
		"a Go file that the landing mended":             {code, p + "func {", p + fn("A", "return 1"), p + "func {", whole},
		"a comment that cgo reads":                      {code, cgo("int a;", "return 1"), cgo("int b;", "return 1"), cgo("int a;", "return 1"), whole},
		"a function beside a comment that cgo reads":    {code, cgo("int a;", "return 1"), cgo("int a;", "return 2"), cgo("int c;", "return 1"), "A"},
		"a comment that cgo reads, changed again":       {code, cgo("int a;", "return 1"), cgo("int b;", "return 1"), cgo("int c;", "return 1"), nothing},
		"a comment of a Go file that is test data":      {"p/testdata/p.go", p + "// a\n", p + "// b\n", p + "// a\n", whole},
		"a comment of a Go file that is in no package":  {"p/_old/p.go", p + "// a\n", p + "// b\n", p + "// a\n", whole},
		"a comment of a Go file in a hidden directory":  {"p/.old/p.go", p + "// a\n", p + "// b\n", p + "// a\n", whole},
		"a comment of a text that holds Go code":        {text, p + "// a\n", p + "// b\n", p + "// a\n", whole},
		"a text":                                        {text, "a\nb\n", "b\nb\n", "a\nb\n", whole},
		"a text of which only the mode came back":       {text, "a\n", "a\n", "a\n", whole},
		"a text that the landing brought":               {text, none, "a\n", none, whole},
		"a text that the landing took":                  {text, "a\n", none, "c\n", whole},
		"one line of a text, and another changed":       {text, "a\nb\n", "c\nb\n", "a\nd\n", nothing},
		"a query, and another changed":                  {sql, query("A", "1") + query("B", "1"), query("A", "2") + query("B", "1"), query("A", "1") + query("B", "3"), "the query A"},
		"a query that the landing brought":              {sql, query("A", "1"), query("A", "1") + query("B", "1"), query("A", "2"), "the query B"},
		"queries that the landing took":                 {sql, query("A", "1") + query("B", "1"), "", query("A", "1") + query("B", "1"), "the query A, the query B"},
		"a query changed again":                         {sql, query("A", "1"), query("A", "2"), query("A", "3"), nothing},
		"a statement of a migration":                    {sql, "a;\n", "b;\n", "a;\nc;\n", nothing},
		"a migration":                                   {sql, "a;\n", "b;\n", "a;\n", whole},
	} {
		version := func(body string) []byte {
			if body == none {
				return nil
			}
			return []byte(body)
		}
		names, all := testimpact.TookBack(c.file, version(c.old), version(c.base), version(c.updated))
		got := strings.Join(names, ", ")
		if got == "" && all {
			got = whole
		}
		if got != c.want {
			t.Errorf("%s: the change took back %q, want %q", name, got, c.want)
		}
	}
}

// landing is what differs between the map's commit, the change's base and the
// tree under test: the files that landed and those of the change, by path. One
// with no body goes.
type landing struct{ landed, change map[string]string }

// landedSource is a baseSource that lists the fixtures too.
type landedSource struct {
	listed
	base map[string]string
}

func (s landedSource) Base(file string) []byte { return content(s.base, file) }

// input returns the change of l to a tree as the command hands it over: each
// file of the change with its status as from the map's commit, 'M' where the
// two agree.
func (l landing) input(t *testing.T, m *testimpact.Map, tests map[string][]string, tree map[string]string) testimpact.Input {
	t.Helper()
	base := treeWith(tree, l.landed)
	updated := treeWith(base, l.change)
	status := map[string]byte{}
	for _, c := range changesBetween(tree, updated) {
		status[c.Path] = c.Status
	}
	changes := changesBetween(base, updated)
	for i, c := range changes {
		changes[i].Status = cmp.Or(status[c.Path], 'M')
	}
	return testimpact.Input{
		Config: withArguments(exampleConfig(t), map[string]string{"enable_row_policy": policyDigest()}), Map: m, Tests: tests,
		Source:  landedSource{listed{source{old: tree, updated: updated}}, base},
		Changes: changes, Since: changesBetween(tree, base),
	}
}

// A change that takes back what landed since the map's commit runs every test
// whose record is older than the code it runs, at every level, and those that a
// rule reaches from the base's version of the file. One that takes nothing back
// runs the tests it ran before.
func TestAChangeThatTakesBackWhatLandedRunsTheTestsWithAnOlderRecord(t *testing.T) {
	t.Parallel()
	const (
		decider, board, api = "libs/host/gate/decider.go", "libs/team/board/board.go", "libs/host/api/api.go"
		starts, queries     = "libs/host/gate/starts.go", "libs/host/store/queries/holds.sql"
		hostTest, teamTest  = "e2e/host/host_test.go", "e2e/team/team_test.go"
		moreTest, notes     = "e2e/team/more_test.go", "docs/notes.md"
		selector, kit       = "tools/selector/select.go", "e2e/host/kit.go"
		showTest, show      = "e2e/host/show_test.go", "e2e/host ExampleHold"
		came, plan          = "libs/pay/pay.go", "apps/plan.md"
		sample              = "e2e/team/testdata/in_test.go"
		hold, task, boot    = "e2e/host TestHold", "e2e/team TestTask", "e2e/team TestBoot"

		ranDecide, ranBoard = "executed " + decider + " Decide, which changed", "executed " + board + " Board, which changed"
		starting            = "its binary links the package libs/host/gate, which gets a new init function in " + starts
		noInit              = "the test file " + moreTest + " of its package changed outside its test functions: it is gone: an init function of it changed, which runs as every test's process starts"
		noMin               = "the test file " + moreTest + " of its package changed outside its test functions: min takes a predeclared name"
		driver              = "the test file " + teamTest + " of its package changed outside its test functions: the import of example.com/driver "
		driverCame          = driver + "came, and no other file of the package imports it: what it runs at start is new to every test (the map does not say what the test binary of e2e/team links)"
		driverTakes         = "the test file " + teamTest + " of its package changed outside its test functions: an import of it takes a name that the package declared, and what kept its text may read the import now"
		driverWent          = driver + "went, and no other file of the package imports it: what it ran at start is gone from every test"
		listed              = "opened the directory db/fixtures/, under which db/fixtures/new.sql was added or removed"
		output              = "the output its example checks changed in " + showTest
		decide, starter     = decider + " (Decide)", starts + " (init)"
		whole               = decider + ` (Decide, Never, import "example.com/repo/libs/host/api")`
	)
	const (
		four  = "\nconst A, B, C, D = 1, 1, 1, 1\n"
		picks = "package selector\n\nfunc Pick() int { return gate.Decide() }\n"
	)
	_, _, tree := fixture()
	of := func(file, old, updated string) string { return edit(t, tree[file], old, updated) }
	older := func(why, what string) string {
		return "its record is older than the code it runs (" + why + ", since the map's commit), and the change takes back what landed in " + what
	}
	// Since the landing the task board asks the decider, which the record of
	// TestTask does not say.
	asks, decides := of(board, "return h.ID", "return h.ID / gate.Decide()"), of(decider, "api.Limit", "api.Limit + 1")
	current := tree[api] + "\nfunc Current() Hold { return Hold{} }\n"
	helpers := func(first, second string) string {
		return "package team\n\nfunc first() {" + first + "}\n\nfunc second() {" + second + "}\n\nfunc TestTask(t *testing.T) { first() }\n\nfunc TestBoot(t *testing.T) { second() }\n"
	}
	rates := func(result string) string {
		return tree[api] + "\ntype Rate int\n\nfunc (Rate) per() " + result + " { return 1 }\n"
	}
	shows := func(output string) string {
		return "package host\n\nfunc ExampleHold() {\n\t// Output: " + output + "\n}\n"
	}
	const helps, linking = "package team\n\nfunc more() {}\n", "package team\n\nimport _ \"example.com/driver\"\n"
	importing := func(test string) string {
		return edit(t, test, "package team\n", "package team\n\nimport \"example.com/driver\"\n")
	}
	driven := importing(of(teamTest, "TestTask(t *testing.T) {}", "TestTask(t *testing.T) { driver.Open() }"))
	named := of(teamTest, "TestTask(t *testing.T) {}", "TestTask(t *testing.T) { println(driver) }")
	imported := importing(named)
	type files = map[string]string
	for _, c := range []struct {
		name string
		// was are the files of the map's commit that are not the fixture's.
		was, landed, change files
		// want holds the reasons of each test that runs, one to a line. Each
		// file of the change reaches one of them but silent, or none does.
		want   files
		silent string
	}{
		{
			name: "a function, beside one that landed too", landed: files{decider: edit(t, decides, "Never() {}", "Never() { println() }"), board: asks},
			change: files{decider: of(decider, "Never() {}", "Never() { println() }")}, want: files{hold: older(ranDecide, decide), task: older(ranBoard, decide)},
		},
		{
			// The file is as at the map's commit again: what TestHold executed of
			// it, its record says.
			name: "a file", landed: files{decider: decides, board: asks}, change: files{decider: tree[decider]},
			want: files{task: older(ranBoard, decide)},
		},
		{
			name: "a function changed again", landed: files{decider: decides, board: asks}, change: files{decider: of(decider, "api.Limit", "api.Limit + 2")},
			want: files{hold: ranDecide},
		},
		{
			name: "a file that the landing took", landed: files{decider: "", board: asks}, change: files{decider: tree[decider]},
			want: files{task: older(ranBoard, whole)},
		},
		{
			name: "four declarations", landed: files{api: tree[api] + four, board: asks}, change: files{api: tree[api]},
			want: files{task: older(ranBoard, api+" (A, B, C, D)")},
		},
		{
			name: "more than four declarations", landed: files{api: tree[api] + four + "\nconst E = 1\n", board: asks}, change: files{api: tree[api]},
			want: files{task: older(ranBoard, api+" (A, B, C, 2 more)")},
		},
		{
			name: "an init function that the landing brought", landed: files{starts: "package gate\n\nfunc init() { println() }\n\nfunc start() {}\n"}, change: files{starts: "package gate\n\nfunc start() {}\n"},
			want: files{hold: older(starting, starter), task: older(starting, starter), boot: older(starting, starter)},
		},
		{name: "a file that the landing brought", landed: files{starts: "package gate\n\nfunc init() { println() }\n"}, change: files{starts: ""}},
		{name: "a file that the landing broke", landed: files{decider: "package gate\n\nfunc {"}, change: files{decider: tree[decider]}},
		{
			name: "a text", landed: files{notes: "another plan", board: asks}, change: files{notes: tree[notes]},
			want: files{task: older(ranBoard, notes)},
		},
		{
			name: "a data file that is named like a test", was: files{sample: "package in\n"}, landed: files{sample: "package other\n", board: asks}, change: files{sample: "package in\n"},
			want: files{task: older(ranBoard, sample)},
		},
		{name: "a text changed again", landed: files{notes: "another plan", board: asks}, change: files{notes: "a third"}},
		{
			name: "a query, and another changed", landed: files{queries: of(queries, "SELECT 1", "SELECT 3"), board: asks}, change: files{queries: of(queries, "SELECT 2", "SELECT 4")},
			want: files{hold: older("executed the query GetHold of "+queries+", which changed", queries+" (the query GetHold)"), task: older(ranBoard, queries+" (the query GetHold)")},
		},
		{
			// Every test ran for the landing of the selector's code, and
			// TestBoot, which executed it, came to rest on the landing too. No
			// test ran the decider as it was with that code.
			name: "a file, where code that runs every test landed", landed: files{selector: picks, decider: decides},
			change: files{decider: tree[decider]}, want: files{hold: older(ranDecide, decide), boot: older("executed "+selector+" Pick, which changed", decide)},
		},
		{
			name: "a function changed again, where code that runs every test landed", landed: files{selector: picks, decider: decides},
			change: files{decider: of(decider, "api.Limit", "api.Limit + 2")}, want: files{hold: ranDecide},
		},
		{
			// Which tests that landing made older, no other change asks.
			name: "a package that came, where code that runs every test landed", landed: files{selector: picks, board: asks, came: "package pay\n"}, change: files{came: "package pay\n\nfunc Pay() {}\n"},
			want: files{task: "its record is older than the code it runs (" + ranBoard + ", since the map's commit), and the change touches " + came + " in libs/pay, a package that came after the map's commit"},
		},

		// What a rule reaches from the base's version, with no older record.
		{
			name: "a file that the landing brought to a directory", landed: files{"db/fixtures/new.sql": "INSERT;"}, change: files{"db/fixtures/new.sql": ""},
			want: files{task: listed},
		},
		{
			name: "a text, and a file came to a directory", was: files{plan: "a"}, landed: files{plan: "b", "db/fixtures/new.sql": "INSERT;"}, change: files{plan: "a"},
			want: files{task: older(listed, plan)},
		},
		{
			// The record of TestTask is older too: no test of another package
			// runs the test file.
			name: "a helper of a test file", landed: files{hostTest: of(hostTest, "helper() {}", "helper() { println() }"), board: asks}, change: files{hostTest: tree[hostTest]},
			want: files{hold: "references helper of " + hostTest + ", which changed"},
		},
		{
			name: "a helper of a test file, and another changed", was: files{teamTest: helpers("", "")}, landed: files{teamTest: helpers("println()", "")}, change: files{teamTest: helpers("", "println()")},
			want: files{task: "references first of " + teamTest + ", which changed", boot: "references second of " + teamTest + ", which changed"},
		},
		{
			// That the record of TestHold is older, nothing says.
			name: "a helper of a test file, and a text", landed: files{hostTest: of(hostTest, "helper() {}", "helper() { println() }"), board: asks, notes: "another plan"},
			change: files{hostTest: tree[hostTest], notes: tree[notes]},
			want:   files{hold: "references helper of " + hostTest + ", which changed", task: older(ranBoard, notes)},
		},
		{
			name: "an example's output", was: files{showTest: shows("1")}, landed: files{showTest: shows("2")}, change: files{showTest: shows("1")},
			want: files{show: output},
		},
		{
			name: "a text, and an example's output changed", was: files{showTest: shows("1")}, landed: files{showTest: shows("2"), notes: "another plan"}, change: files{notes: tree[notes]},
			want: files{show: older(output, notes)},
		},
		{
			name: "a test function", landed: files{teamTest: of(teamTest, "TestTask(t *testing.T) {}", "TestTask(t *testing.T) { t.Log() }")}, change: files{teamTest: tree[teamTest]},
			want: files{task: "its test function changed in " + teamTest},
		},
		{
			name: "a test file that the landing brought", landed: files{moreTest: "package team\n\nfunc init() { println() }\n"}, change: files{moreTest: ""},
			want: files{task: noInit, boot: noInit},
		},
		{
			name: "a test file that the landing took", landed: files{teamTest: ""}, change: files{teamTest: tree[teamTest]},
			want: files{task: "its test function is new in " + teamTest, boot: "its test function is new in " + teamTest},
		},
		{
			// From the map's commit the file is new, and never held min.
			name: "a helper that the landing brought with its test file", landed: files{moreTest: helps + "\nfunc min(a, b int) int { return a + b }\n"},
			change: files{moreTest: helps}, want: files{task: noMin, boot: noMin},
		},
		// No test names what came again with it.
		{name: "a test file of helpers that the landing took", was: files{moreTest: helps}, landed: files{moreTest: ""}, change: files{moreTest: helps}},

		// What landed in a file is what the change's base has of it, whatever
		// the change made of that.
		{
			// No test names more.
			name: "a test file that the landing brought, and a file, where code that runs every test landed", landed: files{moreTest: "package team\n\nfunc more() {}\n", selector: picks, decider: decides},
			change: files{moreTest: "", decider: tree[decider]}, want: files{hold: older(ranDecide, decide), boot: older("executed "+selector+" Pick, which changed", decide)},
			silent: moreTest,
		},
		{
			name: "a text, and a test function that the landing changed moved", landed: files{teamTest: of(teamTest, "TestTask(t *testing.T) {}", "TestTask(t *testing.T) { t.Log() }"), notes: "another plan"},
			change: files{teamTest: of(teamTest, "func TestTask(t *testing.T) {}\n\n", ""), moreTest: "package team\n\nfunc TestTask(t *testing.T) { t.Log() }\n", notes: tree[notes]},
			want:   files{task: "its test function is new in " + moreTest + "\n" + older("its test function changed in "+teamTest, notes)},
			silent: teamTest,
		},
		{
			name: "a text, and an example's output with it", was: files{showTest: shows("1")}, landed: files{showTest: shows("2"), notes: "another plan"},
			change: files{showTest: shows("1") + "\nfunc more() {}\n", notes: tree[notes]}, want: files{show: output + "\n" + older(output, notes)},
		},
		{
			name: "a text, and an import that the landing took", was: files{teamTest: driven}, landed: files{teamTest: tree[teamTest], notes: "another plan"},
			change: files{teamTest: edit(t, driven, "TestBoot(t *testing.T) {}", "TestBoot(t *testing.T) { t.Log() }"), notes: tree[notes]},
			want:   files{task: driverCame + "\n" + older(driverWent, notes), boot: "its test function changed in " + teamTest + "\n" + driverCame + "\n" + older(driverWent, notes)},
		},
		{
			// TestTask reads driver, a variable first and then the package.
			name: "a text, and an import that took a name of the package", was: files{teamTest: named, moreTest: linking + "\nvar driver = 1\n"},
			landed: files{teamTest: imported, moreTest: linking, notes: "another plan"},
			change: files{teamTest: edit(t, named, "TestBoot(t *testing.T) {}", "TestBoot(t *testing.T) { t.Log() }"), moreTest: linking + "\nvar driver = 1\n", notes: tree[notes]},
			want:   files{task: "references driver of " + moreTest + ", which is new\n" + older(driverTakes, notes), boot: "its test function changed in " + teamTest + "\n" + older(driverTakes, notes)},
		},

		// A declaration that the landing brought is new from the map's commit,
		// and code that names it came or changed with it or after it. That of
		// a test whose record is as old as its code names another thing.
		{
			name: "a constant that the landing brought, changed", landed: files{api: tree[api] + "\nconst Extra = 1\n", board: of(board, "h.ID", "hostapi.Extra")}, change: files{api: tree[api] + "\nconst Extra = 2\n"},
			want: files{task: "executed " + board + " Board, which uses Extra, changed in " + api},
		},
		{
			name: "a field that the landing brought, changed", was: files{api: current, decider: of(decider, "api.Limit", "api.Limit + clock.Now().Rate")},
			landed: files{api: edit(t, current, "ID int", "ID int\n\tRate int"), board: of(board, "Board(h hostapi.Hold) int { return h.ID }", "Board() int { return hostapi.Current().Rate }")}, change: files{api: edit(t, current, "ID int", "ID int\n\tRate int64")},
			want: files{task: "executed " + board + " Board, which uses Rate, changed in " + api},
		},
		{
			// No interface asks for the method, so that it changed says
			// nothing of code that names its type.
			name: "a method that the landing brought, changed", landed: files{api: rates("int"), board: of(board, "h.ID", "int(hostapi.Rate(h.ID))")}, change: files{api: rates("int64")},
		},
		{
			// Kit's parameter is no constant of the test file, which the
			// package's own code cannot name.
			name: "a constant of a test file that the landing brought, changed", was: files{kit: "package host\n\nfunc Kit(Extra int) int { return Extra }\n"},
			landed: files{hostTest: tree[hostTest] + "\nconst Extra = 1\n", decider: decides}, change: files{hostTest: tree[hostTest] + "\nconst Extra = 2\n"},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := fixture()
			addFunc(m, selector+"#Pick", "TestBoot")
			addFunc(m, kit+"#Kit", "TestHold")
			if c.was[showTest] != "" {
				addTest(m, tests, testimpact.Test{Package: "e2e/host", Name: "ExampleHold", Passed: true})
			}
			// Of every landing a document stays, which reaches no test.
			landed := files{"docs/stays.md": "b"}
			maps.Copy(landed, c.landed)
			in := landing{landed, c.change}.input(t, m, tests, treeWith(tree, files{selector: "package selector\n\nfunc Pick() int { return 1 }\n"}, c.was))
			for _, level := range []string{"", "came"} {
				if level != "" {
					in.Levels = testimpact.Levels{}.With(testimpact.RuleStale, level)
				}
				plan, got := selectPlan(t, in), files{}
				for id, reasons := range attributed(t, plan) {
					got[id] = strings.Join(reasons[0], "\n")
				}
				if !maps.Equal(got, c.want) {
					t.Errorf("at the level %q: picked %q, want %q", level, got, c.want)
				}
				var silent []string
				for _, file := range slices.Sorted(maps.Keys(c.change)) {
					if len(c.want) == 0 || file == c.silent {
						silent = append(silent, file)
					}
				}
				if !slices.Equal(plan.Unreached, silent) {
					t.Errorf("at the level %q: %q are said to reach no test, want %q", level, plan.Unreached, silent)
				}
			}
		})
	}
}

// A file that is back as a whole makes no record older: each says what the tree
// under test has of it. Not so where a landed file stays that decides how every
// test runs, which makes no record older by itself: no recording ran the old
// code that way, and the tests that executed it are all that is known of who
// does.
func TestAFileThatIsBackMakesRecordsOlderWhereWhatRunsEveryTestStays(t *testing.T) {
	t.Parallel()
	const decider, module = "libs/host/gate/decider.go", "libs/host/go.mod"
	for name, c := range map[string]struct {
		// file landed too, beside a document that stays, its mode alone where mode
		// is set, and the change takes it back where back is set. Where other is
		// set, a file that no rule knows runs every test.
		file              string
		mode, back, other bool
		older             bool
	}{
		"nothing else":                   {},
		"the mode of a file it opened":   {file: "db/fixtures/host.sql", mode: true, older: true},
		"a module file":                  {file: module, older: true},
		"a module file that is back too": {file: module, back: true},
		"code that runs every test":      {file: "tools/selector/select.go", older: true},
		"a tool behind one package":      {file: "tools/pins/kubeenv/version"},
		"a project's targets":            {file: "e2e/project.json", older: true},
		"a file no rule knows":           {file: "scripts/up.sh"},
		"one that runs every test":       {file: "scripts/up.sh", other: true, older: true},
	} {
		m, tests, tree := fixture()
		l := landing{map[string]string{decider: edit(t, tree[decider], "api.Limit", "api.Limit + 1"), "docs/notes.md": "b"}, map[string]string{decider: tree[decider]}}
		if c.file != "" {
			tree[c.file] = "package a\n"
		}
		if c.file != "" && !c.mode {
			l.landed[c.file] = "package b\n"
		}
		if c.back {
			l.change[c.file] = tree[c.file]
		}
		in := l.input(t, m, tests, tree)
		in.BuildList = &testimpact.BuildList{}
		if c.mode {
			in.Since = append(in.Since, testimpact.Change{Path: c.file, Status: 'M'})
		}
		if c.other {
			in.Config.OtherFiles = testimpact.OtherFilesFull
		}
		var want []string
		if c.older {
			want = []string{"e2e/host TestHold"}
		}
		if got := names(selectPlan(t, in)); !slices.Equal(got, want) {
			t.Errorf("%s landed too: picked %q, want %q", name, got, want)
		}
	}
}

// A change that takes back all that landed leaves the tree that the map was
// recorded at, but for what it does beside: only that picks tests. Where
// anything of the landing stays, what is taken back counts.
func TestAChangeThatTakesBackAllThatLandedIsJudgedFromTheMapAlone(t *testing.T) {
	t.Parallel()
	const (
		decider, board, notes = "libs/host/gate/decider.go", "libs/team/board/board.go", "docs/notes.md"
		hostTest, teamTest    = "e2e/host/host_test.go", "e2e/team/team_test.go"
	)
	m, tests, tree := fixture()
	landed := map[string]string{
		decider: edit(t, tree[decider], "api.Limit", "api.Limit + 1"), hostTest: edit(t, tree[hostTest], "helper() {}", "helper() { println() }"),
		teamTest: edit(t, tree[teamTest], "TestBoot(t *testing.T) {}", "TestBoot(t *testing.T) { t.Log() }"), notes: "b",
	}
	change := map[string]string{board: edit(t, tree[board], "return h.ID", "return h.ID + 1")}
	for file := range landed {
		change[file] = tree[file]
	}
	for _, c := range []struct {
		name, stays string
		// mode is a file of which the landing changed the mode alone.
		mode string
		want []string
	}{
		{"nothing", "", "", []string{"e2e/team TestTask"}},
		{"a document", notes, "", []string{"e2e/host TestHold", "e2e/team TestBoot", "e2e/team TestTask"}},
		{"the mode of a file", "", "libs/host/api/api.go", []string{"e2e/host TestHold", "e2e/team TestBoot", "e2e/team TestTask"}},
	} {
		back := maps.Clone(change)
		delete(back, c.stays)
		in := landing{landed, back}.input(t, m, tests, tree)
		if c.mode != "" {
			in.Since = append(in.Since, testimpact.Change{Path: c.mode, Status: 'M'})
		}
		if got := names(selectPlan(t, in)); !slices.Equal(got, c.want) {
			t.Errorf("where %s of the landing stays: picked %q, want %q", c.name, got, c.want)
		}
	}
}

// What landed in a file of the change that took nothing of it back counts with
// the change, which is judged from the map's commit there, at the levels of the
// plan: it makes no record older than its code.
func TestAFileOfWhichAChangeTookNothingBackMakesNoRecordOlder(t *testing.T) {
	t.Parallel()
	const starts, notes = "libs/host/gate/starts.go", "docs/notes.md"
	starting := func(directive, what string) string {
		return "package gate\n\n" + directive + "func init() { println(" + what + ") }\n"
	}
	m, tests, tree := fixture()
	in := landing{
		map[string]string{starts: starting("", "2"), notes: "another plan"},
		map[string]string{starts: starting("//go:noinline\n", "3"), notes: tree[notes]},
	}.input(t, m, tests, treeWith(tree, map[string]string{starts: starting("", "1")}))
	in.Levels = testimpact.Levels{}.With(testimpact.RuleStartup, "probe")
	if got, want := names(selectPlan(t, in)), []string{"e2e/host TestHold", "e2e/team TestBoot"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q, the cheapest test of each binary", got, want)
	}
}

// An init function that a landing brought and that only registers makes the
// records of the reader's tests older, and one of each binary's. So it does
// where the change takes it away again and leaves its file.
func TestAnInitFunctionThatOnlyALandingHoldsIsReadThere(t *testing.T) {
	t.Parallel()
	const file, own = "libs/i/w.go", "func own() {}\n"
	in := landing{
		map[string]string{file: registering("", own+"\n", pass)}, map[string]string{file: "package i\n\n" + own},
	}.input(t, registryMap(t, true, false), map[string][]string{"e2e/a": {"TestA", "TestB", "TestD"}, "e2e/b": {"TestC", "TestE"}}, registryTree(nil))
	if got := names(selectPlan(t, in)); !slices.Equal(got, narrowed) {
		t.Errorf("picked %q, want %q, the reader's test and the cheapest of each binary", got, narrowed)
	}
}

// What the change took back of a file is read once for a plan: not again for
// each test that runs for it, nor for the selections at other levels. So is a
// test file that a landing changed too, which is judged from two versions.
func TestAPlanReadsAFileTakenBackOnce(t *testing.T) {
	t.Parallel()
	const file, came, test = "libs/host/gate/count.go", "libs/host/gate/more.go", "e2e/host/host_test.go"
	// The change leaves More as the landing wrote it.
	counts := func(n, more string) string {
		return "package gate\n\nfunc Count() int { return " + n + " }\n\nfunc More() int { return " + more + " }\n"
	}
	read := func(count int) map[string]int {
		m, tests, tree := fixture()
		var counting []string
		for i := range count {
			counting = append(counting, "TestCount"+strconv.Itoa(i))
			addTest(m, tests, testimpact.Test{Package: "e2e/host", Name: counting[i], Passed: true})
		}
		addFunc(m, file+"#Count", counting...)
		in := landing{
			map[string]string{file: counts("2", "2"), came: "package gate\n\nfunc Came() {}\n", test: edit(t, tree[test], "helper() {}", "helper() { println() }")},
			map[string]string{file: counts("1", "2"), came: "", test: tree[test]},
		}.input(t, m, tests, treeWith(tree, map[string]string{file: counts("1", "1")}))
		trees, asked := in.Source.(landedSource), map[string]int{}
		in.Source = countedSource{source: trees.source, base: trees.base, asked: asked}
		in = withTrust(in, map[testimpact.RuleID][]string{testimpact.RuleStale: {"db+came", "came"}})
		if got := len(selectPlan(t, in).Picks); got != count+1 {
			t.Errorf("picked %d tests, want the %d that count and the one that names helper", got, count)
		}
		clear(asked)
		plan := testimpact.SelectAfter(testimpact.Plan{}, in)
		first := maps.Clone(asked)
		if _, more := testimpact.ShadowLevels(in, plan, testimpact.Levels{}.With(testimpact.RuleStale, "came"), "", nil); more == 0 || !maps.Equal(asked, first) {
			t.Errorf("a selection reads %v, and with the %d at other levels it is %v", first, more, asked)
		}
		return first
	}
	if few, many := read(1), read(50); !maps.Equal(few, many) {
		t.Errorf("a plan of 1 test reads %v, one of 50 %v", few, many)
	}
}

// A migration that landed since the map's commit and that the change takes
// away, whole or a statement of it, reaches the tests that used what it
// touched, though neither the map's commit nor the tree under test has it.
func TestAMigrationThatTheChangeTakesBackReachesTheTestsThatUsedWhatItTouched(t *testing.T) {
	t.Parallel()
	const file, marks = "db/migrations/team/2.sql", "CREATE TABLE marks (id int PRIMARY KEY);\n"
	for name, updated := range map[string]string{"the file": "", "a statement of it": marks} {
		m, tests := dbFixture()
		in := landing{map[string]string{file: renameHolds + marks, "docs/notes.md": "b"}, map[string]string{file: updated}}.input(t, m, tests, map[string]string{})
		if got, want := names(selectPlan(t, in)), with(migrationAlways, "TestHolds"); !slices.Equal(got, want) {
			t.Errorf("%s: picked %q, want %q", name, got, want)
		}
	}
}

// The tests that Seed's stand-in answers for in the landings since the map's
// commit are named as left out by a plan that would run them for what the
// change takes back.
func TestAPlanNamesWhatAStandInAnsweredForWhereAChangeTakesBackWhatLanded(t *testing.T) {
	t.Parallel()
	const notes = "docs/notes.md"
	tree := treeWith(standInFixtures, map[string]string{notes: "a"})
	back := landing{map[string]string{"db/migrations/team/2.sql": renameHolds, notes: "b"}, map[string]string{notes: "a"}}
	plan := func(way string) testimpact.Plan {
		m, tests := dbFixture()
		ways := map[string]string{}
		for _, test := range m.Tests {
			ways[test.Name] = way
		}
		seedWays(m, ways)
		return selectPlan(t, back.input(t, m, tests, tree))
	}
	rows, unknown := plan(""), plan("none")
	var left []string
	for _, name := range names(unknown) {
		if !slices.Contains(names(rows), name) {
			left = append(left, "e2e/db "+name)
		}
	}
	if len(left) == 0 || !slices.Equal(rows.SeedDropped, left) {
		t.Errorf("SeedDropped = %q, want %q, what the plan leaves out for the stand-in", rows.SeedDropped, left)
	}
}

// A function that a landing changed and the change changed again is judged by
// its blocks, from the map's commit. Where the change took one of them back,
// nothing tells the tests that executed it, and the function counts as taken
// back.
func TestAPartOfAFunctionThatAChangeTakesBackRunsTheTestsWithAnOlderRecord(t *testing.T) {
	t.Parallel()
	const (
		older   = "its record is older than the code it runs (" + byFunction + ", since the map's commit), and the change takes back what landed in " + routePath
		ofRoute = older + " (Route)"
	)
	every := []string{"TestEnd", "TestMint", "TestRefused", "TestStep"}
	// route is routeFile with other results of mint and step.
	route := func(mint, step string) string {
		return edit(t, edit(t, routeFile, `out = "mint"`, `out = "`+mint+`"`), `out = "step"`, `out = "`+step+`"`)
	}
	for _, c := range []struct {
		name          string
		base, updated string
		blocks        bool
		want          []string
		// reason holds the reasons of the first of them, one to a line.
		reason string
	}{
		{"one block, and another changed", route("coin", "walk"), route("mint", "run"), true, every, ofRoute},
		{"no block", route("coin", "walk"), route("gold", "run"), true, []string{"TestMint", "TestStep"}, byBlock},
		{"no block, and one that the landing left", route("coin", "step"), route("coin", "run"), true, []string{"TestMint", "TestStep"}, byBlock},
		{"another function than the landing changed", edit(t, routeFile, "{ f() }", "{ f(); f() }"), edit(t, route("mint", "run"), "{ f() }", "{ f(); f() }"), true, []string{"TestStep"}, byBlock},
		{"what no block tells", edit(t, route("mint", "walk"), "n int) string", "n int64) string"), route("mint", "run"), true, every, ofRoute},
		{"the function, which the landing took", "package p\n\nfunc run(f func()) { f() }\n", route("mint", "run"), true, every, ofRoute},
		{"the file, which the landing took", "", route("mint", "run"), true, every, older + " (run, Route)"},
		// The block of step lies in the switch, and only the place of that is
		// touched by now: nothing says that the block is as the landing left it.
		{"no block, and a statement put before the one that holds it", route("mint", "walk"), edit(t, route("mint", "walk"), "\tswitch", "\tn++\n\tswitch"), true, every, byBlock + "\n" + ofRoute},
		{"one block, in a plan that asks for none", route("coin", "walk"), route("mint", "run"), false, every, byFunction},
		// What no block of the map can judge from its commit is one function
		// that differs from there: README.md names it under its limits.
		{"one block, and the signature changed", route("coin", "step"), edit(t, routeFile, "n int) string", "n int64) string"), true, every, byFunction},
		{"one block, and a label came", route("coin", "step"), edit(t, routeFile, "\tswitch", "kinds:\n\tswitch"), true, every, byFunction},
	} {
		tree := func(text string) map[string]string { return treeWith(map[string]string{routePath: text}) }
		plan := selectPlan(t, testimpact.Input{
			Config: fixtureConfig(t), Map: routeMap(t), Blocks: c.blocks, Tests: map[string][]string{"libs/p": every},
			Source:  baseSource{source{old: tree(routeFile), updated: tree(c.updated)}, tree(c.base)},
			Changes: []testimpact.Change{{Path: routePath, Status: 'M'}}, Since: []testimpact.Change{{Path: routePath, Status: 'M'}},
		})
		var got []string
		for _, pick := range plan.Picks {
			got = append(got, pick.Name)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: picked %q, want %q", c.name, got, c.want)
			continue
		}
		if first := strings.Join(attributed(t, plan)["libs/p "+c.want[0]][0], "\n"); first != c.reason {
			t.Errorf("%s: %s runs for %q, want %q", c.name, c.want[0], first, c.reason)
		}
	}
}
