// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// holdVar is the variable of the hold of these tests' config, and
// holdPrefix the start of the line that hands a fixture over.
const (
	holdVar    = "EXAMPLE_TEST_HELD"
	holdPrefix = "fixture held "
)

// heldConfigText is the fixtures' config with a kit that holds one
// fixture for the test processes of each package.
const heldConfigText = `version: 1
module:
  prefix: ` + fixturePrefix + `
otherFiles: reached
build: {constraints: gate}
kit:
  protocol: use-v1
  dirVar: TESTIMPACT_DB_DIR
  hold: {var: ` + holdVar + `, value: hold, linePrefix: "` + holdPrefix + `"}
`

// holderRun is what a package's holder does in these tests, as a kit's
// holder would.
type holderRun struct {
	// prints are the lines it writes to its standard output as it starts;
	// errors is its error output.
	prints []string
	errors string
	// ends makes it end once it printed, failing where fails is set.
	ends, fails bool
	// endsWith names a test: the holder ends, with success, when that
	// test's process starts.
	endsWith string
	// failsAtEnd makes it fail once its input is closed; leaves is how
	// many processes it left running that were ended with it.
	failsAtEnd bool
	leaves     int
	// hangs makes it print nothing and stay, its input closed or not,
	// until it is stopped; stays makes it stay after its input was closed
	// until it is stopped. Each moves the command's clock past the bound
	// the recorder waits for it by.
	hangs, stays bool
	// stops makes it stop the whole recording as it starts, as an
	// interrupt does, before it prints.
	stops bool
	// covers is the coverage profile, without its mode line, that it
	// writes as its last act into the directory the hold's coverVar names,
	// once its input is closed (coveredFileName); children's is what
	// processes it started wrote into its GOCOVERDIR.
	covers, children string
	// leftAtEnd and left are what it and the processes of its binary left
	// in those two directories (leave).
	leftAtEnd, left map[string]string
}

// fakeHolders are the holders of a clone's packages, by package directory,
// and what became of them. A package without one has a binary whose
// TestMain knows no hold: it runs no test, prints so and ends with success.
type fakeHolders struct {
	by map[string]holderRun
	mu sync.Mutex
	// calls are the holders' processes as the recorder started them.
	calls []testCall
	// events are what happened, in order: "start <package>", "input
	// <package> (<n> running)" with the number of tests' processes that
	// ran when the holder's input was closed, "stop <package>", "end
	// <package>", and "run <test>" when a test's process started.
	events []string
	live   map[string]*fakeHolder
	// c is the clone whose holders these are.
	c *clone
}

// note adds an event.
func (h *fakeHolders) note(event string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, event)
}

// log returns the events so far.
func (h *fakeHolders) log() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.events)
}

// testStarted notes that a test's process started, and ends the holder
// that ends with it.
func (h *fakeHolders) testStarted(test string) {
	h.note("run " + test)
	h.mu.Lock()
	var ending []*fakeHolder
	for _, holder := range h.live {
		if holder.run.endsWith == test {
			ending = append(ending, holder)
		}
	}
	h.mu.Unlock()
	for _, holder := range ending {
		holder.finish(testEnd{})
	}
}

// fakeHolder is the process of a package's holder in these tests.
type fakeHolder struct {
	h      *fakeHolders
	pkg    string
	run    holderRun
	call   testCall
	done   chan struct{}
	once   sync.Once
	result testEnd
}

// finish ends the holder, once.
func (f *fakeHolder) finish(end testEnd) {
	f.once.Do(func() {
		end.printed = append([]byte(f.run.errors), end.printed...)
		f.result = end
		f.h.note("end " + f.pkg)
		close(f.done)
	})
}

func (f *fakeHolder) ended() <-chan struct{} { return f.done }

