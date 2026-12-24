// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// seedWays marks how each seeded test of the map seeded its databases:
// every one by the fixtures' rows, but those named in ways: "fixtures" (the
// fixtures applied themselves, or a pair of the shared database), "both" (a
// mixed history) or "none" (a record of an older kit, which says neither).
func seedWays(m *testimpact.Map, ways map[string]string) {
	for i, t := range m.Tests {
		if t.DB == nil || !t.DB.Seeded {
			continue
		}
		use := *t.DB
		use.SeededFromRows, use.SeededByFixtures = false, false
		switch ways[t.Name] {
		case "fixtures":
			use.SeededByFixtures = true
		case "both":
			use.SeededFromRows, use.SeededByFixtures = true, true
		case "none":
		default:
			use.SeededFromRows = true
		}
		m.Tests[i].DB = &use
	}
}

// addTest adds a recorded test to the map and to the tree's tests.
func addTest(m *testimpact.Map, tests map[string][]string, t testimpact.Test) {
	m.Tests = append(m.Tests, t)
	tests[t.Package] = append(tests[t.Package], t.Name)
}

// addFunc adds the function key to the map, executed by the tests named.
func addFunc(m *testimpact.Map, key string, names ...string) {
	at, _ := slices.BinarySearch(m.Funcs, key)
	m.Funcs = slices.Insert(m.Funcs, at, key)
	for i, t := range m.Tests {
		executed := make([]int, 0, len(t.Executed)+1)
		for _, f := range t.Executed {
			if f >= at {
				f++
			}
			executed = append(executed, f)
		}
		if slices.Contains(names, t.Name) {
			executed = append(executed, at)
			slices.Sort(executed)
		}
		m.Tests[i].Executed = executed
	}
}

// executes marks the test of that name as one that executed the function
// key, which the map holds.
func executes(m *testimpact.Map, name, key string) {
	at := slices.Index(m.Funcs, key)
	for i, t := range m.Tests {
		if t.Name == name && !slices.Contains(t.Executed, at) {
			m.Tests[i].Executed = slices.Sorted(slices.Values(append(slices.Clone(t.Executed), at)))
		}
	}
}

// seedingTests adds two cheap tests of another package that seed by the
// fixtures' rows and use nothing: the stand-ins where the cheapest of the
// map cannot be one.
func seedingTests(m *testimpact.Map, tests map[string][]string) {
	for name, millis := range map[string]int64{"TestSeedFirst": 20, "TestSeedSecond": 30} {
		addTest(m, tests, testimpact.Test{Package: "e2e/seed", Name: name, Passed: true, Millis: millis, DB: &testimpact.DBUse{Seeded: true, SeededFromRows: true}})
	}
}

// standInCase is one change, the tree it is judged in, and what it picks
// where the seeded tests seed by the fixtures' rows.
type standInCase struct {
	name string
	// fixtures are the tree's fixtures beside the change; nil for those of
	// standInFixtures.
	fixtures map[string]string
	// change are the files the change adds; edits the Go files it changes
	// (old, new); since the files that landed after the map (old, new).
	change map[string]string
	edits  map[string][2]string
	since  map[string][2]string
	// edit changes the map before the ways are marked.
	edit func(m *testimpact.Map, tests map[string][]string)
	ways map[string]string
	// levels are those the plan is made at.
	levels testimpact.Levels
	// want are the picks, by "<package> <name>" or, in e2e/db, by name;
	// wantStandIns the plan's stand-ins, nil where none answers.
	want         []string
	wantStandIns []string
	wantReason   string // "<package> <name>: <a part of its first reason>"
	wantNote     string // a part of a note of the plan
	noNote       string // a part no note of the plan holds
}

var standInFixtures = map[string]string{
	"db/fixtures/host/1.sql": "INSERT INTO holds (actor_id, state) VALUES (1, 'open');\n",
	"db/fixtures/team/1.sql": "INSERT INTO task_notes VALUES (1, 1);\n",
}

const renameHolds = "ALTER TABLE holds RENAME COLUMN state TO state_gone;\n"

// selectStandIn makes the plan of a case, with its ways or with every
// seeded test's record of an older kit (old).
func selectStandIn(t testing.TB, cfg *testimpact.Config, c standInCase, old bool) testimpact.Plan {
	m, tests := dbFixture()
	if c.edit != nil {
		c.edit(m, tests)
	}
	ways := c.ways
	if old {
		ways = map[string]string{}
		for _, t := range m.Tests {
			ways[t.Name] = "none"
		}
	}
	seedWays(m, ways)
	fixtures := c.fixtures
	if fixtures == nil {
		fixtures = standInFixtures
	}
	before, updated := map[string]string{}, map[string]string{}
	for file, body := range fixtures {
		before[file], updated[file] = body, body
	}
	var changes, since []testimpact.Change
	for file, body := range c.change {
		updated[file] = body
		changes = append(changes, testimpact.Change{Path: file, Status: 'A'})
	}
	for file, bodies := range c.edits {
		before[file], updated[file] = bodies[0], bodies[1]
		changes = append(changes, testimpact.Change{Path: file, Status: 'M'})
	}
	for file, bodies := range c.since {
		before[file], updated[file] = bodies[0], bodies[1]
		status := byte('M')
		if bodies[0] == "" {
			delete(before, file)
			status = 'A'
		}
		since = append(since, testimpact.Change{Path: file, Status: status})
	}
	byPath := func(a, b testimpact.Change) int { return strings.Compare(a.Path, b.Path) }
	slices.SortFunc(changes, byPath)
	slices.SortFunc(since, byPath)
	plan := selectPlan(t, testimpact.Input{
		Map: m, Tests: tests, Changes: changes, Since: since, Source: listed{source{old: before, updated: updated}},
		Config: cfg, Levels: c.levels,
	})
	return plan
}

// names are the picks of a plan, each by name in e2e/db and by
// "<package> <name>" elsewhere.
func names(plan testimpact.Plan) []string {
	var out []string
	for _, pick := range plan.Picks {
		if pick.Package == "e2e/db" {
			out = append(out, pick.Name)
		} else {
			out = append(out, pick.Package+" "+pick.Name)
		}
	}
	sort.Strings(out)
	return out
}

