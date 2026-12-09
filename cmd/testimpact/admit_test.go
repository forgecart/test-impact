// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"slices"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// mib is a mebibyte in the unit the budget counts in.
const mib = 1024

// A test starts beside others only while a lane, the files it may be
// handed, the processors and the memory hold it, and no task waits long
// for either; where none runs it starts whatever it needs.
func TestATestStartsBesideOthersOnlyWhileTheBudgetHoldsIt(t *testing.T) {
	t.Parallel()
	now := theDay
	container := limits{Cores: 4, MemoryKiB: 4096 * mib}
	calm := usage{Memory: true, FreeKiB: 3072 * mib}
	small := need{memKiB: 200 * mib, cores: 0.5}
	run := func(n need, grownMiB int64) runner {
		return runner{need: n, grownKiB: grownMiB * mib, started: now.Add(-time.Minute)}
	}
	of := func(n need, count int) []runner {
		running := make([]runner, count)
		for i := range running {
			running[i] = run(n, 200)
		}
		return running
	}
	with := func(change func(*usage)) usage {
		u := calm
		change(&u)
		return u
	}
	cases := []struct {
		name    string
		l       limits
		u       usage
		have    bool
		st      poolState
		running []runner
		next    need
		want    bool
		why     string
	}{
		{
			"no test runs: anything starts", container, with(func(u *usage) { u.FreeKiB = 0; u.MemStall = 99; u.CPUStall = 99 }), true,
			poolState{lanes: 1},
			nil,
			need{memKiB: 100 * 1024 * mib, cores: 64, reads: 5000, alone: true, unsure: true},
			true, "",
		},
		{
			"a test that runs alone waits for the others to end", container, calm, true,
			poolState{lanes: 8},
			of(small, 1),
			need{memKiB: mib, cores: 0.1, alone: true},
			false, "it runs alone",
		},
		{
			"no test starts beside one that runs alone", container, calm, true,
			poolState{lanes: 8},
			[]runner{run(need{memKiB: mib, cores: 0.1, alone: true}, 1)},
			small, false, "a test that runs alone is running",
		},
		{
			"every lane is taken", container, calm, true,
			poolState{lanes: 2},
			of(small, 2), small, false, "every lane is taken",
		},
		{
			"a lane is free", container, calm, true,
			poolState{lanes: 3},
			of(small, 2), small, true, "",
		},

		{
			"the tests together open as many files as one may be handed", container, calm, true,
			poolState{lanes: 8},
			[]runner{run(need{memKiB: mib, cores: 0.1, reads: 40}, 1)},
			need{memKiB: mib, cores: 0.1, reads: 24},
			true, "",
		},
		{
			"the tests together open one file more", container, calm, true,
			poolState{lanes: 8},
			[]runner{run(need{memKiB: mib, cores: 0.1, reads: 40}, 1)},
			need{memKiB: mib, cores: 0.1, reads: 25},
			false,
			"the tests would open more files between them than one may be handed of the others",
		},

		{
			"the processors hold one more: four of four and a half", container, calm, true,
			poolState{lanes: 8},
			of(need{memKiB: mib, cores: 1}, 3),
			need{memKiB: mib, cores: 1},
			true, "",
		},
		{
			"the processors are taken by what the tests are taken to need", container, calm, true,
			poolState{lanes: 8},
			of(need{memKiB: mib, cores: 1}, 4),
			need{memKiB: mib, cores: 1},
			false, "the processors are taken",
		},
		{
			"the processors are taken by what the container used lately", container, calm, true,
			poolState{lanes: 8, liveCores: 3.6},
			of(need{memKiB: mib, cores: 0.5}, 1),
			need{memKiB: mib, cores: 1},
			false, "the processors are taken",
		},
		{
			"what the container used lately leaves room for a light test", container, calm, true,
			poolState{lanes: 8, liveCores: 3.6},
			of(need{memKiB: mib, cores: 0.5}, 1),
			need{memKiB: mib, cores: 0.5},
			true, "",
		},
		{
			"a test that started a moment ago is not in what the container used lately", container, calm, true,
			poolState{lanes: 8, liveCores: 3.0},
			[]runner{run(need{memKiB: mib, cores: 0.25}, 1), {need: need{memKiB: mib, cores: 1.25}, started: now.Add(-999 * time.Millisecond)}},
			need{memKiB: mib, cores: 0.5},
			false, "the processors are taken",
		},
		{
			"a test that started a second ago is in what the container used lately", container, calm, true,
			poolState{lanes: 8, liveCores: 3.0},
			[]runner{run(need{memKiB: mib, cores: 0.25}, 1), {need: need{memKiB: mib, cores: 1.25}, grownKiB: mib, started: now.Add(-time.Second)}},
			need{memKiB: mib, cores: 0.5},
			true, "",
		},
		{
			"a container that used fifteen sixteenths of its processors is busy, however light the next test", container, calm, true,
			poolState{lanes: 8, liveCores: 3.75},
			of(need{memKiB: mib, cores: 0.1}, 1),
			need{memKiB: mib, cores: 0.1},
			false, "the processors are busy",
		},
		{
			"a container just under fifteen sixteenths of its processors is not busy", container, calm, true,
			poolState{lanes: 8, liveCores: 3.74},
			of(need{memKiB: mib, cores: 0.1}, 1),
			need{memKiB: mib, cores: 0.1},
			true, "",
		},
		{
			"tasks wait for memory where no limit is known",
			limits{Cores: 16},
			usage{MemStall: 10, CPUStall: -1},
			true,
			poolState{lanes: 16},
			of(small, 1), small, false, "tasks wait for memory",
		},
		{
			"no limit is known and no task waits for memory",
			limits{Cores: 16},
			usage{MemStall: 9.9, CPUStall: -1},
			true,
			poolState{lanes: 16},
			of(small, 1), small, true, "",
		},
		{
			"tasks wait for a processor", container, with(func(u *usage) { u.CPUStall = 75 }), true,
			poolState{lanes: 8},
			of(small, 1), small, false, "tasks wait for a processor",
		},
		{
			"tasks wait a little for a processor", container, with(func(u *usage) { u.CPUStall = 74.9 }), true,
			poolState{lanes: 8},
			of(small, 1), small, true, "",
		},
		{
			"the wait for a processor cannot be read", container, with(func(u *usage) { u.CPUStall = 99 }), false,
			poolState{lanes: 8},
			of(small, 1), small, true, "",
		},

		// 200 MiB and the reserve of 512 MiB are 712 MiB.
		{
			"the memory that is free holds the test and the reserve", container, with(func(u *usage) { u.FreeKiB = 712 * mib }), true,
			poolState{lanes: 8},
			of(small, 1), small, true, "",
		},
		{
			"the memory that is free is one mebibyte short", container, with(func(u *usage) { u.FreeKiB = 711 * mib }), true,
			poolState{lanes: 8},
			of(small, 1), small, false, "the memory is taken",
		},
		// 3072 MiB free; four tests taken to need 600 MiB hold 50 MiB each,
		// so 2200 MiB are yet to be taken: 872 MiB are left, and 400 MiB
		// with the reserve are 912 MiB.
		{
			"tests that started a moment ago have yet to grow", container, calm, true,
			poolState{lanes: 8},
			[]runner{run(need{memKiB: 600 * mib, cores: 0.5}, 50), run(need{memKiB: 600 * mib, cores: 0.5}, 50), run(need{memKiB: 600 * mib, cores: 0.5}, 50), run(need{memKiB: 600 * mib, cores: 0.5}, 50)},
			need{memKiB: 400 * mib, cores: 0.5},
			false, "the memory is taken",
		},
		// Grown to 100 MiB each, 2000 MiB are yet to be taken: 1072 MiB left.
		{
			"tests that have grown leave what they were taken to need", container, calm, true,
			poolState{lanes: 8},
			[]runner{run(need{memKiB: 600 * mib, cores: 0.5}, 100), run(need{memKiB: 600 * mib, cores: 0.5}, 100), run(need{memKiB: 600 * mib, cores: 0.5}, 100), run(need{memKiB: 600 * mib, cores: 0.5}, 100)},
			need{memKiB: 400 * mib, cores: 0.5},
			true, "",
		},
		{
			"a test grown past what it was taken to need has nothing left to take", container, with(func(u *usage) { u.FreeKiB = 712 * mib }), true,
			poolState{lanes: 8},
			[]runner{run(need{memKiB: 100 * mib, cores: 0.5}, 900)},
			small, true, "",
		},
		{
			"tasks wait for memory", container, with(func(u *usage) { u.MemStall = 10 }), true,
			poolState{lanes: 8},
			of(small, 1), small, false, "tasks wait for memory",
		},
		{
			"held back at memory.high, and the kernel does not say who waits", container, with(func(u *usage) { u.MemStall = -1 }), true,
			poolState{lanes: 8, highRose: true},
			of(small, 1), small, false, "the container was held back at memory.high",
		},
		{
			"held back at memory.high while no task waits", container, calm, true,
			poolState{lanes: 8, highRose: true},
			of(small, 1), small, true, "",
		},
		{
			"no memory limit: the memory is not asked for",
			limits{Cores: 4},
			with(func(u *usage) { u.FreeKiB = 0 }), true,
			poolState{lanes: 8},
			of(small, 1),
			need{memKiB: 1024 * 1024 * mib, cores: 0.5},
			true, "",
		},
		{
			"the memory in use cannot be read", container, with(func(u *usage) { u.Memory = false; u.FreeKiB = 0 }), true,
			poolState{lanes: 8},
			of(small, 1), small, true, "",
		},
		{
			"nothing of the use can be read", container,
			usage{},
			false,
			poolState{lanes: 8},
			of(small, 1), small, true, "",
		},
		// Where a kill takes every process, a fifth of the limit stays
		// free: 819.2 MiB, with the test 1019.2 MiB.
		{
			"where a kill takes every process more stays free",
			limits{Cores: 4, MemoryKiB: 4096 * mib, GroupKill: true},
			with(func(u *usage) { u.FreeKiB = 1019 * mib }), true,
			poolState{lanes: 8},
			of(small, 1), small, false, "the memory is taken",
		},
		{
			"the same memory where a kill takes one process", container, with(func(u *usage) { u.FreeKiB = 1019 * mib }), true,
			poolState{lanes: 8},
			of(small, 1), small, true, "",
		},

		{
			"a test of unknown cost waits while one that started a moment ago grows", container, calm, true,
			poolState{lanes: 8},
			[]runner{{need: need{memKiB: 576 * mib, cores: 1, unsure: true}, started: now.Add(-4999 * time.Millisecond)}},
			need{memKiB: 576 * mib, cores: 1, unsure: true},
			false,
			"a test of unknown cost started a moment ago",
		},
		{
			"a test of unknown cost starts once the one before it has settled", container, calm, true,
			poolState{lanes: 8},
			[]runner{{need: need{memKiB: 576 * mib, cores: 1, unsure: true}, started: now.Add(-5 * time.Second)}},
			need{memKiB: 576 * mib, cores: 1, unsure: true},
			true, "",
		},
		{
			"a test of known cost does not wait for one of unknown cost", container, calm, true,
			poolState{lanes: 8},
			[]runner{{need: need{memKiB: 576 * mib, cores: 1, unsure: true}, started: now}},
			small, true, "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			st := c.st
			got, why := admit(c.l, c.u, c.have, &st, c.running, c.next, now)
			if got != c.want || why != c.why {
				t.Errorf("admit = %v (%q), want %v (%q)", got, why, c.want, c.why)
			}
		})
	}
}

