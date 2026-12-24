// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// policyBody stands in for the body of enable_row_policy.
const policyBody = "BEGIN EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY', target); END"

// policyDigest is the digest ArgumentFunctions would hold for policyBody.
func policyDigest() string {
	sum := sha256.Sum256([]byte(policyBody + "\x00"))
	return hex.EncodeToString(sum[:])[:12]
}

// The fixture: a small catalog and tests that each used one thing of it.
//
//	actors <- tasks <- task_notes     foreign keys
//	task_view                           a view on tasks
//	tasks                               its default reads the sequence task_numbers
//	holds                               a column of the type hold_state; its trigger holds_guard writes audit
//	watched                              its trigger runs statements it builds
func dbFixture() (*testimpact.Map, map[string][]string) {
	catalog := &testimpact.Catalog{
		Tables:    []string{"public.actors", "public.audit", "public.holds", "public.lonely", "public.task_notes", "public.tasks", "public.watched"},
		Views:     []string{"public.task_view"},
		Sequences: []string{"public.task_numbers"},
		Types:     []string{"public.hold_state"},
		Functions: map[string][]string{
			"public.holds_guard":       {"BEGIN INSERT INTO audit VALUES (1); RETURN NEW; END"},
			"public.watched_guard":     {"BEGIN EXECUTE 'INSERT INTO ' || tg_argv[0] || ' VALUES (1)'; RETURN NEW; END"},
			"public.enable_row_policy": {policyBody},
		},
		SetupReads:  []string{"e2e/helpers/slots.go#rekeySlot"},
		Indexes:     map[string]string{"public.tasks_by_state": "public.tasks", "public.tasks_pkey": "public.tasks"},
		ForeignKeys: [][2]string{{"public.task_notes", "public.tasks"}, {"public.tasks", "public.actors"}},
		Depends: [][2]string{
			{"view public.task_view", "table public.tasks"},
			{"table public.tasks", "sequence public.task_numbers"},
			{"table public.holds", "type public.hold_state"},
			{"table public.holds", "function public.holds_guard"},
			{"table public.watched", "function public.watched_guard"},
		},
	}
	rec := func(name string, millis int64, use *testimpact.DBUse, funcs []string, read ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/db", Name: name, Passed: true, Millis: millis, Read: read, DB: use}, Funcs: funcs}
	}
	seeded := func(use testimpact.DBUse) *testimpact.DBUse {
		use.Seeded = true
		return &use
	}
	m := testimpact.Build("c0", "e2e", []string{"db/embed.go#files.Open", "db/embed.go#Roles", "libs/pkg/db/migrate.go#Migrate"}, []testimpact.Recorded{
		rec("TestTasks", 1000, seeded(testimpact.DBUse{Scanned: []string{"public.tasks"}, Inserted: []string{"public.tasks"}}), nil),
		rec("TestNotes", 1000, seeded(testimpact.DBUse{Scanned: []string{"public.task_notes"}, Changed: []string{"public.task_notes"}}), nil),
		rec("TestHolds", 1000, seeded(testimpact.DBUse{Inserted: []string{"public.holds"}}), nil),
		rec("TestAudit", 1000, seeded(testimpact.DBUse{Scanned: []string{"public.audit"}}), nil),
		rec("TestView", 1000, seeded(testimpact.DBUse{Named: []string{"view public.task_view"}}), nil),
		rec("TestActors", 1000, seeded(testimpact.DBUse{Scanned: []string{"public.actors"}, Changed: []string{"public.actors"}}), nil),
		rec("TestSequence", 1000, seeded(testimpact.DBUse{Sequences: []string{"public.task_numbers"}}), nil),
		rec("TestLonely", 1000, seeded(testimpact.DBUse{Named: []string{"table public.lonely"}, Truncates: []string{"table public.lonely"}}), nil),
		rec("TestUnsure", 1000, seeded(testimpact.DBUse{Unsure: "1 other sessions were connected when the test ended"}), nil),
		rec("TestCheap", 10, seeded(testimpact.DBUse{}), nil),
		rec("TestSetup", 500, seeded(testimpact.DBUse{}), []string{"e2e/helpers/slots.go#rekeySlot"}),
		rec("TestSetupToo", 600, seeded(testimpact.DBUse{}), []string{"e2e/helpers/slots.go#rekeySlot"}),
		rec("TestWalker", 1000, seeded(testimpact.DBUse{Catalog: "a statement of its code reads the catalog (pg_class)"}), nil),
		rec("TestMigrates", 5, &testimpact.DBUse{}, []string{"libs/pkg/db/migrate.go#Migrate"}),
		rec("TestEmbedded", 1000, nil, []string{"db/embed.go#files.Open"}),
		rec("TestRoles", 1000, nil, []string{"db/embed.go#Roles"}),
		rec("TestReadsMigrations", 1000, nil, nil, "db/migrations/team/"),
		rec("TestListsMigrations", 1000, nil, nil, "db/migrations/"),
		rec("TestReadsFixtures", 1000, nil, nil, "db/fixtures/team/"),
		rec("TestNoDatabase", 1000, nil, nil),
	}, map[string]testimpact.Package{"db": {Embeds: []string{"db/migrations/team/1.sql"}}})
	m.Catalog = catalog
	var names []string
	for _, t := range m.Tests {
		names = append(names, t.Name)
	}
	return m, map[string][]string{"e2e/db": names}
}

// Always picked for a new migration: who reads or applies the files
// itself, whose use is not known, who reads the catalog, the cheapest test
// with a database, and the cheapest that runs the setup that reads the
// catalogs. For a fixture the reader of the catalog runs only
// when the fixture writes a table no recorded test could have seen.
var (
	migrationAlways = []string{"TestCheap", "TestEmbedded", "TestListsMigrations", "TestMigrates", "TestReadsMigrations", "TestSetup", "TestUnsure", "TestWalker"}
	fixtureAlways   = []string{"TestCheap", "TestReadsFixtures", "TestSetup", "TestUnsure"}
	everyDatabase   = []string{"TestActors", "TestAudit", "TestCheap", "TestHolds", "TestLonely", "TestMigrates", "TestNotes", "TestSequence", "TestSetup", "TestSetupToo", "TestTasks", "TestUnsure", "TestView", "TestWalker"}
	everySeeded     = []string{"TestActors", "TestAudit", "TestCheap", "TestHolds", "TestLonely", "TestNotes", "TestSequence", "TestSetup", "TestSetupToo", "TestTasks", "TestUnsure", "TestView", "TestWalker"}
)

// listed is a source that lists the fixtures of the tree under test: the
// files of its updated tree under db/fixtures/.
type listed struct{ source }

func (s listed) Fixtures() ([]string, bool) {
	var files []string
	for file := range s.updated {
		if strings.HasPrefix(file, "db/fixtures/") {
			files = append(files, file)
		}
	}
	slices.Sort(files)
	return files, true
}

func with(base []string, more ...string) []string {
	out := append(slices.Clone(base), more...)
	slices.Sort(out)
	return slices.Compact(out)
}

