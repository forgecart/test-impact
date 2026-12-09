// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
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
			"var W = double(A)\n\nfunc double(n int) int { return n * 2 }\n\n" +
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
		{"B2 a new TestMain in a test file", replace("e2e/team/team_test.go", "package team\n", "package team\n\nfunc TestMain(m *testing.M) { m.Run() }\n"), []string{other, task}},
		{"B2 a new TestMain in a new test file", add("e2e/team/main_test.go", "package team\n\nfunc TestMain(m *testing.M) { m.Run() }\n"), []string{other, task}},
		{"B2 a new method on a type", replace("libs/p/t.go", "func UseT", "func (T) String() string { return \"x\" }\n\nfunc UseT"), []string{hold}},
		{"B3 the base of an iota block", replace("libs/p/a.go", "A = iota + 1", "A = iota + 2"), []string{hold, other, task}},
		{"B3 a constant built from a changed one", replace("libs/p/a.go", "\tC\n", "\tC = 9\n"), nil},
		{"B3 a variable that only holds a value", replace("libs/p/a.go", "V = A * 2", "V = A * 3"), []string{hold}},
		{"B3 a variable whose initialiser calls", replace("libs/p/a.go", "double(A)", "double(A + 1)"), []string{hold, other, task}},
		{"B3 a new variable whose initialiser calls", replace("libs/p/t.go", "func UseT", "var made = UseT()\n\nfunc UseT"), []string{hold, other, task}},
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
			plan := testimpact.Select(testimpact.Input{Config: fixtureConfig(t),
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
	plan := testimpact.Select(testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: map[string][]string{"e2e/a": {"TestRan", "TestSkipped"}}, Source: source{}})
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
	plan := testimpact.Select(testimpact.Input{Config: fixtureConfig(t),
		Map: m, Tests: tests, Source: source{old: tree, updated: updated}, Changes: []testimpact.Change{{Path: "libs/p/t.go", Status: 'M'}},
	})
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Package+" "+pick.Name)
	}
	if want := []string{"e2e/team TestOther", "e2e/team TestTask"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q: the binary of e2e/host links the driver already", got, want)
	}
}