// Each kill for memory halves the tests that run at one time, down to one,
// and is reported once.
func TestAKillForMemoryHalvesTheLanes(t *testing.T) {
	t.Parallel()
	st := &poolState{lanes: 8}
	steps := []struct {
		kills      int64
		wantKilled bool
		wantLanes  int
	}{
		// The first reading only says what the count was.
		{3, false, 8}, {3, false, 8}, {4, true, 4}, {4, false, 4}, {6, true, 2}, {7, true, 1}, {8, true, 1},
	}
	for at, step := range steps {
		killed := st.note(usage{OOMKills: step.kills, Events: true}, theDay.Add(time.Duration(at)*time.Second))
		if killed != step.wantKilled || st.lanes != step.wantLanes {
			t.Errorf("after reading %d kills (step %d): killed %v with %d lanes, want %v with %d", step.kills, at, killed, st.lanes, step.wantKilled, step.wantLanes)
		}
	}
}

// A reading whose counts could not be read says nothing of kills or of
// being held back: the counts stay what they were, so the next reading
// that holds them is no rise from nothing, and no kill is told of one that
// happened long before.
func TestCountsThatCouldNotBeReadAreNoKillLater(t *testing.T) {
	t.Parallel()
	st := &poolState{lanes: 8}
	steps := []struct {
		read        bool
		kills, high int64
		wantKilled  bool
		wantLanes   int
		wantRose    bool
	}{
		{true, 1, 5, false, 8, false},
		// A kill: the lanes are halved once.
		{true, 2, 5, true, 4, false},
		// The counts cannot be read: they read as zeros.
		{false, 0, 0, false, 4, false},
		// They can again, and are what they were: nothing happened.
		{true, 2, 5, false, 4, false},
		{false, 0, 0, false, 4, false},
		// Something did happen while they could not be read.
		{true, 3, 6, true, 2, true},
	}
	for at, step := range steps {
		killed := st.note(usage{OOMKills: step.kills, High: step.high, Events: step.read}, theDay.Add(time.Duration(at)*time.Second))
		if killed != step.wantKilled || st.lanes != step.wantLanes || st.highRose != step.wantRose {
			t.Errorf("step %d (read %v, %d kills, high %d): killed %v, %d lanes, held back %v; want %v, %d, %v",
				at, step.read, step.kills, step.high, killed, st.lanes, st.highRose, step.wantKilled, step.wantLanes, step.wantRose)
		}
	}
}

