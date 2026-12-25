// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// oldUse is a plan for one test, TestOld of e2e/a, whose record is older than
// the code it runs: it executed libs/p/p.go F, which a landing changed.
type oldUse struct {
	name string
	// imports are the paths TestOld's file imports, and body is what TestOld
	// does.
	imports []string
	body    string
	// files are the other files of the tree, landed those that came or changed
	// since the map's commit, and change those of the change: where it names
	// none, a migration that touches the table tasks.
	files, landed, change map[string]string
	// use is what the record says TestOld used of its database.
	use *testimpact.DBUse
	// edit changes the input before it is planned.
	edit func(in *testimpact.Input)
	// want is a part of the reason for which TestOld runs; "" where the plan
	// leaves it out.
	want string
}

const (
	touchesTasks = "ALTER TABLE tasks ADD COLUMN note text;\n"
	oldMigration = "db/migrations/team/2.sql"
	namesTasks   = "which names the table public.tasks"
	handsTasks   = "which may hand the name of the table public.tasks to the code that sets a database up"
	pgxPath      = "github.com/jackc/pgx/v5"
)

// oldCatalog is the catalog of these tests:
//
//	accounts <- tasks <- notes   foreign keys
//	open_tasks                   a view on tasks
//	tasks                        its default reads the sequence task_numbers
//	holds                        a column of the type hold_state; its trigger
//	                             holds_guard writes audit
//	watched                      its trigger runs statements it builds
//	slots                        slots_old is a partition of it,
//	                             slot_numbers numbers its rows, and its
//	                             trigger slots_guard asks for a right to it
func oldCatalog() *testimpact.Catalog {
	return &testimpact.Catalog{
		Tables:    []string{"other.plans", "public.accounts", "public.audit", "public.holds", "public.notes", "public.slots", "public.slots_old", "public.tasks", "public.tâches", "public.watched"},
		Views:     []string{"public.open_tasks"},
		Sequences: []string{"public.slot_numbers", "public.task_numbers"},
		Types:     []string{"public.hold_state"},
		Functions: map[string][]string{
			"public.asks":          {"SELECT has_table_privilege(current_user, 'slots'::text, 'select') AND has_table_privilege(session_user, 'slots', 'select')"},
			"public.asks_any":      {"SELECT has_table_privilege($1, 'select')"},
			"public.asks_named":    {"SELECT has_table_privilege('slots', wanted, 'select')"},
			"public.breaks":        {"BEGIN RAISE 'it; END"},
			"public.casts":         {"SELECT CAST('slots' AS regclass) IS NOT NULL"},
			"public.casts_any":     {"SELECT $1::regclass IS NOT NULL"},
			"public.casts_first":   {"SELECT regclass 'slots' IS NOT NULL"},
			"public.finds":         {"SELECT to_regclass('slots') IS NOT NULL"},
			"public.quotes":        {"SELECT count(*) FROM \"pg_class\""},
			"public.slots_guard":   {"BEGIN PERFORM has_table_privilege(tg_relid, 'select'); RETURN NEW; END"},
			"public.counts":        {"SELECT count(*) FROM pg_class"},
			"public.kinds":         {"SELECT 'r' FROM pg_class"},
			"public.numbers":       {"BEGIN PERFORM nextval($1); END"},
			"public.slots_there":   {"SELECT 'slots'::regclass IS NOT NULL"},
			"public.close_tasks":   {"BEGIN UPDATE tasks SET state = 'closed'; END"},
			"public.holds_guard":   {"BEGIN INSERT INTO audit VALUES (1); RETURN NEW; END"},
			"public.may_read":      {"BEGIN RETURN has_table_privilege('slots', 'select'); END"},
			"public.purge":         {"BEGIN DELETE FROM accounts WHERE id = $1; END"},
			"public.rows_of":       {"BEGIN RETURN QUERY EXECUTE 'SELECT 1 FROM ' || $1; END"},
			"public.watched_guard": {"BEGIN EXECUTE 'INSERT INTO ' || tg_argv[0] || ' VALUES (1)'; RETURN NEW; END"},
		},
		Indexes:     map[string]string{"public.tasks_by_state": "public.tasks", "public.slots_pkey": "public.slots"},
		ForeignKeys: [][2]string{{"public.notes", "public.tasks"}, {"public.tasks", "public.accounts"}, {"other.plans", "public.tasks"}},
		Depends: [][2]string{
			{"view public.open_tasks", "table public.tasks"},
			{"table public.tasks", "sequence public.task_numbers"},
			{"table public.holds", "type public.hold_state"},
			{"table public.holds", "function public.holds_guard"},
			{"table public.slots", "function public.may_read"},
			{"table public.slots", "function public.slots_guard"},
			{"table public.slots_old", "table public.slots"},
			{"sequence public.slot_numbers", "table public.slots"},
			{"table public.watched", "function public.watched_guard"},
		},
	}
}

// input returns the input of the plan.
func (c oldUse) input(t *testing.T) testimpact.Input {
	t.Helper()
	test := "package a\n\nimport (\n\t\"testing\"\n"
	for _, path := range c.imports {
		test += "\t" + path + "\n"
	}
	test += ")\n\nfunc TestOld(t *testing.T) {\n" + c.body + "\n}\n"
	old := map[string]string{"e2e/a/a_test.go": test, "libs/p/p.go": "package p\n\nfunc F() int { return 1 }\n"}
	maps.Copy(old, c.files)
	updated := maps.Clone(old)
	updated["libs/p/p.go"] = "package p\n\nfunc F() int { return 2 }\n"
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestOld", Passed: true, Millis: 10, DB: c.use}, Funcs: []string{"libs/p/p.go#F"}},
	}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}})
	m.SetLinked(map[string][]string{"e2e/a": {pgxPath, "example.org/kept"}})
	m.Catalog = oldCatalog()
	in := testimpact.Input{
		Config: exampleConfig(t), Map: m, Tests: map[string][]string{"e2e/a": {"TestOld"}},
		Since: []testimpact.Change{{Path: "libs/p/p.go", Status: 'M'}},
	}
	for _, file := range slices.Sorted(maps.Keys(c.landed)) {
		status := byte('A')
		if _, ok := old[file]; ok {
			status = 'M'
		}
		updated[file] = c.landed[file]
		in.Since = append(in.Since, testimpact.Change{Path: file, Status: status})
	}
	change := c.change
	if change == nil {
		change = map[string]string{oldMigration: touchesTasks}
	}
	base, twice := maps.Clone(updated), false
	for _, file := range slices.Sorted(maps.Keys(change)) {
		status := byte('A')
		if _, ok := old[file]; ok {
			status = 'M'
		}
		_, landed := c.landed[file]
		twice, updated[file] = twice || landed, change[file]
		in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: status})
	}
	in.Source = source{old: old, updated: updated}
	if twice {
		in.Source = baseSource{source: source{old: old, updated: updated}, base: base}
	}
	if c.edit != nil {
		c.edit(&in)
	}
	return in
}

// holds plans, and holds the reason of TestOld against what the case wants.
func (c oldUse) holds(t *testing.T) {
	t.Helper()
	plan := selectPlan(t, c.input(t))
	reason := ""
	for _, pick := range plan.Picks {
		if pick.Name == "TestOld" {
			reason = pick.Reason
		}
	}
	const older = "its record is older than the code it runs ("
	switch {
	case plan.Mode == testimpact.ModeFull:
		t.Fatalf("the plan runs every test: %q", plan.Full)
	case c.want == "" && reason != "":
		t.Errorf("runs, want it left out: %s", reason)
	case c.want != "" && reason == "":
		t.Errorf("is left out, want it to run for %q", c.want)
	case c.want != "" && (!strings.HasPrefix(reason, older) || !strings.Contains(reason, c.want)):
		t.Errorf("runs for %q, want the reason of an old record that holds %q", reason, c.want)
	}
	in := c.input(t)
	in.Levels = testimpact.Levels{Stale: "came"}
	for _, pick := range selectPlan(t, in).Picks {
		if !slices.ContainsFunc(plan.Picks, func(p testimpact.Pick) bool { return p.Package == pick.Package && p.Name == pick.Name }) {
			t.Errorf("at the level stale=came %s %s runs, which the widest level leaves out: %s", pick.Package, pick.Name, pick.Reason)
		}
	}
}

func holdAll(t *testing.T, cases []oldUse) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			c.holds(t)
		})
	}
}

// alongside returns the files with more of them, each a path and its text.
func alongside(files map[string]string, more ...string) map[string]string {
	out := maps.Clone(files)
	for i := 0; i < len(more); i += 2 {
		out[more[i]] = more[i+1]
	}
	return out
}

// store is a package whose functions send statements: reads one that names
// tasks, rests one that names slots.
const (
	storePath = `"` + mp + `libs/store"`
	storeFile = "libs/store/store.go"
	readsIt   = "func Reads() string { return \"SELECT id FROM tasks\" }\n"
	restsIt   = "func Rests() string { return \"SELECT id FROM slots\" }\n"
	rowsAll   = "type Rows struct{}\n\nfunc (Rows) All() string { return \"SELECT id FROM tasks\" }\n"
)

// A test with an old record runs for a migration where the code of the tree
// under test comes, by name, to one that uses what the migration touches,
// however that code came to it: a landing may have led the test there without
// a line of its own that names the table.
func TestAnOldRecordRunsForAMigrationThatItsCodeCanComeTo(t *testing.T) {
	t.Parallel()
	store := func(text string) map[string]string {
		return map[string]string{storeFile: "package store\n\n" + text}
	}
	tree := map[string]string{"db/embed.go": "package db\n\nimport \"embed\"\n\n//go:embed migrations\nvar Tree embed.FS\n", "db/migrations/team/0.sql": "INSERT INTO slots VALUES (1);\n"}
	holdAll(t, []oldUse{
		{name: "in the test itself", body: "_ = \"SELECT id FROM tasks\"", want: "e2e/a/a_test.go TestOld, " + namesTasks},
		{name: "nowhere", body: "_ = \"SELECT id FROM slots\""},
		{name: "in the test itself, beside a table to whose rows its own refer", body: "_ = \"SELECT 1 FROM accounts JOIN tasks ON true\"", want: "e2e/a/a_test.go TestOld, " + namesTasks},
		{name: "in a function of another file of the package", body: "help()", files: map[string]string{"e2e/a/help_test.go": "package a\n\nfunc help() { _ = \"DELETE FROM tasks\" }\n"}, want: "e2e/a/help_test.go help, " + namesTasks},
		{name: "in a function of the package itself", body: "help()", files: map[string]string{"e2e/a/help.go": "package a\n\nfunc help() { _ = \"DELETE FROM tasks\" }\n"}, want: "e2e/a/help.go help, " + namesTasks},
		{name: "in a function that the test does not name", body: "", files: map[string]string{"e2e/a/help_test.go": "package a\n\nfunc help() { _ = \"DELETE FROM tasks\" }\n"}},
		{name: "in another test", body: "", files: map[string]string{"e2e/a/more_test.go": "package a\n\nimport \"testing\"\n\nfunc TestMore(t *testing.T) { _ = \"DELETE FROM tasks\" }\n"}},
		{name: "in the test files of another package", imports: []string{storePath}, body: "store.Rests()", files: alongside(store(restsIt), "libs/store/store_test.go", "package store\n\nfunc init() { println(\"SELECT id FROM tasks\") }\n")},
		{name: "in TestMain", body: "", files: map[string]string{"e2e/a/main_test.go": "package a\n\nimport \"testing\"\n\nfunc TestMain(m *testing.M) { _ = \"DELETE FROM tasks\"; m.Run() }\n"}, want: "e2e/a/main_test.go TestMain, " + namesTasks},
		{name: "in the package that the external test package tests", files: map[string]string{
			"e2e/a/a_test.go": "package a_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/e2e/a\"\n)\n\nfunc TestOld(t *testing.T) { a.Help() }\n",
			"e2e/a/a.go":      "package a\n\nfunc Help() { _ = \"DELETE FROM tasks\" }\n",
		}, want: "e2e/a/a.go Help, " + namesTasks},
		{name: "in what the package's own test files give its external ones", files: map[string]string{
			"e2e/a/a_test.go":      "package a_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/e2e/a\"\n)\n\nfunc TestOld(t *testing.T) { a.Help() }\n",
			"e2e/a/a.go":           "package a\n",
			"e2e/a/export_test.go": "package a\n\nfunc Help() { _ = \"DELETE FROM tasks\" }\n",
		}, want: "e2e/a/export_test.go Help, " + namesTasks},

		{name: "in a function of another package", imports: []string{storePath}, body: "store.Reads()", files: store(readsIt + restsIt), want: storeFile + " Reads, " + namesTasks},
		{name: "in one beside the function that the test calls", imports: []string{storePath}, body: "store.Rests()", files: store(readsIt + restsIt)},
		{name: "by a package's other name", imports: []string{"rows " + storePath}, body: "rows.Reads()", files: store(readsIt), want: namesTasks},
		{name: "by an import with a dot", imports: []string{". " + storePath}, body: "Reads()", files: store(readsIt), want: namesTasks},
		{name: "by a package named otherwise than its folder", imports: []string{storePath}, body: "keep.Reads()", files: map[string]string{storeFile: "package keep\n\n" + readsIt, "libs/store/a_test.go": "package keep_test\n"}, want: namesTasks},
		{name: "through a function that calls it", imports: []string{storePath}, body: "store.Runs()", files: store("func Runs() { Reads() }\n\n" + readsIt), want: namesTasks},
		{name: "by a name that a constant holds", imports: []string{storePath}, body: "_ = \"SELECT id FROM \" + store.Table", files: store("const Table = \"tasks\"\n"), want: "e2e/a/a_test.go TestOld, which has a statement that takes a name when it is made (FROM {})"},
		{name: "behind a flag that is off", imports: []string{storePath}, body: "if store.Reading { store.Reads() }", files: store("const Reading = false\n\n" + readsIt), want: namesTasks},
		{name: "through a function handed on", imports: []string{storePath}, body: "run(store.Reads)", files: alongside(store(readsIt), "e2e/a/run_test.go", "package a\n\nfunc run(f func() string) { f() }\n"), want: namesTasks},
		{name: "in an exported method of a type", imports: []string{storePath}, body: "var _ any = store.Rows{}", files: store("type Rows struct{}\n\nfunc (*Rows) All() string { return \"SELECT id FROM tasks\" }\n"), want: storeFile + " Rows.All, " + namesTasks},
		{name: "in a method of a type that a function makes", imports: []string{storePath}, body: "store.New()", files: store("type rows struct{}\n\nfunc New() any { return rows{} }\n\nfunc (rows) All() string { return \"SELECT id FROM tasks\" }\n"), want: namesTasks},
		{name: "in a method of a type that another holds", imports: []string{storePath}, body: "var _ store.World", files: store("type World struct{ Rows }\n\ntype Rows struct{}\n\nfunc (Rows) All() string { return \"SELECT id FROM tasks\" }\n"), want: namesTasks},
		{name: "in a method of a generic type", imports: []string{storePath}, body: "var _ store.Rows[int]", files: store("type Rows[T any] struct{ of T }\n\nfunc (r *Rows[T]) All() string { return \"SELECT id FROM tasks\" }\n"), want: namesTasks},
		{name: "in a method of a type that a function is made for", imports: []string{storePath}, body: "run[store.Rows]()", files: alongside(store(rowsAll), "e2e/a/run_test.go", "package a\n\nfunc run[T any]() {}\n"), want: namesTasks},
		{name: "in a method of one of two types that a function is made for", imports: []string{storePath}, body: "run[int, store.Rows]()", files: alongside(store(rowsAll), "e2e/a/run_test.go", "package a\n\nfunc run[T, U any]() {}\n"), want: namesTasks},
		{name: "in a method of a type that a function in the test takes", imports: []string{storePath}, body: "_ = func(rows store.Rows) {}", files: store(rowsAll), want: namesTasks},
		{name: "in a method of a type that a function takes where it is called", imports: []string{storePath}, body: "func(rows ...store.Rows) {}()", files: store(rowsAll), want: namesTasks},
		{name: "in a function that another gives", imports: []string{storePath}, body: "store.Get()()", files: store("func Get() func() string { return Reads }\n\n" + readsIt), want: namesTasks},
		{name: "in an unexported method that the package calls by its name", imports: []string{storePath}, body: "store.Run(nil)", files: store("type reader interface{ read() string }\n\ntype Rows struct{}\n\nfunc (Rows) read() string { return \"SELECT id FROM tasks\" }\n\nfunc Run(r reader) { r.read() }\n"), want: namesTasks},
		{name: "in an unexported method that nothing calls", imports: []string{storePath}, body: "var _ store.Rows", files: store("type Rows struct{}\n\nfunc (Rows) read() string { return \"SELECT id FROM tasks\" }\n")},
		{name: "in a line that holds a type to an interface, beside a loop that names nothing", imports: []string{storePath}, body: "store.Loops()", files: store("var _ any = Rows{}\n\nfunc Loops() {\n\tfor _, x := range []int{1} {\n\t\tprintln(x)\n\t}\n}\n\n" + rowsAll)},
		{name: "in a constant", imports: []string{storePath}, body: "_ = store.Text", files: store("const Text = \"SELECT id FROM tasks\"\n"), want: storeFile + " Text, " + namesTasks},
		{name: "in a constant that repeats the line above", imports: []string{storePath}, body: "_ = store.Second", files: store("const (\n\tFirst = \"SELECT id FROM tasks\"\n\tSecond\n)\n"), want: namesTasks},
		{name: "in the constant above the one that it names", imports: []string{storePath}, body: "_ = store.Second", files: store("const (\n\tFirst  = \"SELECT id FROM tasks\"\n\tSecond = \"SELECT id FROM slots\"\n)\n")},
		{name: "in the variable above the one that it names", imports: []string{storePath}, body: "_ = store.Second", files: store("var (\n\tFirst  = \"SELECT id FROM tasks\"\n\tSecond string\n)\n")},
		{name: "in a table of functions", imports: []string{storePath}, body: "store.Do(\"reads\")", files: store("var does = map[string]func() string{\"reads\": Reads}\n\nfunc Do(name string) { does[name]() }\n\n" + readsIt), want: namesTasks},
		{name: "in an exported method that the package calls by its name, of a type that the test does not come to", imports: []string{storePath}, body: "store.Run(nil)", files: store("type Rows struct{}\n\nfunc (Rows) All() string { return \"SELECT id FROM tasks\" }\n\nfunc Run(r interface{ All() string }) { r.All() }\n")},
		{name: "in a script that is embedded", imports: []string{storePath}, body: "_ = store.Text", files: alongside(store("import _ \"embed\"\n\n//go:embed page.js\nvar Text string\n"), "libs/store/page.js", "import list from tasks;\n")},
		{name: "in the migrations that a variable embeds", imports: []string{`"` + mp + `db"`}, body: "_ = db.Tree", files: tree, want: "db/embed.go Tree, which embeds " + oldMigration},
		{name: "in the migrations that a variable embeds, where the config names all that reads them", imports: []string{`"` + mp + `db"`}, body: "_ = db.Tree", files: tree, edit: func(in *testimpact.Input) { in.Config.Database.FilesMap.Exclusive = true }},
		{name: "in the fixtures that a variable embeds", imports: []string{`"` + mp + `db"`}, body: "_ = db.Tree", files: map[string]string{"db/embed.go": "package db\n\nimport \"embed\"\n\n//go:embed fixtures\nvar Tree embed.FS\n", "db/fixtures/demo.sql": "INSERT INTO tasks VALUES (1);\n"}, want: "db/embed.go Tree, which embeds db/fixtures/demo.sql, " + namesTasks},
		{name: "in a file that is embedded", imports: []string{storePath}, body: "_ = store.Text", files: alongside(store("import _ \"embed\"\n\n//go:embed sql/*.sql\nvar Text string\n"), "libs/store/sql/ask.sql", "SELECT id\nFROM tasks;\n"), want: namesTasks},
		{name: "in a file beside the code that embeds it", imports: []string{storePath}, body: "_ = store.Text", files: alongside(store("import _ \"embed\"\n\n//go:embed ask.sql\nvar Text string\n"), "libs/store/ask.sql", "SELECT id FROM tasks;\n"), want: namesTasks},
		{name: "in a file that lies beside one that is embedded", imports: []string{storePath}, body: "_ = store.Text", files: alongside(store("import _ \"embed\"\n\n//go:embed sql/ask.sql\nvar Text string\n"), "libs/store/sql/ask.sql", "SELECT id FROM slots;\n", "libs/store/sql/other.sql", "SELECT id FROM tasks;\n")},
		{name: "in a file at the root with the name of one that is embedded", imports: []string{storePath}, body: "_ = store.Text", files: alongside(store("import _ \"embed\"\n\n//go:embed ask.sql\nvar Text string\n"), "libs/store/ask.sql", "SELECT id FROM slots;\n", "ask.sql", "SELECT id FROM tasks;\n")},
		{name: "in a typed query", imports: []string{`"` + mp + `libs/team/store/gen"`}, body: "gen.New(nil).ListTasks(t.Context())", files: map[string]string{"libs/team/store/queries/tasks.sql": "-- name: ListTasks :many\nSELECT id FROM tasks;\n\n-- name: ListSlots :many\nSELECT id FROM slots;\n"}, want: "libs/team/store/queries/tasks.sql ListTasks, " + namesTasks},
		{name: "in a typed query beside the one that the test sends", imports: []string{`"` + mp + `libs/team/store/gen"`}, body: "gen.New(nil).ListSlots(t.Context())", files: map[string]string{"libs/team/store/queries/tasks.sql": "-- name: ListTasks :many\nSELECT id FROM tasks;\n\n-- name: ListSlots :many\nSELECT id FROM slots;\n"}},
		{name: "in a typed query beside the one that the test sends, where the tree holds what sqlc wrote", imports: []string{`"` + mp + `libs/team/store/gen"`}, body: "gen.New(nil).ListSlots(t.Context())", files: map[string]string{
			"libs/team/store/queries/tasks.sql": "-- name: ListTasks :many\nSELECT id FROM tasks;\n\n-- name: ListSlots :many\nSELECT id FROM slots;\n",
			"libs/team/store/gen/tasks.sql.go":  "// Code generated by sqlc. DO NOT EDIT.\n\npackage gen\n\ntype Queries struct{}\n\nfunc New(any) *Queries { return nil }\n\nfunc (*Queries) ListTasks(any) { println(\"SELECT id FROM tasks\") }\n\nfunc (*Queries) ListSlots(any) { println(\"SELECT id FROM slots\") }\n",
		}},
		{name: "in code of a proto file", imports: []string{`"` + mp + `libs/team/api/gen/v1"`}, body: "_ = v1.Raw", files: map[string]string{"libs/team/api/gen/v1/a.pb.go": "// Code generated by protoc-gen-go. DO NOT EDIT.\n\npackage v1\n\nconst Raw = \"a reading from tasks\"\n"}},
		{name: "in a query that a config of sqlc names, beside another file", imports: []string{`"` + mp + `libs/more/store/db"`}, body: "db.New(nil).ListTasks(t.Context())", files: map[string]string{
			"libs/more/store/sqlc.yaml":   "version: \"2\"\nsql:\n  - engine: postgresql\n    schema: schema.sql\n    queries: queries.sql\n    gen:\n      go:\n        package: db\n        out: db\n",
			"libs/more/store/queries.sql": "-- name: ListTasks :many\nSELECT id FROM slots;\n",
			"libs/more/store/other.sql":   "-- name: ListTasks :many\nSELECT id FROM tasks;\n",
		}},
		{name: "in code of sqlc whose queries the tree does not show", imports: []string{storePath}, body: "store.Reads()", files: map[string]string{storeFile: "// Code generated by sqlc. DO NOT EDIT.\n\npackage store\n\n" + readsIt}, want: namesTasks},
		{name: "in code beside what sqlc wrote", imports: []string{`"` + mp + `libs/team/store/gen"`}, body: "gen.More()", files: map[string]string{
			"libs/team/store/queries/tasks.sql": "-- name: ListSlots :many\nSELECT id FROM slots;\n",
			"libs/team/store/gen/more.go":       "package gen\n\nfunc More() string { return \"SELECT id FROM tasks\" }\n",
		}, want: namesTasks},
		{name: "in code of a proto file that lies with other code", imports: []string{`"` + mp + `libs/api"`}, body: "_ = api.Raw", files: map[string]string{"libs/api/a.pb.go": "// Code generated by protoc-gen-go. DO NOT EDIT.\n\npackage api\n\nconst Raw = \"a reading from tasks\"\n"}},
		{name: "in a query that a config of sqlc names", imports: []string{`"` + mp + `libs/more/store/db"`}, body: "db.New(nil).ListTasks(t.Context())", files: map[string]string{
			"libs/more/store/sqlc.yaml":   "version: \"2\"\nsql:\n  - engine: postgresql\n    schema: schema.sql\n    queries: queries.sql\n    gen:\n      go:\n        package: db\n        out: db\n",
			"libs/more/store/queries.sql": "-- name: ListTasks :many\nSELECT id FROM tasks;\n",
		}, want: "libs/more/store/queries.sql ListTasks, " + namesTasks},
		{name: "in a file of queries that the test reads itself", imports: []string{`"os"`}, body: "os.ReadFile(\"../../libs/team/store/queries/tasks.sql\")", files: map[string]string{"libs/team/store/queries/tasks.sql": "-- name: ListTasks :many\nSELECT id FROM tasks;\n"}, want: "e2e/a/a_test.go TestOld, " + namesTasks},

		// Start code puts away what it names, and who names the place takes it
		// out again.
		{name: "in what an init function puts away", imports: []string{storePath}, body: "store.Do()", files: store("var does []func() string\n\nfunc init() { does = append(does, Reads) }\n\nfunc Do() { does[0]() }\n\n" + readsIt), want: namesTasks},
		{name: "in what an init function puts away with another package", imports: []string{storePath, `"` + mp + `libs/reg"`}, body: "reg.Do(); store.Rests()", files: alongside(store("import \""+mp+"libs/reg\"\n\nfunc init() { reg.Add(Reads) }\n\n"+readsIt+restsIt), "libs/reg/reg.go", "package reg\n\nvar does []func() string\n\nfunc Add(f func() string) { does = append(does, f) }\n\nfunc Do() { does[0]() }\n"), want: namesTasks},
		{name: "in what an init function puts away with a method", imports: []string{storePath, `"` + mp + `libs/reg"`}, body: "reg.Do(); store.Rests()", files: alongside(store("import \""+mp+"libs/reg\"\n\nfunc init() { reg.Set{}.Add(Reads) }\n\n"+readsIt+restsIt), "libs/reg/reg.go", "package reg\n\nvar does []func() string\n\ntype Set struct{}\n\nfunc (Set) Add(f func() string) { does = append(does, f) }\n\nfunc Do() { does[0]() }\n"), want: namesTasks},
		{name: "in what an init function puts away and the test does not take", imports: []string{storePath}, body: "store.Rests()", files: store("var does []func() string\n\nfunc init() { does = append(does, Reads) }\n\nfunc Do() { does[0]() }\n\n" + readsIt + restsIt)},
		{name: "in what the initialiser of a variable puts away", imports: []string{storePath}, body: "store.Do()", files: store("var does []func() string\n\nvar _ = add(Reads)\n\nfunc add(f func() string) bool { does = append(does, f); return true }\n\nfunc Do() { does[0]() }\n\n" + readsIt), want: namesTasks},
		{name: "in what start code hands to code outside the workspace", imports: []string{storePath}, body: "store.Rests()", files: store("import \"example.org/kept\"\n\nfunc init() { kept.Handle(\"/\", Reads) }\n\n" + readsIt + restsIt), want: namesTasks},
		{name: "in what start code hands to a value from outside the workspace", imports: []string{storePath}, body: "store.Rests()", files: store("import \"example.org/kept\"\n\nfunc init() { mux := kept.New(); mux.Handle(\"/\", Reads) }\n\n" + readsIt + restsIt), want: namesTasks},
		{name: "in a function that a variable holds, and that opens a database", imports: []string{storePath}, body: "store.Rests()", files: store("import \"" + pgxPath + "\"\n\nvar Dial = func() { pgx.Connect(nil, \"\"); Reads() }\n\n" + readsIt + restsIt)},
		{name: "in a function that start code puts away, and that opens a database", imports: []string{storePath}, body: "store.Rests()", files: store("import \"" + pgxPath + "\"\n\nvar does []func()\n\nfunc init() { does = append(does, func() { dial(); Reads() }) }\n\nfunc dial() { pgx.Connect(nil, \"\") }\n\n" + readsIt + restsIt)},
		{name: "in a function that start code puts away by its name, and that opens a database", imports: []string{storePath}, body: "store.Rests()", files: store("import \"" + pgxPath + "\"\n\nvar does []func()\n\nfunc init() { does = append(does, both) }\n\nfunc both() { pgx.Connect(nil, \"\"); Reads() }\n\n" + readsIt + restsIt)},
		{name: "in start code that opens a database in a function called where it stands", imports: []string{storePath}, body: "store.Rests()", files: store("import \"" + pgxPath + "\"\n\nvar _ = func() bool { dial(); Reads(); return true }()\n\nfunc dial() { pgx.Connect(nil, \"\") }\n\n" + readsIt + restsIt), want: namesTasks},
		{name: "in start code that opens a database in a generic function", imports: []string{storePath}, body: "store.Rests()", files: store("import \"" + pgxPath + "\"\n\nvar _ = dial[int]()\n\nfunc dial[T any]() (t T) { pgx.Connect(nil, \"\"); Reads(); return }\n\n" + readsIt + restsIt), want: namesTasks},
		{name: "in start code that opens a database in a function of two types", imports: []string{storePath}, body: "store.Rests()", files: store("import \"" + pgxPath + "\"\n\nvar _ = dial[int, bool]()\n\nfunc dial[T, U any]() (t T) { pgx.Connect(nil, \"\"); Reads(); return }\n\n" + readsIt + restsIt), want: namesTasks},
		{name: "in a method of a value that start code makes, and that opens a database", imports: []string{storePath}, body: "store.Rests()", files: store("import \"" + pgxPath + "\"\n\nvar _ = open()\n\ntype World struct{}\n\nfunc open() *World { return &World{} }\n\nfunc (*World) Dial() { pgx.Connect(nil, \"\"); Reads() }\n\n" + readsIt + restsIt)},
		{name: "in a method that start code calls of a value that it hands on, and that opens a database", imports: []string{storePath}, body: "store.Rests()", files: store("import \"" + pgxPath + "\"\n\nfunc init() { run(&World{}) }\n\ntype World struct{}\n\nfunc run(w interface{ Dial() }) { w.Dial() }\n\nfunc (*World) Dial() { pgx.Connect(nil, \"\"); Reads() }\n\n" + readsIt + restsIt), want: namesTasks},
		{name: "in a method that start code calls of a variable, and that opens a database", imports: []string{storePath}, body: "store.Rests()", files: store("import \"" + pgxPath + "\"\n\nvar main World\n\nfunc init() { main.Dial() }\n\ntype World struct{}\n\nfunc (*World) Dial() { pgx.Connect(nil, \"\"); Reads() }\n\n" + readsIt + restsIt), want: namesTasks},
		{name: "in a function that a variable holds, and that start code calls to open a database", imports: []string{storePath}, body: "store.Rests()", files: store("import \"" + pgxPath + "\"\n\nvar dial = func() { pgx.Connect(nil, \"\"); Reads() }\n\nfunc init() { dial() }\n\n" + readsIt + restsIt), want: namesTasks},
		{name: "in a method that start code puts away, and that opens a database", imports: []string{storePath}, body: "store.Rests()", files: store("import \"" + pgxPath + "\"\n\nvar does []func()\n\nfunc init() { does = append(does, World{}.Dial) }\n\ntype World struct{}\n\nfunc (World) Dial() { pgx.Connect(nil, \"\"); Reads() }\n\n" + readsIt + restsIt)},
		{name: "in start code that calls itself", imports: []string{storePath}, body: "store.Rests()", files: store("func init() { walk(2) }\n\nfunc walk(n int) {\n\tif n > 0 {\n\t\twalk(n - 1)\n\t}\n}\n\n" + readsIt + restsIt)},
		{name: "in start code that opens a database", imports: []string{storePath}, body: "store.Rests()", files: store("import \"" + pgxPath + "\"\n\nfunc init() { conn, _ := pgx.Connect(nil, \"\"); conn.Exec(nil, Reads()) }\n\n" + readsIt + restsIt), want: namesTasks},
		{name: "in start code of the test files that opens a database", body: "", files: map[string]string{"e2e/a/start_test.go": "package a\n\nimport \"" + pgxPath + "\"\n\nfunc init() { conn, _ := pgx.Connect(nil, \"\"); conn.Exec(nil, \"DELETE FROM tasks\") }\n"}, want: "e2e/a/start_test.go init, " + namesTasks},
	})
}

