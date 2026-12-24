// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// archiveCatalog is a small catalog of things a test may drop or alter.
//
//	archive_id_seq     owned by a column of archive
//	archive_2024       a partition of archive
//	archive_view       a view on archive
func archiveCatalog() *testimpact.Catalog {
	return &testimpact.Catalog{
		Tables:    []string{"public.archive", "public.archive_2024", "public.tasks", "public.visits"},
		Views:     []string{"public.archive_view"},
		Sequences: []string{"public.archive_id_seq", "public.numbers"},
		Types:     []string{"public.archive_state"},
		Functions: map[string][]string{
			"public.archive_guard": {"BEGIN RETURN NEW; END"},
			"public.next_number":   {"SELECT 1"},
		},
		Indexes: map[string]string{"public.archive_pkey": "public.archive"},
		Depends: [][2]string{
			{"view public.archive_view", "table public.archive"},
			{"table public.archive", "sequence public.archive_id_seq"},
			{"sequence public.archive_id_seq", "table public.archive"},
			{"table public.archive_2024", "table public.archive"},
		},
	}
}

// archiveMap is the map of the tests of e2e/drops, each of which runs the
// one statement given, in its code. TestCheap, the cheapest, runs for every
// migration.
func archiveMap(t *testing.T, statements map[string]string) (*testimpact.Map, map[string][]string) {
	t.Helper()
	code := "package drops\n\nfunc TestCheap(t *testing.T) {}\n"
	recorded := []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/drops", Name: "TestCheap", Passed: true, Millis: 5, DB: &testimpact.DBUse{}}}}
	names := []string{"TestCheap"}
	for name, statement := range statements {
		code += "\nfunc " + name + "(t *testing.T) { exec(t, `" + statement + "`) }\n"
		recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/drops", Name: name, Passed: true, Millis: 1000, DB: &testimpact.DBUse{}}})
		names = append(names, name)
	}
	slices.Sort(names)
	m := testimpact.Build("c0", "e2e", nil, recorded, nil)
	m.Catalog = archiveCatalog()
	testimpact.NameUse(exampleConfig(t), m, textSource{"e2e/drops/drops_test.go": code})
	return m, map[string][]string{"e2e/drops": names}
}

const archiveMigration = "db/migrations/team/2.sql"

// archivePlan is the plan for a new migration of the text given, and the
// reason of each test it picks.
func archivePlan(t *testing.T, m *testimpact.Map, tests map[string][]string, sql string) (testimpact.Plan, map[string]string) {
	t.Helper()
	plan := selectPlan(t, testimpact.Input{
		Map: m, Tests: tests, Config: exampleConfig(t),
		Changes: []testimpact.Change{{Path: archiveMigration, Status: 'A'}},
		Source:  listed{source{updated: map[string]string{archiveMigration: sql}}},
	})
	if plan.Mode != testimpact.ModePicked {
		t.Fatalf("mode = %q (%q), want %q", plan.Mode, plan.Full, testimpact.ModePicked)
	}
	reasons := map[string]string{}
	for _, pick := range plan.Picks {
		reasons[pick.Name] = pick.Reason
	}
	return plan, reasons
}