func (f *fakeHolder) closeInput() {
	c := f.h.c
	c.mu.Lock()
	running := c.live
	c.mu.Unlock()
	f.h.note("input " + f.pkg + " (" + strconv.Itoa(running) + " running)")
	switch {
	case f.run.hangs || f.run.stays:
		go c.moveClock((*pool).endHolder, releaseLimit)
	case f.run.failsAtEnd:
		f.finish(testEnd{err: fail.New(codeProgram, "the holder failed")})
	default:
		f.cover()
		f.finish(testEnd{left: f.run.leaves})
	}
}

// coveredFileName is the file in which a fake holder, or a process it
// started, leaves its coverage in a directory, and the fake go tool
// covdata reads it.
const coveredFileName = "covered"

// cover writes the holder's coverage as a kit's holder does at its end,
// into the directory the hold's coverVar names where the test's run gives
// one, and its children's into its GOCOVERDIR.
func (f *fakeHolder) cover() {
	write := func(dir, text string) {
		if dir == "" || text == "" {
			return
		}
		if err := os.WriteFile(filepath.Join(dir, coveredFileName), []byte(text), 0o600); err != nil {
			f.h.c.t.Errorf("the holder of %s writes its coverage into %s: %v", f.pkg, dir, err)
		}
	}
	if kit := f.h.c.cfg.Kit; kit != nil && kit.Hold != nil && kit.Hold.CoverVar != "" {
		write(valueOf(f.call.env, kit.Hold.CoverVar), f.run.covers)
		leave(f.h.c.t, valueOf(f.call.env, kit.Hold.CoverVar), f.run.leftAtEnd)
	}
	write(valueOf(f.call.env, "GOCOVERDIR"), f.run.children)
	leave(f.h.c.t, valueOf(f.call.env, "GOCOVERDIR"), f.run.left)
}

func (f *fakeHolder) stop() {
	f.h.note("stop " + f.pkg)
	f.finish(testEnd{printed: []byte("SIGQUIT: quit\n"), err: fail.New(codeProgram, "the holder was stopped")})
}

func (f *fakeHolder) end() testEnd {
	<-f.done
	return f.result
}

// startHolder is a package's holder: what its binary does when the
// recorder starts it to hold.
func (c *clone) startHolder(call testCall, line func(string)) (holderProcess, error) {
	h := c.holders
	if h == nil {
		c.t.Errorf("the recorder started a holder in %s, and the test gives none", call.dir)
		return nil, fail.New(codeProgram, "no holder")
	}
	pkg, err := filepath.Rel(c.root, call.dir)
	if err != nil {
		return nil, err
	}
	pkg = filepath.ToSlash(pkg)
	h.mu.Lock()
	run, ok := h.by[pkg]
	if !ok {
		run = holderRun{prints: []string{"testing: warning: no tests to run", "PASS"}, ends: true}
	}
	f := &fakeHolder{h: h, pkg: pkg, run: run, call: call, done: make(chan struct{})}
	h.calls = append(h.calls, call)
	h.events = append(h.events, "start "+pkg)
	if h.live == nil {
		h.live = map[string]*fakeHolder{}
	}
	h.live[pkg] = f
	h.mu.Unlock()
	if run.stops {
		c.cancel()
	}
	for _, text := range run.prints {
		line(text)
	}
	switch {
	case run.ends && run.fails:
		f.finish(testEnd{err: fail.New(codeProgram, "the holder failed")})
	case run.ends:
		f.finish(testEnd{})
	case run.hangs:
		go c.moveClock((*pool).hold, handoverLimit)
	}
	return f, nil
}

// moveClock moves the command's clock by d once the recorder waits on a
// timer that the function waiter made: past a bound of a hold. Nothing else
// of the recorder waits on the clock while it waits for a holder.
func (c *clone) moveClock(waiter any, d time.Duration) {
	maker := runtime.FuncForPC(reflect.ValueOf(waiter).Pointer()).Name()
	if err := c.clock.WaitForWaiters(c.t.Context(), 1); err != nil {
		return
	}
	if _, ok := c.clock.AdvanceIf(d, func(madeBy func(string) int) bool { return madeBy(maker) > 0 }); !ok {
		c.t.Errorf("the recorder waited on the clock, but not on a timer of %s", maker)
		c.clock.Advance(d)
	}
}