// The processors a container used lately are known only once two readings
// lie a second apart, and never from two readings of one moment.
func TestTheProcessorsUsedLatelyAreMeasuredOverASecondOrMore(t *testing.T) {
	t.Parallel()
	st := &poolState{lanes: 4}
	steps := []struct {
		after  time.Duration
		micros int64
		want   float64
	}{
		{0, 10_000_000, 0},
		{0, 10_400_000, 0},
		{500 * time.Millisecond, 11_000_000, 0},
		// 3 s of processor in 1 s.
		{1000 * time.Millisecond, 13_000_000, 3},
		// The window moves on: from the reading at 500 ms, 3.5 s in 1 s.
		{1500 * time.Millisecond, 14_500_000, 3.5},
		// A count that fell says nothing: the last answer stays.
		{2500 * time.Millisecond, 1_000, 3.5},
	}
	for at, step := range steps {
		st.note(usage{CPUMicros: step.micros}, theDay.Add(step.after))
		if st.liveCores != step.want {
			t.Errorf("after the reading at %s (step %d) the processors used lately = %v, want %v", step.after, at, st.liveCores, step.want)
		}
	}
	st.rest()
	if st.liveCores != 0 || len(st.readings) != 0 {
		t.Errorf("at rest the processors used lately = %v over %d readings, want forgotten", st.liveCores, len(st.readings))
	}
	st.note(usage{CPUMicros: 99_000_000}, theDay.Add(time.Hour))
	if st.liveCores != 0 {
		t.Errorf("after one reading the processors used lately = %v, want not known", st.liveCores)
	}
}

