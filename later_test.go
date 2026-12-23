// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// leftLater is the note of a file whose run of every test is left to a later
// run of the change.
func leftLater(file string) string {
	return "-full-later: " + file + " changed: a later run of this change runs every test for it before it lands (once), so it is judged as any other file here"
}

// beforeAfter is a file of a change, before and after; "" where it is not there.
type beforeAfter struct{ was, is string }

// changedFrom returns the files of a change, with the trees it lies between:
// tree before it, and with its edits after.
func changedFrom(tree map[string]string, edits map[string]beforeAfter) ([]testimpact.Change, source) {
	trees := source{old: maps.Clone(tree), updated: maps.Clone(tree)}
	var changes []testimpact.Change
	for file, e := range edits {
		change := testimpact.Change{Path: file, Status: 'M'}
		trees.old[file], trees.updated[file] = e.was, e.is
		switch "" {
		case e.was:
			change.Status = 'A'
			delete(trees.old, file)
		case e.is:
			change.Status = 'D'
			delete(trees.updated, file)
		}
		changes = append(changes, change)
	}
	return changes, trees
}

// Where a later run of the change is of every test for the files of the rules
// marked once, such a rule says nothing of a file, whatever the file holds. It
// is then judged as any file is, and every other rule holds. The later run,
// which is planned without this, does run every test for each such file.
func TestAFileLeftToALaterRunRunsNoTestByARuleMarkedOnce(t *testing.T) {
	t.Parallel()
	const (
		workflow = ".github/workflows/ci.yml"
		renamed  = ".github/workflows/gate.yml"
		pin      = "tools/pins/lint/go.mod"
		steps    = "tools/steps/steps.go"
		doc      = "tools/steps/doc.go"
		run      = "package steps\n\n// Run runs the steps.\nfunc Run() int {\n\treturn 1\n}\n"
		docCode  = "// Package steps runs the gate's steps.\npackage steps\n\nfunc Doc() string { return \"steps\" }\n"
		decides  = " changed: the selector's config decides every rule"
	)
	config := func(edit func(cfg *testimpact.Config)) *testimpact.Config {
		cfg := onceConfig()
		edit(cfg)
		return cfg
	}
	cases := []struct {
		name  string
		cfg   *testimpact.Config // onceConfig by default
		edits map[string]beforeAfter
		// read is a file TestData opened when it was recorded.
		read  string
		build *testimpact.BuildList
		want  []string
		// reason is the first pick's; full are the reasons of a plan of every
		// test; noted the files the plan notes.
		reason string
		full   []string
		noted  []string
	}{
		{name: "a workflow", edits: map[string]beforeAfter{workflow: {"a", "b"}}, noted: []string{workflow}},
		{name: "a new workflow", edits: map[string]beforeAfter{workflow: {"", "b"}}, noted: []string{workflow}},
		{name: "a deleted workflow", edits: map[string]beforeAfter{workflow: {"a", ""}}, noted: []string{workflow}},
		{name: "a renamed workflow", edits: map[string]beforeAfter{workflow: {"a", ""}, renamed: {"", "a"}}, noted: []string{workflow, renamed}},
		{
			name: "a workflow a test opened", edits: map[string]beforeAfter{workflow: {"a", "b"}}, read: workflow,
			want: []string{"TestData"}, reason: "opened " + workflow + ", which changed", noted: []string{workflow},
		},
		{
			// The rule of the directory excepts doc.go.
			name: "a workflow and code", edits: map[string]beforeAfter{workflow: {"a", "b"}, doc: {docCode, strings.Replace(docCode, "\"steps\"", "\"the steps\"", 1)}},
			want: []string{"TestRun"}, reason: "executed " + doc + " Doc, which changed", noted: []string{workflow},
		},
		{
			name: "a Go file of the gate", edits: map[string]beforeAfter{steps: {run, strings.Replace(run, "return 1", "return 2", 1)}},
			want: []string{"TestData", "TestRun"}, reason: "opened " + steps + ", which changed", noted: []string{steps},
		},
		{
			// No rule takes the file for its comments, and no later run is of
			// every test for them.
			name: "the comments of a Go file", edits: map[string]beforeAfter{steps: {run, strings.Replace(run, "the steps", "every step", 1)}},
			want: []string{"TestData"}, reason: "opened " + steps + ", which changed",
		},
		{
			name: "a workflow and a file whose rule is not marked once", edits: map[string]beforeAfter{workflow: {"a", "b"}, "tools/gen.sh": {"a", "b"}},
			full: []string{"tools/gen.sh changed: it generates code"}, noted: []string{workflow},
		},
		{
			name: "a second rule, not marked once", edits: map[string]beforeAfter{".github/workflows/images.yml": {"a", "b"}},
			full: []string{".github/workflows/images.yml changed: it builds what the tests run on"},
		},
		{name: "a second rule that the recording alone reads", edits: map[string]beforeAfter{".github/workflows/record.yml": {"a", "b"}}, noted: []string{".github/workflows/record.yml"}},
		{
			name: "a workflow and a file no rule lists", edits: map[string]beforeAfter{workflow: {"a", "b"}, "docs/a.md": {"a", "b"}},
			full: []string{"docs/a.md changed: no rule of the config says what it reaches (otherFiles: full)"}, noted: []string{workflow},
		},
		{
			name: "the config, marked by itself", cfg: configAt(testimpact.DefaultConfigFile, testimpact.DefaultConfigFile),
			edits: map[string]beforeAfter{testimpact.DefaultConfigFile: {"a", "b"}}, noted: []string{testimpact.DefaultConfigFile},
		},
		{
			name: "a config of another name, marked by itself", cfg: configAt("ci/selector.yaml", "ci/selector.yaml"),
			edits: map[string]beforeAfter{"ci/selector.yaml": {"a", "b"}}, noted: []string{"ci/selector.yaml"},
		},
		{
			name: "the config, which nothing marks", cfg: configAt(testimpact.DefaultConfigFile),
			edits: map[string]beforeAfter{testimpact.DefaultConfigFile: {"a", "b"}}, full: []string{testimpact.DefaultConfigFile + decides},
		},
		{
			name: "a config that its own rules list, not marked once", cfg: config(func(cfg *testimpact.Config) {
				cfg.File = testimpact.DefaultConfigFile
				cfg.FullRun = append(cfg.FullRun, testimpact.Rule{Pattern: testimpact.DefaultConfigFile, Why: "it chooses the tests"})
			}),
			edits: map[string]beforeAfter{testimpact.DefaultConfigFile: {"a", "b"}}, full: []string{testimpact.DefaultConfigFile + decides},
		},
		{
			name: "a config that marks itself, and lists itself again without the mark", cfg: config(func(cfg *testimpact.Config) {
				cfg.File = testimpact.DefaultConfigFile
				cfg.FullRun = append(cfg.FullRun, testimpact.Rule{Pattern: testimpact.DefaultConfigFile, Why: "a", Once: true}, testimpact.Rule{Pattern: testimpact.DefaultConfigFile, Why: "it chooses the tests"})
			}),
			edits: map[string]beforeAfter{testimpact.DefaultConfigFile: {"a", "b"}}, full: []string{testimpact.DefaultConfigFile + " changed: it chooses the tests"},
		},
		{
			name: "the workspace file", edits: map[string]beforeAfter{"go.work": {"a", "b"}},
			full: []string{"go.work changed: the workspace decides which modules every test binary is built from"},
		},
		{
			// The tools are read first, and in the later run too.
			name: "a tool's file", edits: map[string]beforeAfter{"tools/kube.sh": {"a", "b"}},
			want: []string{"TestRun"}, reason: "executed the package tools/steps, and tools/kube.sh changed: the version of the test servers",
		},
		{
			name: "the module's own project file", edits: map[string]beforeAfter{"tools/project.json": {"a", "b"}},
			full: []string{"tools/project.json changed: the module's own project file: its targets decide how its tests run"}, noted: []string{"tools/project.json"},
		},
		{name: "a pinned tool that moves no version", edits: map[string]beforeAfter{pin: {"a", "b"}}, build: &testimpact.BuildList{}, noted: []string{pin}},
		{
			name: "a pinned tool, and versions that are not known", edits: map[string]beforeAfter{pin: {"a", "b"}}, build: &testimpact.BuildList{Problem: "it does not parse"},
			full: []string{pin + " changed: it does not parse"}, noted: []string{pin},
		},
		{
			// The built-in rule holds, and is not marked once.
			name: "a pinned tool, and versions nobody worked out", edits: map[string]beforeAfter{pin: {"a", "b"}},
			full: []string{pin + " changed: a module's requirements decide what every test binary is built from"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := stepsFixture()
			for i := range m.Tests {
				if m.Tests[i].Name == "TestData" && c.read != "" {
					m.Tests[i].Read = append(m.Tests[i].Read, c.read)
				}
			}
			if c.cfg == nil {
				c.cfg = onceConfig()
			}
			changes, trees := changedFrom(tree, c.edits)
			in := testimpact.Input{Config: c.cfg, Map: m, Tests: tests, Blocks: true, Changes: changes, BuildList: c.build, Proven: &testimpact.Proven{Later: true}, Source: trees}
			plan := selectPlan(t, in)
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Name)
			}
			if !slices.Equal(got, c.want) || !slices.Equal(plan.Full, c.full) {
				t.Errorf("picked %q, every test for %q; want %q, %q", got, plan.Full, c.want, c.full)
			}
			if len(plan.Picks) > 0 && plan.Picks[0].Reason != c.reason {
				t.Errorf("reason = %q, want %q", plan.Picks[0].Reason, c.reason)
			}
			var want []string
			for _, file := range slices.Sorted(slices.Values(c.noted)) {
				want = append(want, leftLater(file))
			}
			if !slices.Equal(plan.Notes, want) {
				t.Errorf("notes = %q, want %q", plan.Notes, want)
			}
			// The later run.
			in.Proven = nil
			later := selectPlan(t, in)
			for _, file := range c.noted {
				if !slices.ContainsFunc(later.Full, func(why string) bool { return strings.HasPrefix(why, file+" changed: ") }) {
					t.Errorf("the plan leaves %s to the later run, which runs every test for %q", file, later.Full)
				}
			}
			if len(later.Notes) > 0 {
				t.Errorf("the later run's notes = %q, want none", later.Notes)
			}
		})
	}
}

