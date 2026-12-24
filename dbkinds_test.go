// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// kindsConfig is a config of two databases with schema trees of their
// own: the unnamed one, made from db/main/, and the kind accounts, made
// from db/accounts/, each seeded from its own fixtures.
func kindsConfig(t *testing.T) *testimpact.Config {
	t.Helper()
	cfg := fixtureConfig(t)
	cfg.Database = testimpact.Database{
		Migrations: []string{"db/main/"}, Fixtures: []string{"db/fixtures/main/"}, FixturesDir: "db/fixtures/main", DefaultSchema: "public",
		Kinds: map[string]*testimpact.Database{
			"accounts": {Migrations: []string{"db/accounts/"}, Fixtures: []string{"db/fixtures/accounts/"}, FixturesDir: "db/fixtures/accounts"},
		},
	}
	return cfg
}

// kindsFixture is a map of tests on the two databases of kindsConfig. Both
// catalogs hold a table public.users: the one of the unnamed database and
// the one of accounts are two tables.
//
//	TestOrders         the unnamed database: scanned orders
//	TestMainUsers      the unnamed database: scanned users
//	TestCheapMain      the unnamed database, the cheapest of it
//	TestAccountsUsers  accounts: scanned users
//	TestSessions       accounts: inserted into sessions
//	TestCheapAccounts  accounts, the cheapest of it
//	TestBoth           the unnamed database: scanned orders; accounts: scanned sessions
//	TestNoDatabase     none
func kindsFixture() (*testimpact.Map, map[string][]string) {
	rec := func(name string, millis int64, db *testimpact.DBUse, accounts *testimpact.DBUse) testimpact.Recorded {
		test := testimpact.Test{Package: "e2e/db", Name: name, Passed: true, Millis: millis, DB: db}
		if accounts != nil {
			test.DBs = map[string]*testimpact.DBUse{"accounts": accounts}
		}
		return testimpact.Recorded{Test: test}
	}
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		rec("TestOrders", 1000, &testimpact.DBUse{Seeded: true, Scanned: []string{"public.orders"}}, nil),
		rec("TestMainUsers", 1000, &testimpact.DBUse{Seeded: true, Scanned: []string{"public.users"}}, nil),
		rec("TestCheapMain", 10, &testimpact.DBUse{Seeded: true}, nil),
		rec("TestAccountsUsers", 1000, nil, &testimpact.DBUse{Seeded: true, Scanned: []string{"public.users"}}),
		rec("TestSessions", 1000, nil, &testimpact.DBUse{Seeded: true, Inserted: []string{"public.sessions"}}),
		rec("TestCheapAccounts", 20, nil, &testimpact.DBUse{Seeded: true}),
		rec("TestBoth", 1000, &testimpact.DBUse{Seeded: true, Scanned: []string{"public.orders"}}, &testimpact.DBUse{Seeded: true, Scanned: []string{"public.sessions"}}),
		rec("TestNoDatabase", 1000, nil, nil),
	}, nil)
	m.Catalog = &testimpact.Catalog{Tables: []string{"public.orders", "public.users"}}
	m.Catalogs = map[string]*testimpact.Catalog{"accounts": {
		Tables: []string{"public.sessions", "public.users"}, ForeignKeys: [][2]string{{"public.sessions", "public.users"}},
	}}
	var names []string
	for _, t := range m.Tests {
		names = append(names, t.Name)
	}
	return m, map[string][]string{"e2e/db": names}
}

// dirListed is a source that lists the files of its updated tree under a
// directory, as the fixtures of a database lie under its fixturesDir.
type dirListed struct{ source }

func (s dirListed) FixturesIn(dir string) ([]string, bool) {
	if dir == "" {
		return nil, false
	}
	var files []string
	for file := range s.updated {
		if strings.HasPrefix(file, dir+"/") {
			files = append(files, file)
		}
	}
	slices.Sort(files)
	return files, true
}

func picked(plan testimpact.Plan) (names []string, reasons map[string]string) {
	reasons = map[string]string{}
	for _, pick := range plan.Picks {
		names = append(names, pick.Name)
		reasons[pick.Name] = pick.Reason
	}
	return names, reasons
}