// heldPackages is a clone of two packages of tests, e2e/host (TestA and
// TestB) and e2e/other (TestC), each test executing the library's A, B or
// C, whose kit holds one fixture for each package's test processes as
// holders says.
func heldPackages(t *testing.T, holders map[string]holderRun) *clone {
	t.Helper()
	r := newClone(t)
	r.config = filepath.Join(t.TempDir(), "held.testimpact.yaml")
	if err := os.WriteFile(r.config, []byte(heldConfigText), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	r.commits = []string{firstCommit}
	r.write("e2e/lib/lib.go", "package lib\n\nfunc A() int { return 1 }\n\nfunc B() int { return 2 }\n\nfunc C() int { return 3 }\n")
	r.write("e2e/host/host_test.go", "package host\n\nfunc TestA(t *testing.T) {}\n\nfunc TestB(t *testing.T) {}\n")
	r.write("e2e/other/other_test.go", "package other\n\nfunc TestC(t *testing.T) {}\n")
	r.tracked = "e2e/host/host_test.go\x00e2e/lib/lib.go\x00e2e/other/other_test.go\x00"
	prefix := fixturePrefix
	listed := `{"ImportPath": "` + prefix + `e2e/lib", "Dir": "` + filepath.Join(r.root, "e2e", "lib") + `"}
`
	for _, pkg := range []string{"host", "other"} {
		dir := filepath.Join(r.root, "e2e", pkg)
		listed += `{"ImportPath": "` + prefix + `e2e/` + pkg + ` [` + prefix + `e2e/` + pkg + `.test]", "Dir": "` + dir + `",
 "TestImports": ["` + prefix + `e2e/lib", "testing"], "TestGoFiles": ["` + pkg + `_test.go"]}
{"ImportPath": "` + prefix + `e2e/` + pkg + `.test", "Dir": "` + dir + `"}
`
	}
	r.listed = listed
	r.binary = map[string]testRun{
		"TestA": {profile: profileOf("A"), prints: "--- PASS: TestA (0.00s)\nPASS\n"},
		"TestB": {profile: profileOf("B"), prints: "--- PASS: TestB (0.00s)\nPASS\n"},
		"TestC": {profile: profileOf("C"), prints: "--- PASS: TestC (0.00s)\nPASS\n"},
	}
	r.holders = &fakeHolders{by: holders, c: r}
	return r
}

// heldPlan writes the plan that picks the three tests of heldPackages,
// each in its package: the fake test binary lists every test it knows,
// whatever its package, and a recording of a plan records only the plan's
// tests of each package.
func heldPlan(t *testing.T) string {
	t.Helper()
	picks := []testimpact.Pick{{Package: "e2e/host", Name: "TestA"}, {Package: "e2e/host", Name: "TestB"}, {Package: "e2e/other", Name: "TestC"}}
	data, err := json.Marshal(testimpact.Plan{Module: "e2e", Mode: testimpact.ModePicked, Tests: len(picks), Picks: picks})
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	file := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	return file
}

// recordHeld records heldPackages' tests and returns the map's tests, what
// the command printed on its standard output and error output, and its
// error.
func recordHeld(t *testing.T, r *clone) (map[string]testimpact.Test, string, string, error) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "map.json.gz")
	var stdout, stderr bytes.Buffer
	r.stderr = &stderr
	err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-plan", heldPlan(t), "-out", out)
	var tests map[string]testimpact.Test
	if _, statErr := os.Stat(out); statErr == nil {
		tests = recordedBy(t, out)
	}
	return tests, stdout.String(), stderr.String(), err
}

// The handovers of heldPackages' two holders: each holds a password, as a
// database's handover may.
const (
	hostHandover  = "db_host:pw-3f1c"
	otherHandover = "db_other:pw-77ae"
)

// holdsFine is a holder that writes a line or two, hands its fixture over
// and ends with success once its input is closed.
func holdsFine(handover string) holderRun {
	return holderRun{prints: []string{"testing: warning: no tests to run", "PASS", holdPrefix + handover}}
}

