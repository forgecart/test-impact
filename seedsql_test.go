// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// A statement that makes or alters a table, a policy, a domain or an index
// keeps, as it stands, what it hangs on the table or domain that runs when
// a row is written: the names it calls (every word before an opening
// parenthesis), the names in strings, every other name (a column's type), a
// call that computes a relation's name, LIKE.
func TestAStatementKeepsWhatItHangsOnATable(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, sql string
		want      sqlHook
	}{
		{
			"a default that calls", "CREATE TABLE t (id int DEFAULT f(1));",
			sqlHook{class: classRelation, name: "t", what: "CREATE TABLE", calls: []string{"f"}, names: []string{"id", "int", "default"}},
		},
		{
			"a check and a generated column", "ALTER TABLE t ADD COLUMN c int CHECK (g(c)) GENERATED ALWAYS AS (h(c)) STORED;",
			sqlHook{class: classRelation, name: "t", what: "ALTER TABLE", calls: []string{"check", "g", "as", "h"}, names: []string{"add", "column", "c", "int", "c", "generated", "always", "c", "stored"}},
		},
		{
			"a sequence by its name", "ALTER TABLE t ALTER COLUMN id SET DEFAULT nextval('s'::regclass);",
			sqlHook{class: classRelation, name: "t", what: "ALTER TABLE", calls: []string{"nextval"}, literals: []string{"s"}, names: []string{"alter", "column", "id", "set", "default", "regclass"}},
		},
		{
			"a sequence by a computed name", "ALTER TABLE t ALTER COLUMN id SET DEFAULT nextval(seq_name());",
			sqlHook{class: classRelation, name: "t", what: "ALTER TABLE", calls: []string{"nextval", "seq_name"}, computed: "nextval", names: []string{"alter", "column", "id", "set", "default"}},
		},
		{
			"LIKE", "CREATE TABLE t (LIKE u INCLUDING ALL);",
			sqlHook{class: classRelation, name: "t", what: "CREATE TABLE", names: []string{"u", "including", "all"}, like: true},
		},
		{
			"a policy", "CREATE POLICY p ON t USING (actor_id = current_actor());",
			sqlHook{class: classRelation, name: "t", what: "CREATE POLICY", calls: []string{"using", "current_actor"}, names: []string{"actor_id"}},
		},
		{
			"a policy altered", "ALTER POLICY p ON t WITH CHECK (k(actor_id));",
			sqlHook{class: classRelation, name: "t", what: "ALTER POLICY", calls: []string{"check", "k"}, names: []string{"with", "actor_id"}},
		},
		{
			"a domain", "CREATE DOMAIN d AS int CHECK (ok(VALUE));",
			sqlHook{class: classType, name: "d", what: "CREATE DOMAIN", calls: []string{"check", "ok"}, names: []string{"as", "int", "value"}},
		},
		{
			"a domain altered", "ALTER DOMAIN d ADD CONSTRAINT c CHECK (ok(VALUE));",
			sqlHook{class: classType, name: "d", what: "ALTER DOMAIN", calls: []string{"check", "ok"}, names: []string{"add", "constraint", "c", "value"}},
		},
		{
			"an index's expression", "CREATE INDEX i ON t ((f(x)));",
			sqlHook{class: classRelation, name: "t", what: "CREATE INDEX", calls: []string{"f"}, names: []string{"x"}},
		},
		{
			// The function it executes is an edge (declare), and what is
			// handed to it is text its body reads: only what stands before
			// EXECUTE is kept.
			"a trigger's condition", "CREATE TRIGGER x BEFORE INSERT ON t FOR EACH ROW WHEN (log_it(NEW.id)) EXECUTE FUNCTION f('u');",
			sqlHook{class: classRelation, name: "t", what: "CREATE TRIGGER", calls: []string{"when", "log_it"}, names: []string{"for", "each", "row", "new.id", "id"}},
		},
		{
			"a trigger without a condition", "CREATE TRIGGER x AFTER INSERT ON t FOR EACH ROW EXECUTE FUNCTION f('u');",
			sqlHook{class: classRelation, name: "t", what: "CREATE TRIGGER", names: []string{"for", "each", "row"}},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := readSQLFile([]byte(c.sql))
			if f.unknown != "" {
				t.Fatalf("the statement is not understood: %s", f.unknown)
			}
			if len(f.hooks) != 1 {
				t.Fatalf("hooks = %+v, want one", f.hooks)
			}
			got := f.hooks[0]
			if got.class != c.want.class || got.name != c.want.name || got.what != c.want.what || !slices.Equal(got.calls, c.want.calls) ||
				!slices.Equal(got.literals, c.want.literals) || !slices.Equal(got.names, c.want.names) || got.computed != c.want.computed || got.like != c.want.like {
				t.Errorf("hook = %+v, want %+v", got, c.want)
			}
		})
	}
	// A type that is no domain and a view hang nothing a row's write runs
	// beside what the catalog's edges hold.
	for _, sql := range []string{"CREATE TYPE e AS ENUM ('a');", "CREATE VIEW v AS SELECT f() FROM t;"} {
		if f := readSQLFile([]byte(sql)); len(f.hooks) != 0 {
			t.Errorf("%s keeps the hooks %+v, want none", sql, f.hooks)
		}
	}
}

