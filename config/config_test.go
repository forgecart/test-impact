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
	"time"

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
  - {path: ci/gate/, why: "the gate", except: [doc.go, "*_test.go", "testdata/*.json"]}
  - {path: ci/steps/, why: "the gate's steps", once: true, selector: true}
  - {path: ci/gate.yml, why: "the gate's workflow", once: true, gateOnly: true}
tooling:
  - {path: tools/gen/, package: tools/gen, why: "it generates code"}
shared:
  - {paths: [testdata/seed*], package: kit/seed, entry: "kit/seed/seed.go#Load", builders: ["kit/seed/seed.go#Builder.Build"], why: "the seed rows"}
registries:
  - {package: app/plugins, var: registry, writers: [Register], helpers: [mustAdd], readers: ["app/plugins/run.go#All"], why: "the plugins"}
  - {package: app/desk, var: commands, writers: [Add], readers: ["app/desk/desk.go#Open"], acts: on-call, enumerators: ["app/desk/desk.go#Names", "app/desk/list_test.go#every"], why: "the commands"}
  - {package: app/routes, var: routes, writers: [Add], readers: ["app/routes/routes.go#table.all"], acts: on-call, enumerators: [], why: "the routes"}
keyedEmbeds:
  - {paths: [app/text/messages/], every: ["app/text/text.go#Catalog.Keys"], why: "the texts by key"}
otherFiles: reached
quiet: [docs/, "**/README.md"]
build: {constraints: gate, cgo: true, tags: [integration]}
variants:
  - {name: proxy, tags: [viaproxy], env: [SHOP_TEST_PROXY_URL]}
  - {name: replica-2, env: [SHOP_TEST_REPLICA], metBy: ["kit/db/db.go#Replica", "kit/db/db.go#Kit.Read"], why: "it is read there alone"}
