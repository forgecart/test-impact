// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
)

// neutralConfig is the config of a repository that says nothing, with the
// fixtures' module prefix.
func neutralConfig() *testimpact.Config {
	cfg := config.Neutral()
	cfg.ModulePrefix = testimpact.FixturePrefix
	return &cfg
}

// oneTestMap is the map of the module e2e with one test that passed.
func oneTestMap() (*testimpact.Map, map[string][]string) {
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/a", Name: "TestA", Passed: true}}}, nil)
	return m, map[string][]string{"e2e/a": {"TestA"}}
}

// A file outside the module that no rule of the config names runs every
// test where otherFiles is full, the default: the selector cannot say what
// it reaches. quiet names files that reach no test; with otherFiles
// reached, such a file reaches what the recordings say, which is nothing.
func TestAFileNoRuleNamesRunsEveryTestByDefault(t *testing.T) {
	t.Parallel()
	m, tests := oneTestMap()
	changes := []testimpact.Change{{Path: "docs/guide.md", Status: 'M'}}
	plan := testimpact.Select(testimpact.Input{Config: neutralConfig(), Map: m, Tests: tests, Source: source{}, Changes: changes})
	if want := []string{"docs/guide.md changed: no rule of the config says what it reaches (otherFiles: full)"}; plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Full, want) {
		t.Errorf("by the neutral config: %s %q, want every test for %q", plan.Mode, plan.Full, want)
	}

	quiet := neutralConfig()
	quiet.Quiet = []string{"docs/"}
	if plan := testimpact.Select(testimpact.Input{Config: quiet, Map: m, Tests: tests, Source: source{}, Changes: changes}); plan.Mode != testimpact.ModeEmpty {
		t.Errorf("with docs/ quiet: %s %q, want no test", plan.Mode, plan.Full)
	}

	reached := neutralConfig()
	reached.OtherFiles = testimpact.OtherFilesReached
	plan = testimpact.Select(testimpact.Input{Config: reached, Map: m, Tests: tests, Source: source{}, Changes: changes})
	if plan.Mode != testimpact.ModeEmpty || !slices.Equal(plan.Unreached, []string{"docs/guide.md"}) {
		t.Errorf("with otherFiles reached: %s %q, unreached %q; want no test, the file reaching none", plan.Mode, plan.Full, plan.Unreached)
	}

	// The same file changed only between the map's commit and the base is
	// no part of the change: it makes no plan full.
	since := testimpact.Select(testimpact.Input{Config: neutralConfig(), Map: m, Tests: tests, Source: source{}, Since: changes})
	if since.Mode == testimpact.ModeFull {
		t.Errorf("the file changed before the base: every test for %q, want the change judged alone", since.Full)
	}

	// Without an nx section a project file is such a file; with one, the
	// project rules judge it.
	project := []testimpact.Change{{Path: "libs/x/project.json", Status: 'M'}}
	plan = testimpact.Select(testimpact.Input{Config: neutralConfig(), Map: m, Tests: tests, Source: source{}, Changes: project})
	if want := []string{"libs/x/project.json changed: no rule of the config says what it reaches (otherFiles: full)"}; plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Full, want) {
		t.Errorf("a project file without nx: %s %q, want every test for %q", plan.Mode, plan.Full, want)
	}
	withNx := neutralConfig()
	withNx.Nx = &testimpact.Nx{ProjectFile: "project.json"}
	if plan := testimpact.Select(testimpact.Input{Config: withNx, Map: m, Tests: tests, Source: source{}, Changes: project}); plan.Mode == testimpact.ModeFull {
		t.Errorf("another project's file with nx: every test for %q, want the readers of the file alone", plan.Full)
	}

	// A file of the module itself is the module's: the recordings say
	// what it reaches, whatever otherFiles says.
	own := []testimpact.Change{{Path: "e2e/a/testdata/x.txt", Status: 'M'}}
	if plan := testimpact.Select(testimpact.Input{Config: neutralConfig(), Map: m, Tests: tests, Source: source{}, Changes: own}); plan.Mode == testimpact.ModeFull {
		t.Errorf("a file of the module: every test for %q, want what the recordings say", plan.Full)
	}
}