// runStandInCases runs each case with its ways and with records of an older
// kit, and holds both plans to what the rule promises: the picks are the
// case's, never more than the older records pick, a stand-in only where the
// case names one, and the dropped tests exactly those the older records
// pick and the case does not.
func runStandInCases(t *testing.T, cases []standInCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			plan := selectStandIn(t, withArguments(exampleConfig(t), map[string]string{"enable_row_policy": policyDigest()}), c, false)
			today := selectStandIn(t, withArguments(exampleConfig(t), map[string]string{"enable_row_policy": policyDigest()}), c, true)
			if plan.Mode != testimpact.ModePicked {
				t.Fatalf("mode = %q (%v), want %q", plan.Mode, plan.Full, testimpact.ModePicked)
			}
			got, was := names(plan), names(today)
			if want := slices.Sorted(slices.Values(c.want)); !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q", got, want)
				for _, pick := range plan.Picks {
					if !slices.Contains(want, pick.Name) && !slices.Contains(want, pick.Package+" "+pick.Name) {
						t.Logf("%s %s: %s", pick.Package, pick.Name, pick.Reason)
					}
				}
			}
			var more []string
			for _, name := range got {
				if !slices.Contains(was, name) {
					more = append(more, name)
				}
			}
			if len(more) > 0 {
				t.Errorf("picked %q, which a map of records that say no way of Seed does not pick: the rule only takes away", more)
			}
			if !slices.Equal(plan.SeedStandIns, c.wantStandIns) {
				t.Errorf("SeedStandIns = %q, want %q", plan.SeedStandIns, c.wantStandIns)
			}
			var dropped []string
			for _, pick := range today.Picks {
				if id := pick.Package + " " + pick.Name; !slices.ContainsFunc(plan.Picks, func(p testimpact.Pick) bool { return p.Package+" "+p.Name == id }) {
					dropped = append(dropped, id)
				}
			}
			sort.Strings(dropped)
			if !slices.Equal(plan.SeedDropped, dropped) {
				t.Errorf("SeedDropped = %q, want %q, what the older records pick and this plan does not", plan.SeedDropped, dropped)
			}
			if len(today.SeedStandIns)+len(today.SeedDropped) > 0 {
				t.Errorf("a map of records that say no way of Seed names stand-ins %q and dropped %q, want none", today.SeedStandIns, today.SeedDropped)
			}
			if c.wantReason != "" {
				id, part, _ := strings.Cut(c.wantReason, ": ")
				reason := ""
				for _, pick := range plan.Picks {
					if pick.Package+" "+pick.Name == id || "e2e/db "+id == pick.Package+" "+pick.Name {
						reason = pick.Reason
					}
				}
				if !strings.Contains(reason, part) {
					t.Errorf("%s runs because %q, want a reason that holds %q", id, reason, part)
				}
			}
			if c.wantNote != "" && !slices.ContainsFunc(plan.Notes, func(note string) bool { return strings.Contains(note, c.wantNote) }) {
				t.Errorf("the notes are %q, want one that holds %q", plan.Notes, c.wantNote)
			}
			if c.noNote != "" && slices.ContainsFunc(plan.Notes, func(note string) bool { return strings.Contains(note, c.noNote) }) {
				t.Errorf("the notes are %q, want none that holds %q", plan.Notes, c.noNote)
			}
		})
	}
}

const (
	cheapStandIn = "e2e/db TestCheap"
	seedStandIn  = "e2e/seed TestSeedFirst"
)