// Of what a file hangs on a table, only a function of the database, a
// relation named in a string, a computed name, LIKE and a domain whose
// check calls a function hook it, read once every changed file is declared.
// A call of the system's (now(), jsonb_typeof(x)), a type's size, a foreign
// key's columns and a string that names nothing do not.
func TestWhatHooksATableIsReadAgainstEveryDeclaredName(t *testing.T) {
	t.Parallel()
	catalog := &Catalog{
		Tables:    []string{"public.t", "public.u"},
		Sequences: []string{"public.s"},
		Types:     []string{"public.checked", "public.plain"},
		Functions: map[string][]string{"public.f": {"SELECT 1"}},
		Depends:   [][2]string{{"type public.checked", "function public.f"}},
	}
	for _, c := range []struct {
		name, sql, want string
	}{
		{"a function of the database", "ALTER TABLE t ADD COLUMN c int DEFAULT f();", "calls the function public.f"},
		{"a function the same file makes", "CREATE FUNCTION g() RETURNS int LANGUAGE sql AS $$ SELECT 1 $$;\nALTER TABLE t ADD COLUMN c int DEFAULT g();", "calls the function public.g"},
		{"a sequence the same file makes", "CREATE SEQUENCE n;\nALTER TABLE t ADD COLUMN c int DEFAULT nextval('n');", "names the sequence public.n in a string"},
		{"a computed name", "ALTER TABLE t ADD COLUMN c int DEFAULT currval(pick());", "calls currval with a name it computes"},
		{"a domain whose check calls a function", "ALTER TABLE t ADD COLUMN c checked;", "gives a column the type public.checked, whose check calls the function public.f"},
		{"a new domain whose check calls a function", "CREATE DOMAIN d AS int CHECK (f() > 0);\nALTER TABLE t ADD COLUMN c d;", "gives a column the type public.d, whose check a file of the change sets"},
		{"LIKE", "CREATE TABLE v (LIKE u);\nALTER TABLE v ADD COLUMN c int;", ""},
		{"calls of the system's", "ALTER TABLE t ADD COLUMN c numeric(10,2) DEFAULT 0 CHECK (jsonb_typeof(x) = 'object'), ADD COLUMN at timestamptz DEFAULT now();", ""},
		{"a foreign key's columns", "ALTER TABLE t ADD COLUMN u_id int REFERENCES u (id);", ""},
		{"a string that names nothing", "ALTER TABLE t ADD COLUMN mode text NOT NULL DEFAULT 'subscriptions-first';", ""},
		{"a domain whose check calls nothing", "ALTER TABLE t ADD COLUMN c plain;", ""},
		{"a trigger's condition that calls a function", "CREATE TRIGGER x BEFORE INSERT ON t FOR EACH ROW WHEN (f() IS NOT NULL) EXECUTE FUNCTION f();", "(CREATE TRIGGER t) calls the function public.f"},
		{"a trigger's condition of the system's", "CREATE TRIGGER x BEFORE UPDATE ON t FOR EACH ROW WHEN (OLD.c IS DISTINCT FROM NEW.c) EXECUTE FUNCTION f();", ""},
		{"a trigger that executes a function, with a table's name", "CREATE TRIGGER x AFTER INSERT ON t FOR EACH ROW EXECUTE FUNCTION f('u');", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			g := newDBGraph(&Map{Catalog: catalog}, false, NeutralSchema)
			f := readSQLFile([]byte(c.sql))
			g.declare(f)
			for _, class := range []byte{classType, classRelation} {
				for _, h := range f.hooks {
					if h.class == class {
						g.hook("x.sql", h)
					}
				}
			}
			got := g.hooked["table public.t"]
			if c.name == "LIKE" {
				got = g.hooked["table public.v"]
				c.want = "copies what another table hangs on its rows (LIKE)"
			}
			if c.want == "" && got != "" {
				t.Errorf("the table is hooked: %q, want not", got)
			}
			if c.want != "" && !strings.Contains(got, c.want) {
				t.Errorf("the table is hooked by %q, want a reason that holds %q", got, c.want)
			}
		})
	}
}