// What a text names is read as a statement, and any other word is none.
func TestWhatTheTextsOfACodeName(t *testing.T) {
	t.Parallel()
	statement := func(names bool, texts ...string) []oldUse {
		var cases []oldUse
		for _, text := range texts {
			c := oldUse{name: text, body: "_ = `" + text + "`"}
			if names {
				c.want = namesTasks
			}
			cases = append(cases, c)
		}
		return cases
	}
	holdAll(t, slices.Concat(statement(true,
		"SELECT 1 FROM tasks", "select 1 from tasks", "SELECT 1 FROM public.tasks t", `SELECT 1 FROM "tasks"`, `SELECT 1 FROM "public"."tasks"`,
		"SELECT 1 FROM slots, tasks", "SELECT 1 FROM slots s, (VALUES (1), (2)) v(x), tasks", "SELECT 1 FROM slots JOIN tasks ON true",
		"SELECT 1 FROM slots WHERE id IN (SELECT id FROM tasks)", "INSERT INTO tasks (id) VALUES (1)", "INSERT INTO slots SELECT * FROM tasks",
		"UPDATE tasks SET state = 'x'", "UPDATE slots SET a = 1 FROM tasks", "DELETE FROM ONLY tasks", "DELETE FROM slots USING tasks",
		"TRUNCATE slots, tasks", "TRUNCATE TABLE slots, tasks CASCADE", "LOCK TABLE tasks", "COPY tasks FROM STDIN", "SELECT NULL::tasks",
		"SELECT nextval('tasks')", "DROP TABLE IF EXISTS tasks", "CREATE TRIGGER x AFTER INSERT ON tasks", "MERGE INTO slots USING tasks ON true",
		"SELECT 1 FROM (tasks JOIN slots ON true)", "SELECT 1 FROM -- all of the\ntasks", "SELECT 1 FROM /* all */ tasks", "SELECT 1 FROM/* all */tasks", "SELECT 1 FROM -- all /* of the\ntasks", "SELECT '--' FROM tasks", "tasks WHERE id = 1", ", tasks t", "JOIN slots ON tasks.id = slots.task", `."tasks" WHERE id = 1`,
		"DECLARE r SETOF tasks; BEGIN SELECT 1; END", "DECLARE r tasks%ROWTYPE; BEGIN SELECT 1; END",
	), statement(false,
		"tasks", "the tasks of a slot", "SELECT tasks FROM slots", "SELECT s.tasks FROM slots s", "SELECT f(1), tasks FROM slots", "id:tasks:update", "SELECT 'the tasks' FROM slots", "SELECT 'tasks of a slot' FROM slots", "SELECT 'slots, tasks' FROM slots", "SELECT id, tasks FROM slots", "INSERT INTO slots (tasks) VALUES (1)",
		"SELECT f(id, tasks) FROM slots", "UPDATE slots SET tasks = 1", "SELECT 1 FROM slots ORDER BY tasks", "SELECT 1 FROM other.slots", "SELECT 1 FROM tasks_archive", "SELECT 1 FROM tasks2", "SELECT 1 FROM slots -- not tasks",
	)))
}

// A statement in which something else stands in the place of a name may use
// any table.
func TestAStatementThatIsNotAllThereKeepsItsTest(t *testing.T) {
	t.Parallel()
	const taken = "which has a statement that takes a name when it is made"
	holdAll(t, []oldUse{
		{name: "put together", body: "x := \"slots\"; _ = \"SELECT 1 FROM \" + x", want: taken + " (FROM {})"},
		{name: "put together in small letters", body: "x := \"slots\"; _ = \"select 1 from \" + x + \" where true\"", want: taken},
		{name: "put together in small letters, by the word before", body: "x := \"slots\"; _ = \"select 1 from \" + x", want: taken},
		{name: "put together, beside a part of another", body: "x := \"slots\"; _ = \"SELECT 1 FROM \" + x; _ = \" WHERE id = 1\"", want: taken},
		{name: "put together in small letters, by the word after", body: "x := \"slots\"; _ = \"rows from \" + x + \" where true\"", want: taken},
		{name: "put together behind other words", body: "x := \"slots\"; _ = \"DROP TABLE IF EXISTS \" + x", want: taken + " (TABLE IF EXISTS {})"},
		{name: "put together with its schema", body: "x := \"public\"; _ = \"SELECT 1 FROM \" + x + \".tasks\"", want: namesTasks},
		{name: "another put together with its schema", body: "x := \"public\"; _ = \"SELECT 1 FROM \" + x + \".slots\""},
		{name: "put together of the words of a list", body: "x := \"slots\"; _ = []string{\"SELECT\", \"id\", \"FROM\", x}", want: taken + " (FROM)"},
		{name: "by a format", imports: []string{`"fmt"`}, body: "_ = fmt.Sprintf(\"SELECT 1 FROM %s WHERE id = %d\", \"slots\", 1)", want: taken + " (FROM {})"},
		{name: "by a format with a schema", imports: []string{`"fmt"`}, body: "_ = fmt.Sprintf(\"INSERT INTO public.%[1]s VALUES (1)\", \"slots\")", want: taken + " (INTO public.{})"},
		{name: "by strings.Join", imports: []string{`"strings"`}, body: "x := \"slots\"; _ = strings.Join([]string{\"DELETE FROM\", x}, \" \")", want: taken},
		{name: "by strings.ReplaceAll", imports: []string{`"strings"`}, body: "_ = strings.ReplaceAll(\"SELECT 1 FROM it\", \"it\", \"slots\")", want: taken},
		{name: "by a word in capitals that another function replaces", imports: []string{`"strings"`, storePath}, body: "x := \"slots\"; _ = strings.ReplaceAll(store.Text, \"TABLE_NAME\", x)", files: map[string]string{storeFile: "package store\n\nconst Text = \"SELECT 1 FROM TABLE_NAME\"\n"}, want: taken + " (what it puts in the place of TABLE_NAME)"},
		{name: "by another word in capitals that another function replaces", imports: []string{`"strings"`, storePath}, body: "x := \"slots\"; _ = strings.ReplaceAll(store.Text, \"HERE\", x)", files: map[string]string{storeFile: "package store\n\nconst Text = \"SELECT 1 FROM HERE\"\n"}, want: taken + " (what it puts in the place of HERE)"},
		{name: "by a word for a table that a replacer replaces", imports: []string{`"strings"`}, body: "x, q := \"slots\", \"SELECT 1 FROM\\ntable_name\"; _ = strings.NewReplacer(\"a\", x, \"table_name\", x).Replace(q)", want: taken + " (what it puts in the place of table_name)"},
		{name: "another word that is replaced", imports: []string{`"regexp"`, `"strings"`}, body: "x, q := \"a\", \"b\"; _ = regexp.MustCompile(\"c\").ReplaceAllString(q, x) + strings.ReplaceAll(q, \"-\", x) + strings.ReplaceAll(q, \"_\", x) + strings.ReplaceAll(q, \"word\", x) + strings.ReplaceAll(q, \"TABLE\", \"slots\")"},
		{name: "by a template", body: "_ = \"SELECT 1 FROM {{.Table}} WHERE true\"", want: taken},
		{name: "by a word in brackets", body: "_ = \"SELECT 1 FROM <table>\"", want: taken},
		{name: "by a word after a colon", body: "_ = \"SELECT 1 FROM :table\"", want: taken},
		{name: "by a word that stands for it", body: "_ = \"SELECT 1 FROM __table__\"", want: taken},
		{name: "by a variable of a shell", body: "_ = \"SELECT 1 FROM $table\"", want: taken},
		{name: "written in parts", imports: []string{`"strings"`}, body: "var b strings.Builder; b.WriteString(\"INSERT INTO \"); b.WriteString(\"slots\")", want: taken + " (INTO)"},
		{name: "written in parts that carry the space", imports: []string{`"strings"`}, body: "var b strings.Builder; b.WriteString(\"SELECT 1 FROM\"); b.WriteString(\" slots\")", want: taken + " (FROM)"},
		{name: "written in parts that carry the space, in small letters", imports: []string{`"strings"`}, body: "var b strings.Builder; b.WriteString(\"select 1 from\"); b.WriteString(\" slots\")", want: taken + " (from)"},
		{name: "copied into", body: "x := \"slots\"; _ = \"COPY \" + x + \" FROM STDIN\"", want: taken + " (COPY {})"},
		{name: "a function's, behind others", body: "x := \"f\"; _ = \"SELECT id, \" + x + \"(1) FROM slots\"", want: taken + " (id, {}()"},
		{name: "a part of a function's", body: "x := \"tasks\"; _ = \"SELECT close_\" + x + \"(1)\"", want: taken + " (SELECT close_{}()"},
		{name: "a word of a shell", body: "_ = \"select $(first) from slots\""},
		{name: "in the key of a new table", body: "x := \"slots\"; _ = \"CREATE TABLE a (id int PRIMARY KEY REFERENCES \" + x + \")\"", want: taken + " (REFERENCES {})"},
		{name: "in a second statement", body: "x := \"slots\"; _ = \"SELECT 1; UPDATE \" + x + \" SET a = 1\"", want: taken + " (UPDATE {})"},
		{name: "written in parts, behind a schema", imports: []string{`"strings"`}, body: "var b strings.Builder; b.WriteString(\"SELECT 1 FROM public.\"); b.WriteString(\"slots\")", want: taken + " (FROM public.)"},
		{name: "written in parts that carry the space, behind JOIN", imports: []string{`"strings"`}, body: "var b strings.Builder; b.WriteString(\"SELECT 1 FROM holds JOIN\"); b.WriteString(\" slots ON true\")", want: taken + " (JOIN)"},
		{name: "written in parts that carry the space, behind INTO", imports: []string{`"strings"`}, body: "var b strings.Builder; b.WriteString(\"INSERT INTO\"); b.WriteString(\" slots VALUES (1)\")", want: taken + " (INTO)"},
		{name: "a function's", body: "x := \"f\"; _ = \"SELECT \" + x + \"(1)\"", want: taken + " (SELECT {}()"},
		{name: "in a text of one word, from one text to the next", imports: []string{`"strings"`}, body: "var b strings.Builder; b.WriteString(\"SELECT id\\n\"); b.WriteString(\"FROM \"); b.WriteString(\"slots\")", want: taken + " (FROM)"},
		{name: "in small letters, from one text to the next", body: "x := \"slots\"; q := \"select id \"; q += \"from \" + x", want: taken + " (from {})"},
		{name: "in small letters, joined", body: "x := \"slots\"; q := \"select id from holds \"; q += \"left join \" + x", want: taken + " (join {})"},
		{name: "in small letters, on to the next text", body: "x := \"slots\"; q := \"update \" + x; q += \" set a = 1\"", want: taken + " (update {})"},
		{name: "a name of pgx", imports: []string{`"` + pgxPath + `"`}, body: "x := \"slots\"; _ = pgx.Identifier{x}", want: taken},
		{name: "a constant name of pgx", imports: []string{`"` + pgxPath + `"`}, body: "_ = pgx.Identifier{\"slots\"}"},
		{name: "a constant name of pgx that the migration touches", imports: []string{`"` + pgxPath + `"`}, body: "_ = pgx.Identifier{\"public\", \"tasks\"}", want: namesTasks},
		{name: "a constant name that pq copies into", imports: []string{`"github.com/lib/pq"`}, body: "_ = pq.CopyIn(\"tasks\", \"id\")", want: namesTasks},
		{name: "another that pq copies into", imports: []string{`"github.com/lib/pq"`}, body: "_ = pq.CopyIn(\"slots\", \"id\")"},
		{name: "a call of a function by itself", body: "_ = \"close_tasks()\"", want: "which names the function public.close_tasks"},

		// A part of the name shows which it may be.
		{name: "a name put together that can be the table's", body: "x := \"ks\"; _ = \"SELECT 1 FROM tas\" + x", want: namesTasks},
		{name: "a name put together that cannot", body: "x := \"ts\"; _ = \"SELECT 1 FROM slo\" + x"},
		{name: "a name put together that cannot, by its end", body: "x := \"ta\"; _ = \"SELECT 1 FROM \" + x + \"sk\""},
		{name: "a name put together of many parts", imports: []string{`"fmt"`}, body: "_ = fmt.Sprintf(\"SELECT 1 FROM t" + strings.Repeat("%s", 40) + "rows\")"},
		{name: "a statement put together of constants", body: "_ = \"SELECT 1 FROM \" + \"slots\""},
		{name: "a name put together of constants", body: "_ = \"SELECT 1 FROM slo\" + \"ts\""},

		{name: "a value in the place of a value", imports: []string{`"fmt"`}, body: "_ = fmt.Sprintf(\"SELECT %s FROM slots WHERE id = %d\", \"id\", 1)"},
		{name: "prose", imports: []string{`"fmt"`}, body: "_ = fmt.Sprintf(\"copied %s from %s into %s: update %s\", \"a\", \"b\", \"c\", \"d\")"},
		{name: "a word of SQL by itself", imports: []string{`"strings"`}, body: "strings.HasPrefix(\"\", \"FROM \")"},
		{name: "a word of SQL by itself, beside a statement that is all there", imports: []string{`"strings"`}, body: "strings.HasPrefix(\"SELECT 1 FROM slots\", \"FROM \")"},
		{name: "a line that copies a file into an image", body: "x := \"app\"; _ = \"COPY \" + x + \" /srv/\""},
		{name: "the words of SQL that a code compares", body: "for _, word := range []string{\"select\", \"from\"} { println(word) }"},
		{name: "the name of a command, in two words", body: "_ = \"DROP TABLE\""},
		{name: "a statement in the place of a table", body: "x := \"SELECT 1 FROM slots\"; _ = \"SELECT 1 FROM (\" + x + \") y\""},
		{name: "a word of SQL that something is said of", body: "println(\"no name after FROM: a stage needs one\")"},
		{name: "prose that ends with a word of SQL", body: "x := \"a\"; println(\"copied from \", x, \" where it lay\")"},
		{name: "the name of a command", body: "_ = \"UPDATE\""},
		{name: "a row lock", body: "x := \"1\"; _ = \"SELECT 1 FROM slots FOR UPDATE \" + x"},
	})
}