func TestAMigrationOrFixtureReachesTheTestsThatUsedWhatItTouches(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const migration, fixture = "db/migrations/team/2.sql", "db/fixtures/team/2.sql"
	cases := []struct {
		name       string
		file, body string
		wantMode   string
		want       []string
		wantReason string // of the test named first in it, "<test>: <part of its reason>"
	}{
		{
			"a column added to a table reaches who scanned or wrote it and who names a view on it", migration,
			"-- +goose Up\nALTER TABLE tasks ADD COLUMN note text CHECK (char_length(note) < 10);\n",
			testimpact.ModePicked, with(migrationAlways, "TestTasks", "TestView"),
			"TestView: uses the view public.task_view (a statement of its code names it), which depends on the table public.tasks, which db/migrations/team/2.sql changes (ALTER TABLE)",
		},
		{
			"a new table reaches who changed rows of the tables its foreign keys refer to", migration,
			"CREATE TABLE task_marks (\n  actor_id bigint NOT NULL,\n  task_id bigint NOT NULL,\n  PRIMARY KEY (actor_id, task_id),\n  FOREIGN KEY (actor_id) REFERENCES actors (actor_id)\n);\nSELECT enable_row_policy('task_marks');\nREVOKE UPDATE, DELETE ON task_marks FROM app_api;\nCREATE UNIQUE INDEX task_marks_one ON task_marks (actor_id);\n",
			testimpact.ModePicked, with(migrationAlways, "TestActors"),
			"TestActors: updated, deleted or truncates rows of the table public.actors, which a new foreign key of db/migrations/team/2.sql refers to (CREATE TABLE task_marks)",
		},
		{
			"a new foreign key reaches who truncates the table it refers to", migration,
			"ALTER TABLE holds ADD COLUMN lonely_id int REFERENCES lonely;\n",
			testimpact.ModePicked, with(migrationAlways, "TestHolds", "TestLonely"),
			"TestLonely: updated, deleted or truncates rows of the table public.lonely, which a new foreign key",
		},
		{
			"an index made or dropped reaches the users of its table", migration,
			"CREATE INDEX CONCURRENTLY tasks_by_note ON tasks (note);\nDROP INDEX IF EXISTS tasks_by_state;\n",
			testimpact.ModePicked, with(migrationAlways, "TestTasks", "TestView"),
			"TestTasks: uses the table public.tasks (inserted rows into it), which db/migrations/team/2.sql changes (CREATE INDEX)",
		},
		{
			"a replaced function reaches the users of the table whose trigger runs it", migration,
			"-- +goose StatementBegin\nCREATE OR REPLACE FUNCTION holds_guard() RETURNS trigger LANGUAGE plpgsql AS $fn$\nBEGIN\n  RETURN NEW; -- ; not a statement's end\nEND\n$fn$;\n-- +goose StatementEnd\n",
			testimpact.ModePicked, with(migrationAlways, "TestHolds"),
			"TestHolds: uses the table public.holds (inserted rows into it), which depends on the function public.holds_guard, which db/migrations/team/2.sql changes (CREATE FUNCTION)",
		},
		{
			"a changed table reaches the users of a table whose trigger function names it", migration,
			"ALTER TABLE audit ADD COLUMN at timestamptz;\n",
			testimpact.ModePicked, with(migrationAlways, "TestAudit", "TestHolds"),
			"TestHolds: uses the table public.holds (inserted rows into it), which depends on the function public.holds_guard, which depends on the table public.audit, which",
		},
		{
			"a changed type reaches the users of the tables with a column of it", migration,
			"ALTER TYPE hold_state ADD VALUE 'waived';\n",
			testimpact.ModePicked, with(migrationAlways, "TestHolds"), "TestHolds: uses the table public.holds (inserted rows into it), which depends on the type public.hold_state",
		},
		{
			"a changed sequence reaches who read it and the users of the table whose default reads it", migration,
			"ALTER SEQUENCE task_numbers RESTART WITH 100;\n",
			testimpact.ModePicked, with(migrationAlways, "TestSequence", "TestTasks", "TestView"), "TestSequence: uses the sequence public.task_numbers (read it)",
		},
		{
			"a trigger and a policy reach the users of their table", migration,
			"CREATE TRIGGER tasks_fixed BEFORE UPDATE OF note, state ON tasks FOR EACH ROW EXECUTE FUNCTION holds_guard();\nCREATE POLICY mine ON holds USING (actor_id = 1) WITH CHECK (actor_id = 1);\n",
			testimpact.ModePicked, with(migrationAlways, "TestHolds", "TestTasks", "TestView"), "TestHolds: uses the table public.holds (inserted rows into it), which db/migrations/team/2.sql changes (CREATE POLICY)",
		},
		{
			"a right on a named table reaches the users of the table", migration,
			"REVOKE INSERT, UPDATE ON holds, audit FROM app_gateway;\nGRANT EXECUTE ON FUNCTION holds_guard() TO app_api;\n",
			testimpact.ModePicked, with(migrationAlways, "TestAudit", "TestHolds"), "TestAudit: uses the table public.audit (scanned it), which db/migrations/team/2.sql changes (REVOKE)",
		},
		{
			"a comment on a column reaches the users of its table", migration,
			"COMMENT ON COLUMN public.holds.state IS 'the hold''s state';\n",
			testimpact.ModePicked, with(migrationAlways, "TestHolds"), "TestHolds: uses the table public.holds",
		},
		{
			"rows removed reach the users of the tables whose foreign keys lead there", migration,
			"DELETE FROM actors WHERE actor_id = 7;\n",
			testimpact.ModePicked, with(migrationAlways, "TestActors", "TestNotes", "TestTasks", "TestView"),
			"TestNotes: uses the table public.task_notes (updated or deleted its rows), which db/migrations/team/2.sql reaches through foreign keys (DELETE FROM actors)",
		},
		{
			"a truncate reaches the same", migration,
			"TRUNCATE TABLE tasks CASCADE;\n",
			testimpact.ModePicked, with(migrationAlways, "TestNotes", "TestTasks", "TestView"), "TestNotes: uses the table public.task_notes",
		},
		{
			"a role given to a role runs every test with a database", migration,
			"GRANT app_platform TO app_api;\n",
			testimpact.ModePicked, with(everyDatabase, "TestEmbedded", "TestListsMigrations", "TestReadsMigrations"),
			"TestHolds: holds a database made from the migrations, and db/migrations/team/2.sql was added: the statement GRANT gives or takes a role",
		},
		{
			"a right on all tables runs every test with a database", migration,
			"GRANT SELECT ON ALL TABLES IN SCHEMA public TO app_api;\n",
			testimpact.ModePicked, with(everyDatabase, "TestEmbedded", "TestListsMigrations", "TestReadsMigrations"), "TestHolds: holds a database made from the migrations",
		},
		{
			"a statement that is not understood runs every test with a database", migration,
			"ALTER TABLE tasks ADD COLUMN a int;\nDO $$ BEGIN PERFORM 1; END $$;\n",
			testimpact.ModePicked, with(everyDatabase, "TestEmbedded", "TestListsMigrations", "TestReadsMigrations"),
			"TestAudit: holds a database made from the migrations, and db/migrations/team/2.sql was added: the statement DO ... is not understood, so what it touches is not known",
		},
		{
			"a statement that reads through a query it does not follow runs every test with a database", migration,
			"WITH gone AS (DELETE FROM tasks RETURNING *) INSERT INTO audit SELECT * FROM gone;\n",
			testimpact.ModePicked, with(everyDatabase, "TestEmbedded", "TestListsMigrations", "TestReadsMigrations"), "TestAudit: holds a database made from the migrations",
		},
		{
			"a name no migration makes runs every test with a database", migration,
			"DROP TABLE IF EXISTS nowhere;\n",
			testimpact.ModePicked, with(everyDatabase, "TestEmbedded", "TestListsMigrations", "TestReadsMigrations"),
			"TestAudit: holds a database made from the migrations, and db/migrations/team/2.sql was added: it names nowhere (DROP TABLE), which neither the map's catalog nor a changed migration makes",
		},
		{
			"a call of a function that is not believed runs every test with a database", migration,
			"SELECT holds_guard('tasks');\n",
			testimpact.ModePicked, with(everyDatabase, "TestEmbedded", "TestListsMigrations", "TestReadsMigrations"), "TestAudit: holds a database made from the migrations, and db/migrations/team/2.sql was added: the function holds_guard is not the one",
		},
		{
			"text that does not read to its end runs every test with a database", migration,
			"ALTER TABLE tasks ADD COLUMN a text DEFAULT 'open;\n",
			testimpact.ModePicked, with(everyDatabase, "TestEmbedded", "TestListsMigrations", "TestReadsMigrations"), "TestAudit: holds a database made from the migrations",
		},
		{
			"a setting of the session runs every test", migration,
			"SET search_path = other, public;\n",
			testimpact.ModeFull, nil, "",
		},
		{
			"an extension runs every test", migration,
			"CREATE EXTENSION IF NOT EXISTS pgcrypto;\n",
			testimpact.ModeFull, nil, "",
		},
		{
			"a fixture's rows reach who used the table and what its trigger function names", fixture,
			"INSERT INTO holds (actor_id, state) VALUES\n  (1, 'open'),\n  (2, 'closed; (not the end)');\n",
			testimpact.ModePicked, with(fixtureAlways, "TestAudit", "TestHolds"),
			"TestAudit: uses the table public.audit (scanned it), which db/fixtures/team/2.sql writes rows of the table public.holds (INSERT INTO), which runs the function public.holds_guard that names it",
		},
		{
			"a fixture's rows in a table whose trigger builds its statements run every seeded test", fixture,
			"INSERT INTO watched VALUES (1);\n",
			testimpact.ModePicked, with(everySeeded, "TestReadsFixtures"),
			"TestAudit: seeded its database with the fixtures, and db/fixtures/team/2.sql was added: the function public.watched_guard, which runs when",
		},
		{
			"a fixture that reaches no test's tables runs the cheapest seeded test alone", fixture,
			"INSERT INTO lonely VALUES (1);\n",
			testimpact.ModePicked, with(fixtureAlways, "TestLonely"), "TestCheap: the cheapest test that seeded its database with the fixtures: it shows that db/fixtures/team/2.sql, which was added, applies",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests := dbFixture()
			plan := selectPlan(t, testimpact.Input{
				Map: m, Tests: tests, Changes: []testimpact.Change{{Path: c.file, Status: 'A'}},
				Source: listed{source{updated: map[string]string{c.file: c.body}}},
				Config: withArguments(cfg, map[string]string{"enable_row_policy": policyDigest()}),
			})
			if plan.Mode != c.wantMode {
				t.Fatalf("mode = %q (%q), want %q", plan.Mode, plan.Full, c.wantMode)
			}
			var got []string
			reasons := map[string]string{}
			for _, pick := range plan.Picks {
				got = append(got, pick.Name)
				reasons[pick.Name] = pick.Reason
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if name, part, ok := strings.Cut(c.wantReason, ": "); ok && !strings.Contains(reasons[name], part) {
				t.Errorf("the reason of %s = %q, want it to hold %q", name, reasons[name], part)
			}
		})
	}
}

