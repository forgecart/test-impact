// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/forgecart/test-impact/internal/fail"
)

// A changed migration or fixture, and the tests it reaches.
//
// Every test's database holds every migration, and every seeded test's
// every fixture: the test kit (README, the kit protocol) reads the files and applies
// them as setup. "The test opened the file" is therefore true of every test
// with a database, and says nothing of whether the change can reach it. A
// map recorded with the kit's use (Map.Catalog is set) tells instead what
// each test used of its database, and the selection reads from the changed
// file's SQL what it touches (sqlreach.go). A test runs for a migration or
// fixture when:
//
//   - it opened the file itself, or its directory when the file was added
//     or removed (the kit's own reading is no part of Test.Read: in a
//     recording the kit reads a copy of its files that the recorder made
//     outside the repository, kit.dirVar);
//   - it read the embedded migrations (database.filesMap.embeddedOpen), or
//     applied migrations itself (database.filesMap.migrate);
//   - its use of its database is not known: a session outlived it, it works
//     on the shared database, a count was reset;
//   - it used an object the file touches: it scanned or wrote the table or
//     read the sequence (the server's own counts, so what a trigger, a
//     foreign-key check, a cascade or a function reached counts as well),
//     or a statement of a function it executed, or of its own test code,
//     names the object (usetext.go: this adds what a statement names and
//     never scans);
//   - it used an object that depends on one the file touches (the catalog's
//     dependencies: a table on the functions of its triggers, policies,
//     defaults, checks and indexes and on the types of its columns, a view
//     on its tables, and a function on what its body names);
//   - it updated or removed rows of a table that a new foreign key of the
//     file refers to, or truncates it: the new key is checked then;
//   - a statement of its code drops or alters an object to which something
//     the file makes or alters refers: the table behind a new foreign key or
//     one that a new view reads, the type of a new column, the function or
//     the sequence of a new default. PostgreSQL refuses to drop what another
//     object depends on, and to alter some of it, so a statement that ran
//     before the change may fail after it. No count holds a DROP or an ALTER:
//     both are read from its code and from what it sent (DBUse.Alters), which
//     a record of an earlier version does not say;
//   - it wrote rows of a table (the counts tell an insert, an update and a
//     delete from a scan; a truncate is read from its code) to which rows
//     the change brings now refer: the file writes rows into a table whose
//     foreign keys lead there, or the file gives a foreign key to a table
//     that holds rows, one from before or a new one that a fixture or
//     migration of the change fills. A row it removes or re-keys now meets
//     that key, a restriction or a cascade it never saw. A new table that
//     nothing fills is empty in every test's database;
//   - the file updates or removes rows, and the test used a table whose
//     foreign keys lead to that table; the file writes rows, and the test
//     used a table that a trigger function of that table names;
//   - a statement of its code reads the system catalogs, or calls a
//     function of the database that reads them or builds its statements:
//     code that walks the tables there are reaches a table no recording
//     saw. It runs for every changed migration, and for a fixture that
//     writes a table the map's catalog does not hold. The code that sets
//     every test's database up alike (SetupCode) is left out of this, and
//     answered for by one test for each of its functions that reads the
//     catalogs.
//
// Foreign keys that exist need no rule of their own: the check of a
// child's insert scans the parent, and the parent's delete scans the
// child, so both are in the counts of the test that caused them.
//
// Seed is a use too. Every test that seeds its database applies every
// fixture, so what the fixtures write is used by each of them, in its
// setup: a migration that touches a table the fixtures write, by any of
// the rules above (the table itself, what it depends on, a table its
// trigger functions name, a table its foreign keys lead to, a new foreign
// key of a table that was there before to a table whose rows the fixtures
// update or remove), reaches every
// test that seeds its database: a renamed column a fixture names fails
// each of them in Seed, and each is a test the change reached. The
// fixtures are those of the tree under test (FixtureSource), as they were
// before the change: a fixture the change adds writes what no setup wrote
// before. Where they cannot be listed or one is not understood, what Seed
// writes is not known, and every migration reaches every test that seeds.
//
// Except where Seed is the same for many tests. The kit applies the
// fixtures once a process to a clone of the template and writes the rows
// they leave into every database of the pool a test has not reached before
// its Seed (the kit's Seed): the same rows into each, from
// the same template and fixtures, which hold no clock and no random value
// of their own. A test whose every recording saw its databases seeded so
// (DBUse.fromRows: a recording of an older kit, read from the blocks of
// the kit's Seed once, Database.LegacySeed, or else as seeded by the fixtures, and a
// test of a mixed history are none) fails in Seed exactly where every
// other such test does. So where a migration reaches what Seed uses, the
// cheapest of them that passed, is in the tree, stands in no changed
// package and no rule but these picked (by a change or by a landing since
// the map, which could make it skip or reach its database before Seed; a
// test that read or applied the migrations itself, or listed a directory
// above a new one, was picked by its own code) answers for whether Seed
// still runs (seedsOf, resolveSeeds), and of the
// others only those run that used what Seed's writes reach through the
// object (effectsOf): the tables a fixture writes there, what a write of
// them runs and changes (triggers, defaults, checks, domains, what the
// functions of those name or depend on), the tables whose foreign keys lead
// to any of it, its partitions, its owned sequences and the views over it.
// A changed file's names are read once every changed file is declared
// (late, namedIn), as one may name what another sorted after it makes.
// What the graph cannot follow keeps every test that seeds: a function
// that builds its statements, reads the catalogs or computes a relation's
// name, a body that is not read, a trigger whose function is not known,
// what a changed file hangs on a table or domain with a function (a
// default, a check, a policy, an index's expression, a trigger's WHEN), a
// relation named in a string, LIKE (hooked), and a fixture's statement that
// reads a relation other than its table or calls by its schema a function
// that is not known. So do a fixture or roles file, a
// new foreign key onto rows a fixture changes, fixtures that are not known,
// a map with no such test, and a change for which no test can stand in. A
// test the stand-in answered for (Plan.SeedDropped) that fails in Seed as
// the stand-in did in the same run is answered, not missed (Compare,
// testimpact backstop); after the merge, where the stand-in ran in the
// gate and passed, it stays a miss.
//
// What is left of every test's setup is answered for by one test, the
// cheapest: one whose database is made from the files (the file applies at
// all), for a migration one that seeds its database (the fixtures still
// apply beside a table that is new), and one for each function of
// SetupCode that reads the catalogs.
//
// Where the file is not understood, or changes what no table names (a
// role, a right wider than named objects), every test that holds a
// database runs, as before; a change of a schema, an extension or a
// setting runs every test.
//
// The shared database. A test of a module's own job may take no database
// of its own: it works in its own part of the one database its binary
// shares, where the server's counts are no test's own. Its record still
// holds what the statements of its code name (usetext.go), and what the
// statements name that the kit saw it send (UseLine.Statements). In a map
// whose tests stand on the shared database (a map that holds none of the
// filesMap functions) such a test is judged by those names, table by table
// (DBUse.shared):
//
//   - it runs when a statement of its code names an object the file
//     touches, or one that depends on it, as a test with counts does, and
//     where a rule asks who truncates a table, by the text too;
//   - a foreign key's check is in no text: where a file that was there
//     before writes rows of a table, the test also runs when it names a
//     table whose foreign key leads to that table, for the row its own rows
//     refer to may have gone or changed;
//   - a test without one named statement runs for every migration and
//     fixture, as one whose use is not known: its recording held no
//     catalog to read the names against, because no test recorded with it
//     took a database of its own. So does one whose only names are of what it
//     may not have run (nameUse), and every test that holds a database in a
//     map without a catalog at all.
//
// In such a map Seed is no use that tells one test from another: the kit
// applies the fixtures once to the shared database and copies the same
// rows into every pair, and to every database of a test's own. A
// migration that touches what the fixtures write runs the cheapest seeded
// test of each of the two ways, which fails as every other would, and the
// tests that name or used the table. The cheapest test that shows the
// file applies is one of each way too. A map whose tests make their
// databases from the files answers so only for the tests the kit seeds by
// the same rows, and with a stand-in no other rule picked (above).
//
// What names cannot tell is whether the test wrote rows. The rules that
// ask who wrote rows of a table (rows the change brings now refer to it, a
// new foreign key from a table that holds rows) pick a test on the shared
// database only by a truncate in its text, and a cascade from a row it
// removes into rows Seed gave it is not followed. Nor do they see what
// usetext.go lists: a statement that is no string constant of the code the
// test ran, where the kit does not hand over the statements the test sent.
// The run of every test after the landing answers for both. What closes
// them, and makes the selection slimmer: the kit writing the catalog for
// the shared database too (then no test is without names), and recording
// for each test the statements its pools send (UseLine.Statements: what
// they name counts), with the tables each writes (which no rule reads from
// them yet).

// The kinds of the database's objects, as the keys "<kind> <schema>.<name>"
// name them.
const (
	KindTable    = "table"
	KindView     = "view"
	KindSequence = "sequence"
	KindFunction = "function"
	KindType     = "type"
)

// The functions whose execution says that a test read the embedded
// migrations or roles, or applied migrations itself, are named by the
// config (Database.FilesMap). A map that holds all three is one whose
// tests make their databases from the files: its rules are the ones above
// alone. A map without one of them, or read
// without the config's FilesMap, is of a module whose tests stand on the
// shared database, which the kit made: no test of it ran the function, the
// rule of a function it does hold still applies, and its tests on the
// shared database are judged by what their statements name.
//
// Such a map's tests may still all execute the package that embeds the
// files: each test binary's setup may ask it for the trees, to hand them to
// the kit. The //go:embed rule (select.go) then picks every test for every
// migration. A config whose filesMap is exclusive (FilesMap.Exclusive)
// says that its functions are the only ways a test reads or applies the
// embedded files: a file that the database's roles, migrations or fixtures
// patterns hold is judged by these rules alone, those functions' among
// them, and not by who executed the embedding package; and the map is read
// as one of the shared database, as above, whether or not it holds the
// three functions. Any other file the package embeds keeps the //go:embed
// rule, and so does every file of a map without a catalog. But a map that
// holds the catalog of another database, and none of the file's, says that no
// test held that one (Map.unused): its file reaches those who read it by
// these functions.

// Catalog is the catalog of the tests' database at the map's commit, as
// the kit wrote it (the kit protocol's catalog).
type Catalog struct {
	// Tables, Views, Sequences and Types are the objects by name,
	// "<schema>.<name>".
	Tables    []string `json:"tables"`
	Views     []string `json:"views"`
	Sequences []string `json:"sequences"`
	Types     []string `json:"types"`
	// Functions are the bodies of the functions of each name.
	Functions map[string][]string `json:"functions"`
	// Indexes names each index's table.
	Indexes map[string]string `json:"indexes"`
	// ForeignKeys are the pairs [child, parent].
	ForeignKeys [][2]string `json:"foreignKeys"`
	// Depends are the pairs [object, object it depends on], each object a
	// key "<kind> <schema>.<name>"; foreign keys are not among them.
	Depends [][2]string `json:"depends"`
	// SetupReads are the functions of SetupCode, by key, whose statements
	// read the system catalogs (NameUse).
	SetupReads []string `json:"setupReads,omitempty"`
	// CodeReads are the other functions of a recording whose statements read
	// them, by key, each with the mark it gives a test (DBUse.Catalog), and
	// those whose text the recording has not read, with "" (unread). Carry
	// asks them whether the mark of the record before still stands
	// (stillReads), and leaves them out of the map it makes. nil in a
	// recording of an earlier version, which does not say.
	CodeReads map[string]string `json:"codeReads,omitzero"`
}

// The setup code (Database.SetupCode of the config) is the code that sets
// a test's database up the same way for every test that runs it: the
// tests' kit, say. Like the fixtures the kit seeds, what this code reads
// and writes is not what tells one test from another. Where it reads the
// system catalogs, a changed migration or fixture can still break it; so
// for each of its functions that does, the cheapest test that executed the
// function runs, to show that the setup still works.

// joinCatalogs returns the first catalog there is, with the functions of all
// that read the system catalogs: each recording knows those its own test
// binaries hold. It returns nil when there is none.
func joinCatalogs(catalogs ...*Catalog) *Catalog {
	var joined *Catalog
	setup, code, told := map[string]bool{}, map[string]string{}, true
	for _, c := range catalogs {
		if c == nil {
			continue
		}
		if joined == nil {
			first := *c
			joined = &first
		}
		for _, fn := range c.SetupReads {
			setup[fn] = true
		}
		maps.Copy(code, c.CodeReads)
		told = told && c.CodeReads != nil
	}
	if joined != nil {
		joined.SetupReads, joined.CodeReads = sortedKeys(setup), nil
		if told {
			joined.CodeReads = code
		}
	}
	return joined
}

