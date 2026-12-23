// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// somePackages are the tests of a tree at random and a map that holds most
// of them, some with the time of a plain run: packages of a few tests and
// of hundreds, tests of milliseconds and of minutes.
func somePackages(random *rand.Rand) (*testimpact.Map, map[string][]string) {
	m, tests := &testimpact.Map{Module: "m"}, map[string][]string{}
	for at := range 1 + random.IntN(10) {
		dir := fmt.Sprintf("m/p%02d", at)
		scale := []float64{20, 300, 2000, 20_000, 120_000}[random.IntN(5)]
		for i := range 1 + random.IntN([]int{3, 20, 150}[random.IntN(3)]) {
			name := fmt.Sprintf("Test%03d", i)
			tests[dir] = append(tests[dir], name)
			if random.IntN(20) == 0 {
				continue
			}
			t := testimpact.Test{Package: dir, Name: name, Passed: true, Millis: 1 + int64(scale*random.Float64()), Executed: []int{0}}
			if random.IntN(2) == 0 {
				t.PlainMillis = 1 + t.Millis/int64(2+random.IntN(5))
			}
			m.Tests = append(m.Tests, t)
		}
	}
	return m, tests
}

// picksOf is a plan that picks some of the tests at random: every one the
// map does not hold, as a plan does, and a part of the others.
func picksOf(random *rand.Rand, m *testimpact.Map, tests map[string][]string) testimpact.Plan {
	p := testimpact.Plan{Module: "m", Mode: testimpact.ModeEmpty, Costs: m.Costs(tests)}
	part := random.Float64()
	for _, dir := range slices.Sorted(maps.Keys(tests)) {
		for _, name := range tests[dir] {
			p.Tests++
			cost, held := p.Costs[dir+" "+name]
			if held && random.Float64() > part {
				continue
			}
			p.Mode = testimpact.ModePicked
			p.Picks = append(p.Picks, testimpact.Pick{Package: dir, Name: name, Millis: cost.Millis})
			p.PickedMillis += cost.Millis
		}
	}
	return p
}

// Whatever a plan picks, each test of the tree is either recorded or runs
// plainly in exactly one shard. The shards that record are the first ones,
// and hold what the recorder deals them. No shard is without a test, there
// are at most as many as asked for, and none holds more than it is given
// where one more would take from it.
func TestEveryTestIsRecordedOrInOneShardOfTheRest(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(3, 4))
	const given = shardSeconds * 1000
	mixed := 0
	for round := range 600 {
		m, tests := somePackages(random)
		p, most := picksOf(random, m, tests), 1+random.IntN(12)
		numbers, loads, rest := dealRest(p, m, tests, most)
		ran := map[string]int{}
		for _, pick := range p.Picks {
			ran[pick.Package+" "+pick.Name]++
		}
		if len(rest.Shards) != len(numbers) || len(loads) != len(numbers) || len(numbers) > most || rest.Recorded > len(numbers) {
			t.Fatalf("round %d: %d shards, %d loads and %d numbers, %d of them record; want as many of each, at most %d", round, len(rest.Shards), len(loads), len(numbers), rest.Recorded, most)
		}
		if want := testimpact.ShardLoads(m, toRecord(p, tests), rest.Recorded); !slices.Equal(loads[:rest.Recorded], want) {
			t.Fatalf("round %d: the shards record %+v, want what the recorder deals over %d shards, %+v", round, loads[:rest.Recorded], rest.Recorded, want)
		}
		var millis int64
		counted := 0
		for i, shard := range rest.Shards {
			if numbers[i] != i {
				t.Fatalf("round %d: the shards are numbered %v", round, numbers)
			}
			if i >= rest.Recorded && (loads[i] != testimpact.ShardLoad{} || shard.count() == 0) {
				t.Errorf("round %d: shard %d of %d, which records nothing, holds %+v and %d tests of the rest", round, i, len(numbers), loads[i], shard.count())
			}
			if i < rest.Recorded && loads[i].Tests == 0 {
				t.Errorf("round %d: shard %d records no test, and %d do", round, i, rest.Recorded)
			}
			if i < rest.Recorded && shard.count() > 0 {
				mixed++
			}
			if held := loads[i].Millis + shard.Millis; shard.count() > 1 && held > given+int64(loads[i].Tests)*processMillis && len(numbers) < min(most, rest.Recorded+rest.Tests) {
				t.Errorf("round %d: shard %d of %d holds %d ms, %d of them of %d tests of the rest: want one shard more, up to %d", round, i, len(numbers), held, shard.Millis, shard.count(), most)
			}
			millis += shard.Millis
			counted += shard.count()
			for dir, names := range shard.Tests {
				if !slices.IsSorted(names) {
					t.Errorf("round %d: the tests of %s are not sorted: %q", round, dir, names)
				}
				for _, name := range names {
					ran[dir+" "+name]++
				}
			}
		}
		for dir, names := range tests {
			for _, name := range names {
				if n := ran[dir+" "+name]; n != 1 {
					t.Errorf("round %d: %s %s runs %d times, want once", round, dir, name, n)
				}
			}
		}
		if len(ran) != p.Tests || counted != rest.Tests || millis != rest.Millis {
			t.Errorf("round %d: %d tests run of %d; the rest says %d tests of %d ms, and its shards hold %d of %d ms", round, len(ran), p.Tests, rest.Tests, rest.Millis, counted, millis)
		}
	}
	if mixed == 0 {
		t.Error("no shard of any plan records and runs plainly too: the rest is not dealt beside the recording")
	}
}