// Seed writes the same rows into every test that seeds by the fixtures'
// rows: a migration that reaches what Seed uses runs the cheapest of them,
// and of the others those that used what Seed's writes reach through it.
func TestAStandInAnswersForSeedWhereEveryTestSeedsByRows(t *testing.T) {
	t.Parallel()
	const migration = "db/migrations/team/2.sql"
	every := with(migrationAlways, everySeeded...)
	runStandInCases(t, []standInCase{
		{
			name:         "a renamed column of a table a fixture writes",
			change:       map[string]string{migration: renameHolds},
			want:         with(migrationAlways, "TestHolds", "TestAudit"),
			wantStandIns: []string{cheapStandIn},
			wantReason:   "TestAudit: seeds its database by the fixtures' rows, and used the table public.audit (scanned it), which Seed's writes of the table public.holds reach, and Seed uses the table public.holds (db/fixtures/host/1.sql writes it), which db/migrations/team/2.sql changes (ALTER TABLE)",
			wantNote:     "db/migrations/team/2.sql was added: Seed is answered by e2e/db TestCheap, which seeds its database by the fixtures' rows: a test that seeds so and used none of function public.holds_guard, table public.audit, table public.holds, type public.hold_state is not picked for Seed.",
		},
		{
			// Both run by the rule of the object too, whose reason comes
			// first; TestNotes, which used neither, does not.
			name:         "a table only the trigger of a fixture's table writes",
			change:       map[string]string{migration: "ALTER TABLE audit ADD COLUMN mark int NOT NULL;\n"},
			want:         with(migrationAlways, "TestAudit", "TestHolds"),
			wantStandIns: []string{cheapStandIn},
		},
		{
			// Seed writes task_notes, whose key leads to tasks: what tasks
			// reaches is Seed's use of it, not its writes.
			name:         "a table only a foreign key of a fixture's table leads to",
			change:       map[string]string{migration: "ALTER TABLE tasks ADD COLUMN mark int;\n"},
			want:         with(migrationAlways, "TestTasks", "TestView", "TestNotes", "TestSequence"),
			wantStandIns: []string{cheapStandIn},
			wantReason:   "TestSequence: seeds its database by the fixtures' rows, and used the sequence public.task_numbers (read it), which the table public.tasks that Seed uses reaches, and Seed uses the table public.tasks (db/fixtures/team/1.sql writes the table public.task_notes, whose foreign key leads to it)",
		},
		{
			name: "a new trigger whose condition calls a function of the database that writes another table",
			edit: func(m *testimpact.Map, _ map[string][]string) {
				m.Catalog.Functions["public.log_it"] = []string{"BEGIN INSERT INTO lonely VALUES (1); RETURN true; END"}
			},
			change:     map[string]string{migration: "CREATE TRIGGER t BEFORE INSERT ON holds FOR EACH ROW WHEN (log_it()) EXECUTE FUNCTION holds_guard();\n"},
			want:       every,
			wantReason: "TestLonely: seeds its database, and Seed uses the table public.holds",
			wantNote:   "Seed is not answered by a stand-in: the table public.holds, which Seed's writes of the table public.holds reach: db/migrations/team/2.sql (CREATE TRIGGER holds) calls the function public.log_it",
		},
		{
			name:         "a new trigger whose condition calls none of the database's functions",
			change:       map[string]string{migration: "CREATE TRIGGER t BEFORE UPDATE ON holds FOR EACH ROW WHEN (OLD.state IS DISTINCT FROM NEW.state) EXECUTE FUNCTION holds_guard();\n"},
			want:         with(migrationAlways, "TestHolds", "TestAudit"),
			wantStandIns: []string{cheapStandIn},
		},
		{
			// The function the change's body calls is made by a file that
			// sorts after the body's own: the body is read again once both
			// are declared.
			name: "a changed body that calls a function a later file makes",
			change: map[string]string{
				migration:                  "CREATE OR REPLACE FUNCTION holds_guard() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM stamp_b(); INSERT INTO audit VALUES (1); RETURN NEW; END $$;\n",
				"db/migrations/team/3.sql": "CREATE FUNCTION stamp_b() RETURNS void LANGUAGE plpgsql AS $$ BEGIN INSERT INTO lonely VALUES (1); END $$;\n",
			},
			want:         with(migrationAlways, "TestHolds", "TestAudit", "TestLonely"),
			wantStandIns: []string{cheapStandIn},
			wantReason:   "TestLonely: seeds its database by the fixtures' rows, and used the table public.lonely (a statement of its code names it), which Seed's writes of the table public.holds reach",
		},
		{
			name:       "a default that reads a sequence by its name",
			change:     map[string]string{migration: "ALTER TABLE holds ALTER COLUMN id SET DEFAULT nextval('task_numbers');\n"},
			want:       every,
			wantReason: "TestTasks: seeds its database, and Seed uses the table public.holds",
			wantNote:   "db/migrations/team/2.sql: Seed is not answered by a stand-in: the table public.holds, which Seed's writes of the table public.holds reach: db/migrations/team/2.sql (ALTER TABLE holds) names the sequence public.task_numbers in a string",
		},
		{
			name:   "a check that calls a function of the database",
			change: map[string]string{migration: "ALTER TABLE holds ADD CONSTRAINT holds_fine CHECK (holds_guard() IS NOT NULL);\n"},
			want:   every,
		},
		{
			name:   "a default that calls a function of the database",
			change: map[string]string{migration: "ALTER TABLE holds ADD COLUMN mark int DEFAULT holds_guard();\n"},
			want:   every,
		},
		{
			name: "a new trigger whose function writes another table",
			change: map[string]string{migration: "CREATE FUNCTION lonely_log() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO lonely VALUES (1); RETURN NEW; END $$;\n" +
				"CREATE TRIGGER lonely_log AFTER INSERT ON holds FOR EACH ROW EXECUTE FUNCTION lonely_log();\n"},
			want:         with(migrationAlways, "TestHolds", "TestAudit", "TestLonely"),
			wantStandIns: []string{cheapStandIn},
			wantReason:   "TestLonely: used the table public.lonely (a statement of its code names it), which Seed's writes of the table public.holds reach",
		},
		{
			name:     "a fixture's table whose trigger builds its statements",
			fixtures: map[string]string{"db/fixtures/team/1.sql": "INSERT INTO watched VALUES (1);\n", "db/fixtures/host/1.sql": standInFixtures["db/fixtures/host/1.sql"]},
			change:   map[string]string{migration: renameHolds},
			want:     every,
		},
		{
			name:     "a new trigger whose function is not known",
			change:   map[string]string{migration: "CREATE TRIGGER x AFTER INSERT ON holds FOR EACH ROW EXECUTE FUNCTION nowhere();\n"},
			want:     every,
			wantNote: "Seed is not answered by a stand-in: a trigger of the table public.holds, which Seed's writes of the table public.holds reach, runs a function that is not known",
		},
		{
			// The fixture removes rows of tasks: the tables whose keys lead
			// there, the views over it and its sequence are what it reaches.
			name:         "a fixture that removes rows of a table with a foreign key's child and a view",
			fixtures:     map[string]string{"db/fixtures/team/1.sql": "DELETE FROM tasks;\n"},
			change:       map[string]string{migration: "ALTER TABLE tasks ADD COLUMN mark int;\n"},
			want:         with(migrationAlways, "TestTasks", "TestNotes", "TestView", "TestSequence"),
			wantStandIns: []string{cheapStandIn},
			wantReason:   "TestNotes: used the table public.task_notes (updated or deleted its rows), which Seed's writes of the table public.tasks reach",
		},
		{
			name:   "tests that seed by the fixtures, of a mixed history or of an older kit",
			change: map[string]string{migration: renameHolds},
			ways:   map[string]string{"TestTasks": "fixtures", "TestNotes": "both", "TestView": "none"},
			want:   with(migrationAlways, "TestHolds", "TestAudit", "TestTasks", "TestNotes", "TestView"),
			// TestTasks's reason is today's.
			wantStandIns: []string{cheapStandIn},
			wantReason:   "TestTasks: seeds its database, and Seed uses the table public.holds (db/fixtures/host/1.sql writes it), which db/migrations/team/2.sql changes (ALTER TABLE)",
		},
		{
			name: "a trigger's function that removes rows of a table with a foreign key's child",
			change: map[string]string{migration: "CREATE FUNCTION holds_purge() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN DELETE FROM tasks; RETURN NEW; END $$;\n" +
				"CREATE TRIGGER holds_purge AFTER INSERT ON holds FOR EACH ROW EXECUTE FUNCTION holds_purge();\n"},
			want:         with(migrationAlways, "TestHolds", "TestAudit", "TestTasks", "TestNotes", "TestView", "TestSequence"),
			wantStandIns: []string{cheapStandIn},
		},
		{
			name: "a function the same file makes, in a default",
			change: map[string]string{migration: "CREATE FUNCTION stamp() RETURNS int LANGUAGE sql AS $$ INSERT INTO lonely VALUES (1) RETURNING 1 $$;\n" +
				"ALTER TABLE holds ADD COLUMN s int DEFAULT stamp();\n"},
			want:     every,
			wantNote: "db/migrations/team/2.sql (ALTER TABLE holds) calls the function public.stamp",
		},
		{
			name:   "a sequence the same file makes, in a default",
			change: map[string]string{migration: "CREATE SEQUENCE hold_numbers;\nALTER TABLE holds ALTER COLUMN id SET DEFAULT nextval('hold_numbers'::regclass);\n"},
			want:   every,
		},
		{
			name: "a table that copies another's defaults (LIKE), written by a trigger of a fixture's table",
			change: map[string]string{migration: "CREATE TABLE holds2 (LIKE holds INCLUDING ALL);\n" +
				"CREATE FUNCTION copy_hold() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO holds2 VALUES (NEW.*); RETURN NEW; END $$;\n" +
				"CREATE TRIGGER copy_hold AFTER INSERT ON holds FOR EACH ROW EXECUTE FUNCTION copy_hold();\n"},
			want:     every,
			wantNote: "copies what another table hangs on its rows (LIKE)",
		},
		{
			// next_number reads lonely and writes what it returns into
			// tasks: a change of lonely changes Seed's rows of tasks.
			name:     "a fixture's call of a function whose result its table holds",
			fixtures: map[string]string{"db/fixtures/team/1.sql": "INSERT INTO tasks (id, n) VALUES (1, next_number());\n"},
			change:   map[string]string{migration: "ALTER TABLE lonely ADD COLUMN mark int;\n"},
			edit: func(m *testimpact.Map, _ map[string][]string) {
				m.Catalog.Functions["public.next_number"] = []string{"SELECT count(*) FROM lonely"}
			},
			want:         with(migrationAlways, "TestLonely", "TestTasks", "TestNotes", "TestView", "TestSequence"),
			wantStandIns: []string{cheapStandIn},
			wantReason:   "TestTasks: used the table public.tasks (inserted rows into it), which Seed's writes of the table public.tasks reach",
		},
		{
			// Another fixture writes lonely, so Seed uses it; the call by
			// its schema of next_number, which reads lonely, writes tasks.
			name: "a fixture's call by its schema of a function whose result its table holds",
			fixtures: map[string]string{
				"db/fixtures/host/1.sql": "INSERT INTO lonely VALUES (1);\n",
				"db/fixtures/team/1.sql": "INSERT INTO tasks (id, n) VALUES (1, public.next_number());\n",
			},
			change: map[string]string{migration: "ALTER TABLE lonely ADD COLUMN mark int;\n"},
			edit: func(m *testimpact.Map, _ map[string][]string) {
				m.Catalog.Functions["public.next_number"] = []string{"SELECT count(*) FROM lonely"}
			},
			want:         with(migrationAlways, "TestLonely", "TestTasks", "TestNotes", "TestView", "TestSequence"),
			wantStandIns: []string{cheapStandIn},
			wantReason:   "TestTasks: seeds its database by the fixtures' rows, and used the table public.tasks (inserted rows into it), which Seed's writes of the table public.tasks reach",
		},
		{
			name:     "a fixture's call by its schema of a function no name stands for",
			fixtures: map[string]string{"db/fixtures/team/1.sql": "INSERT INTO tasks (id, n) VALUES (1, elsewhere.next_number());\n"},
			change:   map[string]string{migration: "ALTER TABLE tasks ADD COLUMN mark int;\n"},
			want:     every,
			wantNote: "Seed is not answered by a stand-in: db/fixtures/team/1.sql calls elsewhere.next_number, which neither the map's catalog nor a changed migration makes, in a statement that writes tasks (INSERT INTO)",
		},
		{
			name: "a function of a fixture's trigger that reads the catalogs to name a sequence",
			edit: func(m *testimpact.Map, _ map[string][]string) {
				m.Catalog.Functions["public.holds_guard"] = []string{"BEGIN PERFORM setval(format('%I_seq', 'x')::regclass, 1000); INSERT INTO audit VALUES (1); RETURN NEW; END"}
			},
			change: map[string]string{migration: renameHolds},
			want:   every,
		},
		{
			name: "a function of a fixture's trigger that computes a sequence's name",
			edit: func(m *testimpact.Map, _ map[string][]string) {
				m.Catalog.Functions["public.holds_guard"] = []string{"BEGIN PERFORM nextval(tg_argv[0]); INSERT INTO audit VALUES (1); RETURN NEW; END"}
			},
			change:   map[string]string{migration: renameHolds},
			want:     every,
			wantNote: "calls nextval with a name it computes",
		},
		{
			name: "a view over a view over what a trigger's function writes",
			edit: func(m *testimpact.Map, tests map[string][]string) {
				m.Catalog.Views = append(m.Catalog.Views, "public.task_view2")
				m.Catalog.Depends = append(m.Catalog.Depends, [2]string{"view public.task_view2", "view public.task_view"})
				addTest(m, tests, testimpact.Test{Package: "e2e/db", Name: "TestView2", Passed: true, Millis: 1000, DB: &testimpact.DBUse{Seeded: true, Named: []string{"view public.task_view2"}}})
			},
			change: map[string]string{migration: "CREATE FUNCTION holds_purge() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN DELETE FROM tasks; RETURN NEW; END $$;\n" +
				"CREATE TRIGGER holds_purge AFTER INSERT ON holds FOR EACH ROW EXECUTE FUNCTION holds_purge();\n"},
			want:         with(migrationAlways, "TestHolds", "TestAudit", "TestTasks", "TestNotes", "TestView", "TestView2", "TestSequence"),
			wantStandIns: []string{cheapStandIn},
			wantReason:   "TestView2: used the view public.task_view2",
		},
		{
			// A body of the SQL standard has no text in the catalog: what it
			// writes is in its edges alone.
			name: "a trigger's function whose body the catalog holds no text of",
			edit: func(m *testimpact.Map, _ map[string][]string) {
				m.Catalog.Functions["public.atomic_log"] = []string{""}
				m.Catalog.Depends = append(m.Catalog.Depends, [2]string{"function public.atomic_log", "table public.lonely"}, [2]string{"table public.holds", "function public.atomic_log"})
			},
			change:       map[string]string{migration: renameHolds},
			want:         with(migrationAlways, "TestHolds", "TestAudit", "TestLonely"),
			wantStandIns: []string{cheapStandIn},
		},
		{
			name: "a column of a domain whose check calls a function that names a table",
			edit: func(m *testimpact.Map, _ map[string][]string) {
				m.Catalog.Types = append(m.Catalog.Types, "public.positive")
				m.Catalog.Functions["public.lonely_check"] = []string{"SELECT count(*) > 0 FROM lonely"}
				m.Catalog.Depends = append(m.Catalog.Depends, [2]string{"table public.holds", "type public.positive"}, [2]string{"type public.positive", "function public.lonely_check"})
			},
			change:       map[string]string{migration: renameHolds},
			want:         with(migrationAlways, "TestHolds", "TestAudit", "TestLonely"),
			wantStandIns: []string{cheapStandIn},
		},
		{
			name: "a new column of a domain whose check calls a function",
			edit: func(m *testimpact.Map, _ map[string][]string) {
				m.Catalog.Types = append(m.Catalog.Types, "public.positive")
				m.Catalog.Functions["public.is_positive"] = []string{"SELECT true"}
				m.Catalog.Depends = append(m.Catalog.Depends, [2]string{"type public.positive", "function public.is_positive"})
			},
			change:   map[string]string{migration: "ALTER TABLE holds ADD COLUMN p positive;\n"},
			want:     every,
			wantNote: "gives a column the type public.positive, whose check calls the function public.is_positive",
		},
		{
			name:     "a new domain whose check calls a function, for a new column",
			change:   map[string]string{migration: "CREATE DOMAIN pos2 AS int CHECK (holds_guard() IS NULL);\nALTER TABLE holds ADD COLUMN p pos2;\n"},
			want:     every,
			wantNote: "gives a column the type public.pos2, whose check a file of the change sets",
		},
		{
			// The rows of a partitioned table land in its partitions.
			name: "the partitions of a fixture's table that a trigger's function reaches",
			edit: func(m *testimpact.Map, tests map[string][]string) {
				m.Catalog.Tables = append(m.Catalog.Tables, "public.hold_parts", "public.hold_parts_1")
				m.Catalog.Depends = append(m.Catalog.Depends, [2]string{"table public.hold_parts_1", "table public.hold_parts"}, [2]string{"table public.hold_parts", "function public.holds_guard"})
				addTest(m, tests, testimpact.Test{Package: "e2e/db", Name: "TestLeaf", Passed: true, Millis: 1000, DB: &testimpact.DBUse{Seeded: true, Scanned: []string{"public.hold_parts_1"}}})
			},
			fixtures: map[string]string{"db/fixtures/host/1.sql": "INSERT INTO hold_parts VALUES (1);\n"},
			change:   map[string]string{migration: "ALTER TABLE audit ADD COLUMN mark int;\n"},
			// TestHolds by the function of its trigger, which names audit.
			want:         with(migrationAlways, "TestAudit", "TestHolds", "TestLeaf"),
			wantStandIns: []string{cheapStandIn},
		},
		{
			// An identity sequence depends on its table, not the other way.
			name: "the identity sequence of a fixture's table",
			edit: func(m *testimpact.Map, tests map[string][]string) {
				m.Catalog.Sequences = append(m.Catalog.Sequences, "public.holds_id_seq")
				m.Catalog.Depends = append(m.Catalog.Depends, [2]string{"sequence public.holds_id_seq", "table public.holds"})
				addTest(m, tests, testimpact.Test{Package: "e2e/db", Name: "TestHoldSeq", Passed: true, Millis: 1000, DB: &testimpact.DBUse{Seeded: true, Sequences: []string{"public.holds_id_seq"}}})
			},
			change:       map[string]string{migration: "ALTER TABLE audit ADD COLUMN mark int;\n"},
			want:         with(migrationAlways, "TestAudit", "TestHolds", "TestHoldSeq"),
			wantStandIns: []string{cheapStandIn},
		},
		{
			name:       "fixtures that are not understood",
			fixtures:   map[string]string{"db/fixtures/team/1.sql": "DO $$ BEGIN PERFORM 1; END $$;\n"},
			change:     map[string]string{migration: "CREATE TABLE marks (id int PRIMARY KEY);\n"},
			want:       every,
			wantReason: "TestTasks: seeds its database, and what the fixtures write is not known",
		},
		{
			name:       "a new foreign key of a table that was there to a table whose rows a fixture removes",
			fixtures:   map[string]string{"db/fixtures/team/1.sql": "DELETE FROM lonely;\n"},
			change:     map[string]string{migration: "ALTER TABLE audit ADD CONSTRAINT audit_lonely FOREIGN KEY (id) REFERENCES lonely (id);\n"},
			want:       every,
			wantReason: "TestTasks: seeds its database, and Seed updates or removes rows of the table public.lonely",
		},
		{
			name:   "a fixture's new rows",
			change: map[string]string{"db/fixtures/team/2.sql": "INSERT INTO task_notes VALUES (2, 1);\n"},
			want:   with(fixtureAlways, "TestNotes", "TestTasks"),
		},
	})
}

