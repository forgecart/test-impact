// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// pool runs the tests of one package's binary, each in a process of its
// own, as many side by side as the container's budget lets (admit.go), and
// hands back what each did.
//
// One goroutine, the caller's, owns everything the pool knows: the tests
// that wait, those that run, the ledger of what was opened and the
// recording's profiles. A worker only runs one test's process and sends how
// it ended.
//
// What keeps the record of a test that ran beside others as true as that
// of one that ran alone:
//
//   - While two tests run, the recorder opens no file of the repository
//     itself: such an open would be counted for both. It builds and lists
//     before the first test starts, and it reads a Go file only when a
//     coverage profile first shows the file (testimpact.Profiles). A
//     profile of a binary shows every file the binary was built with
//     coverage of, so the pool starts a second test only once a profile of
//     this binary has been folded: until then one test runs at a time.
//     Every other test waits for that one, so it is a short one (first).
//   - No notice of an opened file names the process that opened it, so
//     what was opened while a test ran is handed to every test that ran at
//     that moment (ledger.go): each test's reading holds all it opened, and
//     at most too much. The files a test was handed while others ran are
//     marked as such (Test.ReadBeside, a part of Test.Read), and bounded:
//     admit lets tests run together only while their records say they open
//     no more than spillLimit files between them, and a test that saw more
//     opened is recorded again alone.
//   - A test that failed, passed its limit or was killed while others ran
//     beside it is recorded again alone before anything of it is kept: the
//     others, not the test, may have been the reason.
type pool struct {
	r     *recorder
	ctx   context.Context
	watch *watcher
	// dir is the package's directory under the root, pkgDir the same on
	// disk, binary its test binary and scratch the recording's scratch
	// directory.
	dir, pkgDir, binary, scratch string
	ledger                       *ledger
	// running are the tests that run, by lane.
	running map[int]*active
	done    chan ended
	workers sync.WaitGroup
	// again are the tests to record a second time, alone, when every other
	// test has ended.
	again []*waiting
	// folded says that a profile of this binary has been folded; whole is
	// the number of blocks that profile listed. Every profile of one binary
	// lists every block the binary was built with coverage of, executed or
	// not, so a profile that lists another number did not arrive whole.
	folded bool
	whole  int
	// seen is what the tests of this package that ended were measured to
	// cost. unseenKiB is the most memory a test of it that ran alone was
	// seen to cause outside its own processes: its sessions in the tests'
	// database server, the files it wrote where files lie in memory.
	seen      observed
	unseenKiB int64
	// beats counts the pool's beats.
	beats int
	// shared is the moment up to which the time was shared out among the
	// running tests (share).
	shared time.Time
	tests  []testimpact.Recorded
	// env is what every test process of the package is told beside the
	// recorder's env, and held is closed once the package's holder has
	// ended, after which no test starts: the kit's hold (hold.go). Both are
	// nil without a holder.
	env  []string
	held <-chan struct{}
}

// waiting is a test that waits to start.
type waiting struct {
	name string
	cost testimpact.Cost
	// passed counts the tests that started past it while it could not.
	passed int
	// again says why the test is recorded a second time, alone; empty for
	// its first run. failed says that its first run failed, beside as many
	// other tests as beside says.
	again  string
	failed bool
	beside int
}

// active is a test that runs.
type active struct {
	test    *waiting
	need    need
	limit   time.Duration
	started time.Time
	// pid is the id of its process, zero until it runs.
	pid atomic.Int64
	// grownKiB is the memory its processes were last seen to hold together,
	// peakKiB the most they were seen to.
	grownKiB, peakKiB int64
	// killing is set when the kernel killed a process of the container for
	// memory while the test ran.
	killing bool
	// share is the test's share of the time that passed while it ran: each
	// stretch divided among the tests that ran in it.
	share time.Duration
	// freeAtStart is the memory that was free under the limit when the
	// test started with no other running, and leastFree the least that was
	// free while it ran so; measured says both were read.
	freeAtStart, leastFree int64
	measured               bool
	// cover is its coverage directory, of its own (begin).
	cover string
}

// ended is how a worker's test ended.
type ended struct {
	lane int
	end  testEnd
	// stopped says that the recorder had to stop the binary at its limit.
	stopped bool
	millis  int64
}

