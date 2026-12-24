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

// stepsFixture is a package under the example config's rule of every test
// tools/steps/: TestRun executed Run and Doc, TestData opened a fixture of
// the package and the source of steps.go.
func stepsFixture() (*testimpact.Map, map[string][]string, map[string]string) {
	rec := func(name string, funcs []string, read ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "tools/steps", Name: name, Passed: true, Millis: 1000, Read: read}, Funcs: funcs}
	}
	m := testimpact.Build("c0", "tools", nil, []testimpact.Recorded{
		rec("TestRun", []string{"tools/steps/steps.go#Run", "tools/steps/doc.go#Doc"}),
		rec("TestData", nil, "tools/steps/steps.go", "tools/steps/testdata/steps.json"),
	}, map[string]testimpact.Package{"tools/steps": {}})
	tests := map[string][]string{"tools/steps": {"TestData", "TestRun"}}
	tree := map[string]string{
		"tools/steps/doc.go":              "// Package steps runs the gate's steps.\npackage steps\n\nfunc Doc() string { return \"steps\" }\n",
		"tools/steps/steps.go":            "package steps\n\n// Run runs the steps.\nfunc Run() int {\n\treturn 1\n}\n",
		"tools/steps/steps_test.go":       "package steps\n\nimport \"testing\"\n\nfunc TestRun(t *testing.T) { Run() }\n\nfunc TestData(t *testing.T) {}\n",
		"tools/steps/sub/doc.go":          "// Package sub is a part of the steps.\npackage sub\n",
		"tools/steps/testdata/steps.json": "{}",
		"tools/steps/testdata/fixture.go": "// A fixture.\npackage fixture\n",
	}
	return m, tests, tree
}

// A rule of every test leaves out the files its except list names: such a
// file is judged as any file is, by what the map recorded. A glob without
// a / matches a file's name in any directory under the rule's; one with a /
// matches the file's path under it. A later rule may still take the file.
func TestAFileARuleOfEveryTestExceptsIsJudgedByTheMap(t *testing.T) {
	t.Parallel()
	example := exampleConfig(t)
	excepting := func(later ...testimpact.Rule) *testimpact.Config {
		cfg := *example
		cfg.FullRun = nil
		for _, rule := range example.FullRun {
			if rule.Pattern == "tools/steps/" {
				rule.Except = []string{"doc.go", "testdata/*.json"}
			}
			cfg.FullRun = append(cfg.FullRun, rule)
		}
		cfg.FullRun = append(cfg.FullRun, later...)
		return &cfg
	}
	const docCode = "// Package steps runs the gate's steps.\npackage steps\n\nfunc Doc() string { return \"the steps\" }\n"
	cases := []struct {
		name       string
		cfg        *testimpact.Config
		file, body string
		wantMode   string
		want       []string
		wantReason string
	}{
		{
			name: "without the except list, the code of doc.go", cfg: example,
			file: "tools/steps/doc.go", body: docCode, wantMode: testimpact.ModeFull,
		},
		{
			name: "the code of doc.go, excepted", cfg: excepting(),
			file: "tools/steps/doc.go", body: docCode, wantMode: testimpact.ModePicked,
			want: []string{"tools/steps TestRun"}, wantReason: "executed tools/steps/doc.go Doc, which changed",
		},
		{
			name: "a doc.go in a directory below, excepted by its name", cfg: excepting(),
			file: "tools/steps/sub/doc.go", body: "// Package sub is a part of the steps.\npackage sub\n\nconst Part = 1\n", wantMode: testimpact.ModeEmpty,
		},
		{
			name: "a fixture excepted by its path under the rule's directory", cfg: excepting(),
			file: "tools/steps/testdata/steps.json", body: "{\"steps\": 1}", wantMode: testimpact.ModePicked,
			want: []string{"tools/steps TestData"}, wantReason: "opened tools/steps/testdata/steps.json, which changed",
		},
		{
			name: "a file the except list does not name", cfg: excepting(),
			file: "tools/steps/steps.go", body: "package steps\n\n// Run runs the steps.\nfunc Run() int {\n\treturn 2\n}\n", wantMode: testimpact.ModeFull,
		},
		{
			name: "a fixture of another name in the same directory", cfg: excepting(),
			file: "tools/steps/testdata/fixture.go", body: "// A fixture.\npackage fixture\n\nconst F = 1\n", wantMode: testimpact.ModeFull,
		},
		{
			name: "an excepted file a later rule takes", cfg: excepting(testimpact.Rule{Pattern: "tools/steps/doc.go", Why: "the steps' own list"}),
			file: "tools/steps/doc.go", body: docCode, wantMode: testimpact.ModeFull,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			plan := stepsPlan(t, c.cfg, c.file, c.body, 'M')
			if plan.Mode != c.wantMode {
				t.Fatalf("mode %q (%v), want %q", plan.Mode, plan.Full, c.wantMode)
			}
			if c.wantMode == testimpact.ModeFull && c.name == "an excepted file a later rule takes" && !slices.Equal(plan.Full, []string{"tools/steps/doc.go changed: the steps' own list"}) {
				t.Errorf("full = %q, want the later rule's reason", plan.Full)
			}
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if len(plan.Picks) > 0 && plan.Picks[0].Reason != c.wantReason {
				t.Errorf("reason = %q, want %q", plan.Picks[0].Reason, c.wantReason)
			}
		})
	}
}