// Each package's binary is started once more before the package's tests,
// asked to run no test and told to hold, beside the kit's own variables.
// Every test process of the package is told the handover its holder wrote,
// and nothing else of the holder. Once the package's last test has ended
// the holder's input is closed, it ends, and only then does the next
// package's holder start: one holder at a time, none left when record
// returns. The handover, which may hold a password, is printed nowhere.
func TestEveryTestOfAPackageRunsOnTheFixtureItsOneHolderHandsOver(t *testing.T) {
	t.Parallel()
	r := heldPackages(t, map[string]holderRun{
		"e2e/host":  {prints: []string{"testing: warning: no tests to run", "PASS", holdPrefix + hostHandover}, leaves: 2},
		"e2e/other": holdsFine(otherHandover),
	})
	tests, stdout, stderr, err := recordHeld(t, r)
	if err != nil {
		t.Fatalf("record: %v\n%s%s", err, stdout, stderr)
	}
	for _, name := range []string{"TestA", "TestB", "TestC"} {
		if !tests[name].Passed {
			t.Errorf("%s = %+v, want passed", name, tests[name])
		}
	}
	h := r.holders
	if len(h.calls) != 2 {
		t.Fatalf("the recorder started %d holders, want 2: one for each package", len(h.calls))
	}
	for _, call := range h.calls {
		if !slices.Equal(call.args, []string{"-test.run", "^$"}) {
			t.Errorf("a holder was started with %q, want -test.run ^$: it runs no test", call.args)
		}
		if got := valueOf(call.env, holdVar); got != "hold" {
			t.Errorf("a holder was told %s=%q, want hold", holdVar, got)
		}
		if catalog := valueOf(call.env, r.kitVar("catalog")); catalog == "" || catalog != valueOf(r.runsOf("TestA")[0].env, r.kitVar("catalog")) {
			t.Errorf("a holder was told %q, want the recording's catalog beside the hold, as every test is told", call.env)
		}
		if valueOf(call.env, r.kitVar("use")) != "" {
			t.Errorf("a holder was told where to write a test's use (%q): it is no test", call.env)
		}
		if dir := filepath.ToSlash(call.dir); filepath.Base(call.binary) != "package.test" || !strings.HasSuffix(dir, "/e2e/host") && !strings.HasSuffix(dir, "/e2e/other") {
			t.Errorf("a holder was started as %s in %s, want the package's test binary in the package's directory", call.binary, call.dir)
		}
	}
	for test, want := range map[string]string{"TestA": hostHandover, "TestB": hostHandover, "TestC": otherHandover} {
		runs := r.runsOf(test)
		if len(runs) != 1 {
			t.Fatalf("%s ran %d times, want once", test, len(runs))
		}
		if got := valueOf(runs[0].env, holdVar); got != want {
			t.Errorf("%s was told %s=%q, want its package's handover %q", test, holdVar, got, want)
		}
		if valueOf(runs[0].env, r.kitVar("use")) == "" {
			t.Errorf("%s was told %q, want its use file beside the handover", test, runs[0].env)
		}
	}
	events := h.log()
	at := func(event string) int { return slices.Index(events, event) }
	for pkg, ran := range map[string][]string{"e2e/host": {"TestA", "TestB"}, "e2e/other": {"TestC"}} {
		start, input, end := at("start "+pkg), at("input "+pkg+" (0 running)"), at("end "+pkg)
		if start < 0 || input < 0 || end < 0 || !(start < input && input < end) {
			t.Errorf("the holder of %s: %q, want it started, its input closed with no test running, and then its end", pkg, events)
			continue
		}
		for _, test := range ran {
			if run := at("run " + test); !(start < run && run < input) {
				t.Errorf("%s ran at %d of %q, want between its holder's start and the close of its input", test, run, events)
			}
		}
	}
	// One holder at a time: one of the two ended before the other started.
	if hostFirst, otherFirst := at("end e2e/host") < at("start e2e/other"), at("end e2e/other") < at("start e2e/host"); !hostFirst && !otherFirst {
		t.Errorf("the holders overlapped: %q, want one at a time", events)
	}
	for _, line := range []string{
		"testimpact: e2e/host: its holder handed its fixture over after 0 ms\n",
		"testimpact: e2e/host: its holder ended, and 2 processes it left running were ended\n",
		"testimpact: e2e/other: its holder ended\n",
	} {
		if !strings.Contains(stdout, line) {
			t.Errorf("printed %q, want %q in it", stdout, line)
		}
	}
	for _, secret := range []string{"pw-3f1c", "pw-77ae"} {
		if strings.Contains(stdout+stderr, secret) {
			t.Errorf("the output holds the handover's password %q:\n%s%s", secret, stdout, stderr)
		}
	}
}

