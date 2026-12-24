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

// earlier is the earlier head of the change in these tests.
const earlier = "e4e4e4e4e4e4e4e4e4e4e4e4e4e4e4e4e4e4e4e4"

// noted is the note of a file the run at earlier answers for.
func noted(file string) string {
	return "-proven " + earlier + ": " + file + " changed, but every test ran and passed at that commit with the file as it is now, which is enough for it (once): it is judged as any other file"
}

// onceConfig is a config whose rules of every test are marked Once but for
// those of tools/gen.sh and of one workflow. Its otherFiles is full, the
// default.
func onceConfig() *testimpact.Config {
	cfg := neutralConfig()
	cfg.FullRun = []testimpact.Rule{
		{Pattern: ".github/workflows/", Why: "the workflows run the tests", Once: true},
		{Pattern: ".github/workflows/images.yml", Why: "it builds what the tests run on"},
		{Pattern: ".github/workflows/record.yml", Why: "it records the map", RecordingOnly: true},
		{Pattern: "tools/steps/", Why: "the steps of the gate", Once: true, Selector: true, Except: []string{"doc.go"}},
		{Pattern: "tools/pins/", Why: "the pinned tools", Once: true},
		{Pattern: "tools/gen.sh", Why: "it generates code"},
		{Pattern: "tools/project.json", Why: "its targets run the gate", Once: true},
		{Pattern: "tools/kube.sh", Why: "it starts the test servers", Once: true},
	}
	cfg.Tooling = []testimpact.Tool{{Path: "tools/kube.sh", Package: "tools/steps", Why: "the version of the test servers"}}
	cfg.Nx = &testimpact.Nx{ProjectFile: "project.json"}
	return cfg
}

// configAt is onceConfig as the config that file is, and marks the paths once
// besides: its own, for one that marks itself.
func configAt(file string, paths ...string) *testimpact.Config {
	cfg := onceConfig()
	cfg.File = file
	for _, path := range paths {
		cfg.FullRun = append(cfg.FullRun, testimpact.Rule{Pattern: path, Why: "the selector's config", Once: true})
	}
	return cfg
}

