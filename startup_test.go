// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are the startup rules (startup.go): a first-time
// import picks the tests of a binary only when what it links anew can act
// at start or move a package in the order the packages start in, and an
// init function that only registers into a listed registry picks the
// registry's readers and one start probe per binary.

// mp is the start of every import path of the workspace.
const mp = testimpact.FixturePrefix

// started gives a package that does nothing a test could see a place in the
// order the packages start in: the compiler fills the map in a function of
// its own that runs when a process starts.
const started = "\nvar started = map[string]int{\"a\": 1}\n"

// every is each test of the startup fixture: all three binaries' tests.
var every = []string{"e2e/a TestA", "e2e/a TestB", "e2e/b TestC"}

// startupMap: three recorded tests of two binaries, both of which link what
// linked names (SetLinked).
//
//	e2e/a TestA  executed libs/i/i.go I, 30 ms
//	e2e/a TestB  executed libs/z/z.go Z, 20 ms
//	e2e/b TestC  executed libs/z/z.go Z, 10 ms
func startupMap(linked []string) *testimpact.Map {
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestA", Passed: true, Millis: 30}, Funcs: []string{"libs/i/i.go#I"}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestB", Passed: true, Millis: 20}, Funcs: []string{"libs/z/z.go#Z"}},
		{Test: testimpact.Test{Package: "e2e/b", Name: "TestC", Passed: true, Millis: 10}, Funcs: []string{"libs/z/z.go#Z"}},
	}, nil)
	if linked != nil {
		m.SetLinked(map[string][]string{"e2e/a": linked, "e2e/b": linked})
	}
	return m
}

// startupLinked is what both binaries link: libs/i and what it imports.
var startupLinked = []string{mp + "libs/i", mp + "libs/k", mp + "libs/q", "math"}

// startupTree is libs/i, which imports libs/k (whose init function gives
// every package that waits for it an inittask) and libs/q, and a file a.go
// that imports nothing yet.
func startupTree() map[string]string {
	return map[string]string{
		"libs/i/i.go": "package i\n\nimport (\n\t\"example.com/repo/libs/k\"\n\t\"example.com/repo/libs/q\"\n)\n\nfunc I() int { return q.Const + k.K }\n",
		"libs/i/a.go": "package i\n\nfunc A() int { return 1 }\n",
		"libs/k/k.go": "package k\n\nconst K = 1\n\nfunc init() { println() }\n",
		"libs/q/q.go": "package q\n\nimport \"math\"\n\nconst Const = 1\n\nvar Pi = math.Pi\n",
	}
}

// importing returns libs/i/a.go importing the given paths, with a new
// function that names the first.
func importing(paths ...string) string {
	body := "package i\n\nimport (\n"
	for _, p := range paths {
		body += "\t_ \"" + p + "\"\n"
	}
	return body + ")\n\nfunc A() int { return 1 }\n\nfunc B() int { return 2 }\n"
}

// startupPicks selects over startupMap(linked) for the change of the files
// named in changes from old to updated (and of since, if any), and returns
// the picks as "<package> <name>" and the plan, both without the test that
// besideNew adds.
func startupPicks(t *testing.T, cfg *testimpact.Config, src testimpact.Source, linked []string, changes []testimpact.Change, since ...testimpact.Change) ([]string, testimpact.Plan) {
	t.Helper()
	plan := besideNew(t, testimpact.Input{Config: cfg,
		Map: startupMap(linked), Tests: map[string][]string{"e2e/a": {"TestA", "TestB"}, "e2e/b": {"TestC"}},
		Source: src, Changes: changes, Since: since,
	})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("plan of every test: %q", plan.Full)
	}
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Package+" "+pick.Name)
	}
	return got, plan
}

// besideNew plans in with one more test in the tree that the map does not
// hold, and returns the plan without it. Every plan runs such a test: one
// that runs no other has a rule of its own (relink, startup.go).
func besideNew(t *testing.T, in testimpact.Input) testimpact.Plan {
	t.Helper()
	in.Tests = maps.Clone(in.Tests)
	in.Tests["e2e/new"] = []string{"TestNew"}
	plan := selectPlan(t, in)
	plan.Picks = slices.DeleteFunc(plan.Picks, func(pick testimpact.Pick) bool { return pick.Package == "e2e/new" })
	return plan
}

// firstImport is a change that makes libs/i/a.go import the given paths,
// over startupTree with the files of extra added to the tree under test.
func firstImport(extra map[string]string, paths ...string) (source, []testimpact.Change) {
	old := startupTree()
	updated := maps.Clone(old)
	maps.Copy(updated, extra)
	updated["libs/i/a.go"] = importing(paths...)
	return source{old: old, updated: updated}, []testimpact.Change{{Path: "libs/i/a.go", Status: 'M'}}
}

// olderProbe is a migration a change adds: every test whose record is older
// than the code it runs runs for it where the tree does not hold the test's
// code, as those of these maps, and no other test of them, so a change of it
// alone picks exactly the records the files since the map's commit made older.
const olderProbe = "db/migrations/team/2.sql"

// probeOlder has the change add a file to a package that came after the map's
// commit: every test whose record is older than the code it runs runs for it,
// whatever its code can come to, and no other test of these maps.
func probeOlder(in *testimpact.Input, updated map[string]string) {
	const landed, probe = "libs/probe/doc.go", "libs/probe/probe.go"
	updated[landed], updated[probe] = "// Package probe came with a landing.\npackage probe\n", "package probe\n\nconst Probe = 1\n"
	in.Since = append(slices.Clone(in.Since), testimpact.Change{Path: landed, Status: 'A'})
	in.Changes = append(slices.Clone(in.Changes), testimpact.Change{Path: probe, Status: 'A'})
}

// reasonsOf returns the first reason of every pick.
func reasonsOf(plan testimpact.Plan) []string {
	var reasons []string
	for _, pick := range plan.Picks {
		reasons = append(reasons, pick.Reason)
	}
	return reasons
}

func TestAFirstTimeImportOfAPackageThatDoesNothingAtStartPicksNoTest(t *testing.T) {
	t.Parallel()
	pack := map[string]string{
		"libs/f/f.go": "package f\n\nimport \"example.com/repo/libs/q\"\n\ntype T struct{ A int }\n\nvar m = map[string]int{\"a\": 1}\n\n" +
			"var s = []string{\"x\"}\n\nvar p = &T{A: q.Const}\n\nfunc F() int { return len(m) + len(s) + p.A }\n",
	}
	src, changes := firstImport(pack, mp+"libs/f")
	got, plan := startupPicks(t, fixtureConfig(t), src, startupLinked, changes)
	if len(got) != 0 {
		t.Errorf("picked %q (%q), want none: libs/f does nothing at start and starts before libs/i", got, reasonsOf(plan))
	}
	want := "libs/i/a.go imports " + mp + "libs/f for the first time: what that links anew does nothing when a process starts (no init function, no initialiser that can act or fail, no link directive, no cgo, no file but Go), and no package starts in another order (" +
		mp + "libs/f starts before libs/i in the linker's order, and libs/i waits for every import of " + mp + "libs/f): no test is picked for it in 2 of the 2 binaries that link libs/i"
	if !slices.Equal(plan.Notes, []string{want}) {
		t.Errorf("notes = %q, want %q", plan.Notes, []string{want})
	}
}

// A package that sorts after the importer is quiet when a package the
// importer waits for sorts after it and waits for all it imports (b′).
func TestAFirstTimeImportThatSortsAfterTheImporterIsKeptInOrderByAPackageItWaitsFor(t *testing.T) {
	t.Parallel()
	old := map[string]string{
		"libs/i/i.go": "package i\n\nimport \"example.com/repo/libs/r\"\n\nfunc I() int { return r.R }\n",
		"libs/i/a.go": "package i\n\nfunc A() int { return 1 }\n",
		"libs/r/r.go": "package r\n\nimport \"example.com/repo/libs/q\"\n\nconst R = q.Const\n",
		"libs/q/q.go": "package q\n\nconst Const = 1\n\nfunc init() { println() }\n",
	}
	updated := maps.Clone(old)
	updated["libs/p/p.go"] = "package p\n\nimport \"example.com/repo/libs/q\"\n\nvar V = q.Const\n"
	updated["libs/i/a.go"] = importing(mp + "libs/p")
	linked := []string{mp + "libs/i", mp + "libs/r", mp + "libs/q"}
	got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, linked, []testimpact.Change{{Path: "libs/i/a.go", Status: 'M'}})
	if len(got) != 0 {
		t.Errorf("picked %q (%q), want none: libs/r keeps the order", got, reasonsOf(plan))
	}
	if len(plan.Notes) != 1 || !strings.Contains(plan.Notes[0], "starts before libs/r in the linker's order, libs/i waits for libs/r, and libs/r waits for every import of") {
		t.Errorf("notes = %q, want one that names libs/r", plan.Notes)
	}
}

// The new code that calls the imported package is new code: the rules for
// it are those of any new code. No test executed it.
func TestTheImportersNewFunctionIsJudgedAsAnyNewCode(t *testing.T) {
	t.Parallel()
	src, changes := firstImport(map[string]string{"libs/f/f.go": "package f\n\nfunc F() int { return 1 }\n"}, mp+"libs/f")
	src.updated["libs/i/a.go"] = "package i\n\nimport \"example.com/repo/libs/f\"\n\nfunc A() int { return 1 }\n\nfunc B() int { return f.F() }\n"
	if got, plan := startupPicks(t, fixtureConfig(t), src, startupLinked, changes); len(got) != 0 {
		t.Errorf("picked %q (%q), want none", got, reasonsOf(plan))
	}
}

