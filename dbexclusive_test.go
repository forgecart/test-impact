// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// exclusiveConfig is the example config with its filesMap exclusive or
// not.
func exclusiveConfig(t *testing.T, exclusive bool) *testimpact.Config {
	t.Helper()
	cfg := exampleConfig(t)
	fm := *cfg.Database.FilesMap
	fm.Exclusive = exclusive
	cfg.Database.FilesMap = &fm
	return cfg
}

// exclusiveFixture is the map of a module whose every test binary's
// TestMain asks the package db for the embedded migration trees
// (db/embed.go#Trees) to hand them to the kit: every test executed the
// package that embeds the migrations. known are the functions the map
// holds beside those its tests executed.
//
//	TestNotes       the shared database: names actors, notes
//	TestHolds       the shared database: names actors, holds
//	TestOther       the shared database: names actors
//	TestCheapPair   the shared database: names actors, the cheapest
//	TestOwn         a database of its own: scanned holds
//	TestCheapOwn    a database of its own, the cheapest
//	TestApplies     the shared database: names actors; read the embedded
//	                migrations (db/embed.go#files.Open)
//	TestNoDatabase  none
func exclusiveFixture(known ...string) (*testimpact.Map, map[string][]string) {
	rec := func(name string, millis int64, use *testimpact.DBUse, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{
			Test:  testimpact.Test{Package: "libs/unit/internal/x", Name: name, Passed: true, Millis: millis, DB: use},
			Funcs: append([]string{"db/embed.go#Trees"}, funcs...),
		}
	}
	m := testimpact.Build("c0", "libs/unit", known, []testimpact.Recorded{
		rec("TestNotes", 1000, onShared("actors", "notes")),
		rec("TestHolds", 1000, onShared("actors", "holds")),
		rec("TestOther", 1000, onShared("actors")),
		rec("TestCheapPair", 5, onShared("actors")),
		rec("TestOwn", 1000, &testimpact.DBUse{Seeded: true, Scanned: []string{"public.holds"}}),
		rec("TestCheapOwn", 3, &testimpact.DBUse{Seeded: true}),
		rec("TestApplies", 1000, onShared("actors"), "db/embed.go#files.Open"),
		rec("TestNoDatabase", 1000, nil),
	}, map[string]testimpact.Package{"db": {Patterns: []string{"migrations"}}})
	m.Catalog = &testimpact.Catalog{
		Tables:      []string{"public.actors", "public.holds", "public.notes"},
		ForeignKeys: [][2]string{{"public.holds", "public.actors"}, {"public.notes", "public.actors"}},
	}
	var names []string
	for _, t := range m.Tests {
		names = append(names, t.Name)
	}
	return m, map[string][]string{"libs/unit/internal/x": names}
}

// Every test of exclusiveFixture: each executed the embedding package.
var exclusiveEvery = []string{"TestApplies", "TestCheapOwn", "TestCheapPair", "TestHolds", "TestNoDatabase", "TestNotes", "TestOther", "TestOwn"}

func TestAnExclusiveFilesMapLeavesAMigrationToTheDatabaseRules(t *testing.T) {
	t.Parallel()
	migration := testimpact.Change{Path: "db/migrations/notes/2.sql", Status: 'A'}
	body := "ALTER TABLE notes RENAME COLUMN body TO text;\n"
	// Only the fixtures of the tree: they write actors and holds, not
	// notes.
	fixtures := "INSERT INTO actors VALUES (1);\nINSERT INTO holds VALUES (1, 1);\n"
	cases := []struct {
		name       string
		exclusive  bool
		known      []string
		want       []string
		wantReason string // of the test named first in it, "<test>: <part of its reason>"
	}{
		{
			"without exclusive every test that executed the embedding package runs",
			false, []string{"libs/pkg/db/migrate.go#Migrate"},
			exclusiveEvery,
			"TestNoDatabase: executed the package db, one of whose //go:embed patterns takes db/migrations/notes/2.sql",
		},
		{
			"with exclusive the tests that name the table, the tree's reader and the stand-ins run",
			true, []string{"libs/pkg/db/migrate.go#Migrate"},
			[]string{"TestApplies", "TestCheapOwn", "TestCheapPair", "TestNotes"},
			"TestNotes: uses the table public.notes (a statement of its code names it), which db/migrations/notes/2.sql changes (ALTER TABLE)",
		},
		{
			// A map that holds the three functions is otherwise read as one
			// whose tests make their databases from the files: there every
			// test on the shared database runs, as one whose use is not
			// known.
			"with exclusive a map that holds the three functions is read as one of the shared database",
			true, []string{"db/embed.go#Roles", "libs/pkg/db/migrate.go#Migrate"},
			[]string{"TestApplies", "TestCheapOwn", "TestCheapPair", "TestNotes"},
			"TestApplies: read the embedded migrations (db/embed.go files.Open), where db/migrations/notes/2.sql was added",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests := exclusiveFixture(c.known...)
			plan := selectPlan(t, testimpact.Input{Config: exclusiveConfig(t, c.exclusive), Map: m, Tests: tests, Changes: []testimpact.Change{migration}, Source: listed{source{
				updated: map[string]string{"db/fixtures/archive/1.sql": fixtures, migration.Path: body},
			}}})
			got, reasons := picked(plan)
			if plan.Mode != testimpact.ModePicked || !slices.Equal(got, c.want) {
				t.Errorf("the plan is %s and picked %q, want %s and %q", plan.Mode, got, testimpact.ModePicked, c.want)
			}
			name, part, _ := strings.Cut(c.wantReason, ": ")
			if !strings.Contains(reasons[name], part) {
				t.Errorf("the reason of %s = %q, want it to hold %q", name, reasons[name], part)
			}
		})
	}
}