// What a code does with a database that no text shows keeps its test.
func TestWhatACodeDoesThatNoTextShowsKeepsItsTest(t *testing.T) {
	t.Parallel()
	const kept = `"example.org/kept"`
	// OpensSQL is a package that opens files below the folder of the test that
	// calls it.
	opensSQL := map[string]string{storeFile: "package store\n\nimport (\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc Run(name string) { os.ReadFile(name + \".sql\") }\n\n" +
		"func Each() { os.ReadDir(\"testdata\") }\n\nfunc Load(name string) { os.ReadFile(fmt.Sprintf(\"rows/%s.yaml\", name)) }\n\n" +
		"func Seed(name string) { os.ReadFile(\"testdata/\" + name + \"_rows.yaml\") }\n"}
	holdAll(t, []oldUse{
		{name: "it reads the catalog", body: "_ = \"SELECT relname FROM pg_class\"", want: "which reads the catalog (pg_class)"},
		{name: "it reads the information schema", body: "_ = \"SELECT 1 FROM information_schema.tables\"", want: "which reads the catalog (information_schema)"},
		{name: "it calls a function that builds its statements", body: "_ = \"SELECT 1 FROM rows_of('slots')\"", want: "which names the function public.rows_of"},
		{name: "it writes a table whose trigger builds its statements", body: "_ = \"INSERT INTO watched VALUES (1)\"", want: "which names the table public.watched"},
		{name: "it writes a table whose trigger asks for a right of a table it names", body: "_ = \"INSERT INTO slots VALUES (1)\""},
		{name: "it starts a program", imports: []string{`"os/exec"`}, body: "exec.Command(\"tool\").Run()", want: "which starts code of another binary (os/exec.Command)"},
		{name: "it starts a program that it puts together", imports: []string{`"os/exec"`}, body: "_ = exec.Cmd{Path: \"psql\"}", want: "which starts code of another binary (os/exec.Cmd)"},
		{name: "it starts a program by another name of the package", imports: []string{`run "os/exec"`}, body: "run.Command(\"psql\")", want: "which starts code of another binary (os/exec.Command)"},
		{name: "it starts a process", imports: []string{`"os"`}, body: "os.StartProcess(\"psql\", nil, nil)", want: "which starts code of another binary (os.StartProcess)"},
		{name: "it becomes another program", imports: []string{`"syscall"`}, body: "syscall.Exec(\"psql\", nil, nil)", want: "which starts code of another binary (syscall.Exec)"},
		{name: "a function of a name like that from outside", imports: []string{kept}, body: "kept.NamedExec(kept.Command{})"},
		{name: "it asks whether a program was found", imports: []string{`"os/exec"`}, body: "_ = exec.ErrNotFound"},
		{name: "it names a signal", imports: []string{`"syscall"`}, body: "_ = syscall.SIGTERM"},
		{name: "it loads code", imports: []string{`"plugin"`}, body: "plugin.Open(\"rows.so\")", want: "which starts code of another binary (plugin.Open)"},
		{name: "a library makes its statements", imports: []string{`"gorm.io/gorm"`}, body: "gorm.Open(nil)", want: "which has gorm.io/gorm make its statements"},
		{name: "a library that no recorded binary linked", imports: []string{`"example.org/fresh"`}, body: "fresh.Do()", want: "which uses example.org/fresh, which no test binary linked when the map was recorded"},
		{name: "a library that a recorded binary linked", imports: []string{kept}, body: "kept.Do()"},
		{name: "it connects, and sends nothing", imports: []string{`"` + pgxPath + `"`}, body: "pgx.Connect(t.Context(), \"\")"},
		{name: "the library of the database, first used now", imports: []string{`"database/sql"`, `_ "github.com/lib/pq"`}, body: "sql.Open(\"postgres\", \"\")"},
		{name: "it opens an SQL file", imports: []string{`"os"`}, body: "os.ReadFile(\"testdata/ask.sql\")", files: map[string]string{"e2e/a/testdata/ask.sql": "SELECT 1 FROM tasks"}, want: namesTasks},
		{name: "it opens the SQL files of a folder", imports: []string{`"os"`}, body: "os.ReadDir(\"testdata\")", files: map[string]string{"e2e/a/testdata/ask.sql": "SELECT 1 FROM tasks"}, want: namesTasks},
		{name: "code elsewhere opens an SQL file that lies with its package", imports: []string{storePath}, body: "store.Run(t.Name())", files: alongside(opensSQL, "e2e/a/testdata/ask.sql", "SELECT 1 FROM tasks"), want: storeFile + " Run, which may open e2e/a/testdata/ask.sql, which names the table public.tasks"},
		{name: "code elsewhere opens an SQL file, and another package has one that names the table", imports: []string{storePath}, body: "store.Run(t.Name())", files: alongside(opensSQL, "e2e/a/testdata/ask.sql", "SELECT 1 FROM slots", "e2e/a/more/testdata/ask.sql", "SELECT 1 FROM tasks", "e2e/a/more/more.go", "package more\n")},
		{name: "code elsewhere opens the files of a folder that lies with its package", imports: []string{storePath}, body: "store.Each()", files: alongside(opensSQL, "e2e/a/testdata/ask.sql", "SELECT 1 FROM tasks"), want: storeFile + " Each, which may open e2e/a/testdata/ask.sql, which names the table public.tasks"},
		{name: "code elsewhere opens the files of another folder", imports: []string{storePath}, body: "store.Each()", files: alongside(opensSQL, "e2e/a/more/ask.sql", "SELECT 1 FROM tasks")},
		{name: "code elsewhere opens an SQL file that lies beside it", imports: []string{storePath}, body: "store.Run(t.Name())", files: alongside(opensSQL, "libs/store/sql/ask.sql", "SELECT 1 FROM tasks"), want: storeFile + " Run, which may open libs/store/sql/ask.sql, which names the table public.tasks"},
		{name: "code elsewhere opens the files of a folder beside it", imports: []string{storePath}, body: "store.Each()", files: alongside(opensSQL, "libs/store/testdata/x/ask.sql", "SELECT 1 FROM tasks", "libs/store/testdata/x/x.go", "package x\n"), want: storeFile + " Each, which may open libs/store/testdata/x/ask.sql, which names the table public.tasks"},
		{name: "code elsewhere opens the queries of its own package as files", imports: []string{storePath}, body: "store.Run(t.Name())", files: alongside(opensSQL, "libs/store/queries/ask.sql", "-- name: Ask :many\nSELECT 1 FROM tasks;\n"), want: storeFile + " Run, which may open libs/store/queries/ask.sql, which names the table public.tasks"},
		{name: "code elsewhere opens an SQL file, and the queries of the test's package name the table", imports: []string{storePath}, body: "store.Run(t.Name())", files: alongside(opensSQL, "e2e/a/queries/ask.sql", "-- name: Ask :many\nSELECT 1 FROM tasks;\n")},
		{name: "code elsewhere opens an SQL file that takes the table when it is made", imports: []string{storePath}, body: "store.Run(t.Name())", files: alongside(opensSQL, "e2e/a/testdata/ask.sql", "SELECT 1 FROM {{.Table}}"), want: storeFile + " Run, which may open e2e/a/testdata/ask.sql, which has a statement that takes a name when it is made"},
		{name: "code elsewhere opens an SQL file that reads the catalog", imports: []string{storePath}, body: "store.Each()", files: alongside(opensSQL, "e2e/a/testdata/ask.sql", "SELECT relname FROM pg_class"), want: storeFile + " Each, which may open e2e/a/testdata/ask.sql, which reads the catalog (pg_class)"},
		{name: "code elsewhere opens an SQL file beside it that reads the catalog", imports: []string{storePath}, body: "store.Run(t.Name())", files: alongside(opensSQL, "libs/store/ask.sql", "SELECT relname FROM pg_class"), want: storeFile + " Run, which may open libs/store/ask.sql, which reads the catalog (pg_class)"},
		{name: "it opens an SQL file that takes the table when it is made", imports: []string{`"os"`}, body: "os.ReadFile(\"testdata/ask.sql\")", files: map[string]string{"e2e/a/testdata/ask.sql": "SELECT 1 FROM {{.Table}}"}, want: "e2e/a/a_test.go TestOld, which has a statement that takes a name when it is made"},
		{name: "it opens an SQL file that reads the catalog", imports: []string{`"os"`}, body: "os.ReadFile(\"testdata/ask.sql\")", files: map[string]string{"e2e/a/testdata/ask.sql": "SELECT relname FROM pg_class"}, want: "e2e/a/a_test.go TestOld, which reads the catalog (pg_class)"},
		{name: "it opens a file of rows that a landing brought, of a type", imports: []string{`"os"`}, body: "os.ReadFile(\"testdata/ask.yaml\")", landed: map[string]string{"e2e/a/testdata/ask.yaml": "- hold_state\n"}, change: map[string]string{oldMigration: "ALTER TYPE hold_state RENAME VALUE 'a' TO 'b';\n"}, want: "names the type public.hold_state"},
		{name: "code elsewhere opens a file of rows that a landing brought", imports: []string{storePath}, body: "store.Load(t.Name())", files: opensSQL, landed: map[string]string{"e2e/a/testdata/rows/ask.yaml": "- table: tasks\n"}, want: "e2e/a/testdata/rows/ask.yaml, which names the table public.tasks"},
		{name: "code elsewhere opens a file of rows that a landing brought, named for the table", imports: []string{storePath}, body: "store.Load(t.Name())", files: opensSQL, landed: map[string]string{"e2e/a/testdata/tasks.yaml": "- id: 1\n"}, want: "e2e/a/testdata/tasks.yaml, which names the table public.tasks"},
		{name: "code elsewhere opens a file of rows that a landing brought, named for a function", imports: []string{storePath}, body: "store.Load(t.Name())", files: opensSQL, landed: map[string]string{"e2e/a/testdata/ask.yaml": "- public.close_tasks\n"}, want: "names the function public.close_tasks"},
		{name: "code elsewhere opens a file of rows that a landing brought, of another table", imports: []string{storePath}, body: "store.Load(t.Name())", files: opensSQL, landed: map[string]string{"e2e/a/testdata/ask.yaml": "- table: slots\n"}},
		{name: "code elsewhere opens a file of rows, and a landing brought one of another kind", imports: []string{storePath}, body: "store.Load(t.Name())", files: opensSQL, landed: map[string]string{"e2e/a/rows/tasks.csv": "1\n"}},
		{name: "code elsewhere opens a file of rows that a landing brought, by the end of its name", imports: []string{storePath}, body: "store.Seed(t.Name())", files: opensSQL, landed: map[string]string{"e2e/a/testdata/ask_rows.yaml": "- table: tasks\n"}, want: storeFile + " Seed, which may open e2e/a/testdata/ask_rows.yaml, which names the table public.tasks"},
		{name: "code elsewhere opens a file of rows, and a landing brought one with another end", imports: []string{storePath}, body: "store.Seed(t.Name())", files: opensSQL, landed: map[string]string{"e2e/a/more/ask.yaml": "- table: tasks\n"}},
		{name: "code elsewhere opens a file of rows that stood", imports: []string{storePath}, body: "store.Load(t.Name())", files: alongside(opensSQL, "e2e/a/testdata/tasks.yaml", "- table: tasks\n")},
		{name: "it opens a file of rows that a landing brought", imports: []string{`"os"`}, body: "os.ReadFile(\"testdata/ask.yaml\")", landed: map[string]string{"e2e/a/testdata/ask.yaml": "- table: tasks\n"}, want: namesTasks},
		{name: "it opens a file of rows that a landing brought and that lies with no package", imports: []string{`"os"`}, body: "os.ReadFile(\"../../docs/ask.yaml\")", landed: map[string]string{"docs/ask.yaml": "- table: tasks\n"}},
		{name: "it opens nothing, beside an SQL file of no folder", body: "_ = \"\"", files: map[string]string{"ask.sql": "SELECT 1 FROM tasks", "e2e/a/testdata/ask.sql": "SELECT 1 FROM tasks"}},
		{name: "it names the folder of a Go file that a landing brought", body: "_ = \"inner\"", landed: map[string]string{"e2e/a/inner/more.go": "package inner\n\nfunc More() { println(\"DELETE FROM tasks\") }\n"}},
		{name: "it opens an SQL file that removes the rows to which those of the table refer", imports: []string{`"os"`}, body: "os.ReadFile(\"testdata/wipe.sql\")", files: map[string]string{"e2e/a/testdata/wipe.sql": "DELETE FROM accounts"}, want: "which names the table public.accounts"},
		{name: "it opens an SQL file that writes them", imports: []string{`"os"`}, body: "os.ReadFile(\"testdata/wipe.sql\")", files: map[string]string{"e2e/a/testdata/wipe.sql": "INSERT INTO accounts VALUES (1)"}},
		{name: "it opens a file of rows that a landing brought, of the table to whose rows those of the table refer", imports: []string{`"os"`}, body: "os.ReadFile(\"testdata/ask.yaml\")", landed: map[string]string{"e2e/a/testdata/ask.yaml": "- table: accounts\n"}, want: "which names the table public.accounts"},
		{name: "a picture that a landing brought", imports: []string{`"os"`}, body: "os.ReadDir(\"testdata\")", landed: map[string]string{"e2e/a/testdata/tasks.png": "tasks"}},
		{name: "it opens SQL files by a pattern", imports: []string{`"path/filepath"`}, body: "filepath.Glob(filepath.Join(\"testdata\", \"*.sql\"))", files: map[string]string{"e2e/a/testdata/ask.sql": "SELECT 1 FROM tasks"}, want: namesTasks},
		{name: "it opens all that a folder holds, by a pattern", imports: []string{`"path/filepath"`}, body: "filepath.Glob(\"testdata/*\")", files: map[string]string{"e2e/a/testdata/ask.sql": "SELECT 1 FROM tasks"}, want: "e2e/a/a_test.go TestOld, which may open e2e/a/testdata/ask.sql, which names the table public.tasks"},
		{name: "it opens a file of a folder, by a format", imports: []string{`"fmt"`, `"os"`}, body: "x := \"ask\"; os.ReadFile(fmt.Sprintf(\"testdata/%s\", x))", files: map[string]string{"e2e/a/testdata/ask.sql": "SELECT 1 FROM tasks"}, want: "which may open e2e/a/testdata/ask.sql"},
		{name: "it opens a file of a folder, by a format with its kind", imports: []string{`"fmt"`, `"os"`}, body: "x, y := \"ask\", \"sql\"; os.ReadFile(fmt.Sprintf(\"testdata/%s.%s\", x, y))", files: map[string]string{"e2e/a/testdata/ask.sql": "SELECT 1 FROM tasks"}, want: "which may open e2e/a/testdata/ask.sql"},
		{name: "it writes a text by a format, beside an SQL file", imports: []string{`"fmt"`}, body: "_ = fmt.Sprintf(\"%s\", \"a\")", files: map[string]string{"e2e/a/testdata/ask.sql": "SELECT 1 FROM tasks"}},
		{name: "it opens another SQL file", imports: []string{`"os"`}, body: "os.ReadFile(\"testdata/ask.sql\")", files: map[string]string{"e2e/a/testdata/ask.sql": "SELECT 1 FROM slots", "e2e/a/testdata/other.sql": "SELECT 1 FROM tasks"}},
		{name: "it opens SQL files beside it by a pattern", imports: []string{`"path/filepath"`}, body: "filepath.Glob(\"*.sql\")", files: map[string]string{"e2e/a/ask.sql": "SELECT 1 FROM tasks"}, want: namesTasks},
		{name: "SQL files elsewhere that the pattern would take", imports: []string{`"path/filepath"`}, body: "filepath.Glob(\"*.sql\")", files: map[string]string{"libs/store/ask.sql": "SELECT 1 FROM tasks"}},
		{name: "it opens a folder, and another of that name holds SQL files", imports: []string{`"os"`}, body: "os.ReadDir(\"testdata\")", files: map[string]string{"libs/store/testdata/ask.sql": "SELECT 1 FROM tasks"}},
		{name: "it opens the migrations", imports: []string{`"os"`}, body: "os.ReadDir(\"../../db/migrations\")", want: "which names db/migrations"},
		{name: "it opens the migrations from beside them", imports: []string{`"os"`}, body: "os.ReadDir(\"../migrations\")", want: "which names db/migrations"},
		{name: "it opens the migrations beside it", imports: []string{`"os"`}, body: "os.ReadDir(\"./migrations\")", want: "which names db/migrations"},
		{name: "it names another file that the change adds", body: "_ = \"../../libs/q/q.go\"", change: map[string]string{oldMigration: touchesTasks, "libs/q/q.go": "package q\n"}},
		{name: "it opens a file that is none of SQL", imports: []string{`"os"`}, body: "os.ReadFile(\"testdata/notes.txt\")", files: map[string]string{"e2e/a/testdata/notes.txt": "SELECT 1 FROM tasks"}},
		{name: "it opens the migrations by a path of parts", imports: []string{`"path/filepath"`}, body: "filepath.Join(\"..\", \"..\", \"db\", \"migrations\")", want: "which names db/migrations"},
		{name: "it opens the migration", imports: []string{`"os"`}, body: "os.ReadFile(\"2.sql\")", want: "which names db/migrations/team/2.sql"},
		{name: "it opens the folder of a migration that the config names by itself", imports: []string{`"os"`}, body: "os.ReadDir(\"../../db/team\")", change: map[string]string{"db/team/up.sql": touchesTasks}, edit: func(in *testimpact.Input) {
			in.Config.Database.Migrations = []string{"db/migrations/", "**/up.sql"}
		}, want: "which names db/team"},
		{name: "it names the folder of the migrations", body: "const folder = \"../../db/migrations\"; println(folder)", want: "which names db/migrations"},
		{name: "it names a folder of that name by a word", body: "println(\"migrations\")"},
		{name: "it opens a folder of that name elsewhere", imports: []string{`"os"`}, body: "os.ReadDir(\"testdata/migrations\")"},
		{name: "it reads the embedded migrations", imports: []string{`"` + mp + `db"`}, body: "db.Files()", files: map[string]string{"db/embed.go": "package db\n\ntype files struct{}\n\nfunc Files() any { return files{} }\n\nfunc (files) Open(name string) {}\n\nfunc Roles() {}\n"}, want: "db/embed.go files.Open, which reads the embedded migrations"},
		{name: "it reads the embedded migrations, and the change adds a fixture", imports: []string{`"` + mp + `db"`}, body: "db.Files()", files: map[string]string{"db/embed.go": "package db\n\ntype files struct{}\n\nfunc Files() any { return files{} }\n\nfunc (files) Open(name string) {}\n\nfunc Roles() {}\n"}, change: map[string]string{"db/fixtures/team/2.sql": "INSERT INTO tasks (id) VALUES (1);\n"}},
		{name: "it hands the embedded migrations to code of its own", imports: []string{`"` + mp + `db"`}, body: "apply(db.Files())", files: map[string]string{
			"db/embed.go":         "package db\n\ntype files struct{}\n\nfunc Files() any { return files{} }\n\nfunc (files) Open(name string) {}\n\nfunc Roles() {}\n",
			"e2e/a/apply_test.go": "package a\n\nfunc apply(files any) {}\n",
		}, want: "db/embed.go files.Open, which reads the embedded migrations"},
		{name: "it hands the embedded migrations to code of another package", imports: []string{`"` + mp + `db"`, storePath}, body: "store.Apply(db.Files())", files: map[string]string{
			"db/embed.go": "package db\n\ntype files struct{}\n\nfunc Files() any { return files{} }\n\nfunc (files) Open(name string) {}\n\nfunc Roles() {}\n", storeFile: "package store\n\nfunc Apply(files any) {}\n",
		}, want: "db/embed.go files.Open, which reads the embedded migrations"},
		{name: "it applies the migrations", imports: []string{`"` + mp + `libs/pkg/db"`}, body: "db.Migrate()", files: map[string]string{"libs/pkg/db/migrate.go": "package db\n\nfunc Migrate() {}\n"}, want: "libs/pkg/db/migrate.go Migrate, which applies migrations"},
	})
}

