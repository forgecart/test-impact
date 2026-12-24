// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// toyConfig is the config of a workspace whose tests take their databases
// from toyKit.
const toyConfig = `generated:
  dirs: [gen]
  proto: {root: proto}
  sqlc: {queries: queries, gen: gen}
database:
  migrations: [db/migrations/]
  fixtures: [db/fixtures/]
  fixturesDir: db/fixtures
  defaultSchema: public
  setupCode: [libs/kit/]
kit:
  protocol: use-v1
  useVar: TOY_USE
  catalogVar: TOY_CATALOG
  dirVar: TOY_DIR
  copy: {from: db, dirs: [migrations, fixtures], requires: migrations}
`

// toyKit is a tests' kit (docs/kit.md) whose database is a toy in the test's
// own memory, made from the migrations: it knows the few statements these
// tests send, refuses those that a database would, and counts what each test
// used.
const toyKit = `package kit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type table struct {
	columns, needs, triggers []string
	scans, inserted          int64
}

type DB struct {
	tables    map[string]*table
	functions map[string]string
	seeded    bool
}

// Open makes a database of the migrations for the test.
func Open(t *testing.T) *DB {
	t.Helper()
	d := &DB{tables: map[string]*table{}, functions: map[string]string{}}
	d.apply(t, "migrations")
	d.catalog(t)
	for _, tab := range d.tables {
		tab.scans, tab.inserted = 0, 0
	}
	t.Cleanup(func() { d.used(t) })
	return d
}

// Seed applies the fixtures.
func (d *DB) Seed(t *testing.T) {
	t.Helper()
	d.seeded = true
	d.apply(t, "fixtures")
}

// Add writes a row into the table that it says it is of.
func (d *DB) Add(row interface{ Table() string }) error {
	return d.Exec("INSERT INTO " + row.Table() + " (id) VALUES (1)")
}

func (d *DB) apply(t *testing.T, folder string) {
	t.Helper()
	dir := os.Getenv("TOY_DIR")
	if dir == "" {
		dir = "../../db"
	}
	files, err := filepath.Glob(filepath.Join(dir, folder, "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range strings.Split(string(data), ";\n") {
			if err := d.Exec(text); err != nil {
				t.Fatalf("%s: %v", filepath.Base(file), err)
			}
		}
	}
}

// Exec runs a statement.
func (d *DB) Exec(text string) error {
	words := strings.Fields(strings.NewReplacer("(", " ( ", ")", " ) ", ",", " , ").Replace(text))
	at := func(i int) string {
		if i < len(words) {
			return words[i]
		}
		return ""
	}
	known := func(name string) (*table, error) {
		if tab := d.tables[name]; tab != nil {
			return tab, nil
		}
		return nil, fmt.Errorf("%s: there is no table %q", text, name)
	}
	switch at(0) + at(1) {
	case "CREATETABLE":
		tab := &table{}
		for _, column := range strings.Split(strings.Join(words[4:len(words)-1], " "), ",") {
			tab.columns = append(tab.columns, strings.Fields(column)[0])
		}
		d.tables[at(2)] = tab
	case "CREATEFUNCTION":
		d.functions[at(2)] = strings.Split(text, "$$")[1]
	case "CREATETRIGGER":
		tab, err := known(at(6))
		if err != nil {
			return err
		}
		tab.triggers = append(tab.triggers, at(9))
	case "ALTERTABLE":
		tab, err := known(at(2))
		if err != nil {
			return err
		}
		if at(3) == "RENAME" {
			delete(d.tables, at(2))
			d.tables[at(5)] = tab
			break
		}
		tab.columns = append(tab.columns, at(5))
		if at(7) == "NOT" {
			tab.needs = append(tab.needs, at(5))
		}
	case "DROPTABLE":
		delete(d.tables, at(2))
	case "INSERTINTO":
		tab, err := known(at(2))
		if err != nil {
			return err
		}
		for _, column := range tab.needs {
			if !slices.Contains(words[3:slices.Index(words, "VALUES")], column) {
				return fmt.Errorf("%s: the column %q is null", text, column)
			}
		}
		tab.inserted++
		for _, fn := range tab.triggers {
			body := d.functions[fn]
			if err := d.Exec(body[strings.Index(body, "INSERT"):strings.Index(body, ";")]); err != nil {
				return err
			}
		}
	default:
		from := slices.IndexFunc(words, func(word string) bool { return strings.EqualFold(word, "from") })
		if from < 0 {
			break
		}
		tab, err := known(at(from + 1))
		if err != nil {
			return err
		}
		tab.scans++
		if !slices.Contains(tab.columns, at(1)) {
			return fmt.Errorf("%s: there is no column %q", text, at(1))
		}
	}
	return nil
}

func (d *DB) catalog(t *testing.T) {
	file := os.Getenv("TOY_CATALOG")
	if file == "" {
		return
	}
	if _, err := os.Stat(file); err == nil {
		return
	}
	catalog := map[string]any{"views": []string{}, "sequences": []string{}, "types": []string{}, "indexes": map[string]string{}, "foreignKeys": [][2]string{}}
	var tables []string
	depends, functions := [][2]string{}, map[string][]string{}
	for name, tab := range d.tables {
		tables = append(tables, "public."+name)
		for _, fn := range tab.triggers {
			depends = append(depends, [2]string{"table public." + name, "function public." + fn})
		}
	}
	for name, body := range d.functions {
		functions["public."+name] = []string{body}
	}
	slices.Sort(tables)
	catalog["tables"], catalog["depends"], catalog["functions"] = tables, depends, functions
	data, err := json.Marshal(catalog)
	if err != nil {
		t.Fatal(err)
	}
	temp := fmt.Sprintf("%s.%d", file, os.Getpid())
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(temp, file); err != nil {
		t.Fatal(err)
	}
}

func (d *DB) used(t *testing.T) {
	file := os.Getenv("TOY_USE")
	if file == "" {
		return
	}
	counts := map[string]map[string]int64{}
	for name, tab := range d.tables {
		if tab.scans+tab.inserted > 0 {
			counts["public."+name] = map[string]int64{"scans": tab.scans, "inserted": tab.inserted}
		}
	}
	line, err := json.Marshal(map[string]any{"database": "toy", "shared": false, "seeded": d.seeded, "seededFromRows": d.seeded, "unsure": "", "tables": counts})
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Write(append(line, '\n')); err != nil {
		t.Fatal(err)
	}
}
`