// exclusive covers only the files the database's patterns hold: another
// file the package embeds from the same tree is no migration, and still
// reaches every test that executed the package.
func TestAnExclusiveFilesMapLeavesAnotherEmbeddedFileToTheEmbedRule(t *testing.T) {
	t.Parallel()
	m, tests := exclusiveFixture("libs/pkg/db/migrate.go#Migrate")
	change := testimpact.Change{Path: "db/migrations/notes/README.md", Status: 'M'}
	plan := selectPlan(t, testimpact.Input{Config: exclusiveConfig(t, true), Map: m, Tests: tests, Changes: []testimpact.Change{change}, Source: listed{source{
		old: map[string]string{change.Path: "Notes.\n"}, updated: map[string]string{change.Path: "The notes.\n"},
	}}})
	got, reasons := picked(plan)
	if !slices.Equal(got, exclusiveEvery) {
		t.Errorf("the embedded README picked %q, want %q", got, exclusiveEvery)
	}
	if want := "executed the package db, one of whose //go:embed patterns takes " + change.Path; !strings.Contains(reasons["TestNoDatabase"], want) {
		t.Errorf("the reason of TestNoDatabase = %q, want it to hold %q", reasons["TestNoDatabase"], want)
	}
}

// exclusive is a kind's own: a kind's migration is left to that kind's
// rules where its filesMap says so, and the unnamed database's migration
// still reaches every test that executed the embedding package.
func TestAnExclusiveFilesMapIsADatabaseKindsOwn(t *testing.T) {
	t.Parallel()
	cfg := kindsConfig(t)
	cfg.Database.Kinds["accounts"].FilesMap = &testimpact.FilesMap{
		EmbeddedOpen: "db/embed.go#accounts.Open", EmbeddedRoles: "db/embed.go#Roles", Migrate: "libs/pkg/db/migrate.go#Migrate", Exclusive: true,
	}
	// kindsFixture's tests, each of which executed the embedding package.
	base, tests := kindsFixture()
	var recorded []testimpact.Recorded
	for _, test := range base.Tests {
		recorded = append(recorded, testimpact.Recorded{Test: test, Funcs: []string{"db/embed.go#Trees"}})
	}
	m := testimpact.Build("c0", "e2e", nil, recorded, map[string]testimpact.Package{"db": {Patterns: []string{"main", "accounts"}}})
	m.Catalog, m.Catalogs = base.Catalog, base.Catalogs
	plan := func(file string) []string {
		got, _ := picked(selectPlan(t, testimpact.Input{Config: cfg, Map: m, Tests: tests, Changes: []testimpact.Change{{Path: file, Status: 'A'}}, Source: dirListed{source{
			updated: map[string]string{file: "ALTER TABLE users ADD COLUMN note text;\n"},
		}}}))
		return got
	}
	if got, want := plan("db/accounts/team/2.sql"), []string{"TestAccountsUsers", "TestCheapAccounts"}; !slices.Equal(got, want) {
		t.Errorf("the kind's migration picked %q, want %q", got, want)
	}
	every := []string{"TestAccountsUsers", "TestBoth", "TestCheapAccounts", "TestCheapMain", "TestMainUsers", "TestNoDatabase", "TestOrders", "TestSessions"}
	if got := plan("db/main/team/2.sql"); !slices.Equal(got, every) {
		t.Errorf("the unnamed database's migration picked %q, want %q", got, every)
	}
}