// A holder that hands nothing over, ends before its input is closed, fails
// after, or does not end in time fails every test of its package: a test
// that ran keeps what it did, one that did not run is recorded as failed
// with nothing, and no test of the package starts once its holder has
// ended. The holder is ended in each case, stopped where it would not end,
// and what it printed is said beside the reason. The other package's
// tests are recorded as ever, and record ends red naming the failed ones.
func TestAHolderThatFailsFailsTheTestsOfItsPackageAlone(t *testing.T) {
	t.Parallel()
	handsOver := []string{"testing: warning: no tests to run", "PASS", holdPrefix + hostHandover}
	for _, c := range []struct {
		name string
		host holderRun
		// says is what the recorder says of the holder; ran are the tests
		// of e2e/host whose processes ran; stopped says that the recorder
		// had to stop the holder; printed is what the holder printed.
		says    string
		ran     []string
		stopped bool
		printed string
	}{
		{
			name: "ends failing before its line", host: holderRun{ends: true, fails: true, errors: "fixture: connection refused\n"},
			says: `its holder ended without a line that starts with "fixture held ": it failed`, printed: "fixture: connection refused",
		},
		{
			name: "writes no line in time", host: holderRun{prints: []string{"making the fixture"}, hangs: true},
			says: `its holder wrote no line that starts with "fixture held " within 5m0s, and was stopped`, stopped: true, printed: "making the fixture\nSIGQUIT: quit",
		},
		{name: "hands nothing over", host: holderRun{prints: []string{holdPrefix}}, says: `its holder's line holds nothing after "fixture held "`},
		{name: "ends as it hands over", host: holderRun{prints: handsOver, ends: true}, says: "its holder ended before its input was closed;"},
		{
			name: "ends while a test runs", host: holderRun{prints: handsOver, endsWith: "TestA"},
			says: "its holder ended before its input was closed;", ran: []string{"TestA"},
		},
		{
			name: "fails once its input is closed", host: holderRun{prints: handsOver, failsAtEnd: true, errors: "fixture: the drop failed\n"},
			says: "its holder failed after its input was closed: it failed", ran: []string{"TestA", "TestB"}, printed: "PASS\nfixture: the drop failed",
		},
		{
			name: "stays once its input is closed", host: holderRun{prints: handsOver, stays: true},
			says: "its holder did not end within 1m0s after its input was closed, and was stopped", ran: []string{"TestA", "TestB"}, stopped: true,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := heldPackages(t, map[string]holderRun{"e2e/host": c.host, "e2e/other": holdsFine(otherHandover)})
			tests, stdout, stderr, err := recordHeld(t, r)
			if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "2 of 3 tests failed when recorded (e2e/host TestA, e2e/host TestB)") {
				t.Fatalf("record: %v, want %s naming the two tests of e2e/host\n%s%s", err, codeFailed, stdout, stderr)
			}
			for _, name := range []string{"TestA", "TestB"} {
				if test, ok := tests[name]; !ok || test.Passed || test.Alone {
					t.Errorf("%s = %+v (in the map: %v), want held as failed", name, test, ok)
				}
				if ran, want := len(r.runsOf(name)), slices.Contains(c.ran, name); ran > 1 || (ran == 1) != want {
					t.Errorf("%s ran %d times, want %v", name, ran, want)
				}
			}
			if !tests["TestC"].Passed || valueOf(r.runsOf("TestC")[0].env, holdVar) != otherHandover {
				t.Errorf("TestC = %+v, want recorded as ever, on its own package's fixture", tests["TestC"])
			}
			if want := "testimpact: e2e/host: " + c.says; !strings.Contains(stderr, want) || !strings.Contains(stderr, "every test of the package is held as failed and always selected") {
				t.Errorf("said %q, want %q in it", stderr, want)
			}
			if !strings.Contains(stderr, c.printed) {
				t.Errorf("said %q, want what the holder printed, %q, in it", stderr, c.printed)
			}
			for _, name := range []string{"TestA", "TestB"} {
				if notRun := "testimpact: recorded e2e/host " + name + ": FAILED, not run: "; strings.Contains(stdout, notRun) == slices.Contains(c.ran, name) {
					t.Errorf("printed %q: want %q in it only for a test that did not run", stdout, notRun)
				}
			}
			events := r.holders.log()
			for _, pkg := range []string{"e2e/host", "e2e/other"} {
				if starts, ends := count(events, "start "+pkg), count(events, "end "+pkg); starts != 1 || ends != 1 {
					t.Errorf("the holder of %s started %d times and ended %d times (%q), want once each: none is left when record returns", pkg, starts, ends, events)
				}
			}
			if stopped := slices.Contains(events, "stop e2e/host"); stopped != c.stopped {
				t.Errorf("the holder of e2e/host was stopped: %v (%q), want %v", stopped, events, c.stopped)
			}
			if strings.Contains(stdout+stderr, "pw-3f1c") {
				t.Errorf("the output holds the handover's password:\n%s%s", stdout, stderr)
			}
		})
	}
}

