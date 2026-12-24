// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"testing"

	"github.com/forgecart/test-impact"
)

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
			files: alongside(store(readsIt), "libs/store/gen.go", "//go:build ignore\n\npackage main\n\nfunc main() {}\n",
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
	pgx, restarts := []string{`"` + pgxPath + `"`}, map[string]string{oldMigration: "ALTER SEQUENCE task_numbers RESTART;\n"}
	holdAll(t, []oldUse{
		{name: "refreshed", body: "_ = \"REFRESH MATERIALIZED VIEW open_tasks\"", want: "which names"},
		{name: "refreshed beside its readers", body: "_ = \"REFRESH MATERIALIZED VIEW CONCURRENTLY open_tasks\"", want: "which names"},
		{name: "in two parentheses", body: "_ = \"SELECT 1 FROM ((tasks CROSS JOIN slots) CROSS JOIN slots_old)\"", want: namesTasks},
		{name: "another in two parentheses", body: "_ = \"SELECT 1 FROM ((slots CROSS JOIN audit) CROSS JOIN slots_old)\""},
		{name: "the type of a row", body: "_ = \"SELECT CAST(NULL AS tasks)\"", want: namesTasks},
		{name: "the name of a column", body: "_ = \"SELECT 1 FROM (SELECT 1 AS tasks) x\""},
		{name: "given to a role", body: "_ = \"GRANT ALL ON tasks TO app\"", want: namesTasks},
		{name: "given to a role, another", body: "_ = \"GRANT ALL ON slots TO app\""},
		{name: "a word of a sentence about it", body: "_ = \"the comment on tasks, and a grant or a cluster of tasks\""},
		{name: "ordered by an index", body: "_ = \"CLUSTER tasks\"", want: namesTasks},
		{name: "by a comment on a column", body: "_ = \"COMMENT ON COLUMN tasks.id IS 'x'\"", want: namesTasks},
		{name: "by a comment on a column of its name", body: "_ = \"COMMENT ON COLUMN slots.tasks IS 'x'\""},
		{name: "behind a schema in quotes", body: "_ = `SELECT 1 FROM \"public\".tasks`", want: namesTasks},
		{name: "behind a schema in quotes, another", body: "_ = `SELECT 1 FROM \"public\".slots`"},
		{name: "behind the name of the database", body: "_ = \"SELECT 1 FROM app.public.tasks\"", want: namesTasks},
		{name: "counted", body: "_ = \"ANALYZE tasks\"", want: namesTasks},
		{name: "counted, another", body: "_ = \"ANALYZE slots\""},
		{name: "cleaned", body: "_ = \"VACUUM FULL tasks\"", want: namesTasks},
		{name: "by the sequence of a table that is handed on", body: "_ = \"SELECT pg_get_serial_sequence($1, 'id')\"", want: "which hands pg_get_serial_sequence a name from elsewhere"},
		{name: "by the sequence of a table", body: "_ = \"SELECT pg_get_serial_sequence('slots', 'id')\""},
		{name: "by a sequence that is handed on", body: "_ = \"SELECT nextval($1)\"", want: "which hands nextval a name from elsewhere"},
		{name: "by a sequence that is put in", imports: []string{`"fmt"`}, body: "_ = fmt.Sprintf(\"SELECT nextval('%s')\", t.Name())", want: "which hands nextval a name from elsewhere"},
		{name: "by a sequence", body: "_ = \"SELECT nextval('slot_numbers')\""},
		{name: "by its sequence in quotes", body: "_ = `SELECT nextval('public.\"task_numbers\"')`", change: restarts, want: "which names the sequence public.task_numbers"},
		{name: "by another sequence in quotes", body: "_ = `SELECT nextval('\"slot_numbers\"')`", change: restarts},
		{name: "by a sequence behind its schema that is put in", imports: []string{`"fmt"`}, body: "_ = fmt.Sprintf(\"SELECT nextval('public.%s')\", t.Name())", want: "which hands nextval a name from elsewhere"},
		{name: "by a sequence that the statement puts together", body: "_ = \"SELECT nextval('task_' || $1)\"", want: "which hands nextval a name from elsewhere"},
		{name: "by the sequence of a table, behind another function", body: "_ = \"SELECT setval(pg_get_serial_sequence('slots', 'id'), 1)\""},
		{name: "by the sequence of the table, behind another function", body: "_ = \"SELECT setval(pg_get_serial_sequence('tasks', 'id'), 1)\"", want: namesTasks},
		{name: "by a sequence that a block computes", body: "_ = \"DO $$ DECLARE x text; BEGIN PERFORM nextval(x); END $$\"", want: "which hands nextval a name from elsewhere"},
		{name: "by the shards of all tables", body: "_ = \"SELECT 1 FROM pg_dist_shard\"", want: "which reads the catalog (pg_dist_shard)"},
		{name: "the servers of a cluster", body: "_ = \"SELECT 1 FROM pg_dist_node\""},
		{name: "the type of a column", body: "_ = \"CREATE TEMP TABLE x (id int, was tasks)\"", want: namesTasks},
		{name: "the type of a variable", body: "_ = \"DO $$ DECLARE x int; was tasks; BEGIN SELECT 1 INTO x; END $$\"", want: namesTasks},
		{name: "the type of an argument", body: "_ = \"DROP FUNCTION f(tasks)\"", want: namesTasks},
		{name: "one of the parents of a table", body: "_ = \"CREATE TABLE x () INHERITS (slots, tasks)\"", want: namesTasks},
		{name: "in the second statement", body: "_ = \"SET x = 1;\\nALTER TABLE slots INHERIT tasks\"", want: namesTasks},
		{name: "a column of its name in a query", body: "_ = \"SELECT tasks FROM slots\""},
		{name: "one of the words that are joined", imports: []string{`"strings"`}, body: "x := \"slots\"; _ = strings.Join([]string{\"UPDATE\", x, \"SET a = 1\"}, \" \")", want: taken},
		{name: "in a list of names", imports: pgx, body: "_ = []pgx.Identifier{{\"tasks\"}}", want: namesTasks},
		{name: "in a list of other names", imports: pgx, body: "_ = []pgx.Identifier{{\"slots\"}}"},
		{name: "in a map of names", imports: pgx, body: "_ = map[string]pgx.Identifier{\"a\": {\"public\", \"tasks\"}}", want: namesTasks},
		{name: "of a text that is taken apart", imports: []string{pgx[0], `"strings"`}, body: "x := \"slots\"; _ = pgx.Identifier(strings.Split(x, \".\"))", want: hands},
		{name: "by a list that is copied into", imports: pgx, body: "var c *pgx.Conn; c.CopyFrom(t.Context(), []string{\"tasks\"}, nil, nil)", want: namesTasks},
		{name: "by a list that is copied into, another", imports: pgx, body: "var c *pgx.Conn; c.CopyFrom(t.Context(), []string{\"slots\"}, nil, nil)"},
		{name: "by the type of its rows, which the library reads", imports: pgx, body: "var c *pgx.Conn; c.LoadType(t.Context(), \"tasks\")", want: "which may hand the name of the table public.tasks"},
		{name: "by the types of rows, which the library reads", imports: pgx, body: "var c *pgx.Conn; c.LoadTypes(t.Context(), []string{\"tasks\"})", want: "which may hand the name of the table public.tasks"},
		{name: "by the type of other rows, which the library reads", imports: pgx, body: "var c *pgx.Conn; c.LoadType(t.Context(), \"slots\")"},
	})
}