// A statement reaches more than it names: what the changed file touches is
// followed to every name by which a statement comes to it.
func TestTheNamesByWhichAStatementComesToWhatAFileTouches(t *testing.T) {
	t.Parallel()
	send := func(name, statement, migration, want string) oldUse {
		return oldUse{name: name, body: "_ = `" + statement + "`", change: map[string]string{oldMigration: migration + ";\n"}, want: want}
	}
	holdAll(t, []oldUse{
		send("a view over it", "SELECT 1 FROM open_tasks", "ALTER TABLE tasks ADD COLUMN note text", "which names the view public.open_tasks"),
		send("a function that writes it", "SELECT close_tasks()", "ALTER TABLE tasks ADD COLUMN note text", "which names the function public.close_tasks"),
		send("a table whose trigger writes it", "INSERT INTO holds VALUES (1)", "ALTER TABLE audit ADD COLUMN note text", "which names the table public.holds"),
		send("a table whose rows refer to it", "INSERT INTO notes VALUES (1)", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.notes"),
		send("a table that its rows refer to, whose rows go", "DELETE FROM accounts", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, whose rows a merge may take", "MERGE INTO accounts USING slots ON true WHEN MATCHED THEN DELETE", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, whose rows a merge may take or change", "MERGE INTO accounts USING slots ON true WHEN MATCHED AND true THEN UPDATE SET name = 'x' WHEN MATCHED THEN DELETE", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, by its schema and in other letters", "DELETE FROM public.Accounts", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, emptied", "TRUNCATE accounts CASCADE", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, emptied as a table", "TRUNCATE TABLE accounts CASCADE", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, emptied with another", "TRUNCATE slots, accounts CASCADE", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, whose own rows go alone", "DELETE FROM ONLY accounts", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, whose key changes", "UPDATE accounts SET id = 2", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, whose key is named for it", "UPDATE accounts SET account_id = 2", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, whose key changes with others", "UPDATE accounts SET (id, name) = (2, 'x')", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, whose key changes behind others", "UPDATE accounts SET (name, id) = ('x', 2)", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, that may get its key from the text that follows", "UPDATE accounts SET name = id", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, whose column takes a value of the key", "UPDATE accounts SET name = account_id + 1", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a table that its rows refer to, whose column takes a text like a key", "UPDATE accounts SET name = 'account_id'", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a table that its rows refer to, whose column is named for it", "UPDATE accounts SET account_name = 'x'", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a table that its rows refer to, whose key is returned", "UPDATE accounts SET name = 'x' RETURNING id", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a table that its rows refer to, whose key for another changes", "UPDATE accounts SET owner_id = 2", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a table that its rows refer to, of which one row changes", "UPDATE accounts SET name = 'x' WHERE id = 1", "ALTER TABLE tasks ADD COLUMN note text", ""),
		{name: "a table that its rows refer to, of which a column changes that is not known", body: "x := \"name\"; _ = \"UPDATE accounts SET \" + x + \" = 1\"", want: "which names the table public.accounts"},
		{name: "a table that its rows refer to, whose rows go and are read", body: "_ = \"DELETE FROM accounts\"; _ = \"SELECT 1 FROM accounts\"", want: "which names the table public.accounts"},
		{name: "a table that its rows refer to, whose key may change in the text that follows", body: "_ = \"UPDATE accounts \"; _ = \"SET id = 2\"", want: "which names the table public.accounts"},
		{name: "a table that its rows refer to, whose key may change in the text behind SET", body: "_ = \"UPDATE accounts SET \"; _ = \"id = 2\"", want: "which names the table public.accounts"},
		{name: "a table that its rows refer to, of which a second column changes that is not known", body: "x := \"name\"; _ = \"UPDATE accounts SET state = 1, \" + x + \" = 1\"", want: "which names the table public.accounts"},
		{name: "a table that its rows refer to, of which columns change that are not known", body: "x := \"name\"; _ = \"UPDATE accounts SET (\" + x + \") = (1)\"", want: "which names the table public.accounts"},
		{name: "a table that its rows refer to, of which a column gets a value that is not known", body: "x := \"1\"; _ = \"UPDATE accounts SET name = \" + x"},
		send("a table that its rows refer to, whose rows are read", "SELECT 1 FROM accounts", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a table that its rows refer to, whose rows change", "UPDATE accounts SET name = 'x'", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a table that its rows refer to, by a statement that may go on from DELETE", "FROM accounts WHERE id = $1", "ALTER TABLE tasks ADD COLUMN note text", "which names the table public.accounts"),
		send("a table that its rows refer to, by a part of a statement that joins it", "LEFT JOIN accounts ON true", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a table that its rows refer to, first in a part of a statement", "accounts WHERE id = $1", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a function that removes rows it refers to", "SELECT purge(1)", "ALTER TABLE tasks ADD COLUMN note text", "which names the function public.purge"),
		send("a table that a new key refers to, whose rows go", "DELETE FROM slots", "CREATE TABLE marks (slot int REFERENCES slots)", "which names the table public.slots"),
		send("a table whose rows go with those of another, to which a new key refers", "DELETE FROM accounts", "CREATE TABLE marks (task int REFERENCES tasks)", "which names the table public.accounts"),
		send("a table that a trigger of another writes, whose rows stay", "DELETE FROM holds", "CREATE TABLE marks (entry int REFERENCES audit)", ""),
		send("a table that a new key refers to, whose rows are read", "SELECT 1 FROM slots", "CREATE TABLE marks (slot int REFERENCES slots)", ""),
		send("its sequence", "SELECT nextval('task_numbers')", "ALTER SEQUENCE task_numbers RESTART", "which names the sequence public.task_numbers"),
		send("a type of its column", "SELECT 'open'::hold_state", "ALTER TYPE hold_state ADD VALUE 'late'", "which names the type public.hold_state"),
		send("a table with a column of the type", "SELECT 1 FROM holds", "ALTER TYPE hold_state ADD VALUE 'late'", "which names the table public.holds"),
		send("its index", "INSERT INTO slots VALUES (1) ON CONFLICT ON CONSTRAINT slots_pkey DO NOTHING", "DROP INDEX slots_pkey", "which names the table public.slots"),
		send("an index of it", "DROP INDEX tasks_by_state", "ALTER TABLE tasks ADD COLUMN note text", "which names an index of the table public.tasks"),
		send("an index of another table", "DROP INDEX slots_pkey", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a table whose name is not of ASCII", "SELECT 1 FROM \\\"Tâches\\\"", "ALTER TABLE \"tâches\" ADD COLUMN note text", "which names the table public.tâches"),
		send("a table beside one whose name is not of ASCII", "SELECT 1 FROM slots", "ALTER TABLE \"tâches\" ADD COLUMN note text", ""),
		send("a partition of it", "INSERT INTO slots VALUES (1)", "ALTER TABLE slots_old ADD CHECK (id < 9)", "which names the table public.slots"),
		send("the sequence that numbers its rows", "INSERT INTO slots VALUES (1)", "ALTER SEQUENCE slot_numbers RESTART", "which names the table public.slots"),
		send("a function that reads a sequence by a name it computes", "SELECT numbers('task_numbers')", "ALTER TABLE tasks ADD COLUMN note text", "which names the function public.numbers"),
		send("a function that reads the catalog", "SELECT counts()", "ALTER TABLE tasks ADD COLUMN note text", "which names the function public.counts"),
		send("a function that reads the catalog behind a constant", "SELECT kinds()", "ALTER TABLE tasks ADD COLUMN note text", "which names the function public.kinds"),
		send("a function that asks the catalog for another table", "SELECT slots_there()", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a function that asks for a right to another table", "SELECT asks()", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a function that asks for a right to a table that it is handed", "SELECT asks_any('tasks')", "ALTER TABLE accounts ADD COLUMN note text", "which names the function public.asks_any"),
		send("a function that asks for a right to a table by a variable", "SELECT asks_named('tasks')", "ALTER TABLE accounts ADD COLUMN note text", "which names the function public.asks_named"),
		send("a function that casts the name of another table", "SELECT casts()", "ALTER TABLE tasks ADD COLUMN note text", ""),
		send("a function that casts a name that it is handed", "SELECT casts_any('tasks')", "ALTER TABLE accounts ADD COLUMN note text", "which names the function public.casts_any"),
		send("a function that begins with a cast", "SELECT casts_first()", "ALTER TABLE tasks ADD COLUMN note text", "which names the function public.casts_first"),
		send("a function that looks a name up", "SELECT finds()", "ALTER TABLE tasks ADD COLUMN note text", "which names the function public.finds"),
		send("a function that reads the catalog by a name in quotes", "SELECT quotes()", "ALTER TABLE tasks ADD COLUMN note text", "which names the function public.quotes"),
		send("a function whose body does not read to its end", "SELECT breaks()", "ALTER TABLE tasks ADD COLUMN note text", "which names the function public.breaks"),
		send("a table that the file makes", "SELECT 1 FROM marks", "CREATE TABLE marks (id int)", "which names the table public.marks"),
		send("a function that it replaces", "SELECT close_tasks()", "CREATE OR REPLACE FUNCTION close_tasks() RETURNS void LANGUAGE sql AS $$SELECT 1$$", "which names the function public.close_tasks"),
		send("a table of another schema, by the search path", "SET search_path TO other, public; SELECT 1 FROM marks", "CREATE TABLE other.marks (id int)", "which names the table other.marks"),
		send("a table with a policy for the role it takes", "SET ROLE app; SELECT 1 FROM tasks", "CREATE POLICY none ON tasks FOR SELECT TO app USING (false)", namesTasks),
		send("a role's settings", "SELECT 1 FROM slots", "ALTER ROLE app SET search_path = other", "it reaches every test that may use the database now"),
		send("nothing of it", "SELECT 1 FROM slots", "CREATE TABLE marks (id int)", ""),
		send("a file that is not understood", "SELECT 1 FROM slots", "DO $$BEGIN PERFORM 1; END$$", "it reaches every test that may use the database now"),

		// What landed since the map's commit hangs the changed table on others.
		{name: "a trigger that landed writes it", body: "_ = \"INSERT INTO slots VALUES (1)\"", landed: map[string]string{"db/migrations/team/1.sql": "CREATE FUNCTION slot_guard() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN INSERT INTO tasks VALUES (1); RETURN NEW; END$$;\nCREATE TRIGGER slot_guard AFTER INSERT ON slots FOR EACH ROW EXECUTE FUNCTION slot_guard();\n"}, want: "which names the table public.slots"},
		{name: "the name it had when the map was recorded", body: "_ = \"SELECT close_tasks()\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER TABLE tasks RENAME TO jobs;\n"}, change: map[string]string{oldMigration: "ALTER TABLE jobs ADD COLUMN note text;\n"}, want: "which names the function public.close_tasks"},
		{name: "the name that a landing gave it", body: "_ = \"SELECT 1 FROM jobs\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER TABLE tasks RENAME TO jobs;\n"}, change: map[string]string{oldMigration: "ALTER TABLE jobs ADD COLUMN note text;\n"}, want: "which names the table public.jobs"},
		{name: "the name that a landing gave it, by what hangs on the one before", body: "_ = \"INSERT INTO jobs VALUES (1)\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER TABLE IF EXISTS ONLY public.tasks RENAME TO jobs;\n"}, change: map[string]string{oldMigration: "ALTER TABLE accounts ADD COLUMN note text;\n"}, want: "which names the table public.jobs"},
		{name: "a function's name that a landing gave it", body: "_ = \"SELECT end_tasks()\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER FUNCTION close_tasks() RENAME TO end_tasks;\n"}, want: "which names the function public.end_tasks"},
		{name: "a sequence's name that a landing gave it", body: "_ = \"SELECT nextval('late_numbers')\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER SEQUENCE slot_numbers RENAME TO late_numbers;\n"}, change: map[string]string{oldMigration: "ALTER TABLE slots ADD COLUMN note text;\n"}, want: "which names the sequence public.late_numbers"},
		{name: "a procedure's name that a landing gave it", body: "_ = \"CALL end_tasks()\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER PROCEDURE close_tasks() RENAME TO end_tasks;\n"}, want: "which names the function public.end_tasks"},
		{name: "a routine's name that a landing gave it", body: "_ = \"CALL end_tasks()\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER ROUTINE close_tasks() RENAME TO end_tasks;\n"}, want: "which names the function public.end_tasks"},
		{name: "a materialized view's name that a landing gave it", body: "_ = \"SELECT 1 FROM late_tasks\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER MATERIALIZED VIEW open_tasks RENAME TO late_tasks;\n"}, want: "which names the view public.late_tasks"},
		{name: "a view's name that a landing gave it", body: "_ = \"SELECT 1 FROM late_tasks\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER VIEW open_tasks RENAME TO late_tasks;\n"}, want: "which names the view public.late_tasks"},
		{name: "the name that a landing gave it, in another schema", body: "_ = \"INSERT INTO other.schemes VALUES (1)\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER TABLE other.plans RENAME TO schemes;\n"}, want: "which names the table public.schemes"},
		{name: "a type's name that a landing gave it", body: "_ = \"SELECT 1 FROM holds\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER TYPE hold_state RENAME TO state_of_hold;\n"}, change: map[string]string{oldMigration: "ALTER TYPE state_of_hold ADD VALUE 'late';\n"}, want: "it names state_of_hold (ALTER TYPE), which neither the map's catalog nor a changed migration makes"},
		{name: "a trigger whose function no file makes", body: "_ = \"INSERT INTO slots VALUES (1)\"", landed: map[string]string{"db/migrations/team/1.sql": "CREATE TRIGGER late AFTER INSERT ON slots FOR EACH ROW EXECUTE FUNCTION far_away();\n"}, want: "which names the table public.slots"},
		{name: "a function whose body is not read", body: "_ = \"SELECT sums()\"", landed: map[string]string{"db/migrations/team/1.sql": "CREATE FUNCTION sums() RETURNS bigint LANGUAGE sql BEGIN ATOMIC SELECT 1; END;\n"}, want: "which names the function public.sums"},
		{name: "a trigger whose function a later file makes", body: "_ = \"INSERT INTO slots VALUES (1)\"", landed: map[string]string{
			"db/migrations/team/1.sql":  "CREATE TRIGGER late AFTER INSERT ON slots FOR EACH ROW EXECUTE FUNCTION late_guard();\n",
			"db/migrations/team/1b.sql": "CREATE FUNCTION late_guard() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN INSERT INTO tasks VALUES (1); RETURN NEW; END$$;\n",
		}, want: "which names the table public.slots"},
		{name: "a function that names a table that a later file makes", body: "_ = \"SELECT marked()\"", landed: map[string]string{
			"db/migrations/team/1.sql":  "CREATE FUNCTION marked() RETURNS bigint LANGUAGE sql AS $$SELECT count(*) FROM marks$$;\n",
			"db/migrations/team/1b.sql": "CREATE TABLE marks (id int);\n",
		}, change: map[string]string{oldMigration: "ALTER TABLE marks ADD COLUMN note text;\n"}, want: "which names the function public.marked"},
		{name: "a table whose rows go with those of one that a later file makes", body: "_ = \"DELETE FROM marks\"", landed: map[string]string{
			"db/migrations/team/1.sql":  "ALTER TABLE slots ADD COLUMN mark int REFERENCES marks;\n",
			"db/migrations/team/1b.sql": "CREATE TABLE marks (id int PRIMARY KEY);\n",
		}, change: map[string]string{oldMigration: "ALTER TABLE slots ADD COLUMN note text;\n"}, want: "which names the table public.marks"},
		{name: "a table whose rows refer to one that a later file makes", body: "_ = \"INSERT INTO slots VALUES (1)\"", landed: map[string]string{
			"db/migrations/team/1.sql":  "ALTER TABLE slots ADD COLUMN mark int REFERENCES marks;\n",
			"db/migrations/team/1b.sql": "CREATE TABLE marks (id int PRIMARY KEY);\n",
		}, change: map[string]string{oldMigration: "ALTER TABLE marks ADD COLUMN note text;\n"}, want: "which names the table public.slots"},
		{name: "a type whose check calls a function", body: "_ = \"SELECT 1 FROM holds\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER DOMAIN hold_state ADD CHECK (may_read(VALUE));\n"}, want: "which names the table public.holds"},
		{name: "a table whose check calls a function", body: "_ = \"INSERT INTO slots VALUES (1)\"", landed: map[string]string{"db/migrations/team/1.sql": "ALTER TABLE slots ADD CHECK (close_tasks(1));\n"}, want: "which names the table public.slots"},
		{name: "a landing that is not understood", body: "", landed: map[string]string{"db/migrations/team/1.sql": "DO $$BEGIN PERFORM 1; END$$;\n"}, want: "db/migrations/team/1.sql, which came after the map's commit, is not understood"},

		{name: "the roles", body: "", change: map[string]string{"db/roles.sql": "CREATE ROLE app_more;\n"}, want: "it reaches every test that may use the database now"},
		{name: "a fixture that writes a table it reads", body: "_ = \"SELECT 1 FROM tasks\"", change: map[string]string{"db/fixtures/team/2.sql": "INSERT INTO tasks (id) VALUES (1);\n"}, want: namesTasks},
		{name: "a fixture whose rows refer to it", body: "_ = \"INSERT INTO accounts VALUES (1)\"", change: map[string]string{"db/fixtures/team/2.sql": "INSERT INTO tasks (id, account) VALUES (1, 1);\n"}, want: "which names the table public.accounts"},
		{name: "a fixture that no longer writes the row it refers to", body: "_ = \"INSERT INTO notes VALUES (1)\"", change: map[string]string{}, edit: func(in *testimpact.Input) {
			src := in.Source.(source)
			src.old["db/fixtures/team/2.sql"], src.updated["db/fixtures/team/2.sql"] = "INSERT INTO tasks (id) VALUES (1);\n", "INSERT INTO tasks (id) VALUES (2);\n"
			in.Changes = []testimpact.Change{{Path: "db/fixtures/team/2.sql", Status: 'M'}}
		}, want: "which names the table public.notes"},
		{name: "a fixture that writes another", body: "_ = \"SELECT 1 FROM slots\"", change: map[string]string{"db/fixtures/team/2.sql": "INSERT INTO tasks (id) VALUES (1);\n"}},
	})
}

// A changed file is one of a database of its kind: the names are those of that
// database's tables, and what landed in another's tree says nothing of it.
func TestAnOldRecordRunsForTheDatabaseOfItsKind(t *testing.T) {
	t.Parallel()
	const file = "db/accounts/team/2.sql"
	of := func(name, body, want string, landed map[string]string) oldUse {
		return oldUse{name: name, imports: []string{`"os"`}, body: "_ = os.Args; " + body, landed: landed, change: map[string]string{file: "ALTER TABLE users ADD COLUMN note text;\n"}, want: want,
			use: &testimpact.DBUse{},
			edit: func(in *testimpact.Input) {
				in.Config = kindsConfig(t)
				in.Map.Catalogs = map[string]*testimpact.Catalog{"accounts": {
					Tables: []string{"public.sessions", "public.users"}, ForeignKeys: [][2]string{{"public.sessions", "public.users"}},
				}}
			}}
	}
	holdAll(t, []oldUse{
		of("a table of the kind", "_ = \"SELECT 1 FROM users\"", "which names the table public.users", nil),
		of("a table that hangs on it", "_ = \"INSERT INTO sessions VALUES (1)\"", "which names the table public.sessions", nil),
		of("a table of the other database", "_ = \"SELECT 1 FROM tasks\"", "", nil),
		of("the folder of the kind", "os.ReadDir(\"../../db/accounts\")", "which names db/accounts", nil),
		of("the folder of the other database", "os.ReadDir(\"../../db/main\")", "", nil),
		of("a landing of the kind that is not understood", "", "db/accounts/team/1.sql, which came after the map's commit, is not understood", map[string]string{"db/accounts/team/1.sql": "DO $$BEGIN PERFORM 1; END$$;\n"}),
		of("a landing of the other database that is not understood", "", "", map[string]string{"db/main/1.sql": "DO $$BEGIN PERFORM 1; END$$;\n"}),
	})
}

// ran is an edit by which TestOld executed more functions as it was recorded: by
// their keys, or by their names alone those of kitFiles.
func ran(names ...string) func(in *testimpact.Input) {
	return func(in *testimpact.Input) {
		funcs := []string{"libs/p/p.go#F"}
		for _, name := range names {
			if !strings.Contains(name, "#") {
				name = "libs/pkg/dbtest/dbtest.go#" + name
			}
			funcs = append(funcs, name)
		}
		recorded := in.Map
		in.Map = testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
			{Test: testimpact.Test{Package: "e2e/a", Name: "TestOld", Passed: true, Millis: 10}, Funcs: funcs},
		}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}, "libs/pkg/dbtest": {}})
		in.Map.Catalog, in.Map.Paths, in.Map.Linked = recorded.Catalog, recorded.Paths, recorded.Linked
	}
}