// Without a config the selector judges nothing: every test runs.
func TestAPlanWithoutAConfigRunsEveryTest(t *testing.T) {
	t.Parallel()
	m, tests := oneTestMap()
	plan := testimpact.Select(testimpact.Input{Map: m, Tests: tests, Source: source{}})
	if plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Full, []string{"no config was given"}) {
		t.Errorf("without a config: %s %q, want every test", plan.Mode, plan.Full)
	}
}

// A change to the config changes every rule: the default file, and the
// file -config names where it lies under the root, run every test.
func TestAChangeToTheConfigRunsEveryTest(t *testing.T) {
	t.Parallel()
	m, tests := oneTestMap()
	for _, c := range []struct{ file, configFile string }{
		{".testimpact.yaml", ""},
		{".testimpact.yaml", "ci/selector.yaml"},
		{"ci/selector.yaml", "ci/selector.yaml"},
	} {
		cfg := neutralConfig()
		cfg.OtherFiles = testimpact.OtherFilesReached
		cfg.File = c.configFile
		plan := testimpact.Select(testimpact.Input{Config: cfg, Map: m, Tests: tests, Source: source{}, Changes: []testimpact.Change{{Path: c.file, Status: 'M'}}})
		if want := []string{c.file + " changed: the selector's config decides every rule"}; plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Full, want) {
			t.Errorf("%s changed, the config read from %q: %s %q, want every test for %q", c.file, c.configFile, plan.Mode, plan.Full, want)
		}
	}
	cfg := neutralConfig()
	cfg.OtherFiles = testimpact.OtherFilesReached
	if plan := testimpact.Select(testimpact.Input{Config: cfg, Map: m, Tests: tests, Source: source{}, Changes: []testimpact.Change{{Path: "ci/selector.yaml", Status: 'M'}}}); plan.Mode == testimpact.ModeFull {
		t.Errorf("ci/selector.yaml changed, the config read from the default file: every test for %q, want the file judged as any other", plan.Full)
	}
}

// By default every test file counts, whatever its build constraint; with
// build.constraints gate, those the gate's build holds, with build.tags
// and build.cgo.
func TestTheBuildConstraintsSayWhichTestFilesCount(t *testing.T) {
	t.Parallel()
	tagged := []byte("//go:build integration\n\npackage a\n")
	cgo := []byte("//go:build cgo\n\npackage a\n")
	plain := []byte("package a\n")
	neutral := neutralConfig()
	gate := neutralConfig()
	gate.Build.Constraints = testimpact.ConstraintsGate
	tags := neutralConfig()
	tags.Build = testimpact.BuildSettings{Constraints: testimpact.ConstraintsGate, Tags: []string{"integration"}, Cgo: true}
	for _, c := range []struct {
		name string
		cfg  *testimpact.Config
		src  []byte
		want bool
	}{
		{"neutral, a tagged file", neutral, tagged, true},
		{"neutral, a file of cgo", neutral, cgo, true},
		{"gate, a tagged file", gate, tagged, false},
		{"gate, a file of cgo", gate, cgo, false},
		{"gate, a plain file", gate, plain, true},
		{"gate with the tag and cgo, a tagged file", tags, tagged, true},
		{"gate with the tag and cgo, a file of cgo", tags, cgo, true},
	} {
		if got := c.cfg.Built("e2e/a/a_test.go", c.src); got != c.want {
			t.Errorf("%s: built = %v, want %v", c.name, got, c.want)
		}
	}
	if !neutral.AllConstraints() || gate.AllConstraints() {
		t.Errorf("every constraint counts: neutral %v, gate %v; want true and false", neutral.AllConstraints(), gate.AllConstraints())
	}
}