// PostgreSQL refuses to drop what another object depends on, and to alter
// some of it. So a migration that makes something refer to an object runs the
// tests whose code drops or alters it, though it leaves the object as it is;
// a test whose code only names it stays out.
func TestAMigrationReachesTheTestsThatDropOrAlterWhatItRefersTo(t *testing.T) {
	t.Parallel()
	const foreignKey = "CREATE TABLE archive_notes (\n    id bigint PRIMARY KEY,\n    archive_id bigint REFERENCES archive\n);\n"
	const view = "CREATE VIEW archive_titles AS SELECT a.title FROM archive AS a;\n"
	for _, c := range []struct {
		name, statement, migration string
		altered, by                string // the object of the reason, and the statement of the migration
	}{
		{"a table, by a foreign key", "DROP TABLE archive", foreignKey, "table public.archive", "CREATE TABLE archive_notes"},
		{"a table, by a view", "DROP TABLE IF EXISTS public.archive", view, "table public.archive", "CREATE VIEW archive_titles"},
		{"a column, by a view", "ALTER TABLE archive DROP COLUMN title", view, "table public.archive", "CREATE VIEW archive_titles"},
		{"a column's type, by a view", "ALTER TABLE archive ALTER COLUMN title TYPE text", view, "table public.archive", "CREATE VIEW archive_titles"},
		{"the primary key, by a foreign key", "ALTER TABLE archive DROP CONSTRAINT archive_pkey", foreignKey, "table public.archive", "CREATE TABLE archive_notes"},
		{"an index, by a foreign key", "DROP INDEX archive_pkey", foreignKey, "table public.archive", "CREATE TABLE archive_notes"},
		{"a type, by a column", "DROP TYPE archive_state", "ALTER TABLE visits ADD COLUMN state archive_state;\n", "type public.archive_state", "ALTER TABLE visits"},
		{"a function, by a default", "DROP FUNCTION next_number()", "CREATE TABLE archive_notes (id bigint DEFAULT next_number());\n", "function public.next_number", "CREATE TABLE archive_notes"},
		{"a function without its arguments, by a default", "drop function if exists next_number", "ALTER TABLE visits ALTER COLUMN id SET DEFAULT public.next_number();\n", "function public.next_number", "ALTER TABLE visits"},
		{"a function, by a check", "DROP FUNCTION next_number()", "ALTER TABLE visits ADD CHECK (id < next_number());\n", "function public.next_number", "ALTER TABLE visits"},
		{"a function, by an index", "DROP FUNCTION next_number()", "CREATE INDEX visits_next ON visits (next_number());\n", "function public.next_number", "CREATE INDEX visits"},
		{"a function, by a policy", "DROP FUNCTION next_number()", "CREATE POLICY mine ON visits USING (id = next_number());\n", "function public.next_number", "CREATE POLICY visits"},
		{"a function, by a range type", "DROP FUNCTION next_number()", "CREATE TYPE span AS RANGE (SUBTYPE = float8, SUBTYPE_DIFF = next_number);\n", "function public.next_number", "CREATE TYPE span"},
		{"a function, by a trigger", "DROP FUNCTION archive_guard()", "CREATE TRIGGER visits_guard BEFORE INSERT ON visits FOR EACH ROW EXECUTE FUNCTION archive_guard();\n", "function public.archive_guard", "CREATE TRIGGER visits"},
		{"a sequence, by a default", "DROP SEQUENCE numbers", "CREATE TABLE archive_notes (id bigint DEFAULT nextval('numbers'::regclass));\n", "sequence public.numbers", "CREATE TABLE archive_notes"},
		{"a view, by a view", "DROP VIEW archive_view", "CREATE OR REPLACE VIEW archive_titles AS SELECT title FROM archive_view;\n", "view public.archive_view", "CREATE VIEW archive_titles"},
		{"a table that owns a sequence, by a default", "DROP TABLE archive", "CREATE TABLE archive_notes (id bigint DEFAULT nextval('archive_id_seq'));\n", "table public.archive, with which the sequence public.archive_id_seq goes", "CREATE TABLE archive_notes"},
		{"a table with partitions, by a view on one", "DROP TABLE archive", "CREATE VIEW archive_titles AS SELECT title FROM archive_2024;\n", "table public.archive, with which the table public.archive_2024 goes", "CREATE VIEW archive_titles"},
		{"a table among several statements", "SELECT * FROM tasks; DROP TABLE archive; SELECT 1", foreignKey, "table public.archive", "CREATE TABLE archive_notes"},
		{"a table, by the words between", "ALTER TABLE IF EXISTS ONLY archive DISABLE TRIGGER ALL", foreignKey, "table public.archive", "CREATE TABLE archive_notes"},
		{"a table that becomes a partition, by a foreign key", "ALTER TABLE visits ATTACH PARTITION archive DEFAULT", foreignKey, "table public.archive", "CREATE TABLE archive_notes"},
		{"a table whose name and schema are quoted, by a view", `ALTER TABLE "public"."archive" DROP COLUMN title`, view, "table public.archive", "CREATE VIEW archive_titles"},
		{"a table whose name is quoted, by a view", `ALTER TABLE IF EXISTS public."archive" DROP COLUMN title`, view, "table public.archive", "CREATE VIEW archive_titles"},
		{"a table in a schema of a template, by a view", "ALTER TABLE {{.Schema}}.archive DROP COLUMN title", view, "table public.archive", "CREATE VIEW archive_titles"},
		{"a table behind a comment that alters", "-- alter the title by hand\nDROP TABLE archive", foreignKey, "table public.archive", "CREATE TABLE archive_notes"},
		{"a table behind a comment that alters a table", "-- alter table visits first\nDROP TABLE archive", foreignKey, "table public.archive", "CREATE TABLE archive_notes"},
		{"a column behind a comment that drops it", "-- drop column title\nALTER TABLE archive DROP COLUMN title", view, "table public.archive", "CREATE VIEW archive_titles"},
		{"a view behind a comment that alters", "/* alter it */ DROP MATERIALIZED VIEW archive_view", "CREATE VIEW archive_titles AS SELECT title FROM archive_view;\n", "view public.archive_view", "CREATE VIEW archive_titles"},
		{"a function's owner, by a default", "ALTER FUNCTION next_number() OWNER TO other", "CREATE TABLE archive_notes (id bigint DEFAULT next_number());\n", "function public.next_number", "CREATE TABLE archive_notes"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests := archiveMap(t, map[string]string{
				"TestAlters": c.statement,
				// Each names what the migrations refer to, and drops nothing.
				"TestReads": "SELECT next_number(), nextval('numbers'), archive.state::archive_state FROM archive JOIN archive_view ON true JOIN archive_2024 ON true",
				// It drops something else, beside a statement that names them.
				"TestAltersOther": "DROP TABLE tasks; SELECT next_number(), archive_guard() FROM archive, archive_view, numbers, archive_2024",
				// Of what an ALTER names behind its object nothing is altered: a column
				// of the same name, a type, a function, the table that a key refers to.
				"TestAltersBeside": "ALTER TABLE tasks ADD COLUMN archive archive_state DEFAULT next_number() REFERENCES archive, ADD COLUMN archive_view bigint DEFAULT nextval('numbers'); ALTER TABLE tasks DROP COLUMN archive_2024; ALTER ROLE archive SET archive_guard = numbers; DROP POLICY mine ON archive",
				"TestDropsAColumn": "DROP COLUMN archive",
			})
			_, reasons := archivePlan(t, m, tests, c.migration)
			if got, want := reasons["TestAlters"], "a statement of its code drops or alters the "+c.altered+", to which "+archiveMigration+" makes something refer ("+c.by+")"; got != want {
				t.Errorf("a test that runs %s is picked because %q, want %q", c.statement, got, want)
			}
			for _, name := range []string{"TestReads", "TestAltersOther", "TestAltersBeside", "TestDropsAColumn"} {
				if reason, picked := reasons[name]; picked {
					t.Errorf("%s is picked because %q, want it left out: it drops and alters nothing the migration refers to", name, reason)
				}
			}
			// The record of a version that did not say who drops what.
			for at := range m.Tests {
				m.Tests[at].DB.Alters = nil
			}
			if _, reasons = archivePlan(t, m, tests, c.migration); reasons["TestAlters"] != "" {
				t.Errorf("a record that does not say what the test alters picks it because %q, want it left out", reasons["TestAlters"])
			}
		})
	}
}