// The jobs' time is dealt evenly only where a shard's weight is both. A
// plan with 90 s to record and 270 s to run plainly fills two shards, one of
// which records; the rest fills it up.
func TestTheRestFillsUpTheShardsThatRecord(t *testing.T) {
	t.Parallel()
	seconds := map[string]float64{}
	addTests(seconds, "m/a", 9, 10)
	for i := range 27 {
		addTests(seconds, fmt.Sprintf("m/b%02d", i), 1, 40)
	}
	m, tests := timed(seconds)
	p := testimpact.Plan{Module: "m", Mode: testimpact.ModePicked, Tests: 36, Costs: m.Costs(tests), PickedMillis: 90_000}
	for _, name := range tests["m/a"] {
		p.Picks = append(p.Picks, testimpact.Pick{Package: "m/a", Name: name, Millis: 10_000})
	}
	numbers, loads, rest := dealRest(p, m, tests, 12)
	if !slices.Equal(numbers, []int{0, 1}) || rest.Recorded != 1 || rest.Tests != 27 || rest.Millis != 270_000 {
		t.Fatalf("the plan is dealt over the shards %v, %d of which record, with a rest of %d tests and %d ms; want two, one, 27 and a quarter of what was recorded, 270000", numbers, rest.Recorded, rest.Tests, rest.Millis)
	}
	if want := []testimpact.ShardLoad{{Tests: 9, Millis: 90_000}, {}}; !slices.Equal(loads, want) {
		t.Errorf("the shards record %+v, want %+v", loads, want)
	}
	for i, shard := range rest.Shards {
		if both := loads[i].Millis + shard.Millis; both < 170_000 || both > 190_000 {
			t.Errorf("shard %d holds %d ms, %d of them plainly: want about half of 360000", i, both, shard.Millis)
		}
	}
	// One shard for a caller that asks for no more, and for a module without
	// a test.
	if numbers, _, rest := dealRest(p, m, tests, 1); len(numbers) != 1 || rest.Recorded != 1 || rest.Shards[0].count() != 27 {
		t.Errorf("in one shard: %v, %d record, %d tests of the rest; want one with all 27", numbers, rest.Recorded, rest.Shards[0].count())
	}
	if numbers, loads, rest := dealRest(testimpact.Plan{Module: "m", Mode: testimpact.ModeEmpty}, nil, nil, 12); len(numbers) != 0 || len(loads) != 0 || rest.Recorded != 0 || len(rest.Shards) != 1 || rest.Shards[0].count() != 0 {
		t.Errorf("a module without a test: shards %v, loads %+v, rest %+v; want no shard, and a rest of one that runs nothing", numbers, loads, rest)
	}
	// A plan of every test records them all.
	full := planOfAll(m, tests)
	if numbers, _, rest := dealRest(full, m, tests, 12); rest.Tests != 0 || rest.Recorded != len(numbers) || len(rest.Shards) != len(numbers) {
		t.Errorf("a plan of every test leaves %d to run plainly in %d shards, %d of which record; want none", rest.Tests, len(numbers), rest.Recorded)
	}
	// One plain test that does not fit beside what a shard records has a
	// shard of its own.
	tight, tests := timed(map[string]float64{"m/a TestOne": 290, "m/b TestTwo": 290, "m/c TestThree": 60})
	two := testimpact.Plan{Module: "m", Mode: testimpact.ModePicked, Tests: 3, PickedMillis: 580_000, Costs: tight.Costs(tests), Picks: []testimpact.Pick{{Package: "m/a", Name: "TestOne", Millis: 290_000}, {Package: "m/b", Name: "TestTwo", Millis: 290_000}}}
	if numbers, _, rest := dealRest(two, tight, tests, 12); len(numbers) != 3 || rest.Recorded != 2 || rest.Shards[2].count() != 1 {
		t.Errorf("two shards of 290 s and a plain test of 15 s: %d shards, %d of which record; want a third for the test", len(numbers), rest.Recorded)
	}
	m, tests = timed(seconds)
	// Picks without a time count ten seconds each, as where they are dealt
	// alone: thirty new tests fill a shard, and the rest goes to another.
	fresh := testimpact.Plan{Module: "m", Mode: testimpact.ModePicked, Tests: 66, Costs: m.Costs(tests)}
	for i := range 30 {
		name := fmt.Sprintf("TestNew%02d", i)
		tests["m/new"] = append(tests["m/new"], name)
		fresh.Picks = append(fresh.Picks, testimpact.Pick{Package: "m/new", Name: name})
	}
	if numbers, _, rest := dealRest(fresh, m, tests, 12); rest.Recorded != 1 || rest.Shards[0].count() != 0 {
		t.Errorf("thirty new tests: %d shards, %d record, the first runs %d tests of the rest beside them; want one that records and does no more", len(numbers), rest.Recorded, rest.Shards[0].count())
	}
}

// goTestRuns says what go test runs of a package that holds the tests, by a
// call's pattern: those whose name -run matches and -skip does not.
func goTestRuns(args []string, held []string) []string {
	keep := func(string) bool { return true }
	for i, arg := range args {
		switch arg {
		case "-run":
			keep = regexp.MustCompile(args[i+1]).MatchString
		case "-skip":
			skip := regexp.MustCompile(args[i+1])
			keep = func(name string) bool { return !skip.MatchString(name) }
		}
	}
	var out []string
	for _, name := range held {
		if keep(name) {
			out = append(out, name)
		}
	}
	return out
}

// The go test calls of all shards of a plan run each test of the rest once,
// no pick, and a test that a package's binary holds and no file declares
// once too, whichever packages share a call.
func TestTheCallsOfTheRestRunEachOfItsTestsOnce(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(5, 6))
	shared, cut := 0, 0
	for round := range 400 {
		m, tests := somePackages(random)
		p := &recordingPlan{Plan: picksOf(random, m, tests)}
		_, _, p.Rest = dealRest(p.Plan, m, tests, 1+random.IntN(12))
		ran := map[string]int{}
		r := &restRun{cfg: fixtureConfig(t), module: "m", plan: p, count: 1}
		play := func(parts []restPart) {
			for _, c := range restCalls(parts, p.known) {
				args, _ := r.args(c)
				if len(c.parts) > 1 && (len(c.run) > 0 || len(c.skip) > 0) {
					shared++
				}
				for _, part := range c.parts {
					if !slices.Contains(args, "./"+strings.TrimPrefix(part.dir, "m/")) {
						t.Fatalf("round %d: the call %q does not name the package %s", round, args, part.dir)
					}
					ends := goTestRuns(args, append(slices.Clone(tests[part.dir]), "TestUndeclared"))
					for _, name := range ends {
						ran[part.dir+" "+name]++
					}
				}
			}
		}
		for shard := range p.Rest.Shards {
			parts := p.restParts(shard, nil)
			for _, part := range parts {
				if !part.others {
					cut++
				}
			}
			play(parts)
		}
		check := func(what string) {
			for dir, names := range tests {
				left := 0
				for _, name := range names {
					want := 1
					if slices.ContainsFunc(p.Picks, func(pick testimpact.Pick) bool { return pick.Package == dir && pick.Name == name }) {
						want = 0
					}
					left += want
					if n := ran[dir+" "+name]; n != want {
						t.Errorf("round %d, %s: %s %s runs %d times, want %d", round, what, dir, name, n, want)
					}
				}
				if n := ran[dir+" TestUndeclared"]; n != min(left, 1) {
					t.Errorf("round %d, %s: a test of %s that no file declares runs %d times, want once where the package runs at all (%d tests of the rest)", round, what, dir, n, left)
				}
			}
		}
		check("by shards")
		// Named packages run whole, whichever shard they are dealt to.
		clear(ran)
		for _, dir := range slices.Sorted(maps.Keys(tests)) {
			play(p.restParts(0, []string{dir}))
		}
		check("by packages")
	}
	if shared == 0 || cut == 0 {
		t.Errorf("%d calls of more than one package have a pattern, %d parts are of a cut package: want some of both", shared, cut)
	}
}

