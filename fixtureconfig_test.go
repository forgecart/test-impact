// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
)

// exampleConfigFile is the config of the example repository the tests'
// fixtures are written for: its paths and their reasons, its kit, its task
// runner, its database files.
const exampleConfigFile = "testdata/example.yaml"

// exampleConfig is the config of a test whose assertions hold the selector
// to the example repository's rules.
func exampleConfig(t *testing.T) *testimpact.Config {
	t.Helper()
	cfg, err := config.Load(exampleConfigFile)
	if err != nil {
		t.Fatalf("read the config %s: %v", exampleConfigFile, err)
	}
	return &cfg
}

// fixtureConfig is the config of a test whose assertions need no rule of
// the example repository: the neutral config with the fixtures' module
// prefix, the gate's build of the test files, every file outside the module
// left to the rules of any change, and Nx's project files.
func fixtureConfig(t *testing.T) *testimpact.Config {
	t.Helper()
	cfg := config.Neutral()
	cfg.ModulePrefix = testimpact.FixturePrefix
	cfg.OtherFiles = testimpact.OtherFilesReached
	cfg.Build.Constraints = testimpact.ConstraintsGate
	cfg.Nx = &testimpact.Nx{ProjectFile: "project.json"}
	return &cfg
}

// withArguments is a copy of cfg with the database functions believed to
// change only the table their argument names (Database.ArgumentFunctions)
// set to fns, for a test whose catalog holds its own body of one.
func withArguments(cfg *testimpact.Config, fns map[string]string) *testimpact.Config {
	with := *cfg
	with.Database.ArgumentFunctions = maps.Clone(fns)
	return &with
}
