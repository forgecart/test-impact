// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
)

// fixtureConfigText is the config of a test whose assertions need no rule
// of the example repository (exampleConfigFile), as the fixtures were
// written for: the fixtures' module prefix, the gate's build of the test
// files, every file outside the module left to the rules of any change,
// Nx's project files, a kit of the default variables that is handed a copy
// of db/ by a variable of its own, and the trunk and the workflows the
// fixtures name.
const fixtureConfigText = `version: 1
module:
  prefix: ` + fixturePrefix + `
otherFiles: reached
build: {constraints: gate}
nx: {projectFile: project.json}
kit:
  protocol: use-v1
  dirVar: TESTIMPACT_DB_DIR
  copy: {from: db, dirs: [migrations, fixtures], files: [roles.sql], requires: migrations}
github: {trunk: main, mapWorkflow: .github/workflows/record.yml, gateWorkflow: .github/workflows/ci.yml}
`

// fixtureConfigFile is the config file of a test whose assertions need no
// rule of the example repository: a file of fixtureConfigText.
func fixtureConfigFile(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "fixture.testimpact.yaml")
	if err := os.WriteFile(file, []byte(fixtureConfigText), 0o600); err != nil {
		t.Fatalf("write the fixtures' config: %v", err)
	}
	return file
}

// exampleConfigFile is the config of the example repository the tests'
// fixtures are written for: its kit, its task runner, its GitHub names, its
// paths and their reasons.
func exampleConfigFile(t *testing.T) string {
	t.Helper()
	file, err := filepath.Abs(filepath.Join("..", "..", "testdata", "example.yaml"))
	if err != nil {
		t.Fatalf("find the example config: %v", err)
	}
	return file
}

// loadConfig reads a config file of the tests.
func loadConfig(t *testing.T, file string) *testimpact.Config {
	t.Helper()
	cfg, err := config.Load(file)
	if err != nil {
		t.Fatalf("read the config %s: %v", file, err)
	}
	return &cfg
}

// exampleConfig is the config of exampleConfigFile.
func exampleConfig(t *testing.T) *testimpact.Config {
	t.Helper()
	return loadConfig(t, exampleConfigFile(t))
}

// fixtureConfig is the config of fixtureConfigFile.
func fixtureConfig(t *testing.T) *testimpact.Config {
	t.Helper()
	return loadConfig(t, fixtureConfigFile(t))
}

// readsConfig reports whether a subcommand reads the selector's config.
func readsConfig(subcommand string) bool {
	switch subcommand {
	case "plan", "record", "merge", "fetch", "selections", "backstop", "compare", "prune", "run", "modules", "import":
		return true
	}
	return false
}

// withConfig returns args with -config file after the subcommand, where
// the subcommand reads the config and args name none; and with -module e2e,
// the fixtures' module, where the subcommand takes the module and args name
// none.
func withConfig(args []string, file string) []string {
	if len(args) == 0 {
		return args
	}
	if (args[0] == "plan" || args[0] == "record" || args[0] == "fetch") && !slices.Contains(args, "-module") {
		args = append([]string{args[0], "-module", "e2e"}, args[1:]...)
	}
	if !readsConfig(args[0]) || slices.Contains(args, "-config") {
		return args
	}
	return append([]string{args[0], "-config", file}, args[1:]...)
}

// flagOf returns the value args give a flag, or def.
func flagOf(args []string, name, def string) string {
	for i, arg := range args {
		if arg == name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return def
}

// workspace gives the clone the go.work of a workspace of the one module
// the subcommand names, and that module's go.mod, where the clone has no
// go.work: plan, record and import hold the config's module prefix to the
// tree's workspace (config.Resolve). They are written into the working
// tree, and given as the files of the commit -head names.
func (c *clone) workspace(args []string) {
	c.t.Helper()
	if len(args) == 0 || (args[0] != "plan" && args[0] != "record" && args[0] != "import") {
		return
	}
	module := strings.TrimSuffix(flagOf(args, "-module", "e2e"), "/")
	work := "go 1.27\n\nuse ./" + module + "\n"
	mod := "module " + fixturePrefix + module + "\n\ngo 1.27\n"
	if _, err := os.Stat(filepath.Join(c.root, "go.work")); err != nil {
		c.write("go.work", work)
		if _, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(module), "go.mod")); err != nil {
			c.write(module+"/go.mod", mod)
		}
	}
	if head := flagOf(args, "-head", ""); head != "" {
		if _, ok := c.blobs[head+":go.work"]; !ok {
			c.blobs[head+":go.work"] = work
			if _, ok := c.blobs[head+":"+module+"/go.mod"]; !ok {
				c.blobs[head+":"+module+"/go.mod"] = mod
			}
		}
	}
}

// kitVar returns the name of the kit's variable of the clone's config,
// which: "use", "catalog", "catalogs" or "dir"; "" for a config without a
// kit. The
// tests' processes ask it while the command runs, by the config do read.
func (c *clone) kitVar(which string) string {
	cfg := c.cfg
	if cfg == nil {
		cfg = loadConfig(c.t, c.config)
	}
	if cfg.Kit == nil {
		return ""
	}
	switch which {
	case "use":
		return cfg.Kit.UseVar
	case "catalog":
		return cfg.Kit.CatalogVar
	case "catalogs":
		return cfg.Kit.CatalogsVar
	case "dir":
		return cfg.Kit.DirVar
	}
	return ""
}