// A rule of every test marked once says nothing of a file that an earlier
// run of every test answers for. The file is then judged as any file is, and
// every other rule holds.
func TestAFileARunOfEveryTestAnswersForRunsNoTestByARuleMarkedOnce(t *testing.T) {
	t.Parallel()
	const (
		workflow = ".github/workflows/ci.yml"
		pin      = "tools/pins/lint/go.mod"
		steps    = "tools/steps/steps.go"
	)
	const (
		selector = "ci/selector.yaml"
		decides  = " changed: the selector's config decides every rule"
	)
	recorded := configAt(testimpact.DefaultConfigFile)
	recorded.FullRun = append(recorded.FullRun, testimpact.Rule{Pattern: testimpact.DefaultConfigFile, Why: "it decides what is recorded", RecordingOnly: true})
	cases := []struct {
		name string
		cfg  *testimpact.Config // onceConfig by default
		// changed are the changed files with their text in the tree under
		// test; files those the run answers for, by default every changed one.
		changed map[string]string
		files   []string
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
		{name: "a workflow", changed: map[string]string{workflow: "a"}, noted: []string{workflow}},
		{
			name: "a workflow a test opened", changed: map[string]string{workflow: "a"}, read: workflow,
			want: []string{"TestData"}, reason: "opened " + workflow + ", which changed", noted: []string{workflow},
		},
		{
			name: "a Go file of the gate", changed: map[string]string{steps: "package steps\n\n// Run runs the steps.\nfunc Run() int {\n\treturn 2\n}\n"},
			want: []string{"TestData", "TestRun"}, reason: "opened " + steps + ", which changed", noted: []string{steps},
		},
		{
			// No rule takes the file for its comments, whatever ran before.
			name: "the comments of a Go file", changed: map[string]string{steps: "package steps\n\n// Run runs every step.\nfunc Run() int {\n\treturn 1\n}\n"},
			want: []string{"TestData"}, reason: "opened " + steps + ", which changed",
		},
		{name: "two workflows", changed: map[string]string{workflow: "a", ".github/workflows/lint.yml": "a"}, noted: []string{workflow, ".github/workflows/lint.yml"}},
		{
			name: "a second file the run does not answer for", changed: map[string]string{workflow: "a", ".github/workflows/lint.yml": "a"}, files: []string{workflow},
			full: []string{".github/workflows/lint.yml changed: the workflows run the tests"}, noted: []string{workflow},
		},
		{
			name: "a run that answers for another file alone", changed: map[string]string{workflow: "a"}, files: []string{".github/workflows/lint.yml"},
			full: []string{workflow + " changed: the workflows run the tests"},
		},
		{name: "a rule not marked once", changed: map[string]string{"tools/gen.sh": "a"}, full: []string{"tools/gen.sh changed: it generates code"}},
		{
			name: "a second rule, not marked once", changed: map[string]string{".github/workflows/images.yml": "a"},
			full: []string{".github/workflows/images.yml changed: it builds what the tests run on"},
		},
		{name: "a second rule that the recording alone reads", changed: map[string]string{".github/workflows/record.yml": "a"}, noted: []string{".github/workflows/record.yml"}},
		{
			name: "a file no rule lists", changed: map[string]string{"docs/a.md": "a"},
			full: []string{"docs/a.md changed: no rule of the config says what it reaches (otherFiles: full)"},
		},
		{
			name: "the config", cfg: configAt(testimpact.DefaultConfigFile, testimpact.DefaultConfigFile), changed: map[string]string{testimpact.DefaultConfigFile: "a"},
			noted: []string{testimpact.DefaultConfigFile},
		},
		{
			name: "the config, which nothing marks", cfg: configAt(testimpact.DefaultConfigFile), changed: map[string]string{testimpact.DefaultConfigFile: "a"},
			full: []string{testimpact.DefaultConfigFile + decides},
		},
		{
			name: "a config of another name", cfg: configAt(selector, selector), changed: map[string]string{selector: "a"},
			noted: []string{selector},
		},
		{
			name: "a config of another name, which nothing marks", cfg: configAt(selector), changed: map[string]string{selector: "a"},
			full: []string{selector + decides},
		},
		{
			// None of them is a word on the config's own file.
			name: "a config whose directory, whose name elsewhere and the default one are marked", cfg: configAt(selector, "ci/", "**/selector.yaml", testimpact.DefaultConfigFile), changed: map[string]string{selector: "a"},
			full: []string{selector + decides},
		},
		{
			// A rule for the recording takes no file of a change.
			name: "a config that a rule for the recording lists", cfg: recorded, changed: map[string]string{testimpact.DefaultConfigFile: "a"},
			full: []string{testimpact.DefaultConfigFile + decides},
		},
		{
			name: "the default config beside one of another name, which marks both", cfg: configAt(selector, selector, testimpact.DefaultConfigFile), changed: map[string]string{testimpact.DefaultConfigFile: "a"},
			full: []string{testimpact.DefaultConfigFile + decides},
		},
		{
			name: "the default config beside one outside the workspace, which marks it", cfg: configAt("", testimpact.DefaultConfigFile), changed: map[string]string{testimpact.DefaultConfigFile: "a"},
			full: []string{testimpact.DefaultConfigFile + decides},
		},
		{name: "the workspace file", changed: map[string]string{"go.work": "a"}, full: []string{"go.work changed: the workspace decides which modules every test binary is built from"}},
		{name: "the workspace's sums", changed: map[string]string{"go.work.sum": "a"}, full: []string{"go.work.sum changed: the workspace decides which modules every test binary is built from"}},
		{
			// The tools are read first.
			name: "a tool's file", changed: map[string]string{"tools/kube.sh": "a"},
			want: []string{"TestRun"}, reason: "executed the package tools/steps, and tools/kube.sh changed: the version of the test servers",
		},
		{
			name: "the module's own project file", changed: map[string]string{"tools/project.json": "a"},
			full: []string{"tools/project.json changed: the module's own project file: its targets decide how its tests run"}, noted: []string{"tools/project.json"},
		},
		{name: "a pinned tool that moves no version", changed: map[string]string{pin: "a"}, build: &testimpact.BuildList{}, noted: []string{pin}},
		{
			name: "a pinned tool, and versions that are not known", changed: map[string]string{pin: "a"}, build: &testimpact.BuildList{Problem: "it does not parse"},
			full: []string{pin + " changed: it does not parse"}, noted: []string{pin},
		},
		{
			// The built-in rule holds, and is not marked once.
			name: "a pinned tool, and versions nobody worked out", changed: map[string]string{pin: "a"},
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
			cfg := c.cfg
			if cfg == nil {
				cfg = onceConfig()
			}
			if c.files == nil {
				c.files = slices.Collect(maps.Keys(c.changed))
			}
			proven := &testimpact.Proven{Commit: earlier, Files: map[string]bool{}}
			for _, file := range c.files {
				proven.Files[file] = true
			}
			updated := maps.Clone(tree)
			var changes []testimpact.Change
			for file, text := range c.changed {
				updated[file] = text
				if tree[file] == "" {
					tree[file] = "before"
				}
				changes = append(changes, testimpact.Change{Path: file, Status: 'M'})
			}
			in := testimpact.Input{
				Config: cfg, Map: m, Tests: tests, Blocks: true, Changes: changes, BuildList: c.build, Proven: proven,
				Source: source{old: tree, updated: updated},
			}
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
				want = append(want, noted(file))
				if !cfg.Spared(proven, file) {
					t.Errorf("Spared(%s) = false, and the plan spares it", file)
				}
			}
			if !slices.Equal(plan.Notes, want) {
				t.Errorf("notes = %q, want %q", plan.Notes, want)
			}
			// Without the run each rule takes its files as ever.
			in.Proven = nil
			without := selectPlan(t, in)
			if len(without.Notes) > 0 || len(c.noted) > 0 && without.Mode != testimpact.ModeFull {
				t.Errorf("without the earlier run: %s, notes %q; want every test for %q, and no note", without.Mode, without.Notes, c.noted)
			}
		})
	}
}