// The plan says what a migration may refer to beside what it touches, and a
// migration that refers to nothing says no more than before.
func TestThePlanSaysWhatAMigrationMayReferTo(t *testing.T) {
	t.Parallel()
	m, tests := archiveMap(t, map[string]string{"TestAlters": "DROP TABLE archive"})
	const says = "; what it makes or alters may refer to: "
	plan, _ := archivePlan(t, m, tests, "CREATE VIEW archive_titles AS SELECT title FROM archive;\nALTER TABLE visits ADD COLUMN state archive_state;\n")
	if want := says + "table public.archive, type public.archive_state (they reach who drops or alters them)."; len(plan.Notes) != 1 || !strings.Contains(plan.Notes[0], want) {
		t.Errorf("the notes = %q, want one that holds %q", plan.Notes, want)
	}
	plan, reasons := archivePlan(t, m, tests, "ALTER TABLE visits ADD COLUMN note text;\n")
	if len(plan.Notes) != 1 || strings.Contains(plan.Notes[0], says) {
		t.Errorf("the notes = %q, want one that names no object it refers to", plan.Notes)
	}
	if reason, picked := reasons["TestAlters"]; picked {
		t.Errorf("a migration that refers to nothing picks TestAlters because %q", reason)
	}
}

// What a test on the shared database drops is known by its text alone, and
// so is what the kit saw a test send.
func TestAStatementATestSentSaysWhatItDropsOrAlters(t *testing.T) {
	t.Parallel()
	use := func(shared bool, statements ...string) *testimpact.DBUse {
		return testimpact.FoldUse([]testimpact.UseLine{{Database: "db", Shared: shared, Statements: statements}})
	}
	uses := map[string]*testimpact.DBUse{
		"TestShared":   use(true, `DROP TABLE IF EXISTS "archive" CASCADE; SELECT * FROM tasks`),
		"TestOwn":      use(false, "ALTER TABLE public.archive DROP COLUMN title", "SELECT * FROM visits"),
		"TestFunction": use(false, "DROP FUNCTION public.next_number"),
		"TestReads":    use(true, "SELECT * FROM archive"),
		// A column of a table's name, and a table whose name is a key word's.
		"TestColumn":    use(false, `ALTER TABLE IF EXISTS public.tasks ADD COLUMN archive bigint DEFAULT public.next_number()`),
		"TestPartition": use(false, `ALTER TABLE "table" ATTACH PARTITION "public"."archive" FOR VALUES IN ($1)`),
	}
	var recorded []testimpact.Recorded
	var names []string
	for name, u := range uses {
		names = append(names, name)
		recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/drops", Name: name, Passed: true, Millis: 1000, DB: u}})
	}
	// The cheapest of each way a test comes by its database.
	for _, name := range []string{"TestCheapOwn", "TestCheapPair"} {
		names = append(names, name)
		recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/drops", Name: name, Passed: true, Millis: 5, DB: use(name == "TestCheapPair", "SELECT * FROM visits")}})
	}
	m := testimpact.Build("c0", "e2e", nil, recorded, nil)
	m.Catalog = archiveCatalog()
	testimpact.NameUse(exampleConfig(t), m, textSource{})
	for name, want := range map[string][2][]string{
		"TestShared":    {{"table public.archive", "table public.tasks"}, {"table public.archive"}},
		"TestOwn":       {{"table public.archive", "table public.visits"}, {"table public.archive"}},
		"TestFunction":  {{"function public.next_number"}, {"function public.next_number"}},
		"TestReads":     {{"table public.archive"}, nil},
		"TestColumn":    {{"function public.next_number", "table public.archive", "table public.tasks"}, {"table public.tasks"}},
		"TestPartition": {{"table public.archive"}, {"table public.archive"}},
	} {
		if got := testNamed(t, m, name).DB; !slices.Equal(got.Named, want[0]) || !slices.Equal(got.Alters, want[1]) {
			t.Errorf("%s names %q and alters %q, want %q and %q", name, got.Named, got.Alters, want[0], want[1])
		}
	}
	slices.Sort(names)
	_, reasons := archivePlan(t, m, map[string][]string{"e2e/drops": names}, "CREATE TABLE archive_notes (archive_id bigint REFERENCES archive);\n")
	for name, want := range map[string]bool{"TestShared": true, "TestOwn": true, "TestFunction": false, "TestReads": false, "TestColumn": false, "TestPartition": true} {
		if reason, picked := reasons[name]; picked != want {
			t.Errorf("%s is picked: %t (%q), want %t", name, picked, reason, want)
		}
	}
}