// A migration or fixture of a database kind is read against that kind's
// catalog, and reaches the tests by what they used of that kind's database
// alone: a table of the same name in the other database is another table.
func TestAFileOfADatabaseKindReachesTheUsersOfThatKindAlone(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		file, body string
		want       []string
		wantReason string // of the test named first in it, "<test>: <part of its reason>"
	}{
		{
			"a column added to the kind's users reaches who used the kind's users, and the cheapest test of the kind",
			"db/accounts/team/2.sql", "ALTER TABLE users ADD COLUMN note text;\n",
			[]string{"TestAccountsUsers", "TestCheapAccounts"},
			"TestAccountsUsers: uses the table public.users (scanned it), which db/accounts/team/2.sql changes (ALTER TABLE)",
		},
		{
			"a column added to the unnamed database's users reaches who used that users alone",
			"db/main/team/2.sql", "ALTER TABLE users ADD COLUMN note text;\n",
			[]string{"TestCheapMain", "TestMainUsers"},
			"TestMainUsers: uses the table public.users (scanned it), which db/main/team/2.sql changes (ALTER TABLE)",
		},
		{
			"a table of the kind reaches a test of both databases by its use of the kind",
			"db/accounts/team/2.sql", "ALTER TABLE sessions ADD COLUMN at timestamptz;\n",
			[]string{"TestBoth", "TestCheapAccounts", "TestSessions"},
			"TestBoth: uses the table public.sessions (scanned it), which db/accounts/team/2.sql changes (ALTER TABLE)",
		},
		{
			"a table only the other database has is not the kind's: every test of the kind runs",
			"db/accounts/team/2.sql", "ALTER TABLE orders ADD COLUMN note text;\n",
			[]string{"TestAccountsUsers", "TestBoth", "TestCheapAccounts", "TestSessions"},
			"TestSessions: holds a database made from the migrations, and db/accounts/team/2.sql was added: it names orders (ALTER TABLE), which neither the map's catalog nor a changed migration makes",
		},
		{
			"a fixture of the kind reaches who used what it writes there",
			"db/fixtures/accounts/team/2.sql", "INSERT INTO sessions (id) VALUES (1);\n",
			[]string{"TestBoth", "TestCheapAccounts", "TestSessions"},
			"TestSessions: uses the table public.sessions (inserted rows into it), which db/fixtures/accounts/team/2.sql changes (INSERT INTO)",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests := kindsFixture()
			plan := selectPlan(t, testimpact.Input{
				Map: m, Tests: tests, Changes: []testimpact.Change{{Path: c.file, Status: 'A'}},
				Source: dirListed{source{updated: map[string]string{c.file: c.body}}}, Config: kindsConfig(t),
			})
			if plan.Mode != testimpact.ModePicked {
				t.Fatalf("mode = %q (%q), want %q", plan.Mode, plan.Full, testimpact.ModePicked)
			}
			got, reasons := picked(plan)
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if name, part, ok := strings.Cut(c.wantReason, ": "); ok && !strings.Contains(reasons[name], part) {
				t.Errorf("the reason of %s = %q, want it to hold %q", name, reasons[name], part)
			}
		})
	}
}

// A kind whose catalog the map does not hold is read as a map without a
// catalog is: every test that holds a database of the kind runs for its
// migration, and no test of the other database does.
func TestAKindWithoutItsCatalogRunsEveryTestOfTheKind(t *testing.T) {
	t.Parallel()
	m, tests := kindsFixture()
	m.Catalogs = nil
	const file = "db/accounts/team/2.sql"
	plan := selectPlan(t, testimpact.Input{
		Map: m, Tests: tests, Changes: []testimpact.Change{{Path: file, Status: 'A'}},
		Source: dirListed{source{updated: map[string]string{file: "ALTER TABLE users ADD COLUMN note text;\n"}}}, Config: kindsConfig(t),
	})
	got, reasons := picked(plan)
	if want := []string{"TestAccountsUsers", "TestBoth", "TestCheapAccounts", "TestSessions"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q", got, want)
	}
	if !strings.Contains(reasons["TestSessions"], "the map holds no catalog") {
		t.Errorf("the reason of TestSessions = %q, want it to say the map holds no catalog", reasons["TestSessions"])
	}
}

