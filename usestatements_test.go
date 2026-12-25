// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// readUse is the use the kit wrote for a test, as the recorder folds it.
func readUse(t *testing.T, lines string) *testimpact.DBUse {
	t.Helper()
	read, err := testimpact.ReadUseLines([]byte(lines))
	if err != nil {
		t.Fatalf("read the lines %s: %v", lines, err)
	}
	return testimpact.FoldUse(read)
}

// sentMap is the map of the tests of e2e/sent, each with the use given and
// what the tree's code names (NameUse), over dbFixture's catalog with a
// table whose quoted name keeps its case.
func sentMap(t *testing.T, uses map[string]*testimpact.DBUse, tree textSource) *testimpact.Map {
	t.Helper()
	var recorded []testimpact.Recorded
	for _, name := range slices.Sorted(maps.Keys(uses)) {
		millis := int64(1000)
		if name == "TestCheap" {
			millis = 5
		}
		recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/sent", Name: name, Passed: true, Millis: millis, DB: uses[name]}})
	}
	fixture, _ := dbFixture()
	catalog := *fixture.Catalog
	catalog.Tables = append(slices.Clone(catalog.Tables), "public.LedgerLines")
	m := testimpact.Build("c0", "e2e", nil, recorded, nil)
	m.Catalog = &catalog
	testimpact.NameUse(fixtureConfig(t), m, tree)
	return m
}

// unzipped is the JSON a map is written as.
func unzipped(t *testing.T, m *testimpact.Map) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := m.Write(&buf); err != nil {
		t.Fatalf("write the map: %v", err)
	}
	r, err := gzip.NewReader(&buf)
	if err != nil {
		t.Fatalf("unzip the map: %v", err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("unzip the map: %v", err)
	}
	return data
}

// A line without statements, which every kit wrote before there were any,
// folds into the same use as it did then, and so does one whose list is
// empty or null.
func TestAUseLineWithoutStatementsReadsAsBefore(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, line, want string
	}{
		{
			"the example of the protocol",
			`{"database":"test_42","seeded":true,"seededFromRows":true,"tables":{"public.orders":{"scans":3,"inserted":1},"public.customers":{"scans":1}},"sequences":{"public.orders_id_seq":{"scans":1}}}`,
			`{"seeded":true,"seededFromRows":true,"scanned":["public.customers","public.orders"],"inserted":["public.orders"],"sequences":["public.orders_id_seq"]}`,
		},
		{
			"the shared database",
			`{"database":"shared_db","shared":true}`,
			`{"unsure":"it works on the shared database shared_db, whose counts are no test's own","seeded":true,"seededByFixtures":true}`,
		},
		{
			"a database whose counts are not known",
			`{"database":"test_7","seeded":true,"unsure":"1 other sessions were connected when the test ended","tables":{"public.orders":{"updated":2}}}`,
			`{"unsure":"1 other sessions were connected when the test ended","seeded":true,"seededByFixtures":true,"changed":["public.orders"]}`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for _, line := range []string{c.line, `{"statements":[],` + c.line[1:], `{"statements":null,` + c.line[1:]} {
				got, err := json.Marshal(readUse(t, line))
				if err != nil {
					t.Fatalf("marshal the use: %v", err)
				}
				if string(got) != c.want {
					t.Errorf("the use of %s = %s, want %s", line, got, c.want)
				}
			}
		})
	}
}