// pollEvery is how often a pool reads the kernel's queue of opened files
// (which holds 16384 notices by default) and the container's use; every
// treeEvery-th time it also reads the memory of each running test's
// processes, which takes a pass over every process of the machine.
const (
	pollEvery = 250 * time.Millisecond
	treeEvery = 4
)

// The files of a lane's scratch directory: each test that runs has one
// lane, and so a profile and a use file no other test writes.
const profileFileName = "profile.out"

// run records the tests, and returns the context's error when the
// recording was stopped.
func (p *pool) run(names []string) ([]testimpact.Recorded, error) {
	r := p.r
	cost := func(name string) testimpact.Cost { return r.history[p.dir+" "+name] }
	queue := make([]*waiting, 0, len(names))
	for _, name := range inOrder(names, cost, r.limits, r.lanes) {
		queue = append(queue, &waiting{name: name, cost: cost(name)})
	}
	p.ledger, p.running = newLedger(), map[int]*active{}
	// Room for every worker's word: the lanes can grow while the pool runs
	// (refit), by -jobs auto to the config's record.maxAutoLanes at most.
	p.done = make(chan ended, max(r.lanes, r.config.Record.MaxAutoLanes))
	defer p.workers.Wait()
	// The beat runs with one lane too: it measures what the processes of a
	// test hold together, which the map keeps for the next recording.
	var beat <-chan time.Time
	if ticker, err := r.clock.NewTicker(pollEvery); err == nil {
		defer ticker.Stop()
		beat = ticker.C()
	}
	// wait takes the next thing that happens: a test ended, or a beat.
	wait := func() {
		select {
		case e := <-p.done:
			p.over(e)
		case <-beat:
			p.beat()
		}
	}
	for len(queue) > 0 || len(p.running) > 0 {
		// The tests that have ended leave before another is chosen: a test
		// that is over is beside no test, and holds no lane.
		p.leave()
		if len(queue) == 0 && len(p.running) == 0 {
			break
		}
		if p.stopped() {
			// Stopped: what runs is left to end, nothing starts.
			if len(p.running) == 0 {
				break
			}
			wait()
			continue
		}
		if at, ok := p.next(queue); ok {
			p.start(queue[at])
			queue = slices.Delete(queue, at, at+1)
			continue
		}
		wait()
	}
	// Recorded again, alone: one at a time, with no test beside it. A test
	// recorded again is not recorded a third time, so the list is whole.
	for _, t := range p.again {
		if p.stopped() {
			break
		}
		p.start(t)
		for len(p.running) > 0 {
			wait()
		}
	}
	if err := p.ctx.Err(); err != nil {
		return nil, fail.Wrap(err, codeProgram, "the recording was stopped")
	}
	return p.tests, nil
}

// stopped says that no test is to start: the recording was stopped, or the
// package's holder has ended (hold.go).
func (p *pool) stopped() bool {
	select {
	case <-p.held:
		return true
	default:
		return p.ctx.Err() != nil
	}
}

// over takes what a test that ended did; a test that is to be recorded
// again alone waits for the others to end.
func (p *pool) over(e ended) {
	if t := p.finish(e); t != nil {
		p.again = append(p.again, t)
	}
}

// leave takes the tests whose end has been said, without waiting for one.
func (p *pool) leave() {
	for {
		select {
		case e := <-p.done:
			p.over(e)
		default:
			return
		}
	}
}

// next says which waiting test starts now, if any: the first in the
// queue's order that admit lets start. A first test that others were
// started past twice for each lane is waited for: the pool empties, and
// an empty pool starts any test.
func (p *pool) next(queue []*waiting) (int, bool) {
	if len(queue) == 0 {
		return 0, false
	}
	r := p.r
	if len(p.running) == 0 {
		r.state.rest()
		return p.first(queue), true
	}
	if !p.folded || r.state.lanes <= 1 {
		return 0, false
	}
	u, have := p.sample()
	running := make([]runner, 0, len(p.running))
	for _, a := range p.running {
		running = append(running, runner{need: a.need, grownKiB: a.grownKiB, started: a.started})
	}
	held := queue[0].passed >= 2*r.state.lanes
	now := r.clock.Now()
	for at, t := range queue {
		ok, why := admit(r.limits, u, have, r.state, running, predict(t.cost, p.seen, p.unseenKiB, r.limits), now)
		if ok {
			if at > 0 {
				queue[0].passed++
			}
			return at, true
		}
		if at == 0 {
			r.counts.waited[why]++
		}
		if held {
			break
		}
	}
	return 0, false
}