func TestAFirstTimeImportThatMayActAtStartPicksEveryLinker(t *testing.T) {
	t.Parallel()
	const f = "package f\n\nfunc F() int { return 1 }\n"
	cases := []struct {
		name  string
		extra map[string]string
		why   string
	}{
		{"an init function", map[string]string{"libs/f/f.go": f + "\nfunc init() {}\n"}, "libs/f/f.go has an init function"},
		{
			"an init function two packages down",
			map[string]string{"libs/f/f.go": "package f\n\nimport _ \"example.com/repo/libs/f2\"\n", "libs/f2/f2.go": "package f2\n\nfunc init() {}\n"},
			"libs/f2/f2.go has an init function",
		},
		{"an init function of one build", map[string]string{"libs/f/f.go": f, "libs/f/f_linux.go": "//go:build linux\n\npackage f\n\nfunc init() {}\n"}, "libs/f/f_linux.go has an init function"},
		{"a link directive", map[string]string{"libs/f/f.go": "package f\n\nimport _ \"unsafe\"\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n"}, "libs/f/f.go has a //go:linkname directive"},
		{"cgo", map[string]string{"libs/f/f.go": "package f\n\nimport \"C\"\n"}, "libs/f/f.go uses cgo"},
		{"a cgo directive", map[string]string{"libs/f/f.go": "package f\n\n//go:cgo_ldflag \"-lm\"\n"}, "libs/f/f.go has a //go:cgo_ldflag directive"},
		{"an object beside the Go files", map[string]string{"libs/f/f.go": f, "libs/f/x.syso": "\x7fELF"}, "libs/f holds libs/f/x.syso, which is linked but not Go"},
		{"assembly beside the Go files", map[string]string{"libs/f/f.go": f, "libs/f/x.s": "TEXT ·F(SB),$0"}, "libs/f holds libs/f/x.s, which is linked but not Go"},
		{"C beside the Go files", map[string]string{"libs/f/f.go": f, "libs/f/x.c": "int f;"}, "libs/f holds libs/f/x.c, which is linked but not Go"},
		{"a package outside the workspace not linked yet", map[string]string{"libs/f/f.go": "package f\n\nimport _ \"example.com/new\"\n"}, "example.com/new is no package of the workspace, and the binary does not link it yet"},
		{"a file that does not parse", map[string]string{"libs/f/f.go": "package f\n\nfunc {"}, "libs/f/f.go does not parse"},
		{"a package without Go files", map[string]string{"libs/f/README.md": "f"}, "libs/f has no Go file in the tree under test"},
		{
			"a second package linked anew",
			map[string]string{"libs/f/f.go": "package f\n\nimport _ \"example.com/repo/libs/f2\"\n", "libs/f2/f2.go": "package f2\n"},
			"it links more than one package anew",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			src, changes := firstImport(c.extra, mp+"libs/f")
			got, plan := startupPicks(t, fixtureConfig(t), src, startupLinked, changes)
			if !slices.Equal(got, every) {
				t.Fatalf("picked %q (%q), want %q", got, reasonsOf(plan), every)
			}
			want := "its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/a.go: " + c.why
			if reasons := reasonsOf(plan); reasons[0] != want {
				t.Errorf("reason %q, want %q", reasons[0], want)
			}
		})
	}
}

// Generated code is not in the tree the plan reads, and registers what it
// declares when a process starts: a package under a gen directory is never
// quiet, whether the tree holds its files or not.
func TestAFirstTimeImportOfGeneratedCodePicksEveryLinker(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	for _, extra := range []map[string]string{{}, {"libs/f/gen/v1/f.pb.go": "package fv1\n\nconst X = 1\n"}} {
		src, changes := firstImport(extra, mp+"libs/f/gen/v1")
		got, plan := startupPicks(t, cfg, src, startupLinked, changes)
		want := "its binary links the package libs/i, which imports " + mp + "libs/f/gen/v1 for the first time in libs/i/a.go: libs/f/gen/v1 is generated code, which the tree under test does not hold"
		if !slices.Equal(got, every) || reasonsOf(plan)[0] != want {
			t.Errorf("with files %q: picked %q (%q), want %q for %q", slices.Collect(maps.Keys(extra)), got, reasonsOf(plan), every, want)
		}
	}
}

// Without a list of what a binary links, or a listing of the directories,
// the closure cannot be read: every linker, with the reason of old.
func TestAFirstTimeImportTheMapOrTheTreeCannotAnswerForPicksEveryLinker(t *testing.T) {
	t.Parallel()
	const today = "its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/a.go"
	src, changes := firstImport(map[string]string{"libs/f/f.go": "package f\n\nconst F = 1\n"}, mp+"libs/f")
	unlisted := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestA", Passed: true}, Funcs: []string{"libs/i/i.go#I"}},
	}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/i"}}, "libs/i": {}})
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: unlisted, Tests: map[string][]string{"e2e/a": {"TestA"}}, Source: src, Changes: changes})
	if got := reasonsOf(plan); !slices.Equal(got, []string{today}) {
		t.Errorf("a map without the binaries' links: reasons %q, want %q", got, []string{today})
	}
	got, plan := startupPicks(t, fixtureConfig(t), noListing{src}, startupLinked, changes)
	if want := today + ": the directory listing of libs/f cannot be read"; !slices.Equal(got, every) || reasonsOf(plan)[0] != want {
		t.Errorf("a source without listings: picked %q (%q), want %q for %q", got, reasonsOf(plan), every, want)
	}
}

// noListing is a source that cannot list a directory (no DirSource).
type noListing struct{ s source }

func (n noListing) Old(file string) []byte        { return n.s.Old(file) }
func (n noListing) New(file string) []byte        { return n.s.New(file) }
func (n noListing) GoFiles(dir string) []string   { return n.s.GoFiles(dir) }
func (n noListing) TestFiles(dir string) []string { return n.s.TestFiles(dir) }

// Every form of initialiser that may run code or fail picks every linker
// when a first-time import links it anew; the inert ones pick nothing
// (initialiserCases).
func TestAFirstTimeImportIsQuietOnlyWithInertInitialisers(t *testing.T) {
	t.Parallel()
	remark := mp + "libs/lectures/api/gen/example/remark/v1"
	linked := append(slices.Clone(startupLinked), "time", "example.com/q", mp+"libs/q/v2", remark)
	for _, c := range initialiserCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tree := initialiserTree(c, true)
			imports := ""
			if c.imports != "" {
				imports = "import " + c.imports + "\n\n"
			}
			extra := map[string]string{
				"libs/f/f.go":    "package f\n\n" + imports + c.decls + "\nvar x = " + c.value + "\n",
				"libs/q/v2/q.go": tree["libs/q/v2/q.go"],
				"libs/lectures/api/gen/example/remark/v1/remark.pb.go": tree["libs/lectures/api/gen/example/remark/v1/remark.pb.go"],
				"libs/i/deps.go": "package i\n\nimport (\n\t_ \"example.com/q\"\n\t_ \"time\"\n\n\t_ \"" + remark + "\"\n\t_ \"" + mp + "libs/q/v2\"\n)\n",
			}
			src, changes := firstImport(extra, mp+"libs/f")
			maps.Copy(src.old, map[string]string{"libs/i/deps.go": extra["libs/i/deps.go"]})
			got, plan := startupPicks(t, fixtureConfig(t), src, linked, changes)
			var want []string
			if c.work {
				want = every
			}
			if !slices.Equal(got, want) {
				t.Fatalf("var x = %s: picked %q (%q), want %q", c.value, got, reasonsOf(plan), want)
			}
			if c.work && !strings.HasSuffix(reasonsOf(plan)[0], ": the initialiser of x in libs/f/f.go can run code or fail at start") {
				t.Errorf("reason %q, want the initialiser's", reasonsOf(plan)[0])
			}
		})
	}
}

// The calls a package may make at start and still reach no more than one
// test of a binary are the listed ones of a pure initialiser (pure.go): each
// acts on nothing but the value it makes, and where it may fail it fails
// alike in every test of the binary, so that the cheapest shows it. Any
// other keeps every test: one the lists do not hold, one whose argument is
// no constant, and a listed one a function of the workspace makes, which
// every test of the binary would execute at start without a record that
// says so.
func TestAFirstTimeImportWhoseOnlyStartWorkIsAListedCallPicksOneTestOfEachBinary(t *testing.T) {
	t.Parallel()
	const (
		pattern = "var shape = regexp.MustCompile(\"^[a-z]+$\")\n"
		canRun  = "the initialiser of shape in libs/f/f.go can run code or fail at start"
	)
	probes := []string{"e2e/a TestB", "e2e/b TestC"}
	cases := []struct {
		name, imports, decls string
		extra                map[string]string
		want                 []string
		// why ends the reason of the picks that are no probes.
		why string
	}{
		{name: "a pattern", imports: "regexp", decls: pattern, want: probes},
		{name: "a pattern a constant names", imports: "regexp", decls: "const text = \"^[a-z]+$\"\n\nvar shape = regexp.MustCompile(text)\n", want: probes},
		{name: "patterns in a map", imports: "regexp", decls: "var shape = map[string]*regexp.Regexp{\"a\": regexp.MustCompile(\"^a$\")}\n", want: probes},
		{name: "an error", imports: "errors", decls: "var errGone = errors.New(\"gone\")\n"},
		{name: "the name of a type", imports: "reflect", decls: "type T struct{}\n\nvar name = reflect.TypeFor[T]().Name()\n"},
		{
			name: "a pattern beside an error", imports: "regexp", decls: pattern,
			extra: map[string]string{"libs/f/g.go": "package f\n\nimport \"errors\"\n\nvar errGone = errors.New(\"gone\")\n"}, want: probes,
		},
		{name: "a pattern above a value that cannot fail", imports: "regexp", decls: pattern + "\ntype word string\n\nvar first = word(\"a\")\n", want: probes},
		{name: "a declared function that runs at the first call", imports: "sync", decls: "func made() int { return 1 }\n\nvar shape = sync.OnceValue(made)\n"},
		{name: "one of another package of the workspace", imports: "sync\"\n\nimport \"" + mp + "libs/q", decls: "var shape = sync.OnceValue(q.One)\n"},
		{name: "one that a call returns", imports: "sync", decls: "func made() func() { return nil }\n\nvar shape = sync.OnceFunc(made())\n", want: every, why: canRun},
		{name: "one that another variable calls", imports: "sync", decls: "func made() int { return 1 }\n\nvar later = sync.OnceValue(made)\n\nvar shape = later()\n", want: every, why: canRun},
		{name: "a pattern a variable holds", imports: "regexp", decls: "var text = \"^[a-z]+$\"\n\nvar shape = regexp.MustCompile(text)\n", want: every, why: canRun},
		{name: "a call no list holds", imports: "os", decls: "var shape = os.Getenv(\"SHAPE\")\n", want: every, why: canRun},
		{name: "a method of a pattern", imports: "regexp", decls: "var shape = regexp.MustCompile(\"^a$\").String()\n", want: every, why: canRun},
		{name: "a function of the package that makes the listed call", imports: "regexp", decls: "func made() *regexp.Regexp { return regexp.MustCompile(\"^a$\") }\n\nvar shape = made()\n", want: every, why: canRun},
		{name: "a function of another package of the workspace", imports: mp + "libs/q", decls: "var shape = q.One()\n", want: every, why: canRun},
		{name: "a pattern beside an init function", imports: "regexp", decls: pattern + "\nfunc init() { println() }\n", want: every, why: "libs/f/f.go has an init function"},
		{
			name: "a pattern beside a call no list holds", imports: "regexp", decls: pattern,
			extra: map[string]string{"libs/f/g.go": "package f\n\nimport \"os\"\n\nvar home = os.Getenv(\"HOME\")\n"},
			want:  every, why: "the initialiser of home in libs/f/g.go can run code or fail at start",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			src, changes := listedCall("libs/f", "package f\n\nimport \""+c.imports+"\"\n\n"+c.decls, c.extra)
			got, plan := startupPicks(t, fixtureConfig(t), src, listedLinked, changes)
			if !slices.Equal(got, c.want) {
				t.Fatalf("picked %q (%q), want %q", got, reasonsOf(plan), c.want)
			}
			why := c.why
			if why == "" {
				why = listedProbe
			}
			for _, reason := range reasonsOf(plan) {
				if want := "its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/a.go: " + why; reason != want {
					t.Errorf("reason %q, want %q", reason, want)
				}
			}
			if quiet := len(plan.Notes) == 1 && strings.Contains(plan.Notes[0], ": no test is picked for it in 2 of the 2 binaries"); quiet != (len(c.want) == 0) {
				t.Errorf("notes %q for the picks %q", plan.Notes, got)
			}
		})
	}
}