// A file is spared where the run answers for it, a rule of every test takes
// it in the plan of a change, and each such rule is marked once.
func TestAFileIsSparedWhereEachRuleThatTakesItIsMarkedOnce(t *testing.T) {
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
		proven := &testimpact.Proven{Commit: earlier, Files: map[string]bool{file: true}}
		if got := cfg.Spared(proven, file); got != want {
			t.Errorf("Spared(%s) = %t, want %t", file, got, want)
		}
		if other := (&testimpact.Proven{Commit: earlier, Files: map[string]bool{"b": true}}); cfg.Spared(nil, file) || cfg.Spared(other, file) {
			t.Errorf("%s is spared without a run that answers for it", file)
		}
	}
}

// A commit that is not used changes no plan, and every plan says why.
func TestACommitThatIsNotUsedChangesNoPlan(t *testing.T) {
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
		in.Proven = &testimpact.Proven{Commit: earlier, Problem: "the commit is not in this clone"}
		with := selectPlan(t, in)
		if with.Mode != c.mode || without.Mode != c.mode || !slices.Equal(with.Full, without.Full) {
			t.Errorf("%s: %s for %q; want %s for %q as without the commit", c.name, with.Mode, with.Full, c.mode, without.Full)
		}
		if want := []string{"-proven " + earlier + " is not used: the commit is not in this clone"}; !slices.Equal(with.Notes, want) {
			t.Errorf("%s: notes = %q, want %q", c.name, with.Notes, want)
		}
	}
}

