// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import "testing"

// These cases hold more ways by which code comes to a table without a line that
// names it plainly. In each of the first a real test broke by the migration.

// Names that stand for more than one thing, and code that no name leads to.
func TestAnOldRecordRunsForCodeThatANameHides(t *testing.T) {
	t.Parallel()
	store := func(code string) map[string]string { return map[string]string{storeFile: "package store\n\n" + code} }
	holdAll(t, []oldUse{
		{
			name: "a type of the test files, whose unexported method the package calls by an interface of its own",
			body: "Run(fake{})",
			files: map[string]string{
				"e2e/a/a.go":         "package a\n\ntype sender interface{ send() }\n\nfunc Run(s sender) { s.send() }\n",
				"e2e/a/fake_test.go": "package a\n\ntype fake struct{}\n\nfunc (fake) send() { println(\"SELECT id FROM tasks\") }\n",
			},
			want: namesTasks,
		},
		{
			name: "an unexported method of a parameter with the name of a package", imports: []string{storePath},
			body: "store.Run(nil)",
			files: store("import \"" + mp + "libs/rows\"\n\nvar _ = rows.New\n\ntype Rows struct{}\n\nfunc (*Rows) all() string { return \"SELECT id FROM tasks\" }\n\n" +
				"func Run(rows *Rows) { rows.all() }\n"),
			landed: map[string]string{"libs/rows/rows.go": "package rows\n\nfunc New() {}\n"},
			want:   namesTasks,
		},
		{
			name: "a method declared on another name of the type", imports: []string{storePath},
			body:  "var r any = store.Rows{}; r.(interface{ All() string }).All()",
			files: store("type Rows struct{}\n\ntype rows = Rows\n\nfunc (rows) All() string { return \"SELECT id FROM tasks\" }\n"),
			want:  namesTasks,
		},
		{
			name: "a package beside a program that no build takes, whose name comes first", imports: []string{storePath},
			body: "store.Reads()",
			files: beside(store(readsIt), "libs/store/gen.go", "//go:build ignore\n\npackage main\n\nfunc main() {}\n",
				"libs/store/a.go", "//go:build ignore\n\npackage main\n"),
			want: namesTasks,
		},
		{
			name: "a parameter with the name of a package, of a type from outside", imports: []string{storePath},
			body: "store.Run(nil)",
			files: store("import (\n\t\"" + mp + "libs/rows\"\n\t\"testing\"\n)\n\nvar _ = rows.New\n\ntype Rows struct{}\n\n" +
				"func (*Rows) all() string { return \"SELECT id FROM tasks\" }\n\nfunc Run(rows *testing.T) { rows.Log() }\n"),
			landed: map[string]string{"libs/rows/rows.go": "package rows\n\nfunc New() {}\n"},
		},
	})
}

// Texts that name a table in a form of its own.
func TestAnOldRecordRunsForATableThatATextNamesInAnotherForm(t *testing.T) {
	t.Parallel()
	const (
		taken = "which has a statement that takes a name when it is made"
		hands = "a name it hands on"
	)
	pgx := []string{`"` + pgxPath + `"`}
	holdAll(t, []oldUse{
		{name: "refreshed", body: "_ = \"REFRESH MATERIALIZED VIEW open_tasks\"", want: "which names"},
		{name: "refreshed beside its readers", body: "_ = \"REFRESH MATERIALIZED VIEW CONCURRENTLY open_tasks\"", want: "which names"},
		{name: "in two parentheses", body: "_ = \"SELECT 1 FROM ((tasks CROSS JOIN slots) CROSS JOIN slots_old)\"", want: namesTasks},
		{name: "another in two parentheses", body: "_ = \"SELECT 1 FROM ((slots CROSS JOIN audit) CROSS JOIN slots_old)\""},
		{name: "the type of a row", body: "_ = \"SELECT CAST(NULL AS tasks)\"", want: namesTasks},
		{name: "the name of a column", body: "_ = \"SELECT 1 FROM (SELECT 1 AS tasks) x\""},
		{name: "counted", body: "_ = \"ANALYZE tasks\"", want: namesTasks},
		{name: "counted, another", body: "_ = \"ANALYZE slots\""},
		{name: "cleaned", body: "_ = \"VACUUM FULL tasks\"", want: namesTasks},
		{name: "by the sequence of a table that is handed on", body: "_ = \"SELECT pg_get_serial_sequence($1, 'id')\"", want: "which reads the catalog (pg_get_serial_sequence)"},
		{name: "by the sequence of a table", body: "_ = \"SELECT pg_get_serial_sequence('slots', 'id')\""},
		{name: "one of the words that are joined", imports: []string{`"strings"`}, body: "x := \"slots\"; _ = strings.Join([]string{\"UPDATE\", x, \"SET a = 1\"}, \" \")", want: taken},
		{name: "in a list of names", imports: pgx, body: "_ = []pgx.Identifier{{\"tasks\"}}", want: namesTasks},
		{name: "in a list of other names", imports: pgx, body: "_ = []pgx.Identifier{{\"slots\"}}"},
		{name: "in a map of names", imports: pgx, body: "_ = map[string]pgx.Identifier{\"a\": {\"public\", \"tasks\"}}", want: namesTasks},
		{name: "of a text that is taken apart", imports: []string{pgx[0], `"strings"`}, body: "x := \"slots\"; _ = pgx.Identifier(strings.Split(x, \".\"))", want: hands},
		{name: "by a list that is copied into", imports: pgx, body: "var c *pgx.Conn; c.CopyFrom(t.Context(), []string{\"tasks\"}, nil, nil)", want: namesTasks},
		{name: "by a list that is copied into, another", imports: pgx, body: "var c *pgx.Conn; c.CopyFrom(t.Context(), []string{\"slots\"}, nil, nil)"},
	})
}