// listedProbe ends the reason of the one test of a binary that a first-time
// import of a package picks whose only start work are listed calls.
const listedProbe = "what that links anew makes its values at start by calls that act on nothing else, and that may fail there alike in every test of the binary: the cheapest test of its binary"

// listedLinked is what both binaries link where libs/i waits for what the
// packages of the listed calls import.
var listedLinked = append(slices.Clone(startupLinked), "errors", "os", "reflect", "regexp", "sync")

// listedCall is a change that makes libs/i/a.go import the package in dir
// for the first time, whose one file has the body (and which the files of
// extra join): libs/i waits for the packages of listedLinked.
func listedCall(dir, body string, extra map[string]string) (source, []testimpact.Change) {
	files := map[string]string{
		dir + "/f.go":    body,
		"libs/i/std.go":  "package i\n\nimport (\n\t_ \"errors\"\n\t_ \"os\"\n\t_ \"reflect\"\n\t_ \"regexp\"\n\t_ \"sync\"\n)\n",
		"libs/q/made.go": "package q\n\nfunc One() int { return 1 }\n",
	}
	maps.Copy(files, extra)
	src, changes := firstImport(files, mp+dir)
	src.old["libs/i/std.go"], src.old["libs/q/made.go"] = files["libs/i/std.go"], files["libs/q/made.go"]
	return src, changes
}

// The one test a binary shows a failure at start by is asked for only where
// nothing else of the import keeps every test: what the package waits for
// is linked already, and the order the packages start in is kept.
func TestAListedCallThatAFirstTimeImportBringsKeepsTheOtherQuestions(t *testing.T) {
	t.Parallel()
	const reason = "its binary links the package libs/i, which imports " + mp
	f := "package f\n\nimport \"regexp\"\n\nvar shape = regexp.MustCompile(\"^a$\")\n"

	// The tests of e2e/b, whose binary does not link regexp yet, all run.
	m := startupMap(listedLinked)
	m.SetLinked(map[string][]string{"e2e/a": listedLinked, "e2e/b": startupLinked})
	src, changes := listedCall("libs/f", f, nil)
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
		Map: m, Tests: map[string][]string{"e2e/a": {"TestA", "TestB"}, "e2e/b": {"TestC"}}, Source: src, Changes: changes,
	})
	want := []string{
		reason + "libs/f for the first time in libs/i/a.go: " + listedProbe,
		reason + "libs/f for the first time in libs/i/a.go: regexp is no package of the workspace, and the binary does not link it yet",
	}
	if got := reasonsOf(plan); len(plan.Picks) != 2 || plan.Picks[0].Name != "TestB" || plan.Picks[1].Name != "TestC" || !slices.Equal(got, want) {
		t.Errorf("a binary that does not link regexp yet: picked %+v (%q), want TestB and TestC for %q", plan.Picks, got, want)
	}

	// The one test of a binary is its cheapest, wherever the map lists it.
	m = startupMap(listedLinked)
	m.Tests[0].Millis = 5
	plan = selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
		Map: m, Tests: map[string][]string{"e2e/a": {"TestA", "TestB"}, "e2e/b": {"TestC"}}, Source: src, Changes: changes,
	})
	if len(plan.Picks) != 2 || plan.Picks[0].Name != "TestA" || plan.Picks[1].Name != "TestC" {
		t.Errorf("a binary whose first test is its cheapest: picked %+v, want TestA and TestC", plan.Picks)
	}

	// libs/p sorts after every package libs/i waits for.
	src, changes = listedCall("libs/p", strings.Replace(f, "package f", "package p", 1), nil)
	got, plan := startupPicks(t, fixtureConfig(t), src, listedLinked, changes)
	if want := reason + "libs/p for the first time in libs/i/a.go: the packages may start in another order: "; !slices.Equal(got, every) || !strings.HasPrefix(reasonsOf(plan)[0], want) {
		t.Errorf("a package that may move another in the order: picked %q (%q), want %q for %q", got, reasonsOf(plan), every, want)
	}
}

// The order the packages start in: the cases where no package the
// importer waits for can show that the new one leaves it as it was.
func TestAFirstTimeImportThatMayMoveAPackageInTheStartOrderPicksEveryLinker(t *testing.T) {
	t.Parallel()
	const order = ": the packages may start in another order: no package that libs/i waits for starts after "
	cases := []struct {
		name         string
		old, updated map[string]string
		imported     string
		linked       []string
		why          string
	}{
		{
			"the new package sorts after every package the importer waits for",
			map[string]string{"libs/i/i.go": "package i\n\nimport _ \"example.com/repo/libs/k\"\n", "libs/k/k.go": "package k\n\nfunc init() { println() }\n"},
			map[string]string{"libs/p/p.go": "package p\n" + started},
			"libs/p",
			[]string{mp + "libs/i", mp + "libs/k"},
			order,
		},
		{
			"an import of the new package that the importer does not wait for",
			startupTree(),
			map[string]string{"libs/f/f.go": "package f\n\nimport \"math/bits\"\n\nconst U = bits.UintSize\n"},
			"libs/f", append(slices.Clone(startupLinked), "math/bits"), order,
		},
		{
			"the only init function of the importer's closure in one build",
			map[string]string{"libs/i/i.go": "package i\n\nimport _ \"example.com/repo/libs/k\"\n", "libs/k/k.go": "package k\n", "libs/k/k_linux.go": "//go:build linux\n\npackage k\n\nfunc init() { println() }\n"},
			map[string]string{"libs/f/f.go": "package f\n" + started},
			"libs/f",
			[]string{mp + "libs/i", mp + "libs/k"},
			order,
		},
		{
			// No system's name: every build of the six compiles it but a
			// build with the race detector.
			"the only init function of the importer's closure under a tag",
			map[string]string{"libs/i/i.go": "package i\n\nimport _ \"example.com/repo/libs/k\"\n", "libs/k/k.go": "package k\n", "libs/k/norace.go": "//go:build !race\n\npackage k\n\nfunc init() { println() }\n"},
			map[string]string{"libs/f/f.go": "package f\n" + started},
			"libs/f",
			[]string{mp + "libs/i", mp + "libs/k"},
			order,
		},
		{
			"the only edge to an import of the new package in one system's file",
			map[string]string{"libs/i/i.go": "package i\n\nimport _ \"example.com/repo/libs/k\"\n", "libs/i/i_windows.go": "package i\n\nimport _ \"example.com/repo/libs/q\"\n", "libs/k/k.go": "package k\n\nfunc init() { println() }\n", "libs/q/q.go": "package q\n"},
			map[string]string{"libs/f/f.go": "package f\n\nimport _ \"example.com/repo/libs/q\"\n"},
			"libs/f",
			[]string{mp + "libs/i", mp + "libs/k", mp + "libs/q"},
			order,
		},
		{
			// By path libs/x sorts before libs/x-y; the linker's keys
			// sort libs/x-y..inittask before libs/x..inittask.
			"the importer sorts before the new package by the linker's key alone",
			map[string]string{"libs/x-y/i.go": "package i\n\nimport _ \"example.com/repo/libs/k\"\n", "libs/k/k.go": "package k\n\nfunc init() { println() }\n"},
			map[string]string{"libs/x/x.go": "package x\n" + started},
			"libs/x",
			[]string{mp + "libs/x-y", mp + "libs/k"},
			": the packages may start in another order: no package that libs/x-y waits for starts after ",
		},
		{
			// libs/x.v2 sorts after libs/x by path and before it by key.
			"the only candidate sorts after the new package by path alone",
			map[string]string{"libs/i/i.go": "package i\n\nimport _ \"example.com/repo/libs/x.v2\"\n", "libs/x.v2/v.go": "package v2\n\nfunc init() { println() }\n"},
			map[string]string{"libs/x/x.go": "package x\n" + started},
			"libs/x",
			[]string{mp + "libs/i", mp + "libs/x.v2"},
			order,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			importer := "libs/i"
			if c.old["libs/x-y/i.go"] != "" {
				importer = "libs/x-y"
			}
			file := importer + "/a.go"
			old := maps.Clone(c.old)
			old[file] = "package i\n"
			updated := maps.Clone(old)
			maps.Copy(updated, c.updated)
			updated[file] = "package i\n\nimport _ \"" + mp + c.imported + "\"\n"
			plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
				Map: startupMap(c.linked), Tests: map[string][]string{"e2e/a": {"TestA", "TestB"}, "e2e/b": {"TestC"}},
				Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: file, Status: 'M'}},
			})
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
			}
			if !slices.Equal(got, every) {
				t.Fatalf("picked %q (%q), want %q", got, reasonsOf(plan), every)
			}
			if reason := reasonsOf(plan)[0]; !strings.Contains(reason, c.why) {
				t.Errorf("reason %q, want one with %q", reason, c.why)
			}
		})
	}
}

