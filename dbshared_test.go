// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// onShared is the use of a test that works in its own part of the shared
// database, as FoldUse writes it, with what the statements of its code
// name.
func onShared(named ...string) *testimpact.DBUse {
	use := testimpact.FoldUse([]testimpact.UseLine{{Database: "app_db_3c23c23f", Shared: true}})
	for _, table := range named {
		use.Named = append(use.Named, "table public."+table)
	}
	return use
}

// The fixture: the map of a module whose tests stand on the shared
// database, as every module's but e2e's and apps/fleetd's is. It holds a
// catalog and none of db/embed.go's functions: the kit made the databases.
//
//	actors <- draft_links, holds, menu_prices, speed_targets, view_costs
//	menu_prices <- view_costs
//
// Each test names actors, as the kit's own statements make every test.
// TestEmbeds executed the package that embeds the migrations and
// TestReadsMigrations lists a directory of them: the rules of any file,
// which pick them here as in every map (a new file under a tree a package
// embeds from reaches who executed that package).
func sharedFixture(known ...string) (*testimpact.Map, map[string][]string) {
	rec := func(name string, millis int64, use *testimpact.DBUse, funcs []string, read ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "libs/unit/internal/x", Name: name, Passed: true, Millis: millis, Read: read, DB: use}, Funcs: funcs}
	}
	m := testimpact.Build("c0", "libs/unit", known, []testimpact.Recorded{
		rec("TestLift", 1000, onShared("actors", "draft_links"), nil),
		rec("TestHoldExcept", 1000, onShared("actors", "holds"), nil),
		rec("TestPrices", 1000, onShared("actors", "menu_prices"), nil),
		rec("TestCosts", 1000, onShared("actors", "view_costs"), nil),
		rec("TestOther", 1000, onShared("actors"), nil),
		rec("TestCheapPair", 5, onShared("actors"), nil),
		rec("TestNameless", 1000, onShared(), nil),
		rec("TestOwn", 1000, &testimpact.DBUse{Seeded: true, Scanned: []string{"public.holds"}}, nil),
		rec("TestCheapOwn", 3, &testimpact.DBUse{Seeded: true}, nil),
		rec("TestOutlived", 1000, &testimpact.DBUse{Seeded: true, Unsure: "1 other sessions were connected when the test ended"}, nil),
		rec("TestEmbeds", 1000, nil, []string{"db/embed.go#Migrations"}),
		rec("TestReadsMigrations", 1000, nil, nil, "db/migrations/drafts/"),
		rec("TestNoDatabase", 1000, nil, nil),
	}, map[string]testimpact.Package{"db": {Embeds: []string{"db/migrations/host/2.sql"}}})
	m.Catalog = &testimpact.Catalog{
		Tables: []string{"public.actors", "public.draft_links", "public.holds", "public.menu_prices", "public.speed_targets", "public.view_costs"},
		ForeignKeys: [][2]string{
			{"public.draft_links", "public.actors"},
			{"public.holds", "public.actors"},
			{"public.menu_prices", "public.actors"},
			{"public.speed_targets", "public.actors"},
			{"public.view_costs", "public.actors"},
			{"public.view_costs", "public.menu_prices"},
		},
	}
	var names []string
	for _, t := range m.Tests {
		names = append(names, t.Name)
	}
	return m, map[string][]string{"libs/unit/internal/x": names}
}

// The fixtures of the tree: they write the tables a seeded test finds
// filled.
const sharedFixtures = "INSERT INTO actors VALUES (1);\nINSERT INTO speed_targets VALUES (1, 'merged-orders', 5);\nINSERT INTO holds VALUES (1, 1);\n"

// The price rows of the fixture, before and after one rate changed.
const (
	pricesBefore = "INSERT INTO menu_prices (actor_id, model, input_usd_nanos_per_mtok) VALUES\n    (1, 'marker/route-model', 150000000),\n    (2, 'marker/route-model', 200000000);\n"
	pricesAfter  = "INSERT INTO menu_prices (actor_id, model, input_usd_nanos_per_mtok) VALUES\n    (1, 'marker/route-model', 160000000),\n    (2, 'marker/route-model', 200000000);\n"
)

// Picked in the module's map for every new migration and every changed
// fixture: the cheapest test of each way a test comes by its database, and
// the tests whose use is not known, the one without a named statement
// among them.
var sharedAlways = []string{"TestCheapOwn", "TestCheapPair", "TestNameless", "TestOutlived"}