// A config without kinds reads a map without kinds as it always did, and a
// use line without a kind as the unnamed database's.
func TestUseLinesAreFoldedByTheirKind(t *testing.T) {
	t.Parallel()
	lines, err := testimpact.ReadUseLines([]byte(`{"database":"a","tables":{"public.orders":{"scans":1}}}
{"database":"b","kind":"accounts","seeded":true,"tables":{"public.users":{"inserted":1}}}
`))
	if err != nil {
		t.Fatalf("read the lines: %v", err)
	}
	db, dbs := testimpact.FoldUses(lines, []string{"accounts"})
	if db == nil || !slices.Equal(db.Scanned, []string{"public.orders"}) || len(db.Inserted) != 0 || db.Seeded {
		t.Errorf("the unnamed database's use = %+v, want the scan of public.orders alone", db)
	}
	if a := dbs["accounts"]; a == nil || !slices.Equal(a.Inserted, []string{"public.users"}) || len(a.Scanned) != 0 || !a.Seeded || len(dbs) != 1 {
		t.Errorf("the kinds' use = %+v, want accounts: the insert into public.users, seeded", dbs)
	}
	// A kind the config does not name: the unnamed database's use is not
	// known, rather than the test running for no migration.
	db, dbs = testimpact.FoldUses(lines, nil)
	if db == nil || !strings.Contains(db.Unsure, `the database kind "accounts"`) || dbs != nil {
		t.Errorf("with no kinds, the use = %+v and %+v, want the unnamed one not known for the kind accounts, and no kind", db, dbs)
	}
	// A line of no kind is the unnamed database's, as FoldUse reads it.
	single, _ := testimpact.FoldUses(lines[:1], nil)
	if want := testimpact.FoldUse(lines[:1]); single == nil || !slices.Equal(single.Scanned, want.Scanned) || single.Unsure != want.Unsure {
		t.Errorf("FoldUses = %+v, want FoldUse's %+v", single, want)
	}
}

// The kinds' catalogs and uses go through merge, carry and the map's file.
func TestTheKindsGoThroughMergeCarryAndTheMapsFile(t *testing.T) {
	t.Parallel()
	cfg := kindsConfig(t)
	full, tests := kindsFixture()
	shard := func(names ...string) *testimpact.Map {
		var recs []testimpact.Recorded
		for _, test := range full.Tests {
			if slices.Contains(names, test.Name) {
				recs = append(recs, testimpact.Recorded{Test: test})
			}
		}
		m := testimpact.Build("c0", "e2e", nil, recs, nil)
		m.Catalog, m.Catalogs = full.Catalog, full.Catalogs
		return m
	}
	merged, err := testimpact.Merge([]*testimpact.Map{shard("TestOrders", "TestAccountsUsers"), shard("TestBoth", "TestSessions")})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	var buf bytes.Buffer
	if err := merged.Write(&buf); err != nil {
		t.Fatalf("write: %v", err)
	}
	read, err := testimpact.Read(&buf)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if c := read.Catalogs["accounts"]; c == nil || !slices.Equal(c.Tables, []string{"public.sessions", "public.users"}) || read.Catalog == nil {
		t.Fatalf("the map's catalogs = %+v and %+v, want the unnamed one and the kind's", read.Catalog, read.Catalogs)
	}
	byName := map[string]testimpact.Test{}
	for _, test := range read.Tests {
		byName[test.Name] = test
	}
	if both := byName["TestBoth"]; both.DB == nil || both.DBs["accounts"] == nil || !slices.Equal(both.DBs["accounts"].Scanned, []string{"public.sessions"}) {
		t.Errorf("TestBoth = %+v / %+v, want its use of each database", both.DB, both.DBs)
	}
	// A recording that saw TestBoth use more of the kind keeps both.
	fresh := testimpact.Build("c1", "e2e", nil, []testimpact.Recorded{{Test: testimpact.Test{
		Package: "e2e/db", Name: "TestBoth", Passed: true, Millis: 900,
		DB: &testimpact.DBUse{Seeded: true}, DBs: map[string]*testimpact.DBUse{"accounts": {Seeded: true, Changed: []string{"public.users"}}},
	}}}, nil)
	carried, err := testimpact.Carry(cfg, read, fresh, false, tests, func(string) bool { return false }, nil)
	if err != nil {
		t.Fatalf("carry: %v", err)
	}
	if carried.Catalogs["accounts"] == nil {
		t.Errorf("the carried map lost the kind's catalog: %+v", carried.Catalogs)
	}
	for _, test := range carried.Tests {
		if test.Name != "TestBoth" {
			continue
		}
		if a := test.DBs["accounts"]; a == nil || !slices.Equal(a.Scanned, []string{"public.sessions"}) || !slices.Equal(a.Changed, []string{"public.users"}) {
			t.Errorf("TestBoth's use of accounts after carry = %+v, want both recordings' together", a)
		}
	}
}