// The log says what became of the earlier run, for a plan of every test too,
// which prints no other note.
func TestThePrintedPlanSaysWhatAnEarlierRunAnsweredFor(t *testing.T) {
	t.Parallel()
	const other = "db/a.sql was added and touches: table public.a"
	plan := testimpact.Plan{Module: "e2e", MapCommit: "c0", Mode: testimpact.ModeFull, Changed: 2, Tests: 9, Full: []string{"b.yml changed: b"}, Notes: []string{noted("a.yml"), other}}
	print := func() string {
		var out bytes.Buffer
		plan.Print(&out)
		return out.String()
	}
	if want := "testimpact: e2e: map of c0, 2 changed files since\ntestimpact: e2e: ALL 9 tests run\n  b.yml changed: b\ntestimpact: " + noted("a.yml") + "\n"; print() != want {
		t.Errorf("printed:\n%s\nwant:\n%s", print(), want)
	}
	plan.Mode = testimpact.ModeEmpty
	if want := "testimpact: " + noted("a.yml") + "\ntestimpact: " + other + "\n"; strings.Count(print(), want) != 1 || strings.Count(print(), earlier) != 1 {
		t.Errorf("printed:\n%s\nwant each note once", print())
	}
}

// What a config ran every test for is what a plan by it answers with every
// test, whatever the map holds.
func TestAConfigRunsEveryTestForTheFilesOfItsRules(t *testing.T) {
	t.Parallel()
	const run = "package steps\n\n// Run runs the steps.\nfunc Run() int {\n\treturn 1\n}\n"
	cases := []struct {
		name, file string
		// was and is are the file before and after, "" where it is not there.
		was, is string
		want    bool
	}{
		{"a rule marked once", ".github/workflows/ci.yml", "a", "b", true},
		{"a rule not marked once", "tools/gen.sh", "a", "b", true},
		{"a file that came", ".github/workflows/ci.yml", "", "b", true},
		{"a file that went", ".github/workflows/ci.yml", "a", "", true},
		{"the config", testimpact.DefaultConfigFile, "a", "b", true},
		{"a rule the recording alone reads", "tools/record.sh", "a", "b", false},
		{"a file the rule excepts", "tools/steps/doc.go", "package steps\n", "package steps\n\nconst A = 1\n", false},
		{"a test file of the selector's own code", "tools/steps/steps_test.go", "package steps\n", "package steps\n\nconst A = 1\n", false},
		{"the code of a Go file", "tools/steps/steps.go", run, strings.Replace(run, "return 1", "return 2", 1), true},
		{"the comments of a Go file", "tools/steps/steps.go", run, strings.Replace(run, "the steps", "every step", 1), false},
		{"a file a tool takes before the rule", "tools/kube.sh", "a", "b", false},
		{"a pinned tool", "tools/pins/lint/go.mod", "a", "b", true},
		{"a module's go.mod, which its versions may answer for", "libs/a/go.mod", "a", "b", false},
		{"a file no rule lists", "docs/a.md", "a", "b", false},
	}
	for _, c := range cases {
		cfg := onceConfig()
		cfg.FullRun = append(cfg.FullRun, testimpact.Rule{Pattern: "tools/record.sh", Why: "it records the map", RecordingOnly: true})
		change := testimpact.Change{Path: c.file, Status: 'M'}
		trees := source{old: map[string]string{c.file: c.was}, updated: map[string]string{c.file: c.is}}
		switch "" {
		case c.was:
			change.Status = 'A'
			delete(trees.old, c.file)
		case c.is:
			change.Status = 'D'
			delete(trees.updated, c.file)
		}
		if got := cfg.EveryTest([]testimpact.Change{change}, trees); got[c.file] != c.want {
			t.Errorf("%s: EveryTest = %v, want %s: %t", c.name, got, c.file, c.want)
		}
	}
}