// first says which waiting test starts where none runs: the first in the
// queue's order (inOrder), but while no profile of the binary has been folded.
// No test starts beside the one that runs then (next), so every lane but one
// stands empty for as long as it takes: it is the shortest by what the map
// before says they took. What the pool waits for is a whole profile, which
// names every block of the binary, executed or not, and any test that ends by
// itself leaves one: tests whose record shows that theirs did are chosen
// before those whose record names nothing they executed (Cost.Blank). A test
// that runs alone keeps its place at the head of the queue: none may run
// beside it in any case, and its profile opens the pool for the others. A
// test the map before holds no time of may take long: it is chosen only where
// none has one.
func (p *pool) first(queue []*waiting) int {
	r := p.r
	if p.folded || r.state.lanes <= 1 || predict(queue[0].cost, p.seen, p.unseenKiB, r.limits).alone {
		return 0
	}
	better := func(a, b testimpact.Cost) bool {
		if a.Blank != b.Blank {
			return b.Blank
		}
		return a.Millis < b.Millis
	}
	first := -1
	for at, t := range queue {
		if t.cost.Millis > 0 && (first < 0 || better(t.cost, queue[first].cost)) {
			first = at
		}
	}
	return max(first, 0)
}

// sample reads the container's use and notes it. Where the kernel killed a
// process of the container for memory since the last reading, every
// running test is marked and the lanes are halved.
func (p *pool) sample() (usage, bool) {
	r := p.r
	u, have := r.budget.usage()
	r.refit()
	if have && r.state.note(u, r.clock.Now()) {
		for _, a := range p.running {
			a.killing = true
		}
		r.counts.kills++
		_, _ = fmt.Fprintf(r.stderr, "testimpact: the kernel killed a process of the container for memory while %d tests ran; from now on at most %d run at one time\n", len(p.running), r.state.lanes)
	}
	return u, have
}

// drain reads what was opened since the last reading into the ledger.
func (p *pool) drain() { p.watch.drain(p.ledger.apply, p.ledger.overflow) }

// beat is what the pool does between two tests' ends.
func (p *pool) beat() {
	p.drain()
	u, have := p.sample()
	if p.beats++; p.beats%treeEvery == 0 {
		pids := make([]int, 0, len(p.running))
		for _, a := range p.running {
			pids = append(pids, int(a.pid.Load()))
		}
		held := p.r.budget.heldBy(pids)
		for _, a := range p.running {
			if kib, ok := held[int(a.pid.Load())]; ok {
				a.grownKiB = kib
				a.peakKiB = max(a.peakKiB, kib)
			}
		}
	}
	// A test that runs alone shows what a test causes outside its own
	// processes: what the container holds more than when it started, less
	// what its processes hold.
	for _, a := range p.running {
		if a.measured && len(p.running) == 1 && have && u.Memory {
			a.leastFree = min(a.leastFree, u.FreeKiB)
		}
	}
}

// share shares the time since it was last called out among the tests that
// ran in it, in equal parts. It is called before a test joins the running
// ones and before one leaves them, so no stretch has two sets of tests.
func (p *pool) share() {
	now := p.r.clock.Now()
	if n := len(p.running); n > 0 && now.After(p.shared) {
		part := now.Sub(p.shared) / time.Duration(n)
		for _, a := range p.running {
			a.share += part
		}
	}
	p.shared = now
}

// lane returns the scratch directory of a lane.
func (p *pool) lane(lane int) string {
	return filepath.Join(p.scratch, "lanes", strconv.Itoa(lane))
}

