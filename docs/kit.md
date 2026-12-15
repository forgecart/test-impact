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
| `kit.dirVar` (no default) | only when `kit.copy` made a copy: its directory | reads its own setup files from there, and nothing else |

Tests run side by side, so write each line with one `write` call to a file opened for appending, and write the catalog whole: to a temporary name first, then rename it.

## Use lines

One JSON object a line. Blank lines are skipped.

```json
{"database":"test_42","seeded":true,"seededFromRows":true,"tables":{"public.orders":{"scans":3,"inserted":1},"public.customers":{"scans":1}},"sequences":{"public.orders_id_seq":{"scans":1}}}
```

| field | type | meaning |
|---|---|---|
| `database` | text | the database's name |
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

## The copy of the kit's setup files

The recorder watches which files each test opens. If the kit read the migrations and fixtures from the repository for every test, every test would seem to have opened them.
So, with `kit.copy` and `kit.dirVar`, the recorder copies those files to a scratch directory before the watch starts, and tells the kit where it is.

- The copy is laid out as under `kit.copy.from`: the listed directories and files, by name.
- With the variable set, the kit reads its setup files only from the copy, and fails rather than fall back to the repository.
- Files that a test reads itself still come from the repository, so they count as the test's own reads.

## Seed failures

With `kit.seedFailure`, the kit fails a test whose fixtures could not be applied with one message: `<prefix><fixture path>: <error>`, where the fixture path ends in `.sql`.
`backstop` and `compare` then keep the last `keep` elements of the path, and can tell a failure that a stand-in test already showed (`ANSWERED`) from a miss.

## What the kit promises

1. Every database a test uses is handed over by the kit, and gets one use line when it is given back. A database a test opens another way is invisible to the database rules.
2. The catalog is written once per recording when `kit.catalogVar` is set.
3. With `kit.dirVar` set, the kit reads its setup files only from that directory, and still writes use lines.
4. No migration, fixture or roles file reads a count of the whole database, such as `pg_database_size`, `pg_stat_database`, `reltuples` or `n_live_tup`: every Seed moves those alike, and no test's use holds them.
5. A line with `statements` lists every statement the test sent on that database, and no value: every constant is masked.

Check a new kit before you rely on it: record the same packages twice and run `testimpact uses -a <first map> -b <second map>`.
It prints how many tests used the same of their databases in both recordings, and each difference.
Keep `otherFiles: full` until the two agree.

## Versions

`use-v1` is the one protocol this version reads. A later protocol will be a new value of `kit.protocol`, with its own reader.

A reader of `use-v1` skips a field it does not know. So a field that a line may leave out, and that changes the meaning of no other field, joins `use-v1` rather than make a new protocol: `statements` is one.
A line without it reads as it always did. A reader from before it reads a line with it as one without, and judges the test by the counts and the names of its code alone, as it always did.
A change that an older reader would read wrongly, such as a field whose absence would mean something else, is a new protocol.