// Packages that name what they run share a call only where the pattern runs
// no other test of either: a pick of one may have the name of a test due in
// the other.
func TestPackagesShareACallOnlyWhereItRunsNoOtherTest(t *testing.T) {
	t.Parallel()
	known := map[string][]string{"m/a": {"TestA", "TestB"}, "m/b": {"TestA", "TestB"}, "m/c": {"TestC"}}
	calls := restCalls([]restPart{{dir: "m/a", due: []string{"TestA", "TestB"}}, {dir: "m/b", due: []string{"TestB"}}, {dir: "m/c", due: []string{"TestC"}}}, func(dir string) []string { return known[dir] })
	var got []string
	for _, c := range calls {
		line := strings.Join(c.run, "|")
		for _, part := range c.parts {
			line += " " + part.dir
		}
		got = append(got, line)
	}
	if want := []string{"TestA|TestB|TestC m/a m/c", "TestB m/b"}; !slices.Equal(got, want) {
		t.Errorf("the calls are %q, want %q: TestA of m/b is not due", got, want)
	}
}

// Linux takes no argument of 128 KiB. A package whose picks do not fit into
// one -skip pattern names what it runs, in as many calls as that takes.
func TestThePatternOfACallFitsIntoAnArgument(t *testing.T) {
	t.Parallel()
	p := &recordingPlan{Plan: testimpact.Plan{Module: "m", Mode: testimpact.ModePicked}, Rest: &restPlan{Shards: []restShard{{Tests: map[string][]string{}}}}}
	long := strings.Repeat("x", 100)
	for i := range 1500 {
		p.Picks = append(p.Picks, testimpact.Pick{Package: "m/a", Name: fmt.Sprintf("TestPicked%s%04d", long, i)})
		p.Rest.Shards[0].Tests["m/a"] = append(p.Rest.Shards[0].Tests["m/a"], fmt.Sprintf("TestLeft%s%04d", long, i))
	}
	r := &restRun{cfg: fixtureConfig(t), module: "m", plan: p, count: 1}
	calls := restCalls(p.restParts(0, nil), p.known)
	ran := map[string]int{}
	for _, c := range calls {
		args, shown := r.args(c)
		for _, arg := range args {
			if len(arg) >= 128<<10 {
				t.Errorf("an argument of %d bytes, which Linux does not take", len(arg))
			}
		}
		if line := strings.Join(shown, " "); len(line) > 2000 || !strings.Contains(line, "more)$") {
			t.Errorf("the log line has %d bytes: %.300s", len(line), line)
		}
		for _, name := range goTestRuns(args, p.known("m/a")) {
			ran[name]++
		}
	}
	if len(calls) < 2 || len(ran) != 1500 {
		t.Errorf("%d calls run %d tests, want more than one call and the 1500 of the rest", len(calls), len(ran))
	}
	for name, n := range ran {
		if n != 1 || !strings.HasPrefix(name, "TestLeft") {
			t.Errorf("%s runs %d times, want each test of the rest once", name, n)
		}
	}
}

// ---- what go test says

// lines is what go test -json prints of one package: each event as
// "<action> [<test>] [<text>]", of the package libs/a.
func wordsOf(t *testing.T, events ...string) *packageState {
	t.Helper()
	s := newTestStream(func(string) (string, bool) { return "libs/a", true }, io.Discard)
	for _, text := range events {
		action, rest, _ := strings.Cut(text, " ")
		e := map[string]any{"Action": action, "Package": "example.com/libs/a"}
		if action == "output" || action == "run" || action == "pause" || action == "cont" || action == "pass" || action == "fail" || action == "skip" {
			name, output, _ := strings.Cut(rest, " ")
			if name != "" && name != "-" {
				e["Test"] = name
			}
			if output != "" {
				e["Output"] = output + "\n"
			}
		}
		if action == "build" {
			e = map[string]any{"Action": "fail", "Package": "example.com/libs/a", "FailedBuild": "example.com/libs/a [example.com/libs/a.test]"}
		}
		data, err := json.Marshal(e)
		if err != nil {
			t.Fatalf("write the event %q: %v", text, err)
		}
		// In two writes, as a pipe may hand it over.
		_, _ = s.Write(data[:len(data)/2])
		_, _ = s.Write(append(data[len(data)/2:], '\n'))
	}
	return s.packages["libs/a"]
}