// The control of the case above: by the linker's key libs/x-y starts
// before libs/x, so libs/x-y imported by libs/x is kept in order.
func TestANewPackageThatSortsBeforeTheImporterByTheLinkersKeyIsKeptInOrder(t *testing.T) {
	t.Parallel()
	old := map[string]string{
		"libs/x/i.go": "package x\n\nimport _ \"example.com/repo/libs/k\"\n", "libs/k/k.go": "package k\n\nfunc init() { println() }\n",
		"libs/x/a.go": "package x\n",
	}
	updated := maps.Clone(old)
	updated["libs/x-y/y.go"] = "package y\n" + started
	updated["libs/x/a.go"] = "package x\n\nimport _ \"" + mp + "libs/x-y\"\n"
	got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, []string{mp + "libs/x", mp + "libs/k"}, []testimpact.Change{{Path: "libs/x/a.go", Status: 'M'}})
	if len(got) != 0 {
		t.Errorf("picked %q (%q), want none", got, reasonsOf(plan))
	}
}

// A package that imports nothing, declares no init function and gives no
// variable a value gets no inittask from the compiler, and so has no place
// in the order the packages start in: its first import moves none, wherever
// it sorts and whatever the importer waits for. One import or one value
// gives it a place, for all the text shows, in whatever build its file is.
func TestAFirstTimeImportOfAPackageWithoutAnInittaskMovesNoPackageWhereverItSorts(t *testing.T) {
	t.Parallel()
	const p = "package p\n\nconst P = 1\n\ntype T struct{ a int }\n\nvar last T\n\nfunc Last() T { return last }\n"
	order := "the packages may start in another order: no package that libs/i waits for starts after libs/p in the linker's order and waits for every import of it"
	cases := []struct {
		name  string
		files map[string]string
		why   string
	}{
		{"constants, a type, a function and a variable without a value", map[string]string{"libs/p/p.go": p}, ""},
		{"the same in a file of one system", map[string]string{"libs/p/p.go": "package p\n", "libs/p/p_linux.go": p}, ""},
		{"a value a function of the compiler makes", map[string]string{"libs/p/a.go": "package p\n" + started, "libs/p/p.go": p}, order},
		{"a value the compiler may lay out itself", map[string]string{"libs/p/p.go": p + "\nvar one = 1\n"}, order},
		{"a value of a variable without a name", map[string]string{"libs/p/p.go": p + "\nvar _ = last\n"}, order},
		{"a value in a file of one system", map[string]string{"libs/p/p.go": p, "libs/p/p_linux.go": "package p\n" + started}, order},
		{"an import", map[string]string{"libs/p/p.go": p, "libs/p/q.go": "package p\n\nimport _ \"example.com/repo/libs/q\"\n"}, order},
		{"an import in the first of two files", map[string]string{"libs/p/a.go": "package p\n\nimport _ \"example.com/repo/libs/q\"\n", "libs/p/p.go": p}, order},
		{"an import in a file of one system", map[string]string{"libs/p/p.go": p, "libs/p/p_linux.go": "package p\n\nimport _ \"example.com/repo/libs/q\"\n"}, order},
		{"an init function", map[string]string{"libs/p/p.go": p + "\nfunc init() { println() }\n"}, "libs/p/p.go has an init function"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// Nothing libs/i waits for starts after libs/p, and libs/i itself
			// has no inittask.
			old := map[string]string{
				"libs/i/i.go": "package i\n\nimport _ \"example.com/repo/libs/q\"\n", "libs/i/a.go": "package i\n\nfunc A() int { return 1 }\n",
				"libs/q/q.go": "package q\n",
			}
			updated := maps.Clone(old)
			maps.Copy(updated, c.files)
			updated["libs/i/a.go"] = importing(mp + "libs/p")
			got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, []string{mp + "libs/i", mp + "libs/q"}, []testimpact.Change{{Path: "libs/i/a.go", Status: 'M'}})
			if c.why == "" {
				want := "libs/i/a.go imports " + mp + "libs/p for the first time: what that links anew does nothing when a process starts (no init function, no initialiser that can act or fail, no link directive, no cgo, no file but Go), and no package starts in another order (" +
					mp + "libs/p imports nothing and gives no variable a value, so it has no place in the linker's order): no test is picked for it in 2 of the 2 binaries that link libs/i"
				if len(got) != 0 || !slices.Equal(plan.Notes, []string{want}) {
					t.Errorf("picked %q (%q), notes %q; want no pick and %q", got, reasonsOf(plan), plan.Notes, want)
				}
				return
			}
			want := "its binary links the package libs/i, which imports " + mp + "libs/p for the first time in libs/i/a.go: " + c.why
			if !slices.Equal(got, every) || reasonsOf(plan)[0] != want {
				t.Errorf("picked %q (%q), want %q for %q", got, reasonsOf(plan), every, want)
			}
		})
	}
}

// The toolchain itself starts the packages so (cmd/compile's pkginit and
// cmd/link's inittask). A program imports the packages i and m, each of
// which says that it starts. Once i imports p, which sorts after both, m
// starts before i where p has something to run at start, and nothing moves
// where it has not. The same goes for z between the two, which has nothing to
// start itself until it makes a map of what p declares.
func TestTheToolchainGivesAPackageWithNothingToStartNoPlaceInTheOrder(t *testing.T) {
	t.Parallel()
	const p = "package p\n\nconst P = 1\n\ntype T struct{ a int }\n\nvar last T\n\nfunc Last() T { return last }\n"
	const (
		toZ = "package i\n\nimport \"example.com/order/z\"\n\nfunc init() { println(\"i\"); _ = z.Z }\n"
		z   = "package z\n\nimport \"example.com/order/p\"\n\nconst Z = p.P\n"
	)
	for _, c := range []struct{ name, i, p, z, want string }{
		{"i imports nothing", "package i\n\nfunc init() { println(\"i\") }\n", p, z, "i\nm\n"},
		{"i imports a package with nothing to start", "package i\n\nimport \"example.com/order/p\"\n\nfunc init() { println(\"i\"); _ = p.Last() }\n", p, z, "i\nm\n"},
		{"i imports a package whose map is filled at start", "package i\n\nimport \"example.com/order/p\"\n\nfunc init() { println(\"i\"); _ = p.Last() }\n", p + started, z, "m\ni\n"},
		{"i imports a package that imports one with nothing to start", toZ, p, z, "i\nm\n"},
		{"that package makes a map of its constants", toZ, p, z + "\nvar Table = map[string]int{\"one\": p.P}\n", "m\ni\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for name, text := range map[string]string{
				"go.mod":  "module example.com/order\n\ngo 1.27\n",
				"main.go": "package main\n\nimport (\n\t_ \"example.com/order/i\"\n\t_ \"example.com/order/m\"\n)\n\nfunc main() {}\n",
				"i/i.go":  c.i,
				"m/m.go":  "package m\n\nfunc init() { println(\"m\") }\n",
				"p/p.go":  c.p,
				"z/z.go":  c.z,
			} {
				file := filepath.Join(dir, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
					t.Fatalf("write the program: %v", err)
				}
				if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
					t.Fatalf("write the program: %v", err)
				}
			}
			run := exec.CommandContext(t.Context(), "go", "run", "-trimpath", ".")
			run.Dir = dir
			run.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off", "GOFLAGS=", "GOWORK=off", "GOTOOLCHAIN=local", "GODEBUG=")
			out, err := run.CombinedOutput()
			if got := string(out); err != nil || got != c.want {
				t.Errorf("the packages started as %q (%v), want %q", got, err, c.want)
			}
		})
	}
}

func TestTheLinkersKeyIsTheToolchainsSymbolPrefix(t *testing.T) {
	t.Parallel()
	// The outputs of objabi.PathToPrefix (cmd/internal/objabi/path.go).
	cases := map[string]string{
		"example.com/repo/libs/x":    "example.com/repo/libs/x",
		"example.com/repo/libs/x-y":  "example.com/repo/libs/x-y",
		"example.com/repo/libs/x.v2": "example.com/repo/libs/x%2ev2",
		"gopkg.in/yaml.v3":           "gopkg.in/yaml%2ev3",
		"example.com/a b/c%d":        "example.com/a%20b/c%25d",
		"example.com/q\"/é":          "example.com/q%22/%c3%a9",
	}
	for in, want := range cases {
		if got := testimpact.PathToPrefix(in); got != want {
			t.Errorf("PathToPrefix(%q) = %q, want %q", in, got, want)
		}
	}
}