// A map that holds the catalog of one database and none of another says that
// no test of the recording held the second: the kit writes the catalog of each
// database it hands to a test. Where only the functions of that one's filesMap
// read its files (exclusive), a changed one runs those who read them, and not
// every test that executed the package that embeds them. Where any of this is
// not known, all of these run, as in a map without a catalog.
func TestAFileOfADatabaseThatNoTestHeldReachesWhoReadIt(t *testing.T) {
	t.Parallel()
	const (
		accounts = "db/accounts/team/2.sql"
		trees    = "db/embed.go#Trees"
		open     = "db/embed.go#accounts.Open"
		migrate  = "libs/pkg/db/migrate.go#Migrate"
	)
	every := []string{"TestCheap", "TestNoDatabase", "TestOrders", "TestOther", "TestUsers"}
	// executed adds a function to what a test executed.
	executed := func(name, fn string) func(*testimpact.Map) {
		return func(m *testimpact.Map) {
			at := slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == name })
			m.Tests[at].Executed = append(m.Tests[at].Executed, slices.Index(m.Funcs, fn))
			slices.Sort(m.Tests[at].Executed)
		}
	}
	used := func(name string, set func(*testimpact.Test)) func(*testimpact.Map) {
		return func(m *testimpact.Map) {
			set(&m.Tests[slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == name })])
		}
	}
	holds := func(cfg *testimpact.Config) { cfg.Kit = &testimpact.Kit{Hold: &testimpact.KitHold{}} }
	holder := func(version int, fns ...string) func(*testimpact.Map) {
		return func(m *testimpact.Map) {
			h := testimpact.Holder{Version: version, Package: "e2e/db"}
			for _, fn := range fns {
				h.Executed = append(h.Executed, slices.Index(m.Funcs, fn))
			}
			slices.Sort(h.Executed)
			m.Holders = []testimpact.Holder{h}
		}
	}
	for _, c := range []struct {
		name string
		// file came with the change where status is empty.
		file   string
		status byte
		with   func(*testimpact.Map)
		config func(*testimpact.Config)
		want   []string
		// reason is part of what the plan says of the first test it wants, or
		// of its notes where it wants none.
		reason string
	}{
		{name: "no test held it or read its files", file: accounts, reason: accounts + " was added: the map holds the catalog of another database and not of its own"},
		{name: "a migration changed", file: accounts, status: 'M', reason: accounts + " changed: the map holds the catalog of another database"},
		{name: "a fixture came", file: "db/fixtures/accounts/team/2.sql", reason: "db/fixtures/accounts/team/2.sql was added: the map holds the catalog of another database"},
		{name: "the roles changed", file: "db/accounts-roles.sql", status: 'M', reason: "db/accounts-roles.sql changed: the map holds the catalog of another database"},
		{name: "a test read its migrations", file: accounts, with: executed("TestOther", open), want: []string{"TestOther"}, reason: "read the embedded migrations (db/embed.go accounts.Open), where " + accounts + " was added"},
		{name: "a test applied them", file: accounts, with: executed("TestOther", migrate), want: []string{"TestOther"}, reason: "applied migrations itself (libs/pkg/db Migrate), and " + accounts + " was added"},
		{name: "a test read its roles", file: "db/accounts-roles.sql", status: 'M', with: executed("TestOther", "db/embed.go#Roles"), want: []string{"TestOther"}, reason: "read the embedded roles (db/embed.go Roles)"},
		{name: "a test listed a folder above it", file: accounts, with: used("TestOther", func(t *testimpact.Test) { t.Read = []string{"db/"} }), want: []string{"TestOther"}, reason: "under which " + accounts + " was added"},
		{name: "a test held one, and the kit wrote no catalog of it", file: accounts, with: used("TestOther", func(t *testimpact.Test) { t.DBs = map[string]*testimpact.DBUse{"accounts": {}} }), want: []string{"TestOther"}, reason: "holds a database, and " + accounts + " was added: the map holds no catalog"},
		{name: "a test held one of a kind that the config did not name then", file: accounts, with: used("TestOther", func(t *testimpact.Test) {
			t.DB, _ = testimpact.FoldUses([]testimpact.UseLine{{Database: "x", Kind: "accounts"}}, nil)
		}), want: []string{"TestOther"}, reason: `may hold a database of the kind accounts (the kit wrote a use line for the database kind "accounts"`},
		{name: "its package's holder read them", file: accounts, config: holds, with: holder(testimpact.HolderVersion, trees, open), want: []string{"TestCheap"}, reason: "the cheapest test of e2e/db, whose holder may make a database of it, and " + accounts + " was added"},
		{name: "the holder did not", file: accounts, config: holds, with: holder(testimpact.HolderVersion, trees), reason: accounts + " was added: the map holds the catalog of another database"},
		{name: "another version of the recorder says what the holder did", file: accounts, config: holds, with: holder(testimpact.HolderVersion+1, trees), want: []string{"TestCheap"}, reason: "whose holder may make a database of it"},
		{name: "the map does not say what a holder did", file: accounts, config: holds, want: every, reason: "executed the package db"},
		{name: "its filesMap is not exclusive", file: accounts, config: func(cfg *testimpact.Config) { cfg.Database.Kinds["accounts"].FilesMap.Exclusive = false }, want: every, reason: "executed the package db"},
		{name: "it has no filesMap", file: accounts, config: func(cfg *testimpact.Config) { cfg.Database.Kinds["accounts"].FilesMap = nil }, want: every, reason: "executed the package db"},
		{name: "the map holds no catalog at all", file: accounts, with: func(m *testimpact.Map) { m.Catalog = nil }, want: every, reason: "executed the package db"},
		{name: "another file lies beside it", file: "db/accounts/README.md", want: every, reason: "executed the package db"},
		{name: "it is the unnamed one, whose tests stand on the shared database", file: "db/main/team/2.sql", config: func(cfg *testimpact.Config) { cfg.Database.FilesMap = cfg.Database.Kinds["accounts"].FilesMap }, with: func(m *testimpact.Map) {
			m.Catalog, m.Catalogs = nil, map[string]*testimpact.Catalog{"accounts": {}}
		}, want: []string{"TestCheap", "TestOrders", "TestUsers"}, reason: "holds a database, and db/main/team/2.sql was added: the map holds no catalog"},
		{name: "it is the unnamed one, whose filesMap is not exclusive", file: "db/main/team/2.sql", with: func(m *testimpact.Map) {
			m.Catalog, m.Catalogs = nil, map[string]*testimpact.Catalog{"accounts": {}}
		}, want: every, reason: "holds a database, and db/main/team/2.sql was added: the map holds no catalog"},
		{name: "every file that no rule lists runs every test", file: accounts, config: func(cfg *testimpact.Config) { cfg.OtherFiles = testimpact.OtherFilesFull }, with: func(m *testimpact.Map) {
			m.Packages = nil
		}, reason: accounts + " was added: the map holds the catalog of another database"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cfg := kindsConfig(t)
			kind := cfg.Database.Kinds["accounts"]
			kind.Roles = []string{"db/accounts-roles.sql"}
			kind.FilesMap = &testimpact.FilesMap{EmbeddedOpen: open, EmbeddedRoles: "db/embed.go#Roles", Migrate: migrate, Exclusive: true}
			if c.config != nil {
				c.config(cfg)
			}
			rec := func(name string, millis int64, use *testimpact.DBUse) testimpact.Recorded {
				return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/db", Name: name, Passed: true, Millis: millis, DB: use}, Funcs: []string{trees}}
			}
			m := testimpact.Build("c0", "e2e", []string{open, "db/embed.go#Roles", migrate}, []testimpact.Recorded{
				rec("TestOrders", 1000, &testimpact.DBUse{Seeded: true, Scanned: []string{"public.orders"}}),
				rec("TestUsers", 1000, &testimpact.DBUse{Seeded: true, Scanned: []string{"public.users"}}),
				rec("TestCheap", 10, &testimpact.DBUse{Seeded: true}),
				rec("TestOther", 1000, nil),
				rec("TestNoDatabase", 1000, nil),
			}, map[string]testimpact.Package{"db": {Patterns: []string{"main", "accounts", "fixtures", "accounts-roles.sql"}}})
			m.Catalog = &testimpact.Catalog{Tables: []string{"public.orders", "public.users"}}
			var names []string
			for _, test := range m.Tests {
				names = append(names, test.Name)
			}
			if c.with != nil {
				c.with(m)
			}
			tree := source{old: map[string]string{}, updated: map[string]string{c.file: "ALTER TABLE users ADD COLUMN note text;\n"}}
			if c.status == 0 {
				c.status = 'A'
			}
			if c.status == 'M' {
				tree.old[c.file] = "ALTER TABLE users ADD COLUMN remark text;\n"
			}
			plan := selectPlan(t, testimpact.Input{Config: cfg, Map: m, Tests: map[string][]string{"e2e/db": names}, Changes: []testimpact.Change{{Path: c.file, Status: c.status}}, Source: dirListed{tree}})
			got, reasons := picked(plan)
			if plan.Mode == testimpact.ModeFull || !slices.Equal(got, c.want) {
				t.Fatalf("the plan is %s (%q) and picked %q, want %q", plan.Mode, plan.Full, got, c.want)
			}
			said := strings.Join(plan.Notes, "\n")
			if left := strings.Contains(said, "it runs no test for embedding it"); left == slices.Contains(got, "TestNoDatabase") {
				t.Errorf("the plan picked %q and notes %q", got, said)
			}
			if len(c.want) > 0 {
				said = reasons[c.want[0]]
			}
			if !strings.Contains(said, c.reason) {
				t.Errorf("the plan says %q, want it to hold %q", said, c.reason)
			}
		})
	}
}
