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

// The cases of this file are the ways a review of the selector found a
// reached test left out. Each names the test that must run.

func (s source) TestFiles(dir string) []string {
	var files []string
	for file := range s.updated {
		if strings.HasPrefix(file, dir+"/") && !strings.Contains(file[len(dir)+1:], "/") && strings.HasSuffix(file, "_test.go") {
			files = append(files, file)
		}
	}
	slices.Sort(files)
	return files
}

// Files lists the files of the tree under test directly in dir
// (testimpact.DirSource).
func (s source) Files(dir string) []string {
	var files []string
	for file := range s.updated {
		if strings.HasPrefix(file, dir+"/") && !strings.Contains(file[len(dir)+1:], "/") {
			files = append(files, file)
		}
	}
	slices.Sort(files)
	return files
}

// reachFixture: three recorded tests.
//
//	e2e/host TestHold   executed libs/p (F, UseB, UseT), the helpers' Boot and db's Migrations; its test file names helpers.Rows
//	e2e/team TestTask   executed libs/q's Read, which reads a field of a libs/p value it gets from libs/r; its binary links libs/p without executing it
//	e2e/team TestOther  executed nothing of these, in the same binary as TestTask
func reachFixture() (*testimpact.Map, map[string][]string, map[string]string) {
	rec := func(pkg, name string, funcs []string, read ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Read: read}, Funcs: funcs}
	}
	m := testimpact.Build("c0", "e2e", []string{"libs/p/a.go#Unused"}, []testimpact.Recorded{
		rec("e2e/host", "TestHold", []string{"libs/p/a.go#F", "libs/p/a.go#UseB", "libs/p/a.go#double", "libs/p/t.go#UseT", "e2e/helpers/h.go#Boot", "db/embed.go#Migrations", "e2e/markers/m.go#Load"}, "schemas/"),
		rec("e2e/team", "TestTask", []string{"libs/q/q.go#Read"}),
		rec("e2e/team", "TestOther", []string{"libs/z/z.go#Z"}),
	}, map[string]testimpact.Package{
		"e2e/host":    {Imports: []string{"e2e/helpers", "libs/p", "db"}},
		"e2e/team":    {Imports: []string{"libs/q", "libs/z"}},
		"e2e/helpers": {},
		"libs/q":      {Imports: []string{"libs/r"}},
		"libs/r":      {Imports: []string{"libs/p"}},
		"libs/p":      {},
		"libs/z":      {},
		"db":          {Embeds: []string{"db/migrations/archive/0001.sql"}},
		"e2e/markers": {Patterns: []string{"all:*"}},
	})
	tests := map[string][]string{"e2e/host": {"TestHold"}, "e2e/team": {"TestOther", "TestTask"}}
	tree := map[string]string{
		"libs/p/a.go": "package p\n\nimport \"text/template\"\n\nconst (\n\tA = iota + 1\n\tB\n\tC\n)\n\nconst D = A + 1\n\nvar V = A * 2\n\n" +
			"var W = double(A)\n\nvar doubled int\n\nfunc double(n int) int {\n\tdoubled++\n\treturn n * 2\n}\n\n" +
			"func F() int { template.New(\"\"); return V }\n\nfunc UseB() int { return B + D }\n\nfunc Unused() {}\n",
		"libs/p/t.go":           "package p\n\ntype Base struct{}\n\ntype T struct {\n\tBase\n\tField int\n\tOther int\n}\n\nfunc UseT() T { return T{} }\n",
		"libs/p/t_windows.go":   "//go:build windows\n\npackage p\n\nimport _ \"example.com/driver\"\n",
		"e2e/markers/m.go":      "package markers\n\nfunc Load() {}\n",
		"libs/p/e.go":           "//go:build linux\n\npackage p\n\nimport \"embed\"\n\n//go:embed a/*.sql\nvar files embed.FS\n",
		"libs/q/q.go":           "package q\n\nimport \"example.com/repo/libs/r\"\n\nfunc Read() int { return r.Get().Field }\n",
		"libs/r/r.go":           "package r\n\nimport \"example.com/repo/libs/p\"\n\nfunc Get() p.T { return p.T{} }\n",
		"e2e/helpers/h.go":      "package helpers\n\nconst Rows = 3\n\nfunc Boot() {}\n",
		"e2e/host/host_test.go": "package host\n\nimport \"example.com/repo/e2e/helpers\"\n\nfunc TestHold(t *testing.T) { helpers.Boot(); _ = helpers.Rows }\n",
		"e2e/team/team_test.go": "package team\n\nfunc TestTask(t *testing.T) {}\n\nfunc TestOther(t *testing.T) {}\n",
		// Shaped like libs/lantern/internal/parts/shadow_decisions.go: parts
		// registered by blank variables whose initialisers call, and an
		// assertion that only makes a value.
		"libs/p/parts.go": "package p\n\nvar _ = Declare(Part{Name: \"shadow-decisions\", Reconciler: newShadowDecisions})\n\n" +
			"var _ = Declare(Part{Name: \"merge-watch\", Reconciler: newMergeWatch})\n\nvar _ Pulls = shadowPulls{}\n\n" +
			"func newShadowDecisions() int { return 1 }\n\nfunc newMergeWatch() int { return 2 }\n",
	}
	return m, tests, tree
}