// A new edge out of the importer vouches for nothing: the order check and
// the edge rule read the importer as the map's commit and the tree under
// test both have it (G0).
func TestANewEdgeOutOfTheImporterVouchesForNoOther(t *testing.T) {
	t.Parallel()
	// libs/q is linked and imported by no file of libs/i before; libs/f
	// imports it alone; libs/q sorts after libs/i, so its own edge is not
	// kept in order either.
	base := map[string]string{
		"libs/i/i.go": "package i\n\nimport _ \"example.com/repo/libs/k\"\n", "libs/k/k.go": "package k\n\nfunc init() { println() }\n",
		"libs/i/a.go": "package i\n", "libs/i/b.go": "package i\n", "libs/q/q.go": "package q\n\nimport _ \"math\"\n",
	}
	linked := []string{mp + "libs/i", mp + "libs/k", mp + "libs/q", "math"}
	const f = "package f\n\nimport _ \"example.com/repo/libs/q\"\n"
	cases := []struct {
		name    string
		updated map[string]string
		changes []string
		want    []string
	}{
		{"the file imports the new package's import too", map[string]string{"libs/f/f.go": f, "libs/i/a.go": importing(mp+"libs/f", mp+"libs/q")}, []string{"libs/i/a.go"}, every},
		{
			"two files of the importer import it for the first time",
			map[string]string{"libs/f/f.go": f, "libs/i/a.go": importing(mp + "libs/f"), "libs/i/b.go": importing(mp + "libs/q")},
			[]string{"libs/i/a.go", "libs/i/b.go"},
			every,
		},
		{
			"the file imports a linked package for the first time",
			map[string]string{"libs/f/f.go": "package f\n", "libs/i/a.go": importing(mp+"libs/f", mp+"libs/q")},
			[]string{"libs/i/a.go"},
			every,
		},
		{
			"another file of the importer imports it already",
			map[string]string{"libs/f/f.go": "package f\n", "libs/i/a.go": importing(mp+"libs/f", mp+"libs/q"), "libs/i/b.go": importing(mp + "libs/q")},
			[]string{"libs/i/a.go"},
			nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := maps.Clone(base)
			if c.name == "another file of the importer imports it already" {
				old["libs/i/b.go"] = importing(mp + "libs/q")
			}
			updated := maps.Clone(old)
			maps.Copy(updated, c.updated)
			var changes []testimpact.Change
			for _, file := range c.changes {
				changes = append(changes, testimpact.Change{Path: file, Status: 'M'})
			}
			got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, linked, changes)
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q (%q), want %q", got, reasonsOf(plan), c.want)
			}
		})
	}
}

// The order check and the edge rule speak for every edge out of the
// importer that the map's commit and the tree under test differ in, not
// only for the file that imports the new package: an edge another file of
// the importer gains or loses can move it in the order the packages start
// in too, and so can a file that comes with a link directive, which no rule
// reads in a file that came. A pick of every linker for the first-time
// import used to cover them all.
func TestAnEdgeAnotherFileOfTheImporterGainsOrLosesKeepsTheFirstTimeImportBroad(t *testing.T) {
	t.Parallel()
	const (
		z         = "package z\n\nimport _ \"math\"\n\nfunc init() { println() }\n"
		importsZ  = "package i\n\nimport _ \"example.com/repo/libs/z\"\n"
		linkname  = "package i\n\nimport _ \"unsafe\"\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n"
		gainsZ    = "libs/i/b.go also imports " + mp + "libs/z for the first time, and libs/i may then start at another point"
		gainsY    = "libs/i/b.go also imports " + mp + "libs/y for the first time, and libs/i may then start at another point"
		losesZ    = "libs/i/b.go no longer imports " + mp + "libs/z, which libs/i may then no longer wait for: it may start at another point, or a binary may no longer link " + mp + "libs/z"
		directive = " is new and has a //go:linkname directive, which no rule reads in a file that came"
	)
	// libs/z is linked, has an init function, sorts after every package
	// libs/i waits for, and no file of libs/i imports it on G0: an edge to
	// it neither is redundant nor keeps the order.
	base := startupTree()
	base["libs/i/i.go"] = "package i\n\nimport (\n\t_ \"unsafe\"\n\n\t\"example.com/repo/libs/k\"\n\t\"example.com/repo/libs/q\"\n)\n\nfunc I() int { return q.Const + k.K }\n"
	base["libs/i/b.go"] = "package i\n"
	base["libs/z/z.go"] = z
	base["libs/y/y.go"] = "package y\n\nfunc init() { println() }\n"
	base["libs/n/n.go"] = "package n\n"
	linked := append(slices.Clone(startupLinked), mp+"libs/n", mp+"libs/y", mp+"libs/z", "unsafe")
	cases := []struct {
		name         string
		old, updated map[string]string
		changes      []testimpact.Change
		since        []testimpact.Change
		why          string
	}{
		{
			"another file gains an edge to a linked package",
			nil,
			map[string]string{"libs/i/b.go": importsZ},
			[]testimpact.Change{{Path: "libs/i/a.go", Status: 'M'}, {Path: "libs/i/b.go", Status: 'M'}},
			nil, gainsZ,
		},
		{
			"another file gains an edge to a package with an init function and no import",
			nil,
			map[string]string{"libs/i/b.go": "package i\n\nimport _ \"example.com/repo/libs/y\"\n"},
			[]testimpact.Change{{Path: "libs/i/a.go", Status: 'M'}, {Path: "libs/i/b.go", Status: 'M'}},
			nil, gainsY,
		},
		{
			"another file gained the edge in a landing since the map's commit",
			nil,
			map[string]string{"libs/i/b.go": importsZ},
			[]testimpact.Change{{Path: "libs/i/a.go", Status: 'M'}},
			[]testimpact.Change{{Path: "libs/i/b.go", Status: 'M'}},
			gainsZ,
		},
		{
			"another file loses an edge",
			map[string]string{"libs/i/b.go": importsZ},
			map[string]string{"libs/i/b.go": "package i\n"},
			[]testimpact.Change{{Path: "libs/i/a.go", Status: 'M'}, {Path: "libs/i/b.go", Status: 'M'}},
			nil, losesZ,
		},
		{
			"another file with an edge goes",
			map[string]string{"libs/i/b.go": importsZ},
			map[string]string{"libs/i/b.go": ""},
			[]testimpact.Change{{Path: "libs/i/a.go", Status: 'M'}, {Path: "libs/i/b.go", Status: 'D'}},
			nil, losesZ,
		},
		{
			"another file comes with a link directive",
			nil,
			map[string]string{"libs/i/c.go": linkname},
			[]testimpact.Change{{Path: "libs/i/a.go", Status: 'M'}, {Path: "libs/i/c.go", Status: 'A'}},
			nil, "libs/i/c.go" + directive,
		},
		{
			"another file that is linked and not Go comes",
			nil,
			map[string]string{"libs/i/x.s": "TEXT ·X(SB),$0"},
			[]testimpact.Change{{Path: "libs/i/a.go", Status: 'M'}, {Path: "libs/i/x.s", Status: 'A'}},
			nil, "libs/i/x.s is linked but not Go, and differs from the map's commit",
		},
		{
			"the file comes with a link directive",
			map[string]string{"libs/i/a.go": ""},
			map[string]string{"libs/i/a.go": "package i\n\nimport (\n\t_ \"unsafe\"\n\n\t_ \"" + mp + "libs/f\"\n)\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n"},
			[]testimpact.Change{{Path: "libs/i/a.go", Status: 'A'}},
			nil, "libs/i/a.go" + directive,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := maps.Clone(base)
			maps.Copy(old, c.old)
			updated := maps.Clone(old)
			updated["libs/f/f.go"] = "package f\n"
			updated["libs/i/a.go"] = importing(mp + "libs/f")
			maps.Copy(updated, c.updated)
			for _, tree := range []map[string]string{old, updated} {
				maps.DeleteFunc(tree, func(_, body string) bool { return body == "" })
			}
			got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, linked, c.changes, c.since...)
			if !slices.Equal(got, every) {
				t.Fatalf("picked %q (%q), want %q", got, reasonsOf(plan), every)
			}
			want := "its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/a.go: " + c.why
			if all := allOf(plan, "e2e/b TestC"); !slices.Contains(all, want) {
				t.Errorf("TestC's reasons %q, want %q among them", all, want)
			}
		})
	}
	// The controls: an edge one file loses that another file of the
	// importer keeps on G0 moves nothing, and neither does one a file gains
	// to a package without an inittask.
	old := maps.Clone(base)
	old["libs/i/b.go"], old["libs/i/c.go"] = importsZ, importsZ
	updated := maps.Clone(old)
	updated["libs/f/f.go"] = "package f\n"
	updated["libs/i/a.go"] = importing(mp + "libs/f")
	updated["libs/i/b.go"] = "package i\n"
	changes := []testimpact.Change{{Path: "libs/i/a.go", Status: 'M'}, {Path: "libs/i/b.go", Status: 'M'}}
	if got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, linked, changes); len(got) != 0 {
		t.Errorf("an edge another file keeps: picked %q (%q), want none", got, reasonsOf(plan))
	}
	updated["libs/i/b.go"] = "package i\n\nimport _ \"example.com/repo/libs/n\"\n"
	if got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, linked, changes); len(got) != 0 {
		t.Errorf("an edge to a package without an inittask: picked %q (%q), want none", got, reasonsOf(plan))
	}
}