func TestAChangeOfSeveralDatabaseFilesIsReadTogether(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	m, tests := dbFixture()
	input := func(old, updated map[string]string, changes ...testimpact.Change) testimpact.Input {
		return testimpact.Input{
			Map: m, Tests: tests, Changes: changes, Source: listed{source{old: old, updated: updated}},
			Config: withArguments(cfg, map[string]string{"enable_row_policy": policyDigest()}),
		}
	}
	picked := func(plan testimpact.Plan) []string {
		var names []string
		for _, pick := range plan.Picks {
			names = append(names, pick.Name)
		}
		return names
	}

	// A table one migration makes is known to the next, and to a fixture.
	plan := selectPlan(t, input(nil, map[string]string{
		"db/migrations/team/2.sql": "CREATE TABLE task_marks (id int PRIMARY KEY);\n",
		"db/migrations/team/3.sql": "ALTER TABLE task_marks ADD COLUMN note text;\nCREATE INDEX task_marks_note ON task_marks (note);\n",
		"db/migrations/team/4.sql": "DROP INDEX task_marks_note;\n",
		"db/fixtures/team/2.sql":   "INSERT INTO task_marks VALUES (1);\n",
	}, testimpact.Change{Path: "db/migrations/team/2.sql", Status: 'A'}, testimpact.Change{Path: "db/migrations/team/3.sql", Status: 'A'},
		testimpact.Change{Path: "db/migrations/team/4.sql", Status: 'A'}, testimpact.Change{Path: "db/fixtures/team/2.sql", Status: 'A'}))
	if got, want := picked(plan), with(migrationAlways, fixtureAlways...); !slices.Equal(got, want) {
		t.Errorf("a new table, changed again and filled, picked %q, want %q: no recorded test used it", got, want)
	}
	// The rows of a table no recorded test could have seen reach the test
	// that walks the catalog: it is picked for the migration and for the
	// fixture.
	for _, pick := range plan.Picks {
		if pick.Name == "TestWalker" && pick.More != 3 {
			t.Errorf("the reader of the catalog was picked for %d reasons (%q first), want 4: the three migrations, and the fixture's rows in a table it could not have seen", pick.More+1, pick.Reason)
		}
	}

	// A fixture that changed reaches what it wrote before and what it
	// writes now.
	plan = selectPlan(t, input(
		map[string]string{"db/fixtures/team/1.sql": "INSERT INTO tasks VALUES (1);\n"},
		map[string]string{"db/fixtures/team/1.sql": "INSERT INTO lonely VALUES (1);\n"},
		testimpact.Change{Path: "db/fixtures/team/1.sql", Status: 'M'}))
	// TestActors: it changed rows of actors, to which the rows the
	// fixture wrote into tasks refer.
	if got, want := picked(plan), []string{"TestActors", "TestCheap", "TestLonely", "TestSetup", "TestTasks", "TestUnsure", "TestView"}; !slices.Equal(got, want) {
		t.Errorf("a changed fixture picked %q, want %q", got, want)
	}

	// A call of enable_row_policy is not believed in a change that
	// replaces the function.
	plan = selectPlan(t, input(nil, map[string]string{
		"db/migrations/team/2.sql": "CREATE OR REPLACE FUNCTION enable_row_policy(target regclass) RETURNS void LANGUAGE sql AS 'SELECT 1';\n",
		"db/migrations/team/3.sql": "CREATE TABLE task_marks (id int PRIMARY KEY);\nSELECT enable_row_policy('task_marks');\n",
	}, testimpact.Change{Path: "db/migrations/team/2.sql", Status: 'A'}, testimpact.Change{Path: "db/migrations/team/3.sql", Status: 'A'}))
	if got, want := picked(plan), with(everyDatabase, "TestEmbedded", "TestListsMigrations", "TestReadsMigrations"); !slices.Equal(got, want) {
		t.Errorf("a call of a function the change replaces picked %q, want every test with a database, %q", got, want)
	}

	// Rows written to a table whose trigger the change makes reach what
	// the trigger's function, made by the change too, names.
	plan = selectPlan(t, input(nil, map[string]string{
		"db/migrations/team/2.sql": "CREATE FUNCTION lonely_guard() RETURNS trigger LANGUAGE plpgsql AS $fn$ BEGIN INSERT INTO audit VALUES (1); RETURN NEW; END $fn$;\n" +
			"CREATE TRIGGER lonely_guard AFTER INSERT ON lonely FOR EACH ROW EXECUTE FUNCTION lonely_guard();\n",
		"db/fixtures/team/2.sql": "INSERT INTO lonely VALUES (1);\n",
	}, testimpact.Change{Path: "db/migrations/team/2.sql", Status: 'A'}, testimpact.Change{Path: "db/fixtures/team/2.sql", Status: 'A'}))
	if got, want := picked(plan), with(migrationAlways, append([]string{"TestAudit", "TestHolds", "TestLonely"}, fixtureAlways...)...); !slices.Equal(got, want) {
		t.Errorf("rows written to a table whose trigger the change makes picked %q, want %q: the users of the table the trigger's function names, and of the table whose own trigger names that one", got, want)
	}
	// Rows written through a function whose body the change does not
	// write as text: what it reaches is not known.
	plan = selectPlan(t, input(nil, map[string]string{
		"db/migrations/team/2.sql": "CREATE FUNCTION next_mark() RETURNS int LANGUAGE sql BEGIN ATOMIC INSERT INTO audit VALUES (1) RETURNING 1; END;\n",
		"db/fixtures/team/2.sql":   "INSERT INTO lonely VALUES (next_mark());\n",
	}, testimpact.Change{Path: "db/migrations/team/2.sql", Status: 'A'}, testimpact.Change{Path: "db/fixtures/team/2.sql", Status: 'A'}))
	for _, test := range everySeeded {
		if !slices.Contains(picked(plan), test) {
			t.Errorf("rows written through a function with a body that is not read did not pick %s, want every seeded test", test)
		}
	}

	// The first migration of a new context, in a directory no test can
	// have opened, making a table no test can have used: who lists the
	// tree of migrations itself runs, with who always runs, and the plan
	// says why no other test can be affected.
	plan = selectPlan(t, input(nil, map[string]string{
		"db/migrations/newctx/1.sql": "CREATE TABLE newctx_things (actor_id bigint PRIMARY KEY);\nSELECT enable_row_policy('newctx_things');\n",
	}, testimpact.Change{Path: "db/migrations/newctx/1.sql", Status: 'A'}))
	if got, want := picked(plan), []string{"TestCheap", "TestEmbedded", "TestListsMigrations", "TestMigrates", "TestSetup", "TestUnsure", "TestWalker"}; !slices.Equal(got, want) {
		t.Errorf("the first migration of a new context picked %q, want %q", got, want)
	}
	if len(plan.Notes) != 1 || !strings.Contains(plan.Notes[0], "db/migrations/newctx/1.sql was added and touches: table public.newctx_things (new: no recorded test can have used it).") {
		t.Errorf("the plan's notes = %q, want one that names the new table and says no recorded test can have used it", plan.Notes)
	}

	// The roles: every test with a database, and who reads the embedded
	// roles.
	plan = selectPlan(t, input(map[string]string{"db/roles.sql": "a"}, map[string]string{"db/roles.sql": "b"}, testimpact.Change{Path: "db/roles.sql", Status: 'M'}))
	if got, want := picked(plan), with(everyDatabase, "TestRoles"); !slices.Equal(got, want) {
		t.Errorf("changed roles picked %q, want %q", got, want)
	}

	// A map without a catalog cannot say what a test names: every test
	// that holds a database runs, beside the tests the file's other rules
	// pick (who opened its directory, who executed the package that embeds
	// it).
	m.Catalog = nil
	plan = selectPlan(t, input(nil, map[string]string{"db/migrations/team/2.sql": "ALTER TABLE lonely ADD COLUMN a int;\n"}, testimpact.Change{Path: "db/migrations/team/2.sql", Status: 'A'}))
	if got, want := picked(plan), with(everyDatabase, "TestEmbedded", "TestReadsMigrations", "TestRoles"); !slices.Equal(got, want) {
		t.Errorf("without the catalog a new migration picked %q, want %q", got, want)
	}
	// A map recorded before the kit wrote any test's use holds no test with
	// a database: it reads a migration by those other rules alone.
	for at := range m.Tests {
		m.Tests[at].DB = nil
	}
	plan = selectPlan(t, input(nil, map[string]string{"db/migrations/team/2.sql": "ALTER TABLE lonely ADD COLUMN a int;\n"}, testimpact.Change{Path: "db/migrations/team/2.sql", Status: 'A'}))
	if got, want := picked(plan), []string{"TestEmbedded", "TestReadsMigrations", "TestRoles"}; !slices.Equal(got, want) {
		t.Errorf("without any test's use a new migration picked %q, want %q", got, want)
	}
}