// A statement of a fixture that reads a relation other than its table
// writes rows that relation decides: no stand-in answers for Seed then.
func TestAFixtureThatReadsAnotherRelationKeepsEveryTestThatSeeds(t *testing.T) {
	t.Parallel()
	const migration = "db/migrations/team/2.sql"
	every := with(migrationAlways, everySeeded...)
	var cases []standInCase
	for _, read := range []string{
		"INSERT INTO holds SELECT 1, id FROM lonely;\n",
		"UPDATE holds SET state = l.state FROM lonely l;\n",
		"DELETE FROM holds USING lonely WHERE true;\n",
		"INSERT INTO holds VALUES (1, (SELECT max(id) FROM lonely));\n",
		"INSERT INTO holds SELECT * FROM (VALUES (1, 'open')) v, lonely;\n",
		"INSERT INTO holds SELECT * FROM (VALUES (1, 'open')) AS v (a, b) JOIN lonely ON true;\n",
		"INSERT INTO holds TABLE lonely;\n",
	} {
		cases = append(cases, standInCase{
			name:     read,
			fixtures: map[string]string{"db/fixtures/host/1.sql": read},
			change:   map[string]string{migration: renameHolds},
			want:     every,
			wantNote: "Seed is not answered by a stand-in: db/fixtures/host/1.sql reads lonely in a statement that writes holds",
		})
	}
	cases = append(cases, standInCase{
		name:         "a list of values is no relation",
		fixtures:     map[string]string{"db/fixtures/host/1.sql": "INSERT INTO holds SELECT * FROM (VALUES (1, 'open')) AS v (a, b);\n"},
		change:       map[string]string{migration: renameHolds},
		want:         with(migrationAlways, "TestHolds", "TestAudit"),
		wantStandIns: []string{cheapStandIn},
	})
	runStandInCases(t, cases)
}