// A first-time import that landed since the map's commit makes the records
// of the binaries that link the importer older than their code only when
// what it links anew may act at start.
func TestAQuietFirstTimeImportSinceTheMapMakesNoRecordStale(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	for _, init := range []bool{false, true} {
		f := "package f\n\nconst F = 1\n"
		if init {
			f += "\nfunc init() {}\n"
		}
		src, _ := firstImport(map[string]string{"libs/f/f.go": f}, mp+"libs/f")
		src.updated[olderProbe] = "CREATE TABLE marks (id int PRIMARY KEY);\n"
		got, plan := startupPicks(t, cfg, src, startupLinked, []testimpact.Change{{Path: olderProbe, Status: 'A'}}, testimpact.Change{Path: "libs/i/a.go", Status: 'M'})
		var want []string
		if init {
			want = every
		}
		if !slices.Equal(got, want) {
			t.Errorf("an init function in libs/f %v: picked %q (%q), want %q", init, got, reasonsOf(plan), want)
		}
		if inner := "its binary links the package libs/i, which imports " + mp + "libs/f for the first time in libs/i/a.go: libs/f/f.go has an init function"; init && len(got) > 0 &&
			!strings.HasPrefix(reasonsOf(plan)[0], "its record is older than the code it runs ("+inner+", since the map's commit), and the change touches "+olderProbe+", which reaches a test by what its record says it used of its database") {
			t.Errorf("reason %q, want the stale reason around %q", reasonsOf(plan)[0], inner)
		}
	}
	// One whose only start work is a listed call makes no other record older
	// than that of the test each binary shows it by.
	src, _ := listedCall("libs/f", "package f\n\nimport \"regexp\"\n\nvar shape = regexp.MustCompile(\"^a$\")\n", nil)
	src.updated[olderProbe] = "CREATE TABLE marks (id int PRIMARY KEY);\n"
	got, plan := startupPicks(t, cfg, src, listedLinked, []testimpact.Change{{Path: olderProbe, Status: 'A'}}, testimpact.Change{Path: "libs/i/a.go", Status: 'M'})
	if want := []string{"e2e/a TestB", "e2e/b TestC"}; !slices.Equal(got, want) {
		t.Errorf("a listed call in libs/f: picked %q (%q), want %q", got, reasonsOf(plan), want)
	}
}

// The registry cases: libs/i, which both binaries link, registers a pass of
// libs/x into libs/rules/api's registry from an init function.

// reader is the registry's one reader.
const reader = "libs/rules/api/hook.go#RegisteredHooks"

// registryMap: five recorded tests of two binaries, both of which link
// libs/i, what it imports, libs/rules/api and libs/z.
//
//	e2e/a TestA  executed the reader and libs/i/w.go init, 30 ms
//	e2e/a TestB  20 ms: the cheapest of e2e/a
//	e2e/a TestD  executed libs/rules/api/hook.go PassRunner, 25 ms
//	e2e/b TestC  10 ms: the cheapest of e2e/b
//	e2e/b TestE  40 ms
func registryMap(t *testing.T, readerHeld, sometimes bool) *testimpact.Map {
	t.Helper()
	rec := func(pkg, name string, millis int64, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: millis}, Funcs: funcs}
	}
	first := []string{"libs/i/w.go#init"}
	if readerHeld {
		first = append(first, reader)
	}
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		rec("e2e/a", "TestA", 30, first...),
		rec("e2e/a", "TestB", 20),
		rec("e2e/a", "TestD", 25, "libs/rules/api/hook.go#PassRunner"),
		rec("e2e/b", "TestC", 10),
		rec("e2e/b", "TestE", 40),
	}, nil)
	linked := []string{mp + "libs/i", mp + "libs/k", mp + "libs/x", mp + "libs/rules/api", mp + "libs/z", "embed", "slices", "sync"}
	m.SetLinked(map[string][]string{"e2e/a": linked, "e2e/b": linked})
	if sometimes {
		m.Sometimes = []int{slices.Index(m.Funcs, reader)}
	}
	return m
}

// narrowed are the picks of a registry-only init function: the reader's
// test and the cheapest test of each binary.
var narrowed = []string{"e2e/a TestA", "e2e/a TestB", "e2e/b TestC"}

// everyRegistryTest is each test of registryMap.
var everyRegistryTest = []string{"e2e/a TestA", "e2e/a TestB", "e2e/a TestD", "e2e/b TestC", "e2e/b TestE"}

// registryTree is the map's commit: libs/i imports libs/rules/api, libs/k,
// whose init function gives libs/i an inittask, and libs/x; files of
// extra are added or replaced.
func registryTree(extra map[string]string) map[string]string {
	tree := map[string]string{
		"libs/i/i.go": "package i\n\nimport (\n\t_ \"embed\"\n\n\t\"example.com/repo/libs/k\"\n\trunapi \"example.com/repo/libs/rules/api\"\n" +
			"\t\"example.com/repo/libs/x\"\n)\n\nfunc I() int { return k.K + len(runapi.RegisteredHooks()) + x.Interval }\n",
		"libs/k/k.go": "package k\n\nconst K = 1\n\nfunc init() { println() }\n",
		"libs/x/x.go": "package x\n\nconst Name = \"x\"\n\nconst Interval = 60\n\nfunc New() {}\n",
		"libs/rules/api/hook.go": "package api\n\nimport (\n\t\"slices\"\n\t\"sync\"\n)\n\nvar registeredHooks struct {\n\tmu   sync.Mutex\n\tlist []string\n}\n\n" +
			"func RegisterHook(name string, interval int, f func()) { registerHook(name) }\n\nfunc RegisterClosingHook(name string, interval int, f func()) { registerHook(name) }\n\n" +
			"func registerHook(name string) {\n\tregisteredHooks.mu.Lock()\n\tdefer registeredHooks.mu.Unlock()\n\tregisteredHooks.list = append(registeredHooks.list, name)\n}\n\n" +
			"func RegisteredHooks() []string {\n\tregisteredHooks.mu.Lock()\n\tdefer registeredHooks.mu.Unlock()\n\treturn slices.Clone(registeredHooks.list)\n}\n\nfunc PassRunner() {}\n",
	}
	maps.Copy(tree, extra)
	return tree
}

// registering is libs/i/w.go: the imports of libs/rules/api as runapi and of
// libs/x, those of more, the declarations decls, and an init function of
// the statements body.
func registering(more, decls, body string) string {
	return "package i\n\nimport (\n\trunapi \"example.com/repo/libs/rules/api\"\n\t\"example.com/repo/libs/x\"\n" + more + ")\n\n" + decls +
		"func init() {\n" + body + "}\n"
}

// pass is a registration of libs/x's pass.
const pass = "\trunapi.RegisterHook(x.Name, x.Interval, x.New)\n"

// registryPicks selects over m for the change of the files of changes
// from old to updated, and of since if any.
func registryPicks(t *testing.T, m *testimpact.Map, old, updated map[string]string, changes []testimpact.Change, since ...testimpact.Change) ([]string, testimpact.Plan) {
	t.Helper()
	plan := selectPlan(t, testimpact.Input{Config: exampleConfig(t),
		Map: m, Tests: map[string][]string{"e2e/a": {"TestA", "TestB", "TestD"}, "e2e/b": {"TestC", "TestE"}},
		Source: source{old: old, updated: updated}, Changes: changes, Since: since,
	})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("plan of every test: %q", plan.Full)
	}
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Package+" "+pick.Name)
	}
	return got, plan
}

// allOf returns every reason of the pick of a test, through the plan's
// reasons.
func allOf(plan testimpact.Plan, test string) []string {
	var all []string
	for _, pick := range plan.Picks {
		if pick.Package+" "+pick.Name == test {
			for _, at := range pick.All {
				all = append(all, plan.PickReasons[at])
			}
		}
	}
	return all
}

func TestAnInitFunctionThatOnlyRegistersAPassPicksTheReadersAndOneProbePerBinary(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		old, updated map[string]string
		file         string
		status       byte
		sometimes    bool
		want         []string
	}{
		{"a new file", nil, map[string]string{"libs/i/w.go": registering("", "", pass)}, "libs/i/w.go", 'A', false, narrowed},
		{"a closing pass", nil, map[string]string{"libs/i/w.go": registering("", "", "\trunapi.RegisterClosingHook(x.Name, x.Interval, x.New)\n")}, "libs/i/w.go", 'A', false, narrowed},
		{
			"through the import's own name", nil,
			map[string]string{"libs/i/w.go": "package i\n\nimport (\n\t\"example.com/repo/libs/rules/api\"\n\t\"example.com/repo/libs/x\"\n)\n\nfunc init() { api.RegisterHook(x.Name, x.Interval, x.New) }\n"},
			"libs/i/w.go", 'A', false, narrowed,
		},
		{
			"bare in the registry's own package",
			map[string]string{"libs/rules/api/kinds.go": "package api\n\nfunc init() { println() }\n"},
			map[string]string{"libs/rules/api/w.go": "package api\n\nfunc init() { RegisterHook(\"own\", 60, PassRunner) }\n"},
			"libs/rules/api/w.go", 'A', false, narrowed,
		},
		{"a function literal", nil, map[string]string{"libs/i/w.go": registering("", "", "\trunapi.RegisterHook(\"n\", 2*x.Interval, func() {})\n")}, "libs/i/w.go", 'A', false, narrowed},
		{
			"a reader executed only sometimes", nil,
			map[string]string{"libs/i/w.go": registering("", "", pass)},
			"libs/i/w.go", 'A', true,
			[]string{"e2e/a TestA", "e2e/a TestB", "e2e/a TestD", "e2e/b TestC"},
		},
		{
			"an argument that changes",
			map[string]string{"libs/i/w.go": registering("", "", pass)},
			map[string]string{"libs/i/w.go": registering("", "", "\trunapi.RegisterHook(x.Name, 2*x.Interval, x.New)\n")},
			"libs/i/w.go", 'M', false, narrowed,
		},
		{
			"a call that goes",
			map[string]string{"libs/i/w.go": registering("", "", pass+"\trunapi.RegisterClosingHook(\"closing\", x.Interval, x.New)\n")},
			map[string]string{"libs/i/w.go": registering("", "", pass)},
			"libs/i/w.go", 'M', false, narrowed,
		},
		{
			"a new file with an embed pattern alone", nil,
			map[string]string{"libs/i/w.go": registering("\t_ \"embed\"\n", "//go:embed w.go\nvar self string\n\n", pass)},
			"libs/i/w.go", 'A', false, narrowed,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := registryTree(c.old)
			updated := maps.Clone(old)
			maps.Copy(updated, c.updated)
			got, plan := registryPicks(t, registryMap(t, true, c.sometimes), old, updated, []testimpact.Change{{Path: c.file, Status: c.status}})
			if !slices.Equal(got, c.want) {
				t.Fatalf("picked %q (%q), want %q", got, reasonsOf(plan), c.want)
			}
			wantReader := "executed libs/rules/api/hook.go RegisteredHooks, the one reader of registeredHooks, into which the init function of " + c.file + ", new or changed, only registers"
			if all := allOf(plan, "e2e/a TestA"); !slices.Contains(all, wantReader) {
				t.Errorf("TestA's reasons %q, want %q among them", all, wantReader)
			}
			probe := "the cheapest test of its binary, which links the package " + dirOf(c.file) + ": the init function of " + c.file + ", new or changed, runs when the binary starts, and a failure there fails every test of the binary alike"
			if all := allOf(plan, "e2e/b TestC"); !slices.Equal(all, []string{probe}) {
				t.Errorf("TestC's reasons %q, want %q", all, []string{probe})
			}
		})
	}
}