// start starts a test on a free lane.
func (p *pool) start(t *waiting) {
	r := p.r
	lane, a := p.begin(t)
	dir := p.lane(lane)
	cover := a.cover
	call := testCall{
		dir: p.pkgDir, binary: p.binary,
		args: []string{
			"-test.run", "^" + t.name + "$", "-test.v", "-test.count=1", "-test.timeout=" + a.limit.String(),
			"-test.gocoverdir=" + cover,
			"-test.coverprofile=" + filepath.Join(dir, profileFileName),
		},
		// GOCOVERDIR last, so that it is the one the process gets: one of
		// the recorder's own environment (a recorder run under go test
		// -cover, say) is no test's, would gather the counters of every
		// test's children in one place, and leave them out of each test's
		// profile. coverDirVar names it to the children the test starts
		// with an environment of their own (childcover.go).
		env:     append(append(append(r.useEnv(dir), r.env...), p.env...), "GOCOVERDIR="+cover, coverDirVar+"="+cover),
		started: func(pid int) { a.pid.Store(int64(pid)) },
		scratch: dir,
	}
	p.workers.Go(func() {
		started := r.clock.Now()
		end, stopped := r.runTest(p.ctx, call, a.limit)
		p.done <- ended{lane: lane, end: end, stopped: stopped, millis: r.clock.Now().Sub(started).Milliseconds()}
	})
}

// useEnv is what a test's process is told of the file its kit writes what
// it used of its databases to: the kit's variable (kit.useVar of the
// config), naming the file in the lane's own directory; nothing without a
// kit.
func (r *recorder) useEnv(dir string) []string {
	if r.config.Kit == nil {
		return nil
	}
	return []string{r.config.Kit.UseVar + "=" + filepath.Join(dir, useFileName)}
}

// begin makes a waiting test a running one, on a free lane: from here on
// what is opened is handed to it.
func (p *pool) begin(t *waiting) (int, *active) {
	r := p.r
	// A test that ended while this one was chosen leaves first: it holds
	// its lane until then, and would count as beside this one.
	p.leave()
	lane := 0
	for p.running[lane] != nil {
		lane++
	}
	a := &active{test: t, need: predict(t.cost, p.seen, p.unseenKiB, r.limits), limit: testLimit(t.cost.Millis), started: r.clock.Now()}
	if len(p.running) == 0 {
		if u, have := p.sample(); have && u.Memory {
			a.freeAtStart, a.leastFree, a.measured = u.FreeKiB, u.FreeKiB, true
		}
	}
	dir := p.lane(lane)
	_ = os.MkdirAll(dir, 0o700)
	profile, used := filepath.Join(dir, profileFileName), filepath.Join(dir, useFileName)
	_ = os.Remove(profile)
	// The tests' kit writes what the test used of its databases to the
	// file its process's environment names, anew for each test.
	_ = os.Remove(used)
	// The coverage directory is the test's own, and new: counters a test
	// before it left in its directory, or a process of it writes there
	// after it ended (one that outlived it, one in a session of its own
	// that the end of the test's session did not reach), are folded into
	// no other test's profile.
	a.cover = filepath.Join(dir, coverDirName+"-"+strconv.Itoa(r.covers))
	r.covers++
	newCoverDir(a.cover)
	// A test whose end was said meanwhile leaves before this one begins: a
	// test that is over is beside no test. (One whose process ends in the
	// moment after this is beside it for that moment, as any test that
	// ends while another runs.)
	p.leave()
	// What was opened before is not this test's: the build, the listing,
	// what a test before it left.
	p.drain()
	p.ledger.begin(lane)
	p.share()
	p.running[lane] = a
	r.running = len(p.running)
	r.counts.most = max(r.counts.most, len(p.running))
	return lane, a
}

