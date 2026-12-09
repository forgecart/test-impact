// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// A file that says its version alone is the neutral config: every
// default, no kit, no task runner, no module prefix.
func TestAFileOfItsVersionAloneIsTheNeutralConfig(t *testing.T) {
	t.Parallel()
	got, err := config.Parse([]byte("version: 1\n"), "x.yaml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if want := config.Neutral(); !reflect.DeepEqual(got, want) {
		t.Errorf("parsed %+v, want the neutral config %+v", got, want)
	}
	n := config.Neutral()
	if n.OtherFiles != testimpact.OtherFilesFull || n.Build.Constraints != testimpact.ConstraintsAll || n.Kit != nil || n.Nx != nil || n.ModulePrefix != "" ||
		n.Database.DefaultSchema != "public" || n.GitHub.MapArtifact != "test-impact-map-" || n.GitHub.SelectionArtifact != "test-impact-selection-" ||
		n.GitHub.Trunk != "" || n.Names.Gate != "gate" || n.Record.MaxAutoLanes != 16 {
		t.Errorf("the neutral config = %+v", n)
	}
}

// What a file says is what the config holds, and the defaults of a kit
// fill what the kit leaves out.
func TestAConfigHoldsWhatItsFileSays(t *testing.T) {
	t.Parallel()
	const file = `version: 1
module: {prefix: example.com/shop/}
fullRun:
  - {path: ci/build.sh, why: "it builds every binary", selector: true}
  - {path: "**/Makefile", why: "a make file builds the tests", recordingOnly: true}
tooling:
  - {path: tools/gen/, package: tools/gen, why: "it generates code"}
shared:
  - {paths: [testdata/seed*], package: kit/seed, entry: "kit/seed/seed.go#Load", builders: ["kit/seed/seed.go#Builder.Build"], why: "the seed rows"}
registries:
  - {package: app/plugins, var: registry, writers: [Register], helpers: [mustAdd], readers: ["app/plugins/run.go#All"], why: "the plugins"}
otherFiles: reached
quiet: [docs/, "**/README.md"]
build: {constraints: gate, cgo: true, tags: [integration]}
generated:
  dirs: [gen]
  from: [api/]
  fromContaining: [/queries/]
  proto: {root: api, importsEvery: [cmd/client/gen]}
  sqlc: {queries: queries, gen: gen, configs: sql, configOut: "svc/{name}/gen", queriesPackage: {from: /queries/, to: /gen}}
database:
  roles: [sql/roles.sql]
  migrations: [sql/migrations/]
  fixtures: [sql/fixtures/]
  fixturesDir: sql/fixtures
  defaultSchema: app
  filesMap: {embeddedOpen: "sql/embed.go#files.Open", embeddedRoles: "sql/embed.go#Roles", migrate: "kit/db/migrate.go#Migrate"}
  setupCode: [kit/db/]
  argumentFunctions: {app.touch: 0123456789ab}
kit:
  protocol: use-v1
  dirVar: SHOP_TEST_DIR
  copy: {from: sql, dirs: [migrations], files: [roles.sql], requires: migrations}
  seedFailure: {prefix: "kit: seed ", keep: 2}
nx:
  projectFile: project.json
  jobInputs: [{path: go.work, why: "the workspace file"}]
  judgedInputs: [goModule]
  implicitDependencies: [sql]
  testsOnly: ["e2e:e2e"]
github: {trunk: main, mapWorkflow: .github/workflows/map.yml, gateWorkflow: .github/workflows/ci.yml, mapArtifact: map-, selectionArtifact: picks-}
names: {gate: CI}
record: {maxAutoLanes: 4}
`
	got, err := config.Parse([]byte(file), "x.yaml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if got.ModulePrefix != "example.com/shop/" || got.OtherFiles != testimpact.OtherFilesReached || !slices.Equal(got.Quiet, []string{"docs/", "**/README.md"}) {
		t.Errorf("prefix %q, otherFiles %q, quiet %q", got.ModulePrefix, got.OtherFiles, got.Quiet)
	}
	if want := []testimpact.Rule{
		{Pattern: "ci/build.sh", Why: "it builds every binary", Selector: true},
		{Pattern: "**/Makefile", Why: "a make file builds the tests", RecordingOnly: true},
	}; !reflect.DeepEqual(got.FullRun, want) {
		t.Errorf("fullRun = %+v, want %+v", got.FullRun, want)
	}
	if want := (testimpact.BuildSettings{Constraints: testimpact.ConstraintsGate, Cgo: true, Tags: []string{"integration"}}); !reflect.DeepEqual(got.Build, want) {
		t.Errorf("build = %+v, want %+v", got.Build, want)
	}
	if len(got.Shared) != 1 || got.Shared[0].Entry != "kit/seed/seed.go#Load" || len(got.Registries) != 1 || got.Registries[0].Var != "registry" || len(got.Tooling) != 1 {
		t.Errorf("shared %+v, registries %+v, tooling %+v", got.Shared, got.Registries, got.Tooling)
	}
	if s := got.Generated.Sqlc; s == nil || s.ConfigOut != "svc/{name}/gen" || s.QueriesPackage.To != "/gen" || got.Generated.Proto.Root != "api" {
		t.Errorf("generated = %+v", got.Generated)
	}
	if d := got.Database; d.DefaultSchema != "app" || d.FixturesDir != "sql/fixtures" || d.FilesMap == nil || d.ArgumentFunctions["app.touch"] != "0123456789ab" {
		t.Errorf("database = %+v", d)
	}
	want := &testimpact.Kit{
		Protocol: "use-v1", UseVar: "TESTIMPACT_DB_USE", CatalogVar: "TESTIMPACT_DB_CATALOG", DirVar: "SHOP_TEST_DIR",
		Copy:        &testimpact.KitCopy{From: "sql", Dirs: []string{"migrations"}, Files: []string{"roles.sql"}, Requires: "migrations"},
		SeedFailure: &testimpact.SeedFailure{Prefix: "kit: seed ", Keep: 2}, SeedSource: "the test kit",
	}
	if !reflect.DeepEqual(got.Kit, want) {
		t.Errorf("kit = %+v, want %+v", got.Kit, want)
	}
	if got.Nx == nil || got.Nx.ProjectFile != "project.json" || !slices.Equal(got.Nx.TestsOnly, []string{"e2e:e2e"}) || len(got.Nx.JobInputs) != 1 {
		t.Errorf("nx = %+v", got.Nx)
	}
	if want := (testimpact.GitHub{Trunk: "main", MapWorkflow: ".github/workflows/map.yml", GateWorkflow: ".github/workflows/ci.yml", MapArtifact: "map-", SelectionArtifact: "picks-"}); got.GitHub != want {
		t.Errorf("github = %+v, want %+v", got.GitHub, want)
	}
	if got.GateName() != "CI" || got.Record.MaxAutoLanes != 4 {
		t.Errorf("gate %q, maxAutoLanes %d; want CI and 4", got.GateName(), got.Record.MaxAutoLanes)
	}
}