func TestTheUseOfATestFoldsTheDatabasesItHeld(t *testing.T) {
	t.Parallel()
	if got := testimpact.FoldUse(nil); got != nil {
		t.Errorf("the use of a test that held no database = %+v, want none", got)
	}
	lines, err := testimpact.ReadUseLines([]byte(`{"database":"a","seeded":true,"tables":{"public.tasks":{"scans":2},"public.holds":{"inserted":1,"updated":1}},"sequences":{"public.s":{"scans":1}}}
{"database":"b","tables":{"public.audit":{"deleted":3}}}
`))
	if err != nil {
		t.Fatalf("read the lines: %v", err)
	}
	got := testimpact.FoldUse(lines)
	want := testimpact.DBUse{
		Seeded: true, Scanned: []string{"public.tasks"}, Inserted: []string{"public.holds"},
		Changed: []string{"public.audit", "public.holds"}, Sequences: []string{"public.s"},
	}
	if got == nil || got.Unsure != want.Unsure || got.Seeded != want.Seeded || !slices.Equal(got.Scanned, want.Scanned) ||
		!slices.Equal(got.Inserted, want.Inserted) || !slices.Equal(got.Changed, want.Changed) || !slices.Equal(got.Sequences, want.Sequences) {
		t.Errorf("the use = %+v, want %+v", got, want)
	}
	shared := testimpact.FoldUse([]testimpact.UseLine{{Database: "app_shared", Shared: true}})
	if shared == nil || shared.Unsure == "" {
		t.Errorf("the use of a test on the shared database = %+v, want it not known", shared)
	}
	unsure := testimpact.FoldUse([]testimpact.UseLine{{Database: "a"}, {Database: "b", Unsure: "2 other sessions were connected when the test ended"}})
	if unsure == nil || unsure.Unsure != "2 other sessions were connected when the test ended" {
		t.Errorf("the use of a test with one unsure database = %+v, want it to carry the reason", unsure)
	}
}

// textSource is a tree of Go files held in memory.
type textSource map[string]string

func (s textSource) GoFilesOf(dir string) []string {
	var files []string
	for file := range s {
		if strings.HasSuffix(file, ".go") && file[:strings.LastIndexByte(file, '/')] == dir {
			files = append(files, file)
		}
	}
	slices.Sort(files)
	return files
}

func (s textSource) Read(file string) []byte { return content(s, file) }

func TestTheStatementsOfATestsCodeNameWhatItUses(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	m, _ := dbFixture()
	tree := textSource{
		"libs/team/store/gen/tasks.sql.go": "package gen\n\nconst getTask = `-- name: GetTask :one\nSELECT t.id FROM tasks AS t LEFT JOIN task_notes ON task_notes.task = t.id WHERE t.id = $1`\n\n" +
			"const unused = `SELECT 1 FROM holds`\n\nfunc (q *Queries) GetTask() { q.db.QueryRow(getTask) }\n\nfunc (q *Queries) Unused() { q.db.QueryRow(unused) }\n",
		"libs/team/store/store.go": "package store\n\nimport \"example.com/repo/libs/team/names\"\n\n" +
			"func Count(db DB) { db.Exec(\"SELECT count(*) FROM \" + names.Table) }\n\n" +
			"func Say() string { return \"the audit is a word of a sentence here\" }\n\n" +
			"func Next(db DB) { db.Exec(`SELECT nextval('task_numbers'), holds_guard()`) }\n\n" +
			"func Walk(db DB) { db.Query(`SELECT relname FROM pg_catalog.pg_class WHERE relkind = 'r'`) }\n\n" +
			"func Guard(db DB) { db.Exec(`SELECT watched_guard()`) }\n",
		"libs/team/store/entity.go": "package store\n\nconst table = \"holds\"\n\nvar added = add(entity{table: table})\n\nfunc (e entity) Clear(db DB) { db.Exec(\"DELETE FROM \" + e.table) }\n",
		"libs/pkg/dbtest/reset.go":  "package dbtest\n\nfunc judge(db DB) { db.Query(`SELECT relname FROM pg_class`) }\n",
		"e2e/db/testdata/walk.sql":  "SELECT table_name FROM information_schema.tables;\n",
		"libs/team/names/names.go":  "package names\n\nconst Table = \"lonely\"\n",
		"e2e/db/db_test.go": "package db\n\nfunc TestView(t *testing.T) { empty(t) }\n\n" +
			"func empty(t *testing.T) { exec(t, \"TRUNCATE actors CASCADE\") }\n\n" +
			"func TestTasks(t *testing.T) {}\n\nfunc other() { exec(nil, \"DELETE FROM watched\") }\n",
	}
	funcs := map[string][]string{
		"TestTasks":    {"libs/team/store/gen/tasks.sql.go#Queries.GetTask"},
		"TestHolds":    {"libs/team/store/store.go#Count", "libs/team/store/store.go#Say"},
		"TestSequence": {"libs/team/store/store.go#Next"},
		"TestNotes":    {"libs/team/store/store.go#Walk"},
		"TestActors":   {"libs/team/store/store.go#Guard"},
		"TestCheap":    {"libs/pkg/dbtest/reset.go#judge"},
		"TestSetup":    {"libs/team/store/entity.go#entity.Clear"},
	}
	for at := range m.Tests {
		if m.Tests[at].Name == "TestLonely" {
			m.Tests[at].Read = []string{"e2e/db/testdata/walk.sql"}
		}
	}
	var recorded []testimpact.Recorded
	for _, test := range m.Tests {
		test.Executed = nil
		recorded = append(recorded, testimpact.Recorded{Test: test, Funcs: funcs[test.Name]})
	}
	built := testimpact.Build(m.Commit, m.Module, nil, recorded, m.Packages)
	built.Catalog = m.Catalog
	testimpact.NameUse(cfg, built, tree)
	want := map[string][2][]string{
		// The query it executed, not the other query of the file; the
		// joined table counts though no row of it may ever be scanned.
		"TestTasks": {{"table public.task_notes", "table public.tasks"}, nil},
		// A table's name from a constant of another package; a sentence
		// that is no statement names nothing.
		"TestHolds": {{"table public.lonely"}, nil},
		// A sequence handed over as text, and a function that is called.
		"TestSequence": {{"function public.holds_guard", "sequence public.task_numbers"}, nil},
		// Its own test function and the helper it calls, not a helper it
		// does not call.
		"TestView":  {{"table public.actors"}, {"table public.actors"}},
		"TestAudit": {nil, nil},
		// A constant by the name of the field that an initialiser put it into,
		// which no record says the test ran.
		"TestSetup": {{"table public.holds"}, nil},
	}
	catalogs := map[string]string{
		"TestNotes":  "a statement of its code reads the catalog (pg_class)",
		"TestActors": "a statement of its code calls the function public.watched_guard, which builds its statements (EXECUTE)",
		"TestLonely": "a statement of its code reads the catalog (information_schema)",
		"TestTasks":  "",
		// The kit's own reading of the catalog is every test's setup.
		"TestCheap": "",
	}
	for _, test := range built.Tests {
		w, ok := want[test.Name]
		if !ok {
			continue
		}
		if !slices.Equal(test.DB.Named, w[0]) || !slices.Equal(test.DB.Truncates, w[1]) {
			t.Errorf("%s names %q and truncates %q, want %q and %q", test.Name, test.DB.Named, test.DB.Truncates, w[0], w[1])
		}
	}
	if got, want := built.Catalog.SetupReads, []string{"libs/pkg/dbtest/reset.go#judge"}; !slices.Equal(got, want) {
		t.Errorf("the setup functions that read the catalogs = %q, want %q", got, want)
	}
	for _, test := range built.Tests {
		if want, ok := catalogs[test.Name]; ok && test.DB.Catalog != want {
			t.Errorf("%s reads the catalog: %q, want %q", test.Name, test.DB.Catalog, want)
		}
	}
}