// unread returns what the shards' catalogs of a database do not say, to be
// joined with them: the functions whose text none of them has read against it.
// A shard in which no test held the database has no catalog of it, and reads no
// text (nameUse). nil where no shard has one.
func unread(shards []*Map, database string) *Catalog {
	var rest *Catalog
	read := map[string]bool{}
	for _, shard := range shards {
		if shard.catalogOf(database) != nil {
			rest = &Catalog{CodeReads: map[string]string{}}
			for _, key := range shard.Funcs {
				read[key] = true
			}
		}
	}
	if rest == nil {
		return nil
	}
	for _, shard := range shards {
		for _, key := range shard.Funcs {
			if !read[key] {
				rest.CodeReads[key] = ""
			}
		}
	}
	return rest
}

// joined returns the catalog as the map that Carry makes holds it: without
// what the code of the recording reads (CodeReads).
func (c *Catalog) joined() *Catalog {
	if c == nil {
		return nil
	}
	out := *c
	out.CodeReads = nil
	return &out
}

// joinKindCatalogs joins the catalogs of each database kind as
// joinCatalogs does; nil for none.
func joinKindCatalogs(kinds map[string][]*Catalog) map[string]*Catalog {
	var out map[string]*Catalog
	for name, catalogs := range kinds {
		if joined := joinCatalogs(catalogs...); joined != nil {
			if out == nil {
				out = map[string]*Catalog{}
			}
			out[name] = joined
		}
	}
	return out
}

// joinUses joins what a test used of each database kind as joinUse does, read
// being the recording's catalogs by kind; nil for none.
func joinUses(fresh, was map[string]*DBUse, read map[string]*Catalog, ran ranBefore) map[string]*DBUse {
	if len(fresh)+len(was) == 0 {
		return nil
	}
	out := map[string]*DBUse{}
	for name, use := range was {
		out[name] = use
	}
	for name, use := range fresh {
		out[name] = joinUse(use, was[name], read[name], ran)
	}
	return out
}

// The databases of a map. A config may name kinds of database beside the
// unnamed one (Database.Kinds): each has its own migrations and fixtures,
// its own catalog (Map.Catalogs) and its own use in each test (Test.DBs).
// Every rule of this file reads one database at a time: a migration of a
// kind is read against that kind's catalog, and reaches the tests by what
// they used of that kind's database alone. So the rules read the map of
// one database (Map.database), whose Catalog is the kind's and whose
// tests' DB is their use of the kind, with the config of that database
// (Config.forDatabase). A map and a config without kinds are their
// unnamed database's as they are.

// databases returns the names of the map's databases: "" for the unnamed
// one, then the kinds that have a catalog or a test's use, sorted.
func (m *Map) databases() []string {
	names := map[string]bool{}
	for name := range m.Catalogs {
		names[name] = true
	}
	for _, t := range m.Tests {
		for name := range t.DBs {
			names[name] = true
		}
	}
	return append([]string{""}, sortedKeys(names)...)
}

// catalogOf returns the catalog of one database of the map; nil where it
// has none.
func (m *Map) catalogOf(name string) *Catalog {
	if name == "" {
		return m.Catalog
	}
	return m.Catalogs[name]
}

// hasCatalog reports whether the map holds the catalog of any database:
// whether it was recorded with the kit's use.
func (m *Map) hasCatalog() bool {
	return m.Catalog != nil || len(m.Catalogs) > 0
}

// unused reports whether the map says of a database of which it holds no
// catalog that no test held one: it holds the catalog of another, so the kit
// wrote what the tests of the recording used, and nobody comes to the files of
// this one but by the functions of its filesMap (FilesMap.Exclusive), which a
// record names. What a package's holder read has to be known too, where the
// kit holds a fixture for a package's tests (Map.Holders).
func (m *Map) unused(cfg *Config, name string) bool {
	fm := cfg.forDatabase(name).Database.FilesMap
	return fm != nil && fm.Exclusive && m.catalogOf(name) == nil && m.hasCatalog() &&
		(cfg.Kit == nil || cfg.Kit.Hold == nil || len(m.Holders) > 0)
}

// database returns the map of one database: for a kind, a copy whose
// Catalog is the kind's and whose tests' DB is their use of the kind, and
// nothing else changed, so that a test is at the same place in both. The
// tests' uses and the catalog are shared with m, not copied. For the
// unnamed database it is m itself.
func (m *Map) database(name string) *Map {
	if name == "" {
		return m
	}
	one := *m
	one.Catalog, one.Catalogs = m.Catalogs[name], nil
	one.Tests = make([]Test, len(m.Tests))
	for at, t := range m.Tests {
		t.DB, t.DBs = t.DBs[name], nil
		one.Tests[at] = t
	}
	return &one
}

// joinUse returns what a test used in the recording just made (fresh) and
// in those before it (was): a test does not reach the same tables every
// time it runs, for code it starts may work in the background, and a
// table it reaches only sometimes is one a change to which reaches it.
// Whether the use is known is the newest recording's to say.
//
// The names of a test on the shared database are the exception to what only
// grows: such a test is judged by its names alone once it has any (shared),
// and runs for every migration while it has none. Where the newest
// recording gave it none (its code names nothing now, or the one SQL file
// that would name something was opened beside other tests and its names
// were withheld, nameUse), the names of the recording before would stand in
// for them and narrow the test to what it named then: a name its file has
// gained since would run it no more. So such a test keeps no names from
// before, nor those among them that its statements were seen to truncate, drop
// or alter, and runs for every migration until a recording names its own.
//
// The mark of a reader of the system catalogs (DBUse.Catalog) is the other
// exception: it runs the test for every migration, and stays only while
// something still gives it (stillReads). read is the recording's catalog, and
// ran the code that the test ran before.
//
// The way Seed went grows the same way, both ways ORed: a test one
// recording saw seeded by the fixtures is never one seeded by the rows
// alone. A seeded record that says neither way (an older kit's, which
// Carry could not read from DB.Seed's blocks) joins as one by the fixtures.
func joinUse(fresh, was *DBUse, read *Catalog, ran ranBefore) *DBUse {
	if fresh == nil || was == nil {
		if fresh == nil {
			return was
		}
		return fresh
	}
	fresh, was = fresh.seedWay(), was.seedWay()
	if strings.HasPrefix(fresh.Unsure, sharedUse) && len(fresh.Named) == 0 {
		before := *was
		before.Named, before.Truncates, before.Alters = nil, nil, nil
		was = &before
	}
	union := func(a, b []string) []string {
		set := map[string]bool{}
		for _, value := range append(append([]string(nil), a...), b...) {
			set[value] = true
		}
		if len(set) == 0 {
			return nil
		}
		return sortedKeys(set)
	}
	return &DBUse{
		Unsure: fresh.Unsure, Seeded: fresh.Seeded || was.Seeded,
		SeededFromRows: fresh.SeededFromRows || was.SeededFromRows, SeededByFixtures: fresh.SeededByFixtures || was.SeededByFixtures,
		Scanned: union(fresh.Scanned, was.Scanned), Inserted: union(fresh.Inserted, was.Inserted),
		Changed: union(fresh.Changed, was.Changed), Sequences: union(fresh.Sequences, was.Sequences),
		Named: union(fresh.Named, was.Named), Truncates: union(fresh.Truncates, was.Truncates),
		Alters:  union(fresh.Alters, was.Alters),
		Catalog: joinMarks(fresh.Catalog, read.stillReads(was.Catalog, ran)),
	}
}

// What a mark of DBUse.Catalog begins with: the text of the test's code gave
// it, or a statement that the kit saw the test send.
const (
	markOfCode = "a statement of its code "
	markOfSent = "a statement it sent "
)

// joinMarks returns the mark of a test that either of two may mark
// (DBUse.Catalog). One that a statement it sent gave comes first: the next
// recording reads the text of the code again, but may not see the test send
// the statement.
func joinMarks(a, b string) string {
	if strings.HasPrefix(b, markOfSent) && !strings.HasPrefix(a, markOfSent) {
		return b
	}
	return first(a, b)
}

// ranBefore is the code that the map before says a test ran: the functions it
// executed that the tree still has, by key, and the packages of those that it
// no longer has (Test.Lost). unread says that the recording has not read all of
// it: no binary of the recording holds one of these functions or packages, or
// the test opened an SQL file then and not this time.
type ranBefore struct {
	funcs, lost []string
	unread      bool
}

