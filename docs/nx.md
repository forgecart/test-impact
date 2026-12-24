# testimpact with Nx and nx-go

This guide is for a Go workspace that Nx runs through the `@nx-go/nx-go` plugin.
Nx decides which projects a change affects.
testimpact decides which tests of those projects to run.
The picked tests run through `testimpact run`, not through the plugin's test target.

## Checked with

- Nx 24.0.6
- @nx-go/nx-go 24.0.0
- Go 1.27 (go1.27.3)

Recording the maps works on Linux only: `testimpact record` watches the files each test opens with inotify.
The commands this guide runs (`plan`, `action`, `run` and `compare`) also build for macOS, Windows and FreeBSD.

## The example workspace

The guide uses this layout:

```
go.work            use ./e2e, ./libs/payments, ./services/api
nx.json
package.json
libs/payments/     module example.com/shop/libs/payments
libs/payments/fees/
services/api/      module example.com/shop/services/api, imports libs/payments
e2e/               module example.com/shop/e2e, imports services/api
db/migrations/     SQL files, in no project
tools/pins/        modules that pin tool versions, not in go.work
```

And this `nx.json`:

```json
{
  "plugins": [
    {
      "plugin": "@nx-go/nx-go",
      "exclude": ["tools/pins/**", "e2e/**"],
      "options": { "generateTargetName": "go-generate" }
    },
    {
      "plugin": "@nx-go/nx-go",
      "include": ["e2e/**"],
      "options": { "generateTargetName": "go-generate", "testTargetName": "e2e" }
    }
  ],
  "namedInputs": {
    "goModule": ["{projectRoot}/**/*", "!{projectRoot}/**/*.md"],
    "goWorkspace": ["{workspaceRoot}/go.work", "{workspaceRoot}/go.work.sum", { "runtime": "go version" }]
  },
  "targetDefaults": {
    "@nx-go/nx-go:test": {
      "cache": true,
      "inputs": ["goModule", "^goModule", "goWorkspace"]
    }
  }
}
```

The plugin is registered twice:

- The first entry makes a project of every Go module except `e2e` and the pinned tool modules.
  Its test target keeps the default name `test`.
- The second entry makes a project of the `e2e` module only, and names its test target `e2e`.
  So `nx run-many -t test` and `nx affected -t test` leave the end-to-end tests out, and they run in a step of their own.
- `generateTargetName: "go-generate"` renames the plugin's `go generate` target, which is called `generate` by default.

The `namedInputs` and `targetDefaults` matter for the projects Nx lists.
The plugin gives its test target these inputs: the project's `go.mod`, `go.sum` and `.go` files, and the root `go.mod`, `go.sum`, `go.work` and `go.work.sum`.
They hold no file of the projects it depends on.
Asked for a target (`-t test`), Nx 24 lists a project as affected when the change reaches the inputs of that target's task, unless `nx.json` sets `"affected": { "legacy": true }`.
With the plugin's inputs alone, a change to `libs/payments/payments.go` lists `payments` only, not `api` or `e2e`, which import it.
A change to `libs/payments/testdata/rates.json` lists no project at all.
With the inputs above, both changes list all three.
The `targetDefaults` entry is keyed by the executor, so it also applies to the `e2e` target.

## How the units line up

nx-go and testimpact both work per Go module, so a project and a module are the same thing here.

- **nx-go** makes a project of every `go.mod` its entry includes.
  The project's root is the module's directory.
  Its name is the directory's last segment: `libs/payments` is `payments`, `services/api` is `api`.
  If two names collide, rename one in its `project.json`.
  A `go.mod` at the workspace root becomes a project only when the root has a `project.json`.
- **Targets.** Every project gets `test`, `lint`, `tidy` and the generate target.
  A module with a `main` package also gets `build` and `serve`.
  The test target uses the executor `@nx-go/nx-go:test`.
  It runs `go test ./...` in the project's directory, with `cache: true`.
- **Dependencies.** nx-go reads the import lines of every `.go` file, test files included.
  It maps each import to the project whose directory holds the imported package.
  So `api` depends on `payments`, and `e2e` on `api`.
- **testimpact** keeps one map per module of `go.work`, and plans one module at a time: `testimpact plan -module libs/payments`.
  `testimpact modules` lists the modules it sees.
  A plan names packages by their directory under the workspace root, `libs/payments/fees`.