func TestAReachedTestIsNotLeftOut(t *testing.T) {
	t.Parallel()
	replace := func(file, old, updated string) func(*testing.T, map[string]string) testimpact.Change {
		return func(t *testing.T, tree map[string]string) testimpact.Change {
			t.Helper()
			if !strings.Contains(tree[file], old) {
				t.Fatalf("the fixture's %s does not hold %q", file, old)
			}
			tree[file] = strings.Replace(tree[file], old, updated, 1)
			return testimpact.Change{Path: file, Status: 'M'}
		}
	}
	add := func(file, body string) func(*testing.T, map[string]string) testimpact.Change {
		return func(_ *testing.T, tree map[string]string) testimpact.Change {
			tree[file] = body
			return testimpact.Change{Path: file, Status: 'A'}
		}
	}
	hold, task, other := "e2e/host TestHold", "e2e/team TestTask", "e2e/team TestOther"
	cases := []struct {
		name string
		edit func(*testing.T, map[string]string) testimpact.Change
		want []string
	}{
		{"B1 a constant only a test file names", replace("e2e/helpers/h.go", "Rows = 3", "Rows = 4"), []string{hold}},
		{"B2 an import path swapped under the same name", replace("libs/p/a.go", `"text/template"`, `"html/template"`), []string{hold, other, task}},
		{"B2 a new blank import", replace("libs/p/t.go", "package p\n", "package p\n\nimport _ \"example.com/driver\"\n"), []string{hold, other, task}},
		{"N1 an import only a file of another build had", replace("libs/p/t.go", "package p\n", "package p\n\nimport _ \"example.com/driver\"\n"), []string{hold, other, task}},
		{"N2 a new Go file a package embeds", add("e2e/markers/new.go", "package markers\n"), []string{hold}},
		{"B2 a changed build constraint", replace("libs/p/e.go", "//go:build linux", "//go:build !linux"), []string{hold, other, task}},
		{"B2 a changed embed pattern", replace("libs/p/e.go", "//go:embed a/*.sql", "//go:embed b/*.sql"), []string{hold, other, task}},
		{"B2 an embed directive moved to another variable", replace("libs/p/e.go", "//go:embed a/*.sql\nvar files embed.FS\n", "var files embed.FS\n\n//go:embed a/*.sql\nvar others embed.FS\n"), []string{hold, other, task}},
		{"B2 an old build constraint that came", replace("libs/p/a.go", "package p\n", "// +build linux\n\npackage p\n"), []string{hold, other, task}},
		{"B2 a new TestMain in a test file", replace("e2e/team/team_test.go", "package team\n", "package team\n\nfunc TestMain(m *testing.M) { m.Run() }\n"), []string{other, task}},
		{"B2 a new TestMain in a new test file", add("e2e/team/main_test.go", "package team\n\nfunc TestMain(m *testing.M) { m.Run() }\n"), []string{other, task}},
		{"B2 a new method on a type", replace("libs/p/t.go", "func UseT", "func (T) String() string { return \"x\" }\n\nfunc UseT"), []string{hold}},
		{"B3 the base of an iota block", replace("libs/p/a.go", "A = iota + 1", "A = iota + 2"), []string{hold, other, task}},
		{"B3 a constant built from a changed one", replace("libs/p/a.go", "\tC\n", "\tC = 9\n"), nil},
		{"B3 a variable that only holds a value", replace("libs/p/a.go", "V = A * 2", "V = A * 3"), []string{hold}},
		{"B3 a variable whose initialiser calls", replace("libs/p/a.go", "double(A)", "double(A + 1)"), []string{hold, other, task}},
		{"B3 a new variable whose initialiser calls", replace("libs/p/t.go", "func UseT", "var made = double(1)\n\nfunc UseT"), []string{hold, other, task}},
		{"B3 a new variable whose initialiser calls a function that only returns a value", replace("libs/p/t.go", "func UseT", "var made = UseT()\n\nfunc UseT"), nil},
		{"B4 the first file of a new embedded directory", add("db/migrations/newctx/0001.sql", "CREATE TABLE t ();"), []string{hold}},
		{"B4 a file in a new directory under one a test opened", add("schemas/sub/new.json", "{}"), []string{hold}},
		{"S1 a field read on a value from a third package", replace("libs/p/t.go", "Field int", "Field int64"), []string{hold, task}},
		{"S2 the fields of a struct in another order", replace("libs/p/t.go", "\tField int\n\tOther int\n", "\tOther int\n\tField int\n"), []string{hold, task}},
		{"S3 a new init function in a package a binary only links", add("libs/p/new.go", "package p\n\nfunc init() {}\n"), []string{hold, other, task}},
		{"V1 the first of a file's blank variables whose initialisers call", replace("libs/p/parts.go", `"shadow-decisions"`, `"shadow-decided"`), []string{hold, other, task}},
		{"V1 the second of them, before an assertion", replace("libs/p/parts.go", "newMergeWatch})", "newShadowDecisions})"), []string{hold, other, task}},
		{"V1 an assertion that only makes a value", replace("libs/p/parts.go", "= shadowPulls{}", "= &shadowPulls{}"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := reachFixture()
			updated := map[string]string{}
			for file, body := range tree {
				updated[file] = body
			}
			change := c.edit(t, updated)
			plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
				Map: m, Tests: tests, Source: source{old: tree, updated: updated}, Changes: []testimpact.Change{change},
			})
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
			}
			if plan.Mode == testimpact.ModeFull {
				got = []string{"every test"}
			}
			// Exactly these: a fix that picked every test for every change
			// would pass a test of the reached ones alone.
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
		})
	}
}