func TestAMigrationOrFixtureReachesTheTestsOnTheSharedDatabaseThatNameWhatItTouches(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	cases := []struct {
		name       string
		change     testimpact.Change
		old, body  string
		want       []string
		wantReason string // of the test named first in it, "<test>: <part of its reason>"
	}{
		{
			// The lift check's query and its tests read the old name.
			"a renamed column reaches the tests whose statements name its table",
			testimpact.Change{Path: "db/migrations/drafts/2.sql", Status: 'A'},
			"",
			"-- contract\n-- +goose Up\n\nALTER TABLE draft_links RENAME COLUMN applied_round_id TO lifted_round_id;\n",
			with(sharedAlways, "TestEmbeds", "TestLift", "TestReadsMigrations"),
			"TestLift: uses the table public.draft_links (a statement of its code names it), which db/migrations/drafts/2.sql changes (ALTER TABLE)",
		},
		{
			// A hold placed with a longer prefix is refused by the database.
			// The fixtures write holds: Seed is answered for by the cheapest
			// test of each way, not by every test that seeds.
			"a retyped column reaches who names its table and who used it in a database of its own",
			testimpact.Change{Path: "db/migrations/host/2.sql", Status: 'A'},
			"",
			"-- contract\n-- +goose Up\n\nALTER TABLE holds ALTER COLUMN ref_prefix TYPE varchar(10);\n",
			with(sharedAlways, "TestEmbeds", "TestHoldExcept", "TestOwn"),
			"TestOwn: uses the table public.holds (scanned it), which db/migrations/host/2.sql changes (ALTER TABLE)",
		},
		{
			// Every test that prices with the marker rates sees another
			// number; a cost row refers to its price row.
			"a changed fixture row reaches who names its table and who names a table that refers to it",
			testimpact.Change{Path: "db/fixtures/costs/1.sql", Status: 'M'},
			pricesBefore, pricesAfter,
			with(sharedAlways, "TestCosts", "TestPrices"),
			"TestCosts: a statement of its code names the table public.view_costs, whose foreign key leads to the table public.menu_prices, rows of which db/fixtures/costs/1.sql, which changed, writes (INSERT INTO)",
		},
		{
			// Nothing writes or reads the column; the fixtures write its
			// table, and no test of the module names it.
			"a column added to a table that only the fixtures write reaches the cheapest test of each way",
			testimpact.Change{Path: "db/migrations/costs/2.sql", Status: 'A'},
			"",
			"-- +goose Up\n\nALTER TABLE speed_targets\n    ADD COLUMN note text CHECK (length(note) BETWEEN 1 AND 200);\n",
			with(sharedAlways, "TestEmbeds"),
			"TestCheapPair: the cheapest test that seeds its database as it does: Seed does the same for every such test of the module, and Seed uses the table public.speed_targets (db/fixtures/archive/1.sql writes it), which db/migrations/costs/2.sql changes (ALTER TABLE)",
		},
		{
			"a file that is not understood reaches every test that holds a database",
			testimpact.Change{Path: "db/migrations/costs/2.sql", Status: 'A'},
			"",
			"VACUUM speed_targets;\n",
			[]string{"TestCheapOwn", "TestCheapPair", "TestCosts", "TestEmbeds", "TestHoldExcept", "TestLift", "TestNameless", "TestOther", "TestOutlived", "TestOwn", "TestPrices"},
			"TestOther: holds a database made from the migrations, and db/migrations/costs/2.sql was added",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests := sharedFixture("libs/pkg/db/migrate.go#Migrate")
			old, updated := map[string]string{}, map[string]string{"db/fixtures/archive/1.sql": sharedFixtures, c.change.Path: c.body}
			if c.old != "" {
				old[c.change.Path] = c.old
			}
			plan := testimpact.Select(testimpact.Input{Config: cfg, Map: m, Tests: tests, Changes: []testimpact.Change{c.change}, Source: listed{source{old: old, updated: updated}}})
			var got []string
			reasons := map[string]string{}
			for _, pick := range plan.Picks {
				got = append(got, pick.Name)
				reasons[pick.Name] = pick.Reason
			}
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

func TestAMapWithoutACatalogRunsEveryTestThatHoldsADatabase(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	m, tests := sharedFixture("libs/pkg/db/migrate.go#Migrate")
	// No test recorded with these took a database of its own: the kit wrote
	// no catalog, and no statement's names were read.
	m.Catalog = nil
	for at := range m.Tests {
		if m.Tests[at].DB != nil {
			m.Tests[at].DB.Named = nil
		}
	}
	picked := func(c testimpact.Change, old, body string) []string {
		plan := testimpact.Select(testimpact.Input{Config: cfg, Map: m, Tests: tests, Changes: []testimpact.Change{c}, Source: listed{source{
			old: map[string]string{c.Path: old}, updated: map[string]string{c.Path: body},
		}}})
		var got []string
		for _, pick := range plan.Picks {
			got = append(got, pick.Name)
		}
		return got
	}
	every := []string{"TestCheapOwn", "TestCheapPair", "TestCosts", "TestHoldExcept", "TestLift", "TestNameless", "TestOther", "TestOutlived", "TestOwn", "TestPrices"}
	// The file's other rules still apply: the package that embeds the
	// migrations.
	if got, want := picked(testimpact.Change{Path: "db/migrations/costs/2.sql", Status: 'A'}, "", "ALTER TABLE speed_targets ADD COLUMN note text;\n"), with(every, "TestEmbeds"); !slices.Equal(got, want) {
		t.Errorf("without a catalog a new migration picked %q, want %q", got, want)
	}
	if got, want := picked(testimpact.Change{Path: "db/fixtures/costs/1.sql", Status: 'M'}, pricesBefore, pricesAfter), every; !slices.Equal(got, want) {
		t.Errorf("without a catalog a changed fixture picked %q, want %q: each of them seeds", got, want)
	}
}

func TestAMapOfTestsThatMakeTheirDatabasesFromTheFilesKeepsItsRules(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	// The same tests in a map that holds the three functions (e2e,
	// apps/fleetd): a test on the shared database runs for every
	// migration, as one whose use is not known, and Seed is a use of every
	// test that seeds.
	m, tests := sharedFixture("db/embed.go#files.Open", "db/embed.go#Roles", "libs/pkg/db/migrate.go#Migrate")
	plan := testimpact.Select(testimpact.Input{Config: cfg, Map: m, Tests: tests, Changes: []testimpact.Change{{Path: "db/migrations/drafts/2.sql", Status: 'A'}}, Source: listed{source{
		updated: map[string]string{
			"db/fixtures/archive/1.sql":  sharedFixtures,
			"db/migrations/drafts/2.sql": "ALTER TABLE draft_links RENAME COLUMN applied_round_id TO lifted_round_id;\n",
		},
	}}})
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Name)
	}
	want := []string{"TestCheapOwn", "TestCheapPair", "TestCosts", "TestHoldExcept", "TestLift", "TestNameless", "TestOther", "TestOutlived", "TestPrices", "TestReadsMigrations"}
	if !slices.Equal(got, want) {
		t.Errorf("in a map with the embedded-file functions the renamed column picked %q, want %q", got, want)
	}
	plan = testimpact.Select(testimpact.Input{Config: cfg, Map: m, Tests: tests, Changes: []testimpact.Change{{Path: "db/migrations/costs/2.sql", Status: 'A'}}, Source: listed{source{
		updated: map[string]string{
			"db/fixtures/archive/1.sql": sharedFixtures,
			"db/migrations/costs/2.sql": "ALTER TABLE speed_targets ADD COLUMN note text;\n",
		},
	}}})
	got = nil
	for _, pick := range plan.Picks {
		got = append(got, pick.Name)
	}
	want = []string{"TestCheapOwn", "TestCheapPair", "TestCosts", "TestHoldExcept", "TestLift", "TestNameless", "TestOther", "TestOutlived", "TestOwn", "TestPrices"}
	if !slices.Equal(got, want) {
		t.Errorf("in a map with the embedded-file functions a column added to what the fixtures write picked %q, want %q: every test that seeds", got, want)
	}
}

func TestADatabaseOfItsOwnWhoseCountsAreNotKnownIsNotStoodInForByNames(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	// A test that held the shared database and one of its own whose counts
	// are not known: the names answer for the shared one alone.
	use := testimpact.FoldUse([]testimpact.UseLine{
		{Database: "app_db_3c23c23f", Shared: true},
		{Database: "app_test_1", Seeded: true, Unsure: "2 other sessions were connected when the test ended"},
	})
	if got, want := use.Unsure, "2 other sessions were connected when the test ended"; got != want {
		t.Errorf("the use is not known because %q, want %q", got, want)
	}
	use.Named = []string{"table public.actors"}
	m, tests := sharedFixture("libs/pkg/db/migrate.go#Migrate")
	for at := range m.Tests {
		if m.Tests[at].Name == "TestOther" {
			m.Tests[at].DB = use
		}
	}
	plan := testimpact.Select(testimpact.Input{Config: cfg, Map: m, Tests: tests, Changes: []testimpact.Change{{Path: "db/migrations/drafts/2.sql", Status: 'A'}}, Source: listed{source{
		updated: map[string]string{"db/migrations/drafts/2.sql": "ALTER TABLE draft_links ADD COLUMN note text;\n"},
	}}})
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Name)
	}
	if want := with(sharedAlways, "TestEmbeds", "TestLift", "TestOther", "TestReadsMigrations"); !slices.Equal(got, want) {
		t.Errorf("the migration picked %q, want %q", got, want)
	}
}