func TestAMergedMapKeepsTheCatalogAndEachTestsUse(t *testing.T) {
	t.Parallel()
	m, _ := dbFixture()
	other := testimpact.Build(m.Commit, m.Module, nil, []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/other", Name: "TestOther", Passed: true}}}, nil)
	merged, err := testimpact.Merge([]*testimpact.Map{other, m})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if merged.Catalog == nil || len(merged.Catalog.Tables) != 7 {
		t.Fatalf("the merged map's catalog = %+v, want the one of the shard that holds one", merged.Catalog)
	}
	for _, test := range merged.Tests {
		if test.Name == "TestTasks" && (test.DB == nil || !slices.Equal(test.DB.Scanned, []string{"public.tasks"})) {
			t.Errorf("the merged map's use of TestTasks = %+v, want its scan of public.tasks", test.DB)
		}
	}
}

func TestTheMapOfALandingCarriesEachTestsUseAndTakesTheNewCatalog(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	previous, tests := dbFixture()
	// The landing made a table, and the tests it reached were recorded
	// again on it: TestTasks, which now uses the table.
	newer := *previous.Catalog
	newer.Tables = append(slices.Clone(newer.Tables), "public.task_marks")
	newer.SetupReads = []string{"libs/pkg/dbtest/reset.go#judge"}
	fresh := testimpact.Build("c1", "e2e", nil, []testimpact.Recorded{{Test: testimpact.Test{
		Package: "e2e/db", Name: "TestTasks", Passed: true, Millis: 900,
		DB: &testimpact.DBUse{Seeded: true, Scanned: []string{"public.task_marks", "public.tasks"}},
	}}}, nil)
	fresh.Catalog = &newer
	m, err := testimpact.Carry(cfg, previous, fresh, false, tests, func(string) bool { return false }, nil)
	if err != nil {
		t.Fatalf("carry: %v", err)
	}
	if m.Catalog == nil || !slices.Contains(m.Catalog.Tables, "public.task_marks") {
		t.Fatalf("the carried map's catalog = %+v, want the recording's, which holds the new table", m.Catalog)
	}
	if got, want := m.Catalog.SetupReads, []string{"e2e/helpers/slots.go#rekeySlot", "libs/pkg/dbtest/reset.go#judge"}; !slices.Equal(got, want) {
		t.Errorf("the carried map's setup functions = %q, want those of both maps, %q", got, want)
	}
	uses := map[string][]string{}
	for _, test := range m.Tests {
		if test.DB != nil {
			uses[test.Name] = test.DB.Scanned
		}
	}
	if got, want := uses["TestTasks"], []string{"public.task_marks", "public.tasks"}; !slices.Equal(got, want) {
		t.Errorf("the recorded test's use = %q, want as recorded, %q", got, want)
	}
	for _, test := range m.Tests {
		// What the test before was seen to do stays: a table it reaches
		// only sometimes is one a change to which reaches it.
		if test.Name == "TestTasks" && !slices.Equal(test.DB.Inserted, []string{"public.tasks"}) {
			t.Errorf("the recorded test's inserts = %q, want the one the map before holds, public.tasks, kept", test.DB.Inserted)
		}
	}
	if got, want := uses["TestAudit"], []string{"public.audit"}; !slices.Equal(got, want) {
		t.Errorf("the use of a test the landing did not reach = %q, want it carried, %q", got, want)
	}
	// A map before that was recorded without the kit's use counts the
	// kit's reading of the migrations as each test's own; that is not
	// carried into a map that tells them apart.
	old, _ := dbFixture()
	old.Catalog = nil
	for at := range old.Tests {
		if old.Tests[at].Name == "TestTasks" {
			old.Tests[at].Read = []string{"db/migrations/team/1.sql", "db/roles.sql", "e2e/db/testdata/case.json"}
		}
	}
	first, err := testimpact.Carry(cfg, old, fresh, false, tests, func(string) bool { return false }, nil)
	if err != nil {
		t.Fatalf("carry: %v", err)
	}
	for _, test := range first.Tests {
		if test.Name == "TestTasks" && !slices.Equal(test.Read, []string{"e2e/db/testdata/case.json"}) {
			t.Errorf("the recorded test's files opened = %q, want only what is not the kit's reading, e2e/db/testdata/case.json", test.Read)
		}
	}
	// A recording that held no database keeps the catalog there was.
	bare := testimpact.Build("c2", "e2e", nil, []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/db", Name: "TestNoDatabase", Passed: true}}}, nil)
	kept, err := testimpact.Carry(cfg, previous, bare, false, tests, func(string) bool { return false }, nil)
	if err != nil || kept.Catalog == nil || len(kept.Catalog.Tables) != 7 {
		t.Errorf("the map carried over a recording without a catalog has the catalog %+v (%v), want the one before", kept.Catalog, err)
	}
}

// A test whose code reads the system catalogs runs for every migration. The
// mark of the map before stands while something still gives it: a recording
// reads the test's own code again, and cannot know what the test ran only
// before. So a mark goes that an earlier version of the reader found in code
// the test cannot reach, or that the code no longer gives, and no other.
func TestAMarkOfTheCatalogsStandsWhileSomethingGivesIt(t *testing.T) {
	t.Parallel()
	const (
		byName = "a statement of its code reads the catalog (to_regclass)"
		class  = "a statement of its code reads the catalog (pg_class)"
		sent   = "a statement it sent reads the catalog (pg_index)"
		walk   = "libs/team/store/store.go#Walk"
		plain  = "libs/team/store/store.go#Plain"
		moved  = "libs/team/store/moved.go#Moved"
		judge  = "libs/pkg/dbtest/reset.go#judge"
		absent = "libs/team/absent/absent.go#Read"
		steps  = "e2e/db/testdata/steps.sql"
	)
	cfg := exampleConfig(t)
	tree := textSource{
		"libs/team/store/store.go":  "package store\n\nfunc Walk(db DB) { db.Query(`SELECT relname FROM pg_class`) }\n\nfunc Plain(db DB) { db.Query(`SELECT id FROM tasks`) }\n",
		"libs/team/names/names.go":  "package names\n\nfunc Plain() {}\n",
		"libs/pkg/dbtest/reset.go":  "package dbtest\n\nfunc judge(db DB) { db.Query(`SELECT relname FROM pg_class`) }\n",
		"e2e/db/testdata/steps.sql": "SELECT id FROM tasks;\n",
		"e2e/db/db_test.go":         "package db\n\nfunc TestQuiet(t *testing.T) {}\n\nfunc TestPolicies(t *testing.T) { exec(`SELECT polname FROM pg_policy`) }\n",
	}
	// record is what a recording holds of a test: the mark of a map before,
	// the statements sent and the functions executed.
	record := func(name, mark string, statements []string, funcs ...string) testimpact.Recorded {
		use := testimpact.FoldUse([]testimpact.UseLine{{Database: "test_1", Statements: statements}})
		use.Catalog = mark
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/db", Name: name, Passed: true, DB: use}, Funcs: funcs}
	}
	reading := func(rec testimpact.Recorded, files ...string) testimpact.Recorded {
		rec.Read = files
		return rec
	}
	for _, c := range []struct {
		name     string
		was, now testimpact.Recorded
		// gone are the functions of the map before that the tree has not.
		gone []string
		// change changes the two maps before they are joined; nil for nothing.
		change func(previous, fresh *testimpact.Map)
		want   string
	}{
		{name: "nothing gives it now", was: record("TestQuiet", byName, nil, plain), now: record("TestQuiet", "", nil, plain), want: ""},
		{name: "the test's own code gives another", was: record("TestPolicies", byName, nil), now: record("TestPolicies", "", nil), want: "a statement of its code reads the catalog (pg_policy)"},
		{name: "a function that it executed then and not now gives one", was: record("TestQuiet", byName, nil, plain, walk), now: record("TestQuiet", "", nil, plain), want: class},
		{name: "a function that every test's setup runs gives none", was: record("TestQuiet", byName, nil, judge), now: record("TestQuiet", "", nil), want: ""},
		{name: "a function went that it executed then, of a package with one that reads them", was: record("TestQuiet", byName, nil, moved), now: record("TestQuiet", "", nil), gone: []string{moved}, want: class},
		{name: "a function went that it executed then, of a package with none", was: record("TestQuiet", byName, nil, "libs/team/names/old.go#Old"), now: record("TestQuiet", "", nil), gone: []string{"libs/team/names/old.go#Old"}, want: ""},
		{name: "a function went that it executed then, of a package of no binary of the recording", was: record("TestQuiet", byName, nil, "apps/server/old.go#Old"), now: record("TestQuiet", "", nil), gone: []string{"apps/server/old.go#Old"}, want: byName},
		{
			name: "a function went at a landing before", was: record("TestQuiet", byName, nil), now: record("TestQuiet", "", nil),
			change: func(previous, _ *testimpact.Map) { previous.Tests[0].Lost = []string{"libs/team/store"} }, want: class,
		},
		{name: "a function that it executed then is of no binary of the recording", was: record("TestQuiet", byName, nil, plain, "apps/server/server.go#Serve"), now: record("TestQuiet", "", nil, plain), want: byName},
		{name: "the same, and it is one of a message", was: record("TestQuiet", byName, nil, plain, "libs/gen/tasks.pb.go#Task.Reset"), now: record("TestQuiet", "", nil, plain), want: ""},
		{name: "a function that it executed then, whose file the recording could not read", was: record("TestQuiet", byName, nil, plain, absent), now: record("TestQuiet", "", nil, plain), want: byName},
		{name: "a function went that it executed then, of a package with one whose file the recording could not read", was: record("TestQuiet", byName, nil, "libs/team/absent/old.go#Old"), now: record("TestQuiet", "", nil), gone: []string{"libs/team/absent/old.go#Old"}, want: byName},
		{name: "another test executed such a function then", was: record("TestQuiet", byName, nil, plain), now: record("TestQuiet", "", nil), change: func(previous, _ *testimpact.Map) {
			previous.Funcs = append(previous.Funcs, "apps/server/server.go#Serve")
		}, want: ""},
		{name: "it opened an SQL file then and not now", was: reading(record("TestQuiet", byName, nil), steps), now: record("TestQuiet", "", nil), want: byName},
		{name: "it opened the same SQL file now", was: reading(record("TestQuiet", byName, nil), steps), now: reading(record("TestQuiet", "", nil), steps), want: ""},
		{name: "it opened another file then", was: reading(record("TestQuiet", byName, nil), "e2e/db/testdata/case.json"), now: record("TestQuiet", "", nil), want: ""},
		{name: "a statement that it sent then gave it", was: record("TestQuiet", sent, nil), now: record("TestQuiet", "", nil), want: sent},
		{name: "a statement that it sent then gave it, and its code gives one now", was: record("TestPolicies", sent, nil), now: record("TestPolicies", "", nil), want: sent},
		{name: "statements that it sent then and now give one each", was: record("TestQuiet", "a statement it sent reads the catalog (pg_class)", nil), now: record("TestQuiet", "", []string{"SELECT indrelid FROM pg_index"}), want: sent},
		{name: "a statement that it sent now gives one", was: record("TestQuiet", byName, nil), now: record("TestQuiet", "", []string{"SELECT indrelid FROM pg_index"}), want: sent},
		{
			name: "an earlier version recorded it again, which does not say what the code reads", was: record("TestQuiet", byName, nil), now: record("TestQuiet", "", nil),
			change: func(_, fresh *testimpact.Map) { fresh.Catalog.CodeReads = nil }, want: byName,
		},
		{
			name: "the recording lacks a pass that the map before holds", was: record("TestQuiet", byName, nil), now: record("TestQuiet", "", nil),
			change: func(previous, _ *testimpact.Map) { previous.Variants = []string{"proxy"} }, want: byName,
		},
		{
			name: "the recording holds the pass of the map before", was: record("TestQuiet", byName, nil), now: record("TestQuiet", "", nil),
			change: func(previous, fresh *testimpact.Map) {
				previous.Variants, fresh.Variants = []string{"proxy"}, []string{"proxy"}
			}, want: "",
		},
		{
			name: "the recording lacks a pass that the config no longer declares", was: record("TestQuiet", byName, nil), now: record("TestQuiet", "", nil),
			change: func(previous, _ *testimpact.Map) { previous.Variants = []string{"retired"} }, want: "",
		},
		{name: "the test was not recorded again", was: record("TestQuiet", byName, nil), now: record("TestPolicies", "", nil), want: byName},
	} {
		// Of the unnamed database, and of one of a kind.
		for _, kind := range []string{"", "accounts"} {
			t.Run(strings.TrimSpace(c.name+" "+kind), func(t *testing.T) {
				t.Parallel()
				build := func(commit string, rec testimpact.Recorded) *testimpact.Map {
					fixture, _ := dbFixture()
					catalog := *fixture.Catalog
					catalog.SetupReads = nil
					use := *rec.DB
					rec.DB = &use
					if kind != "" {
						rec.DB, rec.DBs = nil, map[string]*testimpact.DBUse{kind: &use}
					}
					m := testimpact.Build(commit, "e2e", []string{walk, plain, judge, absent, "libs/team/names/names.go#Plain"}, []testimpact.Recorded{rec}, nil)
					if kind == "" {
						m.Catalog = &catalog
					} else {
						m.Catalogs = map[string]*testimpact.Catalog{kind: &catalog}
					}
					return m
				}
				mark := func(m *testimpact.Map) string {
					test := testNamed(t, m, c.was.Name)
					if kind == "" {
						return test.DB.Catalog
					}
					return test.DBs[kind].Catalog
				}
				previous, fresh := build("c0", c.was), build("c1", c.now)
				for _, catalog := range []*testimpact.Catalog{previous.Catalog, previous.Catalogs[kind]} {
					if catalog != nil {
						// A map made without one before it says it still.
						catalog.CodeReads = map[string]string{plain: class}
					}
				}
				testimpact.NameUse(cfg, fresh, tree)
				if c.change != nil {
					if kind != "" {
						// The change is of the kind's catalog.
						fresh.Catalog = fresh.Catalogs[kind]
					}
					c.change(previous, fresh)
					if kind != "" {
						fresh.Catalog = nil
					}
				}
				head := map[string][]string{"e2e/db": {"TestQuiet", "TestPolicies"}}
				m, err := testimpact.Carry(cfg, previous, fresh, false, head, func(key string) bool { return slices.Contains(c.gone, key) }, nil)
				if err != nil {
					t.Fatalf("carry: %v", err)
				}
				if got := mark(m); got != c.want {
					t.Errorf("the mark is %q, want %q", got, c.want)
				}
				for _, catalog := range []*testimpact.Catalog{m.Catalog, m.Catalogs[kind]} {
					if catalog != nil && catalog.CodeReads != nil {
						t.Errorf("the joined map says what the code reads, %v, want nothing", catalog.CodeReads)
					}
				}
			})
		}
	}
}

// What gives the mark of a test with two passes: a statement that it was seen
// to send, in whichever pass, before the text of its code.
func TestAMarkOfTheCatalogsIsThatOfEitherPass(t *testing.T) {
	t.Parallel()
	const code, sent = "a statement of its code reads the catalog (pg_class)", "a statement it sent reads the catalog (pg_index)"
	marked := func(variant, mark string) *testimpact.Map {
		return passShard(variant, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/host", Name: "TestQuery", Passed: true, DB: &testimpact.DBUse{Catalog: mark}}}, nil, nil)
	}
	for _, marks := range [][3]string{{code, sent, sent}, {sent, code, sent}, {code, "", code}, {"", code, code}, {"", "", ""}} {
		merged, err := testimpact.Merge([]*testimpact.Map{marked("", marks[0]), marked("proxy", marks[1])})
		if err != nil || merged.Tests[0].DB.Catalog != marks[2] {
			t.Errorf("Merge of two passes with the marks %q and %q: %+v, %v; want the mark %q", marks[0], marks[1], merged, err, marks[2])
		}
	}
}

// What the code of a recording reads is in its shards alone, for the map
// that is made of them: all of it, or nothing where a shard does not say. A
// function is not read whose shards all lack the catalog to read it against.
func TestTheShardsOfARecordingSayWhichFunctionsReadTheCatalogs(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const walk, policies, judge = "libs/team/store/store.go#Walk", "libs/team/store/store.go#Policies", "libs/pkg/dbtest/reset.go#judge"
	const other = "libs/team/other/other.go#Walk"
	tree := textSource{
		"libs/team/store/store.go": "package store\n\nfunc Walk(db DB) { db.Query(`SELECT relname FROM pg_class`) }\n\nfunc Policies(db DB) { db.Query(`SELECT polname FROM pg_policy`) }\n\nfunc Plain(db DB) { db.Query(`SELECT id FROM tasks`) }\n",
		"libs/pkg/dbtest/reset.go": "package dbtest\n\nfunc judge(db DB) { db.Query(`SELECT relname FROM pg_class`) }\n",
	}
	shard := func(name string, funcs ...string) *testimpact.Map {
		m := testimpact.Build("c0", "e2e", funcs, []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/db", Name: name, Passed: true, DB: &testimpact.DBUse{}}}}, nil)
		fixture, _ := dbFixture()
		m.Catalog = fixture.Catalog
		testimpact.NameUse(cfg, m, tree)
		read, err := testimpact.ReadBytes(zipped(t, unzipped(t, m)))
		if err != nil {
			t.Fatalf("read the shard: %v", err)
		}
		return read
	}
	class, policy := "a statement of its code reads the catalog (pg_class)", "a statement of its code reads the catalog (pg_policy)"
	quiet := shard("TestQuiet", "libs/team/store/store.go#Plain")
	if quiet.Catalog.CodeReads == nil || len(quiet.Catalog.CodeReads) != 0 {
		t.Errorf("a shard none of whose functions reads the catalogs says %v, want that there is none", quiet.Catalog.CodeReads)
	}
	bare := testimpact.Build("c0", "e2e", []string{walk, other}, []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/db", Name: "TestNoDatabase", Passed: true}}}, nil)
	merged, err := testimpact.Merge([]*testimpact.Map{shard("TestWalks", walk, judge), quiet, bare, shard("TestPolicies", policies, walk)})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if want := map[string]string{walk: class, policies: policy, other: ""}; !maps.Equal(merged.Catalog.CodeReads, want) {
		t.Errorf("the merged map says that these read the catalogs: %v, want %v", merged.Catalog.CodeReads, want)
	}
	if want := []string{judge}; !slices.Equal(merged.Catalog.SetupReads, want) {
		t.Errorf("the merged map's setup functions = %q, want %q", merged.Catalog.SetupReads, want)
	}
	earlier := shard("TestEarlier", policies)
	earlier.Catalog.CodeReads = nil
	if merged, err = testimpact.Merge([]*testimpact.Map{shard("TestWalks", walk), earlier, quiet}); err != nil {
		t.Fatalf("merge: %v", err)
	}
	if merged.Catalog.CodeReads != nil {
		t.Errorf("beside a shard of an earlier version the merged map says %v, want nothing", merged.Catalog.CodeReads)
	}
	// Each database has a catalog of its own, which another shard may lack.
	kind := shard("TestAccounts", policies)
	kind.Catalog, kind.Catalogs = nil, map[string]*testimpact.Catalog{"accounts": kind.Catalog}
	if merged, err = testimpact.Merge([]*testimpact.Map{kind, shard("TestWalks", walk)}); err != nil {
		t.Fatalf("merge: %v", err)
	}
	if got, want := merged.Catalogs["accounts"].CodeReads, map[string]string{policies: policy, walk: ""}; !maps.Equal(got, want) {
		t.Errorf("of the kind the merged map says that these read the catalogs: %v, want %v", got, want)
	}
	if got, want := merged.Catalog.CodeReads, map[string]string{walk: class, policies: ""}; !maps.Equal(got, want) {
		t.Errorf("of the other database the merged map says that these read the catalogs: %v, want %v", got, want)
	}
	// The map made of a recording and the map before says nothing of it, also
	// where one of the two holds no database.
	for name, maps := range map[string][2]*testimpact.Map{"the map before": {bare, quiet}, "the recording": {quiet, bare}} {
		m, err := testimpact.Carry(cfg, maps[0], maps[1], false, map[string][]string{"e2e/db": {"TestQuiet", "TestNoDatabase"}}, func(string) bool { return false }, nil)
		if err != nil {
			t.Fatalf("carry: %v", err)
		}
		if m.Catalog == nil || m.Catalog.CodeReads != nil {
			t.Errorf("where %s holds no database the map's catalog is %+v, want one that says nothing of the code", name, m.Catalog)
		}
	}
}

func TestTwoRecordingsAreComparedByWhatEachTestUsed(t *testing.T) {
	t.Parallel()
	a, _ := dbFixture()
	b, _ := dbFixture()
	for at := range b.Tests {
		switch b.Tests[at].Name {
		case "TestTasks":
			b.Tests[at].DB.Scanned = []string{"public.events", "public.tasks"}
		case "TestNotes":
			b.Tests[at].DB.Changed = nil
		case "TestCheap":
			b.Tests[at].DB.Catalog = "a statement of its code reads the catalog (pg_class)"
		}
	}
	lines, compared := testimpact.DiffUse(a, b)
	want := []string{
		"e2e/db TestCheap: walks the catalog in one recording only (a statement of its code reads the catalog (pg_class))",
		"e2e/db TestNotes: rows updated or deleted only in the first: public.task_notes; only in the second: ",
		"e2e/db TestTasks: used only in the first: ; only in the second: public.events",
	}
	if compared != 14 || !slices.Equal(lines, want) {
		t.Errorf("compared %d tests and found %q, want 14 and %q", compared, lines, want)
	}
}

// A map behind the trunk: the migrations and fixtures that landed after its
// commit are read with the change's, and a test they reached holds a record
// older than its database, so any migration or fixture of the change
// reaches it.
func TestAMigrationReachesTheTestsWhoseRecordIsOlderThanTheirDatabase(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	cases := []struct {
		name   string
		since  map[string]string
		change map[string]string
		want   func(all []string) []string
	}{
		{
			name:   "a table made after the map's commit is known to the change, and what the files since reached runs",
			since:  map[string]string{"db/migrations/team/2.sql": "CREATE TABLE task_marks (id int PRIMARY KEY);\nALTER TABLE holds ADD COLUMN mark int;\n"},
			change: map[string]string{"db/migrations/team/3.sql": "ALTER TABLE task_marks ADD COLUMN note text;\n"},
			want:   func([]string) []string { return with(migrationAlways, "TestHolds") },
		},
		{
			// TestHolds too: the trigger of holds writes audit.
			name:   "a fixture since the map's commit makes its readers stale for a migration elsewhere",
			since:  map[string]string{"db/fixtures/team/2.sql": "INSERT INTO audit VALUES (1);\n"},
			change: map[string]string{"db/migrations/team/3.sql": "ALTER TABLE lonely ADD COLUMN note text;\n"},
			want: func([]string) []string {
				return with(with(migrationAlways, fixtureAlways...), "TestAudit", "TestHolds", "TestLonely")
			},
		},
		{
			name:   "a migration since the map's commit that no map can follow makes every record stale",
			since:  map[string]string{"db/migrations/team/2.sql": "CREATE EXTENSION pgcrypto;\n"},
			change: map[string]string{"db/migrations/team/3.sql": "ALTER TABLE lonely ADD COLUMN note text;\n"},
			want:   func(all []string) []string { return with(all) },
		},
		{
			name:   "nothing since the map's commit: the change alone",
			change: map[string]string{"db/migrations/team/3.sql": "ALTER TABLE lonely ADD COLUMN note text;\n"},
			want:   func([]string) []string { return with(migrationAlways, "TestLonely") },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests := dbFixture()
			updated := map[string]string{}
			added := func(files map[string]string) []testimpact.Change {
				var list []testimpact.Change
				for file, body := range files {
					updated[file] = body
					list = append(list, testimpact.Change{Path: file, Status: 'A'})
				}
				return list
			}
			plan := selectPlan(t, testimpact.Input{
				Map: m, Tests: tests, Since: added(c.since), Changes: added(c.change), Source: listed{source{updated: updated}},
				Config: withArguments(cfg, map[string]string{"enable_row_policy": policyDigest()}),
			})
			if plan.Mode != testimpact.ModePicked {
				t.Fatalf("mode = %q (%v), want %q", plan.Mode, plan.Full, testimpact.ModePicked)
			}
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Name)
			}
			if want := c.want(tests["e2e/db"]); !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q", got, want)
			}
		})
	}
}

// Seed is a use of every test that seeds its database: a migration that
// reaches what the fixtures wrote before the change runs each of them, not
// one that stands for them. What is new with the change keeps the one.
func TestAMigrationOfWhatTheFixturesWriteReachesEveryTestThatSeeds(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const migration = "db/migrations/team/2.sql"
	seeded := with(migrationAlways, everySeeded...)
	base := map[string]string{
		"db/fixtures/host/1.sql": "INSERT INTO holds (actor_id, state) VALUES (1, 'open');\n",
		"db/fixtures/team/1.sql": "INSERT INTO task_notes VALUES (1, 1);\n",
	}
	cases := []struct {
		name       string
		fixtures   map[string]string // of the tree, beside the change; nil for base
		change     map[string]string // added with the change
		unlisted   bool              // the source lists no fixtures
		want       []string
		wantReason string // of TestCheap, a part
	}{
		{
			name:       "a renamed column of a table a fixture writes",
			change:     map[string]string{migration: "ALTER TABLE holds RENAME COLUMN state TO state_gone;\n"},
			want:       seeded,
			wantReason: "seeds its database, and Seed uses the table public.holds (db/fixtures/host/1.sql writes it), which db/migrations/team/2.sql changes (ALTER TABLE)",
		},
		{
			name:       "a dropped table a fixture writes",
			change:     map[string]string{migration: "DROP TABLE holds;\n"},
			want:       seeded,
			wantReason: "Seed uses the table public.holds (db/fixtures/host/1.sql writes it), which db/migrations/team/2.sql changes (DROP TABLE)",
		},
		{
			name:       "a column added to a table a fixture writes",
			change:     map[string]string{migration: "ALTER TABLE holds ADD COLUMN mark int NOT NULL;\n"},
			want:       seeded,
			wantReason: "Seed uses the table public.holds",
		},
		{
			name:       "an index on a table a fixture writes",
			change:     map[string]string{migration: "CREATE UNIQUE INDEX holds_one ON holds (state);\n"},
			want:       seeded,
			wantReason: "Seed uses the table public.holds",
		},
		{
			name:       "a table that the trigger of a fixture's table writes",
			change:     map[string]string{migration: "ALTER TABLE audit ADD COLUMN mark int NOT NULL;\n"},
			want:       seeded,
			wantReason: "Seed uses the table public.audit (db/fixtures/host/1.sql writes the table public.holds, which runs the function public.holds_guard that names it)",
		},
		{
			name:       "the function of a trigger of a fixture's table",
			change:     map[string]string{migration: "CREATE OR REPLACE FUNCTION holds_guard() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no'; END $$;\n"},
			want:       seeded,
			wantReason: "Seed uses the table public.holds (db/fixtures/host/1.sql writes it), which depends on the function public.holds_guard",
		},
		{
			name:       "the type of a column of a fixture's table",
			change:     map[string]string{migration: "ALTER TYPE hold_state RENAME VALUE 'open' TO 'opened';\n"},
			want:       seeded,
			wantReason: "Seed uses the table public.holds (db/fixtures/host/1.sql writes it), which depends on the type public.hold_state",
		},
		{
			name:       "the table a fixture's table refers to",
			change:     map[string]string{migration: "ALTER TABLE tasks DROP COLUMN note;\n"},
			want:       seeded,
			wantReason: "Seed uses the table public.tasks (db/fixtures/team/1.sql writes the table public.task_notes, whose foreign key leads to it)",
		},
		{
			name:       "rows removed from the table a fixture's table refers to",
			change:     map[string]string{migration: "DELETE FROM actors WHERE actor_id = 1;\n"},
			want:       seeded,
			wantReason: "Seed uses the table public.tasks (db/fixtures/team/1.sql writes the table public.task_notes, whose foreign key leads to it), which db/migrations/team/2.sql reaches through foreign keys (DELETE FROM actors)",
		},
		{
			name:       "a new foreign key of a table that was there to a table whose rows a fixture removes",
			fixtures:   map[string]string{"db/fixtures/team/1.sql": "DELETE FROM lonely;\n"},
			change:     map[string]string{migration: "ALTER TABLE audit ADD CONSTRAINT audit_lonely FOREIGN KEY (id) REFERENCES lonely (id);\n"},
			want:       seeded,
			wantReason: "Seed updates or removes rows of the table public.lonely (db/fixtures/team/1.sql), which a new foreign key of db/migrations/team/2.sql refers to",
		},
		{
			// The new table is empty when Seed runs; TestLonely by its own use.
			name:     "a new table's foreign key to a table whose rows a fixture removes keeps the one test that seeds",
			fixtures: map[string]string{"db/fixtures/team/1.sql": "DELETE FROM lonely;\n"},
			change:   map[string]string{migration: "CREATE TABLE marks (id int PRIMARY KEY REFERENCES lonely (id));\n"},
			want:     with(migrationAlways, "TestLonely"),
		},
		{
			name:   "a table no fixture writes keeps the one test that seeds",
			change: map[string]string{migration: "ALTER TABLE lonely ADD COLUMN note text;\n"},
			want:   with(migrationAlways, "TestLonely"),
		},
		{
			name:   "a new table keeps the one test that seeds",
			change: map[string]string{migration: "CREATE TABLE marks (id int PRIMARY KEY);\n"},
			want:   migrationAlways,
		},
		{
			name: "a new table with its new fixture keeps the one test that seeds",
			change: map[string]string{
				migration:                "CREATE TABLE marks (id int PRIMARY KEY);\n",
				"db/fixtures/team/2.sql": "INSERT INTO marks VALUES (1);\n",
			},
			want: with(migrationAlways, fixtureAlways...),
		},
		{
			name:       "a fixture that is not understood",
			fixtures:   map[string]string{"db/fixtures/team/1.sql": "DO $$ BEGIN PERFORM 1; END $$;\n"},
			change:     map[string]string{migration: "CREATE TABLE marks (id int PRIMARY KEY);\n"},
			want:       seeded,
			wantReason: "seeds its database, and what the fixtures write is not known (db/fixtures/team/1.sql: ",
		},
		{
			name:       "a fixture whose table's trigger builds its statements",
			fixtures:   map[string]string{"db/fixtures/team/1.sql": "INSERT INTO watched VALUES (1);\n"},
			change:     map[string]string{migration: "CREATE TABLE marks (id int PRIMARY KEY);\n"},
			want:       seeded,
			wantReason: "what the fixtures write is not known (db/fixtures/team/1.sql runs the function public.watched_guard",
		},
		{
			name:       "fixtures that are not listed",
			unlisted:   true,
			change:     map[string]string{migration: "CREATE TABLE marks (id int PRIMARY KEY);\n"},
			want:       seeded,
			wantReason: "what the fixtures write is not known (the fixtures of the tree under test are not listed)",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests := dbFixture()
			updated := map[string]string{}
			fixtures := c.fixtures
			if fixtures == nil {
				fixtures = base
			}
			for file, body := range fixtures {
				updated[file] = body
			}
			var changes []testimpact.Change
			for file, body := range c.change {
				updated[file] = body
				changes = append(changes, testimpact.Change{Path: file, Status: 'A'})
			}
			slices.SortFunc(changes, func(a, b testimpact.Change) int { return strings.Compare(a.Path, b.Path) })
			var src testimpact.Source = listed{source{updated: updated}}
			if c.unlisted {
				src = source{updated: updated}
			}
			plan := selectPlan(t, testimpact.Input{
				Map: m, Tests: tests, Changes: changes, Source: src,
				Config: withArguments(cfg, map[string]string{"enable_row_policy": policyDigest()}),
			})
			if plan.Mode != testimpact.ModePicked {
				t.Fatalf("mode = %q (%v), want %q", plan.Mode, plan.Full, testimpact.ModePicked)
			}
			var got, reasons []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Name)
				if pick.Name == "TestAudit" || pick.Name == "TestCheap" {
					reasons = append(reasons, pick.Name+": "+pick.Reason)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if c.wantReason != "" && !strings.Contains(strings.Join(reasons, "\n"), c.wantReason) {
				t.Errorf("the reasons of TestAudit and TestCheap are %q, want one that holds %q", reasons, c.wantReason)
			}
		})
	}
}