// finish takes what an ended test did. It returns the test where it is to
// be recorded again alone; nothing of this run is then kept.
func (p *pool) finish(e ended) (again *waiting) {
	r := p.r
	a := p.running[e.lane]
	t := a.test
	p.sample()
	// The test's process has ended: every open it made is in the queue.
	p.drain()
	opened, lost, beside := p.ledger.end(e.lane)
	p.share()
	delete(p.running, e.lane)
	r.running = len(p.running)

	output := string(e.end.printed)
	// Passed its limit: stopped by the recorder, or a binary that failed
	// for its own -test.timeout.
	late := e.stopped || (e.end.err != nil && (strings.HasPrefix(output, timedOut) || strings.Contains(output, "\n"+timedOut)))
	rec := testimpact.Recorded{Test: testimpact.Test{
		Package: p.dir, Name: t.name, Millis: e.millis, Passed: e.end.err == nil && !late,
		PeakKiB: max(e.end.peakKiB, a.peakKiB), CPUMillis: e.end.cpuMillis, Beside: beside,
	}}
	p.seen.add(rec.PeakKiB, rec.CPUMillis, rec.Millis)
	if a.measured && beside == 0 {
		p.unseenKiB = max(p.unseenKiB, a.freeAtStart-a.leastFree-rec.PeakKiB)
	}
	first := t.again == "" && beside > 0 && p.ctx.Err() == nil
	if first {
		why := ""
		switch {
		case !rec.Passed && a.killing:
			why = "it failed while the kernel killed for memory"
		case !rec.Passed && e.end.killed:
			why = "it was killed"
		case late:
			why = "it passed its limit"
		case !rec.Passed:
			why = "it failed"
		case lost:
			why = "the kernel dropped notices of opened files while it ran"
		case len(opened) > spillLimit:
			why = "more files were opened while it ran than a test is handed of the tests beside it"
		}
		if why != "" {
			return p.recordAgain(t, why, !rec.Passed, beside, rec.Millis)
		}
	}
	if !rec.Passed {
		// A failure in Seed is held against a stand-in's (backstop).
		rec.SeedFailure = r.config.SeedFailure(output)
	}
	// A test, or one of its subtests, that skipped itself executed less
	// than it does where it does not skip.
	rec.Skipped = e.end.err == nil && (strings.HasPrefix(output, skipLine) || strings.Contains(output, "\n"+skipLine) || strings.Contains(output, " "+skipLine))
	// What was opened while the test ran is the test's reading, whoever
	// opened it: a map never says less than a test read. Where others ran
	// beside it, the same files are marked as seen beside others, since any
	// of them may be another test's alone.
	rec.Read = opened
	if beside > 0 {
		rec.ReadBeside = slices.Clone(opened)
		// At least one millisecond: zero says the test ran alone.
		rec.Share = max(a.share.Milliseconds(), 1)
		r.counts.beside++
	}
	rec.ReadsLost = lost
	dir := p.lane(e.lane)
	if used, err := os.ReadFile(filepath.Join(dir, useFileName)); err == nil {
		lines, err := testimpact.ReadUseLines(used)
		kinds := r.config.Database.KindNames()
		rec.DB, rec.DBs = testimpact.FoldUses(lines, kinds)
		if err != nil {
			// Which databases the lines were of is not known: the use of
			// each is not.
			const unread = "the use the kit wrote could not be read"
			rec.DB, rec.DBs = &testimpact.DBUse{Unsure: unread}, nil
			for _, kind := range kinds {
				if rec.DBs == nil {
					rec.DBs = map[string]*testimpact.DBUse{}
				}
				rec.DBs[kind] = &testimpact.DBUse{Unsure: unread}
			}
		}
	}
	profile := filepath.Join(dir, profileFileName)
	uncounted := p.foldChildren(t.name, a.cover, profile)
	blocks, found, err := r.readProfile(profile, !p.folded, &rec)
	// What a process without counters executed is in no record. (None has any
	// where the binary holds no code that go counts: they executed none.)
	rec.ChildLost = uncounted > 0 && (blocks > 0 || !found)
	// The counters are in the profile: their files, as large as the
	// workspace's coverage, are not kept. A process that writes there
	// later finds no directory, and its counters reach no test.
	_ = os.RemoveAll(a.cover)
	if err == nil && found && p.folded && blocks != p.whole {
		err = fail.Newf(codeRead, "the coverage profile lists %d blocks, the binary's profile %d: it is not whole", blocks, p.whole)
	}
	switch {
	case err != nil && first:
		return p.recordAgain(t, "its coverage profile could not be read", false, beside, rec.Millis)
	case err != nil:
		rec.Passed = false
		output += "\n" + err.Error()
	case found && !p.folded && !e.end.killed && !e.stopped && !e.end.cut:
		// A binary that ended by itself wrote its profile whole, and the
		// profile arrived whole: it names every file the binary was built
		// with coverage of.
		p.folded, p.whole = true, blocks
	}
	// A test that fails beside others and passes alone is run alone from
	// now on, for as long as it passes so.
	rec.Alone = rec.Passed && (t.cost.Alone || t.failed)
	if t.failed && rec.Passed {
		r.counts.passedAlone++
		_, _ = fmt.Fprintf(r.stderr, "testimpact: %s %s failed beside %d other tests and passed alone; it is recorded alone, and from now on run alone\n", p.dir, t.name, t.beside)
	}
	state := "ok"
	if rec.Skipped {
		state = "skipped"
	}
	switch {
	case late:
		// Every goroutine the binary printed: what the test waited for.
		state = "TIMED OUT"
		_, _ = fmt.Fprintf(r.stderr, "testimpact: %s %s passed its limit of %s when recorded and was stopped; it is held as failed and always selected:\n%s\n", p.dir, t.name, a.limit, output)
	case !rec.Passed:
		state = "FAILED"
		_, _ = fmt.Fprintf(r.stderr, "testimpact: %s %s failed when recorded:\n%s\n", p.dir, t.name, tail(output, 40))
	}
	where := "alone"
	if beside > 0 {
		where = "beside " + strconv.Itoa(beside)
	}
	if e.end.left > 0 {
		where += ", " + strconv.Itoa(e.end.left) + " processes it left running were ended"
	}
	if rec.ChildLost {
		where += ", " + strconv.Itoa(uncounted) + " of the processes of its binary left no coverage: its record is not whole, and it is always selected"
	}
	_, _ = fmt.Fprintf(r.stdout, "testimpact: recorded %s %s: %s, %d ms, %d functions, %d files opened, %s, %d MiB, %d ms of processor\n",
		p.dir, t.name, state, rec.Millis, len(rec.Funcs), len(rec.Read), where, rec.PeakKiB/kib, rec.CPUMillis)
	if !rec.Passed && r.printed {
		// What tell shows in its issue (Test.Output).
		rec.Output = kept(output, os.Environ())
	}
	p.tests = append(p.tests, rec)
	return nil
}