// What a statement the test sent names is added to what its code names,
// read against the catalog as a function's body is.
func TestTheStatementsATestSentAddWhatTheyName(t *testing.T) {
	t.Parallel()
	shared := func(statements ...string) *testimpact.DBUse {
		return testimpact.FoldUse([]testimpact.UseLine{{Database: "shared_db", Shared: true, Statements: statements}})
	}
	tree := textSource{
		"e2e/sent/sent_test.go": "package sent\n\nfunc TestBoth(t *testing.T) { exec(t, \"DELETE FROM actors\") }\n\n" +
			"func TestCodeAlone(t *testing.T) { exec(t, \"DELETE FROM actors\") }\n\n" +
			"func TestCatalog(t *testing.T) { exec(t, \"SELECT relname FROM pg_class\") }\n",
	}
	m := sentMap(t, map[string]*testimpact.DBUse{
		"TestSent":      shared(`SELECT t.id FROM tasks AS t JOIN "task_notes" n ON n.task = t.id WHERE t.id = $1`),
		"TestBoth":      shared("SELECT * FROM public.holds WHERE state = $1::hold_state"),
		"TestCodeAlone": shared(),
		"TestQuoted":    shared(`SELECT * FROM "LedgerLines"`, "SELECT * FROM ledgerlines"),
		"TestSequence":  shared("SELECT last_value FROM task_numbers"),
		"TestTruncates": shared("SELECT * FROM tasks; TRUNCATE ONLY lonely, audit CASCADE"),
		"TestCalls":     shared("SELECT holds_guard()"),
		"TestWalker":    shared("SELECT watched_guard()"),
		"TestCatalog":   shared("SELECT relname FROM pg_catalog.pg_class WHERE relkind = $1"),
		"TestDo":        shared("DO $$BEGIN DELETE FROM tasks; END$$"),
		"TestMakes":     shared("CREATE OR REPLACE FUNCTION count_tasks() RETURNS bigint AS $$ SELECT count(*) FROM tasks $$ LANGUAGE sql"),
		"TestString":    shared("SELECT nextval('task_numbers')"),
		"TestOwn":       testimpact.FoldUse([]testimpact.UseLine{{Database: "test_1", Tables: map[string]testimpact.UseCounts{"public.tasks": {Scans: 1}}, Statements: []string{"SELECT a.id FROM actors a"}}}),
	}, tree)
	want := map[string]struct {
		named, truncates []string
		catalog          string
	}{
		// Joined, aliased, quoted: the names of the statement.
		"TestSent": {named: []string{"table public.task_notes", "table public.tasks"}},
		// Those of the code and those of the statement together.
		"TestBoth":      {named: []string{"table public.actors", "table public.holds", "type public.hold_state"}},
		"TestCodeAlone": {named: []string{"table public.actors"}},
		// A quoted name as written; unquoted, the name is folded and is
		// another.
		"TestQuoted":   {named: []string{"table public.LedgerLines"}},
		"TestSequence": {named: []string{"sequence public.task_numbers"}},
		// Each statement of the text; TRUNCATE truncates what it names.
		"TestTruncates": {named: []string{"table public.audit", "table public.lonely", "table public.tasks"}, truncates: []string{"table public.audit", "table public.lonely"}},
		"TestCalls":     {named: []string{"function public.holds_guard"}},
		"TestWalker":    {named: []string{"function public.watched_guard"}, catalog: "a statement it sent calls the function public.watched_guard, which builds its statements (EXECUTE)"},
		// Both its code and a statement it sent read the catalogs: what it
		// sent comes first, for the text of the code is read again each time.
		"TestCatalog": {catalog: "a statement it sent reads the catalog (pg_class)"},
		// Code that a string held is masked with it.
		"TestDo":    {catalog: "a statement it sent runs code that its text masks (DO)"},
		"TestMakes": {catalog: "a statement it sent runs code that its text masks (CREATE FUNCTION)"},
		// A name handed over as a string is masked with the string.
		"TestString": {},
		// A database of its own: the statement's names beside its counts.
		"TestOwn": {named: []string{"table public.actors"}},
	}
	for _, test := range m.Tests {
		w := want[test.Name]
		if !slices.Equal(test.DB.Named, w.named) || !slices.Equal(test.DB.Truncates, w.truncates) || test.DB.Catalog != w.catalog {
			t.Errorf("%s names %q, truncates %q and reads the catalog: %q; want %q, %q and %q", test.Name, test.DB.Named, test.DB.Truncates, test.DB.Catalog, w.named, w.truncates, w.catalog)
		}
	}
	// The names hold for good: read again, the statements add nothing new
	// and take nothing away.
	before := unzipped(t, m)
	testimpact.NameUse(fixtureConfig(t), m, tree)
	if after := unzipped(t, m); !bytes.Equal(after, before) {
		t.Errorf("read a second time the map is\n%s\nwant\n%s", after, before)
	}
}