// count returns how often an event is in events.
func count(events []string, event string) int {
	n := 0
	for _, e := range events {
		if e == event {
			n++
		}
	}
	return n
}

// A recording that is stopped, while it waits for a holder's handover, as
// the handover comes or while a held package's tests run, closes the
// holder's input and waits for its end before record returns: no holder
// outlives it.
func TestAStoppedRecordingEndsTheHolderFirst(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		host holderRun
		// stops is the test of e2e/host that stops the recording.
		stops string
	}{
		{name: "while it waits for the handover", host: holderRun{stops: true}},
		{name: "as the handover comes", host: holderRun{stops: true, prints: []string{holdPrefix + hostHandover}}},
		{name: "while the tests run", host: holdsFine(hostHandover), stops: "TestA"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := heldPackages(t, map[string]holderRun{"e2e/host": c.host, "e2e/other": holdsFine(otherHandover)})
			if c.stops != "" {
				run := r.binary[c.stops]
				run.stops = true
				r.binary[c.stops] = run
			}
			_, stdout, stderr, err := recordHeld(t, r)
			if !fail.Has(err, codeProgram) || !strings.Contains(err.Error(), "the recording was stopped") {
				t.Fatalf("record: %v, want %s: the recording was stopped\n%s%s", err, codeProgram, stdout, stderr)
			}
			events := r.holders.log()
			for _, pkg := range []string{"e2e/host", "e2e/other"} {
				if count(events, "start "+pkg) != count(events, "end "+pkg) {
					t.Errorf("events %q: a holder of %s outlived the recording", events, pkg)
				}
			}
			if input, end := slices.Index(events, "input e2e/host (0 running)"), slices.Index(events, "end e2e/host"); input < 0 || end < input {
				t.Errorf("events %q, want the holder's input closed once no test ran, and then its end", events)
			}
		})
	}
}

