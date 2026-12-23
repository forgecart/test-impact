// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"sort"
	"strconv"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// The numbers a recording sizes its tests by. They are choices, tried on
// trial recordings; none is read from the machine.
const (
	// unknownMemKiB and unknownCores are what a test is taken to need of
	// which no recording has measured anything: the cautious start. A test
	// without a measured cost never counts for less memory than this.
	unknownMemKiB = 512 << 10
	unknownCores  = 1.0
	// learnAfter is how many tests of a package must have ended in this
	// recording before the tests of the package without a measured cost
	// are taken to be like them: until then such tests start settle apart,
	// so that each has grown to its size before the next is added.
	learnAfter = 8
	settle     = 5 * time.Second
	// unseenKiB is the least memory a test is taken to cause outside its
	// own processes: its sessions in the tests' database server, the files
	// it writes where files lie in memory. A pool learns what it is from
	// the tests that run alone (pool.unseenKiB).
	unseenKiB = 64 << 10
	// spillLimit bounds the files and directories a test recorded beside
	// others may be handed of them: the tests that run together may, by
	// their records, open no more than this between them, and a test that
	// saw more opened while it ran beside others is recorded again alone.
	spillLimit = 64
	// A recording leaves memory free under the limit: reserveKiB at least,
	// or the limit's reserveShare-th where that is more. Where the kernel
	// kills every process of the container together (limits.GroupKill), no
	// test can be recorded again after a kill and the map of the shard is
	// lost: there it leaves more.
	reserveKiB        = 512 << 10
	reserveShare      = 8
	groupReserveKiB   = 768 << 10
	groupReserveShare = 5
	// cpuStallHigh and memStallHigh are the shares of the last ten seconds,
	// in percent, in which some task waited for a processor or for memory,
	// from which no further test starts.
	cpuStallHigh = 75.0
	memStallHigh = 10.0
	// leastCores is the least a test counts for among the processors.
	leastCores = 0.1
	// busyShare is the share of its processors, in sixteenths, from which a
	// container counts as busy by what it was measured to use lately: no
	// further test starts then, whatever the tests' records say they need.
	// A container cannot use more than it may, so what it uses never shows
	// how much more its tests would take; and most of what a database test
	// keeps busy is in no test's own count: the tests' database server and
	// the recorder's reading of each profile.
	busyShare = 15
	// liveWindow is the least time the processors the container used
	// lately are measured over.
	liveWindow = time.Second
)

// need is what a test is taken to need while it runs.
type need struct {
	// memKiB is the memory the test causes at most, in its own processes
	// and outside them; cores the processors it keeps busy on average.
	memKiB int64
	cores  float64
	// reads is the number of files and directories its record says it
	// opened itself.
	reads int
	// alone is set for a test that runs with no other beside it.
	alone bool
	// unsure is set while the memory is a guess: no recording measured the
	// test, and too few tests of its package have ended in this one.
	unsure bool
}

// observed is what the tests of one package that ended in this recording
// were measured to cost.
type observed struct {
	tests   int
	peakKiB int64
	// cpuMillis and millis are sums: their quotient is the mean of the
	// processors a test kept busy.
	cpuMillis, millis int64
}

// add counts one ended test.
func (o *observed) add(peakKiB, cpuMillis, millis int64) {
	if peakKiB <= 0 {
		return
	}
	o.tests++
	o.peakKiB = max(o.peakKiB, peakKiB)
	o.cpuMillis += cpuMillis
	o.millis += millis
}

// predict says what a test needs: from what the map before measured of it
// (c); for a test without a measured cost from the tests of its package
// that ended in this recording (seen), and never less than the cautious
// start. unseen is the memory a test of the package causes outside its own
// processes.
func predict(c testimpact.Cost, seen observed, unseen int64, l limits) need {
	n := need{cores: unknownCores, reads: c.Reads}
	if c.PeakKiB > 0 {
		// A quarter more than last time: a test does not hold the same
		// every time it runs.
		n.memKiB = c.PeakKiB + c.PeakKiB/4
	} else {
		// Half more than the largest of its package so far.
		n.memKiB = max(unknownMemKiB, seen.peakKiB+seen.peakKiB/2)
		n.unsure = seen.tests < learnAfter
	}
	n.memKiB += max(unseen, unseenKiB)
	switch {
	case c.CPUMillis > 0 && c.Millis > 0:
		n.cores = float64(c.CPUMillis) / float64(c.Millis)
	case seen.tests >= learnAfter && seen.millis > 0:
		n.cores = float64(seen.cpuMillis) / float64(seen.millis)
	}
	n.cores = min(max(n.cores, leastCores), max(l.Cores, leastCores))
	n.alone = c.Alone || c.Failed || c.Reads > spillLimit
	return n
}