// A Go file of a package under a rule of every test whose change is in its
// comments and spacing alone builds the same code: the rule does not take
// it, and it reaches the tests that opened it, as any file does. A test
// file (an example's output is a comment the test asserts), a Go file the
// go command builds into no package, a new file, and a change the go
// command reads in a comment (a directive, a build constraint) or in where
// a line ends still run every test.
func TestAChangeToTheCommentsOfAGoFileOfARuleOfEveryTestIsNoFullRun(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	cases := []struct {
		name, file, body string
		status           byte
		wantMode         string
		want             []string
		wantReason       string
	}{
		{
			name: "the package's comment", file: "tools/steps/doc.go",
			body:     "// Package steps runs every step of the gate,\n// one after the other.\npackage steps\n\nfunc Doc() string { return \"steps\" }\n",
			wantMode: testimpact.ModeEmpty,
		},
		{
			name: "a function's comment, in a file a test opened", file: "tools/steps/steps.go",
			body:     "package steps\n\n// Run runs the steps, in order.\nfunc Run() int {\n\treturn 1 // always\n}\n",
			wantMode: testimpact.ModePicked, want: []string{"tools/steps TestData"}, wantReason: "opened tools/steps/steps.go, which changed",
		},
		{
			name: "a comment beside code", file: "tools/steps/steps.go",
			body:     "package steps\n\n// Run runs the steps, in order.\nfunc Run() int {\n\treturn 2\n}\n",
			wantMode: testimpact.ModeFull,
		},
		{
			name: "a build constraint", file: "tools/steps/doc.go",
			body:     "//go:build linux\n\n// Package steps runs the gate's steps.\npackage steps\n\nfunc Doc() string { return \"steps\" }\n",
			wantMode: testimpact.ModeFull,
		},
		{
			name: "a line split", file: "tools/steps/steps.go",
			body:     "package steps\n\n// Run runs the steps.\nfunc Run() int {\n\treturn\n\t1\n}\n",
			wantMode: testimpact.ModeFull,
		},
		{
			name: "the comments of a test file", file: "tools/steps/steps_test.go",
			body:     "package steps\n\nimport \"testing\"\n\n// TestRun runs.\nfunc TestRun(t *testing.T) { Run() }\n\nfunc TestData(t *testing.T) {}\n",
			wantMode: testimpact.ModeFull,
		},
		{
			name: "the comments of a Go file under testdata", file: "tools/steps/testdata/fixture.go",
			body:     "// A fixture of the steps.\npackage fixture\n",
			wantMode: testimpact.ModeFull,
		},
		{
			name: "a new file of comments", file: "tools/steps/notes.go", status: 'A',
			body:     "// Notes.\npackage steps\n",
			wantMode: testimpact.ModeFull,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			status := c.status
			if status == 0 {
				status = 'M'
			}
			plan := stepsPlan(t, cfg, c.file, c.body, status)
			if plan.Mode != c.wantMode {
				t.Fatalf("mode %q (%v), want %q", plan.Mode, plan.Full, c.wantMode)
			}
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if len(plan.Picks) > 0 && plan.Picks[0].Reason != c.wantReason {
				t.Errorf("reason = %q, want %q", plan.Picks[0].Reason, c.wantReason)
			}
			if c.wantMode == testimpact.ModeEmpty && !slices.Equal(plan.Unreached, []string{c.file}) {
				t.Errorf("unreached = %q, want [%s]", plan.Unreached, c.file)
			}
		})
	}
}

// What the change itself did counts beside what differs from the map's
// commit: code that a landing changed and the change takes back stands as
// the map knows it, and the rule takes the file all the same.
func TestCodeTheChangeTakesBackIsNoChangeOfComments(t *testing.T) {
	t.Parallel()
	const file = "tools/steps/steps.go"
	_, _, tree := stepsFixture()
	cases := []struct {
		name string
		// base is the file as the landing left it, "" where it took the
		// file away.
		base, updated string
		wantMode      string
	}{
		{"the code", strings.Replace(tree[file], "return 1", "return 2", 1), tree[file], testimpact.ModeFull},
		{"the code, beside a comment", strings.Replace(tree[file], "return 1", "return 2", 1), "// Package steps runs the steps.\n" + tree[file], testimpact.ModeFull},
		{"the file", "", tree[file], testimpact.ModeFull},
		{"a comment", strings.Replace(tree[file], "runs the steps", "runs every step", 1), tree[file], testimpact.ModePicked},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, mapped := stepsFixture()
			base, updated := maps.Clone(mapped), maps.Clone(mapped)
			base[file], updated[file] = c.base, c.updated
			status := byte('M')
			if c.base == "" {
				delete(base, file)
				status = 'D'
			}
			plan := selectPlan(t, testimpact.Input{Config: exampleConfig(t),
				Map: m, Tests: tests, Blocks: true,
				Source:  baseSource{source: source{old: mapped, updated: updated}, base: base},
				Changes: []testimpact.Change{{Path: file, Status: 'M'}},
				Since:   []testimpact.Change{{Path: file, Status: status}},
			})
			if plan.Mode != c.wantMode {
				t.Errorf("mode %q (%v), want %q", plan.Mode, plan.Full, c.wantMode)
			}
		})
	}
}

// stepsPlan plans one change of stepsFixture's tree, judged from its base.
func stepsPlan(t *testing.T, cfg *testimpact.Config, file, body string, status byte) testimpact.Plan {
	t.Helper()
	m, tests, tree := stepsFixture()
	updated := map[string]string{}
	for name, text := range tree {
		updated[name] = text
	}
	updated[file] = body
	return selectPlan(t, testimpact.Input{Config: cfg,
		Map: m, Tests: tests, Blocks: true,
		Source:  source{old: tree, updated: updated},
		Changes: []testimpact.Change{{Path: file, Status: status}},
	})
}