// A statement that writes rows keeps its table, the names it calls (every
// word before an opening parenthesis: only one that names a function of the
// database counts) and the relations it reads other than through its table.
func TestAStatementThatWritesRowsKeepsItsCallsAndReads(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		sql          string
		calls, reads []string
	}{
		{"INSERT INTO t (a) VALUES (f(1));", []string{"values", "f"}, nil},
		{"INSERT INTO t SELECT a FROM r;", nil, []string{"r"}},
		{"INSERT INTO t SELECT a FROM public.r;", nil, []string{"public.r"}},
		{"UPDATE t SET a = r.a FROM r WHERE t.id = r.id;", nil, []string{"r"}},
		{"DELETE FROM t USING r WHERE t.id = r.id;", nil, []string{"r"}},
		{"INSERT INTO t VALUES (1, (SELECT max(a) FROM r));", []string{"values", "max"}, []string{"r"}},
		{"INSERT INTO t TABLE r;", nil, []string{"r"}},
		{"INSERT INTO t SELECT * FROM (VALUES (1)) v, r;", []string{"from", "values"}, []string{"r"}},
		{"INSERT INTO t SELECT * FROM (VALUES (1)) AS v (a) LEFT JOIN r ON true;", []string{"from", "values", "v"}, []string{"r"}},
		{"INSERT INTO t SELECT * FROM generate_series(1, 3) g, r;", []string{"generate_series"}, []string{"r"}},
		{"INSERT INTO t SELECT * FROM (VALUES (1, 2)) AS v (visits, effects);", []string{"from", "values", "v"}, nil},
		{"INSERT INTO t (visits, effects, slots, tasks, runs) VALUES (1, 2, 3, 4, 5) ON CONFLICT (tasks) DO UPDATE SET runs = EXCLUDED.runs;", []string{"values", "conflict"}, nil},
		{"DELETE FROM t WHERE id = 1;", nil, nil},
		// A call by its schema keeps the schema: it names that schema's
		// function, never another's of the same name.
		{"INSERT INTO t (a, b) VALUES (public.next_number(1), pg_catalog.now());", []string{"values", "public.next_number", "pg_catalog.now"}, nil},
	} {
		f := readSQLFile([]byte(c.sql))
		if f.unknown != "" || len(f.writes) != 1 {
			t.Errorf("%s: not understood (%q) or %d writes, want one", c.sql, f.unknown, len(f.writes))
			continue
		}
		w := f.writes[0]
		if w.target != "t" || !slices.Equal(w.calls, c.calls) || !slices.Equal(w.reads, c.reads) {
			t.Errorf("%s: target %q, calls %q, reads %q; want t, %q, %q", c.sql, w.target, w.calls, w.reads, c.calls, c.reads)
		}
	}
}

// A function whose body touches a relation by a name it computes is marked
// so; what reads the catalogs stays as it was, for the rules that read it.
func TestABodyThatComputesARelationsNameIsMarked(t *testing.T) {
	t.Parallel()
	g := newDBGraph(&Map{Catalog: &Catalog{Functions: map[string][]string{
		"public.computes": {"BEGIN PERFORM nextval(tg_argv[0]); RETURN NEW; END"},
		"public.named":    {"BEGIN PERFORM nextval('s'); PERFORM setval('s'::regclass, 1); RETURN NEW; END"},
		"public.walks":    {"BEGIN PERFORM setval(format('%I_seq', 'x')::regclass, 1000); RETURN NEW; END"},
	}}}, false, NeutralSchema)
	if got := g.computed["function public.computes"]; got != "calls nextval with a name it computes" {
		t.Errorf("computes: computed = %q, want the call of nextval", got)
	}
	if got := g.computed["function public.named"]; got != "" {
		t.Errorf("named: computed = %q, want none: each name is a string", got)
	}
	if got := g.computed["function public.walks"]; got != "calls setval with a name it computes" {
		t.Errorf("walks: computed = %q, want the call of setval", got)
	}
	for fn, want := range map[string]string{"function public.computes": "", "function public.named": "reads regclass", "function public.walks": "reads regclass"} {
		if got := g.walks[fn]; got != want {
			t.Errorf("%s: walks = %q, want %q as before", fn, got, want)
		}
	}
}

