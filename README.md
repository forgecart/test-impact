# testimpact

testimpact selects the Go tests that a change can affect, test by test, in a `go.work` workspace.
It records what each test did: the functions it executed across the whole workspace, the files of the repository it opened and, with a test kit (the code that hands each test its database), what it used of its databases.
For a change, it picks the tests the change can reach, says why it picked each one, and runs a test whenever it cannot tell.
It is for teams whose Go CI runs every test on every change, and who want to run fewer without leaving out one that would fail.
Recording needs Linux; the other commands also build for macOS, Windows and FreeBSD.

## The problem

In a large Go workspace most changes reach a small part of the tests, yet CI runs all of them.
Every pull request waits for the whole suite, the runners cost for it, and a merge queue that runs the suite for each entry moves at its pace.
The usual ways to run fewer are coarse or unsafe:

- **Go's test cache** keys a result by the test binary, its arguments, the environment variables it read, and the files it opened inside its own module.
  A change outside the module, such as a migration, a fixture or a data file another module owns, is answered from the cache with the result of a tree without it.
- **Package or project selection** (`go test` of the changed packages and their importers, or a task runner's affected projects) runs every test of every package it lists.
  A change to a widely imported package lists nearly everything, and a change to a file that is not Go code lists no package, even where a test reads that file at run time.

Some changes show where these fall short, and where a selector that reads coverage alone does too:

- A migration under `db/migrations/` is in no Go package, and Go's cache does not see it outside the test's module.
- A data file under `libs/rates/testdata/` that a test of `services/billing` opens belongs to another module.
- A changed package-level initialiser runs at the start of every test binary that links the package, before any test, so it is in every test's coverage: read alone, coverage says to run every test of each such binary, even for a `regexp.MustCompile` of a constant.
- A changed `.proto` file changes no Go file until the code is generated again.

testimpact has a rule for each of these (see [What it understands](#what-it-understands)).
By default, a changed file outside the planned module that no rule covers still runs every test of the module, until the config says how such files are judged (`otherFiles`, `quiet`).

## The idea

Record what each test actually did, and judge a change by that record.

- **Record.** `testimpact record` builds each package's test binary with coverage of every package of the workspace, and runs each top-level test in a process of its own.
  The coverage profile says which functions and blocks the test executed, in any module.
  inotify says which tracked files and directories its processes opened, anywhere in the repository, and in which directories of generated code that git does not track (`generated.dirs`) they opened a file.
  A test kit can also report which tables, views, sequences and functions of its databases the test used.
- **Keep a map.** The records of a module's tests form its map: one gzipped JSON file that names the commit it was recorded at.
  A CI workflow records the maps after each push to the trunk and publishes them; they are never committed.
- **Plan.** For a change, `testimpact plan` applies its rules to each changed file and picks the tests the change can reach.
  Each pick carries a reason a person can read, such as `TestGreeting: executed libs/greet/greet.go Hello, which changed`.
  The plan also lists the changed files that reach no test.
- **Run.** `testimpact run` calls `go test -count=1 -run <pattern>` for the picks, so Go's test cache never answers for them.

Where it cannot tell, it runs the test:

- a test the map does not hold (new, or never recorded);
- a test that failed or skipped itself when it was recorded;
- a test that opened more files than the recording could follow;
- a test that started its own test binary again, where that process left no coverage: one that was killed, say (see [Limitations](#limitations));
- every test, when there is no map it can trust, or a changed file is one no rule covers, such as a file outside the module that the config does not list (see [Limitations](#limitations)).

## How it earns trust

The gate is the CI check that must pass before a pull request merges; a landing is a pull request that merged into the trunk.
A selector that leaves out a test that would have failed lets that failure through the gate.
testimpact is built to be checked before it is believed, and to keep being checked after.

**Shadow mode first.** `testimpact action -mode` defaults to `shadow`: every test still runs, and `testimpact compare` reads the run's output.
It prints `MISS <test>: it failed, and the plan had not picked it` for each failed test the plan left out.
Switch to `-mode on` once the shadow runs show no misses.

**The backstop after each merge.** The recording workflow records every test after landings (`plan -every`) and holds the result against what the gate's plans selected for the pull requests that landed (`selections`, then `backstop`).
`selections` reads those plans from the gate's GitHub merge-queue runs, so this check needs a merge queue: a landing without a merge-queue run is not judged.
Each failed test gets one verdict:

- `MISS`: the newest landings' gate runs left it out; the line names the pull requests and the rule that left it out, and the job fails;
- `failed though selected`: the newest landing's gate selected it, or nothing landed since the last recording of every test, so it is a flake or a fault of the queue, not a miss;
- `not judged`: there was no map before, or what the gate selected is not known.

Before it counts a MISS, `backstop` runs the test again at the recording's commit.
One that passes under `go test -run` twice and fails again under the recorder failed only when recorded: a warning, not a MISS.

A recording takes several times what `go test` takes. `plan -rest` records only what the landing reaches and has every other test run with `go test`: every test still runs after every merge, for less, and a test that fails is judged the same way.
See [docs/after-merge.md](docs/after-merge.md).

**Impact levels.** These are optional, and off by default.
A few rules are broad on purpose, and each has a ladder: its levels, from its widest to a narrower one.
The widest level is the rule as it always was.

| rule | ladder, widest first | what the narrower level does |
|---|---|---|
| `sometimes` | `package` → `function` | a function a test executes only in some runs picks the tests that executed it, not every test that executed its package |
| `stale` | `db+came` → `came` | a record older than the code it runs (landings came after the map's commit) is picked again only for a change that takes back what landed, a file in a package that came after the map's commit, a data file that a test file of its package embeds, or a key of a keyed file that code newer than the map names, not for a migration, fixture or roles file that the test's code can come to use, nor for every key that came or went, nor for a part of a `.proto` file that its test is not seen to meet |
| `registration` | `readers+probe` → `readers` → `on-call` | an `init` function that only registers picks the readers' tests, without the cheapest test of each binary; at `on-call` a new entry of a registry whose entries [act only for a caller that names them](docs/config.md#registries) picks the tests that go through the entries, and the cheapest tests that show that a program still starts |
| `startup` | `every-linker` → `probe` | a change to what runs at start picks the cheapest test of each binary that links the package, not every test of it |
| `declUses` | `transitive` → `direct` | a changed declaration picks the code that names it, without following the declarations that name it in turn |
| `common` | `every` → `cover` | a change to code that a large part of the tests execute, such as the start of a program, picks a sample of them that together execute [everything that stands behind it](docs/levels.md#common-code), not every test that executed it |

`trust.ladders` lists the levels a rule may take; the last is its floor, the narrowest it may go.
A rule the config leaves out is locked at its widest, so none of these narrows until the config lists its ladder.
`common` is not even judged until then, so that a branch with an older version can still read the level file.
The rule for an exported method that a type gains ([below](#what-it-understands)) is none of them: it has no ladder and waits for no evidence, and picks fewer tests in every repository, whatever `trust` says.

- **Two tiers.** The shared level, per module and rule, moves only with the recordings of every test after landings.
  A pull request's own level moves only with that pull request's gate runs: a failure of its own widens it (after `trust.pr.reds` runs with one, 1 by default), and it is never narrower than the shared level.
  A plan is judged at the wider of the two, rule by rule.
- **Narrowing needs evidence.** An exposure of a rule is a landing whose gate plan the rule's next narrower level would have reduced.
  A reach miss is a test that level left out whose new record runs a function the landing changed or added, which its old record did not run and few tests run; for `common`, only where no test that this level picks runs it.
  A rule narrows one step when its last `narrow.window` exposures (30 by default) hold no narrowing miss and at most `narrow.maxReachMisses` reach misses (0 by default), at most once each `narrow.every` (24h), not within `cooldown` (7d) after a widen, and never past its floor.
- **A miss widens it back.** `testimpact attribute` gives each failed test of the recording a class: `flake`, `recorder-only`, `inherited`, `landed-red`, `unknown`, `met-by`, `narrowing-miss` or `rule-gap`.
  With that attribution (`levels -attribution`), only a `narrowing-miss`, a test the levels left out that then failed, widens the rule that left it out: to its widest, by default.
  Without it, any failed test a landing's levels left out widens that rule.
  A `rule-gap`, a failure even the widest levels left out, moves the rules only as `ruleGap` says, and by default not at all.
- **Each plan shows the next step.** A `next …` line says what one level narrower would run and leave out, also past the floor, so the evidence for a narrower level builds up before anyone allows it:

  ```
  testimpact: services/orders: levels (shadow): next sometimes=function, narrower than its floor: 1 of 3 tests would run (0 s as recorded), 1 more left out
  ```

- **Doubt is wide.** A missing level file, or one of another map commit or module, or one this version cannot use, puts every rule at its widest, and the plan says why.
  A full plan stays full whatever the levels say.

`trust.mode` is `off` by default; `shadow` works out the levels and still runs the widest plan, and `on` runs the plan at the levels.
Both act only on a plan made with `-base`, and need `github.trunk`, `github.mapWorkflow` and `github.gateWorkflow` in the config.
See [docs/levels.md](docs/levels.md) for the evidence, the classes and the CI wiring.

## What it understands

| a change to | picks |
|---|---|
| a function's body | the tests that executed the function; with `-base`, where the map holds blocks, only those that executed a block the change touches |
| an exported method that a type gains | as any change of the type (the next row) where code that was there may see it: an interface type or a lookup by reflection has its name, the type has the members of another and code selects that name, or the method may decide whether the type, or a struct that embeds it, has any at all; and where nothing says, or no longer says, what the code outside the repository and generated code ask for (a map of an older version, a landing recorded without the pass of a variant, a changed `go.mod`, a changed file of [`generated.from`](docs/config.md#generated)), or where a landing since the map's commit brought the type. Else the cheapest test that compiles the package, and those tests that executed code naming the type and may list the methods of a type or render a template that names this one, or whose record is older than their code and does not say so ([what it does not see](#limitations)) |
| a constant, variable, type, field or method | the tests that executed code naming it, followed through declarations that name it in turn |
| a package-level initialiser or an `init` function | every test whose binary links the package: it runs at start |
| an import swapped for another package under the same name, or one that takes the name of a declaration that went | the same as a change to every function and declaration of the file, those that kept their text included |
| a `//go:` directive or a build constraint, or what it acts on (a `//go:embed` that moved to another variable) | every test whose binary links the package |
| a pure initialiser, such as a `regexp.MustCompile`, a `strings.NewReplacer`, a `strings.Repeat` or a `strconv.Itoa` of constants, a `time.Date` of constants in `time.UTC`, a `sync.OnceValue` of a function literal or, where no two variables of the package act at start, of a function of the workspace by its name, a call of a function of the workspace that only returns a value made of its arguments (a variadic one too, where the call passes no slice with `...`) or a lookup of a service or method by its constant name in a generated protobuf descriptor | the tests that read its variable, and the cheapest test of each binary that links the package, where the call may still panic |
| such a lookup where the tree does not hold the generated code, for the build makes it | the same, and the tests that can see what the `.proto` files gained, where all they did is gain declarations; else every test whose binary links the package |
| a test function | that test, and the tests that start it by its name in a child process (`-test.run=^TestHelper$`) |
| a test file outside its test functions (a helper, a variable) | the tests that name what changed, directly or through other declarations of the test files; where none does, the cheapest test of the package if a variable of its test files may now fail at start; and every test of the package where something runs at start that may act on more than its own variable (`TestMain`, an `init` function, an initialiser that is not pure), or where this cannot be told |
| a test file that no pass of the tests builds, for its build line or the system in its name, where `build.constraints` is `gate` | no test for its code; the tests that opened it or listed its directory still run, and the cheapest test of the package where `go vet`, which `go test` runs, may refuse the file for a comment |
| an import that a test file gained or lost | no more than the code that uses it does, where what it links anew into the test binary runs nothing at start (no `init` function, no initialiser that is not pure or that calls a function of the workspace), what it named is still linked, and the packages that do something at start do it in the order they did; and the cheapest test of the package, where a variable of its test files may fail at start by what an import brought (`var third = sizes.All[2]`); else every test of the package |
| a file a test opened at run time | the tests that opened it (where tests were recorded side by side, every test running then is counted, see [Limitations](#limitations)); a file outside the planned module needs `otherFiles: reached` or a `quiet` entry, else every test runs |
| a file added to or removed from a directory a test listed | the tests that listed the nearest such directory |
| a file a `//go:embed` pattern takes | the tests that executed the embedding package, or only those that executed a reader of an unexported variable; for the variable of a test file, the tests of its package that name it, directly or through other declarations of the test files, or every test of that package where this cannot be told or the file is new; for JSON the config lists as keyed, those whose code names a key that came, went or changed its value, or [a file that is new](docs/config.md#a-new-file) |
| a `.proto` file code is generated from | the tests that executed the code of a message, an enum or a service that changed, or of one that holds it; of those that executed other code of the file, or of another changed one, the ones that can meet the change without that, by a list of descriptors, the registry, its name in a text or its Go type; the tests that name the file's descriptor; of those that executed none of its code, the ones that have what it declares at hand (they list the registry, or name a descriptor, gRPC's description of a service or a full name) and can meet the change so, the ones that ask a value for the generated interface of a service whose rpcs changed, or that may list the methods of a type which embeds one generated for it, and the ones that read a file which may be generated from it; and one test of a package that may not compile any more, or of a binary with a type that serves by hand and lacks the method of a new rpc, where none runs. For a comment, only the tests that read such files. All that executed code of the file, where the change says something of all of it, as an import does, or cannot be followed ([the rule](docs/config.md#generated)). Under `testdata` it is a fixture, judged by the tests that opened it |
| `go.mod` or `go.sum` | the tests whose binary links a module whose version moved |
| a package's first import of another package | where the packages that do something at start do it in the order they did: no more than the code that uses it does, if what it links anew does nothing at start, however many packages that are, and the cheapest test of each binary that links the package, if all that does is a call such as `regexp.MustCompile` of a constant, or if a variable of the importing package, or of one that imports that, may fail at start by what it brought (`var third = sizes.All[2]`); else every test whose binary links the package; and the tests that opened the package's directory, as one does that asks `go list` what the package imports. What a package outside the workspace does at start is read from its source, in the toolchain or the module cache of the machine that plans: where it is not there, or uses cgo or assembly, every test whose binary links the package runs |
| a package's import of another that the binary links already, one that goes, and a variable by which a package gets something to run at start, or has nothing left to run | no more than the code that uses it does, where what is no longer linked did nothing at start, and no two packages that do something at start change places (an `init` function, an initialiser that is not pure or that reads a variable of another package). The plan works that order out as the linker does, from what the binary links, before the change and after it. It reads what generated code imports in the map, for the tree does not hold that code, and what a landing brought to the binary in the tree. Where it cannot tell the order (what the code is generated from changed since the recording, a landing changed a `go.mod` the binary is built with, a package of another module is not on the machine that plans), no package that may start at another point does anything at start: neither the one that imports nor any that waits for it; else every test whose binary links the package; and, for an import, the tests that opened the package's directory, as one does that asks `go list` what the package or its test files import |
| a migration, fixture or roles file, with a test kit | the tests that used an object the file touches, or one that depends on it; and, for a file that makes something refer to an object (a foreign key to a table, a view that reads it, a column of a type, a default that calls a function), the tests whose code drops or alters that object, which PostgreSQL may then refuse (an older version's record does not say who does) |
| an sqlc query file (`generated.sqlc`) | the tests that executed the changed `Queries.<name>` methods |
| a Go file's comments alone (not a test file) | no test for its code, and no `fullRun` rule takes it; the tests that opened it still run |
| comments alone, or inputs that only grew, in `nx.json` or a project file (with the `nx` section), where the new inputs name files that the change does not touch, and no code generator has the file itself among its inputs by name | no `fullRun` rule takes it; the tests that opened it still run |
| a function a test executes only in some runs | every test that executed its package (level `sometimes`) |
| a Go file under the paths of state one test process builds and others use (`shared`) | every test that executed the share's entry |

Four cases are about the map rather than the change:

- A test the map does not hold, new or never recorded, always runs.
- A recording may carry from the map before every test it does not pick (`plan` without `-base`, `merge -previous -plan`). Its plan also picks the tests whose record would no longer say all they run at start: every test whose binary runs a pure initialiser that calls a function of the workspace, or an `init` function that registers into a listed registry, where one is new or changed. And it picks the cheapest test where a binary links a package for the first time and nothing else is recorded: what the binaries link is read with a recording.
- Records older than the landings since the map's commit are trusted, but picked again where the change touches a migration, fixture or roles file whose tables the test's code can come to use, or beside which it changes code that the test's can come to ([how the plan tells](docs/config.md#records-older-than-the-code)), a project file that the test's code may open as far as its names show ([what is missed](docs/nx.md)), a data file that a test file of their package embeds, or a package that came after the map's commit, or a key of a keyed file that such a package, or a function a landing added, names, or, for the tests that read the file, any key that went, or one that came where [code that they may run may see it](docs/config.md#a-key-that-came-and-an-older-record), or, for the tests that executed any code generated from the file, a part of a `.proto` file (level `stale`); the backstop names what such a record misses.
- A change may take back what landed since the map's commit: a revert, an edit that ends at the old text, a file that came and goes again. Held against the map's commit that is no change, yet a test that has come to rest on the landing fails. So where one of these is as at the map's commit again and was not at the change's base, every test whose record is older than the code it runs is picked, at every level: a function, a block of one that the map can judge, a declaration, a typed query, or a file that holds none of these. A file that is back as a whole makes no record older by itself, unless a landed file that decides how every test runs, such as a `go.mod`, stays. What a change takes back of a test file picks the tests that name it. Where a change takes back all that landed, no record is older than its code: the tree is the recorded one again, but for what the change does beside. What is not seen is under [Limitations](#limitations).
- A key that a landing changed in a keyed JSON file is none of a change that edits the file after it: the tests of that key ran with the landing. It only makes their records older than their code.

## Install

```sh
go install github.com/forgecart/test-impact/cmd/testimpact@latest
```

This needs Go 1.27 or later.
No version is tagged yet, so `@latest` installs the newest commit of the default branch. Tagged versions will follow; pin one in CI once it exists.

## Quickstart

The example workspace has two modules:

```
go.work           use ./libs/greet, ./services/hello
libs/greet/       module example.com/demo/libs/greet
services/hello/   module example.com/demo/services/hello, imports libs/greet;
                  its tests read services/hello/testdata/name.txt
```

From the workspace root, on a clean checkout of a commit:

```sh
# 0. Keep the maps and plans out of the change: an untracked file counts as changed.
mkdir -p .testimpact && echo .testimpact/ >> .git/info/exclude

# 1. Record: run each test of the module in a process of its own (Linux).
testimpact record -module services/hello -out .testimpact/hello.shard.json.gz

# 2. Map: fold the recorded shards into the module's map.
testimpact merge -out .testimpact/hello.json.gz .testimpact/hello.shard.json.gz

# ... change some code, or a file a test reads ...

# 3. Plan: which tests does the change reach?
testimpact plan -module services/hello -map .testimpact/hello.json.gz -out .testimpact/plan.json

# 4. Run: ask what to do with the plan, then run the picked tests.
testimpact action -plan .testimpact/plan.json -mode on   # picked, none, every, affected or shadow
testimpact run -plan .testimpact/plan.json               # for a picked plan
```

After a change to `Hello` in `libs/greet`, the plan prints:

```
testimpact: services/hello: map of <commit>, 1 changed files since
testimpact: services/hello: the map was recorded <time>, 0 commits before the change's base
testimpact: services/hello: 1 of 2 tests run (0 s of 0 s as recorded, each test in a process of its own)
  services/hello
    TestGreeting: executed libs/greet/greet.go Hello, which changed
```

and `testimpact run` calls `go test -count=1 -run '^(TestGreeting)$' ./` in `services/hello`.
A change to `testdata/name.txt` picks `TestGreeting` too: `opened services/hello/testdata/name.txt, which changed`.
A change to a function no test of `services/hello` executed picks nothing, and the plan lists the file among those that reach no test.

A plan has one of three modes: `picked`, `empty` (no test runs) or `full` (every test runs, with each reason).
`run` takes only a picked plan. `action` prints what to do:

| `action` prints | when | what to do |
|---|---|---|
| `picked` | mode `on`, plan `picked` | `testimpact run -plan <plan>` |
| `none` | mode `on`, plan `empty` | nothing |
| `every` | mode `on`, plan `full`, made from a map | run every test of the module |
| `affected` | no map the plan could trust, in any mode | run every test of the module |
| `shadow` | any mode but `on`, with a map | run every test, then `testimpact compare` |

## Commands

`testimpact <command> -h` lists every flag of a command. The commands that read the config take `-config <file>`.

| command | what it does |
|---|---|
| `record -module <dir> -out <file>` | records the tests of a module, or of one shard (`-shard k/n`), or the tests a plan picks (`-plan`); tests run side by side, as many as the container's processors and memory allow (`-jobs`); `-variant <name>` records the pass of one of the config's variants; `-printed` keeps the end of what a failed test printed, for `tell` ([secrets](docs/after-merge.md#what-an-issue-shows-and-secrets)); Linux only |
| `merge -out <map> <shard>...` | folds shards into a map; with `-previous` and `-plan`, carries the tests that were not recorded again from the map before; a test recorded in more than one pass gets one record of all of them; writes no map of a recording of every test that lacks one of the plan's shards |
| `fetch -repo <owner/name> -module <dir> -out <map>` | downloads the newest map that a push run of the recording workflow on the trunk published as an artifact; reads the token from `GH_TOKEN`; `-levels-out <file>` also writes the shared level file of the same artifact |
| `plan -module <dir> -map <map> -out <plan>` | plans the tests a change reaches; `-base`, `-head` and `-trunk` say which change, and which maps to trust; with `-base`, `-levels <file>` and `-own <file>` name the shared and the pull request's own level files, and `-proven <commit>` an earlier commit of the change that was tested in full and was green ([`once`](docs/config.md#once-one-green-run-is-enough)), or `-full-later` says that a [later run](docs/config.md#leaving-the-full-run-to-a-later-run) will run every test, and `-related` narrows the plan to the [tests related to the change](docs/config.md#related), those of the services it touches; `-every` plans a recording of every test; `-variant <name>` plans one variant's pass |
| `plan … -rest -full-after <time> -full-landings <n> -shards <n>` | plans the run after a merge: the tests the landing reaches are recorded, and the rest is dealt over the same shards to run with `go test`; every test is recorded when the last recording of every test is older than the time, or more than `n` landings back, and with `-instead=false` such a plan is made without asking the rules ([docs/after-merge.md](docs/after-merge.md)) |
| `action -plan <plan> -mode on\|shadow` | prints what to do with a plan |
| `run -rest -plan <plan> -shard k/n -out <file>` | runs what such a plan leaves out of the recording, one shard's part, with `go test`, and writes how each test ended, with `-printed` what a failed one printed too; `merge` takes the file with the shards, and `backstop`, `attribute` and `levels` judge it |
| `run -plan <plan>` | runs the picked tests; `-n` prints the `go test` calls only; `-count <n>` runs each that many times; `-packages <dir,...>` runs only the picks of those packages; `GOFLAGS` reaches `go test` as it is |
| `compare -plan <plan> -log <file>` | holds a plan against the output of a run of every test: a `MISS` line for each failed test the plan left out, a `LEVELS` line for each one the levels left out, a `RELATED` line for each one that `plan -related` left to a later run; `-summary` appends Markdown, `-out` writes JSON |
| `verdict -plan <plan> -log <file> -map <map> -out <file>` | runs each failed test of a gate job again and sorts it into `flake`, `inherited`, `own`, `nontest` or `unjudged`; exits 0 whatever it finds; stopped by a time limit, it keeps the answers it had, and a test without one is `unjudged` |
| `modules` | prints the modules of `go.work`, each of which has a map of its own |
| `matrix -dir <plans> -out <file>` | turns the recording plans of the modules (`plan -shards`) into the jobs of a recording workflow |
| `backstop -plan <plan> -recorded <file>` | holds a recording of every test against what was selected before the merge, and prints `MISS`, `failed though selected` and `not judged`; runs a would-be MISS again first (`-confirm`, `-confirm-budget`) |
| `selections -repo <owner/name> -dir <plans> -out <file>` | reads from GitHub what the gate's merge-queue runs selected for the landings since the last recording; with `-pull-request-runs`, a landing without a merge-queue run also gets its pull request's newest `pull_request` run, which `attribute` judges it by and `backstop` and `levels` do not; `-at-once <n>` reads that many landings side by side |
| `attribute -module <dir> -plan <plan> -recorded <file> -selections <file> -map-before <map> -out <file>` | gives each failed test of a recording of every test one class and the landing that broke it; exits 0 whatever it finds |
| `levels -module <dir> -before <file> -selections <file> -plan <plan> -recorded <file> -map-before <map> -map <map> -out <file>` | works out the module's next shared level file after a recording of every test; with `-attribution <file>` only a narrowing miss widens; in `trust.mode: off` it writes nothing |
| `tell -dir <folder> -repo <owner/name> -run <page> -commit <sha>` | after a red run, files an issue for each test that failed after a merge, as urgent as the class `attribute` gave it; a further failure is a comment on the open issue; with `-plans <folder>` it also tells of modules the run did not judge ([after-merge.md](docs/after-merge.md#who-is-told)) |
| `prlevels -repo <owner/name> -pr <n> -head-ref <branch> -shared <file> -out <file>` | works out a pull request's own level from its earlier gate runs; where an artifact expired, no run can be read or the `-requests` limit (default 60) is reached, it is the shared level, and the file says why |
| `prune -matrix <file> -plans <dir> -out <file>` | leaves out of an Nx job matrix the jobs whose plan runs no test; `-proven <commit>` and `-full-later` as for `plan` |
| `import -module <dir> -serves <dir> -profiles <file> -out <map>` | makes a map from coverage profiles taken outside `go test`, such as browser tests against a Go server |
| `uses -a <map> -b <map>` | compares what the tests of two recordings used of their databases |
| `version` | prints the commit the binary was built from and the Go release that built it |

Exit codes: 0 on success, 1 on a failure (failed tests included), 64 on a wrong command line or a refused config.

A CI job that runs the same tests more than once, such as once plain and once with a build tag and a variable that sends them through a connection proxy, declares each further pass as a variant (`variants` in the config).
Each pass is recorded into shards of its own, and `merge` gives each test one record of what it did in every pass. See [docs/config.md](docs/config.md#variants).
Where the config names the functions by which a test meets what such a pass changes (`metBy`), a plan of the pass leaves out the picked tests that surely come to none of them: they would only repeat the first pass.

## Configuration

A repository describes itself in `.testimpact.yaml` at its root: the files whose change must run every test, the files that need no test, shared state, generated code, its test kit, its CI names.
Without the file, the neutral defaults hold: where nothing says what a changed file reaches, every test runs.
Commit the config before you record the first maps: a change to it makes every plan full.

## Using it in CI

- **On every push to the trunk**, record each module and merge its shards into a map, and publish the map as an artifact.
  Once the gate plans, the same job can record every test (`plan -every`) and hold it against the gate's selections (`selections`, `backstop`), and with impact levels run `attribute` and `levels`.
  In a large workspace, record what the landing reaches and run the other tests with `go test` (`plan -rest`, `run -rest`): [docs/after-merge.md](docs/after-merge.md) has the complete workflow.
- **On a pull request**, `fetch` the map, then `plan -base "$(git merge-base origin/main HEAD)" -head HEAD -trunk origin/main`: only the files the pull request changed are judged, and a changed function body by the blocks each test executed.
  The base, the map's commit and the trunk must be in the clone (`fetch-depth: 0`).
- **Before a pull request**, where one changed line picks nearly every end-to-end test and a merge queue runs all that is picked, an earlier run of the change may ask for less: `plan -related` narrows the plan to the tests of the services that the change touches, and the plan lists the others.
  The config says what a service is: see [docs/config.md](docs/config.md#related).
- **Start with `action -mode shadow`**, and switch to `on` once shadow runs show no misses.
- **With Nx**, Nx decides which projects a change affects and testimpact which tests of those projects run: see [docs/nx.md](docs/nx.md).

### CI on GitHub-hosted runners

A sketch for a workspace with the modules `libs/greet` and `services/hello`.
Two workflows: one records the maps after each push to the trunk, one plans and runs the tests of a pull request.

`.github/workflows/record-maps.yml`:

```yaml
name: record-maps
on:
  push:
    branches: [main]
permissions:
  contents: read
concurrency:
  group: record-maps        # one recording at a time
  cancel-in-progress: false
jobs:
  record:
    runs-on: ubuntu-latest
    strategy:
      fail-fast: false
      matrix:
        module: [libs/greet, services/hello]   # testimpact modules lists them
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: go.work
      - run: go install github.com/forgecart/test-impact/cmd/testimpact@latest
      - id: record
        env:
          MODULE: ${{ matrix.module }}
        run: |
          slug="${MODULE//\//-}"
          testimpact record -module "$MODULE" -out shard.json.gz
          testimpact merge -out "$slug.json.gz" shard.json.gz
          echo "slug=$slug" >> "$GITHUB_OUTPUT"
      # fetch looks for the artifact test-impact-map-<module, with - for each />.
      - uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2
        with:
          name: test-impact-map-${{ steps.record.outputs.slug }}
          path: ${{ steps.record.outputs.slug }}.json.gz
```

`.github/workflows/tests.yml`:

```yaml
name: tests
on:
  pull_request:
permissions:
  contents: read
  actions: read             # fetch lists and downloads the map artifacts
jobs:
  test:
    runs-on: ubuntu-latest
    strategy:
      fail-fast: false
      matrix:
        module: [libs/greet, services/hello]
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          fetch-depth: 0    # the map's commit, the base and the trunk must be in the clone
          persist-credentials: false
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: go.work
      - run: go install github.com/forgecart/test-impact/cmd/testimpact@latest
      - name: Plan and run
        shell: bash
        env:
          GH_TOKEN: ${{ github.token }}
          MODULE: ${{ matrix.module }}
          MODE: shadow      # "on" once the shadow runs show no misses
        run: |
          base="$(git merge-base origin/main HEAD)"
          # Without a map the plan is full and says why.
          testimpact fetch -repo "$GITHUB_REPOSITORY" -module "$MODULE" \
            -branch main -workflow .github/workflows/record-maps.yml -out map.json.gz || true
          testimpact plan -module "$MODULE" -map map.json.gz \
            -base "$base" -head HEAD -trunk origin/main -out plan.json
          case "$(testimpact action -plan plan.json -mode "$MODE")" in
            picked) testimpact run -plan plan.json ;;
            none) echo "the change reaches no test of $MODULE" ;;
            every | affected) (cd "$MODULE" && go test -count=1 ./...) ;;
            shadow)
              status=0
              (cd "$MODULE" && go test -count=1 ./...) 2>&1 | tee test.log || status=1
              testimpact compare -plan plan.json -log test.log -summary "$GITHUB_STEP_SUMMARY"
              exit "$status"
              ;;
          esac
```

Notes:

- `fetch` trusts a map only from a run of the recording workflow, for a push to the trunk, in this repository, and only when the map names that run's commit.
- `record` fails when a test fails. The map of the last push that recorded cleanly then stays the newest, and the plans judge every change since it.
- With `otherFiles: full`, the default, a change to a workflow file no rule lists makes every plan full: list such files in the config.
- [docs/levels.md](docs/levels.md#ci-wiring) has the full recording workflow, with `backstop`, `attribute` and `levels`, and a gate with impact levels.
- A burn-in of the picked tests (`run -count 5` under `-shuffle=on -race`) is sketched in [docs/nx.md](docs/nx.md#burn-in-of-the-picked-tests). Keep `-race` out of the recording job's `GOFLAGS`.

## Limitations

- `record` runs on Linux only: it uses inotify, cgroup v2, pidfd and `/proc`. A large repository may need a higher `fs.inotify.max_user_watches`.
- The workspace must be a `go.work` workspace whose modules are directories under the root, each with the import path of one prefix plus its directory, or the path the config's `module.paths` gives it.
  A module at the root (`use .`) is not supported, and neither is a repository without `go.work`.
- Only Go tests are recorded, each top-level test in a process of its own, so a recording takes longer than `go test`.
  JavaScript, TypeScript or browser tests are not recorded; they come in through `import`, as coverage profiles of the Go program they ran against.
- The kernel's notice of an open names no process. While tests run side by side, a file one of them opens is credited to every test running then, and the reason says `ran beside other tests`: such a test may run for a file it never read.
  A test that failed or saw many files beside others is recorded again alone.
- A child process of the test's own binary that ends before the test does is recorded with the test.
  Whether it returns from its tests, fails or calls `os.Exit` does not matter, nor whether the test, a shell or another such process starts it.
  Some leave no coverage: one that is killed, panics, still runs when the test ends, calls `os.Exit` in an `init` function, puts another program in its place (`syscall.Exec`), is given a `-test.gocoverdir` of its own, or calls `os.Exit` with a `GOCOVERDIR` of its own or an empty environment.
  The recording says so, and every plan picks the test.
- Not recorded, and nothing says so: the functions that other programs execute, and those that a `TestMain` executes after `m.Run`.
  Nor is a child process that cannot write to the recording's directory (it has another root directory or user), that cannot find it (a daemon with an environment of its own), or that ends before any `init` function of the tested package runs (an imported package ends it, say).
  With an `-overlay` in the recorder's `GOFLAGS`, only a child process that calls `os.Exit` with the test's environment is recorded.
  The files that all of them open are recorded.
- A test is judged by what it did when recorded: a path it takes only in some runs counts once a recording has seen it.
- Code that a landing since the map's commit changed, and that a change changes again without taking it back, picks the tests whose record holds it, or that execute code naming a declaration of it. A test that has come to execute a function of it since then is missed until it is recorded again.
  So is what a change takes back of something that is compared as one, where another part of it differs from the map's commit: a block of a function whose signature changed too or that holds a label, one of a file's `init` functions, one entry of a table, one key of a JSON file, one line of a text.
- A file that a test file embeds picks the tests of the package that name its variable. A test that comes to it in a way no name shows, such as a child process of the test binary started without `-test.run`, is missed ([the ways](docs/config.md#embedded-files)).
- A change of comments and blank lines alone picks no test for the code it moves: one that asserts a line number of that code (`runtime.Caller`, a stack trace, the `file:line` of a log) is missed.
- A test that executed none of the code generated from a changed `.proto` file is picked where code it executed, or its test files hold, has what the file declares at hand and can meet the change so, where it opened what is generated from the file, or where a lookup in the file's descriptor comes or changes with it.
  One that sees the change in another way is missed: through a library that reads the registry by itself, by a name that the code puts together or is handed, or by the fields of a Go type that it asks by reflection ([which tests, and which not](docs/config.md#generated)).
- An exported method that a type gains picks only the tests that may see it, and these are not found:
  - a test that renders a template whose text the program puts together (`"{{." + name + "}}"`), or reads from a database, from another machine or from a file that git does not track; or, in a dependency, one whose signs (`Delims`) another package sets;
  - a test that meets the method in generated code whose source changed since the recording and is not named in the config ([`generated.from`](docs/config.md#generated));
  - a test of code that takes reflect's `Method` or `Methods` as a value (`at := v.Method`), in place of calling it, in a dependency or in a file that does not import `reflect`;
  - a test that only since a landing runs code that names the type, as in every rule: its record is older than its code;
  - a package that no longer compiles though the type's own does, such as one whose tests import the type's package, where the file of the new method makes that import it in turn. `go vet ./...` compiles every package with its tests: let the gate run it.

  A method with a common name (`Name`, `Close`, `String`) stays a change of the type nearly everywhere, for some library asks for one.
  And a test whose binary links a library that lists the methods of a type, as `testify/suite`, `gomock` and `go-cmp` do, counts as one that may see any.
  So does one that executed code of the repository which calls a `Method` or a `Methods` in the way reflect's are called, or, in a file that imports `reflect`, takes one as a value, unless the file shows that it is another: the `Method` of an `*http.Request`, say, or a function of a package that the file imports.
- A package makes its own variables at start in the order they are written in, but each waits for those that its initialiser names, by itself or by the functions that it names.
  A change that has two of them change places, or that has such a function, a table of functions or a literal in a `sync.OnceValue` name another variable, may have two made the other way round. A test that tells the order of the two, as by what each registers, is not picked for it.
- State that one test process builds and others use, such as a template database, must be declared in the config (`shared`). No default can know it.
- A pass with other build tags or environment variables is seen only where the config declares it as a variant.
- A test that a variant's `metBy` leaves out of its pass may come to what the variant changes for the first time over a function that it did not execute before and that did not change itself. The recording after the merge finds it ([docs/config.md](docs/config.md#metby-the-tests-that-never-meet-the-variant)).
- A run of a plan that `plan -related` narrowed says nothing of the tests it left out: that one of them fails shows in the run that lands the change ([docs/config.md](docs/config.md#related)).
- Generated code must be in place before `record`. `record` refuses `-race` and coverage flags in `GOFLAGS`, since it sets the coverage of the test binaries itself.
- The order the packages start in is judged for tests built without `-coverpkg` and `-asan`: with either, the compiler makes a package run code at start that it does not run otherwise.
- The database rules are shaped for PostgreSQL, and need a test kit that writes use lines ([docs/kit.md](docs/kit.md)).
  Which objects a test drops or alters is read from the texts of its code, and from the statements the kit lists. A name the code joins to the statement (`"DROP TABLE " + name`), or a `DROP` in the body of a database function the test calls, is seen as a name alone, unless the kit lists the statement with the name in it.
- `fetch`, `selections` and `prlevels` speak to GitHub's REST API and read GitHub Actions artifacts only; `tell` files GitHub issues only.
  `backstop` and `levels` judge a landing by its merge-queue run (`merge_group`): without a GitHub merge queue, their failures are not judged and no level narrows.

These make the whole plan full, so every test of the module runs, with the reason:

- no map it can trust: none, one of another module, one whose commit the clone does not hold or, with `-trunk`, that the trunk does not hold, or, with `-variant`, one that holds no recording of the variant;
- a change to `go.work`, `go.work.sum`, `.testimpact.yaml` or a path the config's `fullRun` lists, but for a Go file's comments and, in Nx's own files, comments and inputs that only grew ([Nx](docs/nx.md#changes-to-nxs-own-files));
- with the `nx` section, a change to the module's project file, or to one of a directory above or inside it, beyond its comments and the `inputs` of a `test` or `lint` target that leaves no files ([Nx](docs/nx.md#changes-to-nxs-own-files));
- a changed file outside the module that no rule covers, with `otherFiles: full`, the default;
- a `go.mod` or `go.sum` whose module versions cannot be worked out, neither from the module cache nor with the job's own `GOPROXY`, or a moved module the selector itself is built with;
- a `.proto` file whose `go_package` lies outside the workspace;
- a file code is generated from, changed together with a module version;
- a shallow clone that lacks the base, the map's commit or the trunk.

So a pull request that changes the gate's workflow runs every test on each of its runs, and in the merge queue each time the queue builds it.
For a file that decides merely how the tests run, one such run is enough while the change stays as it was tested: mark its `fullRun` entry `once: true`, and name with `plan -proven <commit>` an earlier commit of the change that was tested in full and was green.
See [when that is right, and what it gives up](docs/config.md#once-one-green-run-is-enough).
Where a merge queue runs every test for such a file in any case, `plan -full-later` leaves that run to the queue, and a push runs only the tests the change reaches: see [what that asks of the queue](docs/config.md#leaving-the-full-run-to-a-later-run).

## Documentation

- [docs/config.md](docs/config.md): every key of `.testimpact.yaml`, its default and what is refused.
- [docs/after-merge.md](docs/after-merge.md): the run after a merge, which records what a landing reaches and runs every other test, with a complete workflow.
- [docs/levels.md](docs/levels.md): impact levels, the evidence that moves them, and their CI wiring.
- [docs/kit.md](docs/kit.md): the protocol a test kit speaks to report what each test used of its databases.
- [docs/nx.md](docs/nx.md): testimpact in a workspace that Nx runs through `@nx-go/nx-go`.

## Development

On Linux: `gofmt -l .`, `go vet ./...` and `go test ./...`.
CI runs these on GitHub-hosted runners, and builds the module for macOS, Windows and FreeBSD.

The message of a commit and the text of a pull request name who made the change: people, and our own builder where it took part (`Co-authored-by: factory-forgecart[bot] <359828196+factory-forgecart[bot]@users.noreply.github.com>`).
They name no tool.
Some programs write a line of their own into both, such as `Generated with …`: leave it out, CI refuses it (`internal/authors`).

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
