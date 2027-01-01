# Impact levels

Some rules of the selector are broad on purpose:

- a function that a test executes only sometimes picks every test that executed a function of its package;
- a change to what runs at start picks every test whose binary links the package;
- an older record is picked again for a migration by all that the test's code can come to;
- a change to code that nearly every test executes, such as the start of a program, picks nearly every test.

Impact levels let a repository narrow such a rule one step at a time.
The recordings of every test after each landing (full runs) keep proving that the narrower level is safe.
When a full run shows that a narrower level left out a test that then failed (a narrowing miss), that rule widens again.

Levels never decide whether a failed test fails the gate: an inherited or flaky failure still fails it.
They only decide which tests a plan picks.

The keys are under `trust` in [config.md](config.md#trust).

## Two tiers

- **The shared level**, per module and rule. Only full runs move it.
  The map workflow works it out with `testimpact levels` after a recording of every test, and publishes it beside the map as `<module, with - for each />.levels.json`.
  It applies to every pull request at once.
- **A pull request's own level**, per module and rule. Only that pull request's own gate runs move it: its `pull_request` runs and its merge-queue runs.
  `testimpact prlevels` works it out before the gate plans. A real failure of the pull request widens it (the first one, or a later one by [`trust.pr.reds`](#what-moves-the-own-level)), and never touches any other pull request.
- A plan is judged at the **wider** of the two, rule by rule: the effective level.
  The own level is never narrower than the shared one, and no level is ever narrower than the rule's floor.

## Modes

`trust.mode` is `off`, `shadow` or `on`. The levels act only on a plan made with `-base`: the gate's question.

| mode | the plan written | its `levels` block |
|---|---|---|
| `off` (the default, and without a `trust` section) | byte for byte as without levels | none |
| `shadow` | the plan at the widest levels: exactly what runs without levels | the effective levels, what they would pick, the tests they would leave out (`dropped`), and each rule's next level (`next`) |
| `on` | the plan at the effective levels: its `mode`, `picks`, `pickedMillis` and `runs` | as in `shadow`, plus `widest`: the pick count and time of the plan at the widest levels |

In `on`, `levels.dropped` still names each test the effective levels left out of the widest plan, by the rule that owns it.
That is how a later full run can tell a narrowing miss from any other failure.

Rules that hold in `on`:

- **A full plan stays full.** Levels never turn a reason to run every test into picks.
- **When in doubt, the plan is wide.** Every rule is then at its widest, and `levels.problem` says why:
  no `-levels` file, or one that is not there, of another map commit, module or format, or without the scope's key;
  a `-levels` file this version cannot use (not JSON, or naming a rule or a level it does not know, as a newer version's may), which `plan` sets aside as `fetch -levels-out` does, and does not fail;
  an own file (`-own`) that is not there, that this version cannot use, of another format or module, or without the scope's key;
  an own file that fell back to the shared level, for any reason: an expired artifact, the request limit, or no run of the pull request read (a fork's runs look like that, since GitHub ties them to no pull request).
- **A gate in `on` passes `-own`.** Without it the plan is judged at the shared level alone, and the pull request's own red widens nothing.
- **At the widest levels, the plan is the shadow plan.** Only `levels.mode` and `levels.widest` differ.
- **An effective plan with no picks is `empty`**, so `action -mode on` prints `none` and `prune` may leave the job out.

`trust.mode` is separate from `action -mode`.
`action -mode` still decides whether a plan may keep a test from running at all: with `action -mode shadow`, every test runs whatever the plan picks, and `compare` prints a `MISS` line for each failed test the plan did not pick and a `LEVELS` line for each one the levels left out.

## Rules and ladders

| rule | code | ladder, widest first | suggested floor |
|---|---|---|---|
| `sometimes` | `pickKey` | `package` → `function` | `function` |
| `stale` | `stale` | `db+came` → `came` | `came` |
| `registration` | `pickRegistry` | `readers+probe` → `readers` → `on-call` | `on-call` where a registry says [`acts: on-call`](config.md#registries), else `readers` |
| `startup` | `initChange`, `goFile`, `usersOf` | `every-linker` → `probe` | locked at `every-linker` |
| `declUses` | `usersOf` | `transitive` → `direct` | locked at `transitive`; shadowed only |
| `common` | `sampleCommon` | `every` → `cover` | locked at `every`, until its `next` has been watched over some landings |

What each narrower level picks is in [config.md](config.md#trust).

`trust.ladders.<rule>` lists the levels a rule may take, widest first. The last entry is the rule's floor: no level narrows it further.

**To lock a rule**, give it a ladder of one level, its widest, or leave it out: it then stays at its widest whatever the level files say.
A locked rule is still shadowed: each plan's `levels.next` says what its next level would pick and leave out, marked `beyondFloor`, so the evidence for unlocking it builds up.
The rule `common` came later than the others and has to be named for that: where `trust.ladders` leaves it out it is not judged, and neither a plan nor a level file names it.

The suggested floors come from an offline replay of about 400 recent gate runs of a consuming repository:

- `sometimes=function` saved 16 % of the picks, `stale=came` 3 %, and both together 19 %.
- Every narrower plan was a subset of the widest one, and no dropped test failed later.
- `startup=probe` showed one real miss: an init function filled a registry that is not listed under `registries`, and only some tests read it. Keep it locked until every such registry is listed with its readers.
  The entries of that registry act on call, and the tests that failed go through all the names one may be called by. `registration=on-call` picks such tests by the function that lists the names, once it stands under `enumerators`. Where it is not listed, they are few, their new records run what the entry brought, and the level does not come: they are reach misses.
- The coverage check cannot see the risk of `declUses=direct`, and that level adds misses together with `sometimes=function`. Keep it locked.

```yaml
trust:
  mode: shadow
  scope: module
  ladders:
    sometimes: [package, function]
    stale: [db+came, came]
    registration: [readers+probe, readers, on-call]
    startup: [every-linker]       # locked
    declUses: [transitive]        # locked, still shadowed
    common: [every]               # locked, still shadowed; not judged when left out
```

### Common code

The start of a program is code that every end-to-end test executes, and so are the wiring of its services and a helper that each request passes.
A change to it picks every one of these tests, though most of them learn the same from it: the program still starts.
At `common=cover` a sample answers for the others.

**What is common.** A function, or a block where the map holds blocks, that at least [`trust.common.share`](config.md#trust) percent of the tests of the module's map executed (20 by default), and at least 100 of them.
The rule takes the reasons that name such code as executed: a changed function or block, a function that uses a changed declaration, a function of a package-level variable, a query, code generated from a proto file.
It takes them only for a file outside the planned module: a helper of the tests themselves is judged as before.
Every other reason stays, and a test that has one runs: a changed test file, a file that it opened, the database, a registry, an `init` function (`startup`), a new test, one that failed when it was recorded.
A reason that names a function which a test executes only sometimes is taken as any other. What `sometimes` adds to it stays: at `package`, every test that executed the package of that function runs. At `function` there is no such reason, and the sample decides. So `common` narrows little of such code until `sometimes` is at `function`, and in a program with loops in the background that is most of the common code.

**What stands behind a file.** The functions that some test executed, and fewer than that share: those of the file itself, of the packages that it imports, and of the packages that these import, by the tree under test and without its test files.
Of a package of generated code ([`generated.dirs`](config.md#generated)) that the tree holds no file of, the map says what it imports.

**The sample.** Of the tests that this rule alone would pick, the plan keeps as many as it takes for every function behind the files that one of them executed to be executed by one that it keeps.
It takes the test that adds the most such functions for its recorded time, then the next, and among equals the first by package and name.
A test that runs for another reason stands for none of them, since its own code or its record may have changed.
In the pass of a variant, neither does one that [`metBy`](config.md#metby-the-tests-that-never-meet-the-variant) leaves out: it does not run there.
A test may miss a function in the next run that it executes only sometimes. Where a reason names such a function, the sample holds at least ten tests that this reason picks, or all there are: after the cover, it takes the cheapest of them.

Two hundred tests start a shop by `boot.Start`, which calls `orders.New()` and `refunds.New(50)`, and the change makes that `refunds.New(100)`.
Three of the tests cancel an order, two make a refund, and one of these takes it back.
`Cancel`, `Refund` and `Undo` stand behind `boot.go`, and two tests run: the one that makes a refund and takes it back, and the cheapest of the three that cancel an order.

**In doubt** a file is judged as at `every`: where nothing stands behind it, or nothing that a test picked for it executed; and where its imports, or those of a package that it imports, cannot be read, as where the tree does not hold that package. For generated code that is so only where the map does not hold it either.

**What the plan says.** The reason of a test of the sample names the common code, how many tests executed it, and one function that the test stands for with the number of the others, or the function executed only sometimes that it was added for. A note for each file says how many tests executed what changed in it, how many functions stand behind it and how many tests the sample keeps, or why the file is in doubt.

**What it misses.** A mistake in common code that shows in some of the tests of a function, and not in the one that stands for them.
The recording of every test after the landing finds the failure, `attribute` calls it a `narrowing-miss`, and `common` goes back to `every`.
That is why the suggested floor is `every`: name the rule as `common: [every]`, read what `levels.next.common` would leave out over some landings, and allow `cover` then.

## Evidence: what moves the shared level

`testimpact levels` reads the level file before, the gate plans of the landings since the last recording of every test (`selections`), the recording's failed tests, and the maps before and after it.
Only a recording made with `plan -every` whose shards hold every test of the new map counts. Anything else carries the file on to the new map's commit unchanged.
A run made with `plan -rest` counts too, where every test was recorded or ran with `go test` ([after-merge.md](after-merge.md)). In such a run a landing is an exposure of a rule only when each test that the rule's next level leaves out was recorded: a reach miss is read off a new record.
Times are the new map's `recordedAt`, never the clock.

- **Exposure** of a rule: a landing whose gate plan, judged at the rule's current shared level, the rule's next narrower level would have reduced. The plan must be of the map before.
  A gate plan of an older map (the merge-queue run started before the map before was published) is planned again: `levels` plans the landing's change (its first parent to it) from the map before, at the levels the gate's plan was judged at, and that plan is the exposure. A failed test of the recording that the plan made again leaves out is never clean: at a rule's next level it is a reach miss, at the plan's own levels the landing is no exposure (and, without `-attribution`, the test widens the rule). A landing counts once, whichever plan judged it. Where the map before is of a commit after the landing, or the clone cannot answer for the landing's trees, the landing is no exposure, and `levels` says why.
- **Reach miss**: a test that the next level dropped, where all of these hold:
  - its record in the new map executes a function the landing changed or added;
  - its record in the map before did not;
  - fewer than `trust.shared.narrow.fewRunners` tests of the new map execute that function;
  - for the rule `common`, no test that the plan at that level picks executes that function in its record in the new map. Common code often brings a function to tests that did not execute it before, and the sample is there to stand for them.
- **Narrow** a rule by `narrow.step` levels when its last `narrow.window` exposures hold at most `narrow.maxReachMisses` reach misses and no narrowing miss. There are three limits:
  - at most one step per `narrow.every`;
  - no step within `cooldown` after a widen;
  - never below the floor.
- **Widen** on a narrowing miss, by `onMiss` (`reset` to the widest, or `step` by `steps`), and only the rule and module that dropped the test.
  A rule gap moves the rules the landing's plan was judged narrower at by `ruleGap` (`none`, `step` or `reset`).
- Any step of a level starts its window empty.

### The eight classes

`testimpact attribute` gives each failed test of a recording of every test one class, checked in this order.
`levels -attribution <file>` then moves the shared level by it.

| class | when | what it does to the shared level |
|---|---|---|
| `flake` | a run of it again under the recorder passes | nothing |
| `recorder-only` | those fail, and `go test -run` passes | nothing |
| `inherited` | the map before holds it as failed or skipped | nothing |
| `landed-red` | the landing's gate ran it, and it failed there | nothing |
| `met-by` | it failed in the pass of a [variant](config.md#variants) alone, and the landing's gate plan of that pass left it out by [`metBy`](config.md#metby-the-tests-that-never-meet-the-variant) | nothing |
| `narrowing-miss` | the landing's gate plan left it out by its levels (`levels.dropped`) | widens the rules that left it out, by `onMiss` |
| `rule-gap` | even the widest levels left it out | moves the rules the plan was judged narrower at, by `ruleGap` |
| `unknown` | no landing can be found, the runs pass `-budget`, the gate run cannot be read, or the gate ran it and it passed | nothing; and a landing it may be of is no exposure |

The landing that broke a test is searched for among the landings since the module's last recording of every test: run at each landing's commit in a worktree, bisected when there are more than three.
A test that failed in a plain run (`plan -rest`) runs again with `go test`, not under the recorder: alone, and where it passes, beside the tests it had run beside. It is a `flake` when it passes in both, and never `recorder-only`.
In `shadow` the gate ran every test its levels would leave out, so a narrowing miss comes only from gates in `on`.

### What moves the own level

`testimpact prlevels` replays the pull request's own gate runs, oldest first, from the shared level:

- an attempt whose verdict holds an `own` failure of a picked test is one red, however many tests failed in it. It applies `trust.pr.onRed` once `trust.pr.reds` reds stand since the last green run: 1 by default, the first red;
- an attempt that ended in `success` and planned the module applies `trust.pr.onGreen` and sets the count of reds to 0, unless its verdict holds an `unjudged` picked test, or its plan was narrowed with [`-related`](config.md#related);
- nothing else moves it or the count, and after each step it is put back to the shared level wherever it is narrower.

The reds are counted for each module. Each event of the own file says how many stood after it (`reds`), and so why the level moved or did not.

Most first reds are mended by the next push and say little about the selection, and after one red every later run of the pull request is planned at the widest levels, unless `onGreen` brings the level back.
With `trust.pr.reds: 3` two reds move nothing, and the third widens the level.
What that can miss is a test that only the widest levels pick, in the runs between the first red and the one that reaches the number.
The recording of every test after the landing finds its failure, `attribute` calls it a `narrowing-miss`, and the shared level widens for everybody, as for a pull request that was never red.
Where nothing records every test after a landing, leave the key at 1.

`testimpact verdict` runs a gate job's failed tests again and sorts them into `flake`, `inherited`, `own`, `nontest` and `unjudged` (see [`trust.checks`](config.md#trust)).
On a busy machine these runs may take longer than the job has, and a time limit says nothing of the change: a test keeps the answer it had by then, and one without is `unjudged`, which neither widens the level nor counts as green.

## From shadow to on

Start in `shadow`. Move a module to `on` when all of these hold:

1. The map workflow runs `attribute` and `levels -attribution` after each recording of every test, and publishes the level file with the map.
2. `levels` has narrowed at least one rule; until then `on` runs exactly the shadow plan.
3. The gate runs `prlevels`, `plan -levels … -own …` and, when tests fail, `verdict`, and keeps the plan and the verdict in its selection artifact.
4. Over at least one full `narrow.window` of exposures, `compare` in the gate printed no `LEVELS` line, and `backstop` no `MISS` that `attribute` called a `narrowing-miss` or `rule-gap`.
5. The time the levels would save (`levels.picked` and `pickedMillis` against the plan's own) is worth having.

Then set `trust.mode: on`. The gate's `action -mode` stays as it was: with `on`, a plan keeps tests from running; with `shadow`, every test still runs and `compare` shows what the effective plan would have missed.
To step back, set `trust.mode: shadow` or `off`: the next plan is the widest one again.

## CI wiring

A sketch for a consuming repository, per module.
It builds on the workflows in the [README](../README.md#ci-on-github-hosted-runners), and the config names them: `github.trunk`, `github.mapWorkflow` and `github.gateWorkflow`.

### The map workflow

After each push to the trunk: record every test, `backstop`, `attribute`, `levels`, then publish the map and `<slug>.levels.json` in one artifact.
[after-merge.md](after-merge.md#a-complete-workflow) has a workflow that records only what the landing reaches, runs every other test with `go test`, and deals both over several jobs.
The landings' history must be in the clone (`fetch-depth: 0`): `levels` reads each landing's changed functions, and `attribute` runs tests at the landings' commits in worktrees.

```yaml
permissions:
  contents: read
  actions: read             # fetch and selections read artifacts and runs
jobs:
  record:
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          fetch-depth: 0
          persist-credentials: false
      # ... setup-go and install testimpact as in the README ...
      - id: record
        shell: bash
        env:
          GH_TOKEN: ${{ github.token }}
          MODULE: ${{ matrix.module }}
        run: |
          slug="${MODULE//\//-}"
          echo "slug=$slug" >> "$GITHUB_OUTPUT"
          status=0
          # The map and the level file before, from the newest run that published them.
          testimpact fetch -repo "$GITHUB_REPOSITORY" -module "$MODULE" \
            -out before.json.gz -levels-out levels-before.json || true
          if [ ! -f before.json.gz ]; then
            # The first recording: nothing to hold it against, and no level to move.
            testimpact record -module "$MODULE" -out shard.json.gz || status=1
            testimpact merge -out "$slug.json.gz" shard.json.gz
            exit "$status"
          fi
          testimpact plan -module "$MODULE" -map before.json.gz -every -out "plans/$slug/plan.json"
          # record writes the shard even when a test fails; the map then holds it as failed.
          testimpact record -module "$MODULE" -plan "plans/$slug/plan.json" -out shard.json.gz || status=1
          testimpact merge -previous before.json.gz -plan "plans/$slug/plan.json" \
            -recorded recorded.json -out "$slug.json.gz" shard.json.gz
          testimpact selections -repo "$GITHUB_REPOSITORY" -dir plans -pull-request-runs -out selections.json
          testimpact backstop -plan "plans/$slug/plan.json" -recorded recorded.json \
            -selections selections.json -summary "$GITHUB_STEP_SUMMARY" || status=1
          testimpact attribute -module "$MODULE" -plan "plans/$slug/plan.json" -recorded recorded.json \
            -selections selections.json -map-before before.json.gz -out attribution.json
          testimpact levels -module "$MODULE" -before levels-before.json -selections selections.json \
            -plan "plans/$slug/plan.json" -recorded recorded.json -map-before before.json.gz \
            -map "$slug.json.gz" -attribution attribution.json -out "$slug.levels.json"
          exit "$status"
      # Published even when a test failed: a widened level must reach the gates.
      - if: ${{ !cancelled() }}
        uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2
        with:
          name: test-impact-map-${{ steps.record.outputs.slug }}
          path: |
            ${{ steps.record.outputs.slug }}.json.gz
            ${{ steps.record.outputs.slug }}.levels.json
```

Each step that may fail on its own input (`record`, `backstop`) keeps the status, so that `attribute` and `levels` still run and the level file is still published; the job fails at the end.
Running `attribute` before `backstop` lets `backstop -attribution attribution.json` print each failed test's class beside its verdict.
`backstop` runs again each failed test that would be a MISS, in the clone at the recording's commit and with the job's environment, as `attribute` does: one that passes under `go test -run` twice and fails again under the recorder failed only when recorded, and is a warning, not a MISS. Whatever cannot tell (a run that fails, skips or passes only once, a pass under the recorder, a run past `-confirm-budget`, a test past `-confirm`) keeps the MISS.
In `trust.mode: off`, `levels` writes no file, and the artifact holds the map alone.

### The gate workflow

For a pull request and its merge-queue runs: `fetch -levels-out`, `prlevels`, `plan -levels … -own …`, run, `verdict` when the tests fail, then keep the plan and the verdict in the selection artifact.
`prlevels` reads the gate's earlier runs of the pull request, which needs `actions: read`.
Each attempt keeps its own artifact, `<github.selectionArtifact><job>-<attempt>`, so that `prlevels` reads every attempt.

```yaml
on:
  pull_request:
  merge_group:
permissions:
  contents: read
  actions: read             # fetch reads the map artifact; prlevels reads earlier gate runs
  pull-requests: read       # the head branch of a merge-queue run's pull request
jobs:
  test:
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          fetch-depth: 0
          persist-credentials: false
      # ... setup-go and install testimpact as in the README ...
      - id: gate
        shell: bash
        env:
          GH_TOKEN: ${{ github.token }}
          MODULE: ${{ matrix.module }}
          MODE: "on"        # action -mode: "shadow" runs every test whatever the plan picks
          PR: ${{ github.event.pull_request.number }}
          HEAD_REF: ${{ github.head_ref }}
        run: |
          slug="${MODULE//\//-}"
          echo "slug=$slug" >> "$GITHUB_OUTPUT"
          if [ "$GITHUB_EVENT_NAME" = merge_group ]; then
            # gh-readonly-queue/<trunk>/pr-<number>-<sha>
            PR="$(sed -E 's|.*/pr-([0-9]+)-.*|\1|' <<<"$GITHUB_REF_NAME")"
            HEAD_REF="$(gh pr view "$PR" --json headRefName -q .headRefName)"
          fi
          base="$(git merge-base origin/main HEAD)"
          testimpact fetch -repo "$GITHUB_REPOSITORY" -module "$MODULE" \
            -out map.json.gz -levels-out levels.json || true
          testimpact prlevels -repo "$GITHUB_REPOSITORY" -pr "$PR" -head-ref "$HEAD_REF" \
            -shared levels.json -out own.json
          testimpact plan -module "$MODULE" -map map.json.gz -base "$base" -head HEAD -trunk origin/main \
            -levels levels.json -own own.json -out "$slug.plan.json"
          status=0
          case "$(testimpact action -plan "$slug.plan.json" -mode "$MODE")" in
            picked) testimpact run -plan "$slug.plan.json" 2>&1 | tee test.log || status=1 ;;
            none) echo "the change reaches no test of $MODULE" ;;
            every | affected) (cd "$MODULE" && go test -count=1 ./...) 2>&1 | tee test.log || status=1 ;;
            shadow)
              (cd "$MODULE" && go test -count=1 ./...) 2>&1 | tee test.log || status=1
              testimpact compare -plan "$slug.plan.json" -log test.log -summary "$GITHUB_STEP_SUMMARY"
              ;;
          esac
          if [ "$status" != 0 ]; then
            # Stopped by the limit, the verdict file holds the answers it had.
            timeout 300 testimpact verdict -plan "$slug.plan.json" -log test.log -map map.json.gz \
              -out "$slug.verdict.json" || echo "the verdict of $MODULE is missing or not whole"
          fi
          exit "$status"
      - if: ${{ !cancelled() }}
        uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2
        with:
          name: test-impact-selection-${{ steps.gate.outputs.slug }}-${{ github.run_attempt }}
          path: |
            ${{ steps.gate.outputs.slug }}.plan.json
            ${{ steps.gate.outputs.slug }}.verdict.json
          if-no-files-found: ignore
```

Notes:

- Without a level file, `prlevels` writes no own file and `plan` takes every rule at its widest: the plan is the widest one, and says why.
  A level file carried beside the map by another route than `fetch -levels-out` (copied with it, say, where the trunk's `testimpact` is newer than the tree's) is held to the same rules: one `fetch` would not have written is set aside by `prlevels` and `plan` alike, and the plan says why.
- Where `timeout` stops `verdict` (status 124), the file is there all the same: keep it. Made again with `-rerun 0`, the verdict would run nothing, and call the tests that had just passed the pull request's `own`.
- `prlevels` asks GitHub at most `-requests` times (default 60). Each run costs a request for its artifacts and one for each job's archive: raise it for a gate of many jobs. Where it runs out, the own level is in doubt, and in `on` the plan is the widest one.
- `selections` reads the merge-queue runs, so the gate's artifacts must be kept at least as long as the landings between two recordings of every test.