// The names of a test's code are read against the catalog of each
// database it holds, for its use of that database.
func TestTheNamesOfATestAreReadAgainstEachOfItsDatabases(t *testing.T) {
	t.Parallel()
	m, _ := kindsFixture()
	const pkg = "e2e/db"
	tree := textSource{pkg + "/x_test.go": "package db\n\nimport \"testing\"\n\nfunc TestBoth(t *testing.T) {\n\t_ = \"SELECT * FROM sessions JOIN users USING (id)\"\n\t_ = \"SELECT * FROM orders\"\n}\n"}
	testimpact.NameUse(kindsConfig(t), m, tree)
	for _, test := range m.Tests {
		if test.Name != "TestBoth" {
			continue
		}
		if got, want := test.DB.Named, []string{"table public.orders", "table public.users"}; !slices.Equal(got, want) {
			t.Errorf("the names of the unnamed database = %q, want %q", got, want)
		}
		if got, want := test.DBs["accounts"].Named, []string{"table public.sessions", "table public.users"}; !slices.Equal(got, want) {
			t.Errorf("the names of accounts = %q, want %q", got, want)
		}
	}
}

// Two recordings are compared database by database, a kind's difference
// named by it.
func TestTwoRecordingsAreComparedByEachDatabase(t *testing.T) {
	t.Parallel()
	a, _ := kindsFixture()
	b, _ := kindsFixture()
	for at := range b.Tests {
		if b.Tests[at].Name == "TestSessions" {
			b.Tests[at].DBs["accounts"] = &testimpact.DBUse{Seeded: true, Inserted: []string{"public.sessions", "public.users"}}
		}
	}
	lines, compared := testimpact.DiffUse(a, b)
	want := []string{"e2e/db TestSessions: the database kind accounts: used only in the first: ; only in the second: public.users"}
	if compared != 7 || !slices.Equal(lines, want) {
		t.Errorf("compared %d and found %q, want 7 and %q", compared, lines, want)
	}
}

// Seed writes the rows of each database apart: where a migration of a kind
// reaches what Seed uses, the test that answers for Seed is the cheapest
// that seeds the kind's database by the fixtures' rows, never one of the
// other database, however cheap.
func TestSeedIsAnsweredByATestOfTheMigrationsKind(t *testing.T) {
	t.Parallel()
	cfg := kindsConfig(t)
	cfg.Database.FilesMap = &testimpact.FilesMap{EmbeddedOpen: "db/main/embed.go#files.Open", EmbeddedRoles: "db/main/embed.go#Roles", Migrate: "libs/db/migrate.go#Migrate"}
	cfg.Database.Kinds["accounts"].FilesMap = &testimpact.FilesMap{EmbeddedOpen: "db/accounts/embed.go#files.Open", EmbeddedRoles: "db/accounts/embed.go#Roles", Migrate: "libs/db/migrate.go#Migrate"}
	m, tests := kindsFixture()
	recs := make([]testimpact.Recorded, 0, len(m.Tests))
	for _, test := range m.Tests {
		for _, use := range append([]*testimpact.DBUse{test.DB}, test.DBs["accounts"]) {
			if use != nil {
				use.SeededFromRows = true
			}
		}
		recs = append(recs, testimpact.Recorded{Test: test})
	}
	known := []string{"db/main/embed.go#files.Open", "db/main/embed.go#Roles", "db/accounts/embed.go#files.Open", "db/accounts/embed.go#Roles", "libs/db/migrate.go#Migrate"}
	built := testimpact.Build("c0", "e2e", known, recs, nil)
	built.Catalog, built.Catalogs = m.Catalog, m.Catalogs
	const fixture, migration = "db/fixtures/accounts/team/1.sql", "db/accounts/team/2.sql"
	tree := map[string]string{fixture: "INSERT INTO users (id) VALUES (1);\n"}
	updated := map[string]string{fixture: tree[fixture], migration: "ALTER TABLE users ADD COLUMN note text;\n"}
	plan := selectPlan(t, testimpact.Input{
		Map: built, Tests: tests, Changes: []testimpact.Change{{Path: migration, Status: 'A'}},
		Source: dirListed{source{old: tree, updated: updated}}, Config: cfg,
	})
	got, reasons := picked(plan)
	if slices.Contains(got, "TestCheapMain") || !slices.Contains(got, "TestCheapAccounts") || !slices.Contains(got, "TestAccountsUsers") {
		t.Errorf("picked %q, want TestAccountsUsers and TestCheapAccounts, and no test of the unnamed database", got)
	}
	if !slices.Equal(plan.SeedStandIns, []string{"e2e/db TestCheapAccounts"}) {
		t.Errorf("Seed's stand-ins = %q, want the cheapest test of accounts alone", plan.SeedStandIns)
	}
	for _, name := range got {
		if slices.Contains([]string{"TestOrders", "TestMainUsers", "TestCheapMain"}, name) {
			t.Errorf("%s, a test of the unnamed database alone, was picked: %s", name, reasons[name])
		}
	}
}