// How each test due of a package ended, by the events of one go test call.
func TestATestEndsAsGoTestSaysOrAsItsPackageEnded(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		events []string
		// want is how each test ended, "again" for one that is to run again.
		want map[string]string
		why  string
		// whole says that those that failed did with their whole package.
		whole bool
	}{
		{
			name:   "each by its own word",
			events: []string{"run A", "pass A", "run B", "output B no", "fail B", "run C", "skip C", "fail"},
			want:   map[string]string{"A": ranPassed, "B": ranFailed, "C": ranSkipped},
		},
		{
			name:   "a subtest that skipped itself counts for its test",
			events: []string{"run A", "run A/x", "skip A/x", "pass A", "pass"},
			want:   map[string]string{"A": ranSkipped},
		},
		{
			name:   "a subtest that failed fails its test, which says so",
			events: []string{"run A", "run A/x", "fail A/x", "fail A", "fail"},
			want:   map[string]string{"A": ranFailed},
		},
		{
			name:   "a subtest's end is not its test's",
			events: []string{"run A", "run A/x", "pass A/x", "fail"},
			want:   map[string]string{"A": ranFailed},
			why:    "running when the process of its package ended",
		},
		{
			name:   "a failed build fails each",
			events: []string{"start", "build"},
			want:   map[string]string{"A": ranFailed, "B": ranFailed},
			why:    "does not build",
			whole:  true,
		},
		{
			name:   "a process that ends before its first test fails each",
			events: []string{"start", "output - panic: init", "fail"},
			want:   map[string]string{"A": ranFailed, "B": ranFailed},
			why:    "ended before its first test",
			whole:  true,
		},
		{
			name:   "a test that panics takes none with it",
			events: []string{"run A", "pass A", "run B", "output B panic: no", "fail B", "fail"},
			want:   map[string]string{"A": ranPassed, "B": ranFailed, "C": "again"},
		},
		{
			name:   "of those that run side by side the one that says it failed ended the process",
			events: []string{"run A", "pause A", "run B", "pause B", "run C", "pause C", "cont A", "cont B", "fail B", "fail"},
			want:   map[string]string{"A": "again", "B": ranFailed, "C": "again"},
		},
		{
			name:   "where none says it, each that was running failed, and one that waited did not",
			events: []string{"run A", "pause A", "run B", "pause B", "run C", "pause C", "cont A", "cont B", "output B panic: a goroutine", "fail"},
			want:   map[string]string{"A": ranFailed, "B": ranFailed, "C": "again"},
			why:    "running when the process of its package ended",
		},
		{
			name:   "a test that leaves the process failed",
			events: []string{"run A", "pass A", "run B", "fail"},
			want:   map[string]string{"A": ranPassed, "B": ranFailed, "C": "again"},
			why:    "running when the process of its package ended",
		},
		{
			name:   "so does one that started after another had failed: that one did not end the process",
			events: []string{"run A", "fail A", "run B", "output B bye", "fail"},
			want:   map[string]string{"A": ranFailed, "B": ranFailed, "C": "again"},
			why:    "running when the process of its package ended",
		},
		{
			name:   "and one that waited while it failed, and went on",
			events: []string{"run B", "pause B", "run C", "pause C", "run A", "fail A", "cont B", "fail"},
			want:   map[string]string{"A": ranFailed, "B": ranFailed, "C": "again"},
			why:    "running when the process of its package ended",
		},
		{
			name:   "but one that waited too may end the process while another goes on",
			events: []string{"run A", "pause A", "run B", "pause B", "run C", "pause C", "cont A", "cont B", "output B panic: no", "fail B", "cont C", "fail"},
			want:   map[string]string{"A": "again", "B": ranFailed, "C": "again"},
		},
		{
			name:   "a test the binary does not hold did not fail because another one did",
			events: []string{"run A", "fail A", "run B", "pass B", "fail"},
			want:   map[string]string{"A": ranFailed, "B": ranPassed, "Other": "again"},
		},
		{
			name:   "one that is stopped by the time limit failed, though another did before it",
			events: []string{"run A", "fail A", "run B", "output B panic: test timed out after 10m0s", "fail"},
			want:   map[string]string{"A": ranFailed, "B": ranFailed, "C": "again"},
			why:    "passed its time limit",
		},
		{
			name:   "a process that ends while no test runs fails those it had not run",
			events: []string{"run A", "pass A", "fail"},
			want:   map[string]string{"A": ranPassed, "B": ranFailed},
			why:    "no test was running",
			whole:  true,
		},
		{
			name:   "a package that fails after its tests fails each that passed",
			events: []string{"run A", "pass A", "run B", "pass B", "run C", "skip C", "output - leak", "fail"},
			want:   map[string]string{"A": ranFailed, "B": ranFailed, "C": ranSkipped},
			why:    "though none of its tests did",
			whole:  true,
		},
		{
			name:   "but not for a failed test the plan does not name",
			events: []string{"run A", "pass A", "run Unknown", "fail Unknown", "fail"},
			want:   map[string]string{"A": ranPassed},
		},
		{
			name:   "a package that ends well without a test did not run it",
			events: []string{"start", "pass"},
			want:   map[string]string{"A": ranAbsent, "B": ranAbsent},
			why:    "ran no such test",
		},
		{
			name:   "a package without a test file too",
			events: []string{"start", "skip"},
			want:   map[string]string{"A": ranAbsent},
			why:    "ran no such test",
		},
		{
			name:   "a package that says no end keeps what its tests said",
			events: []string{"start", "run A", "pass A", "run B"},
			want:   map[string]string{"A": ranPassed, "B": ranNone, "C": ranNone},
			why:    "gone",
		},
		{
			name: "one that go test says nothing of has no result",
			want: map[string]string{"A": ranNone},
			why:  "gone",
		},
		{
			name:   "with -count the worst run counts",
			events: []string{"run A", "fail A", "run A", "pass A", "fail"},
			want:   map[string]string{"A": ranFailed},
		},
		{
			name:   "and one that passed and ends the process when it runs again failed",
			events: []string{"run A", "pass A", "run A", "fail"},
			want:   map[string]string{"A": ranFailed},
			why:    "running when the process of its package ended",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			done, again := wordsOf(t, c.events...).judge(slices.Sorted(maps.Keys(c.want)), "gone")
			got := map[string]string{}
			why := ""
			for name, r := range done {
				got[name] = r.Ended
				if r.Why != "" {
					why = r.Why
				}
				if r.Package != (c.whole && r.Ended == ranFailed) {
					t.Errorf("%s failed with its whole package: %v, want %v", name, r.Package, !r.Package)
				}
			}
			for _, name := range again {
				if ended, ok := got[name]; ok {
					t.Errorf("%s ended (%s) and runs again", name, ended)
				}
				got[name] = "again"
			}
			if !maps.Equal(got, c.want) {
				t.Errorf("the tests ended as %v, want %v", got, c.want)
			}
			if (c.why == "") != (why == "") || !strings.Contains(why, c.why) {
				t.Errorf("why = %q, want the words %q", why, c.why)
			}
		})
	}
}

// The time of a go test call is dealt over its tests whole: what the builds
// took in equal parts to the packages, and of packages that ran side by side
// no more than the call took.
func TestTheTimeOfACallIsDealtOverItsTests(t *testing.T) {
	t.Parallel()
	s := newTestStream(func(path string) (string, bool) { return path, true }, io.Discard)
	for _, line := range []string{
		`{"Action":"run","Package":"a","Test":"TestOne"}`, `{"Action":"pass","Package":"a","Test":"TestOne","Elapsed":2.999}`,
		`{"Action":"run","Package":"a","Test":"TestTwo"}`, `{"Action":"pass","Package":"a","Test":"TestTwo","Elapsed":0.999}`,
		`{"Action":"pass","Package":"a","Elapsed":4}`,
		`{"Action":"run","Package":"b","Test":"TestThree"}`, `{"Action":"pass","Package":"b","Test":"TestThree","Elapsed":0}`,
		`{"Action":"pass","Package":"b","Elapsed":1}`,
		`{"Action":"fail","Package":"c","Elapsed":0,"FailedBuild":"c"}`,
	} {
		_, _ = s.Write([]byte(line + "\n"))
	}
	// 5 s of tests and 6 s of builds.
	if got, want := s.times(11_000), map[string]int64{"a TestOne": 5250, "a TestTwo": 1750, "b TestThree": 4000}; !maps.Equal(got, want) {
		t.Errorf("of 11 s the tests are dealt %v, want %v", got, want)
	}
	if got, want := s.times(2500), map[string]int64{"a TestOne": 1500, "a TestTwo": 500, "b TestThree": 500}; !maps.Equal(got, want) {
		t.Errorf("of 2.5 s the tests are dealt %v, want %v", got, want)
	}
}