// memory.high counts as a sign of waiting only between two readings in
// which it rose.
func TestBeingHeldBackIsReadBetweenTwoReadings(t *testing.T) {
	t.Parallel()
	st := &poolState{lanes: 4}
	for at, step := range []struct {
		high int64
		want bool
	}{{5, false}, {5, false}, {6, true}, {6, false}, {9, true}} {
		st.note(usage{High: step.high, Events: true}, theDay.Add(time.Duration(at)*time.Second))
		if st.highRose != step.want {
			t.Errorf("after reading %d (step %d): rose %v, want %v", step.high, at, st.highRose, step.want)
		}
	}
}

// What a test needs is what the map before measured of it, with a margin;
// a test nothing was measured of gets the cautious start, never less, and
// is sized by its package once enough of it has ended.
func TestWhatATestNeedsIsWhatWasMeasuredOrTheCautiousStart(t *testing.T) {
	t.Parallel()
	l := limits{Cores: 4, MemoryKiB: 4096 * mib}
	few := observed{tests: 7, peakKiB: 800 * mib, cpuMillis: 7000, millis: 3500}
	enough := observed{tests: 8, peakKiB: 800 * mib, cpuMillis: 6000, millis: 12000}
	light := observed{tests: 20, peakKiB: 40 * mib, cpuMillis: 100, millis: 4000}
	cases := []struct {
		name   string
		cost   testimpact.Cost
		seen   observed
		unseen int64
		want   need
	}{
		// 400 MiB and a quarter, and the least a test causes outside itself.
		{
			"measured",
			testimpact.Cost{Millis: 2000, PeakKiB: 400 * mib, CPUMillis: 3000},
			observed{},
			0,
			need{memKiB: 564 * mib, cores: 1.5},
		},
		{
			"measured, in a package that causes more outside its tests",
			testimpact.Cost{Millis: 2000, PeakKiB: 400 * mib, CPUMillis: 3000},
			observed{},
			300 * mib,
			need{memKiB: 800 * mib, cores: 1.5},
		},
		{
			"measured small: the processors it keeps busy are never none",
			testimpact.Cost{Millis: 60000, PeakKiB: 8 * mib, CPUMillis: 30},
			observed{},
			0,
			need{memKiB: 74 * mib, cores: 0.1},
		},
		{
			"measured busy: never more than the container has",
			testimpact.Cost{Millis: 1000, PeakKiB: 8 * mib, CPUMillis: 9000},
			observed{},
			0,
			need{memKiB: 74 * mib, cores: 4},
		},
		{
			"nothing measured, nothing seen",
			testimpact.Cost{Millis: 2000},
			observed{},
			0,
			need{memKiB: 576 * mib, cores: 1, unsure: true},
		},
		// Half more than the largest seen, 1200 MiB, though few were seen.
		{
			"nothing measured, a heavy test of the package seen",
			testimpact.Cost{},
			few, 0,
			need{memKiB: 1264 * mib, cores: 1, unsure: true},
		},
		// The mean of the processors once enough were seen: 6 s in 12 s.
		{
			"nothing measured, enough of the package seen",
			testimpact.Cost{},
			enough, 0,
			need{memKiB: 1264 * mib, cores: 0.5},
		},
		{
			"nothing measured, a light package seen: never under the cautious start",
			testimpact.Cost{},
			light, 0,
			need{memKiB: 576 * mib, cores: 0.1},
		},
		{
			"the time alone is no measure of the processors",
			testimpact.Cost{Millis: 5000, PeakKiB: 100 * mib},
			observed{},
			0,
			need{memKiB: 189 * mib, cores: 1},
		},
		{
			"a test the map marks to run alone",
			testimpact.Cost{PeakKiB: 100 * mib, Alone: true},
			observed{},
			0,
			need{memKiB: 189 * mib, cores: 1, alone: true},
		},
		{
			"a test the map holds as failed",
			testimpact.Cost{PeakKiB: 100 * mib, Failed: true},
			observed{},
			0,
			need{memKiB: 189 * mib, cores: 1, alone: true},
		},
		{
			"a test that opened as many files as one may be handed",
			testimpact.Cost{PeakKiB: 100 * mib, Reads: 64},
			observed{},
			0,
			need{memKiB: 189 * mib, cores: 1, reads: 64},
		},
		{
			"a test that opened one file more runs alone",
			testimpact.Cost{PeakKiB: 100 * mib, Reads: 65},
			observed{},
			0,
			need{memKiB: 189 * mib, cores: 1, reads: 65, alone: true},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := predict(c.cost, c.seen, c.unseen, l); got != c.want {
				t.Errorf("predict = %+v, want %+v", got, c.want)
			}
		})
	}
}