// What is left to a later run is a file of which every rule that takes it in
// the plan of a change is marked once.
func TestALaterRunIsLeftTheFilesOfTheRulesMarkedOnce(t *testing.T) {
	t.Parallel()
	cfg := configAt(testimpact.DefaultConfigFile, testimpact.DefaultConfigFile)
	cfg.FullRun = append(cfg.FullRun, testimpact.Rule{Pattern: "tools/record.sh", Why: "it records the map", RecordingOnly: true})
	for file, want := range map[string]bool{
		".github/workflows/ci.yml":     true,
		".github/workflows/record.yml": true, // the second rule is the recording's alone
		".github/workflows/images.yml": false,
		"tools/gen.sh":                 false,
		"tools/record.sh":              false,
		"tools/steps/steps.go":         true,
		"tools/steps/doc.go":           false,
		"tools/pins/lint/go.mod":       true, // the versions answer for the built-in rule
		"libs/a/go.mod":                false,
		"go.work":                      false,
		"go.work.sum":                  false,
		"docs/a.md":                    false,
		testimpact.DefaultConfigFile:   true,
	} {
		if got := cfg.Spared(&testimpact.Proven{Later: true}, file); got != want {
			t.Errorf("Spared(%s) = %t, want %t", file, got, want)
		}
		if cfg.Spared(&testimpact.Proven{Later: true, Problem: "there is no base"}, file) {
			t.Errorf("%s is spared for a later run that is not used", file)
		}
	}
}