// runner is a running test as the admission of the next one counts it.
type runner struct {
	need need
	// grownKiB is the memory its processes were last seen to hold.
	grownKiB int64
	// started is when it started.
	started time.Time
}

// poolState is what a recording knows of its container between two
// admissions.
type poolState struct {
	// lanes is how many tests may run at one time now: what the recording
	// was started with, halved each time the kernel killed a process of the
	// container for memory.
	lanes int
	// liveCores are the processors the container kept busy lately, zero
	// where that is not known yet.
	liveCores float64
	// readings are the processor times last read, the oldest first.
	readings []cpuReading
	// high is the count of memory.high last read; highRose whether it rose
	// between the last two readings.
	high      int64
	highKnown bool
	highRose  bool
	// oomKills is the count of kills last read.
	oomKills  int64
	oomsKnown bool
}

// cpuReading is the processor time a container had used at a moment.
type cpuReading struct {
	at     time.Time
	micros int64
}

// note takes one reading of the container's use and reports whether the
// kernel killed a process of it for memory since the reading before.
func (st *poolState) note(u usage, at time.Time) (killed bool) {
	// Counts that could not be read this time are left as they were: a
	// count taken for zero would make the next one that is read a rise,
	// and a kill of one that happened long before.
	if u.Events {
		if st.oomsKnown && u.OOMKills > st.oomKills {
			killed = true
			st.lanes = max(st.lanes/2, 1)
		}
		st.oomKills, st.oomsKnown = u.OOMKills, true
		st.highRose = st.highKnown && u.High > st.high
		st.high, st.highKnown = u.High, true
	}
	// The processors used lately: over the readings of the last liveWindow
	// or more. Until two readings lie that far apart it is not known.
	if n := len(st.readings); n == 0 || at.After(st.readings[n-1].at) {
		st.readings = append(st.readings, cpuReading{at: at, micros: u.CPUMicros})
	}
	for len(st.readings) > 2 && at.Sub(st.readings[1].at) >= liveWindow {
		st.readings = st.readings[1:]
	}
	if first := st.readings[0]; at.Sub(first.at) >= liveWindow && u.CPUMicros >= first.micros {
		st.liveCores = float64(u.CPUMicros-first.micros) / float64(at.Sub(first.at).Microseconds())
	}
	return killed
}

// rest forgets the processors used before: no test runs, and a build that
// ran between two packages is no test's use.
func (st *poolState) rest() { st.liveCores, st.readings = 0, nil }

// reserve is the memory a recording leaves free under the limit.
func reserve(l limits) int64 {
	if l.GroupKill {
		return max(groupReserveKiB, l.MemoryKiB/groupReserveShare)
	}
	return max(reserveKiB, l.MemoryKiB/reserveShare)
}