generated:
  dirs: [gen]
  from: [api/]
  fromContaining: [/queries/]
  proto: {root: api, importsEvery: [cmd/client/gen], servicesOnly: [{function: "app/auth/table.go#Rules.All", why: "its test holds it to that"}]}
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
		{Pattern: "ci/gate/", Why: "the gate", Except: []string{"doc.go", "*_test.go", "testdata/*.json"}},
		{Pattern: "ci/steps/", Why: "the gate's steps", Once: true, Selector: true},
		{Pattern: "ci/gate.yml", Why: "the gate's workflow", Once: true, GateOnly: true},
	}; !reflect.DeepEqual(got.FullRun, want) {
		t.Errorf("fullRun = %+v, want %+v", got.FullRun, want)
	}
	if want := (testimpact.BuildSettings{Constraints: testimpact.ConstraintsGate, Cgo: true, Tags: []string{"integration"}}); !reflect.DeepEqual(got.Build, want) {
		t.Errorf("build = %+v, want %+v", got.Build, want)
	}
	if want := []testimpact.Variant{
		{Name: "proxy", Tags: []string{"viaproxy"}, Env: []string{"SHOP_TEST_PROXY_URL"}},
		{Name: "replica-2", Env: []string{"SHOP_TEST_REPLICA"}, MetBy: []string{"kit/db/db.go#Replica", "kit/db/db.go#Kit.Read"}, Why: "it is read there alone"},
	}; !reflect.DeepEqual(got.Variants, want) {
		t.Errorf("variants = %+v, want %+v", got.Variants, want)
	}
	if len(got.Shared) != 1 || got.Shared[0].Entry != "kit/seed/seed.go#Load" || len(got.Registries) != 3 || got.Registries[0].Var != "registry" || got.Registries[0].OnCall || len(got.Tooling) != 1 {
		t.Errorf("shared %+v, registries %+v, tooling %+v", got.Shared, got.Registries, got.Tooling)
	}
	if want := (testimpact.Registry{
		Package: "app/desk", Var: "commands", Writers: []string{"Add"}, Readers: []string{"app/desk/desk.go#Open"},
		OnCall: true, Enumerators: []string{"app/desk/desk.go#Names", "app/desk/list_test.go#every"}, Why: "the commands",
	}); !reflect.DeepEqual(got.Registries[1], want) || !got.Registries[2].OnCall || len(got.Registries[2].Enumerators) != 0 {
		t.Errorf("registries = %+v, want %+v as the second, and a third whose entries act on call and that nothing lists", got.Registries, want)
	}
	if want := []testimpact.KeyedEmbed{{Paths: []string{"app/text/messages/"}, Every: []string{"app/text/text.go#Catalog.Keys"}, Why: "the texts by key"}}; !reflect.DeepEqual(got.KeyedEmbeds, want) {
		t.Errorf("keyedEmbeds = %+v, want %+v", got.KeyedEmbeds, want)
	}
	if s := got.Generated.Sqlc; s == nil || s.ConfigOut != "svc/{name}/gen" || s.QueriesPackage.To != "/gen" || got.Generated.Proto.Root != "api" {
		t.Errorf("generated = %+v", got.Generated)
	}
	if want := []testimpact.ServicesOnly{{Function: "app/auth/table.go#Rules.All", Why: "its test holds it to that"}}; !slices.Equal(got.Generated.Proto.ServicesOnly, want) {
		t.Errorf("generated.proto.servicesOnly = %+v, want %+v", got.Generated.Proto.ServicesOnly, want)
	}
	if d := got.Database; d.DefaultSchema != "app" || d.FixturesDir != "sql/fixtures" || d.FilesMap == nil || d.ArgumentFunctions["app.touch"] != "0123456789ab" {
		t.Errorf("database = %+v", d)
	}
	want := &testimpact.Kit{
		Protocol: "use-v1", UseVar: "TESTIMPACT_DB_USE", CatalogVar: "TESTIMPACT_DB_CATALOG", CatalogsVar: "TESTIMPACT_DB_CATALOGS", DirVar: "SHOP_TEST_DIR",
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

// The proto files lie below the workspace: "." is no root of theirs, and
// every one of them stays a file code is generated from, as without the key.
func TestTheWorkspaceIsNoRootOfTheProtoFiles(t *testing.T) {
	t.Parallel()
	cfg, err := config.Parse([]byte("version: 1\ngenerated: {proto: {root: .}}\n"), "x.yaml")
	if err != nil {
		t.Fatalf("a root of the proto files that is the workspace: %v", err)
	}
	if root := cfg.Generated.Proto.Root; root != "" || !cfg.ProtoSource("services/orders/orders.proto") {
		t.Errorf("the root of the proto files is %q, and services/orders/orders.proto counts as a source: %t; want none, and true", root, cfg.ProtoSource("services/orders/orders.proto"))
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
		{"an except of a file's rule", "version: 1\nfullRun: [{path: a.sh, why: x, except: [b]}]\n", "fullRun[0].except is set on \"a.sh\""},
		{"an except of a rule of a name", "version: 1\nfullRun: [{path: \"**/a.sh\", why: x, except: [b]}]\n", "fullRun[0].except is set on \"**/a.sh\""},
		{"an empty except", "version: 1\nfullRun: [{path: a/, why: x, except: [\"\"]}]\n", "fullRun[0].except[0] is empty"},
		{"an except that is no glob", "version: 1\nfullRun: [{path: a/, why: x, except: [\"[doc.go\"]}]\n", "fullRun[0].except[0] is \"[doc.go\": syntax error in pattern"},
		{"an except of **", "version: 1\nfullRun: [{path: a/, why: x, except: [\"**/doc.go\"]}]\n", "fullRun[0].except[0]"},
		{"an absolute except", "version: 1\nfullRun: [{path: a/, why: x, except: [/doc.go]}]\n", "fullRun[0].except[0]"},
		{"an except of a directory", "version: 1\nfullRun: [{path: a/, why: x, except: [b/]}]\n", "fullRun[0].except[0]"},
		{"an except with ..", "version: 1\nfullRun: [{path: a/, why: x, except: [../b.go]}]\n", "fullRun[0].except[0]"},
		{"an except with a backslash", "version: 1\nfullRun: [{path: a/, why: x, except: ['b\\*.go']}]\n", "fullRun[0].except[0]"},
		{"an except that is no list", "version: 1\nfullRun: [{path: a/, why: x, except: doc.go}]\n", "fullRun[0].except"},
		{"once beside recordingOnly", "version: 1\nfullRun: [{path: a, why: x, once: true, recordingOnly: true}]\n", "fullRun[0].once is true beside recordingOnly"},
		{"once on the workspace file", "version: 1\nfullRun: [{path: go.work, why: x, once: true}]\n", "fullRun[0].once is true on go.work,"},
		{"once on the workspace's sums", "version: 1\nfullRun: [{path: go.work.sum, why: x, once: true}]\n", "fullRun[0].once is true on go.work.sum,"},
		{"gateOnly beside recordingOnly", "version: 1\nfullRun: [{path: a, why: x, gateOnly: true, recordingOnly: true}]\n", "fullRun[0].gateOnly is true beside recordingOnly"},
		{"gateOnly beside selector", "version: 1\nfullRun: [{path: a, why: x, gateOnly: true, selector: true}]\n", "fullRun[0].gateOnly is true beside selector"},
		{"gateOnly on the workspace file", "version: 1\nfullRun: [{path: go.work, why: x, gateOnly: true}]\n", "fullRun[0].gateOnly is true on go.work,"},
		{"gateOnly on the modules' files", "version: 1\nfullRun: [{path: \"**/go.mod\", why: x, gateOnly: true}]\n", "fullRun[0].gateOnly is true on **/go.mod,"},
		{"gateOnly on the config", "version: 1\nfullRun: [{path: .testimpact.yaml, why: x, gateOnly: true}]\n", "fullRun[0].gateOnly is true on .testimpact.yaml,"},
		{"gateOnly on the recording's workflow", "version: 1\nfullRun: [{path: ci/gate.yml, why: x, gateOnly: true}, {path: ci/map.yml, why: x, gateOnly: true}]\ngithub: {mapWorkflow: ci/map.yml}\n", "fullRun[1].gateOnly is true on ci/map.yml, which takes the recording's own workflow (github.mapWorkflow, ci/map.yml)"},
		{"gateOnly on a directory that holds the recording's workflow", "version: 1\nfullRun: [{path: ci/, why: x, gateOnly: true}, {path: ci/map.yml, why: x, gateOnly: true}]\ngithub: {mapWorkflow: ci/map.yml}\n", "fullRun[0].gateOnly is true on ci/, which takes the recording's own workflow"},
		{"no why in tooling", "version: 1\ntooling: [{path: a, package: a}]\n", "tooling[0].why"},
		{"keyed files without paths", "version: 1\nkeyedEmbeds: [{why: x}]\n", "keyedEmbeds[0].paths is empty"},
		{"no why in keyed files", "version: 1\nkeyedEmbeds: [{paths: [a/]}]\n", "keyedEmbeds[0].why"},
		{"a keyed file's reader that is no function", "version: 1\nkeyedEmbeds: [{paths: [a/], every: [\"a/a.go\"], why: x}]\n", "keyedEmbeds[0].every[0]"},
		{"no why in a function of services alone", "version: 1\ngenerated: {proto: {servicesOnly: [{function: \"a/a.go#F\"}]}}\n", "generated.proto.servicesOnly[0].why"},
		{"a blank one", "version: 1\ngenerated: {proto: {servicesOnly: [{function: \"a/a.go#F\", why: \" \"}]}}\n", "generated.proto.servicesOnly[0].why"},
		{"one that is no function", "version: 1\ngenerated: {proto: {servicesOnly: [{function: \"a/a.go#F\", why: x}, {function: a/a.go, why: x}]}}\n", "generated.proto.servicesOnly[1].function"},
		{"no why in shared", "version: 1\nshared: [{paths: [a], package: a, entry: \"a/a.go#F\"}]\n", "shared[0].why"},
		{"no why in registries", "version: 1\nregistries: [{package: a, var: r, writers: [W], readers: [\"a/a.go#R\"]}]\n", "registries[0].why"},
		{"no why in nx.jobInputs", "version: 1\nnx: {projectFile: project.json, jobInputs: [{path: a}]}\n", "nx.jobInputs[0].why"},
		{"a function without its file", "version: 1\nshared: [{paths: [a], package: a, entry: F, why: x}]\n", "shared[0].entry"},
		{"a builder of three parts", "version: 1\nshared: [{paths: [a], package: a, entry: \"a/a.go#F\", builders: [\"a/a.go#T.M.N\"], why: x}]\n", "shared[0].builders[0]"},
		{"a reader that is no function", "version: 1\nregistries: [{package: a, var: r, writers: [W], readers: [\"a/a.go#\"], why: x}]\n", "registries[0].readers[0]"},
		{"a files map function", "version: 1\ndatabase: {filesMap: {embeddedOpen: x, embeddedRoles: \"a.go#R\", migrate: \"a.go#M\"}}\n", "database.filesMap.embeddedOpen"},
		{"an unexported writer", "version: 1\nregistries: [{package: a, var: r, writers: [w], readers: [\"a/a.go#R\"], why: x}]\n", "registries[0].writers[0]"},
		{"an exported helper", "version: 1\nregistries: [{package: a, var: r, writers: [W], helpers: [H], readers: [\"a/a.go#R\"], why: x}]\n", "registries[0].helpers[0]"},
		{"entries that act otherwise", "version: 1\nregistries: [{package: a, var: r, writers: [W], readers: [\"a/a.go#R\"], acts: later, why: x}]\n", "registries[0].acts is \"later\": the entries act at-start or on-call"},
		{"entries that act on call without enumerators", "version: 1\nregistries: [{package: a, var: r, writers: [W], readers: [\"a/a.go#R\"], acts: on-call, why: x}]\n", "registries[0].enumerators is missing"},
		{"enumerators of entries that act at start", "version: 1\nregistries: [{package: a, var: r, writers: [W], readers: [\"a/a.go#R\"], enumerators: [], why: x}]\n", "registries[0].enumerators is given where the entries act at start"},
		{"an enumerator that is no function", "version: 1\nregistries: [{package: a, var: r, writers: [W], readers: [\"a/a.go#R\"], acts: on-call, enumerators: [a/a.go], why: x}]\n", "registries[0].enumerators[0]"},
		{"a variable that is no identifier", "version: 1\nregistries: [{package: a, var: 1r, writers: [W], readers: [\"a/a.go#R\"], why: x}]\n", "registries[0].var"},
		{"a digest of upper case", "version: 1\ndatabase: {argumentFunctions: {app.f: 0123456789AB}}\n", "database.argumentFunctions.app.f"},
		{"a short digest", "version: 1\ndatabase: {argumentFunctions: {app.f: abc}}\n", "database.argumentFunctions.app.f"},
		{"a kind of upper case", "version: 1\ndatabase: {kinds: {Accounts: {migrations: [db/accounts/]}}}\n", "database.kinds.Accounts"},
		{"a kind with a slash", "version: 1\ndatabase: {kinds: {\"a/b\": {migrations: [db/accounts/]}}}\n", "database.kinds.a/b"},
		{"a kind without files", "version: 1\ndatabase: {kinds: {accounts: {fixturesDir: db/fixtures}}}\n", "database.kinds.accounts"},
		{"a kind's setup code", "version: 1\ndatabase: {kinds: {accounts: {migrations: [db/accounts/], setupCode: [kit/]}}}\n", "database.kinds.accounts.setupCode"},
		{"a kind's digest", "version: 1\ndatabase: {kinds: {accounts: {migrations: [db/accounts/], argumentFunctions: {f: abc}}}}\n", "database.kinds.accounts.argumentFunctions.f"},
		{"a kind's directory where a file is meant", "version: 1\ndatabase: {kinds: {accounts: {roles: [db/]}}}\n", "database.kinds.accounts.roles[0]"},
		{"a catalogs variable of lower case", "version: 1\nkit: {protocol: use-v1, catalogsVar: cats}\n", "kit.catalogsVar"},
		{"a hold on the catalogs variable", "version: 1\nkit: {protocol: use-v1, hold: {var: TESTIMPACT_DB_CATALOGS, value: hold, linePrefix: \"held \"}}\n", "kit.hold.var"},
		{"a variable of lower case", "version: 1\nkit: {protocol: use-v1, useVar: test_use}\n", "kit.useVar"},
		{"a variable that starts with a digit", "version: 1\nkit: {protocol: use-v1, catalogVar: 1CAT}\n", "kit.catalogVar"},
		{"a copy without its variable", "version: 1\nkit: {protocol: use-v1, copy: {from: sql}}\n", "kit.copy"},
		{"another protocol", "version: 1\nkit: {protocol: use-v2}\n", "kit.protocol"},
		{"a kit without a protocol", "version: 1\nkit: {useVar: USE}\n", "kit.protocol"},
		{"another otherFiles", "version: 1\notherFiles: some\n", "otherFiles"},
		{"other constraints", "version: 1\nbuild: {constraints: none}\n", "build.constraints"},
		{"a variant without a name", "version: 1\nvariants: [{tags: [x]}]\n", "variants[0].name"},
		{"a variant's name of upper case", "version: 1\nvariants: [{name: Proxy, tags: [x]}]\n", "variants[0].name"},
		{"a variant's name twice", "version: 1\nvariants: [{name: proxy, tags: [x]}, {name: proxy, env: [X]}]\n", "variants[1].name"},
		{"a variant without tags or env", "version: 1\nvariants: [{name: proxy}]\n", "variants[0] has no tags and no env"},
		{"a variant's tag with a comma", "version: 1\nvariants: [{name: proxy, tags: [\"a,b\"]}]\n", "variants[0].tags[0]"},
		{"a variant's variable of lower case", "version: 1\nvariants: [{name: proxy, env: [proxy_url]}]\n", "variants[0].env[0]"},
		{"an unknown key of a variant", "version: 1\nvariants: [{name: proxy, tags: [x], values: [y]}]\n", "variants[0].values"},
		{"a variant's metBy with a file alone", "version: 1\nvariants: [{name: proxy, env: [X], metBy: [kit/db.go], why: y}]\n", "variants[0].metBy[0]"},
		{"a variant's metBy without a why", "version: 1\nvariants: [{name: proxy, env: [X], metBy: [\"kit/db.go#Pool\"]}]\n", "variants[0].why"},
		{"a variant's metBy with a blank why", "version: 1\nvariants: [{name: proxy, env: [X], metBy: [\"kit/db.go#Pool\"], why: \" \"}]\n", "variants[0].why"},
		{"a variant's why without a metBy", "version: 1\nvariants: [{name: proxy, env: [X], why: y}]\n", "variants[0].metBy"},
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

// A directory of the gate's may hold the recording's workflow where the mark
// gateOnly does not count for it: the rule excepts the file, or a rule without
// the mark takes it too.
func TestAMarkedDirectoryMayHoldTheRecordingsWorkflow(t *testing.T) {
	t.Parallel()
	for _, rules := range []string{
		"{path: ci/, why: x, gateOnly: true, except: [map.yml]}",
		"{path: ci/, why: x, gateOnly: true}, {path: ci/map.yml, why: x, recordingOnly: true}",
	} {
		if _, err := config.Parse([]byte("version: 1\nfullRun: ["+rules+"]\ngithub: {mapWorkflow: ci/map.yml}\n"), "x.yaml"); err != nil {
			t.Errorf("%s: %v, want it taken", rules, err)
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
	if cfg.ModulePrefix != "example.com/repo/" || cfg.Kit == nil || cfg.Nx == nil || cfg.Generated.Sqlc == nil || cfg.Database.FilesMap == nil || cfg.Database.LegacySeed == nil || len(cfg.Registries) != 1 || len(cfg.Shared) != 1 || len(cfg.Variants) != 1 {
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

// A file without a trust section has the neutral one: mode off, levels
// per module, every rule locked at its widest.
func TestAFileWithoutTrustHasTheNeutralTrust(t *testing.T) {
	t.Parallel()
	got, err := config.Parse([]byte("version: 1\nnames: {gate: CI}\n"), "x.yaml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !reflect.DeepEqual(got.Trust, config.Neutral().Trust) {
		t.Errorf("trust = %+v, want the neutral %+v", got.Trust, config.Neutral().Trust)
	}
	if got.Trust.Mode != testimpact.TrustOff {
		t.Errorf("mode = %q, want off", got.Trust.Mode)
	}
	for _, l := range testimpact.Rules() {
		if ladder := got.Trust.Ladder(l.Rule); !slices.Equal(ladder, l.Levels[:1]) || got.Trust.Floor(l.Rule) != l.Levels[0] {
			t.Errorf("%s: ladder %q, floor %q; want it locked at %s", l.Rule, ladder, got.Trust.Floor(l.Rule), l.Levels[0])
		}
	}
	// The rule common is judged where the config names it, and nowhere else.
	if _, named := got.Trust.Ladders[testimpact.RuleCommon]; named || len(got.Trust.Rules()) != len(testimpact.Rules())-1 {
		t.Errorf("ladders %v, the rules judged %v; want every rule but common", got.Trust.Ladders, got.Trust.Rules())
	}
	// So does a trust section that says nothing but its mode off.
	off, err := config.Parse([]byte("version: 1\ntrust: {mode: off}\n"), "x.yaml")
	if err != nil || !reflect.DeepEqual(off.Trust, config.Neutral().Trust) {
		t.Errorf("mode off alone: %+v, %v; want the neutral trust", off.Trust, err)
	}
}

// The trust section of the impact levels' settings sketch reads as it
// says, and the defaults fill what a section leaves out.
func TestATrustSectionHoldsWhatItSays(t *testing.T) {
	t.Parallel()
	const github = "github: {trunk: main, mapWorkflow: .github/workflows/map.yml, gateWorkflow: .github/workflows/gate.yml}\n"
	for _, c := range []struct {
		name, file string
		want       testimpact.Trust
	}{
		{
			name: "the settings sketch",
			file: `version: 1
` + github + `trust:
  mode: shadow
  scope: module
  ladders:
    sometimes: [package, function]
    stale: [db+came, came]
    registration: [readers+probe, readers, on-call]
    startup: [every-linker]
    declUses: [transitive]
  shared:
    narrow: {window: 30, maxReachMisses: 0, fewRunners: 50, step: 1, every: 24h}
    onMiss: reset
    steps: 1
    ruleGap: none
    cooldown: 7d
  pr:
    onRed: reset
    steps: 1
    onGreen: stay
    counts: [test]
  checks:
    rerun: 1
    base: known
`,
			want: testimpact.Trust{
				Mode: testimpact.TrustShadow, Scope: testimpact.ScopeModule,
				Ladders: map[testimpact.RuleID][]string{
					testimpact.RuleSometimes:    {"package", "function"},
					testimpact.RuleStale:        {"db+came", "came"},
					testimpact.RuleRegistration: {"readers+probe", "readers", "on-call"},
					testimpact.RuleStartup:      {"every-linker"},
					testimpact.RuleDeclUses:     {"transitive"},
				},
				Common: testimpact.CommonTrust{Share: 20},
				Shared: testimpact.SharedTrust{
					Narrow: testimpact.Narrow{Window: 30, MaxReachMisses: 0, FewRunners: 50, Step: 1, Every: 24 * time.Hour},
					OnMiss: testimpact.MoveReset, Steps: 1, RuleGap: testimpact.MoveNone, Cooldown: 7 * 24 * time.Hour,
				},
				PR:     testimpact.PRTrust{Reds: 1, OnRed: testimpact.MoveReset, Steps: 1, OnGreen: testimpact.MoveStay, Counts: []string{"test"}},
				Checks: testimpact.TrustChecks{Rerun: 1, Base: testimpact.BaseKnown},
			},
		},
		{
			name: "every key away from its default",
			file: `version: 1
` + github + `trust:
  mode: on
  scope: repo
  ladders: {startup: [every-linker, probe], declUses: [transitive, direct], common: [every, cover]}
  common: {share: 35}
  shared:
    narrow: {window: 5, maxReachMisses: 2, fewRunners: 10, step: 2, every: 90m}
    onMiss: step
    steps: 3
    ruleGap: reset
    cooldown: 36h
  pr: {reds: 3, onRed: step, steps: 2, onGreen: shared, counts: [test]}
  checks: {rerun: 0, base: "off"}
`,
			want: testimpact.Trust{
				Mode: testimpact.TrustOn, Scope: testimpact.ScopeRepo,
				Ladders: map[testimpact.RuleID][]string{
					testimpact.RuleSometimes:    {"package"},
					testimpact.RuleStale:        {"db+came"},
					testimpact.RuleRegistration: {"readers+probe"},
					testimpact.RuleStartup:      {"every-linker", "probe"},
					testimpact.RuleDeclUses:     {"transitive", "direct"},
					testimpact.RuleCommon:       {"every", "cover"},
				},
				Common: testimpact.CommonTrust{Share: 35},
				Shared: testimpact.SharedTrust{
					Narrow: testimpact.Narrow{Window: 5, MaxReachMisses: 2, FewRunners: 10, Step: 2, Every: 90 * time.Minute},
					OnMiss: testimpact.MoveStep, Steps: 3, RuleGap: testimpact.MoveReset, Cooldown: 36 * time.Hour,
				},
				PR:     testimpact.PRTrust{Reds: 3, OnRed: testimpact.MoveStep, Steps: 2, OnGreen: testimpact.MoveShared, Counts: []string{"test"}},
				Checks: testimpact.TrustChecks{Rerun: 0, Base: testimpact.BaseOff},
			},
		},
		{
			name: "a section of one ladder",
			file: "version: 1\ntrust: {ladders: {sometimes: [package, function]}}\n",
			want: func() testimpact.Trust {
				want := config.Neutral().Trust
				want.Ladders[testimpact.RuleSometimes] = []string{"package", "function"}
				return want
			}(),
		},
	} {
		got, err := config.Parse([]byte(c.file), "x.yaml")
		if err != nil {
			t.Errorf("%s: parse: %v", c.name, err)
			continue
		}
		if !reflect.DeepEqual(got.Trust, c.want) {
			t.Errorf("%s: trust =\n%+v\nwant\n%+v", c.name, got.Trust, c.want)
		}
	}
}

// A trust section is refused, as a usage error that names the key, for
// any value it does not take.
func TestATrustSectionIsRefusedNamingTheKey(t *testing.T) {
	t.Parallel()
	const github = "github: {trunk: main, mapWorkflow: .github/workflows/map.yml, gateWorkflow: .github/workflows/gate.yml}\n"
	trust := func(section string) string { return "version: 1\n" + github + "trust: " + section + "\n" }
	for _, c := range []struct{ name, file, says string }{
		{"another mode", trust("{mode: always}"), "trust.mode is \"always\""},
		{"another scope", trust("{scope: package}"), "trust.scope is \"package\""},
		{"another onMiss", trust("{shared: {onMiss: none}}"), "trust.shared.onMiss is \"none\""},
		{"another ruleGap", trust("{shared: {ruleGap: stay}}"), "trust.shared.ruleGap is \"stay\""},
		{"another onRed", trust("{pr: {onRed: shared}}"), "trust.pr.onRed is \"shared\""},
		{"another onGreen", trust("{pr: {onGreen: reset}}"), "trust.pr.onGreen is \"reset\""},
		{"another base", trust("{checks: {base: run}}"), "trust.checks.base is \"run\""},
		{"another count", trust("{pr: {counts: [test, lint]}}"), "trust.pr.counts[1] is \"lint\""},
		{"no count", trust("{pr: {counts: []}}"), "trust.pr.counts is empty"},
		{"a count twice", trust("{pr: {counts: [test, test]}}"), "trust.pr.counts[1] is \"test\", which the list holds already"},
		{"an unknown rule", trust("{ladders: {flaky: [all]}}"), "trust.ladders.flaky names no rule"},
		{"an unknown level", trust("{ladders: {sometimes: [package, block]}}"), "trust.ladders.sometimes[1] is \"block\""},
		{"an empty ladder", trust("{ladders: {stale: []}}"), "trust.ladders.stale is empty"},
		{"a ladder that starts narrower", trust("{ladders: {sometimes: [function]}}"), "trust.ladders.sometimes starts at function"},
		{"a ladder that reorders", trust("{ladders: {startup: [probe, every-linker]}}"), "trust.ladders.startup starts at probe"},
		{"a ladder that repeats a level", trust("{ladders: {stale: [db+came, db+came]}}"), "trust.ladders.stale is db+came, db+came"},
		{"a ladder that skips back", trust("{ladders: {declUses: [transitive, direct, transitive]}}"), "trust.ladders.declUses is transitive, direct, transitive"},
		{"an empty ladder of common", trust("{ladders: {common: []}}"), "trust.ladders.common is empty"},
		{"common at cover alone", trust("{ladders: {common: [cover]}}"), "trust.ladders.common starts at cover"},
		{"a share of nothing", trust("{common: {share: 0}}"), "trust.common.share is 0"},
		{"a share below nothing", trust("{common: {share: -20}}"), "trust.common.share is -20"},
		{"a share of more than all", trust("{common: {share: 101}}"), "trust.common.share is 101"},
		{"a share of a fraction", trust("{common: {share: 12.5}}"), "trust.common.share, line 3"},
		{"a share that is no number", trust("{common: {share: 20%}}"), "trust.common.share, line 3"},
		{"no window", trust("{shared: {narrow: {window: 0}}}"), "trust.shared.narrow.window is 0"},
		{"no few runners", trust("{shared: {narrow: {fewRunners: 0}}}"), "trust.shared.narrow.fewRunners is 0"},
		{"no narrowing step", trust("{shared: {narrow: {step: 0}}}"), "trust.shared.narrow.step is 0"},
		{"no shared steps", trust("{shared: {steps: 0}}"), "trust.shared.steps is 0"},
		{"no pr steps", trust("{pr: {steps: 0}}"), "trust.pr.steps is 0"},
		{"no pr reds", trust("{pr: {reds: 0}}"), "trust.pr.reds is 0: it is at least 1"},
		{"fewer than no pr reds", trust("{pr: {reds: -3}}"), "trust.pr.reds is -3"},
		{"pr reds of a fraction", trust("{pr: {reds: 1.5}}"), "trust.pr.reds, line 3"},
		{"fewer than no reach misses", trust("{shared: {narrow: {maxReachMisses: -1}}}"), "trust.shared.narrow.maxReachMisses is -1"},
		{"fewer than no re-runs", trust("{checks: {rerun: -1}}"), "trust.checks.rerun is -1"},
		{"a duration in weeks", trust("{shared: {cooldown: 1w}}"), "trust.shared.cooldown is \"1w\""},
		{"a duration of nothing", trust("{shared: {narrow: {every: 0h}}}"), "trust.shared.narrow.every is \"0h\""},
		{"a duration without its unit", trust("{shared: {cooldown: \"24\"}}"), "trust.shared.cooldown is \"24\""},
		{"a duration of a fraction", trust("{shared: {narrow: {every: 1.5h}}}"), "trust.shared.narrow.every is \"1.5h\""},
		{"a duration with a sign", trust("{shared: {cooldown: \"+1d\"}}"), "trust.shared.cooldown is \"+1d\""},
		{"a duration too long", trust("{shared: {cooldown: 999999999999d}}"), "trust.shared.cooldown is \"999999999999d\""},
		{"a number for a duration", trust("{shared: {cooldown: 24}}"), "trust.shared.cooldown, line 3"},
		{"shadow without github", "version: 1\ntrust: {mode: shadow}\n", "trust.mode is \"shadow\", which needs github.trunk, github.mapWorkflow and github.gateWorkflow"},
		{"on without the gate's workflow", "version: 1\ngithub: {trunk: main, mapWorkflow: .github/workflows/map.yml}\ntrust: {mode: on}\n", "trust.mode is \"on\", which needs"},
		{"shadow without the map's workflow", "version: 1\ngithub: {trunk: main, gateWorkflow: .github/workflows/gate.yml}\ntrust: {mode: shadow}\n", "trust.mode is \"shadow\", which needs"},
		{"shadow without the trunk", "version: 1\ngithub: {mapWorkflow: .github/workflows/map.yml, gateWorkflow: .github/workflows/gate.yml}\ntrust: {mode: shadow}\n", "trust.mode is \"shadow\", which needs"},
	} {
		_, err := config.Parse([]byte(c.file), "x.yaml")
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %s saying %q", c.name, err, entry.CodeUsage, c.says)
		}
	}
}

// A database kind holds the keys of one database, with its defaults; the
// section's setup code and legacy seed are the whole section's.
func TestADatabaseKindHoldsItsOwnFiles(t *testing.T) {
	t.Parallel()
	const file = `version: 1
database:
  migrations: [db/main/]
  fixtures: [db/fixtures/main/]
  fixturesDir: db/fixtures/main
  setupCode: [kit/db/]
  kinds:
    accounts:
      migrations: [db/accounts/]
      fixtures: [db/fixtures/accounts/]
      fixturesDir: db/fixtures/accounts
      defaultSchema: members
      argumentFunctions: {create_x: 0123456789ab}
kit: {protocol: use-v1, catalogsVar: EXAMPLE_TEST_DB_CATALOGS}
`
	got, err := config.Parse([]byte(file), "x.yaml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	d := got.Database
	if !slices.Equal(d.KindNames(), []string{"accounts"}) || d.DefaultSchema != testimpact.NeutralSchema || !slices.Equal(d.Migrations, []string{"db/main/"}) {
		t.Fatalf("database = %+v, want the unnamed database and the kind accounts", d)
	}
	want := &testimpact.Database{
		Migrations: []string{"db/accounts/"}, Fixtures: []string{"db/fixtures/accounts/"}, FixturesDir: "db/fixtures/accounts",
		DefaultSchema: "members", ArgumentFunctions: map[string]string{"create_x": "0123456789ab"},
	}
	if !reflect.DeepEqual(d.Kinds["accounts"], want) {
		t.Errorf("the kind accounts = %+v, want %+v", d.Kinds["accounts"], want)
	}
	if got.Kit == nil || got.Kit.CatalogsVar != "EXAMPLE_TEST_DB_CATALOGS" {
		t.Errorf("kit = %+v, want the catalogs variable EXAMPLE_TEST_DB_CATALOGS", got.Kit)
	}
	neutral, err := config.Parse([]byte("version: 1\nkit: {protocol: use-v1}\n"), "x.yaml")
	if err != nil || neutral.Kit.CatalogsVar != testimpact.NeutralCatalogsVar || neutral.Database.Kinds != nil {
		t.Errorf("a kit without the variable: %+v, %v; want %s and no kinds", neutral.Kit, err, testimpact.NeutralCatalogsVar)
	}
}

// A files map may say its functions are the only readers of the embedded
// files, for the unnamed database and for a kind alone; it says so only
// where it is set.
func TestAFilesMapMayBeExclusive(t *testing.T) {
	t.Parallel()
	const file = `version: 1
database:
  migrations: [db/main/]
  filesMap: {embeddedOpen: "db/embed.go#files.Open", embeddedRoles: "db/embed.go#Roles", migrate: "kit/db/migrate.go#Migrate"}
  kinds:
    accounts:
      migrations: [db/accounts/]
      filesMap: {embeddedOpen: "db/embed.go#accounts.Open", embeddedRoles: "db/embed.go#Roles", migrate: "kit/db/migrate.go#Migrate", exclusive: true}
`
	got, err := config.Parse([]byte(file), "x.yaml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if fm := got.Database.FilesMap; fm == nil || fm.Exclusive {
		t.Errorf("the unnamed database's files map = %+v, want one that is not exclusive", fm)
	}
	want := &testimpact.FilesMap{EmbeddedOpen: "db/embed.go#accounts.Open", EmbeddedRoles: "db/embed.go#Roles", Migrate: "kit/db/migrate.go#Migrate", Exclusive: true}
	if fm := got.Database.Kinds["accounts"].FilesMap; !reflect.DeepEqual(fm, want) {
		t.Errorf("the kind accounts' files map = %+v, want %+v", fm, want)
	}
}