// What go itself prints beside the events reaches the log, and a last line
// without its newline is read.
func TestALineThatIsNoEventReachesTheLog(t *testing.T) {
	t.Parallel()
	var log bytes.Buffer
	s := newTestStream(func(string) (string, bool) { return "libs/a", true }, &log)
	_, _ = s.Write([]byte("go: downloading example.com/x v1.0.0\n{\"not\": \"an event\"}\n{\"Action\":\"pass\",\"Package\":\"example.com/libs/a\"}"))
	if s.packages["libs/a"] != nil {
		t.Error("a line without its end was read already")
	}
	s.end()
	if want := "go: downloading example.com/x v1.0.0\n{\"not\": \"an event\"}\n"; log.String() != want {
		t.Errorf("the log = %q, want %q", log.String(), want)
	}
	if p := s.packages["libs/a"]; p == nil || p.ended != "pass" {
		t.Errorf("the package's end was not read: %+v", p)
	}
}

// ---- the command

// restPrograms answer git and go test -json for the tests of run -rest: a
// package's tests end as ends says, by "<package> <test>" (passes where it
// says nothing), and die names the tests that end their package's process.
type restPrograms struct {
	head  string
	cfg   *testimpact.Config
	held  map[string][]string
	ends  map[string]string
	die   map[string]bool
	says  map[string]string
	calls [][]string
	dirs  []string
	// broken is what go says on its error output before it fails without an
	// event, and fails what it says there before it fails though each package
	// ended well; mute is a package it says no word of; stop is called when go
	// test starts.
	broken string
	fails  string
	mute   string
	stop   func()
	clock  *clock.Fake
}

func (r *restPrograms) output(context.Context, string, bool, string, ...string) ([]byte, error) {
	return []byte(r.head + "\n"), nil
}

func (r *restPrograms) blob(context.Context, string, string, string) ([]byte, error) { return nil, nil }

func (r *restPrograms) stream(ctx context.Context, dir string, stdout, stderr io.Writer, name string, args ...string) error {
	r.calls, r.dirs = append(r.calls, append([]string{name}, args...)), append(r.dirs, dir)
	refused := fail.New(codeProgram, "exit status 1")
	if r.clock != nil {
		r.clock.Advance(10 * time.Second)
	}
	if r.stop != nil {
		r.stop()
		return ctx.Err()
	}
	if r.broken != "" {
		_, _ = io.WriteString(stderr, r.broken+"\n")
		return refused
	}
	event := func(e map[string]any) {
		data, _ := json.Marshal(e)
		_, _ = stdout.Write(append(data, '\n'))
	}
	var failed error
	for _, arg := range args {
		rel, isPackage := strings.CutPrefix(arg, "./")
		if !isPackage {
			continue
		}
		pkg := strings.TrimSuffix("libs/"+rel, "/")
		if pkg == r.mute {
			continue
		}
		path := r.cfg.ModulePrefix + pkg
		end := "pass"
		for _, test := range goTestRuns(args, r.held[pkg]) {
			event(map[string]any{"Action": "run", "Package": path, "Test": test})
			id := pkg + " " + test
			if text := r.says[id]; text != "" {
				event(map[string]any{"Action": "output", "Package": path, "Test": test, "Output": text + "\n"})
			}
			if r.die[id] {
				end = "fail"
				break
			}
			ended := r.ends[id]
			if ended == "" {
				ended = "pass"
			}
			if ended == "fail" {
				end = "fail"
			}
			event(map[string]any{"Action": ended, "Package": path, "Test": test, "Elapsed": 1})
		}
		event(map[string]any{"Action": end, "Package": path, "Elapsed": 1})
		if end == "fail" {
			failed = refused
		}
	}
	if r.fails != "" {
		_, _ = io.WriteString(stderr, r.fails+"\n")
		return refused
	}
	return failed
}

// restConfig is the config file of a restWorld.
const restConfig = ".testimpact.yaml"

// restWorld is a workspace of the module libs with a plan and the programs
// that run its rest.
type restWorld struct {
	t          *testing.T
	root, plan string
	programs   *restPrograms
	env        map[string]string
	out        string
}

// newRestWorld writes a plan of libs whose rest is dealt over the shards
// given, each the tests of its packages, and whose picks are given too.
func newRestWorld(t *testing.T, picks map[string][]string, shards ...map[string][]string) *restWorld {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"go.work": "go 1.27\n\nuse ./libs\n", "libs/go.mod": "module " + fixturePrefix + "libs\n\ngo 1.27\n",
		restConfig: "version: 1\nmodule:\n  prefix: " + fixturePrefix + "\nvariants:\n  - name: proxy\n    tags: [viaproxy]\n    env: [PROXY_URL]\nbuild: {constraints: all, tags: [plain]}\n",
	}
	for name, body := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatalf("write the workspace: %v", err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatalf("write the workspace: %v", err)
		}
	}
	p := recordingPlan{Plan: testimpact.Plan{Module: "libs", Mode: testimpact.ModePicked, MapCommit: firstCommit}, Rest: &restPlan{Recorded: 1}}
	held := map[string][]string{}
	for _, dir := range slices.Sorted(maps.Keys(picks)) {
		for _, name := range picks[dir] {
			p.Picks = append(p.Picks, testimpact.Pick{Package: dir, Name: name, Reason: "a reason"})
			held[dir] = append(held[dir], name)
		}
	}
	for _, tests := range shards {
		p.Rest.Shards = append(p.Rest.Shards, restShard{Tests: tests})
		for dir, names := range tests {
			held[dir] = append(held[dir], names...)
			p.Rest.Tests += len(names)
		}
	}
	for dir := range held {
		slices.Sort(held[dir])
	}
	w := &restWorld{t: t, root: root, plan: filepath.Join(root, "plan.json"), out: filepath.Join(t.TempDir(), "ran.json.gz"), env: map[string]string{}}
	w.programs = &restPrograms{head: secondCommit, cfg: loadConfig(t, filepath.Join(root, restConfig)), held: held, ends: map[string]string{}, die: map[string]bool{}, says: map[string]string{}}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if err := os.WriteFile(w.plan, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	return w
}

func (w *restWorld) run(ctx context.Context, args ...string) (*ranFile, string, error) {
	w.t.Helper()
	w.programs.clock = clock.NewFake(theDay)
	var printed bytes.Buffer
	err := command(ctx, append([]string{"run", "-rest", "-root", w.root, "-config", filepath.Join(w.root, restConfig), "-plan", w.plan, "-out", w.out}, args...),
		world{getenv: func(name string) string { return w.env[name] }, programs: w.programs, clock: w.programs.clock}, &printed, &printed)
	data, readErr := os.ReadFile(w.out)
	if readErr != nil {
		return nil, printed.String(), err
	}
	ran, ok, readErr := readRan(data, w.out)
	if !ok || readErr != nil {
		w.t.Fatalf("the file run -rest wrote does not read: %v", readErr)
	}
	return ran, printed.String(), err
}