// dirOf is the directory of a file.
func dirOf(file string) string { return file[:strings.LastIndexByte(file, '/')] }

// The start probe is the cheapest test of its binary by its recorded time,
// then by its name, among the tests that passed when recorded and did not
// skip themselves.
func TestTheStartProbeIsTheCheapestPassedTestOfItsBinary(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	rec := func(name string, millis int64, passed bool, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: passed, Millis: millis}, Funcs: funcs}
	}
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		rec("TestA", 30, true, reader), rec("TestFailed", 5, false), rec("TestTieB", 20, true), rec("TestTieA", 20, true), rec("TestSlow", 90, true),
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestSkipped", Passed: true, Skipped: true, Millis: 1}},
	}, nil)
	linked := []string{mp + "libs/i", mp + "libs/k", mp + "libs/x", mp + "libs/rules/api", "embed", "slices", "sync"}
	m.SetLinked(map[string][]string{"e2e/a": linked})
	old := registryTree(nil)
	updated := registryTree(map[string]string{"libs/i/w.go": registering("", "", pass)})
	plan := selectPlan(t, testimpact.Input{Config: cfg,
		Map: m, Tests: map[string][]string{"e2e/a": {"TestA", "TestFailed", "TestSkipped", "TestSlow", "TestTieA", "TestTieB"}},
		Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: "libs/i/w.go", Status: 'A'}},
	})
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Name+": "+pick.Reason)
	}
	want := []string{
		"TestA: executed libs/rules/api/hook.go RegisteredHooks, the one reader of registeredHooks, into which the init function of libs/i/w.go, new or changed, only registers",
		"TestFailed: it failed when it was recorded, so what it executes is not known",
		"TestSkipped: it skipped itself when it was recorded, so what it executes is not known",
		"TestTieA: the cheapest test of its binary, which links the package libs/i: the init function of libs/i/w.go, new or changed, runs when the binary starts, and a failure there fails every test of the binary alike",
	}
	if !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q", got, want)
	}
}

func TestAnInitFunctionThatDoesMoreThanRegisterPicksEveryLinker(t *testing.T) {
	t.Parallel()
	const (
		newInit = "its binary links the package libs/i, which gets a new init function in libs/i/w.go"
		changed = "its binary links the package libs/i, whose init function in libs/i/w.go changed or went and does more than register into a listed registry"
		d10     = "its binary links the package libs/i, whose file libs/i/w.go has an init function and an import that went, changed or takes a predeclared name"
	)
	registered := registering("", "", pass)
	cases := []struct {
		name         string
		old, updated map[string]string
		status       byte
		readerHeld   bool
		reason       string
	}{
		{"an argument that calls", nil, map[string]string{"libs/i/w.go": registering("", "func name() string { return \"n\" }\n\n", "\trunapi.RegisterHook(name(), x.Interval, x.New)\n")}, 'A', true, newInit},
		{"an argument that receives", nil, map[string]string{"libs/i/w.go": registering("", "var ch chan string\n\n", "\trunapi.RegisterHook(<-ch, x.Interval, x.New)\n")}, 'A', true, newInit},
		{"a second statement", nil, map[string]string{"libs/i/w.go": registering("", "", pass+"\tprintln(\"registered\")\n")}, 'A', true, newInit},
		{"a goroutine", nil, map[string]string{"libs/i/w.go": registering("", "", pass+"\tgo x.New()\n")}, 'A', true, newInit},
		{
			"a writer the table does not list", nil,
			map[string]string{"libs/i/w.go": registering("\t\"example.com/repo/apps/fleetd/boot\"\n", "", "\tboot.RegisterVerbs(x.New)\n")},
			'A', true, newInit,
		},
		{
			"a writer that reads its caller's file", nil,
			map[string]string{"libs/i/w.go": registering("\t\"example.com/repo/apps/fleetd/boot\"\n", "", "\tboot.RegisterBrowserScreen(x.New)\n")},
			'A', true, newInit,
		},
		{
			"a live initialiser that goes",
			map[string]string{"libs/i/w.go": "package i\n\nimport \"expvar\"\n\nvar _ = expvar.NewInt(\"x\")\n"},
			map[string]string{"libs/i/w.go": registered},
			'M', true,
			"its binary links the package libs/i, and the initialiser of _ in libs/i/w.go changed or is new, and the old initialiser of _ is not pure: it calls expvar.NewInt, which is not known to act on its arguments alone",
		},
		{
			"an initialiser that stops calling",
			map[string]string{"libs/i/w.go": "package i\n\nvar n = compute()\n\nfunc compute() int {\n\tprintln(\"computed\")\n\treturn 5\n}\n"},
			map[string]string{"libs/i/w.go": registering("", "var n = 5\n\nfunc compute() int {\n\tprintln(\"computed\")\n\treturn 5\n}\n\n", pass)},
			'M', true,
			"its binary links the package libs/i, and the initialiser of n in libs/i/w.go changed or is new, and the old initialiser of n is not pure: it calls compute, which is not known to act on its arguments alone",
		},
		{
			// The rule Live judges by inert and lets a field read through a
			// nil pointer pass; the narrowing judges by inertStrict.
			"a new initialiser that may fail beside the registration", nil,
			map[string]string{"libs/i/w.go": registering("", "type T struct{ F int }\n\nvar p *T\n\nvar y = p.F\n\n", pass)},
			'A', true, newInit,
		},
		{
			"an initialiser that may fail beside a changed registration",
			map[string]string{"libs/i/w.go": registered},
			map[string]string{"libs/i/w.go": registering("", "var a, b int\n\nvar d = a / b\n\n", "\trunapi.RegisterClosingHook(x.Name, x.Interval, x.New)\n")},
			'M', true, changed,
		},
		{
			"a build constraint that changes",
			map[string]string{"libs/i/w.go": "//go:build linux\n\npackage i\n"},
			map[string]string{"libs/i/w.go": "//go:build !windows\n\n" + registered},
			'M', true,
			"its binary links the package libs/i, and a //go: directive of libs/i/w.go changed",
		},
		{"a new file with a build constraint", nil, map[string]string{"libs/i/w.go": "//go:build linux\n\n" + registered}, 'A', true, newInit},
		{
			"an import that goes",
			map[string]string{"libs/i/w.go": "package i\n\nimport _ \"example.com/repo/libs/k\"\n"},
			map[string]string{"libs/i/w.go": registered},
			'M', true, d10,
		},
		{
			"the only other init function in one build",
			map[string]string{"libs/k/k.go": "package k\n\nconst K = 1\n", "libs/k/k_linux.go": "//go:build linux\n\npackage k\n\nfunc init() { println() }\n"},
			map[string]string{"libs/i/w.go": registered},
			'A', true, newInit,
		},
		{
			"the only other init function under a tag",
			map[string]string{"libs/k/k.go": "package k\n\nconst K = 1\n", "libs/k/norace.go": "//go:build !race\n\npackage k\n\nfunc init() { println() }\n"},
			map[string]string{"libs/i/w.go": registered},
			'A', true, newInit,
		},
		{
			"the first edge of the package to the registry",
			map[string]string{"libs/i/i.go": "package i\n\nimport (\n\t\"example.com/repo/libs/k\"\n\t\"example.com/repo/libs/x\"\n)\n\nfunc I() int { return k.K + x.Interval }\n"},
			map[string]string{"libs/i/w.go": registered},
			'A', true, newInit,
		},
		{
			"a reader the map does not hold", nil,
			map[string]string{"libs/i/w.go": registered},
			'A', false,
			"its binary links the package libs/i, whose init function in libs/i/w.go registers into registeredHooks, whose reader " + reader + " the map does not hold",
		},
		{"an index", nil, map[string]string{"libs/i/w.go": registering("", "var names = []string{\"n\"}\n\n", "\trunapi.RegisterHook(names[0], x.Interval, x.New)\n")}, 'A', true, newInit},
		{"a dereference", nil, map[string]string{"libs/i/w.go": registering("", "var p *string\n\n", "\trunapi.RegisterHook(*p, x.Interval, x.New)\n")}, 'A', true, newInit},
		{"a division", nil, map[string]string{"libs/i/w.go": registering("", "var a, b int\n\n", "\trunapi.RegisterHook(x.Name, a/b, x.New)\n")}, 'A', true, newInit},
		{"a field of a variable", nil, map[string]string{"libs/i/w.go": registering("", "var v struct{ f string }\n\n", "\trunapi.RegisterHook(v.f, x.Interval, x.New)\n")}, 'A', true, newInit},
		{"a composite literal", nil, map[string]string{"libs/i/w.go": registering("", "type T struct{ N int }\n\n", "\trunapi.RegisterHook(x.Name, T{N: 1}.N, x.New)\n")}, 'A', true, newInit},
		{
			"a registry-only init function that does more now",
			map[string]string{"libs/i/w.go": registered},
			map[string]string{"libs/i/w.go": registering("", "", pass+"\tprintln(\"registered\")\n")},
			'M', true, changed,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := registryTree(c.old)
			updated := maps.Clone(old)
			maps.Copy(updated, c.updated)
			got, plan := registryPicks(t, registryMap(t, c.readerHeld, false), old, updated, []testimpact.Change{{Path: "libs/i/w.go", Status: c.status}})
			if !slices.Equal(got, everyRegistryTest) {
				t.Fatalf("picked %q (%q), want %q", got, reasonsOf(plan), everyRegistryTest)
			}
			// TestC executed nothing of the file: what picks it is the
			// startup rule alone, which a record without the init function
			// cannot escape.
			if all := allOf(plan, "e2e/b TestC"); !slices.Contains(all, c.reason) {
				t.Errorf("TestC's reasons %q, want %q among them", all, c.reason)
			}
		})
	}
}