The two line up when every `go.mod` the plugin sees is a module of `go.work`, and every module of `go.work` is a project.
That is why the example excludes `tools/pins/**`: those modules are not in `go.work`.

testimpact also needs every module path to be one prefix plus the module's directory, or the path that `module.paths` of `.testimpact.yaml` gives the module ([config](config.md#modulepaths)).
Here the prefix is `example.com/shop/`, and `libs/payments` is `example.com/shop/libs/payments`.
testimpact derives the prefix from `go.work`, or reads `module.prefix` from `.testimpact.yaml`.
It refuses a workspace where no prefix fits every module.
It does not support a module at the workspace root (`use .` in `go.work`).

## Who decides what

### Nx decides the projects

Nx's affected selection lists the projects to test.
testimpact never adds a project to that list.
A test runs only if Nx lists its project.

So the test targets' inputs set the outer bound.
A file that is in no test target's inputs makes Nx list no project, and testimpact is never asked.
In the example, `db/migrations/` is in no project's inputs.
A change to a migration there lists nothing.
Add such files to the inputs of the tests that read them, for example `"{workspaceRoot}/db/**/*"` in the test target's `inputs`.
Nx then lists those projects, and testimpact judges the change inside each one.

### testimpact decides the tests

For each listed project, `testimpact plan` reads the module's map and the change, and writes a plan.
A plan has one of three modes:

- `picked`: some tests run. Each picked test has the reason it was picked.
- `empty`: the change reaches no test of the module.
- `full`: every test runs. The plan lists each reason.

`plan` prints the same to its standard output, so the CI log shows why each test runs.
It also lists the changed files that reach no test.

When testimpact cannot tell whether a change reaches a test, it runs the test.
When it has no map it can trust, the plan is `full` with the reason `no map: …`.
It does not trust a map of another module, a map whose commit is not in the clone, or, with `-trunk`, a map whose commit is not on the trunk.

### Changes to Nx's own files

These rules look only at the files of the change, from the base to the head.
The same files changed between the map's commit and the base never make a plan `full`.
The configuration is `.testimpact.yaml` at the workspace root, or the file that `-config` names ([every key](config.md)).

- **`nx.json`, the root `package.json`, and the package manager's lock and workspace files** (`pnpm-lock.yaml`, `pnpm-workspace.yaml` with pnpm).
  They decide how every task runs and which Nx and plugin versions run it.
  No recording can see that, so list them in `fullRun`.
  A change to any of them then makes the plan `full`, with the reason `<file> changed: <why>`, but for comments and inputs of `nx.json` that only grew (below).
- **A project file** (`project.json`), when the config's `nx` section names it in `nx.projectFile`.
  Its place decides:
  - the root's project file: every test of every module runs;
  - the module's own project file, or one in a directory the module lies under: every test of the module runs, since its targets decide how the tests run;
  - a project file inside the module: every test of the module runs;
  - any other project file makes nothing run by itself.
    A test that opened it when it was recorded is picked.
    Otherwise the plan lists it among the files that reach no test.

  Wherever the file stands, a change to its comments (keys that start with `//`), or to the `inputs` of its targets `test` and `lint`, makes nothing run by itself either.
  Inputs decide when Nx may use a result again, and a target that runs, runs as before.
  Of the module's own file, and of one above or inside it, such a change also picks the tests whose code changed since the map's commit, and those that opened another file that did, at every level of `stale`: nothing recorded what they open now.
  Any other change counts, also one to the `inputs` of any other target, such as `build`, a code generator or the `e2e` of the example.
  Such a target may leave files for the tests, and its inputs decide whether Nx takes an older result for a new one.
  That it names no `outputs` does not show that it leaves none: Nx also takes them from a plugin, from a `package.json` beside the project file and from `options.outputPath`, and has its own for `build` and `prepare`.
  The `inputs` of `test` and `lint` count too when the project file, or a default for them in the `targetDefaults` of `nx.json`, names `outputs`, and when one of these two files says that another target runs them first (`dependsOn`).