func endsOf(ran *ranFile) map[string]string {
	ends := map[string]string{}
	for _, t := range ran.Tests {
		ends[t.ID] = t.Ended
	}
	return ends
}

// run -rest runs its shard's tests as the gate does: packages in one call
// where one pattern fits them, no pick and no test of another shard, with
// the config's tags, never from go's cache. The file says how each ended,
// and a failed test fails the command.
func TestRunRestRunsItsShardWithGoTest(t *testing.T) {
	t.Parallel()
	w := newRestWorld(t, map[string][]string{"libs/a": {"TestPicked"}, "libs/c": {"TestLeft"}},
		map[string][]string{"libs/a": {"TestA", "TestB"}, "libs/b": {"TestLeft"}, "libs/c": {"TestC"}},
		map[string][]string{"libs/a": {"TestFar"}, "libs": {"TestTop"}})
	w.programs.ends["libs/a TestB"], w.programs.ends["libs/b TestLeft"] = "fail", "skip"
	w.programs.says["libs/a TestB"] = "    b_test.go:7: not B"
	ran, printed, err := w.run(t.Context(), "-shard", "0/2")
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "1 of 4 tests failed when they ran plainly: libs/a TestB") {
		t.Errorf("run -rest: %v, want it to fail for TestB", err)
	}
	// libs/c leaves out TestLeft, which libs/b runs: they share no call.
	want := []string{
		"go test -json -count=1 -tags=plain -timeout=10m0s -skip ^(TestFar|TestPicked)$ ./a ./b",
		"go test -json -count=1 -tags=plain -timeout=10m0s -skip ^(TestLeft)$ ./c",
	}
	var got []string
	for i, call := range w.programs.calls {
		got = append(got, strings.Join(call, " "))
		if w.programs.dirs[i] != filepath.Join(w.root, "libs") {
			t.Errorf("go test ran in %s, want in the module", w.programs.dirs[i])
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("run -rest started\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if ends := endsOf(ran); !maps.Equal(ends, map[string]string{"libs/a TestA": ranPassed, "libs/a TestB": ranFailed, "libs/b TestLeft": ranSkipped, "libs/c TestC": ranPassed}) {
		t.Errorf("the tests ended as %v", ends)
	}
	if ran.Commit != secondCommit || ran.Module != "libs" || ran.Shard != "0/2" || ran.Variant != "" {
		t.Errorf("the file is of %s at %s, shard %q, variant %q", ran.Module, ran.Commit, ran.Shard, ran.Variant)
	}
	for _, r := range ran.Tests {
		if r.ID == "libs/a TestB" && !slices.Equal(r.Skip, []string{"TestFar", "TestPicked"}) {
			t.Errorf("TestB failed beside -skip %q, want what its package left out", r.Skip)
		}
		if r.Ended == ranPassed && r.Millis <= 0 {
			t.Errorf("%s has no time", r.ID)
		}
	}
	for _, words := range []string{"libs/a TestB failed in a plain run:\n    b_test.go:7: not B", "4 tests of the rest, of shard 0/2, ran plainly in 20 s and 2 go test calls: 2 passed, 1 failed, 1 skipped themselves, 0 did not run"} {
		if !strings.Contains(printed, words) {
			t.Errorf("run -rest printed\n%s\nwant the words %q", printed, words)
		}
	}
	// The other shard's part of libs/a names what it runs.
	w.programs.calls = nil
	if ran, _, err = w.run(t.Context(), "-shard", "1/2"); err != nil {
		t.Errorf("run -rest -shard 1/2: %v", err)
	}
	if got := strings.Join(w.programs.calls[0], " ") + "\n" + strings.Join(w.programs.calls[1], " "); got != "go test -json -count=1 -tags=plain -timeout=10m0s ./\ngo test -json -count=1 -tags=plain -timeout=10m0s -run ^(TestFar)$ ./a" {
		t.Errorf("shard 1 started\n%s", got)
	}
	if ends := endsOf(ran); !maps.Equal(ends, map[string]string{"libs/a TestFar": ranPassed, "libs TestTop": ranPassed}) {
		t.Errorf("shard 1's tests ended as %v", ends)
	}
}

// Tests that end their process one after the other cost one run each, and
// every test after them still has its result.
func TestRunRestRunsAgainWhatATestTookWithIt(t *testing.T) {
	t.Parallel()
	w := newRestWorld(t, nil, map[string][]string{"libs/a": {"TestA", "TestB", "TestC", "TestD", "TestE"}, "libs/b": {"TestB"}})
	w.programs.die["libs/a TestB"], w.programs.die["libs/a TestD"] = true, true
	ran, printed, err := w.run(t.Context())
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "2 of 6 tests failed") {
		t.Errorf("run -rest: %v, want two failed tests", err)
	}
	want := map[string]string{"libs/a TestA": ranPassed, "libs/a TestB": ranFailed, "libs/a TestC": ranPassed, "libs/a TestD": ranFailed, "libs/a TestE": ranPassed, "libs/b TestB": ranPassed}
	if ends := endsOf(ran); !maps.Equal(ends, want) {
		t.Errorf("the tests ended as %v, want %v", ends, want)
	}
	var patterns []string
	for _, call := range w.programs.calls {
		patterns = append(patterns, strings.Join(call[6:], " "))
	}
	if want := []string{"./a ./b", "-run ^(TestC|TestD|TestE)$ ./a", "-run ^(TestE)$ ./a"}; !slices.Equal(patterns, want) {
		t.Errorf("go test ran %q, want %q", patterns, want)
	}
	if !strings.Contains(printed, "its process ended before 3 others, which run again") {
		t.Errorf("run -rest printed\n%s", printed)
	}
	// A test that ran alone when it failed says so: its run again needs no
	// other beside it.
	for _, r := range ran.Tests {
		if r.ID == "libs/a TestD" && !slices.Equal(r.Run, []string{"TestC", "TestD", "TestE"}) {
			t.Errorf("TestD failed beside -run %q", r.Run)
		}
	}
}

// A test that no test file declares, and that the binary holds all the same,
// is judged as the others are: also where it ends the process after all of
// them, or waits for its turn when another one does.
func TestATestTheTreeDoesNotDeclareIsJudgedToo(t *testing.T) {
	t.Parallel()
	w := newRestWorld(t, nil, map[string][]string{"libs/a": {"TestA"}})
	w.programs.held["libs/a"] = []string{"TestA", "TestMade"}
	w.programs.die["libs/a TestMade"] = true
	ran, _, err := w.run(t.Context())
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "libs/a TestMade") {
		t.Errorf("run -rest: %v, want it to fail for the test that ended the process", err)
	}
	if ends := endsOf(ran); !maps.Equal(ends, map[string]string{"libs/a TestA": ranPassed, "libs/a TestMade": ranFailed}) {
		t.Errorf("the tests ended as %v", ends)
	}
}