func TestASkippedTestIsAlwaysPicked(t *testing.T) {
	t.Parallel()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestSkipped", Passed: true, Skipped: true}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestRan", Passed: true}},
	}, nil)
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: map[string][]string{"e2e/a": {"TestRan", "TestSkipped"}}, Source: source{}})
	if len(plan.Picks) != 1 || plan.Picks[0].Name != "TestSkipped" {
		t.Errorf("picked %+v, want TestSkipped alone: a test that skipped when recorded executed nothing a change could be held against", plan.Picks)
	}
}

// A package imported for the first time by a package's file is no news to
// a binary the map says links it already.
func TestANewImportPicksOnlyTheBinariesThatDoNotLinkItYet(t *testing.T) {
	t.Parallel()
	m, tests, tree := reachFixture()
	m.SetLinked(map[string][]string{
		"e2e/host": {testimpact.FixturePrefix + "libs/p", "example.com/driver"},
		"e2e/team": {testimpact.FixturePrefix + "libs/p"},
	})
	updated := map[string]string{}
	for file, body := range tree {
		updated[file] = body
	}
	updated["libs/p/t.go"] = strings.Replace(tree["libs/p/t.go"], "package p\n", "package p\n\nimport _ \"example.com/driver\"\n", 1)
	// What libs/p imports has an init function, as text/template does by sync: so
	// libs/p has its place after the driver, by its name, with the import or
	// without.
	updated["/text/template/template.go"] = "package template\n\nfunc init() { println() }\n"
	updated["/example.com/driver/driver.go"] = "package driver\n\nfunc init() { println() }\n"
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
		Map: m, Tests: tests, Source: beyond{source{old: tree, updated: updated}}, Changes: []testimpact.Change{{Path: "libs/p/t.go", Status: 'M'}},
	})
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Package+" "+pick.Name)
	}
	if want := []string{"e2e/team TestOther", "e2e/team TestTask"}; !slices.Equal(got, want) {
		t.Errorf("picked %q (%q), want %q: the binary of e2e/host links the driver already", got, reasonsOf(plan), want)
	}
}