// A function of database.argumentFunctions written in C, such as one an
// extension provides to distribute a table, has no SQL body: the catalog
// holds the name of its symbol, or does not list it at all. Either way it
// is believed by the digest the config gives, and its call with constants
// beside the table reaches the users of that table alone.
func TestAnArgumentFunctionWrittenInCIsBelievedByItsDigest(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const migration = "db/migrations/team/2.sql"
	identity := testimpact.IdentityDigest("create_x")
	if identity != "842979184d4a" {
		t.Fatalf("the identity of create_x = %s, want 842979184d4a, as docs/config.md shows it", identity)
	}
	reached := with(migrationAlways, "TestTasks", "TestView")
	cases := []struct {
		name    string
		listed  bool   // the catalog lists create_x, its body the symbol's name
		digest  string // the config's
		body    string
		want    []string
		problem string // part of the reason of TestAudit, where every test runs
	}{
		{"listed, its body the symbol's name", true, identity, "SELECT create_x('tasks', 'actor_id');\n", reached, ""},
		{"not listed, by its identity", false, identity, "SELECT create_x('tasks', 'actor_id');\n", reached, ""},
		{"with constants by name and cast", false, identity, "SELECT public.create_x('tasks'::regclass, 'actor_id', colocate_with => 'none', shards => 4, flag => true);\n", reached, ""},
		{"a digest that is not its own", false, "0123456789ab", "SELECT create_x('tasks', 'actor_id');\n", with(everyDatabase, "TestEmbedded", "TestListsMigrations", "TestReadsMigrations"),
			"the function create_x is not the one the config's database.argumentFunctions was reviewed against"},
		{"an argument that is no constant", true, identity, "SELECT create_x('tasks', actor_id);\n", with(everyDatabase, "TestEmbedded", "TestListsMigrations", "TestReadsMigrations"),
			"is not understood"},
		{"made by the change itself", false, identity, "CREATE FUNCTION create_x(regclass, text) RETURNS void LANGUAGE c AS 'x_lib', 'create_x';\nSELECT create_x('tasks', 'actor_id');\n",
			with(everyDatabase, "TestEmbedded", "TestListsMigrations", "TestReadsMigrations"), "the function create_x is not the one"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests := dbFixture()
			if c.listed {
				m.Catalog.Functions["public.create_x"] = []string{"create_x"}
			}
			plan := selectPlan(t, testimpact.Input{
				Map: m, Tests: tests, Changes: []testimpact.Change{{Path: migration, Status: 'A'}},
				Source: listed{source{updated: map[string]string{migration: c.body}}},
				Config: withArguments(cfg, map[string]string{"enable_row_policy": policyDigest(), "create_x": c.digest}),
			})
			got, reasons := picked(plan)
			if plan.Mode != testimpact.ModePicked || !slices.Equal(got, c.want) {
				t.Errorf("mode %q, picked %q, want %q", plan.Mode, got, c.want)
			}
			if c.problem != "" && !strings.Contains(reasons["TestAudit"], c.problem) {
				t.Errorf("the reason of TestAudit = %q, want it to hold %q", reasons["TestAudit"], c.problem)
			}
		})
	}
}