// The stand-in must come to Seed as it was recorded to: a test whose
// package a change lies in, that a rule other than the database's picks
// (a later file of the change, a landing since the map), or that skipped
// itself is none, and the next cheapest stands in. With none, every test
// that seeds runs.
func TestTheStandInIsTheCheapestTestNoOtherRulePicks(t *testing.T) {
	t.Parallel()
	const migration = "db/migrations/team/2.sql"
	const helpers = "e2e/helpers/helpers.go"
	newKit := [2]string{"package helpers\n\nfunc New() int { return 1 }\n", "package helpers\n\nfunc New() int { return 2 }\n"}
	cheapRunsNew := func(m *testimpact.Map, tests map[string][]string) {
		seedingTests(m, tests)
		addFunc(m, "e2e/helpers/helpers.go#New", "TestCheap")
	}
	narrow := with(migrationAlways, "TestHolds", "TestAudit")
	runStandInCases(t, []standInCase{
		{
			name:         "the cheapest stands in",
			edit:         func(m *testimpact.Map, tests map[string][]string) { seedingTests(m, tests) },
			change:       map[string]string{migration: renameHolds},
			want:         narrow,
			wantStandIns: []string{cheapStandIn},
		},
		{
			// TestNoDatabase opened the file; TestCheap's package changed.
			name: "a changed file in the cheapest's package",
			edit: func(m *testimpact.Map, tests map[string][]string) {
				seedingTests(m, tests)
				for i := range m.Tests {
					if m.Tests[i].Name == "TestNoDatabase" {
						m.Tests[i].Read = []string{"e2e/db/data.json"}
					}
				}
			},
			change:       map[string]string{migration: renameHolds},
			edits:        map[string][2]string{"e2e/db/data.json": {"{}", "{\"a\": 1}"}},
			want:         with(narrow, "TestNoDatabase", seedStandIn),
			wantStandIns: []string{seedStandIn},
			wantReason:   seedStandIn + ": the cheapest test that seeds its database by the fixtures' rows: Seed writes the same rows into every such test of the module (libs/pkg/dbtest seed.go), so it fails in this one as it would in every other, and Seed uses the table public.holds",
		},
		{
			// The helpers sorts after the migration: the stand-in is chosen
			// once it has picked.
			name:         "a later file of the change whose function the cheapest executed",
			edit:         cheapRunsNew,
			change:       map[string]string{migration: renameHolds},
			edits:        map[string][2]string{helpers: newKit},
			want:         with(narrow, seedStandIn),
			wantStandIns: []string{seedStandIn},
			wantReason:   seedStandIn + ": the cheapest test that seeds its database by the fixtures' rows",
		},
		{
			name:         "a landing since the map that changed a function the cheapest executed",
			edit:         cheapRunsNew,
			change:       map[string]string{migration: renameHolds},
			since:        map[string][2]string{helpers: newKit},
			want:         with(narrow, seedStandIn),
			wantStandIns: []string{seedStandIn},
		},
		{
			// The members of the type are followed to the tests with old
			// records alone, and the stand-in, which is none, still runs.
			name:         "such a landing, and a type that goes with its method",
			edit:         cheapRunsNew,
			change:       map[string]string{migration: renameHolds},
			edits:        map[string][2]string{"libs/x/x.go": {"package x\n\ntype T struct{}\n\nfunc (T) Size() int { return 1 }\n", "package x\n"}},
			since:        map[string][2]string{helpers: newKit},
			want:         with(narrow, seedStandIn),
			wantStandIns: []string{seedStandIn},
		},
		{
			// The embedded migrations' reader runs by a rule of migrations,
			// but its own code read them, before its Seed as well.
			name: "the cheapest read the embedded migrations itself",
			edit: func(m *testimpact.Map, tests map[string][]string) {
				seedingTests(m, tests)
				executes(m, "TestCheap", "db/embed.go#files.Open")
			},
			change:       map[string]string{migration: renameHolds},
			want:         with(narrow, seedStandIn),
			wantStandIns: []string{seedStandIn},
		},
		{
			name: "the cheapest listed the directory above the migration",
			edit: func(m *testimpact.Map, tests map[string][]string) {
				seedingTests(m, tests)
				for i := range m.Tests {
					if m.Tests[i].Name == "TestCheap" {
						m.Tests[i].Read = []string{"db/migrations/"}
					}
				}
			},
			change:       map[string]string{migration: renameHolds},
			want:         with(narrow, seedStandIn),
			wantStandIns: []string{seedStandIn},
		},
		{
			// Select runs a test that skipped itself (its preamble), a rule
			// that is not the database's: that alone makes it no stand-in.
			name: "the cheapest skipped itself when it was recorded, which Select runs",
			edit: func(m *testimpact.Map, tests map[string][]string) {
				seedingTests(m, tests)
				for i := range m.Tests {
					if m.Tests[i].Name == "TestCheap" {
						m.Tests[i].Skipped = true
					}
				}
			},
			change:       map[string]string{migration: renameHolds},
			want:         with(narrow, seedStandIn),
			wantStandIns: []string{seedStandIn},
		},
		{
			// Every test of e2e/db stands in a changed package: none stands
			// in, and every test that seeds runs for Seed by today's reason,
			// those that used what Seed's writes reach too.
			name: "no stand-in where every test that seeds by the rows stands in a changed package",
			edit: func(m *testimpact.Map, _ map[string][]string) {
				for i := range m.Tests {
					if m.Tests[i].Name == "TestNoDatabase" {
						m.Tests[i].Read = []string{"e2e/db/data.json"}
					}
				}
			},
			change:     map[string]string{migration: renameHolds},
			edits:      map[string][2]string{"e2e/db/data.json": {"{}", "{\"a\": 1}"}},
			want:       with(migrationAlways, append(everySeeded, "TestNoDatabase")...),
			wantReason: "TestAudit: seeds its database, and Seed uses the table public.holds (db/fixtures/host/1.sql writes it), which db/migrations/team/2.sql changes (ALTER TABLE)",
			wantNote:   "db/migrations/team/2.sql: Seed is not answered by a stand-in: no test that seeds its database by the fixtures' rows alone passed",
		},
		{
			name:   "no test that seeds by the rows is left to stand in",
			edit:   func(m *testimpact.Map, _ map[string][]string) { addFunc(m, "e2e/helpers/helpers.go#New", "TestCheap") },
			ways:   map[string]string{"TestTasks": "fixtures", "TestNotes": "fixtures", "TestView": "fixtures", "TestActors": "fixtures", "TestSequence": "fixtures", "TestLonely": "fixtures", "TestSetup": "fixtures", "TestSetupToo": "fixtures", "TestWalker": "fixtures", "TestHolds": "fixtures", "TestAudit": "fixtures"},
			change: map[string]string{migration: renameHolds},
			edits:  map[string][2]string{helpers: newKit},
			want:   with(migrationAlways, everySeeded...),
		},
	})
}