// kitFiles is the code that sets every test's database up, whose functions
// name tables, build statements and read the catalog.
func kitFiles(more string) map[string]string {
	return map[string]string{"libs/pkg/dbtest/dbtest.go": `package dbtest

import (
	"context"
	"os/exec"
)

type DB struct{ table string }

func Open() *DB { reset(); return &DB{} }

func reset() { x := "slots"; println("TRUNCATE " + x, "SELECT 1 FROM pg_class") }

func (d *DB) Name() string { return "db" }

func (d *DB) Fill() { println("INSERT INTO tasks (id) VALUES (1)") }

func (d *DB) Count(table string) { println("SELECT count(*) FROM " + table) }

func (d *DB) Log(text string) { println(text) }

type Rows struct {
	Table string
	Count int
}

func (d *DB) Load(ctx context.Context, rows ...Rows) { println("INSERT INTO " + rows[0].Table) }

func (d *DB) Repeat(n int, rows map[string]Rows) { println("INSERT INTO " + rows["a"].Table) }

func (d *DB) Of(table string) *DB { d.table = table; return d }

func (d *DB) Seed() { println("INSERT INTO slots (id) VALUES (1)") }

func (d *DB) Fills(n int, tables ...string) { println("INSERT INTO " + tables[n]) }

func (d *DB) All(tables []string) { println("INSERT INTO " + tables[0]) }

func (d *DB) Twice() { d.Seed(); d.Seed() }

func (d *DB) Again(n int) { d.Again(n - 1); d.Seed() }

func (d *DB) Drop(table string) { println("DELETE FROM " + table); d.Log(table) }

func Clear() { reset() }

func Dump() { exec.Command("dump").Run() }

func (d *DB) Stock() { d.fill("tasks") }

func (d *DB) fill(table string) { println("INSERT INTO " + table + " VALUES (1)") }
` + more}
}