// A test that asks the go command what a package imports opens the
// package's directory: the files themselves are in the go command's index.
// It runs for each import a file of the package gains, whatever its own
// binary links, at the gate and for a recording alike.
func TestATestThatOpenedAPackagesDirectoryRunsForAnImportThePackageGains(t *testing.T) {
	t.Parallel()
	const imports = "whose file libs/i/a.go imports " + mp + "libs/f, which it did not"
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/a", "TestI", 10, []string{"libs/i/i.go#I"}),
		{Test: testimpact.Test{Package: "e2e/graph", Name: "TestBeside", Passed: true, Millis: 30, Read: []string{"libs/i/"}, ReadBeside: []string{"libs/i/"}}},
		passedTest("e2e/graph", "TestI", 30, nil, "libs/i/"),
		passedTest("e2e/graph", "TestK", 30, nil, "libs/", "libs/k/"),
	}, nil)
	m.SetLinked(map[string][]string{"e2e/a": startupLinked, "e2e/graph": {"os/exec"}})
	src, changes := firstImport(map[string]string{"libs/f/f.go": "package f\n\nconst F = 1\n"}, mp+"libs/f")
	for _, carries := range []bool{false, true} {
		plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: testsOf(m), Source: src, Changes: changes, Carries: carries})
		got, reasons := picksOf(t, plan)
		want := map[string]string{
			"e2e/graph TestBeside": "ran beside other tests while the directory libs/i/ was opened, by it or by one of them, " + imports,
			"e2e/graph TestI":      "opened the directory libs/i/, " + imports,
		}
		if !maps.Equal(reasons, want) {
			t.Errorf("a plan that carries tests = %v: picked %q for %q, want %q", carries, got, reasons, want)
		}
		if len(plan.Unreached) != 0 {
			t.Errorf("a plan that carries tests = %v: %q reached no test, want none: the import reaches the two", carries, plan.Unreached)
		}
	}
	// A file of the package that changed and imports what it did.
	src.updated["libs/i/a.go"] = strings.Replace(src.old["libs/i/a.go"], "return 1", "return 2", 1)
	if got, reasons := picksOf(t, selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: testsOf(m), Source: src, Changes: changes})); len(got) != 0 {
		t.Errorf("no import came: picked %q for %q, want none", got, reasons)
	}
}

// handlerFixture: a type every test builds at start, as a handler is.
//
//	e2e/a TestServe  executed NewHandler and Handler.Serve
//	e2e/a TestClose  executed NewHandler, Handler.Close and Handler.trim
//	e2e/b TestStart  executed NewHandler alone
func handlerFixture() (*testimpact.Map, map[string][]string, map[string]string) {
	rec := func(pkg, name string, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true}, Funcs: funcs}
	}
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		rec("e2e/a", "TestServe", "libs/h/h.go#NewHandler", "libs/h/h.go#Handler.Serve"),
		rec("e2e/a", "TestClose", "libs/h/h.go#NewHandler", "libs/h/h.go#Handler.Close", "libs/h/h.go#Handler.trim"),
		rec("e2e/b", "TestStart", "libs/h/h.go#NewHandler"),
	}, map[string]testimpact.Package{
		"e2e/a":  {Imports: []string{"libs/h"}},
		"e2e/b":  {Imports: []string{"libs/h"}},
		"libs/h": {},
	})
	tests := map[string][]string{"e2e/a": {"TestClose", "TestServe"}, "e2e/b": {"TestStart"}}
	tree := map[string]string{
		"libs/h/h.go": "package h\n\ntype Handler struct{ n int }\n\nfunc NewHandler() *Handler { return &Handler{} }\n\n" +
			"func (x *Handler) Serve() int { return x.n }\n\nfunc (x *Handler) Close() int { return x.trim() }\n\n" +
			"func (x *Handler) trim(by ...int) int { return x.n - len(by) }\n",
		"e2e/a/a_test.go": "package a\n\nimport \"example.com/repo/libs/h\"\n\nvar handler = h.NewHandler()\n\n" +
			"func TestServe(t *testing.T) { handler.Serve() }\n\nfunc TestClose(t *testing.T) { handler.Close() }\n",
		"e2e/b/b_test.go": "package b\n\nimport \"example.com/repo/libs/h\"\n\nfunc TestStart(t *testing.T) { h.NewHandler() }\n",
	}
	return m, tests, tree
}