// A migration that landed after the map is read by the same rule: a test
// that seeds by the rows and used nothing Seed's writes reach is not stale
// for it; one that seeds otherwise is.
func TestAMigrationSinceTheMapIsAnsweredByAStandInToo(t *testing.T) {
	t.Parallel()
	const since, migration = "db/migrations/team/2.sql", "db/migrations/team/3.sql"
	embedded := maps.Clone(standInFixtures)
	embedded["e2e/db/rows_test.go"] = "package db\n\nimport _ \"embed\"\n\n//go:embed rows.txt\nvar rows string\n\nfunc TestNoDatabase(t *testing.T) { _ = rows }\n"
	runStandInCases(t, []standInCase{
		{
			name:  "every test seeds by the rows",
			since: map[string][2]string{since: {"", renameHolds}},
			// A new table touches nothing a test used: the change picks the
			// tests whose records are older than the migration since.
			change:       map[string]string{migration: "CREATE TABLE marks (id int PRIMARY KEY);\n"},
			want:         with(migrationAlways, "TestHolds", "TestAudit"),
			wantStandIns: []string{cheapStandIn},
		},
		{
			name:         "a test that seeds by the fixtures",
			since:        map[string][2]string{since: {"", renameHolds}},
			change:       map[string]string{migration: "CREATE TABLE marks (id int PRIMARY KEY);\n"},
			ways:         map[string]string{"TestTasks": "fixtures"},
			want:         with(migrationAlways, "TestHolds", "TestAudit", "TestTasks"),
			wantStandIns: []string{cheapStandIn},
			wantReason:   "TestTasks: its record is older than the code it runs (seeds its database, and Seed uses the table public.holds",
		},
		{
			// The stale pass's stand-in comes into the plan by its rule of
			// the database alone: it stands in for the change's migration too.
			name:         "a migration since the map and one of the change",
			since:        map[string][2]string{since: {"", renameHolds}},
			change:       map[string]string{migration: "ALTER TABLE audit ADD COLUMN mark int;\n"},
			want:         with(migrationAlways, "TestHolds", "TestAudit"),
			wantStandIns: []string{cheapStandIn},
			wantNote:     "db/migrations/team/2.sql was added since the map's commit: a test that seeds its database by the fixtures' rows and used none of function public.holds_guard, table public.audit, table public.holds, type public.hold_state is not stale for it: Seed writes the same rows into every such test, and the landing's own gate ran Seed after it (seedDropped).",
		},
		{
			// The trigger's file sorts before the one that made its table:
			// its function is read once both are declared, and what it
			// writes is what Seed's writes of the table reach.
			name: "a trigger of the change on a table a later file made since the map, which a fixture writes",
			since: map[string][2]string{
				"db/migrations/team/3.sql": {"", "CREATE TABLE marks (id int PRIMARY KEY);\n"},
				"db/fixtures/team/3.sql":   {"", "INSERT INTO marks VALUES (1);\n"},
			},
			edit: func(m *testimpact.Map, _ map[string][]string) {
				m.Catalog.Functions["public.lonely_fill"] = []string{"BEGIN INSERT INTO lonely VALUES (1); RETURN NEW; END"}
			},
			change:       map[string]string{since: "CREATE TRIGGER marks_log AFTER INSERT ON marks FOR EACH ROW EXECUTE FUNCTION lonely_fill();\n"},
			want:         with(migrationAlways, "TestLonely", "TestReadsFixtures"),
			wantStandIns: []string{cheapStandIn},
		},
		{
			// The change edits a package e2e/db's binary links, which no
			// record reaches: that brings none of the stale tests into the
			// plan, so none the stale pass's stand-in answered for is left
			// out of it, and the plan says nothing of them.
			name:  "a landing since the map and a change in a package the older records' binaries link",
			since: map[string][2]string{since: {"", renameHolds}},
			edit: func(m *testimpact.Map, tests map[string][]string) {
				seedingTests(m, tests)
				m.Packages["e2e/db"] = testimpact.Package{Imports: []string{"libs/x"}}
				for i := range m.Tests {
					if m.Tests[i].Name == "TestNoDatabase" {
						m.Tests[i].Read = []string{"e2e/data/case.json"}
					}
				}
			},
			ways: map[string]string{"TestCheap": "fixtures"},
			edits: map[string][2]string{
				"libs/x/x.go":        {"package x\n\nfunc X() int { return 1 }\n", "package x\n\nfunc X() int { return 2 }\n"},
				"e2e/data/case.json": {"{}", "{\"a\": 1}"},
			},
			want:   []string{"TestNoDatabase"},
			noNote: "since the map's commit",
		},
		{
			// The changed test file runs every test of e2e/db: the plan
			// leaves out none the stale pass's stand-in answered for, and
			// says nothing of it.
			name:  "a landing since the map whose answered tests the change runs anyway",
			since: map[string][2]string{since: {"", renameHolds}},
			edit: func(m *testimpact.Map, tests map[string][]string) {
				seedingTests(m, tests)
				m.Packages["e2e/db"] = testimpact.Package{Imports: []string{"libs/x"}}
			},
			ways:  map[string]string{"TestCheap": "fixtures"},
			edits: map[string][2]string{"e2e/db/db_test.go": {"package db\n\nconst a = 1\n", "package db\n\nconst a = 2\n"}},
			want: []string{
				"TestActors", "TestAudit", "TestCheap", "TestEmbedded", "TestHolds", "TestListsMigrations", "TestLonely", "TestMigrates", "TestNoDatabase", "TestNotes",
				"TestReadsFixtures", "TestReadsMigrations", "TestRoles", "TestSequence", "TestSetup", "TestSetupToo", "TestTasks", "TestUnsure", "TestView", "TestWalker",
			},
			noNote: "since the map's commit",
		},
		{
			// The older records of the package whose test file embeds the file
			// alone come into the plan, and with them the tests of that package
			// that the stale pass's stand-in answered for.
			name:     "a landing since the map and a data file that a test file of a package embeds",
			since:    map[string][2]string{since: {"", renameHolds}},
			fixtures: embedded,
			edit: func(m *testimpact.Map, tests map[string][]string) {
				seedingTests(m, tests)
				m.Packages["e2e/db"] = testimpact.Package{Patterns: []string{"rows.txt"}}
			},
			edits: map[string][2]string{"e2e/db/rows.txt": {"one\n", "two\n"}},
			want:  with(migrationAlways, "TestHolds", "TestAudit", "TestNoDatabase"),
		},
		{
			// No rule brings the stale pass's picks into the plan: the
			// tests it dropped are none the plan would have run.
			name:  "a change that brings nothing of the stale pass into the plan",
			since: map[string][2]string{since: {"", renameHolds}},
			edit: func(m *testimpact.Map, _ map[string][]string) {
				for i := range m.Tests {
					if m.Tests[i].Name == "TestNoDatabase" {
						m.Tests[i].Read = []string{"e2e/data/case.json"}
					}
				}
			},
			edits: map[string][2]string{"e2e/data/case.json": {"{}", "{\"a\": 1}"}},
			want:  []string{"TestNoDatabase"},
		},
	})
}