// A later run that is not used changes no plan, and every plan says why.
func TestALaterRunThatIsNotUsedChangesNoPlan(t *testing.T) {
	t.Parallel()
	m, tests, tree := stepsFixture()
	for _, c := range []struct {
		name string
		m    *testimpact.Map
		file string
		mode string
	}{
		{"every test", m, ".github/workflows/ci.yml", testimpact.ModeFull},
		{"no test", m, "tools/steps/sub/doc.go", testimpact.ModeEmpty},
		{"no map", nil, ".github/workflows/ci.yml", testimpact.ModeFull},
	} {
		in := testimpact.Input{Config: onceConfig(), Map: c.m, Tests: tests, Blocks: true, Source: source{old: tree, updated: tree}, Changes: []testimpact.Change{{Path: c.file, Status: 'M'}}}
		without := selectPlan(t, in)
		in.Proven = &testimpact.Proven{Later: true, Problem: "there is no base"}
		with := selectPlan(t, in)
		if with.Mode != c.mode || without.Mode != c.mode || !slices.Equal(with.Full, without.Full) {
			t.Errorf("%s: %s for %q; want %s for %q as without the later run", c.name, with.Mode, with.Full, c.mode, without.Full)
		}
		if want := []string{"-full-later is not used: there is no base"}; !slices.Equal(with.Notes, want) {
			t.Errorf("%s: notes = %q, want %q", c.name, with.Notes, want)
		}
	}
}