// recordAgain says that a test's run beside others is not kept, and
// returns the test as one to record again alone.
func (p *pool) recordAgain(t *waiting, why string, failed bool, beside int, millis int64) *waiting {
	r := p.r
	r.counts.again[why]++
	_, _ = fmt.Fprintf(r.stdout, "testimpact: %s %s ran %d ms beside %d other tests and is recorded again alone: %s\n", p.dir, t.name, millis, beside, why)
	return &waiting{name: t.name, cost: t.cost, again: why, failed: failed, beside: beside}
}

// counts is what a recording says of itself at its end.
type counts struct {
	// beside counts the tests whose record is of a run beside others, most
	// the most tests that ran at one time.
	beside, most int
	// again counts the tests recorded again alone, by the reason;
	// passedAlone those of them that had failed beside others and passed.
	again       map[string]int
	passedAlone int
	// waited counts, by the reason, how often the first waiting test could
	// not start beside the running ones.
	waited map[string]int
	// kills counts the times the kernel killed for memory; lateReads the Go
	// files the recorder read while tests ran side by side.
	kills, lateReads int
}

// summary is the counts as one line's text.
func (c counts) summary() string {
	list := func(by map[string]int) string {
		reasons := make([]string, 0, len(by))
		for why := range by {
			reasons = append(reasons, why)
		}
		sort.Strings(reasons)
		parts := make([]string, 0, len(reasons))
		for _, why := range reasons {
			parts = append(parts, strconv.Itoa(by[why])+" times: "+why)
		}
		if len(parts) == 0 {
			return "never"
		}
		return strings.Join(parts, "; ")
	}
	again := 0
	for _, n := range c.again {
		again += n
	}
	return fmt.Sprintf("%d tests were recorded beside others, at most %d at one time; %d were recorded again alone (%s), %d of them passed alone after failing beside others; a waiting test could not start (%s); the kernel killed for memory %d times; %d Go files were read while tests ran side by side",
		c.beside, c.most, again, list(c.again), c.passedAlone, list(c.waited), c.kills, c.lateReads)
}