// stillReads returns what is left of the mark (DBUse.Catalog) that the record
// before gives a test which was recorded again, c being the recording's
// catalog; "" for nothing.
//
// Each recording reads the text of the test's own code. A mark which that
// gave before and does not now is of a statement the code no longer holds, or
// of one that an earlier version of this package took for the test's: it
// would run the test for every migration for good. What the recording has not
// read for the test is the code that it ran before and not this time. So a
// mark stays where a function that the test executed then reads the catalogs,
// by what the recording read of it (Catalog.CodeReads), or one of a package
// that such a function went from; and where no code gave it: a statement that
// the test sent once is one it may send again.
//
// It also stays where the recording has not read all of that code
// (ranBefore.unread, CodeReads), and where it does not say what the code
// reads: c is nil where it lacks a pass that the map before holds.
func (c *Catalog) stillReads(mark string, ran ranBefore) string {
	if !strings.HasPrefix(mark, markOfCode) || c == nil || c.CodeReads == nil || ran.unread {
		return mark
	}
	for _, key := range ran.funcs {
		if why, told := c.CodeReads[key]; told {
			return first(why, mark)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(c.CodeReads)) {
		if file, _ := splitKey(key); slices.Contains(ran.lost, path.Dir(file)) {
			return first(c.CodeReads[key], mark)
		}
	}
	return ""
}

// unionUse returns what a test used of its databases in two passes of one
// recording (Merge, joinPasses): what it used in either. Where either pass's
// use is not known, it is not known. A test judged by the names on the
// shared database in one pass (DBUse.shared) and by its own counts in the
// other is judged by neither alone: its use is not known.
func unionUse(a, b *DBUse) *DBUse {
	if a == nil || b == nil {
		if a == nil {
			return b
		}
		return a
	}
	a, b = a.seedWay(), b.seedWay()
	sharedA, sharedB := strings.HasPrefix(a.Unsure, sharedUse), strings.HasPrefix(b.Unsure, sharedUse)
	unsure := ""
	switch {
	case a.Unsure != "" && !sharedA:
		unsure = a.Unsure
	case b.Unsure != "" && !sharedB:
		unsure = b.Unsure
	case sharedA && sharedB:
		unsure = a.Unsure
	case sharedA || sharedB:
		unsure = "its passes used their databases each another way: one on the shared database, one on its own"
	}
	union := func(x, y []string) []string {
		set := map[string]bool{}
		for _, value := range append(append([]string(nil), x...), y...) {
			set[value] = true
		}
		if len(set) == 0 {
			return nil
		}
		return sortedKeys(set)
	}
	return &DBUse{
		Unsure: unsure, Seeded: a.Seeded || b.Seeded,
		SeededFromRows: a.SeededFromRows || b.SeededFromRows, SeededByFixtures: a.SeededByFixtures || b.SeededByFixtures,
		Scanned: union(a.Scanned, b.Scanned), Inserted: union(a.Inserted, b.Inserted),
		Changed: union(a.Changed, b.Changed), Sequences: union(a.Sequences, b.Sequences),
		Named: union(a.Named, b.Named), Truncates: union(a.Truncates, b.Truncates),
		Alters:  union(a.Alters, b.Alters),
		Catalog: joinMarks(a.Catalog, b.Catalog),
	}
}

// ownReads returns the files a test of the map opened itself. A map
// recorded without the kit's use (it holds no catalog) counts the kit's own
// reading of the migrations, the fixtures and the roles as the test's:
// carried into a map that tells them apart, those would say for ever that
// the test opened every migration. They are left out; what the test opens
// itself is in its new recording.
func ownReads(cfg *Config, m *Map, read []string) []string {
	if m.hasCatalog() {
		return read
	}
	var own []string
	for _, file := range read {
		if cfg.dbFile(file) {
			continue
		}
		own = append(own, file)
	}
	return own
}

// DiffUse compares what the tests two recordings both hold used of their
// databases, and returns one line for each test whose use differs, with the
// number of tests compared: the measure of how far one recording of a test
// stands for the next. A test differs when a table or sequence is in one
// recording's counts and not in the other's, when one recording saw rows of
// a table updated or deleted and the other did not, when only one says the
// test walks the catalog, when only one knows the test's use, or when only
// one says the test seeds by the fixtures' rows alone. Each database is
// compared apart (Map.database), a kind's differences named by it; a test
// counts once, where it holds a database in both.
func DiffUse(a, b *Map) (lines []string, compared int) {
	before := map[string]Test{}
	for _, t := range a.Tests {
		before[t.ID()] = t
	}
	used := func(u *DBUse) map[string]bool {
		set := map[string]bool{}
		for _, list := range [][]string{u.Scanned, u.Inserted, u.Changed, u.Sequences} {
			for _, name := range list {
				set[name] = true
			}
		}
		return set
	}
	only := func(x, y map[string]bool) []string {
		var out []string
		for name := range x {
			if !y[name] {
				out = append(out, name)
			}
		}
		sort.Strings(out)
		return out
	}
	set := func(list []string) map[string]bool {
		out := map[string]bool{}
		for _, name := range list {
			out[name] = true
		}
		return out
	}
	// differ says how one test's use of one database differs.
	differ := func(was, now *DBUse) []string {
		var parts []string
		if (was.Unsure == "") != (now.Unsure == "") {
			parts = append(parts, "its use is known in one recording only")
		}
		if one, two := only(used(was), used(now)), only(used(now), used(was)); len(one)+len(two) > 0 {
			parts = append(parts, "used only in the first: "+strings.Join(one, ", ")+"; only in the second: "+strings.Join(two, ", "))
		}
		if one, two := only(set(was.Changed), set(now.Changed)), only(set(now.Changed), set(was.Changed)); len(one)+len(two) > 0 {
			parts = append(parts, "rows updated or deleted only in the first: "+strings.Join(one, ", ")+"; only in the second: "+strings.Join(two, ", "))
		}
		if (was.Catalog == "") != (now.Catalog == "") {
			parts = append(parts, "walks the catalog in one recording only ("+first(was.Catalog, now.Catalog)+")")
		}
		if fromRows := func(u *DBUse) bool { return u.Seeded && u.SeededFromRows && !u.SeededByFixtures }; fromRows(was) != fromRows(now) {
			parts = append(parts, "seeded by the fixtures' rows in one recording only")
		}
		return parts
	}
	// Each database apart, a kind's parts named by it (Map.database).
	databases := map[string]bool{}
	for _, m := range []*Map{a, b} {
		for _, name := range m.databases() {
			databases[name] = true
		}
	}
	for _, t := range b.Tests {
		was, ok := before[t.ID()]
		if !ok {
			continue
		}
		held := false
		var parts []string
		for _, name := range sortedKeys(databases) {
			one, two := was.DB, t.DB
			if name != "" {
				one, two = was.DBs[name], t.DBs[name]
			}
			if one == nil || two == nil {
				continue
			}
			held = true
			for _, part := range differ(one, two) {
				if name != "" {
					part = "the database kind " + name + ": " + part
				}
				parts = append(parts, part)
			}
		}
		if !held {
			continue
		}
		compared++
		if len(parts) > 0 {
			lines = append(lines, t.ID()+": "+strings.Join(parts, "; "))
		}
	}
	sort.Strings(lines)
	return lines, compared
}

// sharedUse starts DBUse.Unsure of a test that works on the shared database
// (FoldUse writes it, shared reads it: the map's format, not a message).
const sharedUse = "it works on the shared database "

// strayUse starts DBUse.Unsure of a test that held a database of a kind which
// the config of the recording did not name (FoldUses).
const strayUse = "the kit wrote a use line for the database kind "

// shared reports whether the test is judged by the objects its statements
// name: its counts are not known only because it works on the shared
// database, and its record holds names.
func (u *DBUse) shared() bool {
	return u != nil && strings.HasPrefix(u.Unsure, sharedUse) && len(u.Named) > 0
}

// fromRows reports whether the test seeds its database by the fixtures'
// rows and by nothing else, and its use is known: Seed writes the same rows
// into every such test of a map whose tests make their databases from the
// files, so one of them answers for whether Seed still runs (dbuse.go,
// seedsOf).
func (u *DBUse) fromRows() bool {
	return u != nil && u.Seeded && u.SeededFromRows && !u.SeededByFixtures && u.Unsure == ""
}

// seedWay returns the use with a seeded record that says neither way read
// as one seeded by the fixtures: a recording of an older kit, whose way is
// not known.
func (u *DBUse) seedWay() *DBUse {
	if u == nil || !u.Seeded || u.SeededFromRows || u.SeededByFixtures {
		return u
	}
	read := *u
	read.SeededByFixtures = true
	return &read
}

// UseLine is one line the kit wrote for a database a test held (the kit
// protocol's use line).
type UseLine struct {
	Database string `json:"database"`
	// Kind names the kind of the database (Database.Kinds of the config);
	// empty for the unnamed one, and in a line of a kit of one database.
	Kind   string `json:"kind,omitempty"`
	Shared bool   `json:"shared"`
	Seeded bool   `json:"seeded"`
	// SeededFromRows is set where every Seed of the database wrote the
	// fixtures' rows; a line of an older kit lacks it.
	SeededFromRows bool                 `json:"seededFromRows"`
	Unsure         string               `json:"unsure"`
	Tables         map[string]UseCounts `json:"tables"`
	Sequences      map[string]UseCounts `json:"sequences"`
	// Statements are the texts of every statement the test sent on the
	// database, each with its constants masked; a line of an older kit, or
	// of a kit that does not see them, lacks them. They are as the kit
	// wrote them: FoldUse masks them again and holds them to the limits.
	Statements []string `json:"statements,omitempty"`
}

// UseCounts are the counts of one table or sequence (the kit protocol's
// counts).
type UseCounts struct {
	Scans    int64 `json:"scans"`
	Inserted int64 `json:"inserted"`
	Updated  int64 `json:"updated"`
	Deleted  int64 `json:"deleted"`
}

// DBUse is what a test used of the databases the kit handed it.
type DBUse struct {
	// Unsure says why the use is not known; the test then runs for every
	// change of a migration or fixture.
	Unsure string `json:"unsure,omitempty"`
	// Seeded is true when the fixtures were applied to a database of the
	// test.
	Seeded bool `json:"seeded,omitempty"`
	// SeededFromRows is true where a recording saw Seed write the
	// fixtures' rows into a database of the test that it had not reached
	// (the kit's Seed), SeededByFixtures where one saw the fixtures applied
	// themselves, or the test seed its part of the shared database. A recording of an older kit says neither, and counts as the
	// second (FoldUse, joinUse). Only a test whose every recording seeded by
	// the rows is one Seed treats alike with every other such test
	// (fromRows).
	SeededFromRows   bool `json:"seededFromRows,omitempty"`
	SeededByFixtures bool `json:"seededByFixtures,omitempty"`
	// Scanned are the tables a statement scanned; Inserted those rows were
	// inserted into; Changed those whose rows were updated or deleted;
	// Sequences the sequences read. Each "<schema>.<name>", sorted.
	Scanned   []string `json:"scanned,omitempty"`
	Inserted  []string `json:"inserted,omitempty"`
	Changed   []string `json:"changed,omitempty"`
	Sequences []string `json:"sequences,omitempty"`
	// Named are the objects, by key, that the text of a statement names in
	// a function the test executed or in its own test code, or in a
	// statement the kit saw it send (statements); Truncates the tables
	// among them that a TRUNCATE names, and Alters the objects among them
	// that a DROP drops or an ALTER alters (NameUse), which a record of an
	// earlier version lacks.
	Named     []string `json:"named,omitempty"`
	Truncates []string `json:"truncates,omitempty"`
	Alters    []string `json:"alters,omitempty"`
	// Catalog names what of the system catalogs a statement of its code,
	// or one it sent, reads, or which function of the database that reads
	// them or builds its statements it calls, or what code a statement it
	// sent runs that the mask hid; empty when none does. Such a test may
	// reach every object there is, a new one included, so it runs for every
	// changed migration (NameUse).
	Catalog string `json:"catalog,omitempty"`
	// statements are the statements the kit saw the test send, as the
	// reader keeps them (maskStatement), each once, sorted. FoldUse sets
	// them, NameUse adds what they name to Named; no map holds them.
	statements []string
}

// ReadUseLines reads the file the kit wrote for a test. A field it does
// not know is skipped, as the kit protocol says; the statements are as the
// kit wrote them, and FoldUse masks them.
func ReadUseLines(data []byte) ([]UseLine, error) {
	var lines []UseLine
	for _, text := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(text) == "" {
			continue
		}
		var line UseLine
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			return nil, fail.Wrap(err, CodeMap, "read the use the tests' kit wrote")
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// FoldUse makes a test's use from the lines of the databases it held; nil
// when it held none.
func FoldUse(lines []UseLine) *DBUse {
	if len(lines) == 0 {
		return nil
	}
	use := &DBUse{}
	scanned, inserted, changed, sequences := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	// A database of the test's own whose counts are not known says more
	// than the shared one: the names stand in for the shared database's
	// counts (DBUse.shared), never for those.
	for _, line := range lines {
		if !line.Shared && line.Unsure != "" && use.Unsure == "" {
			use.Unsure = line.Unsure
		}
	}
	// The statements stand for what the test sent only whole. Where one
	// does not read or they are over a limit, the use is not known, which
	// says more than the shared database does too: names that lack theirs
	// would judge the test by less than it used.
	statements, problem := foldStatements(lines)
	use.statements = statements
	if use.Unsure == "" {
		use.Unsure = problem
	}
	for _, line := range lines {
		if line.Shared && use.Unsure == "" {
			use.Unsure = sharedUse + line.Database + ", whose counts are no test's own"
		}
		use.Seeded = use.Seeded || line.Seeded || line.Shared
		// The way Seed went: by the fixtures' rows, or by the fixtures
		// themselves, as on its part of the shared database and in a line
		// of an older kit, which does not say.
		switch {
		case line.Shared:
			use.SeededByFixtures = true
		case line.Seeded && line.SeededFromRows:
			use.SeededFromRows = true
		case line.Seeded:
			use.SeededByFixtures = true
		}
		for table, counts := range line.Tables {
			if counts.Scans > 0 {
				scanned[table] = true
			}
			if counts.Inserted > 0 {
				inserted[table] = true
			}
			if counts.Updated > 0 || counts.Deleted > 0 {
				changed[table] = true
			}
		}
		for sequence := range line.Sequences {
			sequences[sequence] = true
		}
	}
	use.Scanned, use.Inserted, use.Changed, use.Sequences = sortedKeys(scanned), sortedKeys(inserted), sortedKeys(changed), sortedKeys(sequences)
	return use
}

// FoldUses makes a test's use of each of its databases from the lines of
// the databases it held, by their kind (UseLine.Kind): db from the lines
// of no kind, as FoldUse does, and dbs by kind; each nil where it held
// none. A line of a kind that is not among kinds says the test held a
// database no rule reads: the use of the unnamed database is then not
// known, so that the test runs for every changed migration and fixture of
// it, rather than for none.
func FoldUses(lines []UseLine, kinds []string) (db *DBUse, dbs map[string]*DBUse) {
	byKind := map[string][]UseLine{}
	stray := ""
	for _, line := range lines {
		if line.Kind != "" && !slices.Contains(kinds, line.Kind) {
			stray = first(stray, line.Kind)
			continue
		}
		byKind[line.Kind] = append(byKind[line.Kind], line)
	}
	db = FoldUse(byKind[""])
	if stray != "" {
		if db == nil {
			db = &DBUse{}
		}
		db.Unsure = fmt.Sprintf(strayUse+"%q, which the config's database.kinds does not name", stray)
	}
	for _, name := range kinds {
		if use := FoldUse(byKind[name]); use != nil {
			if dbs == nil {
				dbs = map[string]*DBUse{}
			}
			dbs[name] = use
		}
	}
	return db, dbs
}

// The most of the statements a kit may write (the kit protocol's limits):
// the bytes of one text, and the texts of one line with their bytes, as
// the kit wrote them; the texts of one test over all its lines, each once
// as the reader keeps it, with their bytes. A test whose statements are
// over one is one whose use is not known: no text is cut and no list is
// shortened, for a test judged by names that lack some would run for less
// than it used.
const (
	maxStatementBytes     = 32 << 10
	maxLineStatements     = 1000
	maxLineStatementBytes = 1 << 20
	maxTestStatements     = 2000
	maxTestStatementBytes = 2 << 20
)

// foldStatements returns the statements of a test's lines as the reader
// keeps them (maskStatement), each once, sorted, nil where there are none;
// or, with none, why they cannot stand for what the test sent: a text that
// does not read to its end, or more than the limits take.
func foldStatements(lines []UseLine) ([]string, string) {
	for _, line := range lines {
		size := 0
		for _, text := range line.Statements {
			if len(text) > maxStatementBytes {
				return nil, fmt.Sprintf("a statement the kit wrote for the database %s holds %d bytes, more than the %d one may", line.Database, len(text), maxStatementBytes)
			}
			size += len(text)
		}
		if len(line.Statements) > maxLineStatements {
			return nil, fmt.Sprintf("the kit wrote %d statements for the database %s, more than the %d a line may hold", len(line.Statements), line.Database, maxLineStatements)
		}
		if size > maxLineStatementBytes {
			return nil, fmt.Sprintf("the statements the kit wrote for the database %s hold %d bytes, more than the %d a line may", line.Database, size, maxLineStatementBytes)
		}
	}
	kept, size := map[string]bool{}, 0
	for _, line := range lines {
		for _, text := range line.Statements {
			masked, ok := maskStatement(text)
			if !ok {
				return nil, "a statement the kit wrote for the database " + line.Database + " does not read to its end"
			}
			if masked != "" && !kept[masked] {
				kept[masked] = true
				size += len(masked)
			}
		}
	}
	switch {
	case len(kept) > maxTestStatements:
		return nil, fmt.Sprintf("the test sent %d different statements, more than the %d a test may hold", len(kept), maxTestStatements)
	case size > maxTestStatementBytes:
		return nil, fmt.Sprintf("the test's different statements hold %d bytes, more than the %d a test may", size, maxTestStatementBytes)
	case len(kept) == 0:
		return nil, ""
	}
	return sortedKeys(kept), ""
}

// maskStatement returns a statement's text as the reader keeps it: its
// tokens one space apart, comments left out, a quoted name quoted again,
// and every constant, a string or a number, replaced by $0, whether or not
// the kit masked it. So no value the kit left in a text goes further than
// this, and texts that differ only in their spacing, their comments or the
// case of their unquoted words are one. It reports false for a text the scanner
// cannot read to its end; a text of no token is "".
func maskStatement(text string) (string, bool) {
	tokens, ok := scanSQL(text)
	if !ok {
		return "", false
	}
	parts := make([]string, len(tokens))
	for i, tok := range tokens {
		switch tok.kind {
		case tokString, tokNumber:
			parts[i] = "$0"
		case tokQuoted:
			parts[i] = `"` + strings.ReplaceAll(tok.text, `"`, `""`) + `"`
		default:
			parts[i] = tok.text
		}
	}
	return strings.Join(parts, " "), true
}

// dbGraph is the map's catalog and its tests' use, prepared for selection,
// with what the changed migrations make added to the names.
type dbGraph struct {
	// schema is the schema of an object named without one.
	schema string
	// relations, functions, types name each object's key by its name, with
	// its schema and, where no other schema has the name, without.
	relations, functions, types map[string]string
	// indexes names each index's table, as a key.
	indexes map[string]string
	// dependents are the objects that depend on each object; depends is
	// the same turned round, made when first asked for (dependsOn).
	dependents, depends map[string][]string
	// children are the tables whose foreign keys refer to each table.
	children map[string][]string
	// parents are children turned round, with lateChildren, made when first
	// asked for (parentsOf).
	parents map[string][]string
	// reads are, for each function, the relations its bodies name, and
	// dynamic whether a body runs text it builds (EXECUTE).
	reads   map[string][]string
	dynamic map[string]bool
	// walks says, for a function that reads the system catalogs or builds
	// its statements, what makes it one.
	walks map[string]string
	// digests are the digests of each function's bodies.
	digests map[string]string
	// users are the tests that used each object, with how; changers those
	// that updated, deleted or truncate rows of each table; writers those
	// that wrote rows of it in any way, with how; alterers those whose code
	// drops or alters each object.
	users    map[string]map[int]string
	changers map[string]map[int]bool
	writers  map[string]map[int]string
	alterers map[string]map[int]bool
	// named are the tests on the shared database, judged by what their
	// statements name (DBUse.shared); namers those among them that name
	// each object.
	named  map[int]bool
	namers map[string]map[int]bool
	// filled are the tables a changed file writes rows into, each with the
	// first such file.
	filled map[string]string
	// files are the changed files read, by path; touched the functions any
	// of them changes.
	files   map[string]*sqlFile
	touched map[string]bool
	// triggered are the tables a changed file hangs a trigger on whose
	// function is not known; opaque the functions a changed file makes with
	// a body that is not written as text.
	triggered, opaque map[string]bool
	// recorded are the objects of the map's catalog, without what the
	// changed files make.
	recorded map[string]bool
	// seeds are the objects Seed uses, each with the fixture and the way:
	// the tables the fixtures write, those their foreign keys lead to and
	// those the functions of their triggers name. seedChanges are the
	// tables whose rows a fixture updates or removes. seedUnknown says why
	// what Seed uses is not known, when it is not.
	seeds, seedChanges map[string]string
	seedUnknown        string
	// seedRoots are, for each object Seed uses, the tables whose writes by
	// a fixture reach it: the table a fixture writes, for itself and for
	// the tables its foreign keys lead to; for the relations the functions
	// below it name; and the table of a fixture's statement, with the
	// function it calls, for everything below that function. seedReads
	// says why what Seed writes is not known through its tables alone: a
	// statement of a fixture reads a relation other than its table, or
	// calls by its schema a function no name of the catalog or of a changed
	// file stands for.
	seedRoots map[string]map[string]bool
	seedReads string
	// hooked are the tables, and hookedTypes the domains, on which a
	// changed file hangs what runs when a row is written and the catalog's
	// edges cannot hold yet (sqlHook): each with why. computed are the
	// functions whose bodies touch a relation by a name they compute
	// (computedCalls).
	hooked, hookedTypes, computed map[string]string
	// bodies are the texts of each function's bodies (body); bodyNames
	// what effectsOf found they name, kept.
	bodies, bodyNames map[string][]string
	// lateDeps, lateChildren and lateTriggered are what declare missed of
	// a changed file because a file sorted after it makes the name (late):
	// the function of a trigger on a table (lateDeps, table to function, or
	// lateTriggered where the function is not known), a foreign key's
	// child. Seed's closure reads them beside the edges (effectsOf); every
	// other rule reads the graph as declare left it.
	lateDeps, lateChildren map[string][]string
	lateTriggered          map[string]bool
	// effects are what effectsOf found for each object, kept.
	effects map[string]seedEffects
}

// seedEffects are the objects Seed's writes reach through an object it
// uses, each with the table whose write reaches it; problem says why they
// are not known.
type seedEffects struct {
	objects map[string]string
	problem string
}

// FixtureSource is a Source that lists the fixture files of the tree under
// test (the files under Database.FixturesDir); ok is false when it could
// not.
// With a Source that is none, what Seed writes is not known.
type FixtureSource interface {
	Fixtures() (files []string, ok bool)
}

// FixtureDirSource is a Source that lists the files of the tree under test
// under one directory: the fixtures directory of a database
// (Database.FixturesDir, of the unnamed database or of a kind); ok is
// false when it could not, or dir is "". Where a Source is one, it lists
// the fixtures of every database; a FixtureSource alone lists only the
// unnamed database's.
type FixtureDirSource interface {
	FixturesIn(dir string) (files []string, ok bool)
}

// catalogWords are the relations and functions of the system catalogs
// through which a statement finds out what objects there are, or reads an
// object by a name it was handed.
var catalogWords = map[string]bool{
	"pg_class": true, "pg_attribute": true, "pg_attrdef": true, "pg_constraint": true, "pg_index": true, "pg_indexes": true,
	"pg_tables": true, "pg_views": true, "pg_matviews": true, "pg_namespace": true, "pg_proc": true, "pg_trigger": true,
	"pg_policy": true, "pg_policies": true, "pg_type": true, "pg_enum": true, "pg_depend": true, "pg_description": true,
	"pg_sequence": true, "pg_sequences": true, "pg_rewrite": true, "pg_inherits": true, "pg_default_acl": true,
	"pg_stat_user_tables": true, "pg_stat_all_tables": true, "pg_statio_user_tables": true, "pg_stat_user_indexes": true,
	"information_schema": true, "pg_get_constraintdef": true, "pg_get_indexdef": true, "pg_get_functiondef": true,
	"pg_get_expr": true, "pg_get_triggerdef": true, "pg_get_viewdef": true, "obj_description": true, "col_description": true,
	"has_table_privilege": true, "has_column_privilege": true, "has_function_privilege": true, "has_sequence_privilege": true,
	"pg_relation_size": true, "pg_total_relation_size": true, "pg_table_size": true, "pg_indexes_size": true,
	"pg_column_size": true, "regclass": true, "to_regclass": true, "regproc": true, "regprocedure": true, "regtype": true,
}

func key(kind, name string) string { return kind + " " + name }

// qualify gives a name without a schema the graph's default schema
// (Database.DefaultSchema of the config), where the repository keeps
// everything.
func (g *dbGraph) qualify(name string) string {
	if !strings.Contains(name, ".") {
		return g.schema + "." + name
	}
	return name
}

// addName enters an object's key under its full name and, unless another
// schema than the default took it, under its bare name.
func (g *dbGraph) addName(names map[string]string, name, k string) {
	if _, ok := names[name]; !ok {
		names[name] = k
	}
	bare := name[strings.IndexByte(name, '.')+1:]
	if _, ok := names[bare]; !ok || strings.HasPrefix(name, g.schema+".") {
		names[bare] = k
	}
}

// newDBGraph prepares the map's catalog and use. With byNames set, a test
// on the shared database is entered by what its statements name.
func newDBGraph(m *Map, byNames bool, schema string) *dbGraph {
	g := &dbGraph{
		schema:    schema,
		relations: map[string]string{}, functions: map[string]string{}, types: map[string]string{}, indexes: map[string]string{},
		dependents: map[string][]string{}, children: map[string][]string{}, reads: map[string][]string{}, dynamic: map[string]bool{},
		walks: map[string]string{}, digests: map[string]string{}, users: map[string]map[int]string{}, changers: map[string]map[int]bool{},
		files: map[string]*sqlFile{}, touched: map[string]bool{}, recorded: map[string]bool{}, triggered: map[string]bool{}, opaque: map[string]bool{},
		seeds: map[string]string{}, seedChanges: map[string]string{}, writers: map[string]map[int]string{}, filled: map[string]string{},
		named: map[int]bool{}, namers: map[string]map[int]bool{}, seedRoots: map[string]map[string]bool{},
		hooked: map[string]string{}, hookedTypes: map[string]string{}, computed: map[string]string{}, effects: map[string]seedEffects{},
		bodies: map[string][]string{}, bodyNames: map[string][]string{}, lateDeps: map[string][]string{}, lateChildren: map[string][]string{},
		lateTriggered: map[string]bool{}, alterers: map[string]map[int]bool{},
	}
	c := m.Catalog
	defer func() {
		for _, names := range []map[string]string{g.relations, g.functions, g.types} {
			for _, k := range names {
				g.recorded[k] = true
			}
		}
	}()
	for _, name := range c.Tables {
		g.addName(g.relations, name, key(KindTable, name))
	}
	for _, name := range c.Views {
		g.addName(g.relations, name, key(KindView, name))
	}
	for _, name := range c.Sequences {
		g.addName(g.relations, name, key(KindSequence, name))
	}
	for _, name := range c.Types {
		g.addName(g.types, name, key(KindType, name))
	}
	for name := range c.Functions {
		g.addName(g.functions, name, key(KindFunction, name))
	}
	for index, table := range c.Indexes {
		g.addName(g.indexes, index, g.relations[table])
	}
	for _, edge := range c.Depends {
		g.dependents[edge[1]] = append(g.dependents[edge[1]], edge[0])
	}
	for _, fk := range c.ForeignKeys {
		g.children[key(KindTable, fk[1])] = append(g.children[key(KindTable, fk[1])], key(KindTable, fk[0]))
	}
	for name, bodies := range c.Functions {
		fn := key(KindFunction, name)
		for _, body := range bodies {
			g.body(fn, body)
		}
		g.digests[fn] = bodiesDigest(bodies)
	}
	note := func(at int, k, how string) {
		if g.users[k] == nil {
			g.users[k] = map[int]string{}
		}
		if _, ok := g.users[k][at]; !ok {
			g.users[k][at] = how
		}
	}
	wrote := func(at int, k, how string) {
		if g.writers[k] == nil {
			g.writers[k] = map[int]string{}
		}
		if _, ok := g.writers[k][at]; !ok {
			g.writers[k][at] = how
		}
	}
	for at, t := range m.Tests {
		if byNames && t.DB.shared() {
			// The counts of a database of its own, if it held one beside
			// the shared one, are entered below as any test's.
			g.named[at] = true
			for _, k := range t.DB.Named {
				if g.namers[k] == nil {
					g.namers[k] = map[int]bool{}
				}
				g.namers[k][at] = true
			}
		} else if t.DB == nil || t.DB.Unsure != "" {
			continue
		}
		for _, table := range t.DB.Changed {
			note(at, key(KindTable, table), "updated or deleted its rows")
			g.change(at, key(KindTable, table))
			wrote(at, key(KindTable, table), "updated or deleted its rows")
		}
		for _, table := range t.DB.Inserted {
			note(at, key(KindTable, table), "inserted rows into it")
			wrote(at, key(KindTable, table), "inserted rows into it")
		}
		for _, table := range t.DB.Scanned {
			note(at, key(KindTable, table), "scanned it")
		}
		for _, sequence := range t.DB.Sequences {
			note(at, key(KindSequence, sequence), "read it")
		}
		for _, named := range t.DB.Named {
			note(at, named, "a statement of its code names it")
		}
		for _, named := range t.DB.Truncates {
			g.change(at, named)
			wrote(at, named, "a statement of its code truncates it")
		}
		for _, named := range t.DB.Alters {
			if g.alterers[named] == nil {
				g.alterers[named] = map[int]bool{}
			}
			g.alterers[named][at] = true
		}
	}
	return g
}

// body enters what a body of the function fn names: the function depends
// on it, and may read or write the relations among it.
func (g *dbGraph) body(fn, body string) {
	g.bodies[fn] = append(g.bodies[fn], body)
	tokens, ok := scanSQL(body)
	if !ok {
		g.dynamic[fn] = true
	}
	for i, tok := range tokens {
		if tok.is("execute") {
			g.dynamic[fn] = true
			g.walks[fn] = first(g.walks[fn], "builds its statements (EXECUTE)")
		}
		if tok.kind == tokWord && catalogWords[tok.text] {
			g.walks[fn] = first(g.walks[fn], "reads "+tok.text)
		}
		if computedCalls[tok.text] && tok.name() && i+1 < len(tokens) && tokens[i+1].punct("(") && !constantArgument(tokens[i+2:]) {
			g.computed[fn] = first(g.computed[fn], "calls "+tok.text+" with a name it computes")
		}
		for _, named := range g.namedBy(tokens, i) {
			if named == fn || contains(g.dependents[named], fn) {
				continue
			}
			g.dependents[named] = append(g.dependents[named], fn)
			if !strings.HasPrefix(named, KindFunction+" ") && !strings.HasPrefix(named, KindType+" ") {
				g.reads[fn] = append(g.reads[fn], named)
			}
		}
	}
	g.depends = nil
}

func (g *dbGraph) change(at int, table string) {
	if g.changers[table] == nil {
		g.changers[table] = map[int]bool{}
	}
	g.changers[table][at] = true
}

// namedBy returns the keys of the objects the token at i of SQL text may
// name: a relation, a type, an index's table, or, before an opening
// parenthesis, a function.
func (g *dbGraph) namedBy(tokens []sqlToken, i int) []string {
	tok := tokens[i]
	if !tok.name() {
		if tok.kind == tokString && identifierLike(tok.text) {
			// A name handed over as text: nextval('s'), 't'::regclass.
			if k, ok := g.relations[strings.ToLower(tok.text)]; ok {
				return []string{k}
			}
		}
		return nil
	}
	name := nameAt(tokens, i)
	var out []string
	if i+1 < len(tokens) && tokens[i+1].punct("(") {
		if k, ok := g.functions[name]; ok {
			out = append(out, k)
		}
	}
	if k, ok := g.relations[name]; ok {
		out = append(out, k)
	}
	if k, ok := g.types[name]; ok {
		out = append(out, k)
	}
	if k, ok := g.indexes[name]; ok && k != "" {
		out = append(out, k)
	}
	return out
}

// nameAt returns the name that ends with the token at i, with its schema if
// it has one.
func nameAt(tokens []sqlToken, i int) string {
	if i >= 2 && tokens[i-1].punct(".") && tokens[i-2].name() {
		return tokens[i-2].text + "." + tokens[i].text
	}
	return tokens[i].text
}

// mentionedBy is namedBy where a function may also be named without an
// opening parenthesis: DROP FUNCTION f, or SUBTYPE_DIFF = f of a range type.
func (g *dbGraph) mentionedBy(tokens []sqlToken, i int) []string {
	out := g.namedBy(tokens, i)
	if !tokens[i].name() {
		return out
	}
	if k, ok := g.functions[nameAt(tokens, i)]; ok && !contains(out, k) {
		out = append(out, k)
	}
	return out
}

// goesWith returns an object and the tables whose DROP takes it along: the
// one that owns a sequence, and the one a partition is of. What refers to the
// object is in the way of those too.
func (g *dbGraph) goesWith(object string) []string {
	out := []string{object}
	for i := 0; i < len(out); i++ {
		if kind := kindOf(out[i]); kind != KindTable && kind != KindSequence {
			continue
		}
		for _, owner := range slices.Sorted(slices.Values(g.dependsOn()[out[i]])) {
			if kindOf(owner) == KindTable && !contains(out, owner) {
				out = append(out, owner)
			}
		}
	}
	return out
}

func identifierLike(text string) bool {
	if text == "" || len(text) > 130 {
		return false
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		digit := i > 0 && c >= '0' && c <= '9'
		if !wordStart(c) && c != '.' && !digit {
			return false
		}
	}
	return true
}

// declare enters what a changed file makes: the names later statements,
// of this file or another, are read against.
func (g *dbGraph) declare(f *sqlFile) {
	for _, made := range f.made {
		switch made.class {
		case classRelation:
			g.addName(g.relations, g.qualify(made.name), key(made.kind, g.qualify(made.name)))
		case classFunction:
			g.addName(g.functions, g.qualify(made.name), key(KindFunction, g.qualify(made.name)))
		case classType:
			g.addName(g.types, g.qualify(made.name), key(KindType, g.qualify(made.name)))
		}
	}
	for _, made := range f.made {
		if made.class == classIndex {
			if table, ok := g.relations[made.table]; ok {
				g.addName(g.indexes, g.qualify(made.name), table)
			}
		}
	}
	for _, fk := range f.fks {
		child, ok1 := g.relations[fk[0]]
		parent, ok2 := g.relations[fk[1]]
		if ok1 && ok2 {
			g.children[parent] = append(g.children[parent], child)
		}
	}
	for _, ref := range f.refs {
		if ref.class == classFunction && ref.role == roleTouch {
			if fn, ok := g.functions[ref.name]; ok {
				g.touched[fn] = true
			}
		}
	}
	// What the functions and triggers it makes hang on what: a body that is
	// written as text is read as the catalog's are.
	for _, made := range f.made {
		if made.class != classFunction {
			continue
		}
		fn := g.functions[g.qualify(made.name)]
		if made.opaque {
			g.opaque[fn] = true
			continue
		}
		g.body(fn, made.body)
	}
	for _, trigger := range f.triggers {
		table, ok := g.relations[trigger.table]
		if !ok {
			continue
		}
		fn, ok := g.functions[trigger.function]
		if !ok {
			g.triggered[table] = true
			continue
		}
		if !contains(g.dependents[fn], table) {
			g.dependents[fn] = append(g.dependents[fn], table)
			g.depends = nil
		}
	}
}

// resolve returns the key of the object a statement's name stands for.
func (g *dbGraph) resolve(class byte, name string) (string, bool) {
	var k string
	var ok bool
	switch class {
	case classRelation:
		k, ok = g.relations[name]
	case classIndex:
		k, ok = g.indexes[name]
	case classFunction:
		k, ok = g.functions[name]
	case classType:
		k, ok = g.types[name]
	}
	return k, ok && k != ""
}

// below returns start and every object reachable from it along edges,
// each with the object it was reached from.
func below(start string, edges map[string][]string) (order []string, from map[string]string) {
	from = map[string]string{start: ""}
	order = []string{start}
	for i := 0; i < len(order); i++ {
		next := append([]string(nil), edges[order[i]]...)
		sort.Strings(next)
		for _, n := range next {
			if _, seen := from[n]; !seen {
				from[n] = order[i]
				order = append(order, n)
			}
		}
	}
	return order, from
}

// dbState is the part of a selection that reads the migrations and
// fixtures of one database.
type dbState struct {
	// in is the selection's input as the database's: its map and its
	// config (Map.database, Config.forDatabase).
	in    Input
	graph *dbGraph
	// usable is false for a map without a catalog.
	usable bool
	// embedded, roles and migrate are the places of the three functions,
	// each empty in a map that does not hold it; files is true for a map
	// that holds all three: one whose tests make their databases from the
	// files.
	embedded, roles, migrate []int
	files                    bool
	// exclusive is true where the config's FilesMap says its functions are
	// the only ways a test reads or applies the embedded files
	// (FilesMap.Exclusive): the map is read as one of the shared database,
	// files is false, and yet these rules stand for a file's every reach. In a
	// map without a catalog it is true only where that says that no test held
	// the database (Map.unused).
	exclusive bool
	// rowsSeeded is true when a test of the map seeds its database by the
	// fixtures' rows alone (DBUse.fromRows): only then may one such test
	// answer for Seed (seedsOf).
	rowsSeeded bool
}

// db prepares the selection's reading of the migrations and fixtures of
// one database, "" the unnamed one: the graph, and what every changed
// migration and fixture of it makes.
func (s *selection) db(name string) *dbState {
	if d := s.dbs[name]; d != nil {
		return d
	}
	if s.dbs == nil {
		s.dbs = map[string]*dbState{}
	}
	in := s.in
	in.Map, in.Config = s.in.Map.database(name), s.in.Config.forDatabase(name)
	d := &dbState{in: in}
	s.dbs[name] = d
	m := in.Map
	d.files = true
	if fm := in.Config.Database.FilesMap; fm != nil {
		for key, places := range map[string]*[]int{fm.EmbeddedOpen: &d.embedded, fm.EmbeddedRoles: &d.roles, fm.Migrate: &d.migrate} {
			if at, ok := s.ix.place[key]; ok {
				*places = []int{at}
			} else {
				d.files = false
			}
		}
		if fm.Exclusive {
			d.files, d.exclusive = false, true
		}
	} else {
		d.files = false
	}
	if m.Catalog == nil {
		d.files, d.exclusive = false, s.in.Map.unused(s.in.Config, name)
		return d
	}
	d.usable = true
	g := newDBGraph(m, !d.files, in.Config.schema())
	d.graph = g
	var files []string
	// The files that landed after the map's commit are read with those of
	// the change (Input.Since): a table one of them made is known to a
	// file of the change, and the stale rule asks what each of them reached.
	for _, c := range append(append([]Change(nil), in.Changes...), in.Since...) {
		if kind := in.Config.dbKind(c.Path); (kind == "migration" || kind == "fixture") && g.files[c.Path] == nil {
			f := &sqlFile{}
			for _, src := range append(s.former(c.Path), in.Source.New(c.Path)) {
				if src == nil {
					continue
				}
				one := readSQLFile(src)
				f.refs = append(f.refs, one.refs...)
				f.made = append(f.made, one.made...)
				f.fks = append(f.fks, one.fks...)
				f.triggers = append(f.triggers, one.triggers...)
				f.writes = append(f.writes, one.writes...)
				f.hooks = append(f.hooks, one.hooks...)
				f.refers = append(f.refers, one.refers...)
				f.global, f.full, f.unknown = first(f.global, one.global), first(f.full, one.full), first(f.unknown, one.unknown)
			}
			g.files[c.Path] = f
			files = append(files, c.Path)
		}
	}
	sort.Strings(files)
	for _, file := range files {
		g.declare(g.files[file])
	}
	// What a file hangs on a table or a domain is read once every file is
	// declared: the function or the sequence it names may be one that a
	// file of the change makes. The domains first: a table's column may be
	// of one.
	for _, class := range []byte{classType, classRelation} {
		for _, file := range files {
			for _, h := range g.files[file].hooks {
				if h.class == class {
					g.hook(file, h)
				}
			}
		}
	}
	g.late(files)
	for _, file := range files {
		for _, ref := range g.files[file].refs {
			if ref.role != roleWrite || !fills(ref.what) {
				continue
			}
			if table, ok := g.resolve(ref.class, ref.name); ok && g.filled[table] == "" {
				g.filled[table] = file
			}
		}
	}
	g.seed(in)
	for _, t := range m.Tests {
		d.rowsSeeded = d.rowsSeeded || t.DB.fromRows()
	}
	return d
}

// late reads again, once every file is declared, what declare read of each
// file against the names as they stood when the file came: a trigger or a
// foreign key may name a table or a function that a file sorted after its
// own makes (the files are in path order, a context's migrations apply in
// the order of their versions). What it finds beside declare's edges is
// kept apart (lateDeps, lateChildren, lateTriggered) for Seed's closure
// (effectsOf), so that every other rule reads the graph as before. The
// bodies are read again where the closure comes to them (namedIn).
func (g *dbGraph) late(files []string) {
	deps := g.dependsOn()
	add := func(edges map[string][]string, from, to string) {
		if !contains(edges[from], to) {
			edges[from] = append(edges[from], to)
		}
	}
	for _, file := range files {
		f := g.files[file]
		for _, fk := range f.fks {
			child, ok1 := g.relations[fk[0]]
			parent, ok2 := g.relations[fk[1]]
			if ok1 && ok2 && !contains(g.children[parent], child) {
				add(g.lateChildren, parent, child)
			}
		}
		for _, trigger := range f.triggers {
			table, ok := g.relations[trigger.table]
			if !ok {
				continue
			}
			fn, ok := g.functions[trigger.function]
			switch {
			case !ok:
				g.lateTriggered[table] = true
			case !contains(deps[table], fn):
				add(g.lateDeps, table, fn)
			}
		}
	}
}

// namedIn returns what the bodies of a function name, read against every
// name the catalog and the changed files give: body read a changed file's
// body when its file was declared, before the files sorted after it made
// what it may call.
func (g *dbGraph) namedIn(fn string) []string {
	if named, ok := g.bodyNames[fn]; ok {
		return named
	}
	named := []string{}
	for _, body := range g.bodies[fn] {
		tokens, _ := scanSQL(body)
		for i := range tokens {
			for _, k := range g.namedBy(tokens, i) {
				if k != fn && !contains(named, k) {
					named = append(named, k)
				}
			}
		}
	}
	sort.Strings(named)
	g.bodyNames[fn] = named
	return named
}

// seedDeps returns what an object depends on for Seed's closure: its edges,
// what late found declare missed, and what its bodies name.
func (g *dbGraph) seedDeps(k string) []string {
	out := append(append([]string(nil), g.dependsOn()[k]...), g.lateDeps[k]...)
	if kindOf(k) == KindFunction {
		out = append(out, g.namedIn(k)...)
	}
	return out
}

// hook notes what a changed file hangs on a table or a domain that runs
// when a row is written (sqlHook), where the names say it may touch what the
// graph cannot follow: a function of the database's own, a relation named
// in a string (nextval('s')), a relation by a computed name, a column of a
// domain whose check calls a function, the defaults LIKE copies. A call
// that names no function of the database is one of the system's, which
// writes a relation of the database only through a name handed to it: a
// computed call or a string, each its own hook.
func (g *dbGraph) hook(file string, h sqlHook) {
	object, ok := g.resolve(h.class, h.name)
	if !ok {
		return
	}
	why := ""
	note := func(what string) { why = first(why, file+" ("+h.what+" "+h.name+") "+what) }
	if h.like {
		note("copies what another table hangs on its rows (LIKE)")
	}
	if h.computed != "" {
		note("calls " + h.computed + " with a name it computes")
	}
	for _, name := range h.calls {
		if fn, ok := g.functions[name]; ok {
			note("calls the " + fn)
		}
	}
	for _, text := range h.literals {
		if relation, ok := g.relations[strings.ToLower(text)]; ok && relation != "" {
			note("names the " + relation + " in a string")
		}
	}
	if h.class == classRelation {
		for _, name := range h.names {
			typ, ok := g.types[name]
			if !ok {
				continue
			}
			if g.hookedTypes[typ] != "" {
				note("gives a column the " + typ + ", whose check a file of the change sets")
				continue
			}
			order, _ := below(typ, g.dependsOn())
			for _, k := range order {
				if strings.HasPrefix(k, KindFunction+" ") {
					note("gives a column the " + typ + ", whose check calls the " + k)
					break
				}
			}
		}
	}
	if why == "" {
		return
	}
	if h.class == classType {
		g.hookedTypes[object] = first(g.hookedTypes[object], why)
		return
	}
	g.hooked[object] = first(g.hooked[object], why)
}

// fills reports whether a statement that writes rows can leave a row that
// refers to another: an insert or an update, not a delete or a truncate.
func fills(what string) bool {
	return what == "INSERT INTO" || what == "UPDATE"
}

// keyFromBefore reports whether a new foreign key of the file that refers
// to parent belongs to a table the file does not make itself.
func (f *sqlFile) keyFromBefore(g *dbGraph, parent string) bool {
	made := map[string]bool{}
	for _, m := range f.made {
		if m.kind == KindTable {
			made[g.qualify(m.name)] = true
		}
	}
	for _, fk := range f.fks {
		if to, ok := g.resolve(classRelation, fk[1]); ok && to == parent && !made[g.qualify(fk[0])] {
			return true
		}
	}
	return false
}

// seed reads what Seed uses from the fixtures of the tree under test, each
// as it was before the change: a fixture the change adds is left out, one
// it changes or removes is read as the map's commit has it.
func (g *dbGraph) seed(in Input) {
	var listed []string
	var ok bool
	switch lister := in.Source.(type) {
	case FixtureDirSource:
		listed, ok = lister.FixturesIn(in.Config.Database.FixturesDir)
	case FixtureSource:
		if in.Config.dbName != "" {
			g.seedUnknown = "the fixtures of the database kind " + in.Config.dbName + " are not listed"
			return
		}
		listed, ok = lister.Fixtures()
	default:
		g.seedUnknown = "the fixtures of the tree under test are not listed"
		return
	}
	if !ok {
		g.seedUnknown = "the fixtures of the tree under test could not be listed"
		return
	}
	before := map[string]bool{}
	for _, file := range listed {
		if in.Config.dbKind(file) == "fixture" {
			before[file] = true
		}
	}
	changed := map[string]bool{}
	for _, c := range in.Changes {
		if in.Config.dbKind(c.Path) != "fixture" {
			continue
		}
		changed[c.Path] = true
		before[c.Path] = c.Status != 'A'
	}
	files := make([]string, 0, len(before))
	for file, was := range before {
		if was {
			files = append(files, file)
		}
	}
	sort.Strings(files)
	parents, lateParents := map[string][]string{}, map[string][]string{}
	for parent, children := range g.children {
		for _, child := range children {
			parents[child] = append(parents[child], parent)
		}
	}
	// The keys declare missed (late) root Seed's closure alone: what Seed
	// uses (seeds) is as before.
	for parent, children := range g.lateChildren {
		for _, child := range children {
			lateParents[child] = append(lateParents[child], parent)
		}
	}
	note := func(object, how string) {
		if g.seeds[object] == "" {
			g.seeds[object] = how
		}
	}
	root := func(object, table string) {
		if g.seedRoots[object] == nil {
			g.seedRoots[object] = map[string]bool{}
		}
		g.seedRoots[object][table] = true
	}
	for _, file := range files {
		src := in.Source.New(file)
		if changed[file] {
			src = in.Source.Old(file)
		}
		if src == nil {
			g.seedUnknown = first(g.seedUnknown, file+" could not be read")
			continue
		}
		f := readSQLFile(src)
		if problem := first(first(f.unknown, f.global), f.full); problem != "" {
			g.seedUnknown = first(g.seedUnknown, file+": "+problem+" is not understood")
			continue
		}
		for _, ref := range f.refs {
			object, ok := g.resolve(ref.class, ref.name)
			if !ok {
				if ref.role != roleCall {
					g.seedUnknown = first(g.seedUnknown, file+" names "+ref.name+" ("+ref.what+"), which neither the map's catalog nor a changed migration makes")
				}
				continue
			}
			switch ref.role {
			case roleTouch:
				note(object, file+" writes it")
				root(object, object)
				for _, parent := range parents[object] {
					note(parent, file+" writes the "+object+", whose foreign key leads to it")
					root(parent, object)
				}
				for _, parent := range lateParents[object] {
					root(parent, object)
				}
			case roleRows:
				if g.seedChanges[object] == "" {
					g.seedChanges[object] = file
				}
			case roleWrite, roleCall:
				order, _ := below(object, g.dependsOn())
				for _, fn := range order {
					if !strings.HasPrefix(fn, KindFunction+" ") {
						continue
					}
					if g.opaque[fn] || g.dynamic[fn] {
						g.seedUnknown = first(g.seedUnknown, file+" runs the "+fn+" ("+ref.what+" "+ref.name+"), which builds its statements or has a body that is not read")
						continue
					}
					for _, relation := range g.reads[fn] {
						note(relation, file+" writes the "+object+", which runs the "+fn+" that names it")
						root(relation, object)
					}
				}
			case roleArgument:
				g.seedUnknown = first(g.seedUnknown, file+" hands "+ref.name+" to the function "+ref.by)
			}
		}
		// A statement's call writes what it returns into the statement's
		// table: what the function reads decides the rows of that table.
		// A statement that reads a relation other than its table writes
		// rows that relation decides, which no root here follows.
		for _, w := range f.writes {
			if len(w.reads) > 0 {
				g.seedReads = first(g.seedReads, file+" reads "+w.reads[0]+" in a statement that writes "+w.target+" ("+w.what+")")
			}
			target, ok := g.resolve(classRelation, w.target)
			if !ok {
				continue
			}
			for _, name := range w.calls {
				fn, ok := g.functions[name]
				if !ok {
					// A call by its schema that names no function is no
					// call of the system's (pg_catalog): the catalog holds
					// every function of every other schema.
					if schema, _, qualified := strings.Cut(name, "."); qualified && schema != "pg_catalog" && schema != "information_schema" {
						g.seedReads = first(g.seedReads, file+" calls "+name+", which neither the map's catalog nor a changed migration makes, in a statement that writes "+w.target+" ("+w.what+")")
					}
					continue
				}
				for _, object := range g.seedBelow(fn) {
					root(object, target)
					root(object, fn)
				}
			}
		}
	}
}

// seedBelow returns start and every object below it on the edges of Seed's
// closure (seedDeps).
func (g *dbGraph) seedBelow(start string) []string {
	order := []string{start}
	seen := map[string]bool{start: true}
	for i := 0; i < len(order); i++ {
		next := g.seedDeps(order[i])
		sort.Strings(next)
		for _, k := range next {
			if !seen[k] {
				seen[k] = true
				order = append(order, k)
			}
		}
	}
	return order
}

// effectsOf returns what Seed's writes reach through an object Seed uses:
// from each table whose write reaches the object (seedRoots), and from the
// object itself, the closure of what a write there runs and changes, on the
// graph of the catalog and of the changed files together. Over-reach costs
// a test; under-reach would let a row Seed writes differently reach a test
// unseen, so wherever the graph cannot follow, the answer is a problem:
//
//   - a relation is in it; a trigger of it whose function is not known, or
//     what a changed file hangs on it (hooked), is a problem. What it
//     depends on is followed (the functions of its triggers, defaults,
//     checks and indexes, its columns' types, a parent table), and so are
//     the tables whose foreign keys lead to it, for a function or a key's
//     action may update or remove its rows. Of the relations that depend on
//     it, a sequence (an owned or identity one: the edge points from the
//     sequence) is in it, a table (a partition or an inheriting child,
//     where Seed's rows land) is followed as a relation, and a view is in
//     it with the relations that depend on it in turn, but not what else it
//     reads: Seed does not write through a view it only reads;
//   - a function: one that builds its statements, whose body is not read,
//     that reads the catalogs or computes a relation's name is a problem;
//     every object it depends on is followed (a body of the SQL standard
//     has no text in the catalog, only its edges), and every object its
//     bodies name, read against every name of the catalog and the changed
//     files (namedIn);
//   - a type: one whose check a changed file sets with a call is a
//     problem; what it depends on is followed (a domain's check);
//   - a sequence is in it;
//   - a fixture's statement that reads a relation other than its table, or
//     calls by its schema what no name stands for (seedReads), makes every
//     answer a problem.
//
// The edges of a changed file are read once every file is declared (late,
// namedIn): a trigger, a key or a body may name what a file sorted after
// its own makes.
func (g *dbGraph) effectsOf(object string) seedEffects {
	if e, ok := g.effects[object]; ok {
		return e
	}
	e := g.closure(object)
	g.effects[object] = e
	return e
}

func (g *dbGraph) closure(object string) seedEffects {
	if g.seedReads != "" {
		return seedEffects{problem: g.seedReads}
	}
	objects := map[string]string{}
	expanded := map[string]bool{}
	viewed := map[string]bool{}
	// The tables Seed writes first, each object found through the first
	// that reaches it: the object itself last where Seed writes none of its
	// rows (a table its keys lead to, one a function reads).
	var roots []string
	for root := range g.seedRoots[object] {
		if root != object {
			roots = append(roots, root)
		}
	}
	sort.Strings(roots)
	if g.seedRoots[object][object] {
		roots = append([]string{object}, roots...)
	} else {
		roots = append(roots, object)
	}
	for _, root := range roots {
		work := []string{root}
		add := func(k string) {
			if _, ok := objects[k]; !ok {
				objects[k] = root
			}
		}
		// dependents adds what depends on a relation: its sequences, its
		// partitions and children to follow, its views with theirs.
		var dependents func(k string)
		dependents = func(k string) {
			next := append([]string(nil), g.dependents[k]...)
			sort.Strings(next)
			for _, dep := range next {
				switch kindOf(dep) {
				case KindSequence:
					add(dep)
				case KindTable:
					work = append(work, dep)
				case KindView:
					add(dep)
					if !viewed[dep] {
						viewed[dep] = true
						dependents(dep)
					}
				}
			}
		}
		for len(work) > 0 {
			k := work[0]
			work = work[1:]
			if expanded[k] {
				continue
			}
			expanded[k] = true
			add(k)
			switch kindOf(k) {
			case KindFunction:
				switch {
				case g.opaque[k]:
					return seedEffects{problem: "the " + k + ", which Seed's writes of the " + root + " run, has a body a changed file writes in a form that is not read"}
				case g.dynamic[k]:
					return seedEffects{problem: "the " + k + ", which Seed's writes of the " + root + " run, runs statements it builds"}
				case g.walks[k] != "":
					return seedEffects{problem: "the " + k + ", which Seed's writes of the " + root + " run, " + g.walks[k]}
				case g.computed[k] != "":
					return seedEffects{problem: "the " + k + ", which Seed's writes of the " + root + " run, " + g.computed[k]}
				}
				work = append(work, g.seedDeps(k)...)
				work = append(work, g.reads[k]...)
			case KindType:
				if why := g.hookedTypes[k]; why != "" {
					return seedEffects{problem: "the " + k + ", a type of what Seed's writes of the " + root + " reach: " + why}
				}
				work = append(work, g.seedDeps(k)...)
			case KindSequence:
			default:
				switch {
				case g.triggered[k] || g.lateTriggered[k]:
					return seedEffects{problem: "a trigger of the " + k + ", which Seed's writes of the " + root + " reach, runs a function that is not known"}
				case g.hooked[k] != "":
					return seedEffects{problem: "the " + k + ", which Seed's writes of the " + root + " reach: " + g.hooked[k]}
				}
				work = append(work, g.seedDeps(k)...)
				work = append(work, g.children[k]...)
				work = append(work, g.lateChildren[k]...)
				dependents(k)
			}
		}
	}
	return seedEffects{objects: objects}
}

// kindOf returns the kind of an object's key.
func kindOf(k string) string {
	kind, _, _ := strings.Cut(k, " ")
	return kind
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// dbChange applies the rules of a changed migration, fixture or roles file
// and reports whether it reached a test. handled is true only in a map
// whose tests make their databases from the files (dbState.files), or one
// whose config says the filesMap functions are the only readers of the
// embedded files (dbState.exclusive): there these rules stand for the
// file's every reach. For any other file handled is false, and for any
// other map: the caller then reads the file by its other rules as well
// (who opened it, who embeds it), as it did before these rules were
// applied to such a map.
//
// The file is read as its database's (Config.dbOf): against that
// database's catalog, for the tests by what they used of it.
func (s *selection) dbChange(c Change, plan *Plan) (reached, handled bool) {
	kind := s.in.Config.dbKind(c.Path)
	if kind == "" {
		return false, false
	}
	database := s.in.Config.dbOf(c.Path)
	d := s.db(database)
	m, cfg := d.in.Map, d.in.Config
	did := map[byte]string{'A': "was added", 'D': "was removed", 'M': "changed"}[c.Status]
	if !d.usable {
		// No catalog: no test of the recording took a database of its own,
		// so nothing says what a test on the shared database names. Each of
		// them holds every migration, and every fixture where it seeds.
		for at, t := range m.Tests {
			if t.DB != nil && (kind != "fixture" || t.DB.Seeded) {
				reached = s.pick(at, s.unsure("holds a database, and "+c.Path+" "+did+": the map holds no catalog to read what its statements name against, so what it uses is not known")) || reached
			}
			// The recording may have been made with a config that did not name
			// the kind yet.
			if use := s.in.Map.Tests[at].DB; database != "" && use != nil && strings.HasPrefix(use.Unsure, strayUse) {
				reached = s.pick(at, s.unsure("may hold a database of the kind "+database+" ("+use.Unsure+"), and "+c.Path+" "+did)) || reached
			}
		}
		if !d.exclusive {
			return reached, false
		}
	}
	handled = d.files || d.exclusive

	// What the kit cannot stand in for: the test read the embedded files,
	// or applied migrations itself. Its own code read the files, before its
	// Seed as well as after: such a test is none that comes to Seed as it
	// was recorded to, and no stand-in for it (resolveSeeds), as a test a
	// rule of the code picks is none.
	inDB := s.inDB
	s.inDB = false
	// The marks say the function by its key: "<file> <function>" for the
	// readers, "<package> <function>" for the migrator.
	if fm := cfg.Database.FilesMap; fm != nil && kind == "migration" {
		reached = s.pickFuncs(d.embedded, func(string) string {
			return "read the embedded migrations (" + show(fm.EmbeddedOpen) + "), where " + c.Path + " " + did
		}) || reached
		file, fn := splitKey(fm.Migrate)
		reached = s.pickFuncs(d.migrate, func(string) string {
			return "applied migrations itself (" + path.Dir(file) + " " + fn + "), and " + c.Path + " " + did
		}) || reached
	}
	if fm := cfg.Database.FilesMap; fm != nil && kind == "roles" {
		reached = s.pickFuncs(d.roles, func(string) string {
			return "read the embedded roles (" + show(fm.EmbeddedRoles) + "), and " + c.Path + " " + did
		}) || reached
	}
	// The test opened, itself, a directory above the file's: a file in a
	// directory that is new (the first migration of a context) is found by
	// who lists the tree. The caller has picked who opened the file or its
	// own directory.
	if c.Status != 'M' {
		for dir := path.Dir(path.Dir(c.Path)); dir != "." && dir != "/"; dir = path.Dir(dir) {
			for _, at := range s.ix.readers[dir+"/"] {
				reached = s.pick(at, s.ix.opened(at, dir+"/")+", under which "+c.Path+" "+did) || reached
			}
		}
	}
	if !d.usable {
		// The holder of a package may have made a database that no test held.
		// Where the file does not apply, each test of the package fails with
		// its holder: the cheapest shows it.
		for _, h := range s.in.Map.Holders {
			read := slices.ContainsFunc(slices.Concat(d.embedded, d.roles, d.migrate), func(f int) bool { return slices.Contains(h.Executed, f) })
			if at := s.cheapest(s.testsIn(h.Package)); at >= 0 && (read || h.Version != HolderVersion) {
				reached = s.pick(at, "the cheapest test of "+h.Package+", whose holder may make a database of it, and "+c.Path+" "+did) || reached
			}
		}
		s.note(c.Path + " " + did + ": the map holds the catalog of another database and not of its own, so no test of the recording held that, and only the functions of filesMap read its files (exclusive): it runs no test for embedding it")
	}
	s.inDB = inDB
	if !d.usable {
		return reached, handled
	}
	holds := func(t Test) bool {
		return t.DB != nil && (kind != "fixture" || t.DB.Seeded)
	}
	every := func(why string) {
		for at, t := range m.Tests {
			if holds(t) {
				reached = s.pick(at, why) || reached
			}
		}
	}
	for at, t := range m.Tests {
		if holds(t) && t.DB.Unsure != "" && !d.graph.named[at] {
			reached = s.pick(at, s.unsure("what it used of its database is not known ("+t.DB.Unsure+"), and "+c.Path+" "+did)) || reached
		}
	}
	// cheapest returns the cheapest among the tests that the file applies
	// to, passed when recorded and is in the tree under test; -1 for none.
	cheapest := func(among []int) int {
		best := -1
		for _, at := range among {
			t := m.Tests[at]
			if holds(t) && t.Passed && s.head[t.ID()] && (best < 0 || t.Millis < m.Tests[best].Millis) {
				best = at
			}
		}
		s.standsForOthers(best)
		return best
	}
	// stands returns the tests that answer for what the setup does alike
	// for every test: the cheapest. In a map of the shared database, one of
	// each way a test comes by its database, its part of the shared one and
	// a database of its own, for the kit sets the two up
	// differently; seeded asks for tests that seed.
	stands := func(seeded bool) []int {
		var own, pair []int
		for at, t := range m.Tests {
			switch {
			case t.DB == nil || seeded && !t.DB.Seeded:
			case !d.files && strings.HasPrefix(t.DB.Unsure, sharedUse):
				pair = append(pair, at)
			default:
				own = append(own, at)
			}
		}
		var out []int
		for _, among := range [][]int{own, pair} {
			if at := cheapest(among); at >= 0 {
				out = append(out, at)
			}
		}
		return out
	}
	// Seed is a use of every test that seeds its database. In a map of
	// the shared database it does the same for each of them, on rows no
	// test of the module tells apart: there the cheapest of each way
	// answers for it, and a test runs for the table when it names or used
	// it.
	seeds := func(why string) {
		if kind != "migration" {
			return
		}
		if !d.files {
			for _, at := range stands(true) {
				reached = s.pick(at, "the cheapest test that seeds its database as it does: Seed does the same for every such test of the module, and "+why) || reached
			}
			return
		}
		for at, t := range m.Tests {
			if t.DB != nil && t.DB.Seeded {
				reached = s.pick(at, "seeds its database, and "+why) || reached
			}
		}
	}
	// seedsOf is seeds for an object Seed uses, which a migration reaches.
	// Seed writes the same rows into every test that seeds its database by
	// the fixtures' rows alone (DBUse.fromRows; the kit's Seed): whether
	// Seed still runs is answered by the cheapest of them
	// (seedCall), and whether the rows it writes changed by what they reach
	// (effectsOf): such a test runs where it used one of those. A test that
	// seeds otherwise runs as before, and so does every one where those
	// rows are not known.
	seedsOf := func(object, why string) {
		if kind != "migration" || !d.files || !d.rowsSeeded || d.graph.seedUnknown != "" {
			seeds(why)
			return
		}
		effects := d.graph.effectsOf(object)
		if effects.problem != "" {
			s.seedNote(plan, c.Path+": Seed is not answered by a stand-in: "+effects.problem)
			seeds(why)
			return
		}
		objects := make([]string, 0, len(effects.objects))
		for k := range effects.objects {
			objects = append(objects, k)
		}
		sort.Strings(objects)
		// used are the tests that seed so and used what Seed's writes
		// reach, each with why; they run, by that reason where a stand-in
		// answers for the rest, as before where none does (resolveSeeds).
		used := map[int]string{}
		for _, k := range objects {
			users := d.graph.users[k]
			tests := make([]int, 0, len(users))
			for at := range users {
				tests = append(tests, at)
			}
			sort.Ints(tests)
			for _, at := range tests {
				if _, ok := used[at]; ok || !m.Tests[at].DB.fromRows() {
					continue
				}
				via := "which Seed's writes of the " + effects.objects[k] + " reach"
				if root := effects.objects[k]; root == object && !d.graph.seedRoots[object][object] {
					// Seed uses the object and writes no row of it: a
					// table its keys lead to, one a function reads.
					via = "which the " + object + " that Seed uses reaches"
					if k == object {
						via = "which Seed uses"
					}
				}
				used[at] = "seeds its database by the fixtures' rows, and used the " + k + " (" + users[at] + "), " + via + ", and " + why
			}
		}
		call := seedCall{database: database, file: c.Path, did: did, why: why, used: map[int]string{}, objects: objects}
		for at, t := range m.Tests {
			switch {
			case t.DB == nil || !t.DB.Seeded:
			case !t.DB.fromRows():
				reached = s.pick(at, "seeds its database, and "+why) || reached
			case !s.head[t.ID()]:
			case used[at] != "":
				call.used[at] = used[at]
			default:
				call.left = append(call.left, at)
			}
		}
		if len(call.left)+len(call.used) > 0 {
			s.seedCalls = append(s.seedCalls, call)
			reached = true
		}
	}
	// Code that walks the catalog reaches what no recording saw.
	walked := func(why string) {
		for at, t := range m.Tests {
			if holds(t) && t.DB.Catalog != "" {
				reached = s.pick(at, t.DB.Catalog+": it can reach every object there is, and "+c.Path+" "+why) || reached
			}
		}
	}
	if kind == "migration" {
		walked(did)
	}
	if kind == "roles" {
		every("holds a database, and " + c.Path + " " + did + ": the roles every session signs in as")
		return reached, handled
	}

	f := d.graph.files[c.Path]
	if f == nil {
		// A file the selection was not given as a change: never read.
		f = &sqlFile{unknown: "the file, which was not read,"}
	}
	applied := map[string]string{"migration": "holds a database made from the migrations", "fixture": "seeded its database with the fixtures"}[kind]
	switch {
	case f.full != "":
		plan.Full = append(plan.Full, c.Path+" "+did+": "+f.full)
		return true, handled
	case f.unknown != "":
		every(applied + ", and " + c.Path + " " + did + ": " + f.unknown + " is not understood, so what it touches is not known")
		return reached, handled
	case f.global != "":
		every(applied + ", and " + c.Path + " " + did + ": " + f.global)
		return reached, handled
	}
	if d.graph.seedUnknown != "" {
		seeds("what the fixtures write is not known (" + d.graph.seedUnknown + "), and " + c.Path + " " + did)
	}
	// referred picks the tests that wrote rows of a table to which rows
	// the change brings now refer.
	referred := func(parent, why string) {
		tests := make([]int, 0, len(d.graph.writers[parent]))
		for at := range d.graph.writers[parent] {
			tests = append(tests, at)
		}
		sort.Ints(tests)
		for _, at := range tests {
			reached = s.pick(at, "wrote rows of the "+parent+" ("+d.graph.writers[parent][at]+"), "+why) || reached
		}
	}
	leadsTo := map[string][]string{}
	for parent, children := range d.graph.children {
		for _, child := range children {
			if !contains(leadsTo[child], parent) {
				leadsTo[child] = append(leadsTo[child], parent)
			}
		}
	}
	// reach picks the users of an object and of what depends on it, Seed
	// among them.
	problem := ""
	reach := func(object, why string) {
		order, from := below(object, d.graph.dependents)
		for _, target := range order {
			users := d.graph.users[target]
			how, seeded := d.graph.seeds[target]
			if len(users) == 0 && !seeded {
				continue
			}
			chain := ""
			for at := target; from[at] != ""; at = from[at] {
				chain += ", which depends on the " + from[at]
			}
			if seeded {
				seedsOf(target, "Seed uses the "+target+" ("+how+")"+chain+", which "+c.Path+" "+why)
			}
			tests := make([]int, 0, len(users))
			for at := range users {
				tests = append(tests, at)
			}
			sort.Ints(tests)
			for _, at := range tests {
				reached = s.pick(at, "uses the "+target+" ("+users[at]+")"+chain+", which "+c.Path+" "+why) || reached
			}
		}
	}
	// written reaches what the functions hanging on a written table, or a
	// called function, may write themselves.
	written := func(start, why string) {
		order, _ := below(start, d.graph.dependsOn())
		for _, fn := range order {
			if d.graph.triggered[fn] {
				problem = first(problem, "a trigger of the "+fn+", whose rows are written when "+c.Path+" "+why+", runs a function that is not known, so what the rows reach is not known")
				return
			}
			if !strings.HasPrefix(fn, KindFunction+" ") {
				continue
			}
			if d.graph.opaque[fn] {
				problem = first(problem, "the "+fn+", which runs when "+c.Path+" "+why+", has a body this change writes in a form that is not read, so what it touches is not known")
				return
			}
			if d.graph.dynamic[fn] {
				problem = first(problem, "the "+fn+", which runs when "+c.Path+" "+why+", runs statements it builds, so what it touches is not known")
				return
			}
			for _, relation := range d.graph.reads[fn] {
				reach(relation, why+", which runs the "+fn+" that names it")
			}
		}
	}
	for _, ref := range f.refs {
		object, ok := d.graph.resolve(ref.class, ref.name)
		what := "changes (" + ref.what + ")"
		switch ref.role {
		case roleCall:
			if ok {
				written(object, "calls the "+object+" ("+ref.what+")")
			}
			continue
		case roleArgument:
			fn := d.graph.functions[ref.by]
			switch {
			case !d.graph.believed(ref.by, cfg.Database.ArgumentFunctions):
				problem = first(problem, "the function "+ref.by+" is not the one the config's database.argumentFunctions was reviewed against, so what its call touches is not known")
				continue
			case d.graph.touched[fn]:
				problem = first(problem, "the function "+ref.by+" is changed by a migration of this change, so what its call touches is not known")
				continue
			}
		}
		if ok && kind == "fixture" && !d.graph.recorded[object] {
			walked("writes the " + object + ", which no recorded test could have seen")
		}
		if !ok {
			problem = first(problem, "it names "+ref.name+" ("+ref.what+"), which neither the map's catalog nor a changed migration makes")
			continue
		}
		switch ref.role {
		case roleTouch, roleArgument:
			reach(object, what)
		case roleRows:
			order, _ := below(object, d.graph.children)
			for _, child := range order[1:] {
				reach(child, "reaches through foreign keys ("+ref.what+" "+ref.name+")")
			}
		case roleWrite:
			written(object, "writes rows of the "+object+" ("+ref.what+")")
			if c.Status != 'A' {
				// On the shared database no count shows the check of a
				// foreign key: who names a child of the table may refer to
				// a row the file wrote before and no longer writes.
				children := append([]string(nil), d.graph.children[object]...)
				sort.Strings(children)
				for _, child := range children {
					tests := make([]int, 0, len(d.graph.namers[child]))
					for at := range d.graph.namers[child] {
						tests = append(tests, at)
					}
					sort.Ints(tests)
					for _, at := range tests {
						reached = s.pick(at, "a statement of its code names the "+child+", whose foreign key leads to the "+object+", rows of which "+c.Path+", which "+did+", writes ("+ref.what+"): a row it refers to may have gone or changed") || reached
					}
				}
			}
			if fills(ref.what) {
				tables := append([]string(nil), leadsTo[object]...)
				sort.Strings(tables)
				for _, parent := range tables {
					referred(parent, "to which the rows that "+c.Path+" writes into the "+object+" ("+ref.what+") refer by a foreign key")
				}
			}
		case roleParent:
			tests := make([]int, 0, len(d.graph.changers[object]))
			for at := range d.graph.changers[object] {
				tests = append(tests, at)
			}
			sort.Ints(tests)
			for _, at := range tests {
				reached = s.pick(at, "updated, deleted or truncates rows of the "+object+", which a new foreign key of "+c.Path+" refers to ("+ref.what+")") || reached
			}
			// Who wrote rows there in any way, where the key's table holds
			// rows: one from before, or one a file of the change fills.
			for _, fk := range f.fks {
				to, ok := d.graph.resolve(classRelation, fk[1])
				if !ok || to != object {
					continue
				}
				child, ok := d.graph.resolve(classRelation, fk[0])
				if !ok {
					continue
				}
				switch by := d.graph.filled[child]; {
				case by != "":
					referred(object, "to which a new foreign key of "+c.Path+" refers ("+ref.what+"), from rows that "+by+" writes")
				case d.graph.recorded[child]:
					referred(object, "to which a new foreign key of "+c.Path+" refers ("+ref.what+"), from a table that was there before")
				}
			}
			// Seed too, where the key's table was there before: a table
			// the file itself makes is empty when Seed runs, but for the
			// rows a fixture of the change gives it.
			if file := d.graph.seedChanges[object]; file != "" && f.keyFromBefore(d.graph, object) {
				seeds("Seed updates or removes rows of the " + object + " (" + file + "), which a new foreign key of " + c.Path + " refers to (" + ref.what + ")")
			}
		}
	}
	// What the file makes or alters refers to: PostgreSQL may refuse, from
	// now on, the statements that drop or alter it.
	referredTo := map[string]bool{}
	for _, statement := range f.refers {
		for i := range statement.tokens {
			for _, object := range d.graph.mentionedBy(statement.tokens, i) {
				if referredTo[object] {
					continue
				}
				referredTo[object] = true
				for _, altered := range d.graph.goesWith(object) {
					along := ""
					if altered != object {
						along = ", with which the " + object + " goes"
					}
					for _, at := range slices.Sorted(maps.Keys(d.graph.alterers[altered])) {
						reached = s.pick(at, "a statement of its code drops or alters the "+altered+along+", to which "+c.Path+" makes something refer ("+statement.what+")") || reached
					}
				}
			}
		}
	}
	if problem != "" {
		every(applied + ", and " + c.Path + " " + did + ": " + problem)
		return reached, handled
	}
	// What the file was read to touch, and why no other test can be
	// affected.
	var touched, parents []string
	seen := map[string]bool{}
	for _, ref := range f.refs {
		object, ok := d.graph.resolve(ref.class, ref.name)
		if !ok || ref.role == roleCall || seen[object] {
			continue
		}
		switch {
		case ref.role == roleParent:
			if !contains(parents, object) {
				parents = append(parents, object)
			}
			continue
		case !d.graph.recorded[object]:
			seen[object] = true
			object += " (new: no recorded test can have used it)"
		default:
			seen[object] = true
		}
		touched = append(touched, object)
	}
	sort.Strings(touched)
	sort.Strings(parents)
	refers := ""
	if len(parents) > 0 {
		refers = "; its new foreign keys refer to: " + strings.Join(parents, ", ") + " (they reach who updates, deletes or truncates rows there)"
	}
	var others []string
	for _, object := range sortedKeys(referredTo) {
		if d.graph.recorded[object] && !seen[object] {
			others = append(others, object)
		}
	}
	if len(others) > 0 {
		refers += "; what it makes or alters may refer to: " + strings.Join(others, ", ") + " (they reach who drops or alters them)"
	}
	plan.Notes = append(plan.Notes, c.Path+" "+did+" and touches: "+strings.Join(touched, ", ")+refers+
		". A test that neither used one of these or what depends on it, in its own statements or in Seed, nor reads the catalogs, nor applies the file itself, sent no statement the file can change the answer of; the tests of code that changes with it are picked for that code.")
	// The file must apply at all: the cheapest test that applies it shows
	// that.
	for _, at := range stands(false) {
		reached = s.pick(at, "the cheapest test that "+applied+": it shows that "+c.Path+", which "+did+", applies") || reached
	}
	if kind == "migration" {
		// What the fixtures wrote before is answered above, test by test.
		// Beside what is new, the cheapest seeded test shows that Seed
		// still runs.
		for _, at := range stands(true) {
			reached = s.pick(at, "the cheapest test that seeds its database: it shows that the fixtures still apply after "+c.Path+", which "+did) || reached
		}
	}
	// The setup that reads the catalogs must still work with it.
	for _, fn := range m.Catalog.SetupReads {
		place, ok := s.ix.place[fn]
		if !ok {
			continue
		}
		if at := cheapest(s.ix.byFunc[place]); at >= 0 {
			reached = s.pick(at, "the cheapest test that runs the setup "+show(fn)+", which reads the catalogs: it shows that the setup works with "+c.Path+", which "+did) || reached
		}
	}
	return reached, handled
}

// believed reports whether the function a migration calls by its name
// without a schema is the one the config's database.argumentFunctions was
// reviewed at: the digest of its bodies in the catalog. A function the
// catalog does not hold, and no changed file makes, is one whose code the
// kit does not list, such as one written in C that an extension keeps in a
// schema of the system: it is believed by its identity, the digest of its
// name as its one body (IdentityDigest). A function a changed file makes
// and the catalog does not hold has no digest, and is not believed.
func (g *dbGraph) believed(name string, reviewed map[string]string) bool {
	want, ok := reviewed[name]
	if !ok {
		return false
	}
	if fn, known := g.functions[name]; known {
		return g.digests[fn] == want
	}
	return IdentityDigest(name) == want
}

// IdentityDigest is the digest that database.argumentFunctions pins a
// function by where the catalog does not hold it: the digest of a function
// whose one body is its name. The body that a catalog of PostgreSQL holds
// of a function written in C is the name of its symbol, which is often
// the function's own name: such a function then has the one digest,
// whether the kit lists it or not.
func IdentityDigest(name string) string {
	return bodiesDigest([]string{name})
}

// bodiesDigest is the digest of a function's bodies: the first 12 hex
// digits of the SHA-256 of each body followed by a zero byte.
func bodiesDigest(bodies []string) string {
	sum := sha256.New()
	for _, body := range bodies {
		sum.Write([]byte(body))
		sum.Write([]byte{0})
	}
	return hex.EncodeToString(sum.Sum(nil))[:12]
}

// dependsOn returns the edges of dependents turned round: each object with
// the objects it depends on.
func (g *dbGraph) dependsOn() map[string][]string {
	if g.depends == nil {
		g.depends = map[string][]string{}
		for object, users := range g.dependents {
			for _, user := range users {
				g.depends[user] = append(g.depends[user], object)
			}
		}
	}
	return g.depends
}

// CatalogOf reads the catalog the kit wrote.
func CatalogOf(data []byte) (*Catalog, error) {
	var c Catalog
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fail.Wrap(err, CodeMap, "read the catalog the tests' kit wrote")
	}
	return &c, nil
}