// The config of docs/nx.md's example is valid: the task runner's section
// needs its project file alone.
func TestTheNxGuidesConfigIsValid(t *testing.T) {
	t.Parallel()
	const file = `version: 1
fullRun:
  - {path: nx.json, why: "it decides how every task of the workspace runs"}
  - {path: package.json, why: "the versions of the workspace's task runner"}
  - {path: pnpm-lock.yaml, why: "the versions of the workspace's task runner"}
  - {path: pnpm-workspace.yaml, why: "the versions of the workspace's task runner"}
nx:
  projectFile: project.json
`
	cfg, err := config.Parse([]byte(file), "x.yaml")
	if err != nil || cfg.Nx == nil || cfg.Nx.ProjectFile != "project.json" || len(cfg.FullRun) != 4 || cfg.OtherFiles != testimpact.OtherFilesFull {
		t.Errorf("parsed %+v, %v; want four rules, the project file and otherFiles full", cfg, err)
	}
	if _, err := config.Parse([]byte("version: 1\nnx: {}\n"), "x.yaml"); !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), "nx.projectFile") {
		t.Errorf("an nx section without its project file: %v, want %s naming nx.projectFile", err, entry.CodeUsage)
	}
}

// A config is refused, as a usage error that names the key, for anything
// it does not take.
func TestAConfigIsRefusedNamingTheKey(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, file, says string }{
		{"an empty file", "", "is empty"},
		{"two documents", "version: 1\n---\nversion: 1\n", "more than one YAML document"},
		{"an unknown key", "version: 1\notherfiles: full\n", "otherfiles, line 2"},
		{"an unknown key of a section", "version: 1\nbuild:\n  tag: [x]\n", "build.tag, line 3"},
		{"an unknown key of a flow section", "version: 1\nbuild: {tag: [x]}\n", "build.tag, line 2"},
		{"a number for a text of a block list", "version: 1\nfullRun:\n  - path: a\n    why: 3\n", "fullRun[0].why, line 4"},
		{"a key twice", "version: 1\nversion: 1\n", "version, line 2"},
		{"no version", "otherFiles: full\n", "version is missing"},
		{"another version", "version: 2\n", "version is 2"},
		{"a number for a text", "version: 1\nfullRun: [{path: 1, why: x}]\n", "fullRun[0].path, line 2: a text is wanted here, not !!int"},
		{"a boolean for a text", "version: 1\nnames: {gate: true}\n", "names.gate, line 2: a text is wanted here, not !!bool"},
		{"a text for a number", "version: 1\nrecord: {maxAutoLanes: many}\n", "record.maxAutoLanes, line 2"},
		{"an empty pattern", "version: 1\nfullRun: [{path: \"\", why: x}]\n", "fullRun[0].path is empty"},
		{"an absolute pattern", "version: 1\nquiet: [/etc/x]\n", "quiet[0]"},
		{"a pattern with ..", "version: 1\nquiet: [a/../b]\n", "quiet[0]"},
		{"a pattern with a backslash", "version: 1\nquiet: ['a\\b']\n", "quiet[0]"},
		{"a directory where a file is meant", "version: 1\ndatabase: {roles: [sql/]}\n", "database.roles[0]"},
		{"**/ with a path", "version: 1\nquiet: [\"**/a/b\"]\n", "quiet[0]"},
		{"a star outside shared paths", "version: 1\nfullRun: [{path: \"ci*\", why: x}]\n", "fullRun[0].path"},
		{"a workflow that is a directory", "version: 1\ngithub: {mapWorkflow: .github/}\n", "github.mapWorkflow"},
		{"no why in fullRun", "version: 1\nfullRun: [{path: a}]\n", "fullRun[0].why"},
		{"no why in tooling", "version: 1\ntooling: [{path: a, package: a}]\n", "tooling[0].why"},
		{"no why in shared", "version: 1\nshared: [{paths: [a], package: a, entry: \"a/a.go#F\"}]\n", "shared[0].why"},
		{"no why in registries", "version: 1\nregistries: [{package: a, var: r, writers: [W], readers: [\"a/a.go#R\"]}]\n", "registries[0].why"},
		{"no why in nx.jobInputs", "version: 1\nnx: {projectFile: project.json, jobInputs: [{path: a}]}\n", "nx.jobInputs[0].why"},
		{"a function without its file", "version: 1\nshared: [{paths: [a], package: a, entry: F, why: x}]\n", "shared[0].entry"},
		{"a builder of three parts", "version: 1\nshared: [{paths: [a], package: a, entry: \"a/a.go#F\", builders: [\"a/a.go#T.M.N\"], why: x}]\n", "shared[0].builders[0]"},
		{"a reader that is no function", "version: 1\nregistries: [{package: a, var: r, writers: [W], readers: [\"a/a.go#\"], why: x}]\n", "registries[0].readers[0]"},
		{"a files map function", "version: 1\ndatabase: {filesMap: {embeddedOpen: x, embeddedRoles: \"a.go#R\", migrate: \"a.go#M\"}}\n", "database.filesMap.embeddedOpen"},
		{"an unexported writer", "version: 1\nregistries: [{package: a, var: r, writers: [w], readers: [\"a/a.go#R\"], why: x}]\n", "registries[0].writers[0]"},
		{"an exported helper", "version: 1\nregistries: [{package: a, var: r, writers: [W], helpers: [H], readers: [\"a/a.go#R\"], why: x}]\n", "registries[0].helpers[0]"},
		{"a variable that is no identifier", "version: 1\nregistries: [{package: a, var: 1r, writers: [W], readers: [\"a/a.go#R\"], why: x}]\n", "registries[0].var"},
		{"a digest of upper case", "version: 1\ndatabase: {argumentFunctions: {app.f: 0123456789AB}}\n", "database.argumentFunctions.app.f"},
		{"a short digest", "version: 1\ndatabase: {argumentFunctions: {app.f: abc}}\n", "database.argumentFunctions.app.f"},
		{"a variable of lower case", "version: 1\nkit: {protocol: use-v1, useVar: test_use}\n", "kit.useVar"},
		{"a variable that starts with a digit", "version: 1\nkit: {protocol: use-v1, catalogVar: 1CAT}\n", "kit.catalogVar"},
		{"a copy without its variable", "version: 1\nkit: {protocol: use-v1, copy: {from: sql}}\n", "kit.copy"},
		{"another protocol", "version: 1\nkit: {protocol: use-v2}\n", "kit.protocol"},
		{"a kit without a protocol", "version: 1\nkit: {useVar: USE}\n", "kit.protocol"},
		{"another otherFiles", "version: 1\notherFiles: some\n", "otherFiles"},
		{"other constraints", "version: 1\nbuild: {constraints: none}\n", "build.constraints"},
		{"no lane", "version: 1\nrecord: {maxAutoLanes: 0}\n", "record.maxAutoLanes"},
		{"a job without its target", "version: 1\nnx: {projectFile: project.json, testsOnly: [e2e]}\n", "nx.testsOnly[0]"},
		{"a prefix without its slash", "version: 1\nmodule: {prefix: example.com/shop}\n", "module.prefix"},
	} {
		_, err := config.Parse([]byte(c.file), "x.yaml")
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %s saying %q", c.name, err, entry.CodeUsage, c.says)
		}
	}
}