// A package whose binary ends with success without a handover holds
// nothing, as a package whose tests do not use the kit's holder: its tests
// run as they would without the hold, told nothing of one.
func TestABinaryThatHoldsNothingRunsItsTestsWithoutAHolder(t *testing.T) {
	t.Parallel()
	r := heldPackages(t, map[string]holderRun{"e2e/host": holdsFine(hostHandover)})
	tests, stdout, stderr, err := recordHeld(t, r)
	if err != nil {
		t.Fatalf("record: %v\n%s%s", err, stdout, stderr)
	}
	if !tests["TestC"].Passed {
		t.Errorf("TestC = %+v, want passed", tests["TestC"])
	}
	for _, run := range r.runsOf("TestC") {
		if slices.ContainsFunc(run.env, func(pair string) bool { return strings.HasPrefix(pair, holdVar+"=") }) {
			t.Errorf("TestC was told %q, want nothing of a hold: its binary holds nothing", run.env)
		}
	}
	if want := "testimpact: e2e/other: its binary holds nothing; its tests run without a holder\n"; !strings.Contains(stdout, want) {
		t.Errorf("printed %q, want %q in it", stdout, want)
	}
	if strings.Contains(stderr, "e2e/other") {
		t.Errorf("said %q, want nothing of e2e/other: holding nothing is no failure", stderr)
	}
}

// Without kit.hold no holder starts, and each test's process is told what
// it was told before the hold existed: the file of its use, then the
// recording's catalog, and nothing else.
func TestWithoutAHoldNoHolderStarts(t *testing.T) {
	t.Parallel()
	r := heldPackages(t, map[string]holderRun{"e2e/host": holdsFine(hostHandover)})
	r.config = fixtureConfigFile(t)
	tests, stdout, stderr, err := recordHeld(t, r)
	if err != nil {
		t.Fatalf("record: %v\n%s%s", err, stdout, stderr)
	}
	if len(r.holders.calls) != 0 || len(r.holders.log()) != 3 {
		t.Errorf("holders started: %d, events %q; want none, and the three tests' runs alone", len(r.holders.calls), r.holders.log())
	}
	for _, name := range []string{"TestA", "TestB", "TestC"} {
		runs := r.runsOf(name)
		if !tests[name].Passed || len(runs) != 1 {
			t.Fatalf("%s = %+v, ran %d times; want passed, once", name, tests[name], len(runs))
		}
		var names []string
		for _, pair := range runs[0].env {
			name, _, _ := strings.Cut(pair, "=")
			names = append(names, name)
		}
		if want := []string{r.kitVar("use"), r.kitVar("catalog"), "GOCOVERDIR", coverDirVar}; !slices.Equal(names, want) {
			t.Errorf("%s was told %q, want %q", name, names, want)
		}
	}
	if strings.Contains(stdout, "holder") || strings.Contains(stdout, "holds nothing") {
		t.Errorf("printed %q, want nothing of a holder", stdout)
	}
}

// A holder's standard output is read a whole line at a time, however it is
// written: a line without its end yet is no line, and one longer than the
// limit is dropped whole, the lines after it read as ever.
func TestAHoldersOutputIsReadByWholeLines(t *testing.T) {
	t.Parallel()
	var lines []string
	w := &lineWriter{line: func(text string) { lines = append(lines, text) }}
	long := strings.Repeat("x", holdLineLimit+1)
	for _, piece := range []string{"PASS\nfixture ", "held db:pw", "\n", long[:holdLineLimit], long[holdLineLimit:] + "\nafter\n", "no end"} {
		if n, err := w.Write([]byte(piece)); n != len(piece) || err != nil {
			t.Fatalf("Write(%d bytes) = %d, %v; want every byte taken", len(piece), n, err)
		}
	}
	if want := []string{"PASS", "fixture held db:pw", "after"}; !slices.Equal(lines, want) {
		t.Errorf("lines = %q, want %q", lines, want)
	}
	var tail outputTail
	_, _ = tail.Write([]byte(strings.Repeat("a", holdOutputLimit)))
	_, _ = tail.Write([]byte("the end\n"))
	if len(tail.kept) != holdOutputLimit || !strings.HasSuffix(string(tail.kept), "aathe end\n") {
		t.Errorf("kept %d bytes ending %q, want the last %d, the end among them", len(tail.kept), tail.kept[len(tail.kept)-10:], holdOutputLimit)
	}
}
