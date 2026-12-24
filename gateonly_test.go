// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// gateConfig is a config whose rules of every test are of paths the gate
// alone reads, but for those of the code generator, of one workflow and of the
// recording's. Its otherFiles is full, the default.
func gateConfig() *testimpact.Config {
	cfg := neutralConfig()
	cfg.File = testimpact.DefaultConfigFile
	cfg.FullRun = []testimpact.Rule{
		{Pattern: ".github/workflows/", Why: "the workflows run the tests", GateOnly: true, Once: true},
		{Pattern: ".github/workflows/images.yml", Why: "it builds what the tests run on"},
		{Pattern: ".github/workflows/record.yml", Why: "it records the map", RecordingOnly: true},
		{Pattern: "tools/steps/", Why: "the steps of the gate", GateOnly: true, Except: []string{"doc.go"}},
		{Pattern: "ci/", Why: "the gate's scripts", GateOnly: true, Except: []string{"*.md"}},
		{Pattern: "tools/pins/", Why: "the pinned tools", GateOnly: true},
		{Pattern: "tools/own/", Why: "the selector's own code", Selector: true},
		{Pattern: "tools/own/gate/", Why: "the gate's part of it", GateOnly: true},
		{Pattern: "tools/gen.sh", Why: "it generates code"},
		{Pattern: "tools/project.json", Why: "its targets run the gate", GateOnly: true},
		{Pattern: "**/go.work", Why: "no word on the workspace's own", GateOnly: true},
	}
	cfg.Nx = &testimpact.Nx{ProjectFile: "project.json"}
	return cfg
}

