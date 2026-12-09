// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// neutralConfigFile is a config file that says its version alone.
func neutralConfigFile(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "neutral.yaml")
	if err := os.WriteFile(file, []byte("version: 1\n"), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	return file
}

// plan, record and fetch take the module by name: no module is assumed.
func TestTheModuleIsAlwaysNamed(t *testing.T) {
	t.Parallel()
	cfg := neutralConfigFile(t)
	out := filepath.Join(t.TempDir(), "out")
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"plan", "-config", cfg, "-root", t.TempDir(), "-out", out}, "plan takes -module"},
		{[]string{"record", "-config", cfg, "-root", t.TempDir(), "-out", out}, "record takes -module"},
		{[]string{"fetch", "-config", cfg, "-repo", "o/r", "-branch", "main", "-workflow", ".github/workflows/map.yml", "-out", out}, "fetch takes -module"},
	} {
		err := run(context.Background(), c.args, func(string) string { return "" }, nil, io.Discard, io.Discard)
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s without -module: %v, want %s saying %q", c.args[0], err, entry.CodeUsage, c.says)
		}
	}
}

// The trunk and the workflows come from the flags or the config's github
// section; a config without them asks for the flags.
func TestGitHubsNamesComeFromTheFlagsOrTheConfig(t *testing.T) {
	t.Parallel()
	cfg := neutralConfigFile(t)
	out := filepath.Join(t.TempDir(), "out")
	noToken := func(string) string { return "" }
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"fetch", "-config", cfg, "-repo", "o/r", "-module", "e2e", "-out", out}, "github.trunk"},
		{[]string{"fetch", "-config", cfg, "-repo", "o/r", "-module", "e2e", "-branch", "main", "-out", out}, "github.mapWorkflow"},
		// With both, the token is what is missing.
		{[]string{"fetch", "-config", cfg, "-repo", "o/r", "-module", "e2e", "-branch", "main", "-workflow", ".github/workflows/map.yml", "-out", out}, tokenVariable},
	} {
		err := run(context.Background(), c.args, noToken, nil, io.Discard, io.Discard)
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%q: %v, want %s saying %q", c.args, err, entry.CodeUsage, c.says)
		}
	}
}

// prune leaves out jobs of the workspace's task runner: a config without
// the nx section has none it could judge.
func TestPruneNeedsTheTaskRunner(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	matrix := filepath.Join(dir, "matrix.json")
	if err := os.WriteFile(matrix, []byte(`[{"project":"e2e:e2e","dir":"e2e"}]`), 0o600); err != nil {
		t.Fatalf("write the matrix: %v", err)
	}
	err := run(context.Background(), []string{"prune", "-config", neutralConfigFile(t), "-matrix", matrix, "-plans", dir, "-mode", "on", "-out", filepath.Join(dir, "out")}, os.Getenv, nil, io.Discard, io.Discard)
	if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), "nx") {
		t.Errorf("prune by a config without nx: %v, want %s naming the nx section", err, entry.CodeUsage)
	}
}

// The outputs name the CI check that runs the plans as names.gate says.
func TestTheGateIsNamedAsTheConfigSays(t *testing.T) {
	t.Parallel()
	const test = "libs/host TestA"
	head := strings.Repeat("f", 40)
	read := selectionsRead{Head: head, Landings: []landing{{
		Commit: strings.Repeat("a", 40), PullRequest: 2, Runs: []int64{2}, Conclusion: "success",
		Selections: map[string]gateSelection{"libs/host": {Run: 2, Mode: testimpact.ModePicked, Tests: 9, Changed: 1, Picks: []string{test}}},
	}}, After: map[string]int{"libs/host": 1}}
	data, err := json.Marshal(read)
	if err != nil {
		t.Fatalf("write the selections: %v", err)
	}
	file := filepath.Join(t.TempDir(), "selections.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatalf("write the selections: %v", err)
	}
	for gate, want := range map[string]string{
		"gate": "the gate's merge-queue run 2 of #2 selected it: a flake, or a fault of the queue",
		"CI":   "the CI's merge-queue run 2 of #2 selected it: a flake, or a fault of the queue",
	} {
		held, problem := holdAgainst(file, &recordingPlan{Plan: testimpact.Plan{Module: "libs/host"}}, recordedTests{Commit: head, Failed: []string{test}}, gate)
		if held == nil || len(held.verdicts) != 1 || held.verdicts[0].why != want {
			t.Errorf("named %s: %+v, %q; want one verdict saying %q", gate, held, problem, want)
		}
	}
}

// run builds the tests as the config's build section says: with its tags.
func TestRunPassesTheConfigsBuildTags(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.work"), []byte("go 1.27\n\nuse ./e2e\n"), 0o600); err != nil {
		t.Fatalf("write go.work: %v", err)
	}
	data, err := json.Marshal(testimpact.Plan{Module: "e2e", Mode: testimpact.ModePicked, Runs: []testimpact.Run{{Packages: []string{"./host"}, Pattern: "^(TestA)$"}}})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	plan := filepath.Join(dir, "plan.json")
	if err := os.WriteFile(plan, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	cfg := filepath.Join(t.TempDir(), "tags.yaml")
	if err := os.WriteFile(cfg, []byte("version: 1\nbuild: {constraints: gate, tags: [integration, slow]}\n"), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	for file, want := range map[string]string{
		neutralConfigFile(t): "testimpact: e2e: go test -count=1 -run '^(TestA)$' ./host\n",
		cfg:                  "testimpact: e2e: go test -count=1 -tags=integration,slow -run '^(TestA)$' ./host\n",
	} {
		var stdout strings.Builder
		if err := run(context.Background(), []string{"run", "-n", "-config", file, "-root", dir, "-plan", plan}, os.Getenv, nil, &stdout, io.Discard); err != nil || stdout.String() != want {
			t.Errorf("run -n by %s: printed %q, %v; want %q", filepath.Base(file), stdout.String(), err, want)
		}
	}
}