// At the level stale=came a migration picks no test for its older record, and
// what landed still counts for Seed: no test that a landing reaches by code
// stands in for it, and the plan names a stand-in of the landings that it picks.
func TestWhatLandedCountsForSeedWhereAnOlderRecordIsTrusted(t *testing.T) {
	t.Parallel()
	const since, migration = "db/migrations/team/2.sql", "db/migrations/team/3.sql"
	at := testimpact.Levels{}.With(testimpact.RuleStale, "came")
	for _, c := range []standInCase{
		{
			name: "a stand-in of the landings among the picks", levels: at,
			since:        map[string][2]string{since: {"", renameHolds}},
			change:       map[string]string{migration: "CREATE TABLE marks (id int PRIMARY KEY);\n"},
			wantStandIns: []string{cheapStandIn},
		},
		{
			name: "a landing that changed a function the cheapest executed", levels: at,
			since: map[string][2]string{"libs/x/x.go": {"package x\n\nfunc X() int { return 1 }\n", "package x\n\nfunc X() int { return 2 }\n"}},
			edit: func(m *testimpact.Map, tests map[string][]string) {
				seedingTests(m, tests)
				addFunc(m, "libs/x/x.go#X", "TestCheap")
			},
			change:       map[string]string{migration: renameHolds},
			wantStandIns: []string{seedStandIn},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			plan := selectStandIn(t, withArguments(exampleConfig(t), map[string]string{"enable_row_policy": policyDigest()}), c, false)
			if !slices.Equal(plan.SeedStandIns, c.wantStandIns) {
				t.Errorf("SeedStandIns = %q, want %q", plan.SeedStandIns, c.wantStandIns)
			}
		})
	}
}