// An unexported method can be named in its own package alone: by a
// selector of it, or by an interface type of the package that has a method
// of its name. Where there is none, the users of its type are not reached.
func TestAnUnexportedMethodReachesItsPackageNotEveryUserOfItsType(t *testing.T) {
	t.Parallel()
	const (
		serve        = "func (x *Handler) Serve() int { return x.n }"
		servesByHalf = "func (x *Handler) Serve() int { return x.half() }\n\nfunc (x *Handler) half() int { return x.n / 2 }"
	)
	serveTest, closeTest, startTest := "e2e/a TestServe", "e2e/a TestClose", "e2e/b TestStart"
	users := []string{closeTest, serveTest, startTest}
	cases := []struct {
		name string
		// extra are files of the package both trees hold.
		extra    map[string]string
		old, new string
		want     []string
	}{
		{"a new unexported method called only from a changed method", nil, serve, servesByHalf, []string{serveTest}},
		{"a new unexported method an interface of its package declares", map[string]string{"libs/h/port.go": "package h\n\ntype halver interface{ half() int }\n"}, serve, servesByHalf, users},
		{"a new unexported method an embedded interface of its package declares",
			map[string]string{"libs/h/port.go": "package h\n\ntype halver interface{ sizer }\n\ntype sizer interface {\n\thalf() int\n}\n"}, serve, servesByHalf, users},
		{"a new unexported method a type assertion of its package names",
			map[string]string{"libs/h/probe.go": "package h\n\nfunc Probe(v any) bool { _, ok := v.(interface{ half() int }); return ok }\n"}, serve, servesByHalf, users},
		{"a new unexported method an interface of a test file of its package declares",
			map[string]string{"libs/h/h_test.go": "package h\n\ntype halver interface{ half() int }\n"}, serve, servesByHalf, users},
		{"a new unexported method an interface of another name leaves alone",
			map[string]string{"libs/h/port.go": "package h\n\ntype server interface{ Serve() int }\n"}, serve, servesByHalf, []string{serveTest}},
		{"a new unexported method in a package a file of which does not parse", map[string]string{"libs/h/broken.go": "package h\n\nfunc (\n"}, serve, servesByHalf, users},
		{"an unexported method removed with its caller changed",
			nil, "func (x *Handler) Close() int { return x.trim() }\n\nfunc (x *Handler) trim(by ...int) int { return x.n - len(by) }",
			"func (x *Handler) Close() int { return x.n }", []string{closeTest}},
		{"an unexported method whose signature changed under a selector that did not",
			nil, "trim(by ...int) int", "trim(by ...int64) int", []string{closeTest}},
		{"an unexported method whose signature changed, an interface of its package declaring it",
			map[string]string{"libs/h/port.go": "package h\n\ntype trimmer interface{ trim(...int) int }\n"}, "trim(by ...int) int", "trim(by ...int64) int", users},
		{"a new exported method", nil, serve, serve + "\n\nfunc (x *Handler) Half() int { return x.n / 2 }", users},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := handlerFixture()
			for file, body := range c.extra {
				tree[file] = body
			}
			updated := map[string]string{}
			for file, body := range tree {
				updated[file] = body
			}
			if !strings.Contains(tree["libs/h/h.go"], c.old) {
				t.Fatalf("the fixture's libs/h/h.go does not hold %q", c.old)
			}
			updated["libs/h/h.go"] = strings.Replace(tree["libs/h/h.go"], c.old, c.new, 1)
			plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
				Map: m, Tests: tests, Source: source{old: tree, updated: updated}, Changes: []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}},
			})
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
			}
			if plan.Mode == testimpact.ModeFull {
				got = []string{"every test"}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
		})
	}
}