// SQL files elsewhere in the repository, which no text names whole.
func TestAnOldRecordRunsForAnSQLFileElsewhere(t *testing.T) {
	t.Parallel()
	seeds := map[string]string{"ops/seeds/ask.sql": "INSERT INTO tasks VALUES (1);\n"}
	join := []string{`"path/filepath"`}
	holdAll(t, []oldUse{
		{name: "by a pattern", imports: join, body: "filepath.Glob(filepath.Join(\"..\", \"..\", \"ops\", \"seeds\", \"*.sql\"))", files: seeds, want: namesTasks},
		{name: "by a name without its end", imports: join, body: "x := \"ask\"; _ = filepath.Join(\"../..\", \"ops\", \"seeds\", x+\".sql\")", files: seeds, want: namesTasks},
		{name: "by a folder below one that is not said", imports: join, body: "root := \"/\"; _ = filepath.Join(root, \"seeds\")", files: seeds, want: namesTasks},
		{name: "by the end of the folder's path", body: "_ = \"ops/seeds\"", files: seeds, want: namesTasks},
		{name: "a folder of that name below the test's own", imports: join, body: "_ = filepath.Join(\"testdata\", \"seeds\")", files: seeds},
		{name: "another folder", imports: join, body: "_ = filepath.Join(\"..\", \"..\", \"ops\", \"more\")", files: seeds},
	})
}

// What landed is not in the catalog of the map: the names that a view of the
// landings reads stand in its statement alone.
func TestAnOldRecordRunsForAViewOfTheLandings(t *testing.T) {
	t.Parallel()
	const late = "db/migrations/team/1.sql"
	holdAll(t, []oldUse{
		{name: "a view", body: "_ = \"SELECT 1 FROM late\"", landed: map[string]string{late: "CREATE VIEW late AS SELECT id FROM tasks;\n"}, want: "public.late"},
		{name: "a view that is made again", body: "_ = \"SELECT 1 FROM open_slots\"", landed: map[string]string{late: "CREATE VIEW open_slots AS SELECT 1;\nCREATE OR REPLACE VIEW open_slots AS SELECT 1 FROM slots, tasks;\n"}, want: "public.open_slots"},
		{name: "a view on a view", body: "_ = \"SELECT 1 FROM later\"", landed: map[string]string{late: "CREATE VIEW late AS SELECT id FROM tasks;\nCREATE RECURSIVE VIEW later AS SELECT id FROM late;\n"}, want: "public.later"},
		{name: "a view that keeps its rows", body: "_ = \"SELECT 1 FROM late\"", landed: map[string]string{late: "CREATE MATERIALIZED VIEW IF NOT EXISTS late AS SELECT id FROM tasks;\n"}, want: "public.late"},
		{name: "a view of another table", body: "_ = \"SELECT 1 FROM late\"", landed: map[string]string{late: "CREATE VIEW late AS SELECT id FROM slots;\n"}},
		{name: "a partition that a table took in", body: "_ = \"SELECT 1 FROM audit\"", landed: map[string]string{late: "ALTER TABLE audit ATTACH PARTITION tasks DEFAULT;\n"}, want: "public.audit"},
	})
}

// The code of the setup may call code that is none of it, and that does another
// thing since a landing: the cheapest tests do not answer for it.
func TestAnOldRecordRunsForWhatTheKitCallsOfOtherCode(t *testing.T) {
	t.Parallel()
	const lists = "libs/lists/lists.go"
	kit := map[string]string{
		"libs/pkg/dbtest/db.go": "package dbtest\n\nimport \"" + mp + "libs/lists\"\n\ntype DB struct{}\n\nfunc Open() *DB { return &DB{} }\n\nfunc (d *DB) Empty() { lists.Each(func(name string) {}) }\n",
		lists:                   "package lists\n\nvar names = []string{\"slots\"}\n\nfunc Each(do func(string)) {\n\tfor _, name := range names {\n\t\tdo(\"DELETE FROM \" + name)\n\t}\n}\n",
	}
	call := []string{`"` + mp + `libs/pkg/dbtest"`}
	holdAll(t, []oldUse{
		{name: "that changed", imports: call, body: "dbtest.Open().Empty()", files: kit, landed: map[string]string{lists: "package lists\n\nvar names = []string{\"slots\", \"ta\" + \"sks\"}\n\nfunc Each(do func(string)) {\n\tfor _, name := range names {\n\t\tdo(\"DELETE FROM \" + name)\n\t}\n}\n"}, want: "libs/lists/lists.go Each"},
	})
}