// A test that ended without a measured memory teaches nothing.
func TestOnlyMeasuredTestsAreSeen(t *testing.T) {
	t.Parallel()
	var seen observed
	seen.add(0, 500, 1000)
	seen.add(300*mib, 500, 1000)
	seen.add(100*mib, 100, 3000)
	if want := (observed{tests: 2, peakKiB: 300 * mib, cpuMillis: 600, millis: 4000}); seen != want {
		t.Errorf("seen = %+v, want %+v", seen, want)
	}
}

// -jobs says how many tests run at one time at most; "auto" reads it from
// the container: one lane under two processors, two a processor where the
// memory is gated and one where it is not, sixteen at most.
func TestTheLanesOfARecording(t *testing.T) {
	t.Parallel()
	gated := func(cores float64) limits { return limits{Cores: cores, MemoryKiB: 4096 * mib} }
	for _, c := range []struct {
		text string
		l    limits
		want int
	}{
		{"auto", gated(4), 8},
		{"auto", gated(1.9), 1},
		{"auto", gated(1), 1},
		{"auto", gated(0.5), 1},
		{"auto", gated(2), 4},
		{"auto", gated(2.9), 4},
		{"auto", gated(64), 16},
		{"auto", limits{Cores: 4}, 4},
		{"auto", limits{Cores: 56}, 16},
		{"auto", limits{Cores: 1}, 1},
		{"1", gated(64), 1},
		{"3", gated(1), 3},
		{"40", limits{Cores: 2}, 40},
	} {
		got, err := lanesFor(c.text, c.l, testimpact.NeutralMaxAutoLanes)
		if err != nil || got != c.want {
			t.Errorf("lanesFor(%q) with %.1f CPUs and %d KiB = %d (%v), want %d", c.text, c.l.Cores, c.l.MemoryKiB, got, err, c.want)
		}
	}
	for _, text := range []string{"0", "-1", "", "many", "2.5", "1e3", " 2", "auto "} {
		if got, err := lanesFor(text, gated(4), testimpact.NeutralMaxAutoLanes); !fail.Has(err, entry.CodeUsage) {
			t.Errorf("lanesFor(%q) = %d (%v), want %s", text, got, err, entry.CodeUsage)
		}
	}
}