// A fixture the change itself changes is read as it was before: what Seed
// wrote then is what the migration beside it can break.
func TestAChangedFixtureIsReadAsItWasForWhatSeedWrote(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	m, tests := dbFixture()
	plan := selectPlan(t, testimpact.Input{Config: cfg,
		Map: m, Tests: tests,
		Changes: []testimpact.Change{{Path: "db/fixtures/team/1.sql", Status: 'M'}, {Path: "db/migrations/team/2.sql", Status: 'A'}},
		Source: listed{source{
			old:     map[string]string{"db/fixtures/team/1.sql": "INSERT INTO lonely VALUES (1);\n"},
			updated: map[string]string{"db/fixtures/team/1.sql": "INSERT INTO lonely (id, note) VALUES (1, 'x');\n", "db/migrations/team/2.sql": "ALTER TABLE lonely ADD COLUMN note text;\n"},
		}},
	})
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Name)
	}
	if want := with(migrationAlways, everySeeded...); !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q: the fixture wrote the table before the change", got, want)
	}
}

// Rows the change brings refer to rows that were there: a test that wrote
// rows of the table they refer to may remove or re-key one, and now meets
// the foreign key. A new table that nothing fills is empty in every test.
func TestRowsTheChangeBringsReachWhoWroteTheRowsTheyReferTo(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const migration, fixture = "db/migrations/team/2.sql", "db/fixtures/team/2.sql"
	const marks = "CREATE TABLE marks (id int PRIMARY KEY, task_id bigint REFERENCES tasks (id) ON DELETE RESTRICT);\n"
	cases := []struct {
		name       string
		change     map[string]string
		want       []string
		wantReason string // of TestTasks, a part; empty when it is not picked
	}{
		{
			// TestTasks inserted rows into tasks and changed none.
			name:   "a new table with a foreign key and no rows keeps the narrow pick",
			change: map[string]string{migration: marks},
			want:   migrationAlways,
		},
		{
			name:       "a new table with a foreign key and a fixture row reaches who wrote the table it refers to",
			change:     map[string]string{migration: marks, fixture: "INSERT INTO marks VALUES (1, 1);\n"},
			want:       with(with(migrationAlways, fixtureAlways...), "TestTasks"),
			wantReason: "wrote rows of the table public.tasks (inserted rows into it), to which the rows that db/fixtures/team/2.sql writes into the table public.marks (INSERT INTO) refer by a foreign key",
		},
		{
			name:       "a new table with a foreign key that the migration itself fills",
			change:     map[string]string{migration: marks + "INSERT INTO marks VALUES (1, 1);\n"},
			want:       with(migrationAlways, "TestTasks"),
			wantReason: "from rows that db/migrations/team/2.sql writes",
		},
		{
			// TestLonely by its own use of lonely.
			name:       "a new foreign key of a table that was there before",
			change:     map[string]string{migration: "ALTER TABLE lonely ADD COLUMN task_id bigint REFERENCES tasks (id);\n"},
			want:       with(migrationAlways, "TestLonely", "TestTasks"),
			wantReason: "to which a new foreign key of db/migrations/team/2.sql refers (ALTER TABLE lonely), from a table that was there before",
		},
		{
			// TestNotes by its own use of task_notes.
			name:       "a fixture's new rows in a table that was there, whose foreign key leads on",
			change:     map[string]string{fixture: "INSERT INTO task_notes VALUES (2, 1);\n"},
			want:       with(fixtureAlways, "TestNotes", "TestTasks"),
			wantReason: "wrote rows of the table public.tasks (inserted rows into it), to which the rows that db/fixtures/team/2.sql writes into the table public.task_notes (INSERT INTO) refer by a foreign key",
		},
		{
			name:   "rows a fixture removes refer to nothing",
			change: map[string]string{fixture: "DELETE FROM task_notes;\n"},
			want:   with(fixtureAlways, "TestNotes"),
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests := dbFixture()
			var changes []testimpact.Change
			for file := range c.change {
				changes = append(changes, testimpact.Change{Path: file, Status: 'A'})
			}
			slices.SortFunc(changes, func(a, b testimpact.Change) int { return strings.Compare(a.Path, b.Path) })
			plan := selectPlan(t, testimpact.Input{
				Map: m, Tests: tests, Changes: changes, Source: listed{source{updated: c.change}},
				Config: withArguments(cfg, map[string]string{"enable_row_policy": policyDigest()}),
			})
			if plan.Mode != testimpact.ModePicked {
				t.Fatalf("mode = %q (%v), want %q", plan.Mode, plan.Full, testimpact.ModePicked)
			}
			var got []string
			reason := ""
			for _, pick := range plan.Picks {
				got = append(got, pick.Name)
				if pick.Name == "TestTasks" {
					reason = pick.Reason
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if !strings.Contains(reason, c.wantReason) {
				t.Errorf("TestTasks runs because %q, want a reason that holds %q", reason, c.wantReason)
			}
		})
	}
}