// No value the kit left in a statement reaches the map: the reader masks
// what the kit did not, and a map holds names, never a text.
func TestNoValueOfAStatementReachesTheMap(t *testing.T) {
	t.Parallel()
	values := []string{"person@example.org", "987654321", "reviewer-x", "a secret line", "payload-value", "10101100111", "c0ffee42", "session-abc", "123.456"}
	use := readUse(t, `{"database":"shared_db","shared":true,"statements":[`+
		`"SELECT id FROM actors WHERE email = 'person@example.org' AND pin = 987654321 -- asked by reviewer-x",`+
		`"UPDATE holds SET note = E'a secret line\\'s end' WHERE id = $1",`+
		`"INSERT INTO audit VALUES ($tag$payload-value$tag$, B'10101100111', X'c0ffee42', 123.456)",`+
		`"/* trace: session-abc */ SELECT * FROM tasks"]}`)
	m := sentMap(t, map[string]*testimpact.DBUse{"TestValues": use}, textSource{})
	if got, want := testNamed(t, m, "TestValues").DB.Named, []string{"table public.actors", "table public.audit", "table public.holds", "table public.tasks"}; !slices.Equal(got, want) {
		t.Errorf("the statements name %q, want %q", got, want)
	}
	data := unzipped(t, m)
	for _, value := range append(values, "where email", "WHERE email", "select", "SELECT") {
		if bytes.Contains(data, []byte(value)) {
			t.Errorf("the map holds %q:\n%s", value, data)
		}
	}
}

// sized is a text that the reader keeps as it is, of the size given, which
// no other text of another n is.
func sized(n, size int) string {
	text := fmt.Sprintf("select c%06d", n)
	if (size-len(text))%2 == 1 {
		text += " xx"
	}
	return text + strings.Repeat(" x", (size-len(text))/2)
}

// texts are count different texts of the size given, from the n given on.
func texts(from, count, size int) []string {
	out := make([]string, count)
	for i := range out {
		out[i] = sized(from+i, size)
	}
	return out
}

// Statements over a limit make the test's use not known: none is cut, and
// none stands for what the test sent. On the shared database that says more
// than the database does: the test is not judged by its names.
func TestStatementsOverALimitMakeTheUseNotKnown(t *testing.T) {
	t.Parallel()
	const sharedReason = "it works on the shared database shared_db, whose counts are no test's own"
	line := func(statements []string) testimpact.UseLine {
		return testimpact.UseLine{Database: "shared_db", Shared: true, Statements: statements}
	}
	for _, c := range []struct {
		name  string
		lines []testimpact.UseLine
		want  string
	}{
		{"one text at its limit", []testimpact.UseLine{line(texts(0, 1, 32768))}, sharedReason},
		{"one text over it", []testimpact.UseLine{line(texts(0, 1, 32769))}, "a statement the kit wrote for the database shared_db holds 32769 bytes, more than the 32768 one may"},
		{"a line of as many texts as it may hold", []testimpact.UseLine{line(texts(0, 1000, 20))}, sharedReason},
		{"a line of one more", []testimpact.UseLine{line(texts(0, 1001, 20))}, "the kit wrote 1001 statements for the database shared_db, more than the 1000 a line may hold"},
		{"a line of as many bytes as it may hold", []testimpact.UseLine{line(texts(0, 32, 32768))}, sharedReason},
		{"a line of more", []testimpact.UseLine{line(texts(0, 33, 32768))}, "the statements the kit wrote for the database shared_db hold 1081344 bytes, more than the 1048576 a line may"},
		{"a test of as many texts as it may hold", []testimpact.UseLine{line(texts(0, 1000, 20)), line(texts(1000, 1000, 20))}, sharedReason},
		{"a test of one more", []testimpact.UseLine{line(texts(0, 1000, 20)), line(texts(1000, 1000, 20)), line(texts(2000, 1, 20))}, "the test sent 2001 different statements, more than the 2000 a test may hold"},
		{"the same texts on three lines, counted once", []testimpact.UseLine{line(texts(0, 1000, 20)), line(texts(0, 1000, 20)), line(texts(0, 1000, 20))}, sharedReason},
		{"a test of as many bytes as it may hold", []testimpact.UseLine{line(texts(0, 32, 32768)), line(texts(32, 32, 32768))}, sharedReason},
		{"a test of more", []testimpact.UseLine{line(texts(0, 32, 32768)), line(texts(32, 32, 32768)), line(texts(64, 1, 20))}, "the test's different statements hold 2097172 bytes, more than the 2097152 a test may"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := testimpact.FoldUse(c.lines).Unsure; got != c.want {
				t.Errorf("the use is not known because %q, want %q", got, c.want)
			}
		})
	}
}