// A name is put into a statement in every place where that of a table can stand, and
// what is put in elsewhere is none.
func TestAnOldRecordRunsForANameThatIsPutInWhereOneCanStand(t *testing.T) {
	t.Parallel()
	const taken = "which has a statement that takes a name when it is made"
	put := func(name, text, want string) oldUse {
		return oldUse{name: name, imports: []string{`"fmt"`}, body: "x := t.Name(); _ = fmt.Sprintf(`" + text + "`, x)", want: want}
	}
	holdAll(t, []oldUse{
		put("counted", "ANALYZE %s", taken+" (ANALYZE {})"),
		put("cleaned", "VACUUM (FULL, ANALYZE) %s", taken),
		put("cleaned and counted", "VACUUM FULL ANALYZE %s", taken),
		put("ordered by an index", "CLUSTER %s", taken),
		put("given to a role", "GRANT SELECT ON %s TO app", taken+" (ON {})"),
		put("taken from a role", "REVOKE ALL ON %s FROM app", taken),
		put("under an index", "CREATE INDEX ON %s (id)", taken),
		put("under a trigger", "DROP TRIGGER x ON %s", taken),
		put("under a policy", "CREATE POLICY x ON %s", taken),
		put("by an index", "DROP INDEX IF EXISTS %s", taken),
		put("by a comment on a column", "COMMENT ON COLUMN %s.id IS 'x'", taken),
		put("the pattern of a table", "CREATE TEMP TABLE x (LIKE %s INCLUDING ALL)", taken+" (LIKE {})"),
		put("above a new partition", "CREATE TABLE x PARTITION OF %s DEFAULT", taken+" (OF {})"),
		put("the partition that a table takes in", "ALTER TABLE x ATTACH PARTITION %s DEFAULT", taken),
		put("the parent of a new table", "CREATE TABLE x () INHERITS (%s)", taken),
		put("the parent of a table", "ALTER TABLE x INHERIT %s", taken),
		put("the second that is emptied", "TRUNCATE slots, %s", taken+" (slots, {})"),
		put("the second that is read", "SELECT 1 FROM slots s, %s x WHERE s.id = x.id", taken),
		put("in quotes behind a schema in quotes", `DELETE FROM "public"."%s"`, taken+` (FROM "public"."{})`),
		put("the type of a row", "SELECT NULL::%s", taken+" (NULL::{})"),
		put("a statement in small letters", "truncate %s", taken+" (truncate {})"),

		put("the condition of a join", "SELECT 1 FROM slots JOIN slots_old ON %s", ""),
		put("what a column is compared with", "SELECT 1 FROM slots WHERE a LIKE %s", ""),
		put("a statement to explain", "EXPLAIN ANALYZE %s", ""),
		put("a column", "SELECT a, %s FROM slots", ""),
		put("a column that gets a value", "INSERT INTO slots (a, %s) VALUES (1, 2)", ""),
		put("a column to sort by", "SELECT 1 FROM slots ORDER BY a, %s", ""),
		put("the type of a value", "SELECT $1::%s FROM slots", ""),
		put("a role", "GRANT SELECT ON slots TO %s", ""),
		put("the name of an index", "CREATE INDEX %s ON slots (id)", ""),
		put("a word of a sentence", "truncate %s to 80 letters", ""),
		put("a word of a list in a sentence", "tags, %s: no word from the table", ""),
		put("beside a comment that ends in such a word", "-- a trigger waits on it. A row\nCREATE INDEX i ON slots (id) -- %s", ""),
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

// A path says where it leads by the folders that it names, wherever it starts, and
// by the name of the file without its end.
func TestAnOldRecordRunsForAnSQLFileByThePathToIt(t *testing.T) {
	t.Parallel()
	const (
		asks = "INSERT INTO tasks VALUES (1);\n"
		ops  = "may open ops/seeds/ask.sql, " + namesTasks
	)
	seeds := map[string]string{"ops/seeds/ask.sql": asks}
	near := map[string]string{"e2e/seeds/ask.sql": asks}
	below := map[string]string{"e2e/a/sub/sub.go": "package sub\n", "e2e/a/sub/ask.sql": asks}
	others := map[string]string{storeFile: "package store\n", "libs/store/testdata/a/seeds/ask.sql": asks}
	queries := map[string]string{"libs/team/queries/tasks.sql": "-- name: ListTasks :many\nSELECT id FROM tasks;\n"}
	const repo = "package a\n\nimport \"path/filepath\"\n\nfunc repo(parts ...string) string {\n\treturn filepath.Join(append([]string{\"..\", \"..\"}, parts...)...)\n}\n"
	join, format := []string{`"path/filepath"`}, []string{`"fmt"`}
	const of = "x := t.Name(); _ = "
	holdAll(t, []oldUse{
		{name: "beside the package, by a format", imports: format, body: of + "fmt.Sprintf(\"../seeds/%s.sql\", x)", files: near, want: "may open e2e/seeds/ask.sql, " + namesTasks},
		{name: "beside the package, by a pattern", imports: join, body: "filepath.Glob(\"../seeds/*.sql\")", files: near, want: namesTasks},
		{name: "beside the package, by a pattern of one letter", imports: join, body: "filepath.Glob(\"../seeds/as?.sql\")", files: near, want: namesTasks},
		{name: "beside the package, another folder", imports: format, body: of + "fmt.Sprintf(\"../more/%s.sql\", x)", files: near},
		{name: "at the root, by a pattern", imports: join, body: "filepath.Glob(\"../../*.sql\")", files: map[string]string{"ask.sql": asks}, want: "may open ask.sql, " + namesTasks},
		{name: "in a package below the test's, by a pattern", imports: join, body: "filepath.Glob(\"sub/*.sql\")", files: below, want: "may open e2e/a/sub/ask.sql, " + namesTasks},
		{name: "in a package below the test's, by a path of parts", imports: join, body: of + "filepath.Join(\"sub\", x+\".sql\")", files: below, want: namesTasks},
		{name: "in a package below the test's, which the path does not name", imports: join, body: "filepath.Glob(\"more/*.sql\")", files: below},
		{name: "in folders of any name below one", imports: join, body: "filepath.Glob(filepath.Join(\"..\", \"..\", \"ops\", \"*\", \"*.sql\"))", files: seeds, want: ops},
		{name: "by a walk over a folder above, of parts", imports: join, body: "filepath.WalkDir(filepath.Join(\"..\", \"..\", \"ops\"), nil)", files: seeds, want: ops},
		{name: "by a walk over a folder above", imports: join, body: "filepath.WalkDir(\"../../ops\", nil)", files: seeds, want: ops},
		{name: "by a walk over another folder above", imports: join, body: "filepath.WalkDir(filepath.Join(\"..\", \"..\", \"seed\"), nil)", files: seeds},
		{name: "by a walk over a folder below one that is not said", imports: join, body: "x := t.Name(); filepath.WalkDir(filepath.Join(x, \"ops\"), nil)", files: seeds, want: ops},
		{name: "behind a folder that is not said, and one above it", imports: join, body: of + "filepath.Join(filepath.Dir(x), \"..\", \"seeds\", x+\".sql\")", files: seeds, want: ops},
		{name: "by a path of parts of which one is such a path", imports: join, body: "x := \"seeds\"; _ = filepath.Join(filepath.Join(\"..\", \"..\", \"ops\"), x, x+\".sql\")", files: seeds, want: ops},
		{name: "behind the root, which is added", body: of + "x + \"/ops/seeds/\" + x + \".sql\"", files: seeds, want: ops},
		{name: "behind the root, which is added, by one folder", body: of + "x + \"/seeds/\" + x + \".sql\"", files: seeds, want: ops},
		{name: "behind the root, by a format", imports: format, body: of + "fmt.Sprintf(\"%s/ops/seeds/%s.sql\", x, x)", files: seeds, want: ops},
		{name: "behind the root, by a format with one folder", imports: format, body: of + "fmt.Sprintf(\"%s/seeds/%s.sql\", x, x)", files: seeds, want: ops},
		{name: "below a folder that starts with a point", imports: format, body: of + "fmt.Sprintf(\"../../../.ops/seeds/%s.sql\", x)", files: map[string]string{".ops/seeds/ask.sql": asks}, want: namesTasks},
		{name: "by a constant folder of another package", imports: []string{storePath}, body: of + "store.Seeds + x + \".sql\"", files: alongside(seeds, storeFile, "package store\n\nconst Seeds = \"../../../ops/seeds/\"\n"), want: "libs/store/store.go Seeds, which " + ops},
		{name: "behind the folder of the repository", imports: join, body: of + "filepath.Join(x, \"repo\", \"ops\", \"seeds\", x+\".sql\")", files: seeds, want: ops},
		{name: "by a folder of that name in another", imports: join, body: of + "filepath.Join(x, \"ops\", \"more\", \"seeds\", x+\".sql\")", files: map[string]string{"ops/seeds/x/ask.sql": asks}},
		{name: "by its name without the end", imports: []string{storePath}, body: "store.Load(\"seeds\", \"ask\")", files: alongside(seeds, storeFile, "package store\n\nimport \"os\"\n\nfunc Load(dir, name string) { os.ReadFile(os.Getenv(\"ROOT\") + \"/\" + dir + \"/\" + name + \".sql\") }\n"), want: "e2e/a/a_test.go TestOld, which " + ops},
		{name: "by its path without the end", body: "println(\"seeds/ask\")", files: seeds, want: ops},
		{name: "by a path to another file without the end", body: "println(\"more/ask\")", files: seeds},
		{name: "a folder of its name alone", body: "println(\"seeds\")", files: seeds},
		{name: "a line of words that ends in such a name", body: "println(\"%q is no path of a folder, such as libs/ops/\")", files: seeds},
		{name: "by paths that stand in one text", imports: []string{`"strings"`}, body: "for _, name := range strings.Fields(\"seeds/ask seeds/more\") { println(name + \".sql\") }", files: seeds, want: ops},
		{name: "by a function that joins the parts of a path", body: of + "repo(\"ops\", \"seeds\", x+\".sql\")", files: alongside(seeds, "e2e/a/repo_test.go", repo), want: ops},
		{name: "by a function that joins the parts of a path to another folder", body: of + "repo(\"ops\", \"more\", x+\".sql\")", files: alongside(seeds, "e2e/a/repo_test.go", repo)},
		{name: "in a folder with a point in its name", imports: join, body: of + "filepath.Join(x, \"seeds.d\")", files: map[string]string{"ops/seeds.d/ask.sql": asks}, want: "may open ops/seeds.d/ask.sql, " + namesTasks},
		{name: "above the package, by the end of its name", body: of + "\"../\" + x + \".sql\"", files: map[string]string{"e2e/ask.sql": asks}, want: "may open e2e/ask.sql, " + namesTasks},
		{name: "above another package, by the end of its name", body: of + "\"../\" + x + \".sql\"", files: map[string]string{"libs/ask.sql": asks}},
		{name: "behind the root, in a folder by its constant", body: "const dir = \"seeds\"; " + of + "x + \"/\" + dir + \"/\" + x + \".sql\"", files: seeds, want: "which walks over SQL files from a folder that it does not name"},
		{name: "a line of words that ends in a path", imports: format, body: of + "fmt.Sprintf(\"psql -f %s/seeds/%s.sql\", x, x)", files: seeds, want: ops},
		{name: "in the testdata of its package", imports: join, body: of + "filepath.Join(x, \"seeds\")", files: map[string]string{"e2e/a/testdata/seeds/ask.sql": asks}, want: "may open e2e/a/testdata/seeds/ask.sql, " + namesTasks},
		{name: "in the testdata of another package", imports: join, body: of + "filepath.Join(x, \"seeds\")", files: others},
		{name: "in the testdata of another package, by its name without the end", body: "println(\"ask\")", files: others},
		{name: "in the testdata of another package, by a folder that is put in", imports: join, body: of + "filepath.Join(\"..\", \"..\", \"libs\", \"store\", x, \"a\", \"seeds\")", files: others, want: "may open libs/store/testdata/a/seeds/ask.sql, " + namesTasks},
		{name: "in the testdata of another package, which the path names", imports: join, body: of + "filepath.Join(x, \"testdata\", x, \"seeds\")", files: others, want: "may open libs/store/testdata/a/seeds/ask.sql, " + namesTasks},

		{name: "a file of typed queries", imports: format, body: of + "fmt.Sprintf(\"../../libs/team/queries/%s.sql\", x)", files: queries, want: "may open libs/team/queries/tasks.sql, " + namesTasks},
		{name: "a file of typed queries, by one folder", imports: join, body: of + "filepath.Join(x, \"queries\")", files: queries, want: namesTasks},
		{name: "a file of typed queries, by its path without the end", body: "println(\"queries/tasks\")", files: queries, want: namesTasks},
		{name: "a file of typed queries, and a URL of its name", imports: format, body: "println(\"/team/\", \"/tasks\", fmt.Sprintf(\"%s/team\", t.Name()))", files: queries},
		{name: "a file of typed queries, and a word of its name", body: "println(\"team\", \"tasks\")", files: queries},
	})
}

// Who walks over a folder above the migrations reads them all.
func TestAnOldRecordRunsForAWalkOverTheMigrations(t *testing.T) {
	t.Parallel()
	const reads = "which names db/migrations"
	join, root := []string{`"path/filepath"`}, map[string]string{"e2e/a/root_test.go": "package a\n\nconst root = \"../..\"\n"}
	holdAll(t, []oldUse{
		{name: "over the folder above them", imports: join, body: "filepath.WalkDir(\"../../db\", nil)", want: reads},
		{name: "over the folder above them, of parts", imports: join, body: "filepath.WalkDir(filepath.Join(\"..\", \"..\", \"db\"), nil)", want: reads},
		{name: "over the folder above them, below one that is not said", imports: join, body: "x := t.Name(); filepath.WalkDir(filepath.Join(x, \"db\"), nil)", want: reads},
		{name: "over another folder", imports: join, body: "filepath.WalkDir(filepath.Join(\"..\", \"..\", \"libs\"), nil)"},
		{name: "over a folder of that name of its own", imports: join, body: "filepath.WalkDir(\"db\", nil)"},
		{name: "a URL of the folder's name", body: "println(\"/db\")"},
		{name: "over the SQL files of a folder that the call does not name", imports: join, body: "filepath.WalkDir(root, func(p string, _ fs.DirEntry, _ error) error { println(filepath.Ext(p) == \".sql\"); return nil })",
			files: root, want: "e2e/a/a_test.go TestOld, which walks over SQL files from a folder that it does not name"},
		{name: "over the SQL files of a file system", imports: []string{`"io/fs"`, `"os"`, `"strings"`}, body: "fs.WalkDir(os.DirFS(root), \".\", func(p string, _ fs.DirEntry, _ error) error { println(strings.HasSuffix(p, \".sql\")); return nil })",
			files: root, want: "which walks over SQL files from a folder that it does not name"},
		{name: "over the SQL files of a file system that a variable holds", imports: []string{`"io/fs"`, `"os"`, `"strings"`}, body: "tree := os.DirFS(root); fs.WalkDir(tree, \".\", func(p string, _ fs.DirEntry, _ error) error { println(strings.HasSuffix(p, \".sql\")); return nil })",
			files: root, want: "which walks over SQL files from a folder that it does not name"},
		{name: "over the SQL files of every folder, by a pattern", imports: join, body: "filepath.Glob(\"../../*/*/*/*.sql\")", want: "which walks over SQL files from a folder that it does not name"},
		{name: "over the files of another kind", imports: join, body: "filepath.WalkDir(root, func(p string, _ fs.DirEntry, _ error) error { println(filepath.Ext(p) == \".go\"); return nil })", files: root},
		{name: "over the SQL files of a folder of its own", imports: join, body: "filepath.WalkDir(\"testdata\", func(p string, _ fs.DirEntry, _ error) error { println(filepath.Ext(p) == \".sql\"); return nil })"},
		{name: "over the SQL files beside it", imports: join, body: "filepath.WalkDir(\".\", func(p string, _ fs.DirEntry, _ error) error { println(filepath.Ext(p) == \".sql\"); return nil })"},
		{name: "over the SQL files that the test holds", imports: []string{`"io/fs"`, `"strings"`}, body: "fs.WalkDir(files, \".\", func(p string, _ fs.DirEntry, _ error) error { println(strings.HasSuffix(p, \".sql\")); return nil })",
			files: map[string]string{"e2e/a/files_test.go": "package a\n\nimport \"embed\"\n\n//go:embed testdata\nvar files embed.FS\n", "e2e/a/testdata/ask.sql": "SELECT 1 FROM slots"}},
	})
}

// A fixture that the change leaves as it is uses tables too: for a test whose code opens
// it by itself, or hands its name to the code that sets a database up. What that code
// applies for every test tells none from another.
func TestAnOldRecordRunsForAFixtureThatItsCodeApplies(t *testing.T) {
	t.Parallel()
	const (
		asks  = "INSERT INTO tasks VALUES (1);\n"
		opens = "may open db/fixtures/demo.sql, " + namesTasks
		hands = "which may hand db/fixtures/demo.sql, " + namesTasks + ", to the code that sets a database up"
	)
	fixtures := map[string]string{"db/fixtures/demo.sql": asks, "db/fixtures/more.sql": "INSERT INTO slots VALUES (1);\n"}
	kit := alongside(fixtures, "libs/pkg/dbtest/dbtest.go", "package dbtest\n\nimport (\n\t\"os\"\n\t\"path/filepath\"\n)\n\nvar root = os.Getenv(\"ROOT\")\n\n"+
		"func Open() { filepath.Glob(filepath.Join(root, \"db\", \"fixtures\", \"*.sql\")) }\n\nfunc Load(name string) { os.ReadFile(filepath.Join(root, \"db\", \"fixtures\", name+\".sql\")) }\n")
	read, join, calls := []string{`"os"`}, []string{`"path/filepath"`}, []string{`"` + mp + `libs/pkg/dbtest"`}
	holdAll(t, []oldUse{
		{name: "by its path", imports: read, body: "os.ReadFile(\"../../db/fixtures/demo.sql\")", files: fixtures, want: opens},
		{name: "by the path to another", imports: read, body: "os.ReadFile(\"../../db/fixtures/more.sql\")", files: fixtures},
		{name: "by a name that is put in", imports: read, body: "os.ReadFile(\"../../db/fixtures/\" + t.Name() + \".sql\")", files: fixtures, want: opens},
		{name: "with all others", imports: join, body: "filepath.Glob(filepath.Join(\"..\", \"..\", \"db\", \"fixtures\", \"*.sql\"))", files: fixtures, want: opens},
		{name: "by a function of the setup that gets its name", imports: calls, body: "dbtest.Load(\"demo\")", files: kit, edit: ran("Load"), want: hands},
		{name: "by a function of the setup that gets a constant", imports: calls, body: "dbtest.Load(demo)", files: alongside(kit, "e2e/a/demo_test.go", "package a\n\nconst demo = \"demo\"\n"), edit: ran("Load"), want: hands},
		{name: "by a function of the setup that gets the name of another", imports: calls, body: "dbtest.Load(\"more\")", files: kit, edit: ran("Load")},
		{name: "by a function of the setup that applies all", imports: calls, body: "dbtest.Open()", files: kit, edit: ran("Open")},
		{name: "a word of its name", body: "println(\"demo\")", files: kit},
		{name: "one of another database", imports: read, body: "os.ReadFile(\"../../db/fixtures/main/demo.sql\")", files: map[string]string{"db/fixtures/main/demo.sql": "INSERT INTO users VALUES (1);\n"},
			change: map[string]string{"db/accounts/team/2.sql": "ALTER TABLE users ADD COLUMN note text;\n"}, edit: func(in *testimpact.Input) {
				in.Config = kindsConfig(t)
				in.Map.Catalogs = map[string]*testimpact.Catalog{"accounts": {Tables: []string{"public.users"}}}
			}},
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
		{name: "a view whose name stands in quotes", body: "_ = `SELECT 1 FROM \"Late\"`", landed: map[string]string{late: "CREATE VIEW \"Late\" AS SELECT id FROM tasks;\n"}, want: "public.Late"},
		{name: "a policy that reads it", body: "_ = \"SELECT 1 FROM slots\"", landed: map[string]string{late: "CREATE POLICY late ON slots USING (EXISTS (SELECT 1 FROM tasks));\n"}, want: "public.slots"},
		{name: "a policy that is altered to read it", body: "_ = \"SELECT 1 FROM slots\"", landed: map[string]string{late: "ALTER POLICY late ON slots USING (EXISTS (SELECT 1 FROM tasks));\n"}, want: "public.slots"},
		{name: "a policy that reads another table", body: "_ = \"SELECT 1 FROM slots\"", landed: map[string]string{late: "CREATE POLICY late ON slots USING (EXISTS (SELECT 1 FROM audit));\n"}},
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