// Where go test fails and says of no package and no test that it did, no
// test of the call counts as passed.
func TestAFailureThatNamesNothingLeavesNoTestPassed(t *testing.T) {
	t.Parallel()
	w := newRestWorld(t, nil, map[string][]string{"libs/a": {"TestA"}, "libs/b": {"TestB"}})
	w.programs.fails = "go: writing the cache: no space left on device"
	ran, _, err := w.run(t.Context())
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "2 of 2 tests have no result: go test failed and names no test or package that did: go: writing the cache") {
		t.Errorf("run -rest: %v, want it to fail for go test itself", err)
	}
	if ends := endsOf(ran); !maps.Equal(ends, map[string]string{"libs/a TestA": ranNone, "libs/b TestB": ranNone}) {
		t.Errorf("the tests ended as %v, want none with a result", ends)
	}
	// It says no word of one package: that is what it failed for, and the
	// other package's word counts.
	w.programs.mute = "libs/b"
	ran, _, err = w.run(t.Context())
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "1 of 2 tests have no result: go test ended without a word of its package: go: writing the cache") {
		t.Errorf("run -rest: %v, want it to fail for the package without a word", err)
	}
	if ends := endsOf(ran); !maps.Equal(ends, map[string]string{"libs/a TestA": ranPassed, "libs/b TestB": ranNone}) {
		t.Errorf("the tests ended as %v, want TestB alone without a result", ends)
	}
}

// A package whose tests end their process again and again is given up after
// restRounds: those left have no result, and none is said to have passed.
func TestRunRestGivesUpOnAPackageThatKeepsEnding(t *testing.T) {
	t.Parallel()
	var tests []string
	for i := range restRounds + 5 {
		tests = append(tests, fmt.Sprintf("Test%02d", i))
	}
	w := newRestWorld(t, nil, map[string][]string{"libs/a": tests})
	for _, name := range tests {
		w.programs.die["libs/a "+name] = true
	}
	ran, _, err := w.run(t.Context())
	if !fail.Has(err, codeFailed) || len(w.programs.calls) != restRounds {
		t.Errorf("run -rest: %v after %d calls, want it to fail after %d", err, len(w.programs.calls), restRounds)
	}
	count := map[string]int{}
	for _, ended := range endsOf(ran) {
		count[ended]++
	}
	if !maps.Equal(count, map[string]int{ranFailed: restRounds, ranNone: 5}) {
		t.Errorf("the tests ended as %v, want %d failed and 5 without a result", count, restRounds)
	}
}

// Where go test does not start, or the run is stopped, the file still says
// which tests have no result, and the command fails.
func TestRunRestSaysWhatDidNotRun(t *testing.T) {
	t.Parallel()
	w := newRestWorld(t, map[string][]string{"libs/a": {"TestLeft"}}, map[string][]string{"libs/a": {"TestA"}, "libs/b": {"TestLeft"}})
	w.programs.broken = "go: updates to go.mod needed"
	ran, _, err := w.run(t.Context())
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "2 of 2 tests have no result: go test ended without a word of its package: go: updates to go.mod needed") {
		t.Errorf("run -rest where go does not start: %v", err)
	}
	if ends := endsOf(ran); !maps.Equal(ends, map[string]string{"libs/a TestA": ranNone, "libs/b TestLeft": ranNone}) {
		t.Errorf("the tests ended as %v, want none with a result", ends)
	}
	ctx, cancel := context.WithCancel(t.Context())
	w.programs.broken, w.programs.stop, w.programs.calls = "", cancel, nil
	ran, _, err = w.run(ctx)
	if !fail.Has(err, codeProgram) || len(w.programs.calls) != 1 {
		t.Errorf("run -rest that is stopped: %v after %d calls, want it to end with the first", err, len(w.programs.calls))
	}
	whys := map[string]string{}
	for _, r := range ran.Tests {
		whys[r.ID] = r.Ended + ": " + r.Why
	}
	if want := map[string]string{"libs/a TestA": "none: the run was stopped before its package ended", "libs/b TestLeft": "none: the run was stopped before it ran"}; !maps.Equal(whys, want) {
		t.Errorf("the tests of a stopped run ended as %q, want %q", whys, want)
	}
}

// Packages named run whole, in the pass of a variant with its tags, and a
// package may be picked whole.
func TestRunRestOfNamedPackagesInAVariant(t *testing.T) {
	t.Parallel()
	w := newRestWorld(t, map[string][]string{"libs/a": {"TestPicked"}, "libs/all": {"TestAll"}},
		map[string][]string{"libs/a": {"TestA"}}, map[string][]string{"libs/a": {"TestFar"}, "libs/b": {"TestB"}})
	w.programs.held["libs/a"] = append(w.programs.held["libs/a"], "TestUndeclared")
	w.programs.ends["libs/a TestUndeclared"] = "fail"
	if _, _, err := w.run(t.Context(), "-packages", "libs/a,libs/all", "-variant", "proxy"); !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), "PROXY_URL is not set") {
		t.Errorf("run -rest of a variant without its environment: %v, want a refusal", err)
	}
	w.env["PROXY_URL"], w.env["GOFLAGS"] = "somewhere", "-p=1 -timeout=20m"
	ran, _, err := w.run(t.Context(), "-packages", "libs/a,libs/all", "-variant", "proxy", "-count", "2")
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "libs/a TestUndeclared") {
		t.Errorf("run -rest: %v, want it to fail for the test no file declares", err)
	}
	if got := strings.Join(w.programs.calls[0], " "); len(w.programs.calls) != 1 || got != "go test -json -count=2 -tags=plain,viaproxy -skip ^(TestPicked)$ ./a" {
		t.Errorf("run -rest started %q", got)
	}
	if ends := endsOf(ran); ran.Variant != "proxy" || ran.Shard != "" || !maps.Equal(ends, map[string]string{"libs/a TestA": ranPassed, "libs/a TestFar": ranPassed, "libs/a TestUndeclared": ranFailed}) {
		t.Errorf("the tests of the variant %q, shard %q, ended as %v", ran.Variant, ran.Shard, ends)
	}
	// Nothing of a package that is picked whole is left.
	w.programs.calls = nil
	if ran, printed, err := w.run(t.Context(), "-packages", "libs/all"); err != nil || len(ran.Tests) != 0 || len(w.programs.calls) != 0 || !strings.Contains(printed, "no test of the packages named is left to run plainly") {
		t.Errorf("run -rest of a package that is recorded whole: %v, %+v, started %q, printed %q", err, ran, w.programs.calls, printed)
	}
}

