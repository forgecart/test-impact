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

The counts are `scans`, `inserted`, `updated` and `deleted`, as integers. A count of zero may be left out.

- The counts are the test's own: from when the kit handed the database over to when the test gave it back, without what Seed itself did.
  In PostgreSQL they can come from `pg_stat_user_tables` and `pg_statio_user_sequences`.
- The reader takes a table as scanned when `scans` is above 0, as written when `inserted` is, and as changed when `updated` or `deleted` is. A sequence counts by being listed.
- Set `unsure` whenever the counts may miss something: another session still connected, counts that went down, statistics turned off.
  A test whose use is unsure runs for every changed migration and fixture.
- For a database that many tests share, write only `{"database": "<name>", "shared": true}`. Its counts are no test's own, so such a test is judged by the names its statements use.
- A line that does not parse makes the test's use unsure: `the use the kit wrote could not be read`.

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

Check a new kit before you rely on it: record the same packages twice and run `testimpact uses -a <first map> -b <second map>`.
It prints how many tests used the same of their databases in both recordings, and each difference.
Keep `otherFiles: full` until the two agree.

## Versions

`use-v1` is the one protocol this version reads. A later protocol will be a new value of `kit.protocol`, with its own reader.
