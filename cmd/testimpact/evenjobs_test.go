// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// shardPlan writes the plan of every test of a module into dir, as plan
// -every -shards does: one shard for each load.
func shardPlan(t *testing.T, dir, module string, loads ...testimpact.ShardLoad) {
	t.Helper()
	p := testimpact.Plan{Module: module, Mode: testimpact.ModeFull, ShardLoads: loads}
	for shard, load := range loads {
		p.Shards = append(p.Shards, shard)
		p.Tests += load.Tests
		p.Millis += load.Millis
	}
	planOfEveryTest(t, dir, recordingPlan{Plan: p})
}

// dealt runs matrix over the plans of dir and returns its outputs.
func dealt(t *testing.T, dir string, jobs string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "outputs")
	if err := run(context.Background(), []string{"matrix", "-dir", dir, "-jobs", jobs, "-out", out}, os.Getenv, nil, io.Discard, io.Discard); err != nil {
		t.Fatalf("matrix: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read the outputs: %v", err)
	}
	return string(data)
}

// The first shard of a module holds its slowest package. Dealt as equal
// parts of their modules, the shards of these three went one to each job in
// turn, and the first shards of all three met in the first job: 2,000 s as
// recorded there, 710 s and 50 s in the others. Dealt by what each shard's
// tests took when recorded, every job holds 920 s.
func TestMatrixDealsTheShardsOverTheJobsByTheirRecordedTime(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	loads := map[string][]testimpact.ShardLoad{
		"apps/big": {{Tests: 82, Millis: 900_000}, {Tests: 4, Millis: 10_000}, {Tests: 4, Millis: 10_000}},
		"libs/x":   {{Tests: 30, Millis: 600_000}, {Tests: 30, Millis: 300_000}, {Tests: 30, Millis: 20_000}},
		"libs/y":   {{Tests: 30, Millis: 500_000}, {Tests: 30, Millis: 400_000}, {Tests: 30, Millis: 20_000}},
	}
	for module, shards := range loads {
		shardPlan(t, dir, module, shards...)
	}
	got := dealt(t, dir, "3")
	const want = `shards=[{"job":0,"items":"apps/big:apps-big:0:3 libs/x:libs-x:2:3","slug":""},{"job":1,"items":"libs/x:libs-x:0:3 libs/x:libs-x:1:3 libs/y:libs-y:2:3","slug":""},{"job":2,"items":"libs/y:libs-y:0:3 libs/y:libs-y:1:3 apps/big:apps-big:1:3 apps/big:apps-big:2:3","slug":""}]
modules=[{"module":"apps/big","slug":"apps-big"},{"module":"libs/x","slug":"libs-x"},{"module":"libs/y","slug":"libs-y"}]
carried=[]
jobs=3
`
	if got != want {
		t.Fatalf("the outputs = %q\nwant %q: the heaviest shard first, each into the job that carries least", got, want)
	}
	// What each job was dealt, in milliseconds as recorded.
	var jobs []recordingJob
	line, _, _ := strings.Cut(strings.TrimPrefix(got, "shards="), "\n")
	if err := json.Unmarshal([]byte(line), &jobs); err != nil {
		t.Fatalf("read the shards: %v", err)
	}
	var millis []int64
	for _, job := range jobs {
		var sum int64
		for _, item := range strings.Fields(job.Items) {
			parts := strings.Split(item, ":")
			shard, err := strconv.Atoi(parts[2])
			if err != nil {
				t.Fatalf("the item %q names no shard: %v", item, err)
			}
			sum += loads[parts[0]][shard].Millis
		}
		millis = append(millis, sum)
	}
	if want := []int64{920_000, 920_000, 920_000}; !slices.Equal(millis, want) {
		t.Errorf("the jobs' recorded milliseconds = %d, want %d", millis, want)
	}
}

// A module whose map holds no time (it has no map yet) says only how many
// tests each of its shards holds. Each counts as the mean recorded test of
// the other modules, 2 s here: at the 10 s of a test nothing is known of,
// its first shard would stand alone against all the rest.
func TestMatrixCountsATestOfAModuleWithoutTimesAsTheMeanTestOfTheOthers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	shardPlan(t, dir, "libs/known", testimpact.ShardLoad{Tests: 50, Millis: 100_000}, testimpact.ShardLoad{Tests: 50, Millis: 100_000})
	shardPlan(t, dir, "libs/new", testimpact.ShardLoad{Tests: 90}, testimpact.ShardLoad{Tests: 10})
	const want = `shards=[{"job":0,"items":"libs/new:libs-new:0:2 libs/new:libs-new:1:2","slug":""},{"job":1,"items":"libs/known:libs-known:0:2 libs/known:libs-known:1:2","slug":""}]
modules=[{"module":"libs/known","slug":"libs-known"},{"module":"libs/new","slug":"libs-new"}]
carried=[]
jobs=2
`
	if got := dealt(t, dir, "2"); got != want {
		t.Errorf("the outputs = %q\nwant %q: 180 s and 20 s for the shards of libs/new, 100 s for each of libs/known", got, want)
	}
}