// A config need not name the module prefix: run -rest derives it from go.work,
// as plan does, for go test names a package by its import path. Where none can
// be derived nothing runs.
func TestRunRestDerivesTheModulePrefix(t *testing.T) {
	t.Parallel()
	w := newRestWorld(t, nil, map[string][]string{"libs/a": {"TestA", "TestB"}})
	write := func(file, body string) {
		if err := os.WriteFile(filepath.Join(w.root, file), []byte(body), 0o600); err != nil {
			t.Fatalf("write the workspace: %v", err)
		}
	}
	write(restConfig, "version: 1\n")
	w.programs.ends["libs/a TestB"] = "fail"
	ran, printed, err := w.run(t.Context())
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "1 of 2 tests failed when they ran plainly: libs/a TestB") {
		t.Errorf("run -rest without module.prefix: %v, want it to fail for TestB alone\n%s", err, printed)
	}
	if ends := endsOf(ran); !maps.Equal(ends, map[string]string{"libs/a TestA": ranPassed, "libs/a TestB": ranFailed}) {
		t.Errorf("the tests ended as %v", ends)
	}
	write("libs/go.mod", "module example.com/elsewhere\n\ngo 1.27\n")
	w.programs.calls = nil
	if _, _, err := w.run(t.Context()); !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), "no module prefix fits") || len(w.programs.calls) != 0 {
		t.Errorf("run -rest of a module that has no prefix: %v after the calls %q, want a refusal", err, w.programs.calls)
	}
}

// Nothing to run is said, and written to a file, where the plan says so.
// Where the plan says nothing of a rest, or something that cannot be, the
// command refuses: a job that ran nothing must not look like one that had
// nothing to run.
func TestRunRestRefusesWhatSaysNoRest(t *testing.T) {
	t.Parallel()
	w := newRestWorld(t, map[string][]string{"libs/a": {"TestPicked"}}, map[string][]string{})
	ran, printed, err := w.run(t.Context(), "-shard", "0/1")
	if err != nil || ran == nil || len(ran.Tests) != 0 || ran.Shard != "0/1" || len(w.programs.calls) != 0 || !strings.Contains(printed, "no test of shard 0/1 is left to run plainly") {
		t.Errorf("run -rest of an empty rest: %v, %+v, printed %q", err, ran, printed)
	}
	written := mustRead(t, w.plan)
	for _, c := range []struct {
		name, plan string
		args       []string
		words      string
	}{
		{name: "a plan without a rest", plan: `{"module": "libs", "mode": "picked"}`, words: "the plan was not made with -rest"},
		{name: "another number of shards", args: []string{"-shard", "0/3"}, words: "the plan deals the rest over 1 shards"},
		{name: "no shard", args: []string{"-shard", "1/1"}, words: "-shard k/n with 0 <= k < n"},
		{name: "no file", args: []string{"-out", ""}, words: "run -rest takes -out <file>"},
		{name: "a package without a test", args: []string{"-packages", "libs/typo"}, words: `names "libs/typo", a package the plan knows no test of`},
		{name: "a module that is none", plan: `{"module": "elsewhere", "mode": "empty", "rest": {"shards": [{}]}}`, words: `"elsewhere" is no module of go.work`},
		{name: "a package outside the module", plan: `{"module": "libs", "mode": "empty", "rest": {"shards": [{"tests": {"libsother": ["TestA"]}}]}}`, words: "is not under its module"},
		{name: "a package above it", plan: `{"module": "libs", "mode": "empty", "rest": {"shards": [{"tests": {"libs/../x": ["TestA"]}}]}}`, words: "is not under its module"},
		{name: "a pick that is none", plan: `{"module": "libs", "mode": "picked", "picks": [{"Package": "libs/a", "Name": ".*"}], "rest": {"shards": [{"tests": {"libs/a": ["TestA"]}}]}}`, words: "no test function has such a name"},
		{name: "a name that is no test's", plan: `{"module": "libs", "mode": "empty", "rest": {"shards": [{"tests": {"libs/a": ["TestA)|(.*"]}}]}}`, words: "no test function has such a name"},
	} {
		plan := written
		if c.plan != "" {
			plan = []byte(c.plan)
		}
		if err := os.WriteFile(w.plan, plan, 0o600); err != nil {
			t.Fatalf("write the plan: %v", err)
		}
		_, _, err := w.run(t.Context(), c.args...)
		if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.words) || len(w.programs.calls) != 0 {
			t.Errorf("%s: %v after the calls %q, want a refusal with the words %q", c.name, err, w.programs.calls, c.words)
		}
	}
	// The flags of -rest are of no other run.
	if err := command(t.Context(), []string{"run", "-root", w.root, "-plan", w.plan, "-shard", "0/2"}, world{getenv: func(string) string { return "" }}, io.Discard, io.Discard); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("run -shard without -rest: %v, want a refusal", err)
	}
}

// With -n the calls are printed whole, and nothing runs or is written.
func TestRunRestDryRun(t *testing.T) {
	t.Parallel()
	w := newRestWorld(t, map[string][]string{"libs/a": {"TestPicked"}}, map[string][]string{"libs/a": {"TestA"}})
	if ran, printed, err := w.run(t.Context(), "-n"); err != nil || ran != nil || len(w.programs.calls) != 0 || !strings.Contains(printed, "go test -json -count=1 -tags=plain -timeout=10m0s -skip '^(TestPicked)$' ./a\n") {
		t.Errorf("run -rest -n: %v, wrote %+v, started %q, printed %q", err, ran, w.programs.calls, printed)
	}
}

// A package whose tests are taken to take long is given time for them.
func TestTheTimeLimitOfACallFollowsItsLongestPackage(t *testing.T) {
	t.Parallel()
	p := &recordingPlan{Plan: testimpact.Plan{Module: "m", Costs: map[string]testimpact.Cost{"m/a TestLong": {Millis: 1_200_000}, "m/a TestMore": {PlainMillis: 60_000}, "m/b TestB": {PlainMillis: 200_000}}}}
	r := &restRun{cfg: fixtureConfig(t), module: "m", plan: p, count: 1}
	call := restCall{parts: []restPart{{dir: "m/a", due: []string{"TestLong", "TestMore"}}, {dir: "m/b", due: []string{"TestB"}}}}
	if got := r.timeout(call); got != 30*time.Minute {
		t.Errorf("a package of 360 s is given %s, want 30m, five times that", got)
	}
	call.parts = call.parts[1:]
	if got := r.timeout(call); got != 1000*time.Second {
		t.Errorf("one of 200 s is given %s, want 16m40s", got)
	}
	call.parts[0].due = nil
	if got := r.timeout(call); got != 10*time.Minute {
		t.Errorf("one of no known time is given %s, want go test's own 10m", got)
	}
}