// An edge another file of the package gains or loses since the map's
// commit can move the package in the order the packages start in: the
// registry-only init function no longer speaks for the whole change, and
// every linker runs, as for any new init function.
func TestAnEdgeAnotherFileOfThePackageGainsOrLosesKeepsARegistryInitBroad(t *testing.T) {
	t.Parallel()
	const newInit = "its binary links the package libs/i, which gets a new init function in libs/i/w.go"
	// libs/z is linked and sorts after every package libs/i waits for.
	importsZ := "package i\n\nimport _ \"example.com/repo/libs/z\"\n"
	for _, c := range []struct {
		name   string
		before string
		after  string
	}{
		{"another file gains an edge", "package i\n", importsZ},
		{"another file loses an edge", importsZ, "package i\n"},
	} {
		old := registryTree(map[string]string{"libs/z/z.go": "package z\n" + started, "libs/i/c.go": c.before})
		updated := maps.Clone(old)
		updated["libs/i/w.go"] = registering("", "", pass)
		updated["libs/i/c.go"] = c.after
		got, plan := registryPicks(t, registryMap(t, true, false), old, updated,
			[]testimpact.Change{{Path: "libs/i/c.go", Status: 'M'}, {Path: "libs/i/w.go", Status: 'A'}})
		if !slices.Equal(got, everyRegistryTest) || !slices.Contains(allOf(plan, "e2e/b TestC"), newInit) {
			t.Errorf("%s: picked %q, TestC for %q; want %q, TestC for %q", c.name, got, allOf(plan, "e2e/b TestC"), everyRegistryTest, newInit)
		}
	}
}

// A package proves it had an inittask only by an init function of a file
// that has one in the map's commit too: two files that each gain an init
// function do not vouch for each other.
func TestTwoFilesThatEachGainARegistryInitDoNotVouchForEachOther(t *testing.T) {
	t.Parallel()
	const plain = "package i\n\nimport (\n\trunapi \"example.com/repo/libs/rules/api\"\n\t\"example.com/repo/libs/x\"\n)\n\nvar _ = runapi.RegisteredHooks\n\nvar _ = x.New\n"
	old := registryTree(map[string]string{"libs/k/k.go": "package k\n\nconst K = 1\n", "libs/i/v.go": plain, "libs/i/w.go": plain})
	updated := maps.Clone(old)
	updated["libs/i/v.go"] = registering("", "var _ = runapi.RegisteredHooks\n\nvar _ = x.New\n\n", pass)
	updated["libs/i/w.go"] = registering("", "var _ = runapi.RegisteredHooks\n\nvar _ = x.New\n\n", pass)
	got, plan := registryPicks(t, registryMap(t, true, false), old, updated,
		[]testimpact.Change{{Path: "libs/i/v.go", Status: 'M'}, {Path: "libs/i/w.go", Status: 'M'}})
	want := "its binary links the package libs/i, which gets a new init function in libs/i/w.go"
	if !slices.Equal(got, everyRegistryTest) || !slices.Contains(allOf(plan, "e2e/b TestC"), want) {
		t.Errorf("picked %q, TestC for %q; want %q, TestC for %q", got, allOf(plan, "e2e/b TestC"), everyRegistryTest, want)
	}
}

// The compiler drops an init function whose body comes to nothing: such a
// function gives its package no inittask, and proves none, for the order
// check of a first-time import (b′) or for the package of a registry-only
// init function.
func TestAnInitFunctionTheCompilerDropsProvesNoInittask(t *testing.T) {
	t.Parallel()
	for _, body := range []string{"{}", "{ if false { println() } }", "{\n\tconst c = 1\n}"} {
		k := "package k\n\nconst K = 1\n\nfunc init() " + body + "\n"
		src, changes := firstImport(map[string]string{"libs/f/f.go": "package f\n" + started}, mp+"libs/f")
		src.old["libs/k/k.go"], src.updated["libs/k/k.go"] = k, k
		got, plan := startupPicks(t, fixtureConfig(t), src, startupLinked, changes)
		const why = ": the packages may start in another order: no package that libs/i waits for starts after libs/f in the linker's order"
		if !slices.Equal(got, every) || !strings.Contains(reasonsOf(plan)[0], why) {
			t.Errorf("a first-time import beside init %s: picked %q (%q), want %q for the order", body, got, reasonsOf(plan), every)
		}

		old := registryTree(map[string]string{"libs/k/k.go": k})
		updated := maps.Clone(old)
		updated["libs/i/w.go"] = registering("", "", pass)
		got, plan = registryPicks(t, registryMap(t, true, false), old, updated, []testimpact.Change{{Path: "libs/i/w.go", Status: 'A'}})
		if want := "its binary links the package libs/i, which gets a new init function in libs/i/w.go"; !slices.Equal(got, everyRegistryTest) || !slices.Contains(allOf(plan, "e2e/b TestC"), want) {
			t.Errorf("a registry init beside init %s: picked %q, TestC for %q; want %q, TestC for %q", body, got, allOf(plan, "e2e/b TestC"), everyRegistryTest, want)
		}
	}
}

// A file whose init function landed narrowed, so that only some records
// hold it, still reaches every linker when one of its imports goes or is
// swapped under its name (D10).
func TestAnImportThatGoesFromAFileWithAnInitFunctionPicksEveryLinker(t *testing.T) {
	t.Parallel()
	const d10 = "its binary links the package libs/i, whose file libs/i/w.go has an init function and an import that went, changed or takes a predeclared name"
	before := registering("\t_ \"example.com/repo/libs/k\"\n", "", pass)
	for _, after := range []string{
		registering("", "", pass),
		strings.Replace(before, "\t\"example.com/repo/libs/x\"\n", "\tx \"example.com/repo/libs/k\"\n", 1),
	} {
		old := registryTree(map[string]string{"libs/i/w.go": before})
		updated := maps.Clone(old)
		updated["libs/i/w.go"] = after
		got, plan := registryPicks(t, registryMap(t, true, false), old, updated, []testimpact.Change{{Path: "libs/i/w.go", Status: 'M'}})
		if !slices.Equal(got, everyRegistryTest) || !slices.Contains(allOf(plan, "e2e/b TestC"), d10) {
			t.Errorf("picked %q, TestC for %q; want %q, TestC for %q", got, allOf(plan, "e2e/b TestC"), everyRegistryTest, d10)
		}
	}
}

// An init function that landed since the map's commit makes older only the
// records of the tests it would pick itself.
func TestARegistryInitSinceTheMapMakesOnlyItsReadersAndProbesStale(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		body string
		want []string
	}{
		{pass, narrowed},
		{pass + "\tprintln(\"registered\")\n", everyRegistryTest},
	} {
		old := registryTree(nil)
		updated := registryTree(map[string]string{"libs/i/w.go": registering("", "", c.body), olderProbe: "CREATE TABLE marks (id int PRIMARY KEY);\n"})
		got, plan := registryPicks(t, registryMap(t, true, false), old, updated,
			[]testimpact.Change{{Path: olderProbe, Status: 'A'}}, testimpact.Change{Path: "libs/i/w.go", Status: 'A'})
		if !slices.Equal(got, c.want) {
			t.Errorf("init function %q since the map: picked %q (%q), want %q", c.body, got, reasonsOf(plan), c.want)
		}
	}
}

// An edge to a package the binaries link already keeps the order by what
// the package imports, whatever it does at start: its init function runs
// already.
func TestANewEdgeToALinkedPackageWithAnInitFunctionCanKeepTheOrder(t *testing.T) {
	t.Parallel()
	old := startupTree()
	old["libs/c/c.go"] = "package c\n\nfunc init() { println() }\n"
	updated := maps.Clone(old)
	updated["libs/f/f.go"] = "package f\n"
	updated["libs/i/a.go"] = importing(mp+"libs/f", mp+"libs/c")
	linked := append(slices.Clone(startupLinked), mp+"libs/c")
	if got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, linked, []testimpact.Change{{Path: "libs/i/a.go", Status: 'M'}}); len(got) != 0 {
		t.Errorf("picked %q (%q), want none: libs/c sorts before libs/i and imports nothing", got, reasonsOf(plan))
	}
}

// A reader the map holds as a function that no test executed is one whose
// tests cannot be found either (D12).
func TestAReaderNoTestExecutedPicksEveryLinker(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	m := testimpact.Build("c0", "e2e", []string{reader}, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestA", Passed: true, Millis: 30}, Funcs: []string{"libs/i/i.go#I"}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestB", Passed: true, Millis: 20}},
		{Test: testimpact.Test{Package: "e2e/b", Name: "TestC", Passed: true, Millis: 10}},
	}, nil)
	linked := []string{mp + "libs/i", mp + "libs/k", mp + "libs/x", mp + "libs/rules/api", "embed", "slices", "sync"}
	m.SetLinked(map[string][]string{"e2e/a": linked, "e2e/b": linked})
	old := registryTree(nil)
	updated := registryTree(map[string]string{"libs/i/w.go": registering("", "", pass)})
	plan := selectPlan(t, testimpact.Input{Config: cfg,
		Map: m, Tests: map[string][]string{"e2e/a": {"TestA", "TestB"}, "e2e/b": {"TestC"}},
		Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: "libs/i/w.go", Status: 'A'}},
	})
	want := "its binary links the package libs/i, whose init function in libs/i/w.go registers into registeredHooks, whose reader " + reader + " the map does not hold"
	if got := reasonsOf(plan); !slices.Equal(got, []string{want, want, want}) {
		t.Errorf("reasons %q, want %q for each of the three tests", got, want)
	}
}