// The config of the example repository the tests' fixtures are written
// for sets every section of the schema, and is valid.
func TestTheExampleConfigIsValid(t *testing.T) {
	t.Parallel()
	file := filepath.Join("..", "testdata", "example.yaml")
	cfg, err := config.Load(file)
	if err != nil {
		t.Fatalf("load %s: %v", file, err)
	}
	if cfg.ModulePrefix != "example.com/repo/" || cfg.Kit == nil || cfg.Nx == nil || cfg.Generated.Sqlc == nil || cfg.Database.FilesMap == nil || cfg.Database.LegacySeed == nil || len(cfg.Registries) != 1 || len(cfg.Shared) != 1 {
		t.Errorf("the example config = %+v, want every section set", cfg)
	}
}

// Load reads the file; one it cannot read is no usage error.
func TestLoadReadsTheFile(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), ".testimpact.yaml")
	if err := os.WriteFile(file, []byte("version: 1\nnames: {gate: CI}\n"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	cfg, err := config.Load(file)
	if err != nil || cfg.GateName() != "CI" {
		t.Errorf("load: %q, %v; want the gate CI", cfg.GateName(), err)
	}
	if _, err := config.Load(filepath.Join(t.TempDir(), "none.yaml")); !fail.Has(err, config.CodeRead) {
		t.Errorf("a missing file: %v, want %s", err, config.CodeRead)
	}
}

// Resolve holds the module prefix to the tree's workspace, or derives it.
func TestResolveHoldsThePrefixToTheWorkspace(t *testing.T) {
	t.Parallel()
	tree := func(files map[string]string) func(string) []byte {
		return func(file string) []byte {
			body, ok := files[file]
			if !ok {
				return nil
			}
			return []byte(body)
		}
	}
	two := map[string]string{
		"go.work":        "go 1.27\n\nuse (\n\t./svc/a\n\t./web/e2e\n)\n",
		"svc/a/go.mod":   "module example.com/shop/svc/a\n\ngo 1.27\n",
		"web/e2e/go.mod": "module example.com/shop/web/e2e\n\ngo 1.27\n",
	}
	var derived testimpact.Config
	if err := config.Resolve(&derived, tree(two)); err != nil || derived.ModulePrefix != "example.com/shop/" {
		t.Errorf("derived %q, %v; want example.com/shop/", derived.ModulePrefix, err)
	}
	given := testimpact.Config{ModulePrefix: "example.com/shop/"}
	if err := config.Resolve(&given, tree(two)); err != nil || given.ModulePrefix != "example.com/shop/" {
		t.Errorf("given %q, %v; want it kept", given.ModulePrefix, err)
	}

	with := func(file, body string) map[string]string {
		files := map[string]string{}
		for k, v := range two {
			files[k] = v
		}
		if body == "" {
			delete(files, file)
		} else {
			files[file] = body
		}
		return files
	}
	for _, c := range []struct {
		name   string
		prefix string
		files  map[string]string
		says   string
	}{
		{"a prefix no module fits", "example.com/other/", two, "module.prefix"},
		{"a module the given prefix does not fit", "example.com/shop/", with("web/e2e/go.mod", "module example.com/web/e2e\n"), "the module at web/e2e"},
		{"a module the derived prefix does not fit", "", with("web/e2e/go.mod", "module example.com/web/e2e\n"), "no module prefix fits every module"},
		{"a module path that is not its directory", "", with("svc/a/go.mod", "module example.com/shop/a\n"), "no module prefix fits the module"},
		{"no go.work", "", with("go.work", ""), "no go.work"},
		{"the root module", "", with("go.work", "go 1.27\n\nuse .\n"), "the root module is not supported"},
		{"a module outside the root", "", with("go.work", "go 1.27\n\nuse ../x\n"), "under the root"},
		{"a module without go.mod", "", with("svc/a/go.mod", ""), "names no module"},
		{"no module", "", with("go.work", "go 1.27\n"), "uses no module"},
	} {
		cfg := testimpact.Config{ModulePrefix: c.prefix}
		err := config.Resolve(&cfg, tree(c.files))
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %s saying %q", c.name, err, entry.CodeUsage, c.says)
		}
	}
}