// What a recording leaves free: half a gibibyte or an eighth of the limit;
// where a kill takes every process, three quarters of a gibibyte or a fifth.
func TestWhatARecordingLeavesFree(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		l    limits
		want int64
	}{
		{limits{MemoryKiB: 2048 * mib}, 512 * mib},
		{limits{MemoryKiB: 4096 * mib}, 512 * mib},
		{limits{MemoryKiB: 16384 * mib}, 2048 * mib},
		{limits{MemoryKiB: 2048 * mib, GroupKill: true}, 768 * mib},
		{limits{MemoryKiB: 16384 * mib, GroupKill: true}, 3276*mib + 819},
	} {
		if got := reserve(c.l); got != c.want {
			t.Errorf("reserve of %d KiB (a kill takes every process: %v) = %d KiB, want %d", c.l.MemoryKiB, c.l.GroupKill, got, c.want)
		}
	}
}

// With one lane the tests run in the order they were listed in. With more,
// those that run alone come first, then the longest, a test of unknown time
// before those, and by name where nothing else tells two apart.
func TestTheOrderATestsOfAPackageStartIn(t *testing.T) {
	t.Parallel()
	costs := map[string]testimpact.Cost{
		"TestShort": {Millis: 100}, "TestLong": {Millis: 9000}, "TestMiddle": {Millis: 2000}, "TestTwin": {Millis: 2000},
		"TestFailed": {Millis: 50, Failed: true}, "TestMarked": {Millis: 7000, Alone: true}, "TestWalks": {Millis: 300, Reads: 5000},
	}
	cost := func(name string) testimpact.Cost { return costs[name] }
	listed := []string{"TestShort", "TestNew", "TestTwin", "TestWalks", "TestLong", "TestMarked", "TestMiddle", "TestFailed", "TestAlsoNew"}
	l := limits{Cores: 4}
	if got := inOrder(listed, cost, l, 1); !slices.Equal(got, listed) {
		t.Errorf("the order with one lane = %q, want as listed, %q", got, listed)
	}
	want := []string{"TestMarked", "TestWalks", "TestFailed", "TestAlsoNew", "TestNew", "TestLong", "TestMiddle", "TestTwin", "TestShort"}
	if got := inOrder(listed, cost, l, 4); !slices.Equal(got, want) {
		t.Errorf("the order with four lanes = %q, want %q", got, want)
	}
	if got := inOrder(nil, cost, l, 4); len(got) != 0 {
		t.Errorf("the order of no test = %q, want none", got)
	}
}