// A keyed file whose changed key landed code names brings the stale tests
// into the plan, as a migration does, and so does one of which a key went, for
// the tests that read it: those the stale pass's stand-in answered for are the
// plan's too.
func TestAKeyThatOlderRecordsMayAskForKeepsWhatAStandInAnsweredFor(t *testing.T) {
	t.Parallel()
	const data = "libs/text/data/app.json"
	files := maps.Clone(standInFixtures)
	files["libs/text/text.go"], files["libs/text/text_test.go"] = keyedTree(appGo)["libs/text/text.go"], keyedTree(appGo)["libs/text/text_test.go"]
	for name, c := range map[string]struct {
		edit [2]string
		// more is a Go file that landed with the migration, and readers are the
		// tests that read the file, nil for all.
		more    string
		readers []string
	}{
		"landed code names it": {[2]string{earlyAlone, lateAlone}, "package more\n\nfunc Text() string { return \"app.late\" }\n", []string{"TestNoDatabase"}},
		"it went":              {[2]string{keyedTree(appGo)[data], earlyAlone}, "package more\n", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in := standInCase{
				fixtures: files, edits: map[string][2]string{data: c.edit},
				since: map[string][2]string{"db/migrations/team/2.sql": {"", renameHolds}, "libs/more/more.go": {"", c.more}},
				edit: func(m *testimpact.Map, tests map[string][]string) {
					readers := c.readers
					if readers == nil {
						readers = tests["e2e/db"]
					}
					addFunc(m, "libs/text/text.go#Load", readers...)
					addFunc(m, "libs/text/text.go#Keys")
					m.Packages["libs/text"] = testimpact.Package{Embeds: []string{data}, Patterns: []string{"data"}}
				},
			}
			cfg := withArguments(exampleConfig(t), map[string]string{"enable_row_policy": policyDigest()})
			cfg.KeyedEmbeds = keyedConfig(t).KeyedEmbeds
			plan, today := selectStandIn(t, cfg, in, false), selectStandIn(t, cfg, in, true)
			if want := []string{cheapStandIn}; !slices.Equal(plan.SeedStandIns, want) {
				t.Errorf("SeedStandIns = %q, want %q", plan.SeedStandIns, want)
			}
			picks := names(plan)
			var dropped []string
			for _, name := range names(today) {
				if !slices.Contains(picks, name) {
					dropped = append(dropped, "e2e/db "+name)
				}
			}
			if len(dropped) == 0 || !slices.Equal(plan.SeedDropped, dropped) {
				t.Errorf("SeedDropped = %q, want %q, what the older records pick and this plan does not", plan.SeedDropped, dropped)
			}
		})
	}
}

// A plan of every test keeps what Seed's stand-ins answered for, for the
// recording of every test to be held against.
func TestAPlanOfEveryTestKeepsSeedsStandIns(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	c := standInCase{change: map[string]string{"db/migrations/team/2.sql": renameHolds}}
	plan := selectStandIn(t, withArguments(cfg, map[string]string{"enable_row_policy": policyDigest()}), c, false)
	plan.Stead()
	if plan.Instead == nil {
		t.Fatal("Stead kept no plan it took the place of")
	}
	if got, want := plan.Instead.SeedStandIns, []string{cheapStandIn}; !slices.Equal(got, want) {
		t.Errorf("Instead.SeedStandIns = %q, want %q", got, want)
	}
	want := []string{"e2e/db TestActors", "e2e/db TestLonely", "e2e/db TestNotes", "e2e/db TestSequence", "e2e/db TestSetupToo", "e2e/db TestTasks", "e2e/db TestView"}
	if got := plan.Instead.SeedDropped; !slices.Equal(got, want) {
		t.Errorf("Instead.SeedDropped = %q, want %q", got, want)
	}
	if len(plan.SeedStandIns)+len(plan.SeedDropped) > 0 {
		t.Errorf("a plan of every test names stand-ins %q and dropped %q, want none: every test runs", plan.SeedStandIns, plan.SeedDropped)
	}
}

// A map whose tests stand on the shared database answers for Seed by one
// test of each way, as before, whatever its tests say of the rows.
func TestTheSharedDatabasesSeedAnswerDoesNotChangeWithTheRows(t *testing.T) {
	t.Parallel()
	pick := func(flag bool) []string {
		m, tests := dbFixture()
		for _, key := range []string{"db/embed.go#files.Open", "db/embed.go#Roles"} {
			at := slices.Index(m.Funcs, key)
			m.Funcs[at] += ".gone"
		}
		if flag {
			seedWays(m, nil)
		}
		plan := selectPlan(t, testimpact.Input{
			Map: m, Tests: tests, Changes: []testimpact.Change{{Path: "db/migrations/team/2.sql", Status: 'A'}},
			Source: listed{source{updated: map[string]string{"db/migrations/team/2.sql": renameHolds, "db/fixtures/host/1.sql": standInFixtures["db/fixtures/host/1.sql"]}}},
			Config: withArguments(fixtureConfig(t), map[string]string{"enable_row_policy": policyDigest()}),
		})
		if len(plan.SeedStandIns)+len(plan.SeedDropped) > 0 {
			t.Errorf("a map of the shared database names stand-ins %q and dropped %q, want none", plan.SeedStandIns, plan.SeedDropped)
		}
		return names(plan)
	}
	if got, want := pick(true), pick(false); !slices.Equal(got, want) {
		t.Errorf("with the rows' way the shared map picks %q, without it %q, want the same", got, want)
	}
}