// admit says whether the test next may start beside the running ones, and
// why not. u is the container's use now (have: whether it could be read).
//
// A test starts at once where none runs: so a recording always goes on, at
// worst one test at a time. Beside others it starts only while a lane is
// free, the tests together open no more files by their records than one may
// be handed of the others (spillLimit), the processors and the memory it
// needs are free, and no task of the container waits long for either.
//
// The processors in use are what the tests' records say they keep busy,
// or, where that is more, what the container was measured to use lately
// with the records of the tests that started since. A container that used
// nearly all it may starts no further test.
//
// The memory that is free is what the kernel says is free now, less what
// the running tests have yet to grow by: for each, what it was taken to
// need less what its processes hold already. The first holds whatever grew
// past its prediction, in a test or outside every test; the second holds
// the tests that started a moment ago.
func admit(l limits, u usage, have bool, st *poolState, running []runner, next need, now time.Time) (ok bool, why string) {
	if len(running) == 0 {
		return true, ""
	}
	var toGrow int64
	// cores is what the running tests keep busy by their records; young the
	// part of it of the tests that started within liveWindow, which what
	// the container used lately does not show yet.
	var cores, young float64
	reads := 0
	settling := false
	for _, r := range running {
		if r.need.alone {
			return false, "a test that runs alone is running"
		}
		toGrow += max(r.need.memKiB-r.grownKiB, 0)
		cores += r.need.cores
		if now.Sub(r.started) < liveWindow {
			young += r.need.cores
		}
		reads += r.need.reads
		settling = settling || (r.need.unsure && now.Sub(r.started) < settle)
	}
	switch {
	case next.alone:
		return false, "it runs alone"
	case len(running) >= st.lanes:
		return false, "every lane is taken"
	case reads+next.reads > spillLimit:
		return false, "the tests would open more files between them than one may be handed of the others"
	case next.unsure && settling:
		return false, "a test of unknown cost started a moment ago"
	case st.liveCores >= l.Cores*busyShare/16:
		return false, "the processors are busy"
	case max(cores, st.liveCores+young)+next.cores > l.Cores*9/8:
		return false, "the processors are taken"
	case have && u.CPUStall >= cpuStallHigh:
		return false, "tasks wait for a processor"
	}
	// That tasks wait for memory needs no limit to be known: it is the
	// one sign of memory there is where none is.
	if have && u.MemStall >= memStallHigh {
		return false, "tasks wait for memory"
	}
	if l.MemoryKiB <= 0 || !have || !u.Memory {
		return true, ""
	}
	switch {
	case next.memKiB+reserve(l) > u.FreeKiB-toGrow:
		return false, "the memory is taken"
	case u.MemStall < 0 && st.highRose:
		// Without the kernel's measure of waiting, being held back at
		// memory.high is the sign of it. With the measure it is not read:
		// the page cache trimmed at that boundary raises the count while
		// no task waits.
		return false, "the container was held back at memory.high"
	}
	return true, ""
}

// lanesFor reads the -jobs flag: how many tests a recording runs at one
// time at most. "auto" is one lane under two processors, else two lanes a
// processor where memory is gated (the processors and the memory decide,
// not the count: tests that wait more than they compute fill the lanes) and
// one a processor where it is not, never more than most (the config's
// record.maxAutoLanes: bounded by the sessions the tests' database server
// takes and by the one queue of the kernel's notices all tests share); a
// number is that many.
func lanesFor(text string, l limits, most int) (int, error) {
	if text == "auto" {
		whole := int(l.Cores)
		switch {
		case whole < 2:
			return 1, nil
		case l.MemoryKiB > 0:
			return min(2*whole, most), nil
		}
		return min(whole, most), nil
	}
	lanes, err := strconv.Atoi(text)
	if err != nil || lanes < 1 {
		return 0, fail.Newf(entry.CodeUsage, "-jobs is %q, want \"auto\" or a number of tests to run at one time, 1 or more", text)
	}
	return lanes, nil
}

// inOrder puts the tests of a package into the order a recording starts
// them in. With one lane that is the order they were listed in. With more,
// the tests that run alone come first, while no test waits for them to end,
// then the others, the longest first by what the map before says they took,
// a test it holds no time of before those it does, and by name after that:
// the short ones then fill the lanes the long ones leave. While no profile of
// the binary has been folded, the pool takes another than the first (first).
func inOrder(names []string, costs func(name string) testimpact.Cost, l limits, lanes int) []string {
	ordered := append([]string(nil), names...)
	if lanes <= 1 {
		return ordered
	}
	alone := func(name string) bool { return predict(costs(name), observed{}, 0, l).alone }
	sort.SliceStable(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if alone(a) != alone(b) {
			return alone(a)
		}
		am, bm := costs(a).Millis, costs(b).Millis
		if (am > 0) != (bm > 0) {
			return am <= 0
		}
		if am != bm {
			return am > bm
		}
		return a < b
	})
	return ordered
}