// What a test drops or alters grows over its recordings, as what it names
// does; and a test on the shared database that names nothing any more keeps
// none of either.
func TestWhatATestAltersIsKeptAsWhatItNames(t *testing.T) {
	t.Parallel()
	const archive, state = "table public.archive", "type public.archive_state"
	record := func(use testimpact.DBUse) *testimpact.Map {
		m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/drops", Name: "TestAlters", Passed: true, DB: &use}}}, nil)
		m.Catalog = archiveCatalog()
		return m
	}
	tests := map[string][]string{"e2e/drops": {"TestAlters"}}
	shared := onShared().Unsure
	for _, c := range []struct {
		name       string
		was, fresh testimpact.DBUse
		want       []string
	}{
		{"both", testimpact.DBUse{Named: []string{archive}, Alters: []string{archive}}, testimpact.DBUse{Named: []string{state}, Alters: []string{state}}, []string{archive, state}},
		{"the one before", testimpact.DBUse{Named: []string{archive}, Alters: []string{archive}}, testimpact.DBUse{}, []string{archive}},
		{"none on the shared database", testimpact.DBUse{Unsure: shared, Named: []string{archive}, Alters: []string{archive}}, testimpact.DBUse{Unsure: shared}, nil},
	} {
		m, err := testimpact.Carry(exampleConfig(t), record(c.was), record(c.fresh), false, tests, func(string) bool { return false }, nil)
		if err != nil {
			t.Fatalf("carry: %v", err)
		}
		if got := testNamed(t, m, "TestAlters").DB.Alters; !slices.Equal(got, c.want) {
			t.Errorf("%s: the carried test alters %q, want %q", c.name, got, c.want)
		}
	}
}

// Of the two passes of one recording, what the test drops or alters in either
// counts.
func TestWhatATestAltersInEitherPassCounts(t *testing.T) {
	t.Parallel()
	pass := func(variant, object string) *testimpact.Map {
		return passShard(variant, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/host", Name: "TestAlters", Passed: true, DB: &testimpact.DBUse{Named: []string{object}, Alters: []string{object}}}}, nil, nil)
	}
	merged, err := testimpact.Merge([]*testimpact.Map{pass("", "table public.archive"), pass("proxy", "type public.archive_state")})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	if got, want := merged.Tests[0].DB.Alters, []string{"table public.archive", "type public.archive_state"}; !slices.Equal(got, want) {
		t.Errorf("the test of two passes alters %q, want %q", got, want)
	}
}