// The log names each file that is left to a later run, in a plan of every
// test too, which prints no note of how picks came to be.
func TestThePrintedPlanNamesTheFilesLeftToALaterRun(t *testing.T) {
	t.Parallel()
	const other = "db/a.sql was added and touches: table public.a"
	plan := testimpact.Plan{Module: "e2e", MapCommit: "c0", Mode: testimpact.ModeFull, Changed: 2, Tests: 9, Full: []string{"b.yml changed: b"}, Notes: []string{leftLater("a.yml"), other}}
	print := func() string {
		var out bytes.Buffer
		plan.Print(&out)
		return out.String()
	}
	if want := "testimpact: e2e: map of c0, 2 changed files since\ntestimpact: e2e: ALL 9 tests run\n  b.yml changed: b\ntestimpact: " + leftLater("a.yml") + "\n"; print() != want {
		t.Errorf("printed:\n%s\nwant:\n%s", print(), want)
	}
	plan.Mode = testimpact.ModeEmpty
	if want := "testimpact: " + leftLater("a.yml") + "\ntestimpact: " + other + "\n"; strings.Count(print(), want) != 1 || strings.Count(print(), "-full-later") != 1 {
		t.Errorf("printed:\n%s\nwant each note once", print())
	}
	plan.Mode, plan.Notes = testimpact.ModeFull, []string{"-full-later is not used: there is no base"}
	if want := "  b.yml changed: b\ntestimpact: -full-later is not used: there is no base\n"; !strings.HasSuffix(print(), want) {
		t.Errorf("printed:\n%s\nwant why the later run is not used at the end", print())
	}
}

// The impact levels judge a plan that leaves a file to a later run as any
// plan: the plan at a narrower level still notes the file. Without the later
// run no level narrows it.
func TestAPlanThatLeavesAFileToALaterRunIsJudgedAtTheLevels(t *testing.T) {
	t.Parallel()
	const workflow = ".github/workflows/ci.yml"
	in := withTrust(sometimesFixture(t), map[testimpact.RuleID][]string{testimpact.RuleSometimes: {"package", "function"}})
	in.Config.Trust.Mode = testimpact.TrustOn
	in.Config.FullRun = []testimpact.Rule{{Pattern: workflow, Why: "it runs the tests", Once: true}}
	in.Changes = append(slices.Clone(in.Changes), testimpact.Change{Path: workflow, Status: 'M'})
	narrow, err := testimpact.ParseLevels("sometimes=function")
	if err != nil {
		t.Fatalf("read the levels: %v", err)
	}
	in.Proven = &testimpact.Proven{Later: true}
	widest := selectPlan(t, in)
	plan, _ := testimpact.OnLevels(in, widest, narrow, nil, "", nil)
	if len(widest.Picks) != 2 || len(plan.Picks) != 1 || plan.Picks[0].Name != "TestF" {
		t.Errorf("picked %+v at the widest levels and %+v at sometimes=function; want two tests, and TestF alone", widest.Picks, plan.Picks)
	}
	if want := []string{leftLater(workflow)}; !slices.Equal(plan.Notes, want) {
		t.Errorf("notes = %q, want %q", plan.Notes, want)
	}
	in.Proven = nil
	later, _ := testimpact.OnLevels(in, selectPlan(t, in), narrow, nil, "", nil)
	if want := []string{workflow + " changed: it runs the tests"}; later.Mode != testimpact.ModeFull || !slices.Equal(later.Full, want) {
		t.Errorf("the later run: %s for %q, want every test for %q", later.Mode, later.Full, want)
	}
}