// The code that sets every test's database up does the same for each of them:
// what it reads of the catalog and what it builds tells no test from another.
// A name in its statements is one of each test that comes to it, a name that a
// test hands it is one of the test, and a function of it that no recorded test
// ran is one that no test of the plan answers for.
func TestTheKitOfATestWithAnOldRecord(t *testing.T) {
	t.Parallel()
	const kit = `"` + mp + `libs/pkg/dbtest"`
	// Quiet is the kit without the function that names tasks.
	quiet := kitFiles("")
	quiet["libs/pkg/dbtest/dbtest.go"] = strings.ReplaceAll(quiet["libs/pkg/dbtest/dbtest.go"], "INTO tasks", "INTO slots")
	// Rig is a type that the kit does not export, with what gives it out.
	rig := func(gives string) map[string]string {
		return alongside(quiet, "libs/pkg/dbtest/rig.go", "package dbtest\n\ntype rig struct{}\n\nfunc (*rig) Publish() { println(\"DELETE FROM slots\") }\n\n"+gives+"\n",
			"e2e/a/own_test.go", "package a\n\ntype own struct{}\n\nfunc (own) Publish() {}\n\nfunc (own) fill(string) {}\n")
	}
	// Makes are functions of the kit that hold the names of two tables.
	const makes = "package dbtest\n\nfunc Make(kind int) { new(DB).fill([]string{\"slots\", \"tasks\"}[kind]) }\n\n" +
		"func Each(f func(), g interface{ Do() }) { new(DB).fill(\"slots\"); new(DB).fill(\"tasks\") }\n\n" +
		"func Pick(kind int, done func()) { Make(kind) }\n\n" +
		"func Both() { new(DB).fill(\"slots\"); new(DB).fill(\"tasks\") }\n"
	const puts = "package dbtest\n\nfunc (d *DB) Put(rows *Rows) { println(\"INSERT INTO \" + rows.Table) }\n\n" +
		"func (d *DB) Numbered(names map[int]string) { println(\"DELETE FROM \" + names[1]) }\n"
	const startFile, starts, anew = "libs/pkg/dbtest/start.go", "package dbtest\n\nfunc init() { ", " init, which sets a database up as the binary starts, and not as it did when the map was recorded"
	// Saves is the kit with a function Save, and a package with a type of rows.
	const saveFile, asksSave = "libs/pkg/dbtest/save.go", "(a name it hands to libs/pkg/dbtest/save.go Save)"
	saves := func(save string) map[string]string {
		return alongside(quiet, saveFile, "package dbtest\n\nimport (\n\t\"context\"\n\t\"fmt\"\n\t\"reflect\"\n\t\"testing\"\n\n\t\"gorm.io/gorm\"\n\n\t\""+pgxPath+"\"\n\n\t"+storePath+"\n)\n\n"+save+"\n",
			storeFile, "package store\n\ntype Slot struct{ ID int }\n\nfunc (Slot) Table() string { return \"slots\" }\n")
	}
	// Files is a function of the kit that names a folder "migrations".
	files := func(above string) map[string]string {
		return alongside(quiet, "libs/pkg/dbtest/files.go", "package dbtest\n\nimport \"path/filepath\"\n\nfunc Files(root string) string { return filepath.Join(root, \""+above+"\", \"migrations\") }\n",
			"ops/db/migrations/team/ask.sql", "INSERT INTO tasks VALUES (1);\n")
	}
	const published = "which calls libs/pkg/dbtest/rig.go rig.Publish, which sets a database up and which no recorded test ran as it is now"
	holdAll(t, []oldUse{
		{name: "a method of a type that a function gives out", imports: []string{kit}, body: "dbtest.Rig().Publish()", files: rig("func Rig() *rig { return nil }"), edit: ran("Open"), want: published},
		{name: "a method of a type that another type gives out", imports: []string{kit}, body: "dbtest.Suite{}.Rig.Publish()", files: rig("type Suite struct{ Rig *rig }"), edit: ran("Open"), want: published},
		{name: "a method of a type that a variable gives out", imports: []string{kit}, body: "dbtest.Main.Publish()", files: rig("var Main = &rig{}"), edit: ran("Open"), want: published},
		{name: "a method with the name of one that the kit gives to nobody", imports: []string{kit}, body: "dbtest.Open(); own{}.Publish()", files: rig("func Quiet() {}"), edit: ran("Open", "reset")},
		{name: "a method with the name of one of a type that a function gives to the kit alone", imports: []string{kit}, body: "dbtest.Open(); own{}.Publish()", files: rig("func rigs() *rig { return nil }"), edit: ran("Open", "reset")},
		{name: "a method with the name of one of a type that a method gives to the kit alone", imports: []string{kit}, body: "dbtest.Open(); own{}.Publish()", files: rig("type maker struct{}\n\nfunc (maker) Rig() *rig { return nil }"), edit: ran("Open", "reset")},
		{name: "a method with the name of one of a type that a method of its own gives to the kit alone", imports: []string{kit}, body: "dbtest.Open(); own{}.Publish()", files: rig("type Maker struct{}\n\nfunc (Maker) rig() *rig { return nil }"), edit: ran("Open", "reset")},
		{name: "a method with the name of one of a type that another type gives to the kit alone", imports: []string{kit}, body: "dbtest.Open(); own{}.Publish()", files: rig("type suite struct{ Rig *rig }"), edit: ran("Open", "reset")},
		{name: "a method with the name of one of a type that a variable gives to the kit alone", imports: []string{kit}, body: "dbtest.Open(); own{}.Publish()", files: rig("var main = &rig{}"), edit: ran("Open", "reset")},
		{name: "a method with the name of one that the kit keeps to itself", imports: []string{kit}, body: "dbtest.Open(); own{}.fill(\"slots\")", files: rig("func Quiet() {}"), edit: ran("Open", "reset")},
		{name: "a method with the name of one of the kit's test files", imports: []string{kit}, body: "dbtest.Open(); own{}.Publish()", files: alongside(rig("func Quiet() {}"), "libs/pkg/dbtest/fake_test.go", "package dbtest\n\ntype Fake struct{}\n\nfunc (Fake) Publish() { println(\"DELETE FROM slots\") }\n"), edit: ran("Open", "reset")},
		{name: "a method with the name of one of the kit that sends nothing and calls another", imports: []string{kit}, body: "dbtest.Open(); own{}.Title()", files: alongside(quiet, "libs/pkg/dbtest/title.go", "package dbtest\n\nfunc (d *DB) Title() string { return d.Name() }\n", "e2e/a/own_test.go", "package a\n\ntype own struct{}\n\nfunc (own) Title() {}\n"), edit: ran("Open", "reset")},
		{name: "a method that no recorded test ran, and that opens a connection", imports: []string{kit}, body: "dbtest.Open().Admin()", files: alongside(quiet, "libs/pkg/dbtest/admin.go", "package dbtest\n\nimport \""+pgxPath+"/pgxpool\"\n\nfunc (d *DB) Admin() any { return pgxpool.New }\n"), edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/admin.go DB.Admin, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that no recorded test ran, handed on, with the name of a field", imports: []string{kit}, body: "dbtest.Open(); run(dbtest.Plain)", files: alongside(quiet, "libs/pkg/dbtest/plain.go", "package dbtest\n\nfunc Plain() { println(\"DELETE FROM slots\") }\n", "e2e/a/run_test.go", "package a\n\ntype options struct{ Plain bool }\n\nfunc run(f func()) { f() }\n"), edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/plain.go Plain, which sets a database up and which no recorded test ran as it is now"},
		{name: "the table's name in code that does not name it", imports: []string{kit, storePath}, body: "dbtest.Open(); store.Label(store.Slot{})", files: alongside(quiet, storeFile, "package store\n\ntype Slot struct{ ID int }\n\nfunc Label(s Slot) string { println(s.ID); return \"tasks\" }\n"), edit: ran("Open", "reset")},
		{name: "what it does for every test", imports: []string{kit}, body: "dbtest.Open()", files: quiet, edit: ran("Open", "reset")},
		{name: "the folder of the migrations, and another of its name", imports: []string{kit}, body: "dbtest.Open(); dbtest.Files(\"\")", files: files("db"), edit: ran("Open", "reset", "libs/pkg/dbtest/files.go#Files")},
		{name: "the folder above another of that name", imports: []string{kit}, body: "dbtest.Open(); dbtest.Files(\"\")", files: files("ops\", \"db"), edit: ran("Open", "reset", "libs/pkg/dbtest/files.go#Files"), want: "which may open ops/db/migrations/team/ask.sql, " + namesTasks},
		{name: "a statement of it that names the table", imports: []string{kit}, body: "dbtest.Open()", files: kitFiles(""), edit: ran("Open", "reset"), want: "libs/pkg/dbtest/dbtest.go DB.Fill, " + namesTasks},
		{name: "the table's name, handed to one that puts it into a statement", imports: []string{kit}, body: "dbtest.Open().Count(\"tasks\")", files: quiet, edit: ran("Open", "reset", "DB.Count"), want: handsTasks},
		{name: "the name of a table, of two letters", imports: []string{kit}, body: "dbtest.Open().Count(\"hq\")", files: quiet, edit: ran("Open", "reset", "DB.Count"), change: map[string]string{oldMigration: "CREATE TABLE hq (id int);\n"}, want: "which may hand the name of the table public.hq to the code that sets a database up"},
		{name: "another table's name", imports: []string{kit}, body: "dbtest.Open().Count(\"slots\")", files: quiet, edit: ran("Open", "reset", "DB.Count")},
		{name: "a function's name, handed to one that puts it into a statement", imports: []string{kit}, body: "dbtest.Open().Count(\"close_tasks\")", files: quiet, edit: ran("Open", "reset", "DB.Count"), want: "which may hand the name of the function public.close_tasks to the code that sets a database up"},
		{name: "the name of a table that its rows refer to, handed to one that may remove its rows", imports: []string{kit}, body: "dbtest.Open().Count(\"accounts\")", files: quiet, edit: ran("Open", "reset", "DB.Count"), want: "which may hand the name of the table public.accounts to the code that sets a database up"},
		{name: "a text that says something of the table", imports: []string{kit}, body: "dbtest.Open().Log(\"tasks of a slot\")", files: quiet, edit: ran("Open", "reset")},
		{name: "a name put together of which two letters show", imports: []string{kit}, body: "x := \"ks\"; dbtest.Open().Log(\"ta\" + x)", files: quiet, edit: ran("Open", "reset")},
		{name: "a name that is no constant", imports: []string{kit}, body: "x := \"slots\"; dbtest.Open().Count(x)", files: quiet, edit: ran("Open", "reset", "DB.Count"), want: "which has a statement that takes a name when it is made (a name it hands to libs/pkg/dbtest/dbtest.go DB.Count)"},
		{name: "a text that is no constant, handed to one that makes no statement", imports: []string{kit}, body: "x := \"slots\"; dbtest.Open().Log(x)", files: quiet, edit: ran("Open", "reset")},
		{name: "the table's name in a value that it hands on", imports: []string{kit}, body: "dbtest.Open().Load(t.Context(), dbtest.Rows{Table: \"slots\"}, dbtest.Rows{Table: \"tasks\", Count: 2})", files: quiet, edit: ran("Open", "reset", "DB.Load"), want: handsTasks},
		{name: "another table's name in one", imports: []string{kit}, body: "dbtest.Open().Load(t.Context(), dbtest.Rows{Table: \"slots\", Count: 2})", files: quiet, edit: ran("Open", "reset", "DB.Load")},
		{name: "the table's name in a value of a kit without a function", imports: []string{kit}, body: "run(dbtest.Rows{Table: \"tasks\"})", files: map[string]string{"libs/pkg/dbtest/dbtest.go": "package dbtest\n\ntype Rows struct{ Table string }\n", "e2e/a/run_test.go": "package a\n\nfunc run(rows any) {}\n"}, want: handsTasks},
		{name: "the table's name in a map", imports: []string{kit}, body: "dbtest.Open().Repeat(3, map[string]dbtest.Rows{\"a\": {Table: \"tasks\"}})", files: quiet, edit: ran("Open", "reset", "DB.Repeat"), want: handsTasks},
		{name: "the table's name in a value made elsewhere", imports: []string{kit}, body: "dbtest.Open().Load(t.Context(), rows())", files: alongside(quiet, "e2e/a/rows_test.go", "package a\n\nimport "+kit+"\n\nfunc rows() dbtest.Rows { return dbtest.Rows{Table: \"tasks\"} }\n"), edit: ran("Open", "reset", "DB.Load"), want: "e2e/a/rows_test.go rows, " + handsTasks},
		{name: "a name put together that can be the table's", imports: []string{kit}, body: "x := \"ks\"; dbtest.Open().Load(t.Context(), dbtest.Rows{Table: \"public.tas\" + x})", files: quiet, edit: ran("Open", "reset", "DB.Load"), want: handsTasks},
		{name: "the table's name where nothing puts one into a statement", body: "_ = \"tasks\"", files: quiet},
		{name: "the table's name in a constant that it names", imports: []string{kit, storePath}, body: "dbtest.Open().Load(t.Context(), dbtest.Rows{Table: store.Table})", files: alongside(quiet, storeFile, "package store\n\nconst Table = \"tasks\"\n"), edit: ran("Open", "reset", "DB.Load"), want: "e2e/a/a_test.go TestOld, " + handsTasks},
		{name: "the table's name in a variable that it names", imports: []string{kit, storePath}, body: "dbtest.Open().Load(t.Context(), dbtest.Rows{Table: store.Table})", files: alongside(quiet, storeFile, "package store\n\nvar Table = \"tasks\"\n"), edit: ran("Open", "reset", "DB.Load"), want: "e2e/a/a_test.go TestOld, " + handsTasks},
		{name: "the table's name, handed by code that names no function of the kit's package", imports: []string{storePath}, body: "store.Run()", files: alongside(quiet, storeFile, "package store\n\nimport \""+mp+"libs/open\"\n\nfunc Run() { open.Open().Count(\"tasks\") }\n",
			"libs/open/open.go", "package open\n\nimport "+kit+"\n\nfunc Open() *dbtest.DB { return dbtest.Open() }\n"), edit: ran("Open", "reset", "DB.Count"), want: storeFile + " Run, " + handsTasks},
		{name: "the table's name in code that does not name the kit", imports: []string{kit, storePath}, body: "dbtest.Open(); store.Path()", files: alongside(quiet, storeFile, "package store\n\nfunc Path() string { return \"tasks\" }\n"), edit: ran("Open", "reset")},
		{name: "a function that no recorded test ran", imports: []string{kit}, body: "dbtest.Open().Seed()", files: quiet, edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/dbtest.go DB.Seed, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that no recorded test ran, and that calls another", imports: []string{kit}, body: "dbtest.Clear()", files: quiet, edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/dbtest.go Clear, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that no recorded test ran, and that calls a method", imports: []string{kit}, body: "dbtest.Open().Twice()", files: quiet, edit: ran("Open", "reset", "DB.Seed"), want: "which calls libs/pkg/dbtest/dbtest.go DB.Twice, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that no recorded test ran, and that calls itself", imports: []string{kit}, body: "dbtest.Open().Again(2)", files: quiet, edit: ran("Open", "reset", "DB.Seed"), want: "which calls libs/pkg/dbtest/dbtest.go DB.Again, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that no recorded test ran, and that sends what it is handed", imports: []string{kit}, body: "dbtest.Open().Run(\"DELETE FROM slots\")", files: alongside(quiet, "libs/pkg/dbtest/run.go", "package dbtest\n\nvar conn interface{\n\tExec(statement string)\n\tClose()\n}\n\nfunc (*DB) Run(statement string) { conn.Exec(statement); conn.Close() }\n"), edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/run.go DB.Run, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that no recorded test ran, and that opens a connection", imports: []string{kit}, body: "dbtest.Of().Dial()", files: alongside(quiet, "libs/pkg/dbtest/dial.go", "package dbtest\n\nimport \""+pgxPath+"\"\n\ntype World struct{}\n\nfunc Of() *World { return nil }\n\nfunc (*World) Dial() { pgx.Connect(nil, \"\") }\n"), edit: ran("libs/pkg/dbtest/dial.go#Of"), want: "which calls libs/pkg/dbtest/dial.go World.Dial, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that no recorded test ran, and that sends nothing itself", imports: []string{kit}, body: "_ = dbtest.WithMore()", files: alongside(quiet, "libs/pkg/dbtest/option.go", "package dbtest\n\ntype Option func(*DB)\n\nfunc WithMore() Option { return func(d *DB) { d.table = \"more\" } }\n"), edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/option.go WithMore, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that no recorded test ran, handed on", imports: []string{kit}, body: "run(dbtest.Clear)", files: alongside(quiet, "e2e/a/run_test.go", "package a\n\nfunc run(f func()) { f() }\n"), edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/dbtest.go Clear, which sets a database up and which no recorded test ran as it is now"},
		{name: "a method that no recorded test ran, handed on", imports: []string{kit}, body: "run(dbtest.Open().Seed)", files: alongside(quiet, "e2e/a/run_test.go", "package a\n\nfunc run(f func()) { f() }\n"), edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/dbtest.go DB.Seed, which sets a database up and which no recorded test ran as it is now"},
		{name: "one that puts a name into a statement, handed on", imports: []string{kit}, body: "x, drop := \"slots\", dbtest.Open().Drop; drop(x)", files: quiet, edit: ran("Open", "reset", "DB.Drop"), want: "(a name it hands to libs/pkg/dbtest/dbtest.go DB.Drop)"},
		{name: "a field with the name of a function that no recorded test ran", imports: []string{kit}, body: "dbtest.Open(); x := struct{ Seed int }{1}; _ = x.Seed", files: quiet, edit: ran("Open", "reset")},
		{name: "one that puts a name into a statement and that an import with a dot names, handed on", imports: []string{". " + kit}, body: "x, wipe := \"slots\", Wipe; wipe(x)", files: alongside(quiet, "libs/pkg/dbtest/wipe.go", "package dbtest\n\nfunc Wipe(table string) { println(\"TRUNCATE \" + table) }\n"), edit: ran("libs/pkg/dbtest/wipe.go#Wipe"), want: "(a name it hands to libs/pkg/dbtest/wipe.go Wipe)"},
		{name: "a function that does another thing for another number, handed on", imports: []string{kit}, body: "pick := dbtest.Make; pick(1)", files: alongside(quiet, "libs/pkg/dbtest/make.go", makes), edit: ran("DB.fill", "libs/pkg/dbtest/make.go#Make"), want: "which calls libs/pkg/dbtest/make.go Make, which sets a database up and holds the name of the table public.tasks"},
		{name: "a function that no recorded test ran, of a parameter that hides one from outside", imports: []string{kit}, body: "func(x *dbtest.DB) { x.Seed(); _ = func(x testing.TB) {} }(dbtest.Open())", files: quiet, edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/dbtest.go DB.Seed, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that does another thing for another number", imports: []string{kit}, body: "dbtest.Make(1)", files: alongside(quiet, "libs/pkg/dbtest/make.go", makes), edit: ran("DB.fill", "libs/pkg/dbtest/make.go#Make"), want: "which calls libs/pkg/dbtest/make.go Make, which sets a database up and holds the name of the table public.tasks"},
		{name: "a function that does another thing for another number, handed a function too", imports: []string{kit}, body: "dbtest.Pick(1, nil)", files: alongside(quiet, "libs/pkg/dbtest/make.go", makes), edit: ran("DB.fill", "libs/pkg/dbtest/make.go#Pick"), want: "which calls libs/pkg/dbtest/make.go Pick, which sets a database up and holds the name of the table public.tasks"},
		{name: "a function that holds the name, handed a function", imports: []string{kit}, body: "dbtest.Each(func() {}, nil)", files: alongside(quiet, "libs/pkg/dbtest/make.go", makes), edit: ran("DB.fill", "libs/pkg/dbtest/make.go#Each")},
		{name: "a function that holds the name, handed a value that it asks for one", imports: []string{kit}, body: "dbtest.Each(func() {}, own{})", files: alongside(quiet, "libs/pkg/dbtest/make.go", makes, "e2e/a/own_test.go", "package a\n\ntype own struct{}\n\nfunc (own) Do() {}\n"), edit: ran("DB.fill", "libs/pkg/dbtest/make.go#Each"), want: "(a name it hands to libs/pkg/dbtest/make.go Each)"},
		{name: "a function that holds the name, handed nothing", imports: []string{kit}, body: "dbtest.Both()", files: alongside(quiet, "libs/pkg/dbtest/make.go", makes), edit: ran("DB.fill", "libs/pkg/dbtest/make.go#Both")},
		{name: "a value of a type of the workspace, handed to one that asks it for its table", imports: []string{kit, storePath}, body: "dbtest.Save(store.Slot{ID: 1})", files: saves("func Save(row interface{ Table() string }) { println(\"INSERT INTO \" + row.Table()) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a value of a type that the kit takes from the workspace", imports: []string{kit, storePath}, body: "dbtest.Save(store.Slot{ID: 1})", files: saves("func Save(row store.Slot) { println(\"INSERT INTO \" + row.Table()) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a value of a type that the kit takes as a parameter", imports: []string{kit, storePath}, body: "dbtest.Save(store.Slot{ID: 1})", files: saves("func Save[T interface{ Table() string }](row T) { println(\"INSERT INTO \" + row.Table()) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a type of the workspace, handed to one that asks it for its table", imports: []string{kit, storePath}, body: "dbtest.Save[store.Slot]()", files: saves("func Save[T interface{ Table() string }]() { var row T; println(\"INSERT INTO \" + row.Table()) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "two types, handed to one that asks one for its table", imports: []string{kit, storePath}, body: "dbtest.Save[int, *store.Slot]()", files: saves("func Save[N any, T interface{ Table() string }]() { var row T; println(\"INSERT INTO \" + row.Table()) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a type of Go, handed to one that puts a name into a statement", imports: []string{kit}, body: "dbtest.Save[map[string]int]()", files: saves("func Save[T any]() { x := \"slots\"; println(\"INSERT INTO \" + x) }"), edit: ran(saveFile + "#Save")},
		{name: "one that takes a type, handed on", imports: []string{kit, storePath}, body: "run(dbtest.Save[store.Slot])", files: alongside(saves("func Save[T interface{ Table() string }]() { var row T; println(\"INSERT INTO \" + row.Table()) }"), "e2e/a/run_test.go", "package a\n\nfunc run(f func()) { f() }\n"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a value of any type, handed to one that looks at its type", imports: []string{kit, storePath}, body: "dbtest.Save(store.Slot{ID: 1})", files: saves("func Save(row any) { println(\"INSERT INTO \" + row.(interface{ Table() string }).Table()) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a value of any type, handed to one that looks at its type and writes a number", imports: []string{kit, storePath}, body: "dbtest.Save(store.Slot{ID: 1})", files: saves("func Save(row any) { println(\"INSERT INTO \"+row.(interface{ Table() string }).Table(), fmt.Sprintf(\"%d\", 1)) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a number, handed to one that looks at the type of a value", imports: []string{kit}, body: "dbtest.Save(1)", files: saves("func Save(row any) { println(\"INSERT INTO \" + row.(interface{ Table() string }).Table()) }"), edit: ran(saveFile + "#Save")},
		{name: "a map of values of a type of the workspace, handed to one that asks them for their table", imports: []string{kit, storePath}, body: "dbtest.Save(map[string]store.Slot{\"a\": {ID: 1}})", files: saves("func Save(rows map[string]store.Slot) { println(\"INSERT INTO \" + rows[\"a\"].Table()) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a map by values of a type of the workspace, handed to one that asks them for their table", imports: []string{kit, storePath}, body: "dbtest.Save(map[store.Slot]string{{ID: 1}: \"a\"})", files: saves("func Save(rows map[store.Slot]string) { for row := range rows { println(\"INSERT INTO \" + row.Table()) } }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a map of another table's name, handed to one that puts a name into a statement", imports: []string{kit}, body: "dbtest.Save(map[string]any{\"table\": \"slots\"})", files: saves("func Save(row map[string]any) { println(\"INSERT INTO \" + row[\"table\"].(string)) }"), edit: ran(saveFile + "#Save")},
		{name: "nothing, handed to one that puts a name into a statement", imports: []string{kit}, body: "dbtest.Save(nil)", files: saves("func Save(names []string) { x := \"slots\"; println(\"INSERT INTO \"+x, names) }"), edit: ran(saveFile + "#Save")},
		{name: "a map of nothing, handed to one that puts a name into a statement", imports: []string{kit}, body: "dbtest.Save(map[string]any{\"id\": nil})", files: saves("func Save(row map[string]any) { x := \"slots\"; println(\"INSERT INTO \"+x, row) }"), edit: ran(saveFile + "#Save")},
		{name: "a value of any type, handed to one that reflects on it", imports: []string{kit, storePath}, body: "x := 1; dbtest.Save(x)", files: saves("func Save(row any) { println(\"INSERT INTO \" + reflect.TypeOf(row).Name()) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a value of any type, handed to one that prints its type", imports: []string{kit, storePath}, body: "x := 1; dbtest.Save(x)", files: saves("func Save(row any) { println(\"INSERT INTO \" + fmt.Sprintf(\"%T\", row)) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a value of any type, handed to one that has a library make the statement", imports: []string{kit, storePath}, body: "x := 1; dbtest.Save(x)", files: saves("func Save(row any) { gorm.Create(row) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a value of any type, handed to one that puts another name into a statement", imports: []string{kit, storePath}, body: "x := 1; dbtest.Save(\"slots\", x)", files: saves("func Save(table string, row any) { println(\"INSERT INTO \" + table, row) }"), edit: ran(saveFile + "#Save")},
		{name: "a value of a type of the workspace, handed to one whose statements are all there", imports: []string{kit, storePath}, body: "dbtest.Save(store.Slot{ID: 1})", files: saves("func Save(row store.Slot) { println(\"INSERT INTO slots VALUES (1)\", row) }"), edit: ran(saveFile + "#Save")},
		{name: "what every test hands on, to one that puts a name into a statement", imports: []string{kit}, body: "x := func() {}; dbtest.Save(t, t.Context(), x, 1)", files: saves("func Save(t *testing.T, ctx context.Context, done func(), n int) { println(\"INSERT INTO \" + t.Name(), ctx, done, n) }"), edit: ran(saveFile + "#Save")},
		{name: "a list and a channel of numbers, handed to one that puts a name into a statement", imports: []string{kit}, body: "x, y := []int{1}, make(chan string); dbtest.Save(x, y)", files: saves("func Save(rows []int, done chan string) { println(\"INSERT INTO \" + tables[rows[0]], done) }\n\nvar tables = []string{\"slots\"}"), edit: ran(saveFile + "#Save")},
		{name: "a transaction, handed to one that puts a name into a statement", imports: []string{kit}, body: "x := begin(); dbtest.Save(x)", files: alongside(saves("func Save(tx pgx.Tx) { x := \"slots\"; println(\"INSERT INTO \"+x, tx) }"), "e2e/a/begin_test.go", "package a\n\nimport \""+pgxPath+"\"\n\nfunc begin() pgx.Tx { return nil }\n"), edit: ran(saveFile + "#Save")},
		{name: "a name that the library of the database makes", imports: []string{kit}, body: "x := name(); dbtest.Save(x)", files: alongside(saves("func Save(table pgx.Identifier) { println(\"INSERT INTO \" + table.Sanitize()) }"), "e2e/a/name_test.go", "package a\n\nimport \""+pgxPath+"\"\n\nfunc name() pgx.Identifier { return nil }\n"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a file of rows, handed to one that puts a name into a statement", imports: []string{kit}, body: "dbtest.Save(\"testdata/rows.yaml\")", files: saves("func Save(file string) { println(\"INSERT INTO \" + tableOf(file)) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a file of rows beside the test, handed to one that puts a name into a statement", imports: []string{kit}, body: "dbtest.Save(\"rows.json\")", files: saves("func Save(file string) { println(\"INSERT INTO \" + tableOf(file)) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a folder of rows, handed to one that puts a name into a statement", imports: []string{kit}, body: "dbtest.Save(\"testdata/rows\")", files: saves("func Save(folder string) { println(\"INSERT INTO \" + tableOf(folder)) }"), edit: ran(saveFile + "#Save"), want: asksSave},
		{name: "a function that a variable holds", imports: []string{kit}, body: "dbtest.Save(1)", files: saves("var Save = func(n int) { println(\"INSERT INTO slots VALUES (1)\", n) }"), edit: ran("Open", "reset"), want: "which calls " + saveFile + " Save, which sets a database up and which no recorded test ran as it is now"},
		{name: "a number, handed to a method that sends nothing and holds the name", imports: []string{kit}, body: "dbtest.Open().Kind(1).Stock()", files: alongside(quiet, "libs/pkg/dbtest/kind.go", "package dbtest\n\nfunc (d *DB) Kind(n int) *DB { d.table = []string{\"slots\", \"tasks\"}[n]; return d }\n"), edit: ran("Open", "reset", "DB.Stock", "DB.fill"), want: "which calls libs/pkg/dbtest/kind.go DB.Kind, which sets a database up and holds the name of the table public.tasks"},
		{name: "a method that sends nothing and holds the name, handed nothing", imports: []string{kit}, body: "dbtest.Open().Kinds()", files: alongside(quiet, "libs/pkg/dbtest/kind.go", "package dbtest\n\nfunc (d *DB) Kinds() []string { return []string{\"slots\", \"tasks\"} }\n"), edit: ran("Open", "reset")},
		{name: "a word of which it may make the name", imports: []string{kit}, body: "dbtest.Save(\"Task\")", files: saves("func Save(kind string) { println(\"INSERT INTO \" + many(kind)) }"), edit: ran(saveFile + "#Save"), want: `which calls libs/pkg/dbtest/save.go Save, which sets a database up and may make the name of the view public.open_tasks of "Task"`},
		{name: "a word of which it may make the name, in a value", imports: []string{kit}, body: "dbtest.Open().Load(t.Context(), dbtest.Rows{Table: \"task:1\"})", files: quiet, edit: ran("Open", "reset", "DB.Load"), want: `and may make the name of the view public.open_tasks of "task:1"`},
		{name: "a word of which it may make a name of two words", imports: []string{kit}, body: "dbtest.Save(\"OpenTask\")", files: saves("func Save(kind string) { println(\"SELECT 1 FROM \" + snake(kind)) }"), edit: ran(saveFile + "#Save"), want: `and may make the name of the view public.open_tasks of "OpenTask"`},
		{name: "a word of which it may make a name with another end", imports: []string{kit}, body: "dbtest.Save(\"entry\")", files: saves("func Save(kind string) { println(\"SELECT 1 FROM \" + many(kind)) }"), edit: ran(saveFile + "#Save"), change: map[string]string{oldMigration: "CREATE TABLE entries (id int);\n"}, want: `and may make the name of the table public.entries of "entry"`},
		{name: "a word of which it makes no name, for its statements are all there", imports: []string{kit}, body: "dbtest.Save(\"task\")", files: saves("func Save(label string) { println(\"INSERT INTO slots VALUES (1)\", label) }"), edit: ran(saveFile + "#Save")},
		{name: "a word of two letters", imports: []string{kit}, body: "dbtest.Save(\"ta\")", files: saves("func Save(kind string) { println(\"INSERT INTO \" + kind) }"), edit: ran(saveFile + "#Save")},
		{name: "a name that is no constant, in a value that it hands on", imports: []string{kit}, body: "x := \"slots\"; dbtest.Open().Load(t.Context(), dbtest.Rows{Table: x})", files: quiet, edit: ran("Open", "reset", "DB.Load"), want: "(a name it hands to libs/pkg/dbtest/dbtest.go DB.Load)"},
		{name: "a name that is no constant, in a map", imports: []string{kit}, body: "x := \"slots\"; dbtest.Open().Named(map[string]bool{x: true})", files: alongside(quiet, "libs/pkg/dbtest/named.go", "package dbtest\n\nfunc (d *DB) Named(names map[string]bool) { for name := range names { println(\"DELETE FROM \" + name) } }\n"), edit: ran("Open", "reset", "libs/pkg/dbtest/named.go#DB.Named"), want: "(a name it hands to libs/pkg/dbtest/named.go DB.Named)"},
		{name: "names that are constants, in a map", imports: []string{kit}, body: "dbtest.Open().Named(map[string]bool{\"slots\": true, \"holds\": false})", files: alongside(quiet, "libs/pkg/dbtest/named.go", "package dbtest\n\nfunc (d *DB) Named(names map[string]bool) { for name := range names { println(\"DELETE FROM \" + name) } }\n"), edit: ran("Open", "reset", "libs/pkg/dbtest/named.go#DB.Named")},
		{name: "a value that holds no text, handed to one that puts names into a statement", imports: []string{kit}, body: "x := dbtest.Node{}; dbtest.Open().Walk(&x)", files: alongside(quiet, "libs/pkg/dbtest/node.go", "package dbtest\n\ntype Node struct {\n\tNext *Node\n\tCount int\n}\n\nfunc (d *DB) Walk(n *Node) { println(\"DELETE FROM \" + d.table) }\n"), edit: ran("Open", "reset", "libs/pkg/dbtest/node.go#DB.Walk")},
		{name: "a name that is no constant, handed to a function that an import with a dot names", imports: []string{". " + kit}, body: "x := \"slots\"; Wipe(x)", files: alongside(quiet, "libs/pkg/dbtest/wipe.go", "package dbtest\n\nfunc Wipe(table string) { println(\"TRUNCATE \" + table) }\n"), edit: ran("libs/pkg/dbtest/wipe.go#Wipe"), want: "(a name it hands to libs/pkg/dbtest/wipe.go Wipe)"},
		{name: "a name that it hands to its other package", imports: []string{kit}, body: "dbtest.Main()", files: alongside(quiet,
			"libs/pkg/dbtest/main.go", "package dbtest\n\nimport \""+mp+"libs/more/dbtest\"\n\nfunc Main() { dbtest.Wipe(\"tasks\") }\n",
			"libs/more/dbtest/wipe.go", "package dbtest\n\nfunc Wipe(table string) { println(\"TRUNCATE \" + table) }\n"), edit: func(in *testimpact.Input) {
			ran("libs/pkg/dbtest/main.go#Main", "libs/more/dbtest/wipe.go#Wipe")(in)
			in.Config.Database.SetupCode = append(slices.Clone(in.Config.Database.SetupCode), "libs/more/dbtest/")
		}},
		{name: "a function that no recorded test ran, and that starts a program", imports: []string{kit}, body: "dbtest.Dump()", files: quiet, edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/dbtest.go Dump, which sets a database up and which no recorded test ran as it is now"},
		{name: "a method that no recorded test ran, and that starts a program", imports: []string{kit}, body: "dbtest.Open().Restore()", files: alongside(quiet, "libs/pkg/dbtest/restore.go", "package dbtest\n\nimport \"os/exec\"\n\nfunc (d *DB) Restore() { exec.Command(\"restore\").Run() }\n"), edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/restore.go DB.Restore, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that no recorded test ran, of a value from another package", imports: []string{storePath}, body: "store.Run()", files: alongside(quiet, storeFile, "package store\n\nimport \""+mp+"libs/open\"\n\nfunc Run() { open.Open().Seed() }\n",
			"libs/open/open.go", "package open\n\nimport "+kit+"\n\nfunc Open() *dbtest.DB { return dbtest.Open() }\n"), edit: ran("Open", "reset"), want: storeFile + " Run, which calls libs/pkg/dbtest/dbtest.go DB.Seed"},
		{name: "a name that is no constant among many", imports: []string{kit}, body: "x := \"slots\"; dbtest.Open().Fills(1, \"slots\", \"slots\", x)", files: quiet, edit: ran("Open", "reset", "DB.Fills"), want: "(a name it hands to libs/pkg/dbtest/dbtest.go DB.Fills)"},
		{name: "a name that is no constant before others", imports: []string{kit}, body: "x := \"slots\"; dbtest.Open().Fills(1, x, \"slots\")", files: quiet, edit: ran("Open", "reset", "DB.Fills"), want: "(a name it hands to libs/pkg/dbtest/dbtest.go DB.Fills)"},
		{name: "two names that one function gives", imports: []string{kit}, body: "dbtest.Swap(names())", files: alongside(quiet, "libs/pkg/dbtest/swap.go", "package dbtest\n\nfunc Swap(a, b string) { println(\"DELETE FROM \"+a, \"DELETE FROM \"+b) }\n", "e2e/a/names_test.go", "package a\n\nfunc names() (a, b string) { return \"slots\", \"holds\" }\n"), edit: ran("libs/pkg/dbtest/swap.go#Swap"), want: "(a name it hands to libs/pkg/dbtest/swap.go Swap)"},
		{name: "a name that is no constant, handed to one that calls others", imports: []string{kit}, body: "x := \"slots\"; dbtest.Open().Drop(x)", files: quiet, edit: ran("Open", "reset", "DB.Drop"), want: "(a name it hands to libs/pkg/dbtest/dbtest.go DB.Drop)"},
		{name: "names that are constants, many", imports: []string{kit}, body: "dbtest.Open().Fills(1, \"slots\", \"slots\")", files: quiet, edit: ran("Open", "reset", "DB.Fills")},
		{name: "a list of names that is no constant", imports: []string{kit}, body: "x := []string{\"slots\"}; dbtest.Open().All(x)", files: quiet, edit: ran("Open", "reset", "DB.All"), want: "(a name it hands to libs/pkg/dbtest/dbtest.go DB.All)"},
		{name: "a list with a name that is no constant", imports: []string{kit}, body: "x := \"slots\"; dbtest.Open().All([]string{\"slots\", x})", files: quiet, edit: ran("Open", "reset", "DB.All"), want: "(a name it hands to libs/pkg/dbtest/dbtest.go DB.All)"},
		{name: "a list of names that are constants", imports: []string{kit}, body: "dbtest.Open().All([]string{\"slots\", \"holds\"})", files: quiet, edit: ran("Open", "reset", "DB.All")},
		{name: "a value that holds a name, handed on by its address", imports: []string{kit}, body: "x := dbtest.Rows{Table: \"slots\"}; dbtest.Open().Put(&x)", files: alongside(quiet, "libs/pkg/dbtest/put.go", puts), edit: ran("Open", "reset", "libs/pkg/dbtest/put.go#DB.Put"), want: "(a name it hands to libs/pkg/dbtest/put.go DB.Put)"},
		{name: "a value written out, handed on by its address", imports: []string{kit}, body: "dbtest.Open().Put(&dbtest.Rows{Table: \"slots\"})", files: alongside(quiet, "libs/pkg/dbtest/put.go", puts), edit: ran("Open", "reset", "libs/pkg/dbtest/put.go#DB.Put")},
		{name: "nothing, handed to one that puts names into a statement", imports: []string{kit}, body: "dbtest.Open().Put(nil)", files: alongside(quiet, "libs/pkg/dbtest/put.go", puts), edit: ran("Open", "reset", "libs/pkg/dbtest/put.go#DB.Put")},
		{name: "a name that is no constant, in a map by numbers", imports: []string{kit}, body: "x := \"slots\"; dbtest.Open().Numbered(map[int]string{1: x})", files: alongside(quiet, "libs/pkg/dbtest/put.go", puts), edit: ran("Open", "reset", "libs/pkg/dbtest/put.go#DB.Numbered"), want: "(a name it hands to libs/pkg/dbtest/put.go DB.Numbered)"},
		{name: "a function that a recorded test ran", imports: []string{kit}, body: "dbtest.Open().Seed()", files: quiet, edit: ran("Open", "reset", "DB.Seed")},
		{name: "a function that no recorded test ran, and that sends nothing", imports: []string{kit}, body: "dbtest.Open().Name()", files: quiet, edit: ran("Open", "reset")},
		{name: "a function of the same name that takes other arguments", imports: []string{kit}, body: "dbtest.Open(); logs.Seed(1)", files: quiet, edit: ran("Open", "reset")},
		{name: "a function of the same name that takes fewer arguments", imports: []string{kit}, body: "dbtest.Open(); logs.Fills()", files: quiet, edit: ran("Open", "reset")},
		{name: "a function that no recorded test ran, of a variable with the name of a parameter", imports: []string{kit}, body: "{ t := dbtest.Open(); t.Seed() }", files: quiet, edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/dbtest.go DB.Seed, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that no recorded test ran, of the variable of a loop with the name of a parameter", imports: []string{kit}, body: "for _, t := range []*dbtest.DB{dbtest.Open()} { t.Seed() }", files: quiet, edit: ran("Open", "reset"), want: "which calls libs/pkg/dbtest/dbtest.go DB.Seed, which sets a database up and which no recorded test ran as it is now"},
		{name: "a method of the same name of a type from outside", imports: []string{kit}, body: "dbtest.Open(); func(x testing.TB) { x.Seed() }(t)", files: quiet, edit: ran("Open", "reset")},
		{name: "a function of the same name from outside", imports: []string{kit, `"example.org/kept"`}, body: "dbtest.Open(); kept.Seed()", files: quiet, edit: ran("Open", "reset")},
		{name: "a method of the same name of a type from outside, by its address", imports: []string{kit}, body: "dbtest.Open(); func(x *testing.T) { x.Seed() }(t)", files: quiet, edit: ran("Open", "reset")},
		{name: "a method of the same name of a type from outside, by a name for two of them", imports: []string{kit}, body: "dbtest.Open(); func(x testing.TB) { x.Seed(); _ = func(x testing.TB) {} }(t)", files: quiet, edit: ran("Open", "reset")},
		{name: "two names that a function gives, handed to a method", imports: []string{kit}, body: "dbtest.Open().Swap(names())", files: alongside(quiet, "libs/pkg/dbtest/swap.go", "package dbtest\n\nfunc (d *DB) Swap(a, b string) { println(\"DELETE FROM \"+a, \"DELETE FROM \"+b) }\n", "e2e/a/names_test.go", "package a\n\nfunc names() (a, b string) { return \"slots\", \"holds\" }\n"), edit: ran("Open", "reset", "libs/pkg/dbtest/swap.go#DB.Swap"), want: "(a name it hands to libs/pkg/dbtest/swap.go DB.Swap)"},
		{name: "a method of the same name in a package that cannot hold the kit", imports: []string{kit, storePath}, body: "dbtest.Open(); store.Run()", files: alongside(quiet,
			"libs/pkg/dbtest/sower.go", "package dbtest\n\ntype Sower interface{ Seed() }\n",
			storeFile, "package store\n\nimport _ \""+mp+"libs/logs\"\n\ntype own struct{}\n\nfunc (own) Seed() {}\n\nfunc Run() { own{}.Seed() }\n",
			"libs/logs/logs.go", "package logs\n"), edit: ran("Open", "reset")},
		{name: "a function that no recorded test ran, by an interface of a package that does not know the kit", imports: []string{kit, storePath}, body: "store.Run(dbtest.Open())", files: alongside(quiet, storeFile, "package store\n\nfunc Run(x interface{ Seed() }) { x.Seed() }\n"), edit: ran("Open", "reset"),
			want: storeFile + " Run, which calls libs/pkg/dbtest/dbtest.go DB.Seed, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that no recorded test ran, taken as a value of an interface of a package that does not know the kit", imports: []string{kit, storePath}, body: "store.Run(dbtest.Open())", files: alongside(quiet, storeFile, "package store\n\nfunc Run(x interface{ Seed() }) { f := x.Seed; f() }\n"), edit: ran("Open", "reset"),
			want: storeFile + " Run, which calls libs/pkg/dbtest/dbtest.go DB.Seed, which sets a database up and which no recorded test ran as it is now"},
		{name: "a function that no recorded test ran, by an interface of a package that does not know the kit, beside one of the kit", imports: []string{`"` + mp + `libs/rig"`, storePath}, body: "store.Run(rig.Open())", files: alongside(quiet, storeFile, "package store\n\nfunc Run(x interface{ Seed() }) { x.Seed() }\n", "libs/pkg/dbtest/seeder.go", "package dbtest\n\ntype seeder interface{ Seed() }\n",
			"libs/rig/rig.go", "package rig\n\nimport "+kit+"\n\nfunc Open() *dbtest.DB { return dbtest.Open() }\n"), edit: ran("Open", "reset"),
			want: storeFile + " Run, which calls libs/pkg/dbtest/dbtest.go DB.Seed, which sets a database up and which no recorded test ran as it is now"},
		{name: "the table's name, handed to one that puts it into a statement by such an interface", imports: []string{kit, storePath}, body: "store.Run(dbtest.Open())", files: alongside(quiet, storeFile, "package store\n\ntype Counter interface{ Count(table string) }\n\nfunc Run(x Counter) { x.Count(\"tasks\") }\n"), edit: ran("Open", "reset", "DB.Count"),
			want: storeFile + " Run, " + handsTasks},
		{name: "a statement that is not all there, in code that it calls", imports: []string{kit}, body: "dbtest.Open().Restock()", files: alongside(quiet,
			"libs/pkg/dbtest/restock.go", "package dbtest\n\nimport "+storePath+"\n\nfunc (d *DB) Restock() { store.Put(\"slots\") }\n",
			storeFile, "package store\n\nfunc Put(table string) { println(\"INSERT INTO \" + table) }\n"), edit: ran("Open", "reset", "libs/pkg/dbtest/restock.go#DB.Restock"), want: storeFile + " Put, which has a statement that takes a name when it is made (INTO {})"},
		{name: "start code of it that a landing changed", imports: []string{kit}, body: "dbtest.Open()", files: alongside(quiet, startFile, starts+"println(\"DELETE FROM slots\") }\n"), landed: map[string]string{startFile: starts + "x := \"slots\"; println(\"DELETE FROM \" + x) }\n"}, edit: ran("Open", "reset"), want: startFile + anew},
		{name: "start code of it that calls what a landing changed", imports: []string{kit}, body: "dbtest.Open()", files: alongside(quiet, startFile, starts+"clear() }\n", "libs/pkg/dbtest/clear.go", "package dbtest\n\nfunc clear() {}\n"), landed: map[string]string{"libs/pkg/dbtest/clear.go": "package dbtest\n\nfunc clear() { println(\"DELETE FROM slots\") }\n"}, edit: ran("Open", "reset"), want: startFile + anew},
		{name: "start code of it that a landing changed, and that sends nothing", imports: []string{kit}, body: "dbtest.Open()", files: alongside(quiet, startFile, starts+"println(1) }\n"), landed: map[string]string{startFile: starts + "println(2) }\n"}, edit: ran("Open", "reset")},
		{name: "start code of it that is as it was", imports: []string{kit}, body: "dbtest.Open()", files: alongside(quiet, startFile, starts+"x := \"slots\"; println(\"DELETE FROM \" + x) }\n"), edit: ran("Open", "reset")},
		{name: "a test of the kit itself", imports: []string{kit}, body: "", files: quiet, edit: func(in *testimpact.Input) {
			ran("Open", "reset")(in)
			in.Config.Database.SetupCode = append(slices.Clone(in.Config.Database.SetupCode), "e2e/a/")
			src := in.Source.(source)
			src.updated["e2e/a/a_test.go"] = strings.Replace(src.updated["e2e/a/a_test.go"], "{\n", "{\n\tdbtest.Open()\n", 1)
		}, want: "libs/pkg/dbtest/dbtest.go reset, which reads the catalog (pg_class)"},
		{name: "a test of the kit itself, that calls what no recorded test ran", imports: []string{kit}, body: "dbtest.Plain()", files: alongside(quiet, "libs/pkg/dbtest/plain.go", "package dbtest\n\nfunc Plain() { println(\"DELETE FROM slots\") }\n"), edit: func(in *testimpact.Input) {
			ran("Open", "reset")(in)
			in.Config.Database.SetupCode = append(slices.Clone(in.Config.Database.SetupCode), "e2e/a/")
		}},
		{name: "the migrations it applies itself", imports: []string{kit}, body: "dbtest.Apply()", files: alongside(quiet,
			"libs/pkg/dbtest/apply.go", "package dbtest\n\nimport \""+mp+"libs/pkg/db\"\n\nfunc Apply() { db.Migrate() }\n",
			"libs/pkg/db/migrate.go", "package db\n\nfunc Migrate() { println(\"SELECT 1 FROM tasks\") }\n"), edit: ran("Open", "reset", "libs/pkg/dbtest/apply.go#Apply")},
		{name: "the migrations that the test applies", imports: []string{`"` + mp + `libs/pkg/db"`}, body: "db.Migrate()", files: map[string]string{
			"libs/pkg/db/migrate.go": "package db\n\nfunc Migrate() { println(\"SELECT 1 FROM tasks\") }\n"}, want: "libs/pkg/db/migrate.go Migrate, " + namesTasks},
		{name: "code of another package that is handed to it", imports: []string{kit, storePath}, body: "dbtest.Main(store.Reads)", files: alongside(quiet, "libs/pkg/dbtest/main.go", "package dbtest\n\nfunc Main(f any) {}\n", storeFile, "package store\n\n"+readsIt), edit: ran("Open", "reset", "libs/pkg/dbtest/main.go#Main"), want: namesTasks},
		{name: "code of another package that is handed to it with the files", imports: []string{kit, storePath, `"` + mp + `db"`}, body: "dbtest.Main(db.With(store.Reads))", files: alongside(quiet, "libs/pkg/dbtest/main.go", "package dbtest\n\nfunc Main(f any) {}\n", storeFile, "package store\n\n"+readsIt,
			"db/embed.go", "package db\n\ntype files struct{}\n\nfunc With(f any) any { return files{} }\n\nfunc (files) Open(name string) {}\n\nfunc Roles() {}\n"), edit: ran("Open", "reset", "libs/pkg/dbtest/main.go#Main"), want: namesTasks},
		{name: "a value that is handed to it", imports: []string{kit}, body: "var x struct{ y struct{ z int } }; dbtest.Main(x.y.z)", files: alongside(quiet, "libs/pkg/dbtest/main.go", "package dbtest\n\nfunc Main(f any) {}\n"), edit: ran("Open", "reset", "libs/pkg/dbtest/main.go#Main")},
		{name: "the files that a test hands to a method of its own", imports: []string{kit, `"` + mp + `db"`}, body: "dbtest.Open(); own{}.apply(db.Files())", files: alongside(quiet, "e2e/a/own_test.go", "package a\n\ntype own struct{}\n\nfunc (own) apply(files any) {}\n",
			"db/embed.go", "package db\n\ntype files struct{}\n\nfunc Files() any { return files{} }\n\nfunc (files) Open(name string) {}\n\nfunc Roles() {}\n"), edit: ran("Open", "reset"), want: "db/embed.go files.Open, which reads the embedded migrations"},
		{name: "the files it applies are read for every test", imports: []string{kit, `"` + mp + `db"`}, body: "dbtest.Main(db.Files())", files: func() map[string]string {
			files := maps.Clone(quiet)
			files["libs/pkg/dbtest/main.go"] = "package dbtest\n\nfunc Main(files any) {}\n"
			files["db/embed.go"] = "package db\n\ntype files struct{}\n\nfunc Files() any { return files{} }\n\nfunc (files) Open(name string) {}\n\nfunc Roles() {}\n"
			return files
		}(), edit: ran("Open", "reset", "libs/pkg/dbtest/main.go#Main")},
		{name: "the files it applies, handed to one that puts a name into a statement", imports: []string{kit, `"` + mp + `db"`}, body: "dbtest.Main(db.Files())", files: alongside(quiet,
			"libs/pkg/dbtest/main.go", "package dbtest\n\nimport \"io/fs\"\n\nfunc Main(files fs.FS) { println(\"TRUNCATE \" + first(files)) }\n",
			"db/embed.go", "package db\n\ntype files struct{}\n\nfunc Files() any { return files{} }\n\nfunc (files) Open(name string) {}\n\nfunc Roles() {}\n"), edit: ran("Open", "reset", "libs/pkg/dbtest/main.go#Main")},
	})
}

// What a function of the kit does its statements need not show. The recorded
// tests that ran it answer for it: where each of them used what the migration
// touches, so may the test that calls it now.
func TestTheTestsThatRanAFunctionOfTheKitAnswerForIt(t *testing.T) {
	t.Parallel()
	const kit = `"` + mp + `libs/pkg/dbtest"`
	stocked := func(uses ...*testimpact.DBUse) func(in *testimpact.Input) {
		return func(in *testimpact.Input) {
			recorded, m := []testimpact.Recorded{
				{Test: testimpact.Test{Package: "e2e/a", Name: "TestOld", Passed: true, Millis: 10}, Funcs: []string{"libs/p/p.go#F", "libs/pkg/dbtest/dbtest.go#Open", "libs/pkg/dbtest/dbtest.go#reset"}},
			}, in.Map
			tests := "package b\n\nimport (\n\t\"testing\"\n\n\t" + kit + "\n)\n"
			in.Tests = map[string][]string{"e2e/a": {"TestOld"}}
			for i, use := range uses {
				name := "TestStock" + string(rune('A'+i))
				recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/b", Name: name, Passed: true, Millis: 10, DB: use}, Funcs: []string{"libs/pkg/dbtest/dbtest.go#DB.Stock", "libs/pkg/dbtest/dbtest.go#DB.fill"}})
				tests += "\nfunc " + name + "(t *testing.T) { dbtest.Open().Stock() }\n"
				in.Tests["e2e/b"] = append(in.Tests["e2e/b"], name)
			}
			in.Map = testimpact.Build("c0", "e2e", nil, recorded, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}, "libs/pkg/dbtest": {}, "e2e/b": {Imports: []string{"libs/pkg/dbtest"}}})
			in.Map.Catalog, in.Map.Paths, in.Map.Linked = m.Catalog, m.Paths, m.Linked
			src := in.Source.(source)
			src.old["e2e/b/b_test.go"], src.updated["e2e/b/b_test.go"] = tests, tests
		}
	}
	quiet := kitFiles("")
	quiet["libs/pkg/dbtest/dbtest.go"] = strings.ReplaceAll(quiet["libs/pkg/dbtest/dbtest.go"], "INTO tasks", "INTO slots")
	tasks, slots := &testimpact.DBUse{Inserted: []string{"public.tasks"}}, &testimpact.DBUse{Inserted: []string{"public.slots"}}
	const why = "e2e/a/a_test.go TestOld, which calls libs/pkg/dbtest/dbtest.go DB.Stock, which sets a database up, and every recorded test that ran it used what the file touches"
	calls := oldUse{imports: []string{kit}, body: "dbtest.Open().Stock()", files: quiet}
	of := func(name, want string, uses ...*testimpact.DBUse) oldUse {
		c := calls
		c.name, c.want, c.edit = name, want, stocked(uses...)
		return c
	}
	// Stock fills slots here, and names a constant of the kit.
	stock := strings.NewReplacer("d.fill(\"tasks\") }", "d.fill(\"slots\"); println(size) }", "type DB struct", "const size = 1\n\ntype DB struct").Replace(quiet["libs/pkg/dbtest/dbtest.go"])
	landed := func(name, want, was, is string) oldUse {
		c := of(name, want, slots)
		c.files = map[string]string{"libs/pkg/dbtest/dbtest.go": stock}
		c.landed = map[string]string{"libs/pkg/dbtest/dbtest.go": strings.Replace(stock, was, is, 1)}
		return c
	}
	holdAll(t, []oldUse{
		of("each used it", why, tasks, tasks),
		of("none used it", "", slots, slots),
		of("one used it", "the record of e2e/b TestStockA says that it used what the file touches, and no text of its code does", tasks, slots),
		func() oldUse {
			// The second names the table itself, beside what the kit does.
			c := of("the first did not use it", "", slots, tasks)
			recorded := c.edit
			c.edit = func(in *testimpact.Input) {
				recorded(in)
				src := in.Source.(source)
				src.updated["e2e/b/b_test.go"] = strings.Replace(src.updated["e2e/b/b_test.go"], "TestStockB(t *testing.T) {", "TestStockB(t *testing.T) { println(\"SELECT 1 FROM tasks\");", 1)
			}
			return c
		}(),
		func() oldUse {
			c := of("none passed that ran it", "e2e/a/a_test.go TestOld, which calls libs/pkg/dbtest/dbtest.go DB.Stock, which sets a database up and which no recorded test ran as it is now", slots)
			recorded := c.edit
			c.edit = func(in *testimpact.Input) {
				recorded(in)
				for i := range in.Map.Tests {
					in.Map.Tests[i].Passed = in.Map.Tests[i].Package != "e2e/b"
				}
			}
			return c
		}(),
		landed("a landing changed it", "e2e/a/a_test.go TestOld, which calls libs/pkg/dbtest/dbtest.go DB.Stock, which sets a database up and which no recorded test ran as it is now", "fill(\"slots\")", "fill(\"tasks\")"),
		landed("a landing changed a constant that it names", "e2e/a/a_test.go TestOld, which calls libs/pkg/dbtest/dbtest.go DB.Stock, which sets a database up and which no recorded test ran as it is now", "const size = 1", "const size = 2"),
		landed("a landing changed another function of the file", "", "func (d *DB) Log(text string) { println(text) }", "func (d *DB) Log(text string) { println(text, text) }"),
		of("none is recorded", "e2e/a/a_test.go TestOld, which calls libs/pkg/dbtest/dbtest.go DB.Stock, which sets a database up and which no recorded test ran as it is now"),
	})
}

// A change with a migration ran every test with an older record, whatever part of
// it breaks one. So the code counts too that the change changes beside.
func TestAnOldRecordRunsForWhatTheChangeDoesBesideItsMigration(t *testing.T) {
	t.Parallel()
	const (
		too     = ", which the change changes too"
		none    = "ALTER TABLE accounts ADD COLUMN note text;\n"
		store   = "package store\n\n"
		queries = "libs/team/store/queries/tasks.sql"
		list    = "-- name: ListSlots :many\nSELECT id FROM slots;\n\n-- name: ListHolds :many\nSELECT id FROM holds;\n"
	)
	// Beside is the change of a file, and a migration of a table of nobody.
	beside := func(file, text string) map[string]string {
		return map[string]string{oldMigration: none, file: text}
	}
	golden := map[string]string{storeFile: store + restsIt, "libs/store/want.golden": "one"}
	gen, page := []string{`"` + mp + `libs/team/store/gen"`}, store+"import _ \"embed\"\n\n//go:embed pages/*.txt\nvar Text string\n\n//go:embed about.txt\nvar About string\n"
	holdAll(t, []oldUse{
		{name: "nothing", imports: []string{storePath}, body: "store.Rests()", files: map[string]string{storeFile: store + restsIt}, change: map[string]string{oldMigration: none}},
		{name: "a function that the test comes to", imports: []string{storePath}, body: "store.Rests()", files: map[string]string{storeFile: store + "func Rests() {}\n"}, change: beside(storeFile, store+restsIt), want: storeFile + " Rests" + too},
		{name: "a function that calls another one", imports: []string{storePath}, body: "store.Runs()", files: map[string]string{storeFile: store + "func Runs() { rests() }\n\nfunc rests() {}\n"}, change: beside(storeFile, store+"func Runs() { rests() }\n\nfunc rests() { println() }\n"), want: storeFile + " rests" + too},
		{name: "a function beside the one that the test comes to", imports: []string{storePath}, body: "store.Rests()", files: map[string]string{storeFile: store + restsIt + "\nfunc More() {}\n"}, change: beside(storeFile, store+restsIt+"\nfunc More() { println() }\n")},
		{name: "a function beside, in a file that a landing changed too", imports: []string{storePath}, body: "store.Rests()", files: map[string]string{storeFile: store + "func Rests() {}\n\nfunc More() {}\n"}, landed: map[string]string{storeFile: store + restsIt + "\nfunc More() {}\n"}, change: beside(storeFile, store+restsIt+"\nfunc More() { println() }\n")},
		{name: "a function that a landing changed too", imports: []string{storePath}, body: "store.Rests()", files: map[string]string{storeFile: store + "func Rests() {}\n"}, landed: map[string]string{storeFile: store + restsIt}, change: beside(storeFile, store+"func Rests() { println() }\n"), want: storeFile + " Rests" + too},
		{name: "a method that came", imports: []string{storePath}, body: "var _ any = store.Rows{}", files: map[string]string{storeFile: store + "type Rows struct{}\n"}, change: beside("libs/store/more.go", store+"func (Rows) String() string { return \"\" }\n"), want: "libs/store/more.go Rows.String" + too},
		{name: "a constant", imports: []string{storePath}, body: "_ = store.Limit", files: map[string]string{storeFile: store + "const Limit = 1\n"}, change: beside(storeFile, store+"const Limit = 2\n"), want: storeFile + " Limit" + too},
		{name: "a function of its test files", body: "help()", files: map[string]string{"e2e/a/more_test.go": "package a\n\nfunc help() { helps() }\n", "e2e/a/helps.go": "package a\n\nfunc helps() {}\n"}, change: beside("e2e/a/helps.go", "package a\n\nfunc helps() { println() }\n"), want: "e2e/a/helps.go helps" + too},
		{name: "a typed query", imports: gen, body: "gen.New(nil).ListSlots(t.Context())", files: map[string]string{queries: list}, change: beside(queries, strings.Replace(list, "FROM slots", "FROM slots ORDER BY id", 1)), want: queries + " ListSlots" + too},
		{name: "a typed query beside the one that the test sends", imports: gen, body: "gen.New(nil).ListSlots(t.Context())", files: map[string]string{queries: list}, change: beside(queries, strings.Replace(list, "FROM holds", "FROM holds ORDER BY id", 1))},
		{name: "a file that is embedded", imports: []string{storePath}, body: "_ = store.About", files: map[string]string{storeFile: page, "libs/store/about.txt": "one", "libs/store/pages/a.txt": "one"}, change: beside("libs/store/about.txt", "two"), want: storeFile + " About" + too},
		{name: "a file that is embedded by a pattern, and that came", imports: []string{storePath}, body: "_ = store.Text", files: map[string]string{storeFile: page, "libs/store/about.txt": "one", "libs/store/pages/a.txt": "one"}, change: beside("libs/store/pages/b.txt", "two"), want: storeFile + " Text" + too},
		{name: "a file that another variable embeds", imports: []string{storePath}, body: "_ = store.Text", files: map[string]string{storeFile: page, "libs/store/about.txt": "one", "libs/store/pages/a.txt": "one"}, change: beside("libs/store/about.txt", "two")},
		{name: "files of which one is embedded", imports: []string{storePath}, body: "_ = store.About", files: map[string]string{storeFile: page, "libs/store/about.txt": "one", "libs/store/pages/a.txt": "one"}, change: map[string]string{
			oldMigration: none, "libs/store/about.txt": "two", "libs/store/a.txt": "two", "libs/store/b.txt": "two", "libs/store/c.txt": "two", "libs/store/d.txt": "two", "libs/store/e.txt": "two", "libs/store/f.txt": "two",
		}, want: storeFile + " About" + too},
		{name: "a file of the same name at the root", imports: []string{storePath}, body: "_ = store.About", files: map[string]string{storeFile: page, "about.txt": "one", "libs/store/about.txt": "one", "libs/store/pages/a.txt": "one"}, change: beside("about.txt", "two")},
		{name: "a file that the test opens", imports: []string{`"os"`}, body: "os.ReadFile(\"../../libs/store/want.golden\")", files: golden, change: beside("libs/store/want.golden", "two"), want: "e2e/a/a_test.go TestOld" + too},
		{name: "a file that the change takes away and the test opens", imports: []string{`"os"`}, body: "os.ReadFile(\"../../libs/store/want.golden\")", files: golden, change: map[string]string{oldMigration: none}, edit: func(in *testimpact.Input) {
			delete(in.Source.(source).updated, "libs/store/want.golden")
			in.Changes = append(in.Changes, testimpact.Change{Path: "libs/store/want.golden", Status: 'D'})
		}, want: "e2e/a/a_test.go TestOld" + too},
		{name: "a file beside the one that the test opens", imports: []string{`"os"`}, body: "os.ReadFile(\"../../libs/store/want.golden\")", files: golden, change: beside("libs/store/more.golden", "two")},
		{name: "a file that lies with no package and that the test names", body: "_ = \"as docs/rules.md says\"", files: map[string]string{"docs/rules.md": "one"}, change: beside("docs/rules.md", "two")},
		{name: "a Go file that the test names", body: "_ = \"libs/store/store.go\"", files: map[string]string{storeFile: store + restsIt}, change: beside(storeFile, store+"func Rests() {}\n")},
		{name: "a file that nothing embeds", imports: []string{storePath}, body: "_ = store.Text", files: map[string]string{storeFile: page, "libs/store/about.txt": "one", "libs/store/pages/a.txt": "one"}, change: beside("libs/store/more/pages/b.txt", "two")},
	})
}

// Where what a test's code can come to is not known, it runs as before.
func TestAnOldRecordRunsWhereItsCodeCannotBeRead(t *testing.T) {
	t.Parallel()
	const notKnown = "what its code can come to now is not known: "
	holdAll(t, []oldUse{
		{name: "the tree is not listed", edit: func(in *testimpact.Input) {
			in.Config.Generated.Sqlc.ConfigFiles, in.Source = nil, notListed{in.Source.(source)}
		}, want: notKnown + "the files of the tree under test are not listed"},
		{name: "no file declares the test", files: map[string]string{"e2e/a/a_test.go": "package a\n"}, want: notKnown + "no test file of e2e/a declares TestOld"},
		{name: "a file does not parse", imports: []string{storePath}, body: "store.Rests()", files: map[string]string{storeFile: "package store\n\nfunc Rests( {\n"}, want: notKnown + storeFile + " does not parse"},
		{name: "a package holds C code", imports: []string{storePath}, body: "store.Rests()", files: map[string]string{storeFile: "package store\n\nimport \"C\"\n\n" + restsIt}, want: notKnown + storeFile + " holds C code"},
		{name: "a package holds assembly", imports: []string{storePath}, body: "store.Rests()", files: map[string]string{storeFile: "package store\n\n" + restsIt, "libs/store/fast.s": "TEXT"}, want: notKnown + "libs/store/fast.s is no Go code"},
		{name: "a package holds an object file", imports: []string{storePath}, body: "store.Rests()", files: map[string]string{storeFile: "package store\n\n" + restsIt, "libs/store/fast.syso": "\x7fELF"}, want: notKnown + "libs/store/fast.syso is no Go code"},
		{name: "a file ties a function to one of another package", body: "reads()", files: map[string]string{
			"e2e/a/link.go": "package a\n\nimport _ \"unsafe\"\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n\n//go:linkname reads " + mp + "libs/store.(*Rows).reads\nfunc reads() string\n",
		}, want: notKnown + "e2e/a/link.go ties a function to one of libs/store (go:linkname)"},
		{name: "a file ties a function to one of the runtime", body: "now()", files: map[string]string{
			"e2e/a/link.go": "package a\n\nimport _ \"unsafe\"\n\n// " + mp + "libs/store.Now\n//\n//go:linkname now runtime.nanotime\nfunc now() int64\n\n//go:linkname later\nfunc later() {}\n",
		}},
		{name: "a file imports the package at the root", imports: []string{`"` + strings.TrimSuffix(mp, "/") + `"`}, body: "_ = repo.About", files: map[string]string{"root.go": "package repo\n\nvar About string\n"}, want: notKnown + "e2e/a/a_test.go imports the package at the root of the workspace, which is not read"},
		{name: "the tree lacks a package", imports: []string{storePath}, body: "store.Rests()", want: notKnown + "the tree under test holds no Go file of the package libs/store"},
		{name: "a generated package, which the tree lacks, where no proto files say so", imports: []string{`"` + mp + `libs/team/api/gen/v1"`}, body: "v1.File()", edit: func(in *testimpact.Input) { in.Config.Generated.Proto.Root = "" }, want: notKnown + "the tree under test holds no Go file of the package libs/team/api/gen/v1"},
		{name: "a package of proto code, which the tree lacks", imports: []string{`"` + mp + `libs/team/api/gen/v1"`}, body: "v1.File()", edit: ran("libs/team/api/gen/v1/a.pb.go#File")},
		{name: "a package of sqlc code, which the tree lacks", imports: []string{`"` + mp + `libs/team/store/gen"`}, body: "gen.New(nil).ListSlots(t.Context())", files: map[string]string{"libs/team/store/queries/tasks.sql": "-- name: ListSlots :many\nSELECT id FROM slots;\n"}, edit: ran("libs/team/store/gen/tasks.sql.go#Queries.ListSlots")},
		{name: "a package lacks generated code that a recorded test ran", imports: []string{storePath}, body: "store.Rests()", files: map[string]string{storeFile: "package store\n\n" + restsIt}, edit: ran(storeFile+"#Rests", "libs/store/made.go#Make"), want: notKnown + "the tree under test does not hold libs/store/made.go, which is generated"},
		{name: "a package lost code that a recorded test ran", imports: []string{storePath}, body: "store.Rests()", files: map[string]string{storeFile: "package store\n\n" + restsIt}, edit: func(in *testimpact.Input) {
			ran(storeFile+"#Rests", "libs/store/more.go#More")(in)
			in.Source.(source).old["libs/store/more.go"] = "package store\n\nfunc More() {}\n"
			in.Since = append(in.Since, testimpact.Change{Path: "libs/store/more.go", Status: 'D'})
		}},
		{name: "a test without a database, in a map that holds no catalog, that opens one", imports: []string{`"` + pgxPath + `"`}, body: "pgx.Connect(t.Context(), \"\"); _ = pgx.ErrNoRows", edit: func(in *testimpact.Input) { in.Map.Catalog = nil }, want: "which opens a connection to a database, and the map holds no catalog to read what a statement names against"},
		{name: "a test without a database, in a map that holds no catalog, that opens one of the standard library", imports: []string{`"database/sql"`}, body: "sql.Open(\"postgres\", \"\")", edit: func(in *testimpact.Input) { in.Map.Catalog = nil }, want: "which opens a connection to a database"},
		{name: "a test without a database, in a map that holds no catalog, that opens a pool", imports: []string{`"` + pgxPath + `/pgxpool"`}, body: "pgxpool.New(t.Context(), \"\")", edit: func(in *testimpact.Input) { in.Map.Catalog = nil }, want: "which opens a connection to a database"},
		{name: "a test without a database, in a map that holds no catalog", edit: func(in *testimpact.Input) { in.Map.Catalog = nil }},
		{name: "a test without a database, in a map that holds no catalog, beside one that held a database", edit: func(in *testimpact.Input) {
			m := in.Map
			in.Map = testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
				{Test: testimpact.Test{Package: "e2e/a", Name: "TestOld", Passed: true, Millis: 10}, Funcs: []string{"libs/p/p.go#F"}},
				{Test: testimpact.Test{Package: "e2e/b", Name: "TestHeld", Passed: true, Millis: 10, DB: &testimpact.DBUse{Scanned: []string{"public.tasks"}}}, Funcs: []string{"libs/z/z.go#Z"}},
			}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}, "e2e/b": {}})
			in.Map.Paths, in.Map.Linked = m.Paths, m.Linked
			in.Tests["e2e/b"] = []string{"TestHeld"}
			src := in.Source.(source)
			src.old["e2e/b/b_test.go"] = "package b\n\nimport \"testing\"\n\nfunc TestHeld(t *testing.T) {}\n"
			src.updated["e2e/b/b_test.go"] = src.old["e2e/b/b_test.go"]
		}},
	})
}

// The code of the tests costs a plan more than all the rest of it: it is read
// only for a changed file of a database, and only where a record is old.
func TestTheCodeIsReadOnlyForAnOldRecordAndAFileOfADatabase(t *testing.T) {
	t.Parallel()
	fresh := map[string]string{"libs/n/n.go": "package n\n"}
	for _, c := range []struct {
		name string
		plan oldUse
		read bool
	}{
		{"a migration behind a landing", oldUse{}, true},
		{"a migration behind a landing that reaches no test", oldUse{landed: fresh, edit: func(in *testimpact.Input) {
			in.Since = slices.DeleteFunc(in.Since, func(c testimpact.Change) bool { return c.Path == "libs/p/p.go" })
		}}, false},
		{"a migration behind no landing", oldUse{edit: func(in *testimpact.Input) { in.Since = nil }}, false},
		{"a migration behind a landing, where the record is trusted", oldUse{edit: func(in *testimpact.Input) { in.Levels = testimpact.Levels{Stale: "came"} }}, false},
		{"another file behind a landing", oldUse{change: fresh}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if read := testimpact.CodeRead(selectPlan(t, c.plan.input(t))); read != c.read {
				t.Errorf("the code is read: %v, want %v", read, c.read)
			}
		})
	}
}

// notListed is a source that does not list the tree.
type notListed struct{ s source }

func (n notListed) Old(file string) []byte        { return n.s.Old(file) }
func (n notListed) New(file string) []byte        { return n.s.New(file) }
func (n notListed) GoFiles(dir string) []string   { return n.s.GoFiles(dir) }
func (n notListed) TestFiles(dir string) []string { return n.s.TestFiles(dir) }

// The names are believed for a file only where they show every use of what it
// touches that the server counted: here a test that runs the code it was
// recorded with scanned tasks, and no text of its code names the table.
func TestNamesThatDoNotShowARecordedUseAreNotBelieved(t *testing.T) {
	t.Parallel()
	countedIn := func(dir, file string, use *testimpact.DBUse) func(in *testimpact.Input) {
		return func(in *testimpact.Input) {
			m := in.Map
			in.Map = testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
				{Test: testimpact.Test{Package: "e2e/a", Name: "TestOld", Passed: true, Millis: 10}, Funcs: []string{"libs/p/p.go#F"}},
				{Test: testimpact.Test{Package: dir, Name: "TestCounted", Passed: true, Millis: 10, DB: use}, Funcs: []string{"libs/z/z.go#Z"}},
			}, map[string]testimpact.Package{"e2e/a": {Imports: []string{"libs/p"}}, "libs/p": {}, dir: {}})
			in.Map.Catalog, in.Map.Paths, in.Map.Linked = m.Catalog, m.Paths, m.Linked
			in.Tests = map[string][]string{"e2e/a": {"TestOld"}, dir: {"TestCounted"}}
			src := in.Source.(source)
			src.old[dir+"/b_test.go"], src.updated[dir+"/b_test.go"] = file, file
		}
	}
	counted := func(body string, use *testimpact.DBUse) func(in *testimpact.Input) {
		return countedIn("e2e/b", "package b\n\nimport \"testing\"\n\nfunc TestCounted(t *testing.T) { "+body+" }\n", use)
	}
	scanned := &testimpact.DBUse{Scanned: []string{"public.tasks"}}
	const unseen = "the record of e2e/b TestCounted says that it used what the file touches, and no text of its code does"
	holdAll(t, []oldUse{
		{name: "a use that no text shows", edit: counted("", scanned), want: unseen},
		{name: "rows inserted that no text shows", edit: counted("", &testimpact.DBUse{Inserted: []string{"public.tasks"}}), want: unseen},
		{name: "rows changed that no text shows", edit: counted("", &testimpact.DBUse{Changed: []string{"public.tasks"}}), want: unseen},
		{name: "a sequence read that no text shows", change: map[string]string{oldMigration: "ALTER SEQUENCE task_numbers RESTART;\n"}, edit: counted("", &testimpact.DBUse{Sequences: []string{"public.task_numbers"}}), want: unseen},
		{name: "a use that no text shows, of a test that comes to what the change changes too", files: map[string]string{storeFile: "package store\n\nfunc Rests() {}\n"}, change: map[string]string{oldMigration: touchesTasks, storeFile: "package store\n\n" + restsIt},
			edit: countedIn("e2e/b", "package b\n\nimport (\n\t\"testing\"\n\n\t"+storePath+"\n)\n\nfunc TestCounted(t *testing.T) { store.Rests() }\n", scanned), want: unseen},
		{name: "a use that a text shows", edit: counted("_ = \"SELECT 1 FROM tasks\"", scanned)},
		{name: "a use that a text shows, of the second of two files", edit: func(in *testimpact.Input) {
			counted("_ = \"SELECT 1 FROM tasks\"", scanned)(in)
			in.Source.(source).updated["db/migrations/team/1.sql"] = "ALTER TABLE slots ADD COLUMN note text;\n"
			in.Changes = append([]testimpact.Change{{Path: "db/migrations/team/1.sql", Status: 'A'}}, in.Changes...)
		}},
		{name: "a use whose code the change took away", edit: func(in *testimpact.Input) {
			counted("", scanned)(in)
			in.Source.(source).old["e2e/b/b_test.go"] = "package b\n\nimport \"testing\"\n\nfunc TestCounted(t *testing.T) { _ = \"SELECT 1 FROM tasks\" }\n"
			in.Changes = append(in.Changes, testimpact.Change{Path: "e2e/b/b_test.go", Status: 'M'})
		}},
		{name: "a use whose code a landing took away", edit: func(in *testimpact.Input) {
			counted("", scanned)(in)
			src := in.Source.(source)
			src.old["libs/z/z.go"], src.updated["libs/z/z.go"] = "package z\n\nfunc Z() string { return \"SELECT 1 FROM tasks\" }\n", "package z\n\nfunc Z() string { return \"\" }\n"
			in.Since = append(in.Since, testimpact.Change{Path: "libs/z/z.go", Status: 'M'})
		}},
		{name: "a use by a query of a package that the binary does not link", imports: []string{`"` + mp + `libs/team/store/gen"`}, body: "gen.New(nil).ListAll(t.Context())", files: map[string]string{
			"libs/team/store/queries/all.sql": "-- name: ListAll :many\nSELECT id FROM slots;\n",
			"libs/more/store/queries/all.sql": "-- name: ListAll :many\nSELECT id FROM tasks;\n",
		}, edit: countedIn("e2e/b", "package b\n\nimport (\n\t\"testing\"\n\n\t\""+mp+"libs/more/store/gen\"\n)\n\nfunc TestCounted(t *testing.T) { gen.New(nil).ListAll(t.Context()) }\n", scanned)},
		{name: "a use that the test files of a package that it links put away", imports: []string{`"` + mp + `libs/reg"`}, body: "reg.Do()", files: map[string]string{
			"libs/reg/reg.go": "package reg\n\nvar does []func() string\n\nfunc Add(f func() string) { does = append(does, f) }\n\nfunc Do() { does[0]() }\n",
		}, edit: countedIn("libs/reg", "package reg\n\nimport \"testing\"\n\nfunc TestCounted(t *testing.T) { Do() }\n\nfunc init() { Add(func() string { return \"SELECT 1 FROM tasks\" }) }\n", scanned)},
		{name: "a use of another table", edit: counted("", &testimpact.DBUse{Scanned: []string{"public.slots"}})},
		{name: "a use whose counts are not the test's", edit: counted("", &testimpact.DBUse{Scanned: []string{"public.tasks"}, Unsure: "another session was connected"})},
		{name: "a use of a database of its own, beside the shared one", edit: counted("", &testimpact.DBUse{Scanned: []string{"public.tasks"}, Named: []string{"table public.slots"}, Unsure: "it works on the shared database of the package"}), want: unseen},
	})
}

// A test that Seed's stand-in answered for among the landings runs in this plan
// as an old record does, by what its code can come to, and the plan names it as
// answered for where it would have run (Plan.SeedDropped).
func TestATestThatAStandInAnsweredForRunsByItsCodeToo(t *testing.T) {
	t.Parallel()
	_, tests := dbFixture()
	code := "package db\n\nimport \"testing\"\n"
	reads := map[string]string{"TestNotes": "lonely", "TestSequence": "lonely", "TestHolds": "holds", "TestAudit": "audit"}
	for _, name := range tests["e2e/db"] {
		table := reads[name]
		if table == "" {
			table = "tasks"
		}
		code += "\nfunc " + name + "(t *testing.T) { _ = \"SELECT 1 FROM " + table + "\" }\n"
	}
	files := maps.Clone(standInFixtures)
	files["e2e/db/db_test.go"] = code
	files["libs/pkg/db/migrate.go"] = "package db\n\nfunc Migrate() {}\n"
	files["db/embed.go"] = "package db\n\ntype files struct{}\n\nfunc (files) Open(name string) {}\n\nfunc Roles() {}\n"
	c := standInCase{
		fixtures: files,
		since:    map[string][2]string{"db/migrations/team/2.sql": {"", renameHolds}},
		change:   map[string]string{"db/migrations/team/3.sql": "ALTER TABLE lonely ADD COLUMN note text;\n"},
	}
	cfg := withArguments(exampleConfig(t), map[string]string{"enable_row_policy": policyDigest()})
	plan, today := selectStandIn(t, cfg, c, false), selectStandIn(t, cfg, c, true)
	if want := []string{cheapStandIn}; !slices.Equal(plan.SeedStandIns, want) {
		t.Errorf("SeedStandIns = %q, want %q", plan.SeedStandIns, want)
	}
	if want := []string{"e2e/db TestNotes", "e2e/db TestSequence"}; !slices.Equal(plan.SeedDropped, want) {
		t.Errorf("SeedDropped = %q, want %q, whose code names the table", plan.SeedDropped, want)
	}
	got, was := names(plan), names(today)
	for _, name := range []string{"TestNotes", "TestSequence"} {
		if slices.Contains(got, name) || !slices.Contains(was, name) {
			t.Errorf("%s runs in %q, want it only in the plan without stand-ins, %q", name, got, was)
		}
	}
	for _, name := range []string{"TestActors", "TestView"} {
		if slices.Contains(was, name) {
			t.Errorf("%s runs in %q, want it left out: its code cannot come to the table", name, was)
		}
	}

	// A test whose code changed may seed now, and read what Seed's writes
	// reach: the trigger of holds writes audit.
	now := strings.Replace(code, "func TestSequence(t *testing.T) { _ = \"SELECT 1 FROM lonely\" }", "func TestSequence(t *testing.T) { _ = \"SELECT 1 FROM audit\" }", 1)
	c.fixtures["e2e/db/db_test.go"] = now
	c.since = map[string][2]string{"e2e/db/db_test.go": {code, now}}
	c.change = map[string]string{"db/migrations/team/3.sql": renameHolds}
	reason := ""
	for _, pick := range selectStandIn(t, cfg, c, false).Picks {
		if pick.Name == "TestSequence" {
			reason = pick.Reason
		}
	}
	if now == code || !strings.HasSuffix(reason, "its code can come to e2e/db/db_test.go TestSequence, which names the table public.audit") {
		t.Errorf("TestSequence runs for %q, want it to run for the table that the rows of Seed reach now", reason)
	}
}

// Which files the code may open a plan asks for every package with tests, and the code
// that they share holds the same texts for each. A text is held against every file once
// for the plan, not once more for each package, else a plan for a migration takes the
// longer the more packages there are.
func TestEveryPackageWithTestsAsksOfATextAtOnce(t *testing.T) {
	t.Parallel()
	const packages, texts, files = 30, 20, 20
	names := "package store\n\nvar Names = []string{\n"
	for i := range texts {
		names += "\t\"out/report" + strconv.Itoa(i) + ".json\",\n"
	}
	old := map[string]string{"libs/p/p.go": "package p\n\nfunc F() int { return 1 }\n", storeFile: names + "}\n"}
	for i := range files {
		old["ops/seeds/ask"+strconv.Itoa(i)+".sql"] = "INSERT INTO tasks VALUES (1);\n"
	}
	tests, imports, recorded := map[string][]string{}, map[string]testimpact.Package{"libs/p": {}, "libs/store": {}}, []testimpact.Recorded{}
	for i := range packages {
		dir, body := "e2e/a"+strconv.Itoa(i), "_ = store.Names"
		if i == 7 {
			body = "x := \"ask1\"; _ = \"../../ops/seeds/\" + x + \".sql\""
		}
		old[dir+"/a_test.go"] = "package a\n\nimport (\n\t\"testing\"\n\t" + storePath + "\n)\n\nfunc TestOld(t *testing.T) { " + body + " }\n"
		tests[dir], imports[dir] = []string{"TestOld"}, testimpact.Package{Imports: []string{"libs/p", "libs/store"}}
		recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: dir, Name: "TestOld", Passed: true, Millis: 10}, Funcs: []string{"libs/p/p.go#F"}})
	}
	updated := maps.Clone(old)
	updated["libs/p/p.go"], updated[oldMigration] = "package p\n\nfunc F() int { return 2 }\n", touchesTasks
	m := testimpact.Build("c0", "e2e", nil, recorded, imports)
	m.Catalog = oldCatalog()
	plan := selectPlan(t, testimpact.Input{
		Config: exampleConfig(t), Map: m, Tests: tests, Source: source{old: old, updated: updated},
		Since: []testimpact.Change{{Path: "libs/p/p.go", Status: 'M'}}, Changes: []testimpact.Change{{Path: oldMigration, Status: 'A'}},
	})
	if len(plan.Picks) != 1 || plan.Picks[0].Package != "e2e/a7" || !strings.Contains(plan.Picks[0].Reason, "may open ops/seeds/ask0.sql, "+namesTasks) {
		t.Errorf("picks %+v, want the test of e2e/a7 alone, which may open the files that name the table", plan.Picks)
	}
	if held, most := testimpact.TextsHeld(plan), 2*texts*files; held > most {
		t.Errorf("%d texts were held against %d files %d times for %d packages with tests, want %d at most", texts, files, held, packages, most)
	}
}

// Where a test can come to more than one declaration that uses what a file touches, its
// reason names the same one in every plan of the change.
func TestAReasonNamesTheSameCodeInEveryPlan(t *testing.T) {
	t.Parallel()
	c := oldUse{files: map[string]string{}}
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		c.files["libs/"+name+"/"+name+".go"] = "package " + name + "\n\n" + readsIt
		c.imports = append(c.imports, `"`+mp+"libs/"+name+`"`)
		c.body += "_ = " + name + ".Reads()\n"
	}
	for range 10 {
		plan := selectPlan(t, c.input(t))
		if len(plan.Picks) != 1 || !strings.Contains(plan.Picks[0].Reason, "libs/a/a.go Reads, "+namesTasks) {
			t.Fatalf("picks %+v, want TestOld for libs/a/a.go Reads, the first of six", plan.Picks)
		}
	}
}