// Where every test runs after a merge, recorded or plainly, a file that the
// gate alone reads asks for no new record: it is judged as any file is, and
// every other rule holds. In every other plan, a change's and that of a
// recording beside which nothing runs, every test runs for it as before.
func TestAFileTheGateAloneReadsAsksForNoRecording(t *testing.T) {
	t.Parallel()
	const (
		workflow = ".github/workflows/ci.yml"
		pin      = "tools/pins/lint/go.mod"
		steps    = "tools/steps/steps.go"
		doc      = "tools/steps/doc.go"
		run      = "package steps\n\n// Run runs the steps.\nfunc Run() int {\n\treturn 1\n}\n"
		docCode  = "// Package steps runs the gate's steps.\npackage steps\n\nfunc Doc() string { return \"steps\" }\n"
	)
	for _, c := range []struct {
		name  string
		edits map[string]beforeAfter
		// read is a file TestData opened when it was recorded.
		read  string
		build *testimpact.BuildList
		want  []string
		// full are the reasons of a plan of every test; noted the files the
		// plan notes.
		full, noted []string
		// quiet says that the file is of no rule without RunsRest either.
		quiet bool
	}{
		{name: "the gate's workflow", edits: map[string]beforeAfter{workflow: {"a", "b"}}, noted: []string{workflow}},
		{name: "a new one, and one that went", edits: map[string]beforeAfter{workflow: {"", "b"}, ".github/workflows/lint.yml": {"a", ""}}, noted: []string{workflow, ".github/workflows/lint.yml"}},
		{name: "one a test opened", edits: map[string]beforeAfter{workflow: {"a", "b"}}, read: workflow, want: []string{"TestData"}, noted: []string{workflow}},
		{name: "one and code", edits: map[string]beforeAfter{workflow: {"a", "b"}, doc: {docCode, strings.Replace(docCode, "\"steps\"", "\"the steps\"", 1)}}, want: []string{"TestRun"}, noted: []string{workflow}},
		{name: "a Go file of the gate", edits: map[string]beforeAfter{steps: {run, strings.Replace(run, "return 1", "return 2", 1)}}, want: []string{"TestData", "TestRun"}, noted: []string{steps}},
		{name: "the comments of one, which no rule takes", edits: map[string]beforeAfter{steps: {run, strings.Replace(run, "the steps", "every step", 1)}}, want: []string{"TestData"}, quiet: true},
		{name: "one and a file whose rule has no mark", edits: map[string]beforeAfter{workflow: {"a", "b"}, "tools/gen.sh": {"a", "b"}}, full: []string{"tools/gen.sh changed: it generates code"}, noted: []string{workflow}},
		{name: "a file that a rule without the mark takes too", edits: map[string]beforeAfter{".github/workflows/images.yml": {"a", "b"}}, full: []string{".github/workflows/images.yml changed: the workflows run the tests"}},
		{name: "a file that the recording reads by another rule", edits: map[string]beforeAfter{".github/workflows/record.yml": {"a", "b"}}, full: []string{".github/workflows/record.yml changed: the workflows run the tests"}},
		{name: "a file of the selector's own code", edits: map[string]beforeAfter{"tools/own/gate/gate.sh": {"a", "b"}}, full: []string{"tools/own/gate/gate.sh changed: the selector's own code"}},
		{name: "a test file there, which that rule does not take", edits: map[string]beforeAfter{"tools/own/gate/gate_test.go": {"", "package gate\n"}}, noted: []string{"tools/own/gate/gate_test.go"}},
		{name: "a file the marked rule excepts, which no other lists", edits: map[string]beforeAfter{"ci/gate.sh": {"a", "b"}, "ci/README.md": {"a", "b"}}, full: []string{"ci/README.md changed: no rule of the config says what it reaches (otherFiles: full)"}, noted: []string{"ci/gate.sh"}},
		{name: "a file no rule lists", edits: map[string]beforeAfter{workflow: {"a", "b"}, "docs/a.md": {"a", "b"}}, full: []string{"docs/a.md changed: no rule of the config says what it reaches (otherFiles: full)"}, noted: []string{workflow}},
		{name: "the config", edits: map[string]beforeAfter{testimpact.DefaultConfigFile: {"a", "b"}}, full: []string{testimpact.DefaultConfigFile + " changed: the selector's config decides every rule"}},
		{name: "the workspace file, which a marked pattern takes too", edits: map[string]beforeAfter{"go.work": {"a", "b"}}, full: []string{"go.work changed: the workspace decides which modules every test binary is built from"}},
		{name: "the module's own project file", edits: map[string]beforeAfter{"tools/project.json": {"a", "b"}}, full: []string{"tools/project.json changed: the module's own project file: its targets decide how its tests run"}, noted: []string{"tools/project.json"}},
		{name: "a pinned tool that moves no version", edits: map[string]beforeAfter{pin: {"a", "b"}}, build: &testimpact.BuildList{}, noted: []string{pin}},
		{name: "a pinned tool, and versions that are not known", edits: map[string]beforeAfter{pin: {"a", "b"}}, build: &testimpact.BuildList{Problem: "it does not parse"}, full: []string{pin + " changed: it does not parse"}, noted: []string{pin}},
		{name: "a pinned tool, and versions nobody worked out", edits: map[string]beforeAfter{pin: {"a", "b"}}, full: []string{pin + " changed: a module's requirements decide what every test binary is built from"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := stepsFixture()
			for i := range m.Tests {
				if m.Tests[i].Name == "TestData" && c.read != "" {
					m.Tests[i].Read = append(m.Tests[i].Read, c.read)
				}
			}
			changes, trees := changedFrom(tree, c.edits)
			in := testimpact.Input{Config: gateConfig(), Map: m, Tests: tests, Changes: changes, BuildList: c.build, Source: trees, Carries: true, RunsRest: true}
			plan := selectPlan(t, in)
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Name)
			}
			if len(c.full) > 0 {
				if plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Full, c.full) {
					t.Errorf("%s for %q, want every test recorded for %q", plan.Mode, plan.Full, c.full)
				}
			} else if plan.Mode == testimpact.ModeFull || !slices.Equal(got, c.want) {
				t.Errorf("%s %q for %q, want %q recorded", plan.Mode, got, plan.Full, c.want)
			}
			var want []string
			for _, file := range slices.Sorted(slices.Values(c.noted)) {
				want = append(want, file+" changed, which the gate alone reads (gateOnly): it asks for no recording of every test, and is judged as any other file")
			}
			if !slices.Equal(plan.Notes, want) {
				t.Errorf("notes = %q, want %q", plan.Notes, want)
			}
			// A recording beside which nothing runs, and the gate's plan.
			in.RunsRest = false
			alone := selectPlan(t, in)
			in.Carries, in.Blocks = false, true
			for what, other := range map[string]testimpact.Plan{"a recording alone": alone, "the gate's": selectPlan(t, in)} {
				if (other.Mode == testimpact.ModeFull) == c.quiet || len(other.Notes) > 0 {
					t.Errorf("the plan of %s = %s for %q, notes %q; want every test: %v, and no note", what, other.Mode, other.Full, other.Notes, !c.quiet)
				}
			}
		})
	}
}