// A trigger, a foreign key or a body of a file that names a table or a
// function a file sorted after its own makes is read again once every file
// is declared, for Seed's closure alone: the graph every other rule reads
// stays as declare left it.
func TestWhatAFileNamesOfALaterFileIsReadForSeedOnceEveryFileIsDeclared(t *testing.T) {
	t.Parallel()
	const earlier = "CREATE TRIGGER x AFTER INSERT ON later FOR EACH ROW EXECUTE FUNCTION f();\n" +
		"CREATE TABLE kid (id int REFERENCES later (id));\n" +
		"CREATE FUNCTION calls() RETURNS void LANGUAGE plpgsql AS $$ BEGIN PERFORM later_fn(); END $$;\n"
	const later = "CREATE TABLE later (id int PRIMARY KEY);\n" +
		"CREATE FUNCTION later_fn() RETURNS void LANGUAGE plpgsql AS $$ BEGIN INSERT INTO t VALUES (1); END $$;\n"
	graph := func(earlier string) *dbGraph {
		g := newDBGraph(&Map{Catalog: &Catalog{Tables: []string{"public.t"}, Functions: map[string][]string{"public.f": {"BEGIN RETURN NEW; END"}}}}, false, NeutralSchema)
		files := []string{"db/migrations/a/1.sql", "db/migrations/b/1.sql"}
		g.files[files[0]], g.files[files[1]] = readSQLFile([]byte(earlier)), readSQLFile([]byte(later))
		for _, file := range files {
			g.declare(g.files[file])
		}
		g.late(files)
		return g
	}
	g := graph(earlier)
	if got, want := g.lateDeps["table public.later"], []string{"function public.f"}; !slices.Equal(got, want) {
		t.Errorf("the trigger's function of the later table = %q, want %q", got, want)
	}
	if got, want := g.lateChildren["table public.later"], []string{"table public.kid"}; !slices.Equal(got, want) {
		t.Errorf("the children of the later table = %q, want %q", got, want)
	}
	if got, want := g.namedIn("function public.calls"), []string{"function public.later_fn"}; !slices.Equal(got, want) {
		t.Errorf("what the earlier body names = %q, want %q", got, want)
	}
	if deps := g.dependsOn(); len(g.children["table public.later"]) > 0 || slices.Contains(deps["table public.later"], "function public.f") || slices.Contains(deps["function public.calls"], "function public.later_fn") {
		t.Errorf("declare's graph gained what it missed: children %q, depends %q and %q, want none", g.children["table public.later"], deps["table public.later"], deps["function public.calls"])
	}
	effects := g.effectsOf("table public.later")
	for _, k := range []string{"function public.f", "table public.kid"} {
		if _, ok := effects.objects[k]; !ok || effects.problem != "" {
			t.Errorf("Seed's writes of the later table reach %v (problem %q), want them to hold %s", slices.Sorted(maps.Keys(effects.objects)), effects.problem, k)
		}
	}
	if effects := g.effectsOf("function public.calls"); effects.objects["table public.t"] == "" {
		t.Errorf("what the earlier function's call reaches = %v (problem %q), want the table the later function writes", slices.Sorted(maps.Keys(effects.objects)), effects.problem)
	}
	// A trigger whose function no file makes, on a table a later file
	// makes: what Seed's writes of it reach is not known.
	g = graph(earlier + "CREATE TRIGGER z AFTER INSERT ON later FOR EACH ROW EXECUTE FUNCTION nowhere();\n")
	if !g.lateTriggered["table public.later"] || g.triggered["table public.later"] {
		t.Errorf("late triggered %v, declare triggered %v; want only the late mark", g.lateTriggered["table public.later"], g.triggered["table public.later"])
	}
	if problem := g.effectsOf("table public.later").problem; !strings.Contains(problem, "runs a function that is not known") {
		t.Errorf("Seed's writes of the later table: problem %q, want the trigger whose function is not known", problem)
	}
}