- **Comments, and inputs that only grew**, in `nx.json` or in a project file that `fullRun` lists, make nothing run by themselves.
  The `inputs` of each target count here, those of `test` and `lint` too, and a project file of the module, or above or inside it, is judged as such as well.
  With more inputs Nx takes an older result less often, and a target that runs, runs as before.
  With fewer it may take an old result for code that changed.
  So every list has to hold all that it held: each set of `namedInputs`, and the `inputs` of each target and of each entry of `targetDefaults`.
  And what came to a list must not have changed with it, and has to be there.
  A generator may read a file that no list names yet, as one that reads each file of a folder does.
  A change that adds such a file and names it changes the generated code, and no recording has seen that.
  A list is read as each project has it: a name stands for what its set holds, and a project's own set goes over the one of that name in `nx.json`.
  So the name of a set may take the place of the files it holds.
  Of a project file that the change touches too, only one that `fullRun` lists is held against what it was: any other is read as it is now.
  More is a pattern of files, a variable, `go version` (a file that picks the Go release belongs in `fullRun`), and a pattern with `!` fewer.
  The plan stays `full` for everything else:
  - any other key: an option, `dependsOn`, `outputs`, `cache`, a plugin, or `inputs` where a target had none;
  - an input that came with what it names: the change also touches a file under a pattern that came or under one with `!` that went, or a file that holds the name of a variable that came, now or before, and may set it, which a test file does not.
    A pattern with a part `..` may take any file, and in the file of a project that names its `root` a pattern under `{projectRoot}` one of any folder.
    A submodule or a link that the change touches may hold any file below its path, and set any variable; a file without an end of line is taken for a link;
  - an input that names no file of the tree: what it names may lie behind a link, in a submodule or where git ignores it, and may have changed under another path.
    An input of `nx.json` under `{projectRoot}` has to name a file in one folder, of a project or not.
    By a last `**` a pattern takes what lies in a folder, and no file of the folder's name.
    Of the other signs of a pattern only lists of texts (`{a,b}`) and sets of signs (`[ab]`) are read here: a new pattern with a group, as `@(a|b)`, keeps the plan `full`;
  - a file that a generator has among its inputs by its own name, or had there before the change: by a path or by a pattern that ends in the name, as `{workspaceRoot}/nx.json`, `{workspaceRoot}/**/project.json`, `^{projectRoot}/project.json` and `{workspaceRoot}/{nx,package}.json` do.
    It may write what the file says into its code.
    A generator here is a target of any project with `outputs`, in the project file or in a default that may be its. An empty list of them is none;
  - a set that came, went or has another name, for a plugin may ask for it; but a project's own set that comes over one of `nx.json`, or goes, is held against that one;
  - one more pattern with `!`, and any change of the patterns of a list that has only such ones under a root, for these alone take every other file of it;
  - a list with a pattern that does otherwise than its first character says: a `!` further in, for `{projectRoot}/src/!(vendor)/**/*` leaves `vendor` out for every other pattern too; a `!` before a group at the root, for `!{workspaceRoot}/(a|b)/**/*` takes every other folder; and a part that ends in `?`, `+` or `@`, for Nx before 24 may drop such a pattern;
  - a command other than `go version` that came or went, for any file of the change may decide what it answers, and any other kind of input that did, such as `^name` or `externalDependencies`;
  - a list that is not read, in any project: sets that name each other, an object that names a set or files (`{"input": ...}`, `{"fileset": ...}`), an `nx.json` that `extends` another file, a `package.json` that gives its project sets or targets (`nx`), a file that does not parse;
  - what a landing since the map's commit gave a list, and the change takes back.

  Such a change picks the tests that opened the file.
  It also picks those that opened another file that changed since the map's commit, at every level of `stale`: that one may lead them to this file now, as the list of projects in `nx.json` does.
  Where a recording showed that such a file was opened by another test, which ran beside this one, this one counts as having opened it only where its code may open it ([Limitations](../README.md#limitations)).
  In a module where a test opened the file, those whose code changed since the map's commit are picked too where that code, as it is now, can come to what may open it: its name or an embedding of it, a file that names it, a walk or a pattern beside code that opens a file, or another program.
  What such a test did before the landing does not count, for a flag or another folder may lead it there since.
  Missed are a name that comes from the environment, that is made letter by letter, that a file spells in parts, or that a file holds which only another file names; a link in a folder that a test file writes out; a library from outside the workspace that lists or opens files by a method, or by a function whose name does not say so; and an `init` function that opens the file by a function out of a list, a field or a local variable, or that hands a library a local variable whose methods open it.
  In any other module such a record is trusted, as it is for every other file outside the module.
  Four things stay unseen:
  - the lists that a plugin gives a project, and its `outputs`;
  - what a generator reads of `nx.json` or of a project file, where its target has no `outputs` or does not have the file among its inputs by name: where it leaves something of a comment or of the inputs, the change alters that. Nx counts `nx.json` for every task by itself, so no list need name it;
  - a file behind a link, or one that git ignores, where the input takes a file elsewhere too: the change names the one by the path that the link leads to, and the other not at all;
  - what an earlier job left in Nx's cache, where it outlives the job: a generator that lacked an input may have answered with old code, and once it has the input it runs, so what it leaves may differ though nothing else changed.
- **The project file of a project whose targets every Go test target runs first**, such as a shared code generation project.
  Its targets change generated code that no recording has seen.
  List that file in `fullRun` as well.
- **`go.work` and `go.work.sum`** always run every test, and so does `.testimpact.yaml` itself, unless it marks itself [`once`](config.md#once-one-green-run-is-enough).
  A changed `go.mod` or `go.sum` is judged by the module versions it resolves to.
  When those cannot be worked out, every test runs.
- **Any other file outside the module** that no rule lists is decided by `otherFiles`.
  With `otherFiles: full`, the default, the plan is `full`.
  With `otherFiles: reached`, the file picks the tests that opened it when they were recorded, if any.
  Without an `nx` section, a project file is such a file.

A `.testimpact.yaml` for the example:

```yaml
version: 1
fullRun:
  - {path: nx.json, why: "it decides how every task of the workspace runs"}
  - {path: package.json, why: "the versions of the workspace's task runner"}
  - {path: pnpm-lock.yaml, why: "the versions of the workspace's task runner"}
  - {path: pnpm-workspace.yaml, why: "the versions of the workspace's task runner"}
nx:
  projectFile: project.json
```

Nx decides separately which projects such a change lists.
`nx.json`, for one, is in the hash of every task, so Nx lists every project that has the target.

## The recommended integration

Use one base commit for Nx and for testimpact. Then, in CI:

1. **List the projects.**
   `nx show projects --affected -t test --base=<base> --head=HEAD --json` prints their names as a JSON list.
   `nx affected -t test` would run the same selection.
2. **Plan each project.**
   Read the project's root with `nx show project <name> --json` (`.root`).
   Then run `testimpact plan -module <root> -map <map> -base <base> -head HEAD -trunk <trunk> -out <plan>`.
   Then `testimpact action -plan <plan> -mode on` prints what to do.
3. **Run the test target's dependency tasks through Nx.**
   `nx run-many -p <name> -t test --graph=stdout` prints the task graph as JSON.
   The keys of `.tasks.tasks` are the task IDs, `<name>:test` among them.
   Run every other ID with `nx run <id>`.
   These are the tasks the test target depends on, such as code generation.
   Nx runs them as it always does, from its cache where it can.
4. **Run the picked tests:** `testimpact run -plan <plan>`.
   It runs `go test -count=1 -run '<pattern>' <packages>` in the module's directory, once for each group of packages in the plan.
   It fails when any of those calls fails.
   `-packages <dir,...>` runs only the picks of those packages (see [Burn-in of the picked tests](#burn-in-of-the-picked-tests)).

This guide assumes each module's map is already at hand.
Recording and publishing maps are sketched in the [README](../README.md#ci-on-github-hosted-runners).

### What `action` prints, and what to do

| `action` | When | What the script does |
|---|---|---|
| `picked` | mode `on`, plan `picked` | steps 3 and 4 |
| `none` | mode `on`, plan `empty` | nothing: no test of the project runs |
| `every` | mode `on`, plan `full`, made with a map | run the test target through Nx |
| `affected` | no map the plan could trust, in any mode | run the test target through Nx, as without testimpact |
| `shadow` | any mode but `on`, with a map | run the test target through Nx, then `testimpact compare` |

`-mode` defaults to `shadow`.
Only the mode `on` lets a plan keep a test from running.
`testimpact run` takes only a `picked` plan; it refuses a `full` or an `empty` one.

### Shadow mode

Start in shadow mode, and return to it whenever you doubt the picks.
Every test runs, as before.
Then `testimpact compare -plan <plan> -log <file>` reads the run's output.
It prints a `MISS` line for each failed test that the plan had not picked.
A package that failed without naming a test counts as missed, unless the plan picked a test of that package.
`-summary <file>` appends the comparison as Markdown; `-out <file>` writes it as JSON.
`compare` does not fail the step: the step's result is the run's.

`compare` reads go test's own lines: `--- FAIL: <test>`, and `FAIL <import path>` or `ok <import path>`.
Run Nx with `--outputStyle=static` for this run.
With `stream`, Nx puts the project's name before every line, and `compare` finds no failure.
With `summary`, Nx prints no task output at all.

### Example script

This script runs the Go tests of the affected projects, the end-to-end module included.
It needs `jq`, and runs from the workspace root.
Each module's map is `.testimpact/maps/<module, with a dash for each slash>.json.gz`.

```bash
#!/usr/bin/env bash
# Usage: go-tests.sh <base branch> [on|shadow]
set -euo pipefail

base="$(git merge-base "$1" HEAD)" # one base for Nx and for testimpact
mode="${2:-shadow}"                # "on" runs only the picked tests
trunk="origin/main"                # a map must be recorded on this branch
maps=".testimpact/maps"
out=".testimpact/out"
mkdir -p "$out"
export PATH="$PWD/node_modules/.bin:$PATH"

status=0
for target in test e2e; do
  projects="$(nx show projects --affected -t "$target" --base="$base" --head=HEAD --json | jq -r '.[]')"
  for project in $projects; do
    info="$(nx show project "$project" --json)"
    executor="$(jq -r --arg t "$target" '.targets[$t].executor' <<<"$info")"
    if [ "$executor" != "@nx-go/nx-go:test" ]; then
      # Not the plugin's go test: run the target as it is.
      nx run "$project:$target" || status=1
      continue
    fi
    module="$(jq -r .root <<<"$info")"
    slug="${module//\//-}"
    plan="$out/$slug.plan.json"
    testimpact plan -module "$module" -map "$maps/$slug.json.gz" \
      -base "$base" -head HEAD -trunk "$trunk" -out "$plan"
    action="$(testimpact action -plan "$plan" -mode "$mode")"
    case "$action" in
      picked)
        tasks="$(nx run-many -p "$project" -t "$target" --graph=stdout |
          jq -r --arg own "$project:$target" '.tasks.tasks | keys[] | select(. != $own)')"
        for task in $tasks; do
          nx run "$task"
        done
        testimpact run -plan "$plan" || status=1
        ;;
      none) ;;
      every | affected)
        GOFLAGS="${GOFLAGS:+$GOFLAGS }-count=1" nx run "$project:$target" || status=1
        ;;
      shadow)
        GOFLAGS="${GOFLAGS:+$GOFLAGS }-count=1" nx run "$project:$target" --outputStyle=static 2>&1 |
          tee "$out/$slug.log" || status=1
        testimpact compare -plan "$plan" -log "$out/$slug.log" -out "$out/$slug.shadow.json"
        ;;
      *)
        echo "unknown action: $action" >&2
        exit 1
        ;;
    esac
  done
done
exit "$status"
```

Notes on the script:

- A missing map is not an error. The plan is `full` with the reason `no map: …`, `action` prints `affected`, and the target runs through Nx.
- `-head HEAD` makes `plan` read the commit, not the working tree.
  So files that one project's dependency tasks generate are never read as part of the change when the next project is planned.
- `GOFLAGS=-count=1` keeps Go's test cache from answering when Nx runs the target.
  It does not change Nx's own cache: Nx still replays a cached pass of the target when its hash did not change.
- A dependency task that fails stops the script, as it would stop the test target.

## Only some packages: `run -packages`

`testimpact run -plan <plan> -packages <dir,...>` runs the picked tests of the listed packages only.
Each one is a package directory under the workspace root, as the plan's picks name it: `libs/payments/fees`, or `libs/payments` for the module's own package.
Separate them with commas.

- Only the `go test` calls of a group that holds a listed package run, and each with only its listed packages.
  The `-run` pattern stays the group's: a package shares a group only when no picked name is an unpicked test of it, so the pattern runs exactly the picks of the packages that remain.
- A listed package that the plan picks no test in is refused with exit code 64, with the plan's packages in the message.
  So a typo never makes a run of nothing that passes.
  Intersect a list of your own with the plan's packages first: `jq -r '.picks[].Package' <plan> | sort -u`.
  An empty `-packages` is refused too: skip the run when the list is empty.
- It works with `-count` and `-n`: `-n` prints exactly the calls it would make.
- Without `-packages`, `run` makes every call of the plan.

`run` does not read or change `GOFLAGS`: `go test` takes it from the environment, as it would without testimpact.

## Burn-in of the picked tests

A burn-in runs the tests a change reaches several times, in a shuffled order and under the race detector, to find a flaky test before it lands.
Run it on the picked tests only, and only on the packages the change touched:

```bash
#!/usr/bin/env bash
# Usage: burn-in.sh <base commit> <plan>   (the plan of one module, made with -base)
set -euo pipefail

base="$1"
plan="$2"
[ "$(testimpact action -plan "$plan" -mode on)" = picked ] || exit 0

# The package directories of the changed Go files ...
touched="$(git diff --name-only "$base" HEAD -- '*.go' | xargs -r -n1 dirname | sort -u)"
# ... that the plan picks tests in.
picked="$(jq -r '.picks[].Package' "$plan" | sort -u)"
packages="$(comm -12 <(printf '%s\n' "$touched") <(printf '%s\n' "$picked") | paste -sd, -)"
if [ -z "$packages" ]; then
  echo "the change touches no package the plan picks tests in"
  exit 0
fi

GOFLAGS="${GOFLAGS:+$GOFLAGS }-shuffle=on -race" \
  testimpact run -plan "$plan" -count 5 -packages "$packages"
```

- `-count 5` runs each picked test five times; Go's test cache never answers any of them.
- `-shuffle=on` and `-race` reach `go test` through `GOFLAGS`.
  `go test` prints the shuffle's seed, so a failing order can be run again with `-shuffle=<seed>`.
- On Linux `-race` needs cgo. It makes the tests slower and larger: size the job's timeout for five runs under it.
- Keep `-race` out of `GOFLAGS` in the job that records the maps: `testimpact record` refuses it ([Limitations](../README.md#limitations)).

## Why the picked tests run outside nx-go's test target

The plugin's test target is cached: `cache: true`.
Its hash covers its inputs: Go files and module files by default, or the inputs `nx.json` gives it.
When the hash did not change, Nx replays the last pass and runs nothing.

That hides exactly the changes testimpact is there for.
testimpact judges a test by what it did when it was recorded, such as the files of the repository it opened, in any directory.
So it can pick a test because of a change outside the target's inputs:
a migration, a fixture, or a data file that another module owns.
(For a file outside the module that no rule lists, `otherFiles` decides whether it picks such tests or runs every test.)
Nx would answer a picked test from its cache.

An example, with the `nx.json` above:

1. A branch changes `services/api/api.go` and `db/migrations/0001.sql`.
   Nx lists `api`, and `nx run api:test --run=…` runs and passes.
2. A second commit on the branch changes only `db/migrations/0001.sql`. No project's inputs hold it.
3. Nx still lists `api`, since `api.go` still differs from the base.
   The same `nx run api:test --run=…` is answered from the cache: "Nx read the output from the cache instead of running the command".

`testimpact run` calls `go test` itself, so Nx's cache is not on the path.
It always passes `-count`: 1 unless you ask for more, and it refuses 0.
Any `-count` turns Go's test cache off.
Go's test cache would be wrong here too: it notices only the files a test opens inside its own module, and environment variables.
So neither cache answers for a picked test.

The full runs (`every`, `affected`, `shadow`) still go through Nx, and its cache, as they would without testimpact.

## The alternative not chosen: the plugin's `run` option

The plugin's test executor has a `run` option.
It becomes go test's `-run` flag:

```bash
nx run api:test --run='^\(TestCharge\|TestRefund\)$' --count=1
```

This keeps every test call inside Nx. It has three costs.

**One pattern for the whole module.**
The executor always tests `./...`, so one pattern applies to every package of the module.
A plan has a pattern for each group of packages.
It puts two packages in one `go test` call only when no picked name is an unpicked test of the other.
Say the plan picks `TestCharge` in `libs/payments`, and `libs/payments/fees` has a `TestCharge` too.
`testimpact run` runs one of them; the `run` option runs both.
That is safe: it runs more tests, never fewer.
But it is less precise, and every package of the module with test files still builds and runs its own test binary.

**The pattern goes through a shell.**
The executor joins its arguments into one command line and runs it with `/bin/sh`.
In a pattern like `^(TestCharge|TestRefund)$`, the shell reads `(`, `|` and `$`, and the call fails with a syntax error.
Quotes around the pattern do not help: Nx removes them before the executor sees the value.
Escaping each of those characters with a backslash works, as in the example above.

**The cache must be handled.**
Nx puts the command line's options into the task's hash.
So a new pattern is a new hash, and that run is not answered from the cache.
But the same pattern after a change outside the inputs is the same hash, and Nx replays the earlier pass.
`--count=1` does not change this; it reaches only Go's cache.
Adding the plan to the hash is not enough either.
Two edits of the same migration can give the same plan, with the same picks and the same reasons.
So the target's cache must be off (`"cache": false`) for these calls, or its inputs must hold every file the picked tests read.

Someone might still prefer this:

- to keep every `go test` call inside Nx, with Nx's output for each task;
- to keep the target's own options, such as `race`, `tags`, `timeout` and `cover`, which `testimpact run` does not read;
- when no test name repeats across the packages of a module, so one pattern loses nothing;
- when the target's cache can be off, or its inputs already hold everything the tests read.

## The end-to-end module

The `e2e` module is a Go module of `go.work` like the others.
Its tests are Go tests, and testimpact records and plans them the same way.
Only its target's name differs: `e2e` instead of `test`.

- List it: `nx show projects --affected -t e2e --base=<base> --head=HEAD --json`.
  With `^goModule` in its inputs, a change to `api` or to `payments` lists it, since it imports `api`.
- Plan it: `testimpact plan -module e2e …`, then `testimpact action`.
- Run its dependency tasks: `nx run-many -p e2e -t e2e --graph=stdout`, every task ID but `e2e:e2e`.
- Run the picks: `testimpact run -plan <plan>`.
- Full runs go through `nx run e2e:e2e`.

The example script does all of this in its loop over the targets `test` and `e2e`.

End-to-end tests often depend on state that no input describes, such as servers and databases.
You may turn the Nx cache off for this target in `e2e/project.json`:

```json
{
  "name": "e2e",
  "targets": {
    "e2e": { "cache": false }
  }
}
```

That changes only the full runs. Picked tests never go through Nx's cache.
With `nx.projectFile` set, this change to `e2e/project.json` runs every end-to-end test, since it is the module's own project file.

## Pitfalls

- **A test target that is not the plugin's.**
  A project may define `test` as a custom command, or as a non-Go test runner.
  `nx affected -t test` lists it all the same.
  Check the executor with `nx show project <name> --json`, as the script does.
  Run any other target as it is, without a plan.
- **Target options are not applied.**
  `testimpact run` does not read the test target's options: `race`, `tags`, `timeout`, `cover`, `verbose`.
  Pass the ones you need through `GOFLAGS`, for example `GOFLAGS='-race -timeout=15m'`.
  Not to `testimpact record`: it refuses `-race` and coverage flags in `GOFLAGS`, since it sets the coverage of the test binaries itself.
  For build tags, set `build.constraints: gate` and `build.tags` in `.testimpact.yaml`.
  Then the plan counts the test files a build with those tags compiles, and `testimpact run` passes them to `go test` as `-tags`.
  With the default `build.constraints: all`, the plan counts every test file, whatever its build constraint.
- **Projects without Go tests.**
  The plan counts 0 tests and prints nothing.
  With a map the plan is usually `empty`, and `action` prints `none`.
  Without one it prints `affected`, and the target runs through Nx as before.
- **Keep `-count=1`.**
  `testimpact run` refuses `-count 0`.
  Keep `-count=1` in `GOFLAGS` for the full runs through Nx too.
- **The same base for Nx and testimpact.**
  Nx replaces `--base` with the merge base of the base and the head.
  testimpact takes `-base` as given.
  Compute the merge base once and pass it to both, as the script does.
  Pass the same head to both: `--head=HEAD` and `-head HEAD`.
  Otherwise Nx and testimpact judge different changes.
- **History in the clone.**
  The base, the map's commit and the trunk ref must all be in the clone.
  In a shallow clone they may be missing, and the plan is then `full`.
- **Inputs bound what runs.**
  A test that reads a file outside every test target's inputs runs only if Nx lists its project for another reason.
  See "Nx decides the projects".
- **The shadow log.**
  Use `--outputStyle=static`.
  With `stream` or `summary`, `compare` finds no failure and reports no `MISS`, whatever failed.
