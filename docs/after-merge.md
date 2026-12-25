# The run after a merge

The gate runs the tests a change reaches. So a test that the rules miss is not seen before the merge.
The run after the merge is the net under it: every test runs once more, a failed test is held against what the gate had selected, and the maps of the next gate runs are made.

There are three shapes. They differ in the flag of `plan`:

| shape | the plan | recorded | the other tests | what it is for |
|---|---|---|---|---|
| record every test | `plan -every` | every test | none | the simplest net; a recording takes several times what `go test` takes |
| record what the landing reaches, run the rest | `plan -rest` | what the landing reaches | run with `go test` | the same net for less: every test still runs after every merge |
| record what the landing reaches | `plan` | what the landing reaches | do not run | the cheapest map; no net between two recordings of every test |

This page is about the second shape.

## How it works

1. **`plan -rest`** picks as a recording does: every test whose record may no longer say what it does. The picks are recorded. Every other test of the module is *the rest*, and the plan says which shard runs it.
   `-shards <n>` deals both over the same shards: at most `n`, and as many as both fill at 300 s each. The first ones record, and the rest fills these up and takes the others.
   A test counts with what its last plain run took. Until it ran plainly once, a quarter of its recorded time is taken.
2. **`record -plan <plan> -shard k/n`** records the shard's picks, as before. A shard past those that record writes an empty map, and builds nothing.
3. **`run -rest -plan <plan> -shard k/n -out <file>`** runs the shard's part of the rest: `go test -count=1`, one process a package, with the config's build tags and your `GOFLAGS`. There is no coverage and no trace.
   Tests of a package that share a database or a port run as your gate runs them.
   The file says how each test ended. The command fails when a test failed, and it still writes the file.
4. **`merge`** takes the files of the plain runs with the shards. It tells them apart by what is in them, so one glob is enough.
   It carries the records of the rest into the new map. A test that failed plainly is held as failed, one that skipped itself as skipped: every plan picks it from then on, and the next run records it.
5. **`backstop`, `attribute` and `levels`** keep their command lines. A test that failed plainly is judged as one that failed in a recording.

`matrix` packs the shards into jobs by the time of both.

### When every test is recorded again

A record that is only carried on does not get better: a file that a test opens for the first time, on a path the rules do not see, is in no record until the test is recorded again.
So `plan -rest` needs two bounds, and each plan is of every test when one is past:

- `-full-after 20h`: the last recording of every test is older than that;
- `-full-landings 10`: more landings than that came since.

It is of every test for these reasons too, whatever the bounds say:

- there is no map it can trust, or a file the config lists under [`fullRun`](config.md#fullrun) changed. List the file that pins the version of testimpact there: a new version is then recorded from the start.
  A file that only the gate reads, such as the gate's own workflow, needs no new records. Mark it `gateOnly: true`: every test then still runs, and only what the landing reaches is recorded;
- the map was recorded by a version that records less (another coverage version), or is of another format;
- the map does not say when every test was last recorded, or git cannot count the landings.

The plan says which reason it was. Such a plan has an empty rest: the same workflow then records every test.

What the rules would have picked decides nothing then, and working it out takes longer with every landing since the map's commit.
`plan -rest -instead=false` does not ask them in a plan that is of every test by a bound or by the recorder's version. A failed test is held against the gate's runs all the same (`backstop -selections`).
Two things are missing: `backstop` does not say of a `MISS` what the rules had said of the test, and without the gate's runs it names none.

`-full-spread` spreads the recordings of every test over the modules, as before.

### When a test has no result

A job may die or never start. Its tests have not run, and nothing says that they passed:

| what happened | what is said |
|---|---|
| a job gave no file, or was stopped before a test ran | `merge` and `backstop` name the tests as *not judged*, with the reason. The map says that not every test ran. The next run counts the landings from the last run in which every test did. `levels` takes the run for no evidence |
| no job at all gave a file | `merge` fails and writes no map: the map before stays the newest |
| every test was to be recorded, and one of the jobs gave no file | the same, and the next run records every test again. In a map without the tests of that job, each of them would be new to every plan, which picks new tests |
| a package does not build, or `go vet` refuses it | each of its tests failed. The other packages run |
| a test ends the process: a panic, `os.Exit`, the time limit | the test failed, also where another one failed before it started. Those that had not run yet run again without it |
| a test fails, and the process ends while others run beside it | that test failed. Nothing says which of them ended the process, so the others run again without it, and that run counts |
| the package failed and none of its tests did (`TestMain`, or what runs after the tests) | each of its tests failed, since it may be any of them. The next run records them one by one |
| `TestMain` ended well without running a test | *not judged*. Its tests count as passed only where the record of none of them names a function: then they did no more when they were recorded |
| a test skipped itself | it counts as skipped, never as passed |

### How a failed test is judged

- `backstop` holds it against the gate's runs since every test last ran, as it does for a recording of every test. A test they had left out is a `MISS`.
  It runs once more, alone, for the log. It stays a `MISS` whatever that says: it failed without the recorder, so it is none that failed only when recorded.
- `attribute` runs it again with `go test`, not under the recorder. First alone. If it passes alone, it runs beside the tests it had run beside: some tests fail only there.
  It is a `flake` when it passes there too. Else the landing that broke it is searched for in the way it failed.
- `levels` counts the run as one of every test. One thing differs: whether a narrower level would have missed a test is read off a new record, and a test that ran plainly has none.
  So a landing is an exposure of a rule only when every test that the rule's next level leaves out was recorded in this run. That is the usual case: a recording picks at the widest levels.

### A test that `metBy` left out

A [variant](config.md#variants) may name the functions by which a test meets it ([`metBy`](config.md#metby-the-tests-that-never-meet-the-variant)). The gate's plan of its pass then holds fewer tests than the plain one, and the run after the merge is the net under that too.

- Keep the gate's plan of each pass in its selection artifact, each in a file of its own that ends in `.plan.json`, such as `<slug>.plan.json` and `<slug>.proxy.plan.json`, and its verdict beside it in one that ends in `.verdict.json`. Each says which pass it is of, and `selections` keeps them apart.
- A test that failed in a variant's pass alone is held against the plan of that pass. One that failed in the plain pass too, and one of a gate that kept no such plan, is held against the plain plan.
- `backstop` names the key as the rule that left the test out. It stays a `MISS`.
- `attribute` runs the test again in that pass, and gives it the class `met-by`. That needs the variant's variables in the job. Without them the class is `unknown`, and the reason still says that the key left the test out.
- `levels` moves no level for it, and `tell` says it in the issue.

Then look whether a function is missing in `metBy`, or whether the change led the test to one for the first time.

## Who is told

A test that fails here fails after its change has landed: no pull request is red for it. `testimpact tell` files an issue of the repository for it.
It runs once, in a job of its own after all others: it needs `issues: write`, and no job that runs tests should hold that.
Run it only when a job before it failed or was cut. It takes a run that names no failed test for one that gave no verdict, and files that.

| the class `attribute` gave | label | while the issue is open, each further failure |
|---|---|---|
| `landed-red`, `met-by`, `narrowing-miss`, `rule-gap`: a change broke it for good | `priority:p0` | is a comment |
| `inherited`, `unknown`, or none | `priority:p1` | is a comment, and raises it to `priority:p0` |
| `flake`, `recorder-only`: it passes when it runs again | `priority:p2` | is a comment, and raises it to `priority:p1` |
| a module without a verdict, or a red run that names no test | `priority:p2` | is a comment, and raises it by one |

- More than `-most` failed tests (5) are one issue. An issue gets five comments of `tell` at most.
- What a run has told, it does not tell again: when GitHub refused a write, start its job again.
- Once an issue is closed, a run whose commit landed before the close says nothing: it did not hold the cure. A later one files a new issue that names the old one.
  The push that started the run says when its commit landed (`GITHUB_EVENT_PATH`). In a run that no push started, the time when the commit was made counts. A merge queue makes it long before it lands, so the first run after a cure may then say nothing.
- The issues are found again by a mark in their text, among those of `-creator` (default `github-actions[bot]`, whose token a workflow has). When the token is another user's, name that user: `tell` fails when an issue it filed is not the creator's.
- Two runs that file the same at the same moment keep the older issue, and the newer one is closed.
- It writes each thing once. When GitHub refuses one, the others are told all the same, and the command fails, so the job is red. The error holds GitHub's words, and names the right when the token may not write issues.
- `-dry-run` prints what it would write.

### What an issue shows, and secrets

An issue shows what the test printed, where `record` and `run -rest` are given `-printed`: its last 40 lines or, where its process crashed, 40 lines from the reason on, and 8,000 bytes of them at most.
That text, the test's name and the reason of its class are shown as code, so nothing in them is markup, names a person or refers to another issue.

GitHub masks a secret in the log of a run, and nowhere else: not in an artifact, and not in an issue.
So neither command keeps these lines without being asked, and both take secrets out before they write them to a file:

- the value of an environment variable that is a secret by its name: it holds `token`, `secret`, `passw`, `passphrase`, `credential`, `webhook` or `cookie`, or one of its words is `auth`, `pass`, `pat`, `dsn` or `jwt`, or ends in `key` or `keys`, or it ends in `_pwd`. The case does not matter, and the value has eight characters or more. It is found in quotes and in an address too;
- the password of an address that any variable holds, such as `DATABASE_URL`;
- what the text itself shows to be a secret: the password in `scheme://user:password@host`, a key of 16 characters or more in `scheme://key@host`, a parameter such as `?api_key=`, what follows `password=`, the `Authorization` of a request, a JSON web token.

They cannot tell a secret that a test reads from a file or gets from a server. So hand the tests of this run a secret only in a variable with such a name, and none that opens what a reader of the repository's issues and artifacts must not open.

### The job

Three additions to the [workflow below](#a-complete-workflow). The job `record` keeps what a failed test printed. Without this the issues show no output, and all else in them stays:

```diff
-            testimpact record -module "$module" -plan "$plan" -shard "$shard/$shards" \
+            testimpact record -printed -module "$module" -plan "$plan" -shard "$shard/$shards" \
               -out "shards/$slug.$shard.json.gz" || status=1
-            testimpact run -rest -plan "$plan" -shard "$shard/$shards" \
+            testimpact run -rest -printed -plan "$plan" -shard "$shard/$shards" \
```

The job `judge` keeps what it judged, after its step `judge`:

```yaml
      - if: ${{ !cancelled() && steps.judge.outputs.slug != '' }}
        env:
          SLUG: ${{ steps.judge.outputs.slug }}
        run: |
          mkdir judged
          for file in recorded attribution; do
            if [ -f "$file.json" ]; then cp "$file.json" "judged/$SLUG.$file.json"; fi
          done
      - if: ${{ !cancelled() && steps.judge.outputs.slug != '' }}
        uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2
        with:
          name: test-impact-judged-${{ steps.judge.outputs.slug }}
          path: judged
          if-no-files-found: ignore
          overwrite: true
```

And a last job tells:

```yaml
  tell:
    needs: [plan, record, judge]
    # A job cut at its time limit is cancelled, which failure() does not see.
    if: ${{ always() && (contains(needs.*.result, 'failure') || contains(needs.*.result, 'cancelled')) }}
    runs-on: ubuntu-latest
    timeout-minutes: 15
    permissions:
      contents: read
      issues: write         # in this job alone: it runs no test
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: go.work
      - run: go install github.com/forgecart/test-impact/cmd/testimpact@latest
      # Neither is there when the run ended before it was made: tell says so.
      - uses: actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333 # v8.0.2
        continue-on-error: true
        with:
          name: test-impact-plans
          path: plans
      - uses: actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333 # v8.0.2
        continue-on-error: true
        with:
          pattern: test-impact-judged-*
          path: judged
          merge-multiple: true
      - env:
          GH_TOKEN: ${{ github.token }}
        run: |
          testimpact tell -dir judged -plans plans -repo "$GITHUB_REPOSITORY" -commit "$GITHUB_SHA" \
            -run "$GITHUB_SERVER_URL/$GITHUB_REPOSITORY/actions/runs/$GITHUB_RUN_ID"
```

## Switching from `plan -every`

Two changes. The plan:

```diff
-testimpact plan -module "$module" -map "$dir/before.json.gz" -trunk HEAD -every -shards 12 -out "$dir/plan.json"
+testimpact plan -module "$module" -map "$dir/before.json.gz" -trunk HEAD -rest -full-after 20h -full-landings 10 -shards 12 -out "$dir/plan.json"
```

And one more command in the job that records, after `record` of the same shard:

```diff
 testimpact record -module "$module" -plan "$plan" -shard "$shard/$shards" -out "shards/$slug.$shard.json.gz" || status=1
+testimpact run -rest -plan "$plan" -shard "$shard/$shards" -out "shards/$slug.$shard.ran.json.gz" || status=1
```

Upload both files, and give both to `merge`. If you forget the second command, `merge` fails and says so.
To go back, put `-every` in the place of the three flags: `run -rest` then finds a plan without a rest and refuses, so take its line out too.

### Variants

A [variant](config.md#variants) is one more pass over some packages. Name them, for the rest as for the recording, and give each pass files of its own:

```sh
testimpact record -module "$module" -plan "$plan" -variant proxy -packages "$packages" -out "shards/$slug.proxy.json.gz" || status=1
testimpact run -rest -plan "$plan" -variant proxy -packages "$packages" -out "shards/$slug.proxy.ran.json.gz" || status=1
```

`-packages` takes the whole rest of each package named, whichever shard it is dealt to.
A test failed when it failed in one pass, and `backstop` says in which.
When neither file of a variant's pass is there, though the map before holds it, the pass is named as *not judged*. When only its recording is there, its plain runs are named so.
A pass over all packages can run over the plan's shards too: `-shard "$shard/$shards"` in the place of `-packages`. A shard of it that is lost is then named.
Run a pass whose packages you name in one job for each module: nothing says which packages a lost job was to run.

## What one job hands to the next

The jobs share no disk, so each hands on files. `<slug>` is the module's directory with a dash for each slash, `<k>` the shard. The names are those of the workflow below:

| from | file | read by |
|---|---|---|
| the plan | `plans/<slug>/plan.json` | `record`, `run -rest`, `merge`, `attribute`, `backstop`, `levels` |
| the plan | `plans/<slug>/before.json.gz`, the map the plan was made from | `merge -previous`, and `attribute` and `levels` as `-map-before` |
| the plan | `plans/<slug>/levels-before.json`, the levels published with that map | `levels -before` |
| the plan | `plans/selections.json`, what the gate had selected | `attribute`, `backstop`, `levels` |
| a recording job | `shards/<slug>.<k>.json.gz`, the records | `merge` |
| a recording job | `shards/<slug>.<k>.ran.json.gz`, how the plain runs ended | `merge` |
| a recording job, for each pass of a [variant](#variants) | `shards/<slug>.<variant>.json.gz` and `shards/<slug>.<variant>.ran.json.gz` | `merge` |

Upload the `shards/` files when a test failed too, and both of a pair: without its `.ran` file, a shard's plain tests are *not judged*.
The job that merges writes `recorded.json` and `attribution.json` for the commands after it, and publishes the map and its level file.

## A complete workflow

For a workspace of any number of modules, with a merge queue whose workflow keeps its plans ([levels.md](levels.md#the-gate-workflow)).
The config names the trunk and both workflows: `github.trunk`, `github.mapWorkflow` and `github.gateWorkflow`.

```yaml
name: record-maps
on:
  push:
    branches: [main]
permissions:
  contents: read
  actions: read             # fetch and selections read artifacts and runs
concurrency:
  group: record-maps        # one run at a time: each carries on the maps of the one before
  cancel-in-progress: false
jobs:
  plan:
    runs-on: ubuntu-latest
    timeout-minutes: 15
    outputs:
      jobs: ${{ steps.plan.outputs.jobs }}
      shards: ${{ steps.plan.outputs.shards }}
      tested: ${{ steps.plan.outputs.tested }}
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          fetch-depth: 0    # the maps' commits and the landings since them
          persist-credentials: false
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: go.work
      - run: go install github.com/forgecart/test-impact/cmd/testimpact@latest
      - id: plan
        env:
          GH_TOKEN: ${{ github.token }}
        run: |
          tested=()
          for module in $(testimpact modules); do
            dir="plans/${module//\//-}"
            # The map and the level file before. Without a map the plan is of every test.
            testimpact fetch -repo "$GITHUB_REPOSITORY" -module "$module" \
              -out "$dir/before.json.gz" -levels-out "$dir/levels-before.json" || true
            testimpact plan -module "$module" -map "$dir/before.json.gz" -trunk HEAD \
              -rest -full-after 20h -full-landings 10 -shards 12 -out "$dir/plan.json"
            if [ "$(jq .tests "$dir/plan.json")" != 0 ]; then tested+=("$module"); fi
          done
          # What the gate selected for the landings since. Without it each run is
          # held against its own plan.
          testimpact selections -repo "$GITHUB_REPOSITORY" -dir plans -pull-request-runs \
            -out plans/selections.json || true
          testimpact matrix -dir plans -jobs 12 -out "$GITHUB_OUTPUT"
          echo "tested=$(jq -cn '$ARGS.positional' --args "${tested[@]}")" >> "$GITHUB_OUTPUT"
      - uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2
        with:
          name: test-impact-plans
          path: plans
          overwrite: true

  record:
    name: Record ${{ matrix.job }}
    needs: plan
    if: needs.plan.outputs.jobs != '0'
    runs-on: ubuntu-latest
    timeout-minutes: 60
    strategy:
      fail-fast: false      # a failed test in one job stops no other
      matrix:
        include: ${{ fromJSON(needs.plan.outputs.shards) }}
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          persist-credentials: false
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: go.work
      - run: go install github.com/forgecart/test-impact/cmd/testimpact@latest
      # ... what your tests need: databases, generated code ...
      - uses: actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333 # v8.0.2
        with:
          name: test-impact-plans
          path: plans
      - name: Record what the landing reaches, run the rest
        env:
          ITEMS: ${{ matrix.items }}
        run: |
          mkdir -p shards
          status=0
          # Each item is <module>:<slug>:<shard>:<shards>.
          for item in $ITEMS; do
            IFS=: read -r module slug shard shards <<<"$item"
            plan="plans/$slug/plan.json"
            testimpact record -module "$module" -plan "$plan" -shard "$shard/$shards" \
              -out "shards/$slug.$shard.json.gz" || status=1
            testimpact run -rest -plan "$plan" -shard "$shard/$shards" \
              -out "shards/$slug.$shard.ran.json.gz" || status=1
          done
          exit "$status"
      # Kept when a test failed, and what a stopped job has too.
      - if: always()
        uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2
        with:
          name: test-impact-shard-${{ matrix.job }}
          path: shards
          if-no-files-found: ignore
          overwrite: true

  judge:
    name: Judge ${{ matrix.module }}
    needs: [plan, record]
    # Also when a job of the recording failed or was lost: its tests are named as not judged.
    if: ${{ !cancelled() && needs.plan.result == 'success' && needs.plan.outputs.tested != '[]' }}
    runs-on: ubuntu-latest
    timeout-minutes: 60
    strategy:
      fail-fast: false
      matrix:
        module: ${{ fromJSON(needs.plan.outputs.tested) }}
    steps:
      - uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          fetch-depth: 0    # attribute runs a failed test at the landings' commits
          persist-credentials: false
      - uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: go.work
      - run: go install github.com/forgecart/test-impact/cmd/testimpact@latest
      # ... what your tests need: attribute and backstop run failed tests again ...
      - uses: actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333 # v8.0.2
        with:
          name: test-impact-plans
          path: plans
      - uses: actions/download-artifact@9000827ccba6bdab643e8b6fd33ac0654aef8333 # v8.0.2
        with:
          pattern: test-impact-shard-*
          path: shards
          merge-multiple: true
      - id: judge
        env:
          MODULE: ${{ matrix.module }}
        run: |
          slug="${MODULE//\//-}"
          dir="plans/$slug"
          echo "slug=$slug" >> "$GITHUB_OUTPUT"
          mkdir -p map
          # The maps of the shards and the results of the plain runs, by one glob. Where
          # every job of the module was lost it gives no file, and merge says so.
          shopt -s nullglob
          testimpact merge -previous "$dir/before.json.gz" -plan "$dir/plan.json" \
            -recorded recorded.json -out "map/$slug.json.gz" "shards/$slug".*.json.gz
          attribution=() status=0
          if [ -f "$dir/before.json.gz" ]; then
            testimpact attribute -module "$MODULE" -plan "$dir/plan.json" -recorded recorded.json \
              -selections plans/selections.json -map-before "$dir/before.json.gz" \
              -out attribution.json && attribution=(-attribution attribution.json)
          fi
          testimpact backstop -plan "$dir/plan.json" -recorded recorded.json \
            -selections plans/selections.json "${attribution[@]}" \
            -summary "$GITHUB_STEP_SUMMARY" || status=1
          testimpact levels -module "$MODULE" -before "$dir/levels-before.json" \
            -selections plans/selections.json -plan "$dir/plan.json" -recorded recorded.json \
            -map-before "$dir/before.json.gz" -map "map/$slug.json.gz" "${attribution[@]}" \
            -out "map/$slug.levels.json"
          exit "$status"
      # Published when a test failed too: the gates must select it from now on.
      - if: ${{ !cancelled() && steps.judge.outputs.slug != '' }}
        uses: actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2
        with:
          name: test-impact-map-${{ steps.judge.outputs.slug }}
          path: map
          if-no-files-found: ignore
          overwrite: true
```

Notes:

- A run that GitHub leaves out, because a newer push waits in the same `concurrency` group, is no loss: the next one counts its landings too.
- The run is red when a test failed, in the job that ran it, and once more in `judge` when it is a `MISS`.
- Without impact levels (`trust.mode: off`, the default), `levels` writes no file, and the artifact holds the map alone.
- `-min-age` keeps its meaning: while every map is younger than that, nothing is recorded, and then the rest does not run either. Leave it out when every test must run after every merge.
  With it, `judge` is red at each landing that comes so early, since no file holds a result. To leave the job out there, add `&& needs.plan.outputs.jobs != '0'` to its `if`.
- Where the job `plan` takes long, give it `plan -instead=false` ([above](#when-every-test-is-recorded-again)) and `selections -at-once 6`, which reads six landings side by side instead of one after the other.
- Make the plan in a checkout that has every test file. A test whose file only a later job generates is in no plan. It mostly runs, or is recorded, with the other tests of its package, but nothing promises it before the next recording of every test.
- Give the plain runs the environment and the `GOFLAGS` that your gate gives its tests. A test that skips itself for want of a database is counted as skipped, and the log says how many are.
  `GOFLAGS=-p=1` in the step runs one package at a time, for packages that share one database.
  `record` refuses `-race` and the coverage flags in `GOFLAGS`. If your gate sets one, set it for the plain runs alone: `GOFLAGS="$GOFLAGS -race" testimpact run -rest ...`.
- A package of the rest gets the ten minutes `go test` gives it, or five times what its tests are taken for where that is more. A `-timeout` in `GOFLAGS` wins.

## What it does not see

- The picks are recorded, each test in a process of its own, and the rest runs without them. A test that fails only beside a *picked* test of its package is not seen, and it was not seen by a recording of every test either.
- A test that fails only beside others of its package changes its colour from landing to landing. It fails when it runs plainly, so the next run records it: there it runs alone, and passes. Then it runs plainly again, and fails.
  So a green run after a red one does not say that it is mended.
- Where every test of a package needs one of the config's [`build.tags`](config.md#build), none of them runs after a merge, whatever the shape. `record` finds a package only by a test that needs no such tag. So tests like these are in no map, and each plan leaves them to the recording, as new ones.
  The gate picks and runs them each time, and `backstop` names them as `not recorded`. One test in the package that needs no such tag cures it.
- A test that fails only at times is seen when it fails.