// A landing since the recording changes the code of every test here, so that
// every record is older than its code, and a migration then breaks the tests
// whose code came to its table with the landing: each in a way of its own. The
// others have old records too, and the plan leaves them out.
func TestAMigrationPicksTheOldRecordsWhoseCodeCanUseItsTable(t *testing.T) {
	t.Parallel()
	const (
		store = `package store

import (
	"os"

	"example.com/repo/libs/kit"
)

// Marks reads the marks: no recorded test calls it.
func Marks(d *kit.DB) error { return d.Exec("SELECT id FROM marks") }

// Put writes a row into a table that it is handed.
func Put(d *kit.DB, table string) error { return d.Exec("INSERT INTO " + table + " (id) VALUES (1)") }

// File sends the statement of a file that lies with the package of the test.
func File(d *kit.DB, name string) error {
	text, err := os.ReadFile("testdata/" + name + ".sql")
	if err != nil {
		return err
	}
	return d.Exec(string(text))
}
`
		// The code of the tests: STATEMENT, CALL and the like is what the
		// landing changes.
		app = `package app

import (
	_ "embed"

	"example.com/repo/libs/app/names"
	"example.com/repo/libs/app/store/gen"
	"example.com/repo/libs/kit"
	"example.com/repo/libs/app/store"
)

//go:embed ask.sql
var ask string

func Reads(d *kit.DB) error { return d.Exec("SELECT id FROM READS") }

func Calls(d *kit.DB) error { CALLS }

func Flagged(d *kit.DB) error {
	if names.Flag {
		return store.Marks(d)
	}
	return nil
}

func Embedded(d *kit.DB) error { return d.Exec(ask) }

func Named(d *kit.DB) error { return d.Exec("SELECT id FROM " + names.Table) }

func Handed(d *kit.DB) error { return store.Put(d, "HANDED") }

func Generated(d *kit.DB) error { return gen.New(d).GENERATED() }

func Fires(d *kit.DB) error { return d.Exec("INSERT INTO fires (FIRES) VALUES (1)") }

func Renamed(d *kit.DB) error { return d.Exec("SELECT id FROM RENAMED") }

func Apart(d *kit.DB) error { return d.Exec("SELECT APART FROM slots") }

func Filed(d *kit.DB) error { return store.File(d, "FILED") }

type slot struct{}

func (slot) Table() string { return "slots" }

type mark struct{}

func (mark) Table() string { return "marks" }

func Added(d *kit.DB) error { return d.Add(ADDED{}) }
`
		tests = `package app_test

import (
	"testing"

	"example.com/repo/libs/app"
	"example.com/repo/libs/kit"
)

func run(t *testing.T, does func(*kit.DB) error) {
	t.Helper()
	if err := does(kit.Open(t)); err != nil {
		t.Error(err)
	}
}

func TestReads(t *testing.T)     { run(t, app.Reads) }
func TestCalls(t *testing.T)     { run(t, app.Calls) }
func TestFlagged(t *testing.T)   { run(t, app.Flagged) }
func TestEmbedded(t *testing.T)  { run(t, app.Embedded) }
func TestNamed(t *testing.T)     { run(t, app.Named) }
func TestHanded(t *testing.T)    { run(t, app.Handed) }
func TestGenerated(t *testing.T) { run(t, app.Generated) }
func TestFires(t *testing.T)     { run(t, app.Fires) }
func TestRenamed(t *testing.T)   { run(t, app.Renamed) }
func TestApart(t *testing.T)     { run(t, app.Apart) }
func TestFiled(t *testing.T)     { run(t, app.Filed) }
func TestAdded(t *testing.T)     { run(t, app.Added) }
func TestSeeds(t *testing.T) {
	d := kit.Open(t)
	SEEDS
	if err := app.Apart(d); err != nil {
		t.Error(err)
	}
}
`
		queries = "-- name: ListSlots :many\nSELECT id FROM slots;\n\n-- name: ListMarks :many\nSELECT id FROM marks;\n"
		gen     = `// Code generated by sqlc. DO NOT EDIT.

package gen

import "example.com/repo/libs/kit"

type Queries struct{ db *kit.DB }

func New(db *kit.DB) *Queries { return &Queries{db} }

func (q *Queries) ListSlots() error { return q.db.Exec("SELECT id FROM slots") }

func (q *Queries) ListMarks() error { return q.db.Exec("SELECT id FROM marks") }
`
	)
	files := reachedModule(toyConfig)
	maps.Copy(files, map[string]string{
		"db/migrations/1.sql": "CREATE TABLE slots (id int, at int);\nCREATE TABLE marks (id int);\nCREATE TABLE tags (id int);\nCREATE TABLE fires (id int, at int);\n",
		"db/fixtures/1.sql":   "INSERT INTO marks (id) VALUES (7);\n",
		"libs/kit/kit.go":     toyKit,
	})
	for name, text := range map[string]string{"app.go": app, "app_test.go": tests, "store/store.go": store, "store/queries/marks.sql": queries, "store/gen/marks.sql.go": gen} {
		files["libs/app/"+name] = text
	}
	as := func(words map[string]string, more map[string]string) map[string]string {
		out := maps.Clone(more)
		out["libs/app/app.go"], out["libs/app/app_test.go"] = edited(app, words), edited(tests, words)
		return out
	}
	maps.Copy(files, as(map[string]string{
		"READS": "slots", "CALLS": "return nil", "HANDED": "slots", "GENERATED": "ListSlots", "FIRES": "id", "RENAMED": "tags", "APART": "id", "SEEDS": "", "FILED": "slots", "ADDED": "slot",
	}, map[string]string{
		"libs/app/testdata/marks.sql": "SELECT id FROM marks\n",
		"libs/app/testdata/slots.sql": "SELECT id FROM slots\n",
		"libs/app/ask.sql":            "SELECT id FROM slots\n",
		"libs/app/names/names.go":     "package names\n\nconst Flag = false\n\nconst Table = \"slots\"\n",
	}))
	w := newRealWorkspace(t, files)
	recorded := w.record()
	base := w.commit(as(map[string]string{
		"READS": "marks", "CALLS": "return store.Marks(d)", "HANDED": "marks", "GENERATED": "ListMarks", "FIRES": "at", "RENAMED": "labels", "APART": "at", "SEEDS": "d.Seed(t)", "FILED": "marks", "ADDED": "mark",
	}, map[string]string{
		"libs/app/ask.sql":        "SELECT id FROM marks\n",
		"libs/app/names/names.go": "package names\n\nconst Flag = true\n\nconst Table = \"marks\"\n",
		// A trigger that writes marks for a row of fires, and a table with
		// another name.
		"db/migrations/2.sql": "CREATE FUNCTION fired() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN INSERT INTO marks (id) VALUES (1); RETURN NEW; END$$;\n" +
			"CREATE TRIGGER fired AFTER INSERT ON fires EXECUTE FUNCTION fired ();\nALTER TABLE tags RENAME TO labels;\n",
	}))
	before := w.results()
	for test, ended := range before {
		if ended != "pass" {
			t.Fatalf("%s: %s before the change", test, ended)
		}
	}
	using := []string{"TestAdded", "TestCalls", "TestEmbedded", "TestFiled", "TestFires", "TestFlagged", "TestGenerated", "TestHanded", "TestNamed", "TestReads", "TestSeeds"}
	for _, c := range []struct {
		name, migration string
		// breaks are the tests that fail with the migration, and older those
		// that the plan picks for their old record.
		breaks, older []string
	}{
		{"a table that went", "DROP TABLE marks;\n", using, using},
		{"a column that a row has to give", "ALTER TABLE marks ADD COLUMN note text NOT NULL;\n", []string{"TestAdded", "TestFires", "TestHanded", "TestSeeds"}, using},
		// A name put together (TestHanded, TestNamed) and one that the kit asks a
		// value for (TestAdded) may be any table's, and what Seed does no recorded
		// test shows.
		{"a table that a landing gave its name", "ALTER TABLE labels RENAME TO words;\n", []string{"TestRenamed"}, []string{"TestAdded", "TestHanded", "TestNamed", "TestRenamed", "TestSeeds"}},
		{"a table of nobody", "CREATE TABLE notes (id int);\n", nil, []string{"TestAdded", "TestHanded", "TestNamed", "TestSeeds"}},
	} {
		w.commit(map[string]string{"db/migrations/3.sql": c.migration})
		var broke []string
		for test, ended := range w.results() {
			if ended == "fail" {
				broke = append(broke, strings.TrimPrefix(test, "libs/app "))
			}
		}
		slices.Sort(broke)
		if !slices.Equal(broke, c.breaks) {
			t.Errorf("%s: the change breaks %q, want %q", c.name, broke, c.breaks)
		}
		plan := w.plan(recorded, base, "-attribution")
		var picks, older []string
		for _, pick := range plan.Picks {
			picks = append(picks, pick.Name)
			if slices.ContainsFunc(pick.All, func(at int) bool {
				return strings.HasPrefix(plan.PickReasons[at], "its record is older than the code it runs")
			}) {
				older = append(older, pick.Name)
			}
		}
		slices.Sort(older)
		if !slices.Equal(older, c.older) {
			t.Errorf("%s: picked for their old records %q, want %q", c.name, older, c.older)
			for _, pick := range plan.Picks {
				t.Logf("%s: %s", pick.Name, pick.Reason)
			}
		}
		for _, test := range broke {
			if !slices.Contains(picks, test) {
				t.Errorf("%s: the change breaks %s, which the plan leaves out", c.name, test)
			}
		}
		w.git("reset", "-q", "--hard", base)
	}
}

// edited returns a text with other words for some of its words.
func edited(text string, words map[string]string) string {
	for word, to := range words {
		text = strings.ReplaceAll(text, word, to)
	}
	return text
}
