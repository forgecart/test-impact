# The test-kit protocol `use-v1`

A test kit is the code in your repository that hands each test its database: it creates or opens the database, applies the migrations and seeds the fixtures.
With this protocol, the kit tells `testimpact record` what each test used of its databases.
`plan` then judges a changed migration, fixture or roles file by that use, instead of running every test that holds a database.

The protocol is optional. Without a `kit` section in the config, the recorder sets no variable, and database files are judged like any other file (see `otherFiles` in [config.md](config.md)).
The rules that read this use are shaped for PostgreSQL.

To use it, set `kit.protocol: use-v1` in the config, and the `database` keys that say which files are migrations, fixtures and roles.

## The variables

`testimpact record` sets these variables for the tests it runs. Their names come from the config; the defaults are shown.

| variable | set | the kit then |
|---|---|---|
| `kit.useVar` (`TESTIMPACT_DB_USE`) | for each test process: a file of its own, removed before each test | appends one line for each database the test held, when the test gives it back |
| `kit.catalogVar` (`TESTIMPACT_DB_CATALOG`) | for every test process of a recording: one path | writes the catalog of the first database it hands over, if the file is not there yet |
| `kit.catalogsVar` (`TESTIMPACT_DB_CATALOGS`) | only with `database.kinds`: for every test process of a recording, one directory | writes the catalog of the first database of each kind it hands over, as `<kind>.json` there, if that file is not there yet ([below](#databases-of-several-kinds)) |
| `kit.dirVar` (no default) | only when `kit.copy` made a copy: its directory | reads its own setup files from there, and nothing else |
| `kit.hold.var` (no default) | only with `kit.hold`: `kit.hold.value` for the package's holder, the holder's handover for each test process of the package | holds one fixture for the package's tests, or takes the one it is handed ([below](#one-fixture-for-a-packages-tests)) |
| `kit.hold.coverVar` (no default) | only with it in `kit.hold`: an empty directory of its own for each package's holder | writes the holder's coverage there as the holder's last act ([below](#what-the-holder-executed)) |

Tests run side by side, so write each line with one `write` call to a file opened for appending, and write the catalog whole: to a temporary name first, then rename it.

## Use lines

One JSON object a line. Blank lines are skipped.

```json
{"database":"test_42","seeded":true,"seededFromRows":true,"tables":{"public.orders":{"scans":3,"inserted":1},"public.customers":{"scans":1}},"sequences":{"public.orders_id_seq":{"scans":1}}}
```

| field | type | meaning |
|---|---|---|
| `database` | text | the database's name |
| `kind` | text | optional: the kind of the database, one of `database.kinds` of the config; left out for a database of the one kind the `database` keys themselves describe ([below](#databases-of-several-kinds)) |
| `tables` | object | by table, `"<schema>.<name>"`: the counts the test caused |
| `sequences` | object | by sequence, `"<schema>.<name>"`: the sequences the test used |
| `seeded` | boolean | the kit's Seed step wrote the fixtures into this database |
| `seededFromRows` | boolean | every Seed of this database wrote the fixtures' rows, rather than applying the fixture files |
| `unsure` | text | a reason why the counts may not be complete; empty when they are |
| `shared` | boolean | the database is one that other tests use too |
| `statements` | list of texts | optional: every statement the test sent on the database, its constants masked (see [Statements](#statements)) |

The counts are `scans`, `inserted`, `updated` and `deleted`, as integers. A count of zero may be left out.

- The counts are the test's own: from when the kit handed the database over to when the test gave it back, without what Seed itself did.
  In PostgreSQL they can come from `pg_stat_user_tables` and `pg_statio_user_sequences`.
- The reader takes a table as scanned when `scans` is above 0, as written when `inserted` is, and as changed when `updated` or `deleted` is. A sequence counts by being listed.
- Set `unsure` whenever the counts may miss something: another session still connected, counts that went down, statistics turned off.
  A test whose use is unsure runs for every changed migration and fixture.
- For a database that many tests share, write only `{"database": "<name>", "shared": true}`, and `statements` where the kit has them. Its counts are no test's own, so such a test is judged by the names its statements use.
- A line that does not parse makes the test's use unsure: `the use the kit wrote could not be read`.

## Statements

A kit that sees the statements a test sends through what it handed over, a connection or a pool, can list them on the database's line.
The reader then counts what they name as it counts what the statements of the test's code name.
On the shared database, whose counts are no test's own, those names are what tells one test from another; on any database they add the objects a statement names and never scanned, and those the statements of the code did not show.

```json
{"database":"shared_db","shared":true,"statements":["SELECT o.id, o.total FROM orders AS o JOIN customers AS c ON c.id = o.customer_id WHERE c.region = $1","UPDATE orders SET status = $1 WHERE id = $2","TRUNCATE order_notes"]}
```

What the kit writes:

- Every statement the test sent on the database, in the window of the counts: from when the kit handed the database over to when the test gave it back, without what Seed itself did. Each text once, in any order. A kit that cannot see them all leaves the field out: a test on the shared database whose code names nothing is judged by these names alone.
- No value. Replace every constant with a parameter (`$1`, `$2`, ...): each string (`'...'`, `E'...'`, `$$...$$`, `$tag$...$tag$`, and the strings of `B'...'`, `X'...'`, `U&'...'` and `DATE '...'`) and each number. Leave the comments out. What stays are key words, names, operators and parameters.

What the reader does:

- It masks again. It reads each text with its SQL scanner, replaces each constant it still finds, and drops the comments, before anything else reads the text. A map never holds a text: it holds the names of the catalog's objects that the texts name, among the names of the test.
- It reads each name against the catalog as it reads a function's body: a table, a view, a sequence, a type, or an index for its table, with its schema or without, a quoted name exactly as written, and a function before `(`.
  A text that holds more than one statement, separated by `;`, is read as each of them.
  A recording without a catalog reads no text, as it reads no name of the code.
- It adds them. A test's names are those of its code and those of its statements together: a statement can add a name, and never take one away.
- A name handed over as a string is masked with the string: `nextval('orders_id_seq')` and `nextval($1)` name nothing. Where a string constant of the test's code holds the name, the code still names it.
- A statement that starts with `TRUNCATE` truncates the tables it names, as one of the code does.
- A statement that starts with `DROP` drops the objects it names, and one that starts with `ALTER` alters the object whose name follows, not what it adds to that, as one of the code does. Its test also runs for a migration that makes something refer to one of these, such as a foreign key to the table or a view that reads it: PostgreSQL may then refuse the statement.
- A statement that reads the system catalogs (`pg_class`, `information_schema` and the like), calls a function of the catalog that reads them or builds its statements, or runs code a string holds (`DO`, `CREATE FUNCTION`, `CREATE PROCEDURE`), whose text the mask hid, makes the test run for every changed migration, as such a statement of its code does.
- The names add to the counts, and stand for no count: where the counts may miss something, such as what the shards of a distributed database read and its coordinator does not count, set `unsure` as before.

Limits. Over a limit, no text is cut and no list is shortened: the test's use is not known, and it runs for every changed migration and fixture.

| what | at most |
|---|---|
| one text | 32768 bytes |
| the texts of one line | 1000 texts, 1048576 bytes together |
| the texts of one test, over all its lines, each text once as the reader masks it | 2000 texts, 2097152 bytes together |

The bytes are those of the texts, not of the JSON that quotes them.
A text the scanner cannot read to its end, such as a string, a quoted name or a comment that does not close, also makes the test's use not known: `a statement the kit wrote for the database <name> does not read to its end`.

## The catalog

One JSON object, written once per recording:

| field | type | holds |
|---|---|---|
| `tables`, `views`, `sequences`, `types` | lists of texts | the objects by name, `"<schema>.<name>"`; types are enums, domains and ranges |
| `functions` | object of lists | by function name, the body of each function of that name |
| `indexes` | object | by index, its table |
| `foreignKeys` | list of pairs | `[child, parent]` tables |
| `depends` | list of pairs | `[object, object it depends on]`, each `"<kind> <schema>.<name>"` with the kind `table`, `view`, `sequence`, `type` or `function`; foreign keys are not among them |

A map without a catalog cannot judge database files by use: every test with a use line then runs for every changed migration, and for every changed fixture when it seeded.
`database.argumentFunctions` pins a function by a digest of its bodies in this catalog (see [config.md](config.md#database)).
For a function that is not written in SQL, such as one written in C, PostgreSQL keeps the name of its symbol as its body (`prosrc`): write that.
A kit may also leave out the functions of the system's own schemas, such as those an extension adds there.

## Databases of several kinds

Tests may hold databases of more than one kind, each made from a schema tree of its own: for example one made from `db/main/` and one from `db/accounts/`.
A migration of one is read against the catalog of that one, and reaches the tests by what they used of that one.
The config names each kind beside the database the `database` keys describe, with its own files (`database.kinds`, see [config.md](config.md#database)):

```yaml
database:
  migrations: [db/main/]
  fixtures: [db/fixtures/main/]
  fixturesDir: db/fixtures/main
  kinds:
    accounts:
      migrations: [db/accounts/]
      fixtures: [db/fixtures/accounts/]
      fixturesDir: db/fixtures/accounts
```

What the kit does for a database of a kind:

- It writes `"kind": "<kind>"` on the database's use line. A line without `kind` is of the database the `database` keys describe, as before.
- It writes the catalog of the first database of the kind it hands over to `<kit.catalogsVar>/<kind>.json`, as it writes the other catalog: whole, once per recording, if that file is not there yet.
  The recorder makes the directory and sets the variable only where the config has kinds.

What the reader does:

- A changed file under a kind's patterns is that kind's, even where a pattern of the `database` keys holds it too.
- It is read against that kind's catalog, by what each test used of that kind's database, as the rules above read a file of one database.
  A table of the same name in the other database is another table.
- What a test's code and statements name is read against the catalog of each database it holds, for its use of that one.
- A kind whose catalog the map does not hold is read as a map without a catalog: every test that holds a database of that kind runs for its changed files.
  Where the map holds the catalog of another database, no test of the recording was handed one of this kind. With an `exclusive` [`filesMap`](config.md#database) of the kind, its files then run no test for being embedded.
- Seed is each database's own: the test that answers for Seed is one that seeds a database of the file's kind.
- A line whose `kind` the config does not name makes the use of the database of no kind not known: such a test runs for every migration and fixture of it.

## A new row in a table of counters

The use of a table is the whole table's: a use line counts what a test did to it, and no field says to which rows.
So a fixture that gives a table a new row reaches every test that used the table, also where the row cannot alter what the test reads.
Where one table serves many tests, each by a row of its own, that is many tests for one row.

A table of counters is such a table. It holds a row for each shop and each kind of number:

```sql
CREATE TABLE counters (shop_id uuid, name text, value bigint, PRIMARY KEY (shop_id, name));
```

One function of the code takes the next number, of any kind:

```sql
UPDATE counters SET value = value + 1 WHERE shop_id = $1 AND name = $2 RETURNING value
```

A fixture, `040_returns.sql`, adds the row of a new kind:

```sql
INSERT INTO counters (shop_id, name, value) VALUES ('7f0c1f0e-0000-4000-8000-000000000001', 'return', 1000);
```

The plan then picks every test that took a number of any kind, that of an order as well as that of a return, with the reason `uses the table public.counters (updated or deleted its rows), which <the path of 040_returns.sql> changes (INSERT INTO)`.

### Why no rule leaves these tests out

- **The owner of the row does not tell the tests apart.** A config entry could say that a table's rows belong to one key, such as the shop, and that a new row of one shop reaches no test of another. But fixtures add rows for the very shops the tests work in, so the entry would leave out few tests or none.
- **What does tell them apart is not in the record.** It is the counter's name. Every test runs the same function and the same statement, and the name is a parameter. The map holds the tables a test used, not the keys of the rows, and [`statements`](#statements) hold no value.
- **A rule that is wrong leaves out a test that can fail.** A rule by the key of the row has to keep a test that
  - reads the table without the whole key: a sum, a count, a list of all counters, `SELECT ... WHERE shop_id = $1`;
  - makes the same row itself, and now meets the fixture's: a unique key refuses it, or `ON CONFLICT` takes its other way;
  - relies on the row not being there, as a test of "no counter yet" does;
  - meets the row through a trigger, a view, a foreign key or a policy;
  - passes a name that its code puts together as it runs.
- **It is rare.** Few changes add such a row, so the most that a rule could save is a small part of the time that all tests take.

### What to do instead

Let the function that takes a number make the row where it is missing:

```sql
INSERT INTO counters (shop_id, name, value) VALUES ($1, $2, 1)
ON CONFLICT (shop_id, name) DO UPDATE SET value = counters.value + 1
RETURNING value
```

A new kind of number then needs no row in a fixture, so no fixture changes for it.
A kind that starts at another number has its start in the code that asks for it, passed in place of the `1`.
The change to the function itself runs every test that takes a number, once.

### What a safe rule would take

One of these, should such fixtures become common, or should a kit come to record the keys of rows for another reason:

1. **The keys of rows in the protocol.** For the tables that the config names, the kit writes the keys that a test's statements used, and says where one used the table without the whole key. A fixture's new row then reaches the tests that used its key, and those with such a statement. This is the surer way. It takes a change to the kit of each workspace, and larger maps.
2. **A rule like [`keyedEmbeds`](config.md#keyedembeds).** The row's name is a string literal of the fixture, and it reaches the tests that executed code naming that literal. It needs no new recording. But it has to know every statement that reads the table without the whole key, and every place that puts a name together.

## The copy of the kit's setup files

The recorder watches which files each test opens. If the kit read the migrations and fixtures from the repository for every test, every test would seem to have opened them.
So, with `kit.copy` and `kit.dirVar`, the recorder copies those files to a scratch directory before the watch starts, and tells the kit where it is.

- The copy is laid out as under `kit.copy.from`: the listed directories and files, by name.
- With the variable set, the kit reads its setup files only from the copy, and fails rather than fall back to the repository.
- Files that a test reads itself still come from the repository, so they count as the test's own reads.

## Seed failures

With `kit.seedFailure`, the kit fails a test whose fixtures could not be applied with one message: `<prefix><fixture path>: <error>`, where the fixture path ends in `.sql`.
`backstop` and `compare` then keep the last `keep` elements of the path, and can tell a failure that a stand-in test already showed (`ANSWERED`) from a miss.

## One fixture for a package's tests

`record` runs each test in a process of its own.
Where the kit's fixture costs much to make, such as a database of a database cluster, making one for each test process costs a recording more than its tests do.
With `kit.hold`, the kit makes one fixture for every test process of a package, as the tests of one `go test` run share one, and the recorder hands it to each.

```yaml
kit:
  protocol: use-v1
  hold: {var: EXAMPLE_TEST_HELD, value: hold, linePrefix: "testdb held "}
```

For each package it records, before the package's first test:

1. The recorder starts the package's test binary once more, in the package's directory, asked to run no test (`-test.run ^$`), with `kit.hold.var` set to `kit.hold.value` beside `kit.catalogVar`, `kit.catalogsVar` (with kinds) and `kit.dirVar` (not `kit.useVar`: it is no test).
   That process is the package's holder. Its standard input is a pipe the recorder holds.
2. The holder makes the fixture, writes one line to its standard output that starts with `kit.hold.linePrefix`, and then waits until its standard input ends.
   The rest of that line is the handover: whatever the kit needs to find the fixture, such as a database's name.
3. Every test process of the package runs with `kit.hold.var` set to the handover.
   The kit then takes the fixture the handover names in place of making one, and does not remove it.
4. Once the package's tests have ended, the recorder closes the holder's standard input.
   The holder removes the fixture and ends with success.

A binary that ends with success without writing the line holds nothing: the package does not use the kit's fixture, and its tests run as they would without `kit.hold`.

The recorder waits 5 minutes for the line, and 1 minute for the holder's end once its input is closed.
Past either it stops the holder as it stops a test past its limit: SIGQUIT, at which a Go binary prints every goroutine, and a kill 30 seconds later, with whatever the holder left running.

| the holder | the package's tests |
|---|---|
| writes the line, and ends with success once its input is closed | recorded as ever |
| ends with success without the line | run without a holder |
| ends with a failure without the line, writes no line within 5 minutes, or writes the line with nothing after the prefix | not run; each recorded as failed |
| ends before its input is closed | no test of the package starts after its end; each test of the package recorded as failed |
| fails, or does not end within 1 minute, once its input is closed | each recorded as failed |

A test recorded as failed is always selected.
The recording goes on with the next package, and `record` ends with `testimpact.failed`, naming the failed tests.
Its error output names the package, says what became of its holder, and shows the last lines the holder printed.

What the recorder does not do, and why:

- It hands no test the holder's coverage: what the holder runs to make the fixture runs once for all the package's tests, so no test executed it.
  The fixture is state that one process builds and the tests stand on: declare the code that builds it under [`shared`](config.md#shared), with an `entry` that each test process runs (the function by which the kit takes the fixture, say), so that a change to that code reaches every test on the fixture.
  With `kit.hold.coverVar`, the map keeps what each holder executed beside the tests' records ([below](#what-the-holder-executed)).
- It hands no test what the holder opens: the holder opens what it opens of the repository before the package's first test starts and after its last test ended, while no test of the package runs.
  A holder that opens files of the repository while the tests run would have them handed to the tests that run then.
- It prints the handover nowhere: the handover may hold a password. The line that carries it is left out of the holder's output the recorder shows.
- It gives the holder no lane of its own: the holder runs beside the package's tests, and what it holds of the container's memory is in the use by which the recorder decides how many tests run at one time.
  Packages are recorded one after another, so one holder runs at a time.

No holder outlives the recorder.
A recording that is stopped (SIGINT or SIGTERM) closes the holder's input and waits for its end as above.
A recorder that is killed takes the holder with it: the holder is started through the launcher that starts each test, which the kernel tells to end when the recorder ends; the launcher passes SIGTERM on to the holder and ends what is left of the holder's session.

### What the holder executed

A test binary built with coverage writes its counters when its `testing.M` has run, and nothing after: what the holder runs once its tests' run is over, the hold and the removal of the fixture among it, is in no profile go writes.
With `kit.hold.coverVar`, the recorder starts each holder with that variable set to an empty directory of its own, and the kit writes the holder's coverage there as the holder's last act, once the fixture is removed:

```go
if dir := os.Getenv("EXAMPLE_TEST_HOLDER_COVERAGE"); dir != "" {
	err := coverage.WriteMetaDir(dir) // runtime/coverage
	if err == nil {
		err = coverage.WriteCountersDir(dir)
	}
	// a holder that cannot write it fails
}
```

`runtime/coverage` writes the counters of a binary built with `-covermode=atomic` alone, so with `coverVar` set `record` builds every test binary so.
The recorder folds that directory, with the coverage of the processes the holder started, through `go tool covdata textfmt`, and the map keeps it as what the package's holder executed: its functions and their blocks, as a test's.
A holder that writes nothing there, whose coverage cannot be read, or that started its own binary again where that process left no coverage (one that was killed, say) leaves no record, and the recording says so; its package's tests are recorded as ever.
A change to a [`held`](config.md#shared) share then reaches a package's tests only through what their holder executed.

With `coverVar` set the kit promises that the holder executes what a run of the package's tests without the hold executes to make, migrate and remove the fixture: a branch of the fixture's code that only such a run takes is in no record, and a change to it reaches no test through the share.
A kit whose holder takes another way than a plain run of its tests leaves `coverVar` out.

## What the kit promises

1. Every database a test uses is handed over by the kit, and gets one use line when it is given back. A database a test opens another way is invisible to the database rules.
2. The catalog is written once per recording when `kit.catalogVar` is set, and the catalog of each kind once when `kit.catalogsVar` is.
3. With `kit.dirVar` set, the kit reads its setup files only from that directory, and still writes use lines.
4. No migration, fixture or roles file reads a count of the whole database, such as `pg_database_size`, `pg_stat_database`, `reltuples` or `n_live_tup`: every Seed moves those alike, and no test's use holds them.
5. A line with `statements` lists every statement the test sent on that database, and no value: every constant is masked.

Check a new kit before you rely on it: record the same packages twice and run `testimpact uses -a <first map> -b <second map>`.
It prints how many tests used the same of their databases in both recordings, and each difference.
Keep `otherFiles: full` until the two agree.

## Versions

`use-v1` is the one protocol this version reads. A later protocol will be a new value of `kit.protocol`, with its own reader.

A reader of `use-v1` skips a field it does not know. So a field that a line may leave out, and that changes the meaning of no other field, joins `use-v1` rather than make a new protocol: `statements` is one.
`kind` is one too: a reader from before it reads a line of a kind as one more database of the test, judged against the one catalog, which can only run the test for more.
A line without it reads as it always did. A reader from before it reads a line with it as one without, and judges the test by the counts and the names of its code alone, as it always did.
A change that an older reader would read wrongly, such as a field whose absence would mean something else, is a new protocol.
