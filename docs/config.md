# Configuration: `.testimpact.yaml`

A repository tells testimpact about itself in one YAML file: its module paths, the files no recording can follow, its test kit, its CI names.
Every key is optional except `version`.
A repository without the file gets the neutral defaults, which favour running too many tests over running too few.

This page lists every key, with its type, its default and what is refused.
The examples use made-up paths.

## Where the file is read from

These subcommands read the config: `plan`, `record`, `merge`, `fetch`, `selections`, `backstop`, `attribute`, `levels`, `prlevels`, `compare`, `verdict`, `prune`, `run`, `modules` and `import`.
Each takes the file in this order:

1. The file that `-config <file>` names. A relative path is taken from the current directory.
2. Otherwise `.testimpact.yaml` under the workspace root (`-root`, default `.`), when it exists.
3. Otherwise the neutral defaults.

Each of them checks every section. Of the [`trust`](#trust) section, only `plan` acts on the mode, and only for a plan made with `-base`; and `levels`, which moves the shared level, and `prlevels`, which works out a pull request's own level; `verdict` and `attribute` read `checks.rerun`, and `verdict` reads `checks.base`.

The file is always read from the file system, never from git.
With `-head <commit>`, `plan` still uses the config in the working tree.
The one other config `plan` and `prune` read, from git, is that of the commit [`-proven`](#once-one-green-run-is-enough) names, for what that commit ran.
The command prints nothing about which file it read.

A change to the config itself runs every test:
`.testimpact.yaml` is always a full-run path, and so is the `-config` file when it lies under the root.
So commit the config before you record the first maps, or the first plans will all be full.

## How strictly it is read

The file is refused, with exit code 64 and a message that names the key, when:

- it is empty, or holds more than one YAML document;
- it has a key this version does not know, or the same key twice;
- a value has the wrong type. A number or a boolean where a text is wanted is refused, not converted: write `"1"` or `"true"` in quotes when you mean the text;
- `version` is missing or is not `1`;
- a value breaks the rules of its key, listed below.

A typo such as `fullrun:` is refused (`field fullrun not found`), never ignored.

Some checks need the tree, so they run when `plan`, `record`, `import` or `prune` looks at the workspace: see [`module.prefix`](#moduleprefix) and [`module.paths`](#modulepaths).

## Shared value rules

Several keys take the same kinds of values.

**Pattern.** A path under the root, with `/` between its elements. It takes one of three forms:

| form | matches |
|---|---|
| `<file>` | exactly that file, such as `Makefile` or `scripts/ci.sh` |
| `<dir>/` | every file under that directory, such as `.github/workflows/` |
| `**/<name>` | a file with that base name in any directory, such as `**/Dockerfile` |

A pattern is refused when it is empty, starts with `/`, holds a backslash or a `..` element, is not a clean path (`a//b`, `./a`), or holds a `*` anywhere else.
After `**/` comes one file name, with no `/` and no `*`: `**/*.md` is refused.
Only `shared[].paths` and [`related.sources`](#related) also take a prefix: the start of a path followed by one closing `*`, such as `internal/testdb/db_*`.
A few keys take a **file** only: the `<dir>/` and `**/<name>` forms are refused there.

**Directory.** A clean path under the root without a closing `/` and without `*`, such as `internal/testdb`.

**Path element.** One name with no `/`, `\` or `*`, and not `.` or `..`, such as `gen`.

**Function key.** `<file>#<Func>` or `<file>#<Type.Method>`, such as `internal/testdb/testdb.go#Open` or `internal/testdb/testdb.go#DB.Seed`.
The file is a clean relative path; the function part is one or two Go identifiers.

**Reason** (`why`). A text that is not blank. It reaches plans as `<file> changed: <why>`, so write what the path decides.

**Environment variable name.** Matches `[A-Z_][A-Z0-9_]*`.

**Duration.** A whole number of at least 1 followed by `m`, `h` or `d`, such as `90m`, `24h` or `7d`.
`1w`, `0h`, `24` (no unit) and `1.5h` are refused.

## Keys

### `version`

| type | default | refused |
|---|---|---|
| integer | none: required | missing, or any value but `1` |

New optional keys may be added under version 1. A key whose meaning changes needs a new version.

### `module.prefix`

| type | default | refused |
|---|---|---|
| text | derived from `go.work` | not ending in `/`; starting with `/`; holding a space, a tab or a backslash |

testimpact needs every module of `go.work` to have the import path `<prefix><directory>`, such as `example.com/shop/` and `libs/payments` for `example.com/shop/libs/payments`, but for the modules that [`module.paths`](#modulepaths) names.
Without the key, the prefix is derived from the first module of `go.work` that `module.paths` does not name, and must fit every other such module.
With the key, every module that `module.paths` does not name is checked against it.

These are refused, by `plan`, `record` and `import`, and by `prune` for the module it judges:

- a tree without `go.work`;
- `use .`: a module must be a directory under the root, and the root module is not supported;
- a module outside the root (an absolute path, or one under `..`);
- a module whose `go.mod` names no module, or a `go.work` that uses no module;
- a module whose path is not the prefix plus its directory, and that `module.paths` does not name.

The check matters: coverage of code outside the prefix and the modules of `module.paths` is not recorded, so a wrong prefix would hide a whole module from every map.
`compare`, `verdict`, `run -rest` and, for a test that failed there, `attribute` derive the prefix too when the config gives none.

### `module.paths`

The modules whose import path is not the prefix plus their directory, such as an SDK module with a path of its own: each module's import path, by its directory.

| type | default | refused |
|---|---|---|
| map of directory to import path | `{}` | a key that is not a directory; a value that is not an import path |

```yaml
module:
  paths:
    sdk/go: example.com/sdk
```

A module named here keeps its own import path: a package `example.com/sdk/client` is the directory `sdk/go/client`, and the other way round.
The recording takes coverage of its packages beside those of the prefix, so its functions are in every map, and the plans read its import paths as those of its directories.
The other modules still follow `module.prefix`, which is derived from them where the config gives none.
Where modules nest, a package is the innermost module's, as Go has it.

Each value must be the path the module's `go.mod` names: `go.mod` decides a module's path, and the config only says that the module is the exception.
Beside the refusals of [`module.prefix`](#moduleprefix), these are refused by the same subcommands:

- a directory that is no module of `go.work`;
- a path that is not the one the module's `go.mod` names;
- every module of `go.work` named, and no `module.prefix` to hold the rest of the import paths to.

### `fullRun`

A list of paths whose change runs every test of the planned module.

| key | type | default | refused |
|---|---|---|---|
| `path` | pattern | required | see patterns |
| `why` | reason | required | blank |
| `selector` | boolean | `false` | |
| `recordingOnly` | boolean | `false` | |
| `gateOnly` | boolean | `false` | `true` beside `recordingOnly` or `selector`, on a path of a built-in rule, or where it marks the file of `github.mapWorkflow` |
| `except` | list of globs | `[]` | see below |
| `once` | boolean | `false` | `true` beside `recordingOnly`, or on `go.work` or `go.work.sum` |

Default: `[]`.

These built-in rules always come first, and no config removes them:

| pattern | why |
|---|---|
| `**/go.mod`, `**/go.sum` | a module's requirements decide what every test binary is built from |
| `go.work`, `go.work.sum` | the workspace decides which modules every test binary is built from |
| `.testimpact.yaml`, and the `-config` file when it lies under the root | the selector's config decides every rule |

A changed `go.mod` or `go.sum` is judged by the module versions the two trees resolve to, when those can be worked out; only when they cannot does every test run.
The go command works them out from the machine's module cache, without the network.
Where that lacks a module, as it may lack one that the change adds, the go command is asked once more with the job's own `GOPROXY`, for two minutes at most.
It is asked in a directory of its own that holds the module files alone, so your clone stays as it is.
Where that fails too, the plan's reason has what the go command said both times.
It is not asked once more where the `go.mod` of a module of the workspace names a branch, or a part of a version such as `v1.2`, in place of a version: the proxy would say what that is today, and not what it was when the map was recorded.
A `go.mod` under one of your own `fullRun` paths always runs every test, unless the rule's `except` leaves it out, or the rule is marked `once` and an earlier or a later run is enough.

Your rules are read after the built-in ones, in the order you list them.
The first rule that matches gives the reason.

- `selector: true` is for a path that holds the selector's own code, when the selector is built from inside the repository.
  A `_test.go` file under the path does not trigger the rule: Go builds a test file into its own package's test binary only, so the selector is built without it.
  Such a file is judged like any other test file.
- `recordingOnly: true` is for a path that only the recording reads, such as the recording's own workflow file.
  The rule applies to plans made without `-base` (the plans of a recording), and is skipped by plans made with `-base` (the plans of a change under review).
  When it is skipped, the file is judged like any other file, and so `otherFiles: full` makes the plan full.
  To keep such a file from running every test in review, list it in `quiet` as well.
- `gateOnly: true` is for a path that only the gate reads, such as the gate's own workflow file: how a test is recorded does not depend on it.
  [`plan -rest`](after-merge.md), beside whose recording every other test runs plainly, then asks for no recording of every test.
  The file is judged like any other file there: it picks the tests that opened it. `otherFiles: full` does not take it. The plan's notes name it.
  Every other plan is of every test when it changes, marked or not.
  Do not mark a script that the recording's workflow runs too.
  The recording's own workflow, [`github.mapWorkflow`](#github), cannot be marked, alone or with its directory. A marked directory may hold it where `except` names it, or where an entry without the mark takes it too.
- `except` leaves files of a rule's directory out of the rule, such as a `doc.go` that holds only the package's comment, or the package's test files.
  A file it names is judged like any other file: a Go file by the functions the tests executed, any file by the tests that opened it.
  A later rule may still take it.
  Each entry is a glob of Go's `path.Match` (`*`, `?`, `[a-z]`): one without a `/` matches a file's name in any directory under the rule's, one with a `/` matches the file's path under the rule's directory (`testdata/*.json`).
  Refused: `except` on a rule whose `path` is not a directory (`<dir>/`); an empty entry; one that starts or ends with `/`, holds a backslash, `**` or a `..` element, or is not a clean path; one that is no glob (`[doc.go`).
  Leave out only files that decide nothing beyond what the map follows: a file the command that runs the tests reads as text still decides how the tests run.
- `once: true` is for a path that decides merely how the tests run, such as the gate's workflow or script.
  One green run of every test with the file's content is then enough: [an earlier one](#once-one-green-run-is-enough), or [one to come](#leaving-the-full-run-to-a-later-run).

No `fullRun` rule takes a changed Go file of a package (no test file, and none under `testdata` or named, or in a directory named, with a leading `.` or `_`) whose change is in its comments and spacing alone: the go command builds the same code from both versions.
Such a file is judged like any other file: it picks the tests that opened it, and the tests of the packages that embed it.
What the go command reads of a comment counts as code: a `//go:` directive (a build constraint, an embed pattern), a `// +build` line, a `//line` directive, cgo's `//export` and `//extern`, every comment of a file that imports `"C"`, and where a line ends (a split line may end a statement).
So does where such a comment stands: a directive that shares its line with code is none, and fails the build.
So does every comment of a file with one that `go vet`, which `go test` runs, refuses: a `// +build` line where the go command looks for none, any other line comment that names `+build` where it looks for one (above the comments that adjoin the package clause, and above the first between `/*` and `*/`), or a build constraint on a line of its own between `/*` and `*/`.
So does code that a landing changed between the map's commit and the change's base and that the change takes back, though the file then holds the code the map knows.
Where the code stands does not count: a comment or a blank line that comes or goes moves the code below it, and no rule picks a test that asserts a line number of that code (`runtime.Caller`, a stack trace, the `file:line` of a log).
A test file is left out because an example's `// Output:` comment is what the test asserts; a new or a removed file under a rule still runs every test.

With the [`nx`](#nx) section, no `fullRun` rule takes a change of `nx.json` or of a project file that is in comments (keys that start with `//`) and in inputs that only grew ([which those are](nx.md#changes-to-nxs-own-files)).
Nx then takes an older result less often, and a target that runs, runs as before.
An input that came with the file it names is none of these, nor is one that names no file: such a change still runs every test, and so does any change of a file that a code generator has among its inputs by name.
Such a file picks the tests that opened it; `prune` keeps every job for it all the same.

```yaml
fullRun:
  - path: Makefile
    why: "it decides how every test is built and run"
  - path: scripts/ci/
    why: "the CI scripts decide how every test runs"
  - path: tools/gate/
    why: "it decides which tests the gate runs and how"
    except: [doc.go, "*_test.go", "testdata/*.json"]
  - path: .github/workflows/tests.yml
    why: "it decides how CI runs the tests"
    once: true
    gateOnly: true
  - path: .github/workflows/record-maps.yml
    why: "it decides how the maps are recorded"
    recordingOnly: true
quiet:
  - .github/workflows/record-maps.yml
```

#### `once`: one green run is enough

A pull request that changes the gate's workflow runs every test for it on each of its runs, and in the merge queue each time the queue builds it, with the same workflow each time.
`-proven <commit>`, a flag of `plan` and of `prune`, names an earlier commit of the same change that was tested in full and was green.
A rule marked `once` then says nothing of a changed file when both of this holds:

- the commit changed the file: it differs between the commit and its merge base with `-trunk` (by default `-base`), and between the commit and its parent. The gate may have judged the commit from either of the two, so a file counts only where it ran every test for it both ways;
- the commit's own config ran every test for it, by a rule marked `once` or not. A rule that landed since does not count.

And the commit is used only where all that it was tested with is still there: every file that it changed since that merge base, one of a rule or any other, is in the tree under test as it is in the commit, with the same content and mode, or is in neither.
Every test there was has then passed with the marked file and with the rest of the change.
So the file is judged like any other: it picks the tests that opened it, and a Go file the tests that executed what changed.
`otherFiles: full` does not take it.
The plan's notes, which its log prints, name each such file and the commit.

Otherwise the plan is as without the flag, so every test runs for the marked file, and a note says why.
That is so where

- a later push changed one of these files again, or took code back that the commit had;
- an entry ahead of this one left the merge queue: the queue builds its entries on one another, so the commit had the changes of that entry too;
- a landing changed one of these files as well.

What the plan says of the other files stays as it is.
Every test still runs for another file of a rule, and for a file that a rule without `once` takes too.
A changed `go.mod` or `go.sum` of a module of `go.work` is judged by its versions all the same.
One of a module that `go.work`, or a module of it, takes in by a `replace` with its directory runs every test.
So does any marked one where such a `replace` names an absolute path, one outside the repository or one over a symbolic link: it may take in that module.
In `prune`, a marked file that the commit answers for keeps no job, unless `nx.jobInputs` lists it.

**Which files to mark.** Those that decide merely how the tests run: the gate's workflow, its script, the version of the selector.
Do not mark what goes into the code or the data under test: a code generator, the version of a library or of a test server, a script that fills a database.
What such a file does depends on the code it meets.
Which rules are marked, the config of the tree under test says.

**The pin of a tool.** For a `go.mod` or `go.sum` the mark also counts after the landing.
What a test file's new import does at start is judged against what the test binary linked when the map was recorded.
A landing since then that changed a `go.mod`, a `go.sum`, `go.work` or `go.work.sum` may have changed that, so the import picks every test of its package until a map knows the landing.
That goes for the pin of a tool too, for the tool may generate code that the repository does not hold.
A marked one does not count, except where the tests are built with its module: `go.work` uses it, or a `replace` takes it in, as above.
For this, testimpact reads `go.work` and the `go.mod` files alone.
The tests may be built with a module in another way: because `GOWORK` names another workspace file, or because `GOWORK=off` goes with `-modfile=<dir>/go.mod`.
Where the `go.mod` of such a module is marked, a test may be left out.
So do not mark it, nor one from which your CI takes the Go release.

**The config's own file** is not marked, and a change to it runs every test in every run.
To mark it, list it by its own path; a directory or a `**/` pattern that covers it does not count:

```yaml
fullRun:
  - path: .testimpact.yaml
    why: "it decides which tests a change picks"
    once: true
```

The config decides what every other file picks.
So once a run with a new config was green, the later plans of the change go by the new config alone: what it made `quiet`, say, runs no test in any of them.

**What you give up.** What landed between the green run and the tree under test, code or another file that decides how the tests run, has not run with the changed file, except for the tests the plan picks.
A landing that takes an earlier one back is one of these too, and so is an entry of the queue that went ahead of this one since.
A workflow that gives the tests less memory, say, may be green with the code of its day and give too little for a test that landed since.
Such a failure shows later: in a run that picks the test, or in the recording of every test after the landing (`backstop`) where that uses the file too.

**Which commit to name.** testimpact takes your word that the commit's run was green: that the gate ran all that its plans asked for, in every module, and that all of it passed.
Those plans may themselves have been made with `-proven`, but not with [`-full-later`](#leaving-the-full-run-to-a-later-run): such a plan did not ask for every test, and its notes say so.
**A caller that passes `-full-later` in its pushes must never name the pull request's head**, nor any other commit that a push tested.
In a merge group, name the queue's own newest green run of the same pull request (the job needs `actions: read`):

```sh
# The branch of a merge group is gh-readonly-queue/<trunk>/pr-<number>-<sha>, with the commit it is built on.
entry="${GITHUB_REF_NAME%-*}-"
# The newest green run of this workflow, tests.yml, for the same pull request.
# Where GitHub gives no answer, the plan is made without the commit.
proven="$(gh api "repos/$GITHUB_REPOSITORY/actions/workflows/tests.yml/runs?event=merge_group&status=success&per_page=100" \
  --jq "[.workflow_runs[] | select(.head_branch | startswith(\"$entry\")) | .head_sha][0] // empty")" || proven=""
# The branch of that run is gone, so its commit is fetched by its sha.
if [ -n "$proven" ]; then git fetch --quiet origin "$proven" || proven=""; fi
testimpact plan -module "$MODULE" -map map.json.gz -base "$(git merge-base origin/main HEAD)" -head HEAD -trunk origin/main \
  -proven "$proven" -out plan.json
```

The clone must hold the trunk's history (`fetch-depth: 0`).
In a private repository the fetch needs the job's token: with `persist-credentials: false` the script names no commit.
The commit of a group that squashes does not descend from the one named, and need not.

On a later push to a pull request whose pushes do not pass `-full-later`, name the commit that the newest green run of an earlier push checked out.
For the event `pull_request` that is the merge of the pull request into the trunk of the time, `GITHUB_SHA` in that run, and not the pull request's head, which that run did not test.
GitHub's list of runs names the head alone, so the gate has to keep the commit itself.
A head of several commits answers only for the files that its last commit changed.

**From where to judge an entry of the queue.** Judge each from its merge base with the trunk, as the script does.
Its plan then holds the files of the entries ahead of it too, and an entry that is green can land with them.
With `-base` at `merge_group.base_sha`, the entry ahead, the plan holds the entry's own files alone.
That is safe only where every entry must pass on its own: nothing in the plan says that the entry ahead is red.

An empty `-proven` names no commit.
A commit is not used either where it answers for no changed file, such as one that landed, where the clone does not hold it, where it has no config this version reads or no single merge base with the trunk, where that merge base is not in `-base`, and in a plan without `-base` (the plan of a recording).
The plan is then as without the flag, and a note says why: that is never an error.

#### Leaving the full run to a later run

Where a merge queue tests every change before it lands, a push to a pull request need not run every test for the gate's workflow: the queue does.
`-full-later`, a flag of `plan` and of `prune`, says so: a later run of the same change, planned without the flag, runs every test for its files marked `once`, and the change cannot land without that run.
A rule marked `once` then says nothing of a changed file, whatever the file holds.
The file is judged like any other, as above, and the plan's notes, which its log prints, name it:

```
testimpact: -full-later: .github/workflows/tests.yml changed: a later run of this change runs every test for it before it lands (once), so it is judged as any other file here
```

Give the flag to `prune` as well where a matrix is pruned: a job that only such files reach is then left out of it, unless `nx.jobInputs` lists one of them.
Nothing else changes: every test still runs for a file that a rule without `once` takes too, for `go.work` and for the module's own project file, and a changed `go.mod` of a module of `go.work` is judged by its versions.
A command line with both `-full-later` and `-proven` is refused, and so is `-full-later false`: write `-full-later=false`.
A plan without `-base` does not use the flag, and a note says so.

**When to use it.** At the pushes to a pull request, and never in the queue.
In a run of GitHub's merge queue (`GITHUB_EVENT_NAME` is `merge_group`) the flag is refused, for the change lands after it and no later run is left:

```sh
# main is the branch that the merge queue guards.
later=false
if [ "$GITHUB_EVENT_NAME" = pull_request ] && [ "$GITHUB_BASE_REF" = main ]; then later=true; fi
testimpact plan -module "$MODULE" -map map.json.gz -base "$base" -head HEAD -trunk origin/main \
  -full-later="$later" -out plan.json
```

For a push that is to run every test, leave the flag out.

**Be sure of the later run.** testimpact takes your word for it: it cannot see that run.
No change may land without it: not into a branch that has no queue, not by a merge past the queue, and not through a queue that takes over the result of a push.
A pull request that is moved to a branch without a queue keeps the green check of its last push, so have the gate run again then (the event `pull_request`, type `edited`).
The run must judge the whole change, without `-full-later`.
Nor may it name with `-proven` a commit that was judged with `-full-later`: that gate passed without the run of every test, and the change would land without one.
So the queue names its own earlier green runs alone, as [the script above](#once-one-green-run-is-enough) does, and never the pull request's head.

**What you give up.** A change to the gate that breaks a test the map does not pick is seen in the queue and not at the push.
A change to the config, or to the version of the selector, gives up more, for the push already chooses its tests by the new one.
Where that leaves out a test by mistake, also one that another file of the change breaks, only the queue runs it.
To run every test at each such push, do not mark the config's own file, nor the file with the version.

**Which rules are marked**, the config of the tree under test says, here too: a mark that the change itself adds counts.
No change gets around the full run that way.
The later run goes by the same config, and without the flag a rule runs every test for its file, marked or not.
It also runs every test for the changed config, whatever the change did to the rules.
A landing in between may take the rule away, for `quiet` or with `otherFiles: reached`, or give the file to `tooling`, and so may an entry ahead where the queue judges from that one.
The later run goes by that, as every run does from then on, and then no run is of every test for the file.

### `tooling`

A list of files outside the Go code that stand behind one package, such as the script that pins the version of a test server a package wraps.

| key | type | default | refused |
|---|---|---|---|
| `path` | pattern | required | see patterns |
| `package` | directory | required | see directories |
| `why` | reason | required | blank |

Default: `[]`.

Tooling is read before every other rule, the built-in ones included.
A changed file picks every test that executed a function of `package`, with the reason `executed the package <package>, and <file> changed: <why>`.
When no test did, the file is listed among those that reach no test.

```yaml
tooling:
  - path: scripts/install-fake-s3.sh
    package: internal/s3test
    why: "the version of the fake S3 server"
```

### `shared`

State that the test processes share and one of them builds: for example a database template, migrated by the first test process that needs it and copied by every later one.
Only the recording of the process that built it holds the building code, and which test that was is chance.
So a change to the building code must reach every test that stands on the state.
This is the one thing the neutral defaults cannot know: declare every such piece of shared state.

| key | type | default | refused |
|---|---|---|---|
| `paths` | list of patterns or prefixes | required | empty list; see patterns |
| `package` | directory | required | see directories |
| `entry` | function key | required | see function keys |
| `builders` | list of function keys | `[]` | see function keys |
| `why` | reason | required | blank |
| `held` | boolean | `false` | `true` without `kit.hold` |

Default: `[]`.

A change to a Go file under `paths` reaches every test that executed `entry`.
Where the map does not hold `entry` at all, it reaches every test that executed any function of `package`, and the reason says so; a map that holds `entry`, as a map of tests whose binaries link `package` does, reaches only the tests that executed it, even none.

`held: true` says that the state is the kit's held fixture ([`kit.hold`](#kit)), which each package's holder makes for the package's tests.
Where the map keeps what a package's holder executed (`kit.hold.coverVar`), the change reaches the package's tests only where it touches what that holder executed: a function whose body changed in a block the holder executed (as the function rule judges a test's blocks), or one the map does not say the holder's blocks of.
A change beyond the bodies of functions (a declaration, a new import or one that changes what a name of the file stands for, an init function, a `//go:` directive, a build constraint) reaches every test that executed `entry`, as does any change for a package whose holder the map keeps nothing of, and for every package in a map recorded before holders were kept.
`builders` name the functions of `package` that build the state; a repository's own checks may hold that everything they reach by name lies under `paths` or under a `fullRun` path.
Where a share names them, a change to the bodies of functions alone reaches the tests that executed `entry` only where the builders reach a changed function by name, directly or through other functions; where they reach none, the file is judged as any Go file is, by the tests that executed what changed, and the plan notes that the share was not applied.
The reach follows, from each builder, what a reached declaration names: in its own package, in a package of the workspace it imports, and the `init` functions of each package it enters.
A method counts as reached where a reached body selects its name on any value, or its receiver's type is reached; a function its package, test files included, names other than as what a call calls is a value code anywhere may call, and counts as reached.
Every test that executed `entry` is reached as before wherever that cannot be shown: for a share without `builders`, or with `held: true`; for a file added or removed, one a path of the share names by itself rather than as a directory or the start of a name (list such a file for what no name leads to, as migrations a migrator opens through an `fs.FS` value), or one a package embeds; for a change beyond the bodies of functions (a declaration, a package-level variable, a new import or one that changes what a name of the file stands for, an `init` function, a `//go:` directive, a build constraint, a method that came, went or changed its signature, a version that does not parse); and where a builder is declared in neither tree or a file the reach reads does not parse.
A file under the paths of more than one share is judged by each.

```yaml
shared:
  - paths: [internal/testdb/, db/schema.go]
    package: internal/testdb
    entry: internal/testdb/testdb.go#Open
    builders: [internal/testdb/template.go#buildTemplate]
    why: "the template database every test copies"
```

### `registries`

Package state that `init` functions fill through listed functions, and that only listed functions read.
Normally a change to an `init` function reaches every test whose binary links the package.
When every statement of the `init` functions of the changed file, before and after, is a call of a writer of a listed registry, the change reaches only the tests that executed a reader, plus the cheapest test of each binary that links the package.

| key | type | default | refused |
|---|---|---|---|
| `package` | directory | required | see directories |
| `var` | Go identifier | required | not an identifier |
| `writers` | list of exported function names | required | empty list; a name that is not exported |
| `helpers` | list of unexported function names | `[]` | a name that is exported |
| `readers` | list of function keys | required | empty list; see function keys |
| `acts` | `at-start` or `on-call` | `at-start` | any other value |
| `enumerators` | list of function keys, of any package | required with `acts: on-call` | missing there (write `[]` for none); given with `at-start`; see function keys |
| `why` | reason | required | blank |

Default: `[]`.

`var` is the package-level variable that holds the state; it names the registry in the plans' reasons.
`helpers` are the unexported functions the writers call to add an entry.
When the map does not hold a reader, the narrower rule is not used.
Nor is it for a recording that carries the tests it does not pick (`plan` without `-base`): each test runs the writers when its process starts, and its record must say so for a later change to a writer.

```yaml
registries:
  - package: internal/plugins
    var: registered
    writers: [Register]
    helpers: [add]
    readers: [internal/plugins/plugins.go#All]
    why: "only All reads the registered plugins"
```

`acts` says when an entry does something.
With `at-start` it acts as soon as a program that reads the registry starts, as a job does that a clock starts: every test that starts such a program runs the new entry, and the readers' tests are the right answer.
With `on-call` it does nothing until a caller names it, as a command, a route or a handler does. By that word you say of the registry:

- the start of a program only hands the entries on, each under its name, and fails where an entry is wrong or its name is taken: no entry replaces another, and none changes what another does. A function that stands in a field of an entry, or a method of the entry, runs only when the entry is called;
- a function that goes through all the entries for whoever asks, or through all the names an entry may be called by, is listed under `enumerators`: a list of the commands for the user, or of the methods of a contract that a test calls one after the other. One that only a test file declares is listed by that file;
- a test that expects a name to be refused as long as nothing registers it goes through such a function too, or changes together with the entry.

A change that only adds entries to such a registry can then reach fewer tests, at the level `on-call` of the rule `registration` ([`trust`](#trust)):

- the tests that executed an enumerator, and those whose own test code, directly or through the package's test files, names the variable, a reader that they executed and that hands them what it reads, or a writer: what a test registers may have the name of the new entry. What a test file registers as the test process starts does not count: every test of the binary shows that alike;
- the cheapest test of each binary that links the package, and for each reader the cheapest test of each such binary that executed it: a program that does not start fails in every test alike. An entry that is wrong in one mode of the program alone shows only where one of these tests starts that mode: list the functions by which each mode reads the entries.

The other readers' tests are left out. At the wider levels they run too, and so they do at every level for an entry that changed, went or moved.
The same level judges a package that a file imports for the first time by its entries, where registering into listed registries is all it does at start, and no other package starts at another point for it or none that can tell; at the wider levels every test whose binary links it runs.

What the source can show, the selector checks in the tree under test, whenever such an entry is new:

- each writer only stores what it is handed. It, and the functions of the package that it calls, may append to the registry's variable or a field of it, set a key of a map there after a look that panics where the key is taken, hold a mutex, read what is there, make values, return and panic. What is there may only make it panic: where it returned, or left the entry out, the first of two entries of one name would stay, and that may be the new one. It may not call what it is handed, start a goroutine, use a channel, write anything else, or return what it saw;
- no other function of the package comes to the entries but the listed readers and enumerators. List every function that names the variable and does more than store, and every one that calls a listed function that hands on what it reads, by a result that is no error or by what it takes: a reader where a program calls it as it starts, an enumerator where a caller asks for the entries. What a listed function hands on to another package is not followed, nor what a method hands on that is not one of the variable's type;
- the variable is not exported, its initialiser names no other variable of the package, and each enumerator is declared.

A setting that does not hold is refused, not the plan: the entry reaches every test whose binary links the package, as if the registry were not listed, and the reason names the function and what it does.

An entry may be a function, handed to the writer as it is or by a variable that holds it, that the program calls as it starts to add what the entry stands for.
A new one that may do more there reaches the readers' tests at every level, and the reason says what it does: it, or a function or a method of its package that it calls or names, names a variable of the package, starts a goroutine, sends to a channel, calls a function that it is handed or holds, sets a field of what it is handed, or takes something out of it.
A function that it puts in a composite literal, as the handler of a route, does not count: it runs when the entry is called. Nor does what it appends to a list that it is handed, or puts there under a key: that is what it adds. Code of other packages is not read.

```yaml
registries:
  - package: internal/commands
    var: commands
    writers: [Register]
    readers: [internal/commands/commands.go#Open]
    acts: on-call
    enumerators: [internal/commands/commands.go#Names]
    why: "a command runs only for a caller that names it, and only Names lists them"
```

### `otherFiles` and `quiet`

| key | type | default | refused |
|---|---|---|---|
| `otherFiles` | `full` or `reached` | `full` | any other value |
| `quiet` | list of patterns | `[]` | see patterns |

`otherFiles` decides what a changed file reaches when no rule says.
Such a file is not a `.go` file, not a `go.mod` or `go.sum`, lies outside the planned module, and none of these lists it:
a `tooling` or `fullRun` rule, `quiet`, the sqlc keys (a query file or a config of sqlc, not a schema file), a `.proto` file code is generated from (see [`generated`](#generated)), the Nx project file (with `nx` set), a database file in a map that holds a catalog, or a `//go:embed` pattern of a package in the map.

- `full`: the plan is full, with the reason `<file> changed: no rule of the config says what it reaches (otherFiles: full)`.
  It is full even when a test opened the file: a script a test opens may still decide how every test runs.
- `reached`: the file picks the tests that opened it when they were recorded, and the tests that executed the packages that embed it, like any other file (see [embedded files](#embedded-files)).

`quiet` lists files that `otherFiles: full` lets through, so that they are judged like any other file: documentation, say.
A quiet file still picks the tests that opened it.

Start with `full`. Add `quiet` and `fullRun` entries as full plans show you which files they come from.

```yaml
quiet:
  - README.md
  - docs/
  - CHANGELOG.md
```

### Embedded files

A changed file that a package's `//go:embed` pattern takes picks the tests that executed the package.
Where only `//go:embed` directives of the package's test files take it, and no directive of its other Go files does (in the tree under test, nor in the map's commit for one of them that changed), it picks tests of the package alone: the go command builds a test file into the test binary of its own directory only, the files of the package and of its external test package (`package p_test`) into the same one, so a test of another package never links the variable, whatever it executed of the package.
Of the package's tests it picks those that name the variable, directly or through other declarations of the test files, with the reason `references <helper>, which references the //go:embed variable <variable> of <file>, ...`.
Where no test does, all that the file can break is the build of the test binary, and the cheapest test of the package is picked, which shows it as any other would.
Where a directive of the package's other Go files takes the file as well, it picks these tests, and beside them the ones below.
A test that opens the file by its name is picked for what its record says, as for any file.
A record that is older than the code its test runs, for a landing changed that code after the map's commit, does not say what the test opens now: such a test of the package is picked too, at every level of `stale` ([levels](levels.md)).
A Go file outside `testdata` is code, and an older record is trusted for it.
All this holds for a file that was removed as well; it does not for an imported map, or where a Go file of the package does not parse, which leave the rule as below.
Every test of the package is picked instead, with a reason that ends `(every test of the package stands for it: <why>)`, when:

- the file is new, unless it is a Go file outside `testdata`: a test may have looked for it in vain when it was recorded, as a fuzz target does for its first corpus file or a test for a file it can do without, and no recording shows that.
  Once these tests are recorded with the file, the map knows which of them open it;
- the directive stands before no variable of its own, before a blank one or before an exported one;
- a Go file of the package that is no test file names the variable, or a declaration of the test files that reads it: any test may run that code, which builds together with the test files alone;
- `TestMain`, an `init` function of a test file, or the initialiser of a variable that calls, receives or may fail reads the variable: each runs when every test starts;
- a method that a test file gives to a type of the package's other code, or to an alias, reads it: that code may call it through an interface;
- a Go file of the package, a test file or not, holds the flag `test.run` in a string: by it a test starts another one in a child process;
- a test file carries the mark of generated code, or [`generated.dirs`](#generated) lists the package;
- a Go file of the package holds a `//go:linkname` directive or imports `"C"`.

Names and recordings do not show every way to such a file.
A test that breaks in one of these is missed:

- it starts its own binary without `-test.run`, so that the child process runs every test;
- it starts another test through a function of another package, which holds the flag, and does not name that test in full.
  The flag is not seen either where the package's code puts it together (`"-test"+".run="`, `fmt.Sprintf`) or reads it from a file;
- it runs code of another package that uses an exported declaration of the test files, and so builds within this test binary alone;
- it runs code of another package whose `//go:linkname` directive names the variable, or a declaration that reads it;
- it only asks after the file with `os.Stat` and never opens it, which the recording does not see, and the file was removed or has another size;
- it opens a Go file outside `testdata` by its name, and did not when it was recorded: the file was not there, or a landing changed the test since.

Where the pattern stands before an unexported variable, the package's own source can say which functions read it, and the file picks only the tests that executed one of them:
a function that names the variable (one that returns it or hands it to another function among them), a function that names a package-level variable initialised from it without a call (`var sources = []fs.FS{files}`), and a function literal of such a variable.
A function that the variable is handed to, or that calls a reader, needs no name of its own: the recording saw the reader run in the same test.
Every test that executed the package is picked instead, as before, when any of these holds; where the variable was found, the reason ends with which:

- the file was removed, or it was added and [`keyedEmbeds`](#a-new-file) does not list it, or no `//go:embed` variable of the package's source takes it;
- a `//go:embed` directive of a test file of the package takes it as well, or a test file names the variable or one that holds it;
- the variable, or a variable that holds it, is exported or blank, or is named by a `//go:linkname` directive;
- an `init` function reads it, or the initialiser of a package-level variable reads it with a call (`var parsed = parse(files)`): each runs when any process that links the package starts;
- it is handed to `reflect` or `unsafe`;
- a Go file of the package does not parse, or a landing changed one in more than its comments since the map's commit, whether or not the change edited it too;
- the change edited a Go file of the package in more than its functions, declarations and imports (a `//go:` directive, a build constraint, an import that gives a name of the file another meaning), or one that is generated code or imports `"C"` in either version;
- the map holds no function of the package, or is an imported one, or `shared` lists a Go file of the package;
- a reader is one a test executes in one run and not in another, unless the level is `sometimes=function` ([levels](levels.md)).

A comment the go command reads or `go vet` refuses counts as code here, as under [`fullRun`](#fullrun), and so does every comment of a file that imports `"C"` or carries the mark of generated code (`// Code generated ... DO NOT EDIT.`) in either version.
Where the change alone edits functions, declarations or imports of the package, the readers are those of both its versions, before the change and after it.

Where the config lists the file as keyed ([`keyedEmbeds`](#keyedembeds)), the readers' tests are narrowed further, to those that may have asked for a key that came, went or changed its value.

### `keyedEmbeds`

Embedded files of one shape: a JSON object whose keys the code names, such as the texts of messages by their identifier or the declarations of errors by their code, one file for each part of the program.
One reader reads them all, so the [embedded files](#embedded-files) rule picks every test that executed it, while a test only sees the value of a key it asks for, and whether the file has the key.

| key | type | default | refused |
|---|---|---|---|
| `paths` | list of patterns | required | empty list; see patterns |
| `every` | list of function keys | `[]` | see function keys |
| `why` | reason | required | blank |

Default: `[]`.

A changed file that `paths` takes, and that the embedded files rule judges by the readers of its variable, is judged by its changed keys: those whose value changed, those that came and those that went.
Of the tests that executed a reader it picks only these, each with the reader's reason followed by its own:

- the tests of the package that embeds the file, which are the ones to hold every file to the reader's rules: a file the reader refuses fails every test that reads it, and these first;
- the tests that executed a function whose body names a changed key: as a string literal, as a string constant whose value it is, the function's own or a package's, as a sum or a conversion of such, or as a package-level variable whose initialiser names one; a function literal of such a variable is its file's `(vars)`.
  Constants and variables are followed from one to another, in the package and in those of the workspace that the file imports, in every build.
  Nothing outside the workspace is read: a key named by a constant such as `http.MethodPatch` is not followed, and the function that names it so is one for `every`;
- the tests that executed a function of `every`, one that sees more than the keys it is asked for (see below);
- the tests of a package whose test files name a changed key, the same way.

The functions and the test files are read in the tree under test, and for a key that went at the map's commit too: the constant that held the key, or the code that named it, may have gone with it.
A key that moved from one of the files to another changed in both.

The keys are those of the file's outermost object, and a value may be any JSON, a declaration such as `{"class": "input", "values": ["name"]}` as well as a text.
Whatever differs in a value is a change of its key; the name of a member inside it is no key.

A function that names a key and that the map does not hold stands for every function of its package, unless the change itself adds it: a recorded test comes to such a function only through code that changed with it.
So does one that names a key, or one of `every`, that a test executes in one run and not in another, unless the level is `sometimes=function` ([levels](levels.md)).
Where the map holds no function of its package at all, it stands for every test whose binary links the package.
A test that executed a function of its package under a name the tree no longer has is picked too: this may be the function it executes now.
Where code that came after the map's commit names a changed key, a package or a function that a landing brought, the tests whose record is older than the code they run are picked, as for a change of a package that came since, where they may run that code: their test binary may hold it, by what it linked when it was recorded and by what the tree under test has it import, or a program may that they, or the holder of their package, started when they were recorded.
So are those of them whose code may start another program now, for no record says what that one holds.
Where a key went, of the tests with an older record those that executed a reader are picked too, whatever names the key, unless the level is `stale=came` ([levels](levels.md)): a landing may have brought such a test to a function that stood already, which its record does not hold.
Where one came and none went, of these tests only [those that may run code that sees a changed key](#a-key-that-came-and-an-older-record) are.
What a landing did to the file counts too: a key that it brought and that the change takes back went, though the file is then as the map knows it.
An `init` function that names one, or a package-level initialiser that names one and calls, stands for every test whose binary links the package, also where the package holds nothing else.

Every test that executed a reader is picked instead, as the embedded files rule picks, with a reason that ends `(its keys cannot be followed: <why>)`, when:

- the file is no JSON object at the map's commit or in the tree under test, holds more than one JSON value, or gives a key twice;
- no test of the package that embeds the file is known to execute the reader, so that nothing would hold the file to the reader's rules.
  One is known when it is in the tree under test and executed the reader, passed and did not skip itself when it was recorded; not when a test executes the reader in one run and not in another.
  For a package of another module than the one planned, whose tests the map does not hold, a test in its test files has to name the reader, directly or through other declarations of the package.
  A reader that `every` names needs no such test, for every test that executed it is picked;
- the map holds the package of a function of `every` and not the function: it was recorded before the function came, moved or was renamed;
- a Go file that has to be read does not parse;
- [the file is new](#a-new-file) and brings its directory.

A file that was removed picks every test that executed the package, as any embedded file does, whether it is listed here or not: a pattern that names it no longer builds.

A change that leaves every key and every value as it was (white space, the order of the keys) picks the tests of the embedding package, and those that executed a function of `every`: one that hands on the file as it is hands on that too.

```yaml
keyedEmbeds:
  - paths: [internal/text/messages/]
    # Keys lists the messages, and Files the parts of the program that have some.
    every: ["internal/text/catalog.go#Catalog.Keys", "internal/text/catalog.go#Catalog.Files"]
    why: "the texts of the messages by their identifier: a test sees the text of a message it names, or of all of them through Keys"
```

**What an entry promises.** A test sees nothing of the files but the values of the keys that a function it executes names, or that its package's test files name, and whether a file is there that these name.
The plan cannot check that, so `why` should say why it holds for these files, and `every` has to name each function that sees more, whichever package it is in:

- one that lists or counts the keys, ranges over the values, or hands on a file as it is, its text or a hash of it;
- one that lists the files, hands on their names or says how many there are ([a new file](#a-new-file));
- one that picks keys by what their values hold, such as every error of one class;
- one that takes a key by its number, or by its place among the others;
- one that follows a value to another key, such as a declaration that takes its text from another one's;
- one that falls back from the key it is asked for to another, which its caller does not name;
- one that takes a key, or the name of a file, that the code makes at run time, with `fmt.Sprintf`, `strings.Join`, a sum with a variable or a number made a text, or that it reads from outside the code;
- one that names a key where the plan does not look: by a constant of a package outside the workspace, in generated code that the tree under test does not hold, in a struct tag, or as the field of a struct the file is decoded into;
- a reader whose checks of the file depend on more than the file, such as on what the packages of the binary registered when it started: the tests of the embedding package then do not stand for another binary's.

The first two of these matter most for a key or a file that comes or goes: a function that only counts them sees no changed value, but it does see one more or less.
Where a reader hands the whole object to its callers, name those of them that do any of this; where test code does it itself, outside a function of the map, do not list the files.
The tests of the embedding package, for their part, have to read every file through the reader, and to fail where the reader refuses one.

#### A new file

Every key of a new file came, and it picks the tests that may have asked for one, as above.
A test may also see that there is one more file, in one of two ways:

- **It asked for the file by its name, in vain so far.**
  A part of the file's path counts as a key that came, where it ends in the file's name or in a word of that: `codes/orders.json`, `orders.json`, `/orders` and `orders` all ask for `internal/text/codes/orders.json`, which `internal/text` embeds.
- **It comes to a function that hands on the names of the files, or says how many there are.**
  No name shows that, so `every` has to name each such function.
  Where it does not, a test that sees a new file through that function alone is left out when the file comes, and fails after the merge: the [backstop](after-merge.md) prints a `MISS` for it.

A new file that brings its directory, from which the package embedded nothing before, picks every test that executed a reader: a function that lists the directories, one for each language say, may hand on the new one.
Such a function has no need to stand in `every`.

#### A key that came, and an older record

A landing after the map's commit may have brought a test to functions that its record does not hold.
A key that a landing changed in a file that the change edits too is the landing's, not the change's: it makes the records of the tests that may ask for it older than their code, and where the change edits another value, those of them whose binary may hold code that names its key run (but at the level `stale=came`).
So does one that the level `sometimes=function` leaves out, where a key came or went or a landing changed the file: an older record does not say what its test executes in every run by now.
Where a change adds keys to a keyed file and takes none away, such a test that executed a reader runs only where one of its processes may hold code that names a changed key, that uses a function of `every`, or that does not parse: its test binary, or a program that it or the holder of its package started when it was recorded.
So the tests whose binary holds code that names the key stay picked, whether they come to that code or not.
A test runs too where its code may start another program now (`exec.Command`, say): what that program holds no record says.

That code is looked for by name, in every package that the binary linked when the map was recorded or that the tree under test has it or the program import, in any build; of the test files of the test's own package, only what the test comes to by name counts.
A method counts wherever its name stands after a dot, but for a field of a parameter or a receiver.
A package of which the tree lacks generated code stands for the use of each function that its imports led to.

Where names do not tell, every such test runs, as for a key that went: the tree under test has no such function of `every`, or it is an `init` function; or a recorded test came to one and executed nothing that names it.

A test with an older record is missed where a landing has it read the file by its name, or come to

- code that sees every key and that `every` does not list;
- a program that sees the key and that its own code is not seen to start: a library from outside the workspace starts it, generated code that the tree lacks, a program that the test started before, or an `init` function by a value that no variable of a package holds, such as one out of a list;
- a function of `every` without its name (by reflection, in a template, or as a method that a library or generated code calls), where no recorded test did.

### `build`

| key | type | default | refused |
|---|---|---|---|
| `build.constraints` | `all` or `gate` | `all` | any other value |
| `build.cgo` | boolean | `false` | |
| `build.tags` | list of build tags | `[]` | an empty tag; a tag holding a space, a tab or a comma |

`build.constraints` decides which `_test.go` files count as declaring tests:

- `all`: every test file, whatever its build constraint.
  A test of a file the run does not build then matches nothing, which is harmless.
- `gate`: only the files that a build for the system `plan` runs on would compile, with `build.cgo` and `build.tags`.
  Use it when the tests always run on one system with a fixed set of tags.
  A changed test file then picks no test for its code where no pass builds it, neither with `build.tags` nor with those of a [variant](#variants), before the change or after it. So name each tag that a run of the tests sets.
  The tags that `go test` sets by itself count as set: `cgo`, and that of `-race`, `-msan` and `-asan`. So do those that hold a dot, which the go command sets for its environment (`goexperiment.jsonv2`, `amd64.v3`), and a later release of Go than the one that built `testimpact`.
  `go vet`, which `go test` runs on a package, reads the comments of such a file too, and no test of the package runs where it refuses one. Where it may, for an old build line (`// +build`) or a build line below the package clause, say, the cheapest test of the package is picked.

`build.tags`, when set, are also passed to `go test` as `-tags`, by `record` and by `run`, whatever `build.constraints` says.
Without a variant, `record` finds a package by its tests that need none of these tags. When every test of a package needs one, none of them is recorded, and each plan picks them as new. One test that needs none cures it.

### `variants`

Passes of the tests beside the plain one: the same packages built with more build tags, and run with more environment variables set.
For example, a CI job that runs the database tests twice, once plain and once with the tag `viaproxy` and a variable that points them at a connection proxy.
Code that only such a pass runs, such as a file that only the tag builds, is in no record of the plain pass, so a change to it would reach no test.
Declare each pass here, and record it as a variant of its own.

| key | type | default | refused |
|---|---|---|---|
| `name` | text | required | empty; anything but lower-case letters, digits and `-`, starting with a letter; a name an earlier variant has |
| `tags` | list of build tags | `[]` | an empty tag; a tag holding a space, a tab or a comma |
| `env` | list of environment variable names | `[]` | see names |
| `metBy` | list of functions, `<file>#<Func>` or `<file>#<Type.Method>` | `[]` | an entry that is no function key; given without `why`; see [below](#metby-the-tests-that-never-meet-the-variant) |
| `why` | text | required with `metBy` | blank with `metBy`; given without `metBy` |

Default: `[]`. A variant with neither `tags` nor `env` is refused: it would be the plain pass.

```yaml
variants:
  - name: proxy
    tags: [viaproxy]
    env: [SHOP_TEST_PROXY_URL]
```

`env` holds names alone. The values are those of the environment the command runs in, never the config's, so the config holds no address and no secret.

- `record -variant <name>` records the variant's pass: the test binaries are built with `build.tags` and the variant's tags, `go list` lists the packages with them, and the tests run in the recorder's environment.
  It refuses a variant one of whose variables is not set or is empty: the pass would otherwise be the plain one under the variant's name.
  `run -rest -variant <name>` runs the tests such a pass leaves out of its recording the same way ([after-merge.md](after-merge.md#variants)).
  The shard says which variant it holds. Record the plain pass and each variant into shards of their own, from the same commit; `-shard`, `-plan` and `-packages` work as for the plain pass, so a variant may record only the packages its pass runs.
- `merge` takes the shards of every pass together.
  A test recorded in more than one pass gets one record that holds what it did in all of them: the functions it executed, the blocks of each, the files it opened, what it used of its databases.
  It counts as passed where it passed in every pass, and as skipped only where it skipped itself in every pass.
  The packages and what each test binary links are those of every pass's build.
  The map lists the variants it holds under `variants`. A test recorded twice in one pass is still refused.
  The map's format does not change: a map without variants is read as before, and a selector that does not know variants reads a map with them as one of the joined records.
- `plan -variant <name>` plans the variant's pass.
  With `build.constraints: gate`, only the test files of the variant's build count.
  A map that holds no recording of the variant makes the plan full, with the reason: what only the variant's pass runs is in no record.
  The plan names its variant.
- `run -variant <name>` runs the picks of a plan of that variant, with the variant's tags, and refuses a plan of another pass, and a variant whose variables are not set.
  `verdict` runs a failed test of such a plan again with the variant's tags, and, where it runs tests again (`-rerun` above 0), refuses the same way.
- Without `-variant`, `plan` plans the plain pass.
  It picks every test that any pass of the map reached: a change to the code of the proxy's file picks the tests that ran it through the proxy, in every pass that runs the plan.
  With `build.constraints: gate`, a test file that only a variant's build holds counts too, so that the plans of the recording never lose its tests. In the plain pass, `go test -run` then matches no test of that name, which is harmless.

So a CI job that runs two passes plans each pass and runs its picks:

```sh
testimpact plan -module services/orders -map map.json.gz -base "$base" -out plain.json
testimpact plan -module services/orders -map map.json.gz -base "$base" -variant proxy -out proxy.json
testimpact run -plan plain.json
SHOP_TEST_PROXY_URL="$PROXY_URL" testimpact run -plan proxy.json -variant proxy
```

And the recording records each pass into shards of its own, then merges them:

```sh
testimpact record -module services/orders -shard 0/2 -out plain-0.shard.json.gz
SHOP_TEST_PROXY_URL="$PROXY_URL" testimpact record -module services/orders -shard 0/2 -variant proxy -out proxy-0.shard.json.gz
# ... the other shards of each pass ...
testimpact merge -out services-orders.json.gz plain-*.shard.json.gz proxy-*.shard.json.gz
```

Each test holds the reach of every pass, so a pass's plan may pick a test for code only another pass runs. It never picks fewer tests than its own pass reaches, but for those that `metBy` leaves out.
Add a variant with a recording of every test (`plan -every`): until a map holds the variant, its plans are full.

#### `metBy`: the tests that never meet the variant

A variant often changes one thing. This one changes an address that the test kit hands out:

```go
package testdb

// Direct is the address of the server itself.
func Direct() string { return server }

// Pool is the address the service uses: the proxy's, where there is one.
func Pool() string {
	if proxy := os.Getenv("SHOP_TEST_PROXY_URL"); proxy != "" {
		return proxy
	}
	return server
}
```

A test that connects with `Direct` alone does in the proxy's pass what it did in the plain one, and can find nothing new there. No record says so by itself.
So name the functions by which a test meets what the variant changes, and say why no test meets it otherwise:

```yaml
variants:
  - name: proxy
    env: [SHOP_TEST_PROXY_URL]
    metBy: [testdb/testdb.go#Pool]
    why: "the variable changes the address that Pool returns, and nothing else"
```

A plan of the variant made with `-base` then leaves out a picked test where all of this holds. In doubt the test runs.

1. **Its record can be trusted.** The map holds the test, it passed and did not skip itself, and its record is whole. A landing since the map's commit may have changed the code it runs. Each file by which one did is then asked what rule 3 asks of a file of the change: can it bring the test to one of the functions?
   A landing in a list of texts, or in a migration, keeps no test. One in a test file, in the package of one of the functions, or in a package that imports such a one before or after the landing keeps each test that it reaches until the next recording. A file of [`fullRun`](#fullrun), such as the kit itself, is asked too. So is a file that a landing and the change both touched, in each of its versions.
2. **It came to none of the functions, and its code names none.** Nothing that it ever executed in any pass, also in some recordings alone, and nothing that its package's holder ([`kit.hold`](#kit)) executed is a function of `metBy` or names one: in a call, as a value, or by a variable, a constant or a type whose declaration names one. A method counts by its name after a dot, in any package.
   The code of test files is in no record, so it is read: a test counts by its own function and by all that this names in the test files of its package. `TestMain`, an `init` function and a variable that is made by a call count for every test of the package.
3. **No reason that it is picked for can bring it there.** None of its reasons, not only the first, is a change of a test file, of a package that declares one of the functions, or of a package that imports such a one, directly or through others, before the change or after it. Imports of test files do not count here. Nor does its binary link a function that changed and names one of them.
4. **Both passes build it the same code.** Neither its test file, nor a file that it executed code of, nor a constant, a variable or a type that this code names is of a file that one pass alone builds.

A test that a rule picked to stand for others stays too: the cheapest test of a binary, or the one that answers for `Seed`.

What stays as it is:

- a plan without `-base`, and one with `-every` or `-rest`: the recording keeps each test's record of both passes;
- the plans of the plain pass;
- a plan that runs every test, for whatever reason;
- a plan whose tree does not declare one of the functions under that name, or whose map does not list one though a test binary of the module links its package: it was renamed, or came after the map's commit. Such a function would else leave out every test. The plan does not use the key then, and a note names the function.

A function that no test of the module came to does not stop the key. The map lists every function of the packages that the module's test binaries link, executed or not, and a package that none links is one that no test came to. So one list of `metBy` serves every module, also one whose tests use some of the functions alone.

The plan says how many tests were left out and how long they took when they were recorded. Its JSON names them (`metBy.tests`):

```
testimpact: services/orders: metBy of the variant proxy: 212 tests that the change reaches are left out of this pass (904 s as recorded), for they come to none of testdb/testdb.go#Pool: the variable changes the address that Pool returns, and nothing else
```

**What is missed.** A change elsewhere may have a test come to one of the functions for the first time, over a function that the test did not execute before and that did not change itself: a method behind an interface, for example. No record and no name tells of that before the merge.
The recording after the merge finds it, for it runs both passes whole. `merge -recorded` keeps which failed tests failed in a variant's pass alone. `backstop`, `attribute` and `tell` then say that this key left the test out, and no level of a rule moves for it ([after-merge.md](after-merge.md#a-test-that-metby-left-out)).
What the key cannot see is whether `why` is true: a test that reads the variable itself, or meets the variant by a function that `metBy` does not name, is left out as well.

### `generated`

Generated code and what it is generated from.

| key | type | default | refused |
|---|---|---|---|
| `generated.dirs` | list of path elements | `[]` | see path elements |
| `generated.from` | list of patterns | `[]` | see patterns |
| `generated.fromContaining` | list of texts | `[]` | a blank text |
| `generated.proto.root` | directory | none | see directories |
| `generated.proto.importsEvery` | list of directories | `[]` | see directories |
| `generated.proto.servicesOnly` | list of entries: `function`, a function key, and `why`, a reason | `[]` | see function keys; a blank `why` |
| `generated.sqlc` | section | absent | see below |

- `dirs`: a package with one of these path elements, such as `gen`, is generated code that the tree under test does not hold.
  `plan` then assumes it may act when a process starts.
  What each such package imports is read when the tests are recorded, for each build of the tests: `plan` needs it for the order in which the packages of a test binary start.
  Where something the package is generated from changed since, `plan` works out what the generator writes into the imports by now. It tells the order where it is the same whatever that is:
  - a `.proto` file reaches the package its `go_package` names and those below it. Its import lines say what they import, in each tree by its own version of the file. The packages of its services are followed as long as an rpc takes or returns a message of the file itself, before and after. A package of `proto.importsEvery` imports what it did unless a `.proto` file came or went;
  - a file of the typed queries reaches the packages made from it, and a `.sql` file that is a source by `from` or `fromContaining` alone, as a migration is, those that `sqlc` names, where a package counts by its directory (`gen`, `queriesPackage.to`) only if the tree has a query file for it. They are followed where they use pgx v5 and a config of sqlc says which types their columns may have (`overrides`). An override of a package that a test binary does not link, or that starts later there, keeps the order from being told for that binary, and so does the type `vector` in any `.sql` file that code is generated from, changed or not, where the binary does not link `github.com/pgvector/pgvector-go`.

  It cannot tell what a package imports, and so not the order for a test binary that links it, once
  - any other file of `from` or `fromContaining` changed, or a `.sql` one without `generated.sqlc` (for every generated package), or a config of sqlc (for the packages it names);
  - a `.proto` file came or went, got its first message or service or lost its last one, or changed in an option or an extension that stands beside these, in `features`, or in an import line that names a file neither in the tree nor one of `google/protobuf/`. For another `go_package` and for an `import public` that is so for every generated package.

  An import between two packages that such a binary links picks its tests where what starts later by it may act.
  A generator's own files that the config does not name go unseen here too.
  Generated code must be in place before `record`. The recording watches these directories, where they stand in one that holds a tracked file: the record of a test that opened a file there, itself or by the go command, says in which (`gen/shop/v1/*`).
- `from` and `fromContaining`: the files code is generated from, by pattern or by a part of their path. A `.proto` file code is generated from always counts.
  When a module version moves in the same change, such a file makes the plan full: code generated from it may link a module no recording has seen.

  What an exported method that a type gains picks relies on this list too.
  Which methods generated code asks a value for is read when the tests are recorded, and `plan` takes that as it was unless something that decides it changed since, or changes with the method: a file of this list, a `.proto` or an `.sql` file that names the method, a config of sqlc, a `go.mod`, a path of `fullRun`, a command of `go:generate`, a dependency kept in the repository, or, with `otherFiles: full`, a landed file outside the planned module that no rule lists.
  So list every file that decides what a generator writes: its config, its templates, its own code where it lies in the repository, the script that starts it.
  Nothing else speaks for one that lies in the planned module, nor with `otherFiles: reached` for any: a test that meets the new method in the code generated from it is not picked.
- `proto.root`: the directory of the `.proto` files code is generated from. They import each other by their paths under it.
  `prune` reads their imports, to learn what the generated packages import and which jobs build with the code of a changed one. It needs the key for that: without it, or with `.`, which counts as not set, a changed `.proto` file keeps every job.
  `proto.importsEvery`: generated packages that import every package of proto code, or that hold code made from any `.proto` file.
- `proto.servicesOnly`: functions that list the files of the registry and read nothing of a file but its path and its services, such as one that makes a table of who may call which rpc.
  Every test that starts the program executes such a function. A new `.proto` file that shows in no service (below) is no reason to run them: one of them runs, the cheapest.

  ```yaml
  generated:
    proto:
      root: proto
      servicesOnly:
        - function: libs/auth/table.go#AllowedRPCs
          why: "It reads the path and the services of each file; libs/auth/table_test.go holds that a file without a service does not change the table."
  ```

  The plan reads the function. It takes the entry only where each call of `RangeFiles` is handed a function literal, and that reads of its file these two alone:

  - its path, by `file.Path()`;
  - its services, by `file.Services()`, and whatever is reached from there: their names, their rpcs, the messages these take and return, and the options of each, read by their extension or all at once (`prototext.Format(service.Options())`).

  Any other use keeps every test, and a note of the plan names the entry and what stands in the way:

  - another method of the file: `Messages`, `Enums`, `Extensions`, `Options`, `Package`, `Imports` and so on;
  - the file itself handed to another function, appended to a list or kept under another name;
  - a visitor that is written elsewhere, or a loop over `RangeFiles`;
  - any other method of the registry in the same function: one that counts or lists (`NumFiles`, `RangeMessages`, `RangeExtensions`), or looks a name or a number up (`FindMessageByName`, `FindExtensionByNumber`);
  - `protoregistry.GlobalFiles` or `GlobalTypes` for anything but that call.

  What the plan cannot tell is what the function makes of the two. **A file without a service must not change its result**: one that counts the files it is shown, returns the paths of all, or reports those without a service does not belong here, and `why` should say what holds it to that.
  An entry speaks for its own function: one that this calls and that lists the files itself needs an entry of its own.
  An entry whose function the tree under test does not hold does nothing either, and has a note too.

**Proto files.** A changed `.proto` file code is generated from is held against its version at the map's commit, declaration by declaration. It picks

- the tests that executed the code generated for a message, an enum or a service that changed, came or went, or for what holds one, directly or through others, in this file or in one that imports it: a message by a field, a `oneof`, a map or a declaration within it, an rpc by its request or its response, and either by the text of an option that names it, as a rule of a validator does (`this != shop.v1.Way.WAY_SEA`);
- the tests that name the variable the generated code declares for the file's descriptor, directly or through a helper of their test files;
- of the other tests that executed code generated from the file, or from another `.proto` file that the change touches (the package its `go_package` names, the registration every process runs left out), and of the others of a package with such a helper, those that can meet what changed without executing its code;
- of the tests that executed none of the code generated from the file, those that have what it declares at hand and can meet by that what changed, and those that opened what is generated from it (both below);
- one test more where code may not compile and none runs that would show it: one that links the generated code; one of each package of which a test executed code of the file, where something of the file went or is another, or a service has other rpcs; and one of each binary that holds a type written by hand which served one of its services, or stood in for it in a test, and lacks a method since an rpc came, or takes or returns another message.
  Such a type is told by its methods: it has one for each rpc that the service had, by itself or with what it embeds. One that embeds a type or an interface that was generated for the service has every method from that, but for an rpc that takes, returns or streams something else now and that it has a method of its own for.

A test can meet what changed without executing its code where it executed a function, or its test files hold one, that

- lists what a descriptor or the registry of them holds, asks the registry for a name, or an rpc for what it takes or returns, and wants more of what it finds than its name; or, where a name came or went, looks one up that its text does not show, if only to ask whether it is there;
- hands a descriptor to a package outside the workspace, or to a method whose package its text does not show, or renders a template;
- uses a package that reads the whole file of a message it is handed, or that has functions of its own to ask the registry: CEL, a client of a schema registry, protobuf's first module for Go and the forks of it;
- has the name of what changed or holds it in a text;
- names its Go type, or a constant or a variable of the generated code that stands for something else now, or that no known generator writes (those of messages, of Connect's services and of gRPC's);
- calls an rpc that takes or returns it by hand: it holds the path (`shop.v1.OrderService/Place`) in a text, or, in a test file, names the generated constant of it. What answers may be a program that no recording follows;
- runs the go command on packages or loads them, or names a generated file, its package or a directory of generated code in a text;

and where it opened a `go.mod` file, a file or a directory the tree does not hold, or executed generated code the plan cannot read.

A test that executed none of the code generated from the file holds no message of it. Yet a process that links the generated package has all that the file declares from its start on. So where its binary links that package, such a test is asked the same if it executed a function, or its test files hold one, that

- lists or counts what the registry of descriptors holds (`protoregistry.GlobalFiles.RangeFiles`);
- names the variable of the file's descriptor, or of that of a file that imports it, or gRPC's description of one of its services (`OrderService_ServiceDesc`);
- has the full name of what changed in a text (`shop.v1.OrderService`), a call's path only where its rpc changed, or the name of the file;
- asks a message for the file it stands in (`ParentFile`), where the test executed code generated from one that imports the changed file.

And a test runs that read as a file what may be generated from the changed one. By its record it

- opened a file in the directory of its Go code, in one below that or in one above it, as the go command does to build a program that uses the code, whatever started it;
- did so in another directory of generated code (`dirs`) that is not known to hold the code of other `.proto` files or of typed queries: a published set of descriptors, say;
- listed such a directory, where the file is judged as a whole or a message, an enum or a service came or went, for which a generator may write a file of its own; or for any change of what the file declares, where the test was recorded by a version that did not watch the files of these directories;
- executed a package that embeds a file of such a directory.

Where the rpcs of a service changed, the Go types that are generated for it have other methods too. So of the tests whose binary links that code those run that executed code, or whose test files hold some, which

- asks a value, or a type, for a generated interface of the service, by an assertion, a case of a switch, a type's argument or a pointer to it (`x.(shopv1connect.OrderServiceHandler)`, `reflect.TypeFor[shopv1connect.OrderServiceHandler]()`): what serves the service by hand is no such value any more. Any name that holds the service's counts, for the generators have different ones, and so does the one that a type of the workspace has which is that interface, or embeds it;
- uses a type that embeds the generated one which answers every rpc (`UnimplementedOrderServiceHandler`), where the test may list the methods of a type, or render a template that names one of these rpcs: the tests that a method picks which is written there by hand. Every test that executed such code runs where something may ask for one of the rpcs by its name, as a look-up by reflection does, and an interface written by hand if the rpc takes and returns messages that were there before; and where nobody can tell what the code outside the repository asks for: an older version recorded the map, or something that decides that code changed since (`go.mod`, say).

All of this is read off the test's record. Where a landing since the map's commit changed the code that the test runs, the test may come to what changed through a function that its record does not hold.
So where one of these tests has such a record, it runs too, unless the level is `stale=came` ([levels](levels.md)).

A change of comments and spacing picks only the tests that read files: those that opened the `.proto` file, or by their record a file that may be generated from it, and of those that executed code generated from it the ones that opened a file the tree does not hold, or executed or used what another generator wrote, which may copy a comment into a text.

Every test that executed code generated from the file runs, and every test of a package with a helper that names the variable, and the plan's notes say why, where

- the file came, went or does not parse, or the change says something of all of it: its syntax or edition, its package, an import, an option of the file, an extension, or its declarations in another order; or where it holds a group, or a name twice;
- an extension is of what changed, or holds it, or a name that came is one that another file declares too;
- another `.proto` file does not parse, or imports this one by an `import public`;
- a landing changed the file too and the change's base cannot be read, or code that landed since the map's commit can meet what changed;
- the generated code is [shared](#shared), or some of it that a generator nobody knows wrote runs as the process starts;
- the map is imported.

Of the tests that executed none of its code, those run then that have the file at hand, whatever they do with it. For a file that is new, or that imports other files than it did and is told by its declarations but for that, such a test is asked what it can meet, as above.
A function of `proto.servicesOnly` gives nobody a file at hand that shows in no service. Every other way to that file counts as before, and for a test that links it so does a function that lists or counts extensions, or finds one by its number. Such a file

- is new: neither the map's commit nor a landing since has it;
- declares no service, and no `.proto` file of the tree that declares one imports it, directly or through others: a service can hand on nothing else, for the options it carries and the messages of its rpcs stand in files that its own imports;
- takes no name, and no number of an extension, that another `.proto` file of the tree has, for a process that links both does not start. For what a library may have, one of these tests runs.

So a file that declares the options of services counts as before from the first service on that carries one, and every later change of it does: a function that reads these options without naming them stays picked.

Where the repository commits the generated code, its Go files change with the `.proto` file and are judged as any others.
The raw descriptor in them is read as a process starts, so every test whose binary links the package runs, as [`startup`](levels.md) has it.

A test that meets what changed in a way no text shows is left out:

- through another library that reads the registry, or the file of a message it is handed, of its own accord;
- by a name that is read from a file or put together from parts, and, in a test that executed none of the code generated from the file, by one that the code was handed: a server looks up so whatever it serves, and each of its tests executes that;
- by reflection on a Go value of which no function it executed names the type, or on a type that holds one only as a pointer, a list or a map in a field that is not exported;
- by a method of a library that has the name of one of the workspace's, where the text does not show whose it is;
- in a program that no recording follows, such as a container.

When its `go_package` names no directory of the workspace, nothing says which code it makes, and every test runs.
A `.proto` file under a `testdata` directory is a fixture, which the go command leaves out, and so is, with `proto.root` set, a `.proto` file outside the root: no code is generated from either, whatever its `go_package` says.
It is judged like any other file: it picks the tests that opened it, and with `otherFiles: full` a fixture outside the planned module runs every test unless `quiet` lists it.

For `prune`, a changed `.proto` file code is generated from keeps the job of every module that builds with a package generated from it: the one its `go_package` names, at the base or at the head, with its service package, those of the `.proto` files that import it, directly or through others, and those of `proto.importsEvery`.
A module builds with the packages that lie in it, and with those that they or their tests import, directly or through others, in a file that a build constraint leaves out too.
The other jobs may be left out.
Every job stays when:

- `proto.root` is not set;
- a `.proto` file under the root does not parse, names no `go_package`, or imports another one by a path that does not start at the root;
- the `go_package` of the changed file lies outside the workspace;
- no job of the matrix builds with a package made from the changed file: a file that breaks the generation breaks every job, and none would show it;
- the changed file lies under the root and may be the generator's own: one that is neither a `.proto` file nor a Go file, such as a `buf.yaml`, or a Go file that has a `//go:generate` line, is of `package main` or does not parse.

A generator may write to more packages than those, such as the mocks of a further plugin.
So a module also keeps its job when it builds with a package that no rule of this section answers for and that may hold such code:

- one that is not in the tree;
- one with a path element of `dirs`, though hand-written files lie in it too;
- one that the modules' maps (`prune -maps`) do not show to be hand-written. A map names the file of each function that a test binary linked when it ran for the recording, and the repository held every such file.
  A package that came later or that no test links is not shown. Only a package of the module itself that no test links is let pass.

The recording after a landing runs only the tests the landing reaches. Its map may name a package that some other test binary has come to link since every test was last recorded together, and not what that package holds.
So such a map shows a package only where its own tests ran, where a test executed one of its functions, or where a package that it shows and that has not changed since then imports it.
What that costs: where no test executes a function of a package, one of constants or types say, and every package that imports it has changed since then, each module that builds with it keeps its job.
The clone must hold the commit of that recording (`fetch-depth: 0` in `actions/checkout`). Without it, each package that has no tests of its own and of which no test executes a function costs those jobs.

A module without a map keeps its job, and so does every module when `prune` is given no maps: nothing names the generated packages it may hold.

**What the config has to name.** `prune` cannot see the following. Where the config does not name it, a job that the change breaks can be left out of the matrix, and nothing says so:

- The `go_package` of a file must name the package its code goes to.
  Where the generator puts the code elsewhere (buf's managed mode, an `M` option of protoc), the `.proto` files belong in `nx.jobInputs` or `fullRun`.
- What else the generated code depends on belongs there too: the generator's configuration and scripts outside the root, the versions and the code of its plugins, the packages that a program under the root imports, and the `.proto` files of a second root.
- So do the `.proto` files of a generated file that a Go package embeds, such as an OpenAPI document.
- So do the `.proto` files where a plugin writes an import of a hand-written package of the workspace into the package their `go_package` names.
  `prune` takes that package to import what the `.proto` files say, and knows the rest only for a module that built with it when its map was recorded.
- Any further package that holds code generated from `.proto` files belongs in `proto.importsEvery`, whether or not hand-written files lie in it.
  The maps are no more than a safety net: they do not show generated code without functions or in test files, any that no test links, or any that came after they were recorded.

Once the config names all of that, `nx.jobInputs` needs no entry for the `.proto` files under the root. Until then, list them there: a file of `nx.jobInputs` keeps every job, and each job's plan still picks its tests. A file of `fullRun` runs every test as well.

`generated.sqlc` describes typed queries made by sqlc. It names sqlc's own config files, or gives a fixed layout, or both:

| key | type | refused |
|---|---|---|
| `configFiles` | list of patterns | see patterns; a file or `**/<name>` whose name does not end in `.yaml`, `.yml` or `.json` |
| `queries` and `gen` | path elements, both or neither | see path elements |
| `configs` and `configOut` | a directory and a text holding `{name}`, both or neither | see directories; a `configOut` without `{name}` |
| `queriesPackage.from` and `queriesPackage.to` | texts, both or neither | blank |

A section that sets none of them is refused, and so is one that sets one key of a pair without the other.

**sqlc's config files.** `configFiles` names them: each `.yaml`, `.yml` or `.json` file a pattern matches in the tree under test, and, for one that changed, its version in the map's commit too.
A file under a `testdata` directory is left out: it is a fixture.
`plan` reads every entry of each config, `sql` of version 2 or `packages` of version 1, as sqlc reads it, each path taken from the config's directory:
its `queries` and its `schema` (a `.sql` file, a directory whose `.sql` files sqlc reads but not those of the directories below, or a pattern of either; neither a hidden file nor a `.down.sql` one), and the directories of its Go packages (`gen.go.out` and every `codegen[].out`; `path` in version 1).

- A changed query file of an entry picks the tests that executed its changed queries, the methods `Queries.<name>`, in each package generated from it, wherever in the package sqlc writes them.
  Where one side holds no query (the file came, went or was emptied), it picks the tests that executed any function generated from it.
- A changed schema file of an entry picks the tests that executed any function of each package generated against it.
  What it does to the tests' databases is not the sqlc rule's to say: the [database](#database) rules and `otherFiles` judge it as before.
- A changed config picks the tests that executed any function of each package it generates, as either tree has it.
- Like a file of `generated.from`, a query file, a schema file or a config makes the plan full when a module version moves in the same change.

Where it cannot tell, every test runs.
A config the patterns match that does not parse, is of a version sqlc does not read, or holds a value of the wrong kind where a path or an entry is read makes the plan full when it changes, and when any `.sql` file changes: nothing then says which packages that file generates.
So does a tree whose files cannot be listed to find the configs. The reason names the config, or says the tree could not be listed.

```yaml
generated:
  dirs: [gen]
  sqlc:
    configFiles: ["**/sqlc.yaml", "**/sqlc.yml", "**/sqlc.json"]
```

With this config of sqlc, a change to a query of `services/orders/store/queries/refunds.sql` picks the tests that executed that query in `services/orders/store/gen/ordersdb`,
and a change to a file of `db/migrations/orders/` picks every test that executed `services/orders/store/gen/ordersdb`:

```yaml
# services/orders/store/sqlc.yaml
version: "2"
sql:
  - engine: postgresql
    schema: ../../../db/migrations/orders
    queries: queries
    gen:
      go:
        package: ordersdb
        out: gen/ordersdb
```

**The fixed layout.** The other keys say which package a file generates by its path alone:

- A changed `<dir>/<queries>/<name>.sql` picks the tests that executed its changed queries in the package `<dir>/<gen>`.
- A changed `<configs>/<name>.yaml` picks the tests that executed the package `configOut`, with `{name}` replaced by the file's name without `.yaml`.
- `prune` finds the generated package of a query file by taking its path up to `queriesPackage.from` and appending `queriesPackage.to`, and what a generated package imports from the files of `configs`.
  It reads these keys only, not `configFiles`.

```yaml
generated:
  dirs: [gen]
  from: [proto/, db/sqlc/]
  proto:
    root: proto
  sqlc:
    queries: queries
    gen: gen
    configs: db/sqlc
    configOut: "internal/{name}/store/gen"
    queriesPackage: {from: /store/queries/, to: /store/gen}
```

**Lookups in a descriptor.** A package-level variable that looks a service, a method or a message up in a `.proto` file's descriptor by its constant name (`examplev1.File_example_proto.Services().ByName("Greeter")`) acts on nothing when a process starts.
It picks no more than the tests that read it and, where the lookup may fail, the cheapest test of each binary that links its package.
Where the build makes the generated code and the tree does not hold it, the `.proto` file answers for that code, as long as every `.proto` file that changed since the map's commit only gained messages, enums, services, rpcs and fields.
What an earlier build left in the working tree, where git ignores it, makes no difference.
The lookup then always picks the cheapest test of each binary, and also the tests that can see what the `.proto` files gained: those that executed a function, or whose test files hold one, that

- lists or counts what a descriptor (gRPC's `ServiceDesc` too), the registry of them or a Go type holds;
- hands a descriptor to a package outside the workspace, or to a method whose package its text does not show, or renders a template: each may list what the descriptor holds;
- has a name that came in a text;
- names a message that gained a field, or the client or handler interface of a service that gained an rpc;
- runs the go command on packages or loads them, or names a generated file, its package or a directory of generated code in a text;

those that stand on [shared](#shared) state such a function built;
those that executed generated code the plan cannot read (another generator's, such as a mock or a `_grpc.pb.go` file), opened a `go.mod` file, as the go command does, or a directory the tree does not hold, or executed a package that embeds a file the tree does not hold, which may be generated too;
and, for a message that gained a field, those that executed code generated from a `.proto` file that imports its file.

A test that sees what came in a way no text shows is left out: through a library that lists the registry of its own accord, or that is handed a descriptor by code whose declarations do not say so, or by a method whose name one of the workspace's own has that takes a descriptor; by a name that is read from a file or put together from parts; or by the methods of a type that embeds `Unimplemented<Service>Handler`.

Every test whose binary links the package is picked, as for an initialiser that may do anything, in any other case:

- a `.proto` file changed in another way (a value of an enum, an import, an option, a field with options, a declaration that went, moved or changed), came, went or cannot be read;
- what came has a name the files used before, or one that clashes in Go with that of a field beside it (`get_name` and `name`);
- a `buf.*` file, a `go.mod` or `go.sum`, a file under `proto.root` that is no `.proto` file, or a Go file of the generated package changed;
- code that can see what came landed after the map's commit.

The plan's notes say which.

### `database`

The files that make the tests' databases. These rules are shaped for PostgreSQL, and they need a test kit that writes the use lines of the [test-kit protocol](kit.md).

| key | type | default | refused |
|---|---|---|---|
| `database.roles` | list of files | `[]` | see patterns (files only) |
| `database.migrations` | list of patterns | `[]` | see patterns |
| `database.fixtures` | list of patterns | `[]` | see patterns |
| `database.fixturesDir` | directory | none | see directories |
| `database.defaultSchema` | schema name | `public` | a name holding `.`, a space, a tab or `"` |
| `database.filesMap` | section | absent | see below; `exclusive` is a boolean |
| `database.setupCode` | list of patterns | `[]` | see patterns |
| `database.argumentFunctions` | map of function name to digest | `{}` | a blank name; a digest that is not 12 lower-case hex digits |
| `database.kinds` | map of kind name to section | `{}` | a name that does not match `[a-z0-9][a-z0-9_-]*` or is longer than 64; a kind without `roles`, `migrations` or `fixtures`; a key the kind may not have |

- `roles`, `migrations`, `fixtures`: the files of each kind. A migration and a fixture must also end in `.sql`.
  A changed file of these kinds is judged by what each test used of its database, in a map that holds a catalog.
  In a map without one, `otherFiles: full` counts it as a file no rule lists; with `otherFiles: reached`, every test that holds a database runs for it. A map that says that no test held the database is an exception (`exclusive`, below).
- `fixturesDir`: the directory the kit seeds from. Without it the fixtures cannot be listed, what Seed writes is unknown, and every migration reaches every test that seeds its database.
- `defaultSchema`: the schema of a name written without one.
- `filesMap`: the functions whose execution shows that a test read the embedded migrations (`embeddedOpen`), read the embedded roles (`embeddedRoles`) or applied migrations itself (`migrate`).
  When the section is present, all three are required function keys.
  Without it, every map is read as one of tests on a shared database, and the tests that read or embed the files are still picked.
  `exclusive` (boolean, default `false`) says that these functions are the only ways a test reads or applies the embedded files.
  Set it where every test binary's setup executes the package that embeds the files, say to hand the trees to the kit, so that the `//go:embed` rule would pick every test for every migration.
  With it, a changed file that `roles`, `migrations` or `fixtures` hold is judged, in a map that holds a catalog, by what each test used of its database and by these functions alone, not also by who executed the embedding package.
  The map is then read as one of tests on a shared database whether or not it holds the three functions: a test on the shared database runs by what its statements name, and the cheapest test of each way answers for Seed.
  Any other file the package embeds, such as a README beside the migrations, and every file in a map without a catalog, are still judged by the [embedded files](#embedded-files) rule.
  A map that holds the catalog of another database and none of this one says that no test of the recording held this one, for the kit writes the catalog of each database it hands to a test. There a changed file runs the tests that executed one of the three functions, and the cheapest test of a package whose holder did.
  With `kit.hold`, the map has to say what the holders executed (`kit.hold.coverVar`); else such a file is judged by the embedded files rule too.
  A test that opens the files itself is still picked.
- `setupCode`: the Go code that sets every test's database up the same way, such as the kit's own package.
  Its reads of the catalog are not taken as a test's own.
  Code that starts a program of the workspace for the tests to talk to is none of it: what such a program does with the database is asked only where other code starts it ([below](#records-older-than-the-code)).
- `argumentFunctions`: database functions that a migration calls as a statement of its own, `SELECT f('<table>')`, and that change only the table their argument names.
  The key is the function's name without its schema.
  The value is the digest of its body as reviewed: the first 12 hex digits of the SHA-256 of each of its bodies in the catalog, each followed by a zero byte.
  When a migration replaces the function, its calls count as unknown until the digest is reviewed again.
  The call's first argument is the table, a string, cast or not (`'orders'::regclass`); any other argument must be a constant, a string, a number, `true`, `false` or `null`, by its place or by its name (`shards => 4`), and the review vouches that none changes another table: `SELECT create_x('orders', 'customer_id')`.
  A function that is not written in SQL, such as one written in C, has as its body what the kit writes for it, the name of its symbol.
  A function the catalog does not hold at all, and no changed migration makes, such as one an extension keeps in a schema of the system, is pinned by its identity: the digest of its name as its one body, `sha256("create_x\x00")`, first 12 hex digits.
  For a C function whose symbol is its own name, the two are the same digest.
- `kinds`: databases of other kinds that the tests hold beside the one the keys above describe, each with a schema tree of its own, by a name of the kind ([the test-kit protocol](kit.md#databases-of-several-kinds)).
  Each kind takes the keys `roles`, `migrations`, `fixtures`, `fixturesDir`, `defaultSchema`, `filesMap` (with its `exclusive`) and `argumentFunctions`, read as above for that kind alone, with the same defaults; `setupCode` and `legacySeed` are the whole section's.
  A changed file of a kind is read against the catalog the kit wrote of that kind, and reaches the tests by what they used of a database of that kind.
  A file that a kind's patterns hold is that kind's, even where a pattern of the keys above holds it too; among kinds, the first by name that holds it.
  Without `kinds`, every database is of the one kind the keys above describe, as before.

`database.legacySeed` also exists. It reads maps recorded by kits that did not yet write `seededFromRows`; a new repository leaves it out.

```yaml
database:
  migrations: [db/main/]
  fixtures: [db/fixtures/main/]
  fixturesDir: db/fixtures/main
  setupCode: [internal/testdb/]
  kinds:
    accounts:
      migrations: [db/accounts/]
      fixtures: [db/fixtures/accounts/]
      fixturesDir: db/fixtures/accounts
      argumentFunctions:
        # Written in C, kept by an extension outside the catalog the kit
        # writes: pinned by its identity. It distributes the table it is
        # handed, and changes no other.
        create_x: "842979184d4a"
```

#### Records older than the code

A map is often a few landings old, in a merge queue always.
Where a landing changed the code that a test runs, the test's record says what it used of its database before that landing, not what it uses now.
A changed migration, fixture or roles file picks such a test

- where its record says that it used what the file touches, as for every test,
- where its code, as it is in the tree under test, can come to a use of what the file touches, and
- where its code can come to what the change changes beside such files: a declaration, a typed query, or a file that lies with a package and that the code embeds or names.

So a migration of the table `invoices` alone picks no test that cannot come to `invoices`, however much has landed since the map.
A migration and the code that goes with it come in one change, and an older record does not say whether its test runs that code now.
At the level `stale=came` the record alone counts ([levels](levels.md)).

**What a test can come to.** Its own function, `TestMain`, and every declaration that these name, in their package or in another of the workspace, and so on to the end.
A type counts with its exported methods, since an interface or reflection may call them.
A variable counts with the start code that may have put something into it, as into a registry.
Start code counts for every test of the binary where it opens a connection to a database, and so does what it hands to code outside the workspace.
Which branch the code takes does not matter: a landing may have moved the flag, the constant or the row that decides it.

**What uses the file's tables.** A declaration with a text of SQL that names one of them, or a view, a function, an index, a type or a table by which a statement comes to one: through a trigger, a default, a check, a foreign key, a view or a partition that a landing brought.
A text is a string constant, one put together from constants, a file that `//go:embed` takes, an SQL file that the code names, or a query of sqlc that it calls.
A fixture is one of these where the code opens it itself, takes it from a variable that embeds it, or hands its name to the `setupCode`.
A file of another kind that the code names and that lies with a package, such as one of rows in YAML, is read too where it came or changed since the map: a word of it may be the table's name.

**Where the code does not say it.** Then the test is picked too, and the reason names the place:

- a statement whose table is put in when it is made (`"DELETE FROM " + table`, `FROM %s`, `FROM {{.Table}}`, `GRANT SELECT ON %s`, `TRUNCATE orders, %s`), or that a library makes of Go values or of files of rows, where the tool knows it for one by its import path (gorm, ent, bun, sqlboiler, squirrel, testfixtures and the like);
- a read of the system catalog (`pg_class`, `information_schema`), or a function that is handed the name of a table or a sequence from elsewhere (`nextval($1)`);
- a path to the folder of the changed file or to one above it, a walk over SQL files from a folder that the call does not name, a function of `filesMap`, or, where that is not `exclusive`, a variable that embeds the changed file;
- a path by which it may open an SQL file, or a file of rows, that names one of the tables or does not say its table: one that names a folder above that file, wherever the path starts (`"../../ops/seeds/%s.sql"`, `filepath.Join(root, "seeds")`), the file without its end (`"seeds/orders"`), the parts of a path side by side (`repo("ops", "seeds", name+".sql")`), or, where the file lies with the test's package or beside the code that opens it, the end of its name (`name + ".sql"`). For a file in the `testdata` of another package the path has to name that folder, or to leave a folder open;
- the start of another program;
- a package that holds C or assembler code, a Go file that does not parse, or one that ties a function to another package of the workspace (`go:linkname`);
- a package that lacks generated code in the tree under test, as the functions of the map show, but for that of sqlc and of proto files;
- a package from outside the workspace that no test binary linked when the map was recorded;
- a landed migration that is not understood;
- a map without a catalog: every test whose code can open a connection to a database.

And the records hold this reading to account.
Every test that runs the code it was recorded with, and that the server counted to have used what the file touches, has to come to a name of it as well.
Where one does not, something uses the table that no text shows, and every test with an older record is picked.

**The code of `setupCode`** counts for the names in its statements like any other, and so does all code elsewhere that it calls.
What else it does is not read as the test's own: the cheapest tests that hold a database run for every migration, and answer for what it does in every test.
For what it does in some tests alone, a test is picked that can

- come to a function of it that no recorded test ran as it is now, or with which every recorded test used the changed table, or to start code of it that sends a statement and is not as it was;
- hand it the name of the table, or a word of which it may make that name (`dbtest.Fill(t, "Invoice")`);
- hand it a text that does not stand written out in the call, a file of rows, or a value of a type of another package, where a statement of it is not all there;
- hand a text, a number or the like to a function of it that holds the name of the table (`dbtest.Fill(t, dbtest.Orders)`);
- come to code of another package that `setupCode` calls, that came or changed since the map, that does not say what it uses, and that not every recorded test ran.

**What is missed.** A test with an older record that comes to a changed table in one of these ways alone, and whose record does not show the use:

- by a statement whose verb is put in too (`fmt.Sprintf("%s %s", verb, table)`) or is written by itself, or one that names no table: by an operator that the database has of its own, or by the type of a column that a query declares (`AS x(was orders)`), or one whose table is put in where only a part of a query stands in parentheses (`FROM (%s)`);
- by an `UPDATE` of a key that is not named `id` and that other tables follow (`ON UPDATE CASCADE`);
- by a `DROP` or an `ALTER` of an object that the change does not touch and only refers to, by a new foreign key, view, column or default: the database refuses it from then on (an up-to-date record says what its test drops or alters);
- by a walk over a folder above the migrations that the call does not name, in code that does not hold the end of an SQL file's name;
- by an SQL file elsewhere, or by one of typed queries, of which no path in the code shows the name or a folder, or that the code finds by reading one folder after the other (`os.ReadDir`);
- by a statement whose whole text, or whose table, comes from outside the code: the environment, a row, or a file that is no SQL file and that stood when the map was recorded or lies with no package;
- by a package outside the workspace that was linked before, that is none of those above, and that makes the statement or names the table itself, where no recorded test of the module shows that use;
- by code that a generator other than sqlc writes, that the tree under test does not hold, and that no recorded test executed;
- by an option of the `setupCode` that is a field, or a method that sends nothing itself, and that no recorded test used, or by a method of it that is handed on as a value and has the name of a field;
- by start code that sets a variable of a package outside the workspace (`http.DefaultTransport`), or that starts a goroutine;
- by a program that the `setupCode`, or something else than the test, starts.

For any other file of the change, such as a proto file, or one that the test's code has come to open by a name that is put together, an older record is trusted, as it is for every change.

### `kit`

The test kit: the code that hands each test its database.
The section is absent by default: the recorder then sets no variable and copies nothing.

| key | type | default | refused |
|---|---|---|---|
| `kit.protocol` | text | required when `kit` is present | any value but `use-v1` |
| `kit.useVar` | environment variable name | `TESTIMPACT_DB_USE` | see names |
| `kit.catalogVar` | environment variable name | `TESTIMPACT_DB_CATALOG` | see names |
| `kit.catalogsVar` | environment variable name | `TESTIMPACT_DB_CATALOGS` | see names |
| `kit.dirVar` | environment variable name | none | see names |
| `kit.copy` | section | absent | given without `kit.dirVar` |
| `kit.seedFailure` | section | absent | see below |
| `kit.seedSource` | text | `the test kit` | |
| `kit.hold` | section | absent | see below |

- `useVar`: the recorder sets it, for each test process, to a file where the kit appends one JSON line per database the test used.
- `catalogVar`: the recorder sets it, once per recording, to a file where the kit writes the catalog of the first database it hands over.
- `catalogsVar`: with `database.kinds`, the recorder sets it, once per recording, to a directory where the kit writes the catalog of the first database of each kind it hands over, as `<kind>.json`. Without kinds it is not set.
- `dirVar` and `copy`: before it starts watching the files tests open, the recorder copies the kit's own setup files to a scratch directory, and sets `dirVar` to it.
  The kit then reads its setup files from there, so its reads do not count as every test's reads.
  - `copy.from`: directory, required.
  - `copy.dirs` and `copy.files`: path elements under `from` to copy; missing ones are skipped.
  - `copy.requires`: a path element; the copy is made only when `<from>/<requires>` is a directory. Without it, `from` must be a directory.
- `seedFailure`: how the kit fails a test whose fixtures could not be applied: one message `<prefix><fixture path>: <error>`.
  - `prefix`: required, not blank.
  - `keep`: an integer of at least 1: how many trailing elements of the fixture path are kept.

  With it, `backstop` and `compare` can tell a failure that a stand-in test already showed (`ANSWERED`) from a miss. Without it, no failure is answered that way, which is stricter.
- `seedSource`: names, in the reason of a stand-in test, the code that writes the same rows into every test.
- `hold`: the kit holds one fixture for every test process of a package, made once by a process of the package's test binary, the holder, that the recorder starts before the package's tests and ends after them ([the test-kit protocol](kit.md#one-fixture-for-a-packages-tests)).
  When the section is present, `var`, `value` and `linePrefix` are required.
  - `var`: environment variable name: the variable the holder is started with set to `value`, and each test process of the package with the holder's handover. Refused when it is `useVar`, `catalogVar`, `catalogsVar` or `dirVar`.
  - `value`: text, not blank and without a NUL byte: what asks the package's test binary to hold.
  - `linePrefix`: text, not blank and without a line end: the start of the line the holder writes to its standard output; the rest of the line is the handover.
  - `coverVar`: environment variable name, optional: the variable the holder is started with set to an empty directory, into which it writes its coverage as its last act ([what the holder executed](kit.md#what-the-holder-executed)).
    The map then keeps what each package's holder executed, and a change to a [`held`](#shared) share reaches a package's tests only through what their holder executed.
    With it, `record` builds the test binaries with `-covermode=atomic` in place of `set`: `runtime/coverage` writes the counters of no other mode.
    Refused when it is `var`, `useVar`, `catalogVar`, `catalogsVar`, `dirVar` or `GOCOVERDIR`.

Keep `otherFiles: full` until `testimpact uses -a <map> -b <map>` shows that two recordings of the same tests agree on what they used of their databases.

```yaml
kit:
  protocol: use-v1
  useVar: SHOP_TEST_DB_USE
  catalogVar: SHOP_TEST_DB_CATALOG
  dirVar: SHOP_TEST_DB_DIR
  copy:
    from: db
    dirs: [migrations, fixtures]
    files: [roles.sql]
    requires: migrations
  seedFailure: {prefix: "testdb: apply fixture ", keep: 2}
  seedSource: "internal/testdb seed.go"
  hold: {var: SHOP_TEST_DB_HELD, value: hold, linePrefix: "testdb held ", coverVar: SHOP_TEST_DB_HOLDER_COVERAGE}
```

### `nx`

For a workspace that Nx runs through the `@nx-go/nx-go` plugin. See [testimpact with Nx and nx-go](nx.md).
The section is absent by default: a project file is then an ordinary file, and `prune` refuses to run.

| key | type | default | refused |
|---|---|---|---|
| `nx.projectFile` | path element | required when `nx` is present | see path elements |
| `nx.jobInputs` | list of `{path, why}` | `[]` | see patterns and reasons |
| `nx.judgedInputs` | list of texts | `[]` | a blank text |
| `nx.implicitDependencies` | list of texts | `[]` | a blank text |
| `nx.testsOnly` | list of `<project>:<target>` | `[]` | an entry without a project or a target |

- `projectFile`: the base name of a project's file, usually `project.json`.
  A changed project file runs every test of the planned module when it is the root's, the module's own, one of a directory the module lies under, or one inside the module, unless only its comments (keys that start with `//`) or the `inputs` of a `test` or `lint` target that leaves no files ([Nx](nx.md#changes-to-nxs-own-files)) changed.
  One that `fullRun` lists runs every test of every module, unless the change is in its comments and in inputs that only grew.
- `jobInputs`: files that every Go job reads beside the code, such as Nx's named inputs. For `prune`, a change to one keeps every job.
  The `.proto` files code is generated from are judged by who builds with that code, once the config names what that takes ([`generated`](#generated)). List them here until it does, and when a Go job reads them otherwise, such as a linter that opens them.
  Do list what that code is generated with, here or under `fullRun`: the generator's configuration outside `generated.proto.root`, the versions of its plugins, a second root of `.proto` files.
- `judgedInputs`: named inputs of `nx.json` whose files `prune` already judges, such as `goModule` or `goWorkspace`.
- `implicitDependencies`: projects a module may name in its project file's `implicitDependencies` without keeping its job.
- `testsOnly`: the jobs of the matrix, by their `project` field, whose only work is tests run by a plan. Only these can be left out when their plan picks no test.

**Go files of other modules.** For `prune`, a changed Go file keeps the job of the module it lies in, and the jobs of the modules that build with the package of its directory.
A package in a directory above does not take it, for the go command builds a package from the Go files of its own directory.
And a changed `_test.go` file keeps the job of its own module alone. The go command compiles it into the test binary of its own directory and into no other. That holds for an `export_test.go` and for a file of an external test package too.
So the job of another module builds and lints the same code with such a file and without it. And the plan of that module's tests picks those that opened the file when they were recorded.

Such a file does keep the job of every module that builds with the package beside it, or with one in a directory above it, where more than its own package takes the file, or where that cannot be told:

- It is a test file of that package, and `go list` names it as none of a package whose code loads.
  The go command reads the head of every test file of a package it loads. One whose build constraint, package clause or import lines it cannot read, or whose package clause names another package, breaks the build of every package that imports this one. An import of a package that is not there does not.
  Nor does `go list` name a file that a build constraint leaves out. And where one leaves out all of the package's code, `go list` does not say whether the test file fits it.
- Code is generated from it. [`generated.from`](#generated) or `generated.fromContaining` takes it, or a Go file of the repository has a `//go:generate` line, wherever it lies.
  Such a line may run a program over any file. So in a repository that has one, every changed Go file keeps these jobs, as any other changed file does.
- The package embeds it with `//go:embed`, or may, for some of the package's code is not in the tree or does not parse.
- It is a symbolic link, or one of the repository leads to it or, where it lies below the package, to a directory above it.
- It lies below the package, in a module that `go.work` does not use.
- It lies below the package, and code whose imports `prune` does not read may lead to it. It reads those of the modules of `go.work`, each by the path that says its directory.
  So these jobs stay in a repository where a `go.mod` or `go.work` file replaces another path by a directory, or takes in a directory that is no module of `go.work`. They stay too where a module of another repository requires one of the workspace.
  A file for `-modfile` counts with any `replace` by a directory, and so does the `go.mod` of a module outside `go.work` that has a `tool` line. Without one, such a module speaks for itself alone.
- It lies below the package, and a program that a `tool` line of a `go.mod` names builds with it, or with code that is not in the repository. In a workspace `go tool` runs the tools of every module.
- It imports other packages than before from outside the standard library, and the `go.mod` of the module replaces the file's module by its directory. `go mod tidy` then counts what the file imports for the module's `go.sum`, and `go mod tidy -diff` can fail.

A renamed file counts under both names.

`prune` does not see everything a job may do with another module's files:

- A linter that opens the test files of the packages a module imports. Name what it opens as an input of the target in the module's project file, such as `{workspaceRoot}/libs/store/*_test.go`: `prune` takes the path up to its first star, and a change there keeps the module's job. `jobInputs` takes a single file or a whole directory, and keeps every job.
- A program of the module that `./...` passes over, for it lies under `testdata` or a directory whose name starts with `_` or `.`, and that a check of the job names (`go vet ./testdata/prog`). What only such a program imports is not counted: name it as an input too.
- A program of another module that a target or a script starts, such as a generator, unless a `//go:generate` line or a `tool` line of the module's own `go.mod` says so. Name its code, and what it reads, as an input of the target or in `jobInputs`. An entry in `generated.from` keeps a job only where the file lies in or below a package that the module builds with.
- A package that a module imports through a symbolic link, by the path that a `replace` gives its module, or from a module that `go.work` does not use. Where it lies below no package that the module builds with, name its directory in `jobInputs`.
- All that `go mod tidy` reads. It also takes the `go.mod` of each replaced module, and packages that only the tests of the packages a module builds with import. Where it is checked, check it for every module in a job of its own.

### `related`

What a service of the repository is, by which `plan -related` narrows the plan of a change to the tests related to it.
The section is absent by default, and `plan -related` is then refused. Without that flag the section changes no plan.

An end-to-end test that starts the whole program executes the start of every service in it. One changed line there picks nearly all of these tests, and rightly so.
Where a merge queue runs every picked test before the change lands, an earlier run, such as that of a branch before its pull request, need not run them all.
Narrowed, the plan holds the tests that the change is about, and it says which others were picked and are left out.

| key | type | default | refused |
|---|---|---|---|
| `related.sources` | list of service patterns | `[]` | see below; empty where no service has `sources` |
| `related.tests` | list of service patterns of folders | `[]` | see below; empty where no service has `tests` |
| `related.except` | list of path elements | `[]` | see path elements |
| `related.services` | map of name to `{sources, tests}` | none | a name that is no path element or is in `except`, and one with neither `sources` nor `tests` |
| `related.services.<name>.sources` | list of patterns | `[]` | see patterns |
| `related.services.<name>.tests` | list of `<dir>/` patterns | `[]` | see patterns; a file |
| `related.always` | list of directories | `[]` | see directories |
| `related.share` | integer, percent | `20` | below 1, above 100 |
| `related.wholeUpTo` | duration | `100m` | see durations |

**Service pattern.** A path from the root that holds `{name}` once, where the name of the service stands. It takes one of three forms:

| form | takes |
|---|---|
| `libs/{name}/`, `libs/{name}/api/` | every file under that directory of each service |
| `db/{name}.sql` | one file of each service |
| `app/setup_{name}_*` | the files whose paths start so; `related.sources` alone takes it |

The name is one element of a path or a part of one, as short as the pattern lets it be: `app/setup_{name}_*` reads `orders` from `app/setup_orders_reads_test.go`.
A pattern is refused without `{name}` or with two, with `**/`, and with a `*` right after `{name}`, for nothing would say where the name ends.

- `sources`: where the code of a service lies, and its tables, its interface files, the file that wires it into the program.
- `tests`: the folders of its test packages. A changed file there is one of the service too.
- `except`: names that stand in the place of a service's and are none: code that the services share, or a helper package beside the tests.
- `services`: what the patterns do not say. A service whose tests lie in the folder of another names that folder under `tests`, and one whose code lies elsewhere names that under `sources`. A file of such a test folder stays one of the service that a pattern gives it.
- `always`: test packages whose picked tests run whatever the change touches, such as one that holds the walls between customers.
- `share`: from how many of all tests of the module on a reason is common, in percent.
- `wholeUpTo`: a plan whose picked tests took no longer when they were recorded, one after another, stays as it is.

```yaml
related:
  sources: ["libs/{name}/", "db/migrations/{name}/", "app/setup_{name}.go"]
  tests: ["e2e/{name}/"]
  except: [platform, harness]
  services:
    # The payments are tested with the bills.
    payments: {tests: [e2e/billing/]}
  always: [e2e/tenants]
```

**What stays.** With this section, a change of one line in `libs/orders` that every test executes is run with the tests of `e2e/orders` and `e2e/tenants`. A picked test stays in the plan where one of these holds:

- its package is of a service that the change touches: one of the changed files is the service's;
- its package holds a test file that came, changed or went;
- its package is one of `always`, or one that no pattern takes and `except` does not name: nothing says whose it is;
- one of its reasons is not common, for fewer than `share` percent of all tests are picked for it. Every reason counts, and not the first alone.
  A reason that is worded for each package counts as one: that a test file uses a changed name, and that the packages of the binary may start in another order;
- its record does not tell what it does: it is new, it failed or skipped itself, a process of it was lost, or what it used of its database is not known;
- it stands for other tests, as [Seed's stand-in](kit.md) does.

**When the plan stays as it is.** `plan` then writes the very file that it writes without the flag, exits 0 and prints why:

```
testimpact: e2e: the plan is not narrowed to the tests related to the change: no changed file that reaches a test is of a service
```

- The change touches no service, or only by files that reach no test, such as a `README.md`.
- A changed file that reaches a test lies in the folder of a service that has no test in the module, or is one of a service of `services` that has none. The line names it: say under `services` where its tests lie, or under `except` that it is no service.
  A word at `{name}` in the name of a file, not of a folder, is no service unless it has tests: `app/setup_metrics.go` need not be one's.
- A package of `always` that lies in the module has no test there: its name may be misspelt, or it moved.
- The picked tests took no longer than `wholeUpTo`.
- Nothing would be left out, or nothing but tests of `always` would stay.
- The plan is of every test, or of none.

What `plan` cannot read fails it as it does without the flag, with an exit code other than 0 and no plan written.
The flag is refused, with exit code 64, without the section or `-base`, with a flag of a recording (`-every`, `-rest`, `-full-after`, `-full-landings`, `-min-age`, `-shards`) and with `-related false`: write `-related=false`.

**What the plan says.** The log of `plan` and the first line of `run` say that the plan is narrowed, and `related` in the plan's file holds the rest:

| key of `related` | holds |
|---|---|
| `services` | the services that the change touches |
| `picked`, `pickedMillis` | how many tests were picked before, and their time as recorded |
| `common` | the reasons that the tests left out were picked for, each with its number of tests |
| `leftOut` | each test left out, `<package> <name>` |

`picks`, `pickedMillis` and `runs` are of the tests that stay. A caller that vouches for the run must hand on `leftOut`: those tests were picked, and did not run.

**A narrowed run is never one of the whole plan.** So:

- use the flag only where a later run of the same change, planned without it, runs every picked test before the change lands. In a run of GitHub's merge queue (`GITHUB_EVENT_NAME` is `merge_group`) it is refused;
- never name a commit that ran narrowed as one that was tested in full ([`-proven`](#once-one-green-run-is-enough));
- `record`, `merge`, `matrix`, `run -rest`, `selections`, `backstop`, `attribute` and `levels` refuse a narrowed plan, for a map must not carry a test left out as one that the change does not reach;
- `compare` prints a `RELATED` line, and no `MISS`, for a failed test that the narrowing left out;
- where a gate's run of a pull request used the flag, `prlevels` takes its success for nothing, and `backstop` and `attribute` say of a test left out that it was left to a later run.

With [impact levels](levels.md) in mode `on`, the plan at the levels is the one that is narrowed.

### `github`

Names of the recording and of the CI check on GitHub, read by `fetch` and `selections`.

| key | type | default | refused |
|---|---|---|---|
| `github.trunk` | text | none | a blank text |
| `github.mapWorkflow` | file | none | see patterns (files only) |
| `github.gateWorkflow` | file | none | see patterns (files only) |
| `github.mapArtifact` | text | `test-impact-map-` | a blank text |
| `github.selectionArtifact` | text | `test-impact-selection-` | a blank text |

- `trunk` and `mapWorkflow`: the branch and the workflow file whose push runs publish the maps. `fetch -branch` and `fetch -workflow` override them; without either, `fetch` refuses.
- `gateWorkflow`: the workflow file of the CI check that runs plans. `selections -workflow` overrides it; without either, `selections` refuses.
- `mapArtifact`: a map is published as the artifact `<mapArtifact><module>`, with each `/` of the module's directory replaced by `-`.
- `selectionArtifact`: the names of the artifacts that hold the CI check's plans start with it.

### `names`

| key | type | default | refused |
|---|---|---|---|
| `names.gate` | text | `gate` | a blank text |

How the outputs of `plan`, `backstop` and `selections` name the CI check that runs plans.

### `record`

| key | type | default | refused |
|---|---|---|---|
| `record.maxAutoLanes` | integer | `16` | below 1 |

The most tests a recording runs at one time with `-jobs auto`.
The recorder may run fewer, by the processors and memory of the container it runs in.

### `trust`

Impact levels: how far the selector's broad rules may narrow, and what moves their levels.
The section is absent by default, and then every key below has its default: mode `off`, and every rule locked at its widest level.
`plan` acts on the mode, for a plan made with `-base` alone, and `levels` after a recording of every test; every subcommand that reads the config checks the section.
[levels.md](levels.md) tells the tiers, the modes, the evidence and the CI wiring as one story.

Some rules of the selector are broad on purpose. Each has a ladder of levels, widest first: the widest is the rule as it always was, and the level after it picks fewer tests.

| rule | ladder, widest first | the narrower level |
|---|---|---|
| `sometimes` | `package`, `function` | a changed function that a test executes only sometimes picks the tests that executed it, not every test that executed its package |
| `stale` | `db+came`, `came` | an older record is picked again only for a change that takes back what landed since the map's commit (a revert, or an edit that ends at the old text), for a file in a package that came after the map's commit (one of which the repository held no Go file but test files at the map's commit and holds another now, not merely one the module's map does not know), for a data file that a test file of the test's package [embeds](#embedded-files) or for a [keyed file](#keyedembeds) of which such a package, or a function that a landing added, names a changed key, not for a migration, a fixture or the roles by [what the test's code can come to](#records-older-than-the-code), nor for a keyed file of which any key came or went, nor for a [`.proto` file](#generated) of which the record does not show the test to meet what changed |
| `registration` | `readers+probe`, `readers`, `on-call` | `readers`: an init function that only registers picks the readers' tests, without the cheapest test of each binary; `on-call`: a new entry of a [registry](#registries) whose entries act on call picks the tests that go through the entries and a few of the cheapest tests, not every reader's |
| `startup` | `every-linker`, `probe` | a change to what runs at start picks the cheapest test of each binary that links the package, not every test of it |
| `declUses` | `transitive`, `direct` | a changed declaration picks the code that names it, without following the declarations that name it in turn |
| `common` | `every`, `cover` | a change to code that a large part of the tests execute picks a sample of them that together execute everything that [stands behind it](levels.md#common-code), not every test that executed it |

| key | type | default | refused |
|---|---|---|---|
| `trust.mode` | `off`, `shadow` or `on` | `off` | any other value; `shadow` or `on` without `github.trunk`, `github.mapWorkflow` and `github.gateWorkflow` |
| `trust.scope` | `repo` or `module` | `module` | any other value |
| `trust.ladders.<rule>` | list of levels | the rule's widest level alone | a rule not in the table above; an empty list; a level not of the rule's ladder; a list that does not start at the widest level, or skips, repeats or reorders levels |
| `trust.common.share` | integer, in percent | `20` | below 1; above 100; no whole number |
| `trust.shared.narrow.window` | integer | `30` | below 1 |
| `trust.shared.narrow.maxReachMisses` | integer | `0` | below 0 |
| `trust.shared.narrow.fewRunners` | integer | `50` | below 1 |
| `trust.shared.narrow.step` | integer | `1` | below 1 |
| `trust.shared.narrow.every` | [duration](#shared-value-rules) | `24h` | see durations |
| `trust.shared.onMiss` | `reset` or `step` | `reset` | any other value |
| `trust.shared.steps` | integer | `1` | below 1 |
| `trust.shared.ruleGap` | `none`, `step` or `reset` | `none` | any other value |
| `trust.shared.cooldown` | [duration](#shared-value-rules) | `7d` | see durations |
| `trust.pr.reds` | integer | `1` | below 1 |
| `trust.pr.onRed` | `reset` or `step` | `reset` | any other value |
| `trust.pr.steps` | integer | `1` | below 1 |
| `trust.pr.onGreen` | `step`, `shared` or `stay` | `stay` | any other value |
| `trust.pr.counts` | list of `test` | `[test]` | an empty list; any other value |
| `trust.checks.rerun` | integer | `1` | below 0 |
| `trust.checks.base` | `known` or `off` | `known` | any other value |

- `mode`: `off` leaves every plan as it is without the section. `shadow` works out the plans at the levels and still runs the plan without them. `on` runs the plan at the levels.
  In `shadow` and `on`, `plan -base … -levels <file>` reads the shared level file, which the map's workflow publishes beside the map.
  It takes the file's levels for the module (`scope: module`) or for the whole repository (`scope: repo`), and no rule narrower than its floor.
  Without a file, or with one of another map commit or module, every rule is at its widest and the plan says why.
  So too with a file this version cannot use: one that is not JSON, or that names a rule or a level it does not know (a newer version's may). The plan sets it aside as `fetch -levels-out` does, and does not fail: `levels.problem` says `the level file <file> is set aside:` and why. `prlevels -shared` and `levels -before` set such a file aside too.
  In `shadow` the plan stays the one at the widest levels. Its `levels` block records the levels, how many tests they would run, the tests they would leave out by the rule that owns each, and each rule's next level, also past its floor.
  A test is owned by the one rule that, put back to its widest alone, picks it again (and not merely for the sample of `common`, which may be another one then); where none does, or more than one, it goes under `combined`, and `combinedBy` names the rules.
  A plan of every test stays one: the levels make no selection for it.
  `compare` then prints a `LEVELS` line for each failed test the levels would have left out; its exit status does not change.
  In `on`, the plan's `mode`, `picks`, `pickedMillis` and `runs` are those of the plan at the effective levels; its `levels` block is the one of `shadow`, `dropped` included, plus `widest`: the pick count and time of the plan at the widest levels.
  A plan of every test stays one, and a plan at the levels that picks no test is `empty`. Where a level file is in doubt (any problem that leaves every rule at its widest in `shadow`, an own file the plan cannot take, or one that fell back to the shared level for any reason), every rule is at its widest and `levels.problem` says why.
- `scope`: a level is kept for the whole repository (`repo`) or for each module (`module`).
  In this version each module's level file holds its own levels under the key of `repo` too, moved only by that module's recordings: a miss in one module does not widen another's.
- `ladders`: the levels a rule may take, widest first. The last one is the rule's floor: no level narrows it further. A ladder of one level locks the rule at its widest, and so does leaving the rule out.
  The rule `common` alone is not judged at all where `ladders` leaves it out: no plan's `levels` and no level file names it. A version that does not know a rule sets a level file aside that names it, and every rule is then at its widest. So bring a version that knows `common` to every branch first, and then name it: `common: [every]` keeps it locked and shadowed, `common: [every, cover]` lets it narrow.
- `common.share`: a function, or a block where the map holds blocks, is common when at least this share of the tests of the module's map executed it, and at least 100 of them. What fewer than the share executed is what can stand behind it.
- `shared`: what moves the level that every pull request shares. Only a recording of every test after a landing moves it.
  - `narrow`: a rule narrows by `step` levels when its last `window` exposures (landings whose plan its next level would have narrowed) hold at most `maxReachMisses` reach misses and no narrowing miss, at most once each `every`. A function that `fewRunners` or more tests execute makes no reach miss.
  - `onMiss`: a test the narrower level left out that then failed widens the rule to its widest (`reset`), or by `steps` levels (`step`).
  - `ruleGap`: what a failure that even the widest level would have left out does to the rules the landing's plan was judged narrower than their widest at: nothing (`none`), `steps` levels toward the widest (`step`), or to the widest (`reset`). It acts with `levels -attribution` alone.
  - `cooldown`: no rule narrows for this long after it widened.
  - `testimpact levels` moves the shared level after a recording of every test (`plan -every`), from the level file before, the gate plans of the landings since (`selections`), the recording's failed tests and the maps before and after it. It writes the next level file of the new map's commit; `fetch -levels-out` hands it to the gate with the map.
    An exposure of a rule is a landing whose plan, judged at the rule's current shared level, its next level would have narrowed. A reach miss is a test that next level left out whose record in the new map runs a function the landing changed or added that its record before did not run and that fewer than `fewRunners` tests of the new map run.
    For the rule `common` it is one only where, beside that, no test that the plan at that level picks runs the function in its new record: to stand for the others is what the sample is for. A new test counts among those that the plan picks.
    Times are the new map's `recordedAt`, never the clock. Any step of a level starts its window empty.
    With `-attribution <file>`, what `testimpact attribute` wrote of the recording, each failed test moves the level by its class: only a `narrowing-miss` widens, and only the rules that left the test out (a test under `combined` widens each rule `combinedBy` names, or each rule the plan was judged narrower at); a `rule-gap` moves by `ruleGap`; `flake`, `recorder-only`, `inherited`, `landed-red`, `met-by` and `unknown` move nothing; and a landing that an `unknown` failure may be of is no exposure.
    Without `-attribution`, a failed test of the recording that a landing's levels left out (`levels.dropped`) widens that rule by `onMiss`, whatever made it fail. But for one that failed in a variant's pass alone, and that `metBy` left out of the landing's plan of that pass.
  - `testimpact attribute` gives each failed test of a recording of every test one class, checked in this order:
    `flake`, when a run of it again under the recorder (`record -plan` of that test alone, up to `-reruns`, default `checks.rerun`) at the recording's commit passes;
    `recorder-only`, when those fail and `go test -run` passes;
    `inherited`, when the map before holds it as failed or skipped;
    then the landing that broke it is searched for among the landings since the module's recording of every test before: one is that landing; among two or three the test runs at each landing's commit, in a worktree, from the oldest; among more it is bisected, at most 4 runs for 14 landings.
    By that landing's gate run: `landed-red` when the run ran the test and it failed there; `met-by` when the test failed in a variant's pass alone and the plan of that pass left it out by `metBy`; `narrowing-miss` when its plan's levels left it out (`levels.dropped`); `rule-gap` when even the widest levels left it out.
    `unknown` when no landing can be found, the runs pass `-budget`, what its gate ran cannot be read, or the gate ran the test and it passed there.
    The search takes the test to be red under `go test -run` at the recording's commit (with `-reruns 0` it runs there once for that); where it is not, the class is `unknown`. The runs at the landings need a clone at the recording's commit that holds the landings' history (`git worktree add`).
    In `shadow` the gate runs the widest plan, so it ran every test its levels would leave out: a failure that broke there is `landed-red` or `unknown`, and a `narrowing-miss` comes only from a gate in `on`, which runs the plan at its levels.
    A landing without a merge-queue run (an admin merge) is judged by its pull request's newest `pull_request` run, which `selections -pull-request-runs` reads; the pull request is the number a squashed commit's subject ends with, `(#N)`.
    `backstop -attribution <file>` prints each failed test's class beside its verdict; its verdicts and exit status do not change.
    A recording that is not of every test is no evidence: the level file is carried on to the new map's commit unchanged. In mode `off` `levels` writes nothing; in `shadow` it moves the level as in `on`.
- `pr`: what moves a pull request's own level. Only its own gate runs move it.
  - `reds`: how many reds of its own, since its last green run, widen a pull request's own level of a module. The red that reaches the number applies `onRed`, and so does each one after it; the reds before it move nothing. An attempt is one red, however many tests failed in it, and one that applies `onGreen` sets the count to 0; an attempt that moves nothing leaves the count as it is.
    Above 1, the runs before that red can miss a test that only the widest levels pick: see [what moves the own level](levels.md#what-moves-the-own-level). Where nothing records every test after a landing, leave it at 1.
  - `onRed`: the pull request's own red widens the level to the widest (`reset`), or by `steps` levels (`step`).
  - `onGreen`: a green run brings it one level back toward the shared level (`step`), straight back (`shared`), or leaves it until the pull request lands (`stay`).
  - `counts`: the failures that count as the pull request's own red. Only `test`, a picked test that failed, exists for now.
  - `testimpact prlevels` works out the own level before the gate plans. It reads the gate's runs of this repository and workflow that are the pull request's own: its `pull_request` runs of its head branch that GitHub ties to it, and its `merge_group` runs, whose head branch starts with `gh-readonly-queue/<trunk>/pr-<n>-`. Each attempt of a run is read on its own, and each job's artifact of it; attempts are replayed in the order their artifacts were kept, so a run run again comes after the runs between.
    The queue's runs are listed down to the first page older than the pull request's oldest run of its own; without one (GitHub ties a fork's runs to no pull request), the newest page alone.
    It starts at the shared level, clamped to the floors. An attempt whose verdict holds an `own` failure of a test the plan picked is a red of its own, even in a run that was cancelled after, and applies `onRed` once `reds` of them stand; an attempt that ended in `success` and planned the module applies `onGreen`, whatever flakes its verdict holds, but not with an `unjudged` test the plan picked; a flake, an inherited, nontest or unjudged failure, a cancelled run and a missing verdict move nothing. After each the level is put back to the shared level wherever it is narrower.
    Where an artifact has expired, no run can be read, or the request limit is reached, the own level is the shared level, and the file's `fallback` and the output say why; the events read before are kept, and moved nothing. Each run costs a request for its artifacts and one for each job's archive: raise `-requests` for a gate of many jobs.
    The file holds `format`, `pr`, `module`, the shared file's `mapCommit`, the levels by scope key and rule, and `events` (run, attempt, event, module, class, why, how many reds of its own stood after it, the level after) to audit by.
    `plan -levels … -own <file>` judges each rule at the wider of its shared and its own level; the plan's `levels` block records `shared`, `own`, `ownFrom` and `effective`. An own file of another map commit is taken all the same: the wider of the two is never narrower than the shared level. An own file that is not JSON, or that names a rule or a level this version does not know, is set aside: the own level is the shared one, and in `on` every rule is at its widest.
    In this version each module's own level is moved by that module's verdicts alone, also under `scope: repo`.
- `checks.rerun`: how often a failed test runs again before it counts as red. `checks.base`: `known` takes a test known to fail on the base as not the pull request's own; `off` asks nothing of the base.
  `verdict` applies them to a gate job's failures, in this order: a test that passes on a run again is a `flake`; with `base: known`, one that the map the plan read holds as failed or skipped is `inherited`; one without an answer is `unjudged`; any other is the pull request's `own`. A package that failed without naming a test, such as one that a time limit cut, and an empty log are `nontest`, never `own`.
  A test has no answer where it passed on no run again and not each of its `rerun` runs came to its end: `verdict` was stopped before or while it ran, as by a time limit around the command (`timeout 300 testimpact verdict …`); go test's own `-timeout`, or the system's kill for memory, cut it; or the test never began, as where its package did not build. The test may be the pull request's own red or a flake: it widens no level, and `green` in the file is false.
  A run again that skips the test, or finds no test of its name, has come to its end without a pass.
  `verdict` writes its file before each run again, so what stops it leaves the answers it had. Keep that file, and do not make the verdict again with `-rerun 0`: that runs nothing, and calls every test `own` that the map does not hold as failed or skipped, one that had just passed too.
  With `rerun: 0` no test runs again, and the failure in the log is the answer: a flake is then `own`. `rerun: 0` with `base: off` makes every failure `own`, flakes and inherited ones among them: unsafe.

```yaml
trust:
  mode: shadow
  ladders:
    sometimes: [package, function]
    stale: [db+came, came]
```

## The neutral defaults

Without a file, or for every key a file leaves out, the defaults hold.
The rule behind them: where nothing says what a file reaches, every test runs.

- The module prefix is derived, and refused when it does not fit every module.
- `otherFiles: full`: a changed file outside the Go code and outside the module runs every test.
- `build.constraints: all`: every test file counts.
- No `variants`: the tests run in one pass, and `-variant` is refused.
- No `tooling`, `shared` or `registries`: an `init` change reaches every test that links its package.
- No database rules and no kit: database files are judged like any other file, so `otherFiles: full` applies.
- No `nx`: project files are ordinary files, and `prune` refuses.
- No `github.trunk` or workflows: `fetch` and `selections` need their flags.
- No `related`: the tool does not know what a service is, and `plan -related` is refused.
- `trust.mode: off`: no impact level narrows a plan, and every rule is locked at its widest level.

The cost is breadth: an untuned repository sees many full plans.
Run in shadow mode first, read the reasons the full plans give, and add `quiet`, `fullRun`, `tooling` and the kit as they show.
One thing no default can know: state that one test process builds and others use. Declare it under `shared`.

## A complete small example

```yaml
version: 1

fullRun:
  - path: Makefile
    why: "it decides how every test is built and run"
  - path: .github/workflows/tests.yml
    why: "it decides how every test runs in CI"
    once: true
  - path: .github/workflows/record-maps.yml
    why: "it decides how the maps are recorded"
    recordingOnly: true

quiet:
  - README.md
  - docs/
  - .github/workflows/record-maps.yml

shared:
  - paths: [internal/testdb/]
    package: internal/testdb
    entry: internal/testdb/testdb.go#Open
    why: "the template database every test copies"

github:
  trunk: main
  mapWorkflow: .github/workflows/record-maps.yml
  gateWorkflow: .github/workflows/tests.yml
```
