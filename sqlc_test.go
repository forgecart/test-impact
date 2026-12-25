// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
)

// List lists every file of the tree under test (testimpact.ListSource).
func (s source) List() ([]string, bool) {
	return slices.Sorted(maps.Keys(s.updated)), true
}

// sqlcTree reads a tree of testdata/sqlc, by each file's path from the
// tree's root.
//
//	layouts  a config of sqlc for each layout: queries beside it
//	         (libs/beside), in a folder below it (libs/folder, sqlc.yml), a
//	         list of query files and a schema file by name (libs/listed),
//	         two entries (libs/multi), one query file of two entries and
//	         two packages (libs/outputs, sqlc.json, gen.go and codegen),
//	         version 1 with a pattern of query files (libs/legacy); the
//	         fixed layout (libs/old, db/sqlc/old.yaml); and a config that
//	         does not parse under testdata, which no rule reads
//	broken   libs/beside, and a config that does not parse (libs/bad)
func sqlcTree(t *testing.T, name string) map[string]string {
	t.Helper()
	root := filepath.Join("testdata", "sqlc", name)
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, file)
		tree[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatalf("read the tree %s: %v", root, err)
	}
	return tree
}

// sqlcConfig names sqlc's config files and the fixed layout of libs/old.
// Every other file outside the module runs every test (the neutral
// otherFiles) but the schema files: what they do to the tests' databases
// is for the database's rules to say, which no test here has.
func sqlcConfig(t *testing.T) *testimpact.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(`version: 1
module: {prefix: example.com/repo/}
quiet: [db/schema/]
generated:
  sqlc:
    configFiles: ["**/sqlc.yaml", "**/sqlc.yml", "**/sqlc.json"]
    queries: queries
    gen: gen
    configs: db/sqlc
    configOut: "libs/{name}/store/gen"
`), "sqlc.testimpact.yaml")
	if err != nil {
		t.Fatalf("parse the config: %v", err)
	}
	return &cfg
}

// sqlcMap is a map of the module app: each test executed typed queries of
// one package the trees' configs generate (TestOther none), as sqlc names
// them: methods of Queries, in the file named after the query file or, for
// a batch, in batch.go.
func sqlcMap() (*testimpact.Map, map[string][]string) {
	executed := map[string][]string{
		"app/beside TestItem":     {"libs/beside/store/gen/itemsdb/items.sql.go#Queries.GetItem", "libs/beside/store/gen/itemsdb/db.go#New"},
		"app/beside TestCount":    {"libs/beside/store/gen/itemsdb/items.sql.go#Queries.CountItems"},
		"app/beside TestBatch":    {"libs/beside/store/gen/itemsdb/batch.go#Queries.InsertItems", "libs/beside/store/gen/itemsdb/batch.go#InsertItemsBatchResults.Exec"},
		"app/folder TestOrder":    {"libs/folder/store/gen/folderdb/orders.sql.go#Queries.GetOrder"},
		"app/listed TestFirst":    {"libs/listed/store/gen/listdb/first.sql.go#Queries.GetFirst"},
		"app/listed TestSecond":   {"libs/listed/store/gen/listdb/second.sql.go#Queries.GetSecond"},
		"app/multi TestOne":       {"libs/multi/store/gen/onedb/one.sql.go#Queries.GetOne"},
		"app/multi TestTwo":       {"libs/multi/store/gen/twodb/two.sql.go#Queries.GetTwo"},
		"app/outputs TestPrimary": {"libs/outputs/store/gen/primarydb/shared.sql.go#Queries.GetShared"},
		"app/outputs TestReplica": {"libs/outputs/store/gen/replicadb/shared.sql.go#Queries.GetShared"},
		"app/legacy TestLegacy":   {"libs/legacy/store/db/legacy.sql.go#Queries.GetLegacy"},
		"app/old TestNote":        {"libs/old/store/gen/notes.sql.go#Queries.GetNote"},
		"app/other TestOther":     {"libs/other/other.go#Other"},
	}
	var recorded []testimpact.Recorded
	tests := map[string][]string{}
	for _, id := range slices.Sorted(maps.Keys(executed)) {
		pkg, name, _ := strings.Cut(id, " ")
		recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: 1000}, Funcs: executed[id]})
		tests[pkg] = append(tests[pkg], name)
	}
	return testimpact.Build("c0", "app", nil, recorded, nil), tests
}