// A statement that does not read to its end makes the test's use not
// known, beside a database of its own as on the shared one; a text of no
// token names nothing and is no fault.
func TestAStatementThatDoesNotReadToItsEndMakesTheUseNotKnown(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"SELECT 'abc", `SELECT "abc`, "SELECT 1 /* a note", "SELECT $$abc"} {
		for _, shared := range []bool{false, true} {
			use := testimpact.FoldUse([]testimpact.UseLine{{Database: "test_db", Shared: shared, Statements: []string{"SELECT 1", text}}})
			if got, want := use.Unsure, "a statement the kit wrote for the database test_db does not read to its end"; got != want {
				t.Errorf("with %q (shared: %v) the use is not known because %q, want %q", text, shared, got, want)
			}
		}
	}
	if use := testimpact.FoldUse([]testimpact.UseLine{{Database: "test_db", Statements: []string{"", "-- nothing to run"}}}); use.Unsure != "" {
		t.Errorf("texts of no token make the use not known: %q", use.Unsure)
	}
	if _, err := testimpact.ReadUseLines([]byte(`{"database":"test_db","statements":[42]}` + "\n")); err == nil {
		t.Errorf("a statement that is no text was read, want the line refused")
	}
}

// The same statements make the same map, whatever the order of the lines
// and of their texts, their spacing, their comments and the case of their
// key words; and the map reads and writes again to the same bytes.
func TestStatementsMakeTheSameMapInAnyOrder(t *testing.T) {
	t.Parallel()
	one := readUse(t, `{"database":"test_1","statements":["SELECT * FROM tasks WHERE id = $1","TRUNCATE lonely","DELETE FROM holds WHERE id = 3"]}`+"\n"+
		`{"database":"shared_db","shared":true,"statements":["SELECT * FROM actors","SELECT * FROM task_view"]}`+"\n")
	two := readUse(t, `{"database":"shared_db","shared":true,"statements":["select *\n  from TASK_VIEW","/* again */ select * from actors"]}`+"\n"+
		`{"database":"test_1","statements":["delete from holds where id = 4","truncate   LONELY","select * from tasks where id = $1 -- by id","TRUNCATE lonely"]}`+"\n")
	first := unzipped(t, sentMap(t, map[string]*testimpact.DBUse{"TestOrder": one}, textSource{}))
	second := unzipped(t, sentMap(t, map[string]*testimpact.DBUse{"TestOrder": two}, textSource{}))
	if !bytes.Equal(first, second) {
		t.Errorf("the same statements in another order made the map\n%s\nwant\n%s", second, first)
	}
	m, err := testimpact.ReadBytes(zipped(t, first))
	if err != nil {
		t.Fatalf("read the map: %v", err)
	}
	if again := unzipped(t, m); !bytes.Equal(again, first) {
		t.Errorf("read and written again the map is\n%s\nwant\n%s", again, first)
	}
	test := testNamed(t, m, "TestOrder")
	if got, want := test.DB.Named, []string{"table public.actors", "table public.holds", "table public.lonely", "table public.tasks", "view public.task_view"}; !slices.Equal(got, want) {
		t.Errorf("the statements name %q, want %q", got, want)
	}
	if got, want := test.DB.Truncates, []string{"table public.lonely"}; !slices.Equal(got, want) {
		t.Errorf("the statements truncate %q, want %q", got, want)
	}
}