// Without a recorded time in any module a test counts as the 10 s of a
// test nothing is known of, so the shards are dealt by their tests.
func TestMatrixDealsByTheNumberOfTestsWhenNoModuleHasATime(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	shardPlan(t, dir, "libs/a", testimpact.ShardLoad{Tests: 60}, testimpact.ShardLoad{Tests: 20})
	shardPlan(t, dir, "libs/b", testimpact.ShardLoad{Tests: 50}, testimpact.ShardLoad{Tests: 30})
	const want = `shards=[{"job":0,"items":"libs/a:libs-a:0:2 libs/a:libs-a:1:2","slug":""},{"job":1,"items":"libs/b:libs-b:0:2 libs/b:libs-b:1:2","slug":""}]
modules=[{"module":"libs/a","slug":"libs-a"},{"module":"libs/b","slug":"libs-b"}]
carried=[]
jobs=2
`
	if got := dealt(t, dir, "2"); got != want {
		t.Errorf("the outputs = %q\nwant %q: 60 and 20 tests in one job, 50 and 30 in the other", got, want)
	}
}

// Shards of the same weight are dealt by the module's name, then by their
// number, into the lower job of two that carry the same: the same plans
// give the same jobs, whatever order the plans were written in.
func TestMatrixGivesTheSameJobsForTheSamePlansEveryTime(t *testing.T) {
	t.Parallel()
	const want = `shards=[{"job":0,"items":"libs/a:libs-a:0:2 libs/b:libs-b:0:2 libs/c:libs-c:0:1","slug":""},{"job":1,"items":"libs/a:libs-a:1:2 libs/b:libs-b:1:2","slug":""}]
modules=[{"module":"libs/a","slug":"libs-a"},{"module":"libs/b","slug":"libs-b"},{"module":"libs/c","slug":"libs-c"}]
carried=[]
jobs=2
`
	same := testimpact.ShardLoad{Tests: 10, Millis: 100_000}
	for _, order := range [][]string{{"libs/a", "libs/b", "libs/c"}, {"libs/c", "libs/b", "libs/a"}} {
		dir := t.TempDir()
		for _, module := range order {
			if module == "libs/c" {
				shardPlan(t, dir, module, testimpact.ShardLoad{Tests: 1, Millis: 1_000})
				continue
			}
			shardPlan(t, dir, module, same, same)
		}
		for range 10 {
			if got := dealt(t, dir, "2"); got != want {
				t.Fatalf("the outputs of the plans written in the order %q = %q\nwant %q every time", order, got, want)
			}
		}
	}
}

// plan -shards says what each shard holds, in the time the map before
// recorded: the one package of the two tests weighs more than a shard's
// share, so it is cut, one test to each of the two shards, the heavier to
// the first. Their time fills three, but none is made for no test. The plan
// also says what each test cost, for the recording to deal the same and to
// size its tests by.
func TestThePlanOfARecordingSaysWhatEachOfItsShardsHolds(t *testing.T) {
	t.Parallel()
	r, m := twoTests(t)
	file := r.writeMap("map", m)
	p, _ := r.plan("-module", "e2e", "-map", file, "-every", "-shards", "12")
	if want := []testimpact.ShardLoad{{Tests: 1, Millis: 500_000}, {Tests: 1, Millis: 400_000}}; !slices.Equal(p.ShardLoads, want) || !slices.Equal(p.Shards, []int{0, 1}) {
		t.Errorf("plan -every -shards 12 = shards %v holding %+v, want shards [0 1] holding %+v", p.Shards, p.ShardLoads, want)
	}
	if want := map[string]testimpact.Cost{"e2e/a TestF": {Millis: 400_000}, "e2e/a TestG": {Millis: 500_000}}; !maps.Equal(p.Costs, want) {
		t.Errorf("plan -every -shards 12 says the tests cost %+v, want %+v", p.Costs, want)
	}
	// A plan of the picked tests says it of its picks alone: TestF, the
	// one test the change reaches, took 400 s.
	p, _ = r.plan("-module", "e2e", "-map", file, "-shards", "12")
	if want := []testimpact.ShardLoad{{Tests: 1, Millis: 400_000}}; !slices.Equal(p.ShardLoads, want) || !slices.Equal(names(p.Picks), []string{"TestF"}) {
		t.Errorf("plan -shards 12 picked %q in shards holding %+v, want TestF in shards holding %+v", names(p.Picks), p.ShardLoads, want)
	}
	// Without -shards a plan names no shard and no load, as the gate reads
	// it.
	if p, _ = r.plan("-module", "e2e", "-map", file); len(p.Shards) != 0 || len(p.ShardLoads) != 0 || len(p.Costs) != 0 {
		t.Errorf("plan without -shards = shards %v holding %+v and costs %+v, want none", p.Shards, p.ShardLoads, p.Costs)
	}
}