// A changed query file, schema file or config of sqlc reaches the tests
// that executed what sqlc generates from it, whatever the layout its
// configs give; where a config cannot be read, a changed .sql file runs
// every test.
func TestTypedQueriesReachWhatSqlcGeneratesFromAFile(t *testing.T) {
	t.Parallel()
	cfg := sqlcConfig(t)
	cases := []struct {
		name string
		// tree is the tree of testdata/sqlc the change is made in:
		// layouts when empty.
		tree string
		// file changes: its first from becomes to. Without from, to is
		// the whole file, which the tree does not hold; without either,
		// the file goes.
		file, from, to string
		// moved moves a module's version in the same change.
		moved    bool
		wantMode string
		want     []string
		// wantReason is the first pick's reason, or a part of the reasons
		// of a full plan.
		wantReason string
	}{
		{
			name: "queries beside sqlc.yaml", file: "libs/beside/store/items.sql", from: "WHERE id = $1", to: "WHERE id = $1 LIMIT 1",
			wantMode: testimpact.ModePicked, want: []string{"app/beside TestItem"},
			wantReason: "executed the query GetItem of libs/beside/store/items.sql, which changed",
		},
		{
			name: "a query sqlc writes into the file of the batches", file: "libs/beside/store/items.sql", from: "VALUES ($1)", to: "VALUES ($1) ON CONFLICT DO NOTHING",
			wantMode: testimpact.ModePicked, want: []string{"app/beside TestBatch"},
			wantReason: "executed the query InsertItems of libs/beside/store/items.sql, which changed",
		},
		{
			name: "a query file that went: every function generated from it", file: "libs/beside/store/items.sql",
			wantMode: testimpact.ModePicked, want: []string{"app/beside TestBatch", "app/beside TestCount", "app/beside TestItem"},
			wantReason: "executed libs/beside/store/gen/itemsdb/batch.go Queries.InsertItems, generated from libs/beside/store/items.sql, which was added, removed or emptied",
		},
		{
			name: "queries in a folder below sqlc.yml", file: "libs/folder/store/queries/orders.sql", from: "WHERE id = $1", to: "WHERE id = $1 FOR UPDATE",
			wantMode: testimpact.ModePicked, want: []string{"app/folder TestOrder"},
			wantReason: "executed the query GetOrder of libs/folder/store/queries/orders.sql, which changed",
		},
		{
			name: "a new query file in that folder, which no test executed", file: "libs/folder/store/queries/refunds.sql", to: "-- name: GetRefund :one\nSELECT 1;\n",
			wantMode: testimpact.ModeEmpty,
		},
		{
			name: "a list of query files", file: "libs/listed/store/more/second.sql", from: "SELECT 2", to: "SELECT 22",
			wantMode: testimpact.ModePicked, want: []string{"app/listed TestSecond"},
			wantReason: "executed the query GetSecond of libs/listed/store/more/second.sql, which changed",
		},
		{
			name: "a .sql file beside the listed ones that no entry lists", file: "libs/listed/store/more/unlisted.sql", from: "SELECT 3", to: "SELECT 33",
			wantMode: testimpact.ModeFull, wantReason: "libs/listed/store/more/unlisted.sql changed: no rule of the config says what it reaches (otherFiles: full)",
		},
		{
			name: "several entries of one config", file: "libs/multi/store/two.sql", from: "WHERE id = $1", to: "WHERE id > $1",
			wantMode: testimpact.ModePicked, want: []string{"app/multi TestTwo"},
			wantReason: "executed the query GetTwo of libs/multi/store/two.sql, which changed",
		},
		{
			name: "one query file of two entries, gen.go and codegen, in sqlc.json", file: "libs/outputs/store/shared.sql", from: "WHERE id = $1", to: "WHERE id >= $1",
			wantMode: testimpact.ModePicked, want: []string{"app/outputs TestPrimary", "app/outputs TestReplica"},
			wantReason: "executed the query GetShared of libs/outputs/store/shared.sql, which changed",
		},
		{
			name: "a schema file of a schema directory", file: "db/schema/one/0001_one.sql", from: "PRIMARY KEY", to: "PRIMARY KEY, label text",
			wantMode: testimpact.ModePicked, want: []string{"app/multi TestOne"},
			wantReason: "executed a typed query of libs/multi/store/gen/onedb, generated against the schema db/schema/one/0001_one.sql, which changed",
		},
		{
			name: "a schema file by name", file: "db/schema/listed.sql", from: "PRIMARY KEY", to: "PRIMARY KEY, label text",
			wantMode: testimpact.ModePicked, want: []string{"app/listed TestFirst", "app/listed TestSecond"},
			wantReason: "executed a typed query of libs/listed/store/gen/listdb, generated against the schema db/schema/listed.sql, which changed",
		},
		{
			name: "a down migration, which sqlc does not read", file: "db/schema/items/0001_items.down.sql", from: "DROP TABLE items", to: "DROP TABLE IF EXISTS items",
			wantMode: testimpact.ModeEmpty,
		},
		{
			name: "a config of sqlc: every package it generates, as either tree has it", file: "libs/multi/store/sqlc.yaml", from: "out: gen/twodb", to: "out: gen/seconddb",
			wantMode: testimpact.ModePicked, want: []string{"app/multi TestOne", "app/multi TestTwo"},
			wantReason: "executed a typed query of libs/multi/store/gen/onedb, generated by libs/multi/store/sqlc.yaml, which changed",
		},
		{
			name: "a config of version 1 with a pattern of query files", file: "libs/legacy/store/queries/legacy.sql", from: "WHERE id = $1", to: "WHERE id < $1",
			wantMode: testimpact.ModePicked, want: []string{"app/legacy TestLegacy"},
			wantReason: "executed the query GetLegacy of libs/legacy/store/queries/legacy.sql, which changed",
		},
		{
			name: "the fixed layout's query file, as before", file: "libs/old/store/queries/notes.sql", from: "WHERE id = $1", to: "WHERE id <> $1",
			wantMode: testimpact.ModePicked, want: []string{"app/old TestNote"},
			wantReason: "executed the query GetNote of libs/old/store/queries/notes.sql, which changed",
		},
		{
			name: "the fixed layout's generator file, as before", file: "db/sqlc/old.yaml", from: "package: gen", to: "package: notes",
			wantMode: testimpact.ModePicked, want: []string{"app/old TestNote"},
			wantReason: "executed a typed query of libs/old/store/gen, generated by db/sqlc/old.yaml, which changed",
		},
		{
			name: "a config of sqlc that no longer parses", file: "libs/multi/store/sqlc.yaml", from: "sql:", to: "sql: [",
			wantMode: testimpact.ModeFull, wantReason: "libs/multi/store/sqlc.yaml changed: a config of sqlc that cannot be read (",
		},
		{
			name: "a config of sqlc of a version sqlc does not read", file: "libs/multi/store/sqlc.yaml", from: `version: "2"`, to: `version: "3"`,
			wantMode: testimpact.ModeFull, wantReason: "libs/multi/store/sqlc.yaml changed: a config of sqlc that cannot be read (its version is 3: sqlc reads 1 and 2)",
		},
		{
			name: "a query file while another config does not parse", tree: "broken", file: "libs/beside/store/items.sql", from: "WHERE id = $1", to: "WHERE id = $1 LIMIT 1",
			wantMode: testimpact.ModeFull, wantReason: "libs/beside/store/items.sql changed: the config of sqlc libs/bad/store/sqlc.yaml cannot be read (",
		},
		{
			name: "a query file together with a module's version", file: "libs/beside/store/items.sql", from: "WHERE id = $1", to: "WHERE id = $1 LIMIT 1", moved: true,
			wantMode: testimpact.ModeFull, wantReason: "libs/beside/store/items.sql changed together with a version the workspace is built from",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tree := c.tree
			if tree == "" {
				tree = "layouts"
			}
			old := sqlcTree(t, tree)
			updated := maps.Clone(old)
			status := byte('M')
			switch body, ok := old[c.file]; {
			case !ok:
				status, updated[c.file] = 'A', c.to
			case c.from == "" && c.to == "":
				status = 'D'
				delete(updated, c.file)
			case !strings.Contains(body, c.from):
				t.Fatalf("%s holds no %q", c.file, c.from)
			default:
				updated[c.file] = strings.Replace(body, c.from, c.to, 1)
			}
			m, tests := sqlcMap()
			in := testimpact.Input{Config: cfg, Map: m, Tests: tests, Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: c.file, Status: status}}}
			if c.moved {
				in.BuildList = &testimpact.BuildList{Moved: []testimpact.Moved{{Path: "example.com/driver", From: "v1.0.0", To: "v1.1.0"}}}
			}
			plan := selectPlan(t, in)
			if plan.Mode != c.wantMode {
				t.Fatalf("mode = %q (%q), want %q", plan.Mode, plan.Full, c.wantMode)
			}
			switch c.wantMode {
			case testimpact.ModeFull:
				if !slices.ContainsFunc(plan.Full, func(why string) bool { return strings.Contains(why, c.wantReason) }) {
					t.Errorf("full for %q, want a reason holding %q", plan.Full, c.wantReason)
				}
				return
			case testimpact.ModeEmpty:
				if !slices.Equal(plan.Unreached, []string{c.file}) {
					t.Errorf("unreached = %q, want [%s]", plan.Unreached, c.file)
				}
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

// A source that cannot list the tree finds no config of sqlc that did not
// change, so a changed .sql file runs every test, and says why.
func TestTypedQueriesRunEveryTestWhereTheConfigsCannotBeFound(t *testing.T) {
	t.Parallel()
	old := sqlcTree(t, "layouts")
	updated := maps.Clone(old)
	updated["libs/beside/store/items.sql"] = strings.Replace(old["libs/beside/store/items.sql"], "WHERE id = $1", "WHERE id = $1 LIMIT 1", 1)
	m, tests := sqlcMap()
	plan := selectPlan(t, testimpact.Input{Config: sqlcConfig(t), Map: m, Tests: tests,
		Source:  noListing{source{old: old, updated: updated}},
		Changes: []testimpact.Change{{Path: "libs/beside/store/items.sql", Status: 'M'}},
	})
	const want = "libs/beside/store/items.sql changed: the files of the tree could not be listed to find the configs of sqlc (generated.sqlc.configFiles), so which code is generated from it is not known"
	if plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Full, []string{want}) {
		t.Errorf("plan = %s %q, want full for %q", plan.Mode, plan.Full, want)
	}
}