// zipped is the map's JSON as Write writes it.
func zipped(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(data); err != nil {
		t.Fatalf("zip the map: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("zip the map: %v", err)
	}
	return buf.Bytes()
}

// A test on the shared database is judged by what its statements name, as
// by what its code names: a migration of a table it never named does not
// run it. A test whose statements are over a limit or do not read runs for
// every migration, though its code names something, as does one that names
// nothing at all.
func TestATestOnTheSharedDatabaseIsJudgedByTheNamesOfItsStatements(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	shared := func(statements ...string) *testimpact.DBUse {
		return testimpact.FoldUse([]testimpact.UseLine{{Database: "shared_db", Shared: true, Statements: statements}})
	}
	m := sentMap(t, map[string]*testimpact.DBUse{
		"TestCheap":      shared("SELECT * FROM actors"),
		"TestSendsHolds": shared("UPDATE holds SET state = $1 WHERE id = $2"),
		"TestSendsTasks": shared("SELECT * FROM tasks WHERE id = $1"),
		"TestNameless":   shared(),
		"TestOverLimit":  shared(texts(0, 1001, 20)...),
		"TestUnreadable": shared("SELECT * FROM tasks WHERE note = 'abc"),
	}, textSource{
		"e2e/sent/sent_test.go": "package sent\n\nfunc TestOverLimit(t *testing.T) { exec(t, \"DELETE FROM actors\") }\n\n" +
			"func TestUnreadable(t *testing.T) { exec(t, \"DELETE FROM actors\") }\n",
	})
	tests := map[string][]string{"e2e/sent": {"TestCheap", "TestNameless", "TestOverLimit", "TestSendsHolds", "TestSendsTasks", "TestUnreadable"}}
	const migration = "db/migrations/team/2.sql"
	for _, c := range []struct {
		table, picks, leaves string
	}{
		{"holds", "TestSendsHolds", "TestSendsTasks"},
		{"tasks", "TestSendsTasks", "TestSendsHolds"},
	} {
		plan := selectPlan(t, testimpact.Input{Config: cfg, Map: m, Tests: tests,
			Changes: []testimpact.Change{{Path: migration, Status: 'A'}},
			Source:  listed{source{updated: map[string]string{migration: "ALTER TABLE " + c.table + " ADD COLUMN note text;\n"}}},
		})
		if plan.Mode != testimpact.ModePicked {
			t.Fatalf("mode = %q (%v), want %q", plan.Mode, plan.Full, testimpact.ModePicked)
		}
		reasons := map[string]string{}
		for _, pick := range plan.Picks {
			reasons[pick.Name] = pick.Reason
		}
		if got, want := reasons[c.picks], "uses the table public."+c.table+" (a statement of its code names it), which "+migration+" changes (ALTER TABLE)"; got != want {
			t.Errorf("a migration of %s runs %s because %q, want %q", c.table, c.picks, got, want)
		}
		if reason, picked := reasons[c.leaves]; picked {
			t.Errorf("a migration of %s runs %s because %q, want it left out: its statements name no such table", c.table, c.leaves, reason)
		}
		for name, why := range map[string]string{
			"TestNameless":   "it works on the shared database shared_db, whose counts are no test's own",
			"TestOverLimit":  "the kit wrote 1001 statements for the database shared_db, more than the 1000 a line may hold",
			"TestUnreadable": "a statement the kit wrote for the database shared_db does not read to its end",
		} {
			if got, want := reasons[name], "what it used of its database is not known ("+why+"), and "+migration+" was added"; got != want {
				t.Errorf("a migration of %s runs %s because %q, want %q", c.table, name, got, want)
			}
		}
	}
}
