# testimpact

testimpact selects the Go tests that a change can affect.
It records what each test executed and which files of the repository it opened, and keeps that record as a map per Go module.
For a change, it plans the tests the changed code and files reach, gives the reason for each pick, and runs a test whenever it cannot tell.

It works on a `go.work` workspace. Recording needs Linux.

## Why

In a large Go workspace, most changes reach a small part of the tests, yet CI runs all of them.
The usual ways to run fewer fall short:

- **Go's test cache** keys a result by the test binary, its arguments, the environment variables it read, and the files it opened inside its own module.
  A change outside the module, such as a migration, a fixture or a data file another module owns, is answered from the cache with the result of a tree without it.
- **Package or project selection** (`go test` of the changed packages and their importers, or a task runner's affected projects) runs every test of every package it lists, and still misses tests that read a changed file at run time.

testimpact judges each test by what that test did when it was recorded: the functions it executed, the files it opened and, with a test kit, what it used of its databases.
Every picked test comes with the reason it was picked, so a CI log shows why each test runs.
Where the selection cannot tell, the test runs.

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
# 1. Record: run each test of the module in a process of its own (Linux).
testimpact record -module services/hello -out hello.shard.json.gz

# 2. Map: fold the recorded shards into the module's map.
testimpact merge -out hello.json.gz hello.shard.json.gz

# ... change some code, or a file a test reads ...

# 3. Plan: which tests does the change reach?
testimpact plan -module services/hello -map hello.json.gz -out plan.json

# 4. Run: ask what to do with the plan, then run the picked tests.
testimpact action -plan plan.json -mode on   # picked, none, every, affected or shadow
testimpact run -plan plan.json               # for a picked plan
```

After a change to `Hello` in `libs/greet`, the plan prints:

```
testimpact: services/hello: 1 of 2 tests run (0 s of 0 s as recorded, each test in a process of its own)
  services/hello
    TestGreeting: executed libs/greet/greet.go Hello, which changed
```

and `testimpact run` calls `go test -count=1 -run '^(TestGreeting)$' ./` in `services/hello`.
A change to `testdata/name.txt` picks `TestGreeting` too, since the test opened it.
A change to a function no test of `services/hello` executed picks nothing.

A plan has one of three modes: `picked`, `empty` (no test runs) or `full` (every test runs, with each reason).
`run` takes only a picked plan. `action` prints what to do:

| `action` prints | when | what to do |
|---|---|---|
| `picked` | mode `on`, plan `picked` | `testimpact run -plan plan.json` |
| `none` | mode `on`, plan `empty` | nothing |
| `every` | mode `on`, plan `full`, made from a map | run every test of the module |
| `affected` | no map the plan could trust, in any mode | run every test of the module |
| `shadow` | any mode but `on`, with a map | run every test, then `testimpact compare` |

`-mode` defaults to `shadow`: start there.
Every test still runs, and `testimpact compare -plan plan.json -log <go test output>` prints a `MISS` line for each failed test the plan had not picked.
Switch to `-mode on` once the shadow runs show no misses.

## How it works

1. **record** builds each package's test binary with coverage of every package of the workspace, and runs each top-level test in a process of its own.
   The test's coverage profile says which functions it executed. inotify on the repository's directories says which files it opened.
   A test kit can also report what each test used of its databases (the `kit` section of the config), of one kind or of several, each with its own schema tree.
   Tests run side by side, as many as the container's processors and memory allow (`-jobs`); `-shard k/n` records one part of a module.
2. **merge** folds the shards into the module's map: one gzipped JSON file that names the commit it was recorded at.
   With `-previous` and `-plan`, it carries the tests that were not recorded again from the map before.
3. **plan** compares the map's commit with the tree under test (or, with `-base`, only the change from that base) and applies its rules to each changed file:
   changed functions and the tests that executed them (with `-base`, by the blocks of the function each test executed, where the map holds them); package-level state and `init` functions (a changed initialiser that is pure, such as a `regexp.MustCompile` of a constant or a lookup of a service or method by its constant name in a generated protobuf descriptor, by the tests that read its variable and one test of each binary that links the package); files the tests opened or packages embed (an unexported `//go:embed` variable by the functions that read it, a variable of a test file by the tests of its package alone, and a JSON file the config lists as keyed by the code that names its changed keys); module versions in `go.mod` and `go.sum`; the `.proto` files code is generated from, by the tests that executed their generated code (a `.proto` file under a `testdata` directory is a fixture, judged by the tests that opened it); the paths the config lists, of which a rule of every test may leave files out (`except`), and none takes a Go file of a package whose change is in its comments alone; and, with a kit, migrations and fixtures by what each test used.
   A method that came, went or changed its signature reaches the code that selects it and the users of its type; an unexported one reaches the users of its type only when an interface type of its package has a method of its name, or when the package does not parse.
   It writes a plan as JSON and prints it, with the reason for every pick and the changed files that reach no test.
4. **run** calls `go test -count=1 -run <pattern>` for the picked tests in the module's directory, so Go's test cache never answers for them.
5. After changes land, a recording of every test (`plan -every`) can be held against what the plans picked: `backstop`, with the plans that `selections` reads from GitHub, prints each failure a plan would have missed.
   Before it counts one as a MISS, it runs the test again at the recording's commit: one that passes under `go test -run` twice and fails again under the recorder failed only when recorded, and is a warning, not a MISS.
6. **Impact levels** (optional, the `trust` section) narrow the selector's broad rules one step at a time: `levels` moves a shared level after each recording of every test, `prlevels` a pull request's own level from its own gate runs, and `plan -levels … -own …` judges the change at the wider of the two.
   In `trust.mode: shadow` the plan still runs the widest picks and records what the levels would have left out; in `on` it runs the picks at the levels.
   See [docs/levels.md](docs/levels.md).

A CI job that runs the same tests more than once, such as once plain and once with a build tag and a variable that sends them through a connection proxy, declares each further pass as a variant (`variants` in the config).
Each pass is recorded into shards of its own (`record -variant`), and `merge` gives each test one record of what it did in every pass, so a change to code only the tagged pass runs still picks the tests that ran it.
`plan -variant` and `run -variant` plan and run one pass's picks.
See [docs/config.md](docs/config.md#variants).

Where it cannot tell, it runs the test: a test the map does not hold (new, or never recorded), one that failed or skipped itself when recorded, one that opened more files than the recording could follow.
And it runs every test when it has no map it can trust (none, one of another module, one whose commit the clone does not hold or, with `-trunk`, that the trunk does not hold), or when a changed file outside the module is one no rule covers.

## Commands

`testimpact <command> -h` lists every flag of a command. The commands that read the config take `-config <file>`.

| command | what it does |
|---|---|
| `record -module <dir> -out <file>` | records the tests of a module, or of one shard (`-shard k/n`), or the tests a plan picks (`-plan`); `-variant <name>` records the pass of one of the config's variants, with its build tags, in an environment that sets its variables; Linux only |
| `merge -out <map> <shard>...` | folds shards into a map; a test recorded in more than one pass (the plain one and the config's variants) gets one record of what it did in all of them; `-forget-sometimes <file>` drops the marks of the functions the file lists, one `<file>#<function>` a line, as executed only sometimes |
| `fetch -repo <owner/name> -module <dir> -out <map>` | downloads the newest map that a push run of the recording workflow on the trunk published as an artifact; reads the token from `GH_TOKEN`; a request GitHub answers with 500 or above, only in part or not at all is sent again after 1 s and then 2 s (3 tries); `-levels-out <file>` also writes the shared level file the same artifact holds, where it is of the map's module and commit |
| `plan -module <dir> -map <map> -out <plan>` | plans the tests a change reaches; `-base`, `-head` and `-trunk` say which change, and which maps to trust; with `-base` and `trust.mode: shadow` or `on`, `-levels <file>` names the shared level file, and `-own <file>` the pull request's own level; each rule is judged at the wider of the two; a level file this version cannot use is set aside, as `fetch -levels-out` sets it aside, and the plan says why; in `shadow` the plan records what the impact levels would have saved and left out, in `on` it picks at the levels ([docs/levels.md](docs/levels.md)); `-variant <name>` plans the pass of one of the config's variants, and is full where the map holds no recording of it |
| `action -plan <plan> -mode on\|shadow` | prints what to do with a plan |
| `run -plan <plan>` | runs the picked tests; `-n` prints the `go test` calls only; `-count <n>` runs each picked test that many times; `-packages <dir,...>` runs only the picks of those package directories under the root, separated by commas, and refuses one the plan picks no test in; `-variant <name>` runs a plan of that variant, with its build tags; `GOFLAGS` reaches `go test` as it is |
| `compare -plan <plan> -log <file>` | holds a plan against the output of a run of every test, and names each failed test the impact levels would have left out (`LEVELS`); `-summary` appends Markdown, `-out` writes JSON |
| `verdict -plan <plan> -log <file> -map <map> -out <file>` | sorts each failed test of a gate job: a flake when a run of it again passes (`-rerun`, default `trust.checks.rerun`), inherited when the map the plan read holds it as failed or skipped, otherwise the pull request's own; a package that failed without naming a test, or an empty log, is `nontest`; writes `<module>.verdict.json` beside the plan, and exits 0 whatever it finds |
| `modules` | prints the modules of `go.work`, each of which has a map of its own |
| `matrix -dir <plans> -out <file>` | turns the recording plans of the modules (`plan -shards`) into the jobs of a recording workflow |
| `backstop -plan <plan> -recorded <file>` | holds a recording of every test against what was selected before the merge; a failed test that would be a MISS runs again in the root, which is at the recording's commit (`go test -run` twice, then the recorder once; at most `-confirm` tests within `-confirm-budget`), and one that passes under `go test` and fails again under the recorder failed only when recorded: a warning, not a MISS; `-attribution <file>` prints each failed test's class beside its verdict, which it does not change |
| `selections -repo <owner/name> -dir <plans> -out <file>` | reads from GitHub what the CI check's plans selected for the changes since the last recording; with `-pull-request-runs`, a landing without a merge-queue run (an admin merge) also gets its pull request's newest `pull_request` run |
| `attribute -module <dir> -plan <plan> -recorded <file> -selections <file> -map-before <map> -out <file>` | gives each failed test of a recording of every test one class (`flake`, `recorder-only`, `inherited`, `landed-red`, `unknown`, `narrowing-miss`, `rule-gap`) and the landing that broke it, re-running it under the recorder (`-reruns`) and at the landings' commits in worktrees, bisected, within `-budget`; exits 0 whatever it finds |
| `levels -module <dir> -before <file> -selections <file> -plan <plan> -recorded <file> -map-before <map> -map <map> -out <file>` | after a recording of every test (`plan -every`), works out the module's next shared level file, which the recording workflow uploads beside the map as `<module, with - for each />.levels.json`; with `-attribution <file>` only a narrowing miss widens, and only its rule; in `trust.mode: off` it writes nothing |
| `prlevels -repo <owner/name> -pr <n> -head-ref <branch> -shared <file> -out <file>` | works out a pull request's own level from its earlier gate runs alone (its pull request runs and its merge-queue runs, each attempt on its own): its own red widens it by `trust.pr.onRed`, a green run brings it back by `trust.pr.onGreen`, and it is never narrower than the shared level; where an artifact has expired, no run can be read or the `-requests` limit (default 60) is reached, it is the shared level, and the file says why; reads the token from `GH_TOKEN` |
| `prune -matrix <file> -plans <dir> -out <file>` | leaves out of an Nx job matrix the jobs whose plan runs no test |
| `import -module <dir> -serves <dir> -profiles <file> -out <map>` | makes a map from coverage profiles taken outside `go test`, such as browser tests against a Go server |
| `uses -a <map> -b <map>` | compares what the tests of two recordings used of their databases |
| `version` | prints the commit the binary was built from and the Go release that built it, such as `testimpact 1a2b3c4d5e6f go1.27.5`; each is `unknown` when the build recorded none |

Exit codes: 0 on success, 1 on a failure (failed tests included), 64 on a wrong command line or a refused config.

## Configuration

A repository describes itself in `.testimpact.yaml` at its root: the files whose change must run every test, the files that need no test, shared state, generated code, its test kit, its CI names.
Without the file, the neutral defaults hold: where nothing says what a changed file reaches, every test runs.

See [docs/config.md](docs/config.md) for every key, its default and what is refused, [docs/kit.md](docs/kit.md) for the protocol a test kit speaks to report what each test used of its databases, and [docs/levels.md](docs/levels.md) for impact levels and their CI wiring.

## Nx

For a workspace that Nx runs through the `@nx-go/nx-go` plugin, Nx decides which projects a change affects and testimpact decides which tests of those projects run.
See [docs/nx.md](docs/nx.md).

## CI on GitHub-hosted runners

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
- With `-base`, the plan judges only the files the pull request changed, each from the map's commit.
  In a Go file that a landing changed too since the map's commit, it judges only the functions and declarations the pull request changed, read against the base: what only the landing changed there marks the records older than their code, as a file only landings changed does.
- `record` fails when a test fails. The map of the last push that recorded cleanly then stays the newest, and the plans judge every change since it.
- Commit `.testimpact.yaml` first: a change to it makes every plan full, and so does a change to a workflow file no rule lists.
- A burn-in of the picked tests (`run -count 5` with `GOFLAGS='-shuffle=on -race'`, only for the packages the change touched, through `run -packages`) is sketched in [docs/nx.md](docs/nx.md#burn-in-of-the-picked-tests). Keep `-race` out of the recording job's `GOFLAGS`.

## Limitations

- `record` runs on Linux only: it uses inotify, cgroup v2, pidfd and `/proc`. The other commands also build for macOS, Windows and FreeBSD.
  It watches every directory that holds a tracked file; a large repository may need a higher `fs.inotify.max_user_watches`.
- The workspace is a `go.work` workspace whose modules are directories under the root, each with the import path of one prefix plus its directory, or the path the config's `module.paths` gives it.
  A module at the root (`use .`) is not supported, and neither is a repository without `go.work`.
- It records Go tests, each top-level test in a process of its own, so a recording takes longer than `go test`.
  Tests of other kinds come in through `import`, as coverage profiles of the Go program they ran against.
- It records the functions the test process executed, and those its child processes of the same test binary executed and wrote out as they ended (a helper process that ends with `os.Exit`, say).
  Each test's processes are given a `GOCOVERDIR` of the test's own, new for each test, and `TESTIMPACT_GOCOVERDIR` that names the same directory; one set in the recorder's environment is overridden.
  A child started with an environment of its own finds the test's through `/proc`, in the environment of the nearest process above it that has `TESTIMPACT_GOCOVERDIR`, by a test file `record` adds to each test binary through `-overlay` (not where `GOFLAGS` holds an `-overlay` of its own).
  The file and the overlay are the same in every recording, written in `testimpact/gocoverdir-init` of the user's cache directory (`$XDG_CACHE_HOME`, else `~/.cache`), so Go's build cache holds the test binaries of the packages that did not change.
  Functions that other child processes execute (programs built apart, a child that runs its own tests to their end, one killed or still running when the test ends) are not recorded; files they open are.
- A pass of the tests with other build tags or environment variables is recorded only where the config declares it as a variant. A test's record holds what it did in every recorded pass, so a pass's plan may run a test for code only another pass runs.
- A test is judged by what it did when it was recorded. A path it takes only in some runs counts once a recording has seen it.
  A function a test executed in one recording and not in another is marked as executed only sometimes, and a change to it reaches every test that executed its package.
  A function a test executes for the first time is not marked where the landing added it, or where the map before was recorded at another coverage version (a recorder that records more of each test, such as its child processes).
  Only two recordings that passed are compared: a recording that failed, skipped itself, was stopped or ran out of time ended early, and marks nothing, in either direction, against the record before it or the one after it. The test's record still holds what both recordings executed, and the test runs while its record says it did not pass.
  Marks a recorder without this rule left in a map are dropped once by the next `merge -forget-sometimes <file>`: the file lists them, one `<file>#<function>` a line, and `gzip -dc map.json.gz | jq -r '.funcs[.sometimes[]]'` prints every mark a map holds.
- State that one test process builds and others use, such as a template database, must be declared in the config (`shared`). No default can know it.
  With the functions that build it (`builders`), a change to the bodies of functions alone reaches every test that stands on the state only where the builders reach a changed function by name; anything else under the share's paths reaches them all ([docs/config.md](docs/config.md#shared)).
- Generated code must be in place before `record`.
- `record` builds each test binary with coverage of its own (`-cover -covermode=set`), which go refuses beside `-race`.
  So `record` refuses `GOFLAGS` that hold `-race` or a coverage flag (`-cover`, `-covermode`, `-coverpkg`, `-coverprofile`), with exit code 64 and the flag's name, rather than leave it out on its own.
  Leave such flags out of `GOFLAGS` for `record`, and pass them to the runs of the tests (`run`, `go test`) only.
- `fetch` and `selections` speak to GitHub's REST API and read GitHub Actions artifacts only.
- The database rules are shaped for PostgreSQL, and they need a test kit that writes use lines ([docs/kit.md](docs/kit.md)).
- The base, the map's commit and the trunk must be in the clone. In a shallow clone they may be missing, and the plan is then full.

## Development

On Linux: `gofmt -l .`, `go vet ./...` and `go test ./...`.
CI runs these on GitHub-hosted runners, and builds the module for macOS, Windows and FreeBSD.

## License

Apache License 2.0. See [LICENSE](LICENSE) and [NOTICE](NOTICE).
