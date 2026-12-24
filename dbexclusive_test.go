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
