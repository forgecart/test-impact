// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
	"github.com/forgecart/test-impact/internal/secret"
)

// A test kit may hold one fixture for every test process of a package (the
// config's kit.hold, docs/kit.md), where making one for each test would
// cost too much: a database of a cluster, say. Before the package's tests
// run, its binary runs once more, asked to run no test and told to hold by
// the hold's variable: that process, the holder, makes the fixture, writes
// one line that starts with the hold's line prefix, and waits until its
// standard input ends. The rest of that line, the handover, is the
// variable's value in every test process of the package: the kit takes the
// fixture it names in place of making one. When the package's tests have
// ended, the recorder closes the holder's input; the holder then removes
// the fixture and ends.
//
// What the holder executes is no test's: it runs without a coverage
// profile, and it opens what it opens of the repository while no test of
// the package runs (before the first starts and after the last has ended),
// which the ledger hands to no test. The fixture is state that one process
// builds and every test stands on, as the config's shared section says of
// such state: the code that builds it is declared there, and reaches every
// test that executed the kit's entry. Where the hold names a coverVar, the
// holder writes its coverage as its last act into the directory that
// variable names, and the map keeps what it executed beside the tests'
// records (holderCoverage): a change to the fixture's code then reaches
// the package's tests only through what their holder executed.
//
// The holder runs beside the package's tests and takes no lane: what it
// holds of the container's memory is in the use that admit reads. Packages
// are recorded one after another, so one holder runs at a time.
//
// The handover may hold a password: it is kept as a secret, and the line
// that carries it is left out of every output the recorder prints.

// The bounds of a hold. A holder has as long to hand its fixture over as a
// test has to run at the least (testFloor), and as long to end once its
// input is closed as a test past its limit has before the recorder stops it
// (testGrace). Past either it is stopped as such a test is: SIGQUIT, which
// makes a Go binary print every goroutine, and a kill programWaitDelay
// later, with whatever it left running.
const (
	handoverLimit = testFloor
	releaseLimit  = testGrace
)

// noTest is the -test.run of a holder: a pattern no test's name matches.
const noTest = "^$"

// holderCoverDirName is the directory in the holder's scratch directory
// that the hold's coverVar names (holderCoverage), and holderProfileName
// the text profile go tool covdata folds it into.
const (
	holderCoverDirName = "coverage-at-end"
	holderProfileName  = "holder.profile"
)

// The most of a holder's output the recorder keeps: the longest line it
// reads as one (a longer one hands nothing over), and the last bytes of
// each output it prints when the holder failed.
const (
	holdLineLimit   = 64 << 10
	holdOutputLimit = 16 << 10
)

// holderProcess is the running process of a package's holder
// (testProcesses.startHolder).
type holderProcess interface {
	// ended is closed once the process has ended, and what it left running
	// in its session has been ended with it.
	ended() <-chan struct{}
	// closeInput closes the process's standard input: the end of the hold.
	closeInput()
	// stop asks the process to quit, as a test past its limit is asked,
	// and has it killed programWaitDelay later.
	stop()
	// end waits until the process has ended and says how: its error
	// output's last bytes, err for a process that failed, killed for one a
	// kill ended, and left, the processes it left running that were ended.
	end() testEnd
}

// holding is a package's holder: its process, the handover once it wrote
// one, and the last of what it wrote to its standard output, the line of
// the handover left out.
type holding struct {
	process  holderProcess
	holds    bool
	handover secret.Value
	output   outputTail
	// cover is the holder's GOCOVERDIR, and atEnd the directory the hold's
	// coverVar names, into which the holder writes its coverage as its
	// last act; "" without a coverVar.
	cover, atEnd string
}

// printed is the last of what the holder wrote, once it has ended: its
// standard output, then its error output.
func (h *holding) printed() string {
	errors := ""
	if h.process != nil {
		errors = string(h.process.end().printed)
	}
	return string(h.output.kept) + errors
}

// runHeld records the tests of a package whose kit holds one fixture for
// them all: it starts the package's holder, runs the tests with its
// handover, and ends the hold when they have ended. A binary that ends with
// success without a handover holds nothing (its package does not use the
// kit's holder), and its tests run as they would without kit.hold. Where
// the holder hands nothing over, ends before its input was closed, or does
// not end well after, every test of the package is held as failed
// (failSetup), and the recording goes on with the next package.
func (p *pool) runHeld(names []string) ([]testimpact.Recorded, error) {
	h, why := p.hold()
	if err := p.ctx.Err(); err != nil {
		// Stopped as the fixture was handed over: the holder is ended all the
		// same, as one that handed nothing over has been.
		if h.holds {
			p.release(h)
		}
		return nil, fail.Wrap(err, codeProgram, "the recording was stopped")
	}
	switch {
	case why != "":
		return p.failSetup(names, nil, why, h.printed()), nil
	case !h.holds:
		return p.run(names)
	}
	p.env = []string{p.r.config.Kit.Hold.Var + "=" + string(h.handover.Reveal())}
	p.held = h.process.ended()
	tests, err := p.run(names)
	why = p.release(h)
	if err != nil {
		return nil, err
	}
	if why != "" {
		return p.failSetup(names, tests, why, h.printed()), nil
	}
	if held, ok := p.holderCoverage(h); ok {
		tests = append(tests, held)
	}
	return tests, nil
}

// hold starts the package's holder and waits for its handover, at most
// handoverLimit. It returns the holding, which holds once the holder handed
// its fixture over; one that does not hold has ended. why says why the
// package's tests cannot be recorded, "" where they can: with the handover,
// or without a holder where the binary ended with success without one.
func (p *pool) hold() (*holding, string) {
	r, hold := p.r, p.r.config.Kit.Hold
	h := &holding{}
	handed := make(chan string, 1)
	line := func(text string) {
		handover, ok := strings.CutPrefix(text, hold.LinePrefix)
		if !ok {
			_, _ = io.WriteString(&h.output, text+"\n")
			return
		}
		// The first handover is the one: a later line of the prefix is
		// neither taken nor printed.
		select {
		case handed <- handover:
		default:
		}
	}
	scratch := filepath.Join(p.scratch, "holder")
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return h, "its holder could not be started: " + err.Error()
	}
	began := r.clock.Now()
	// The holder and what it starts of a binary built with coverage write
	// their counters where no test's profile reads them (coverDirName says
	// why they need a directory at all): what a holder executes is no
	// test's. The directory is emptied for each package's holder, and goes
	// with the recording's scratch directory at its end.
	cover := filepath.Join(scratch, coverDirName)
	newCoverDir(cover)
	h.cover = cover
	call := testCall{
		dir: p.pkgDir, binary: p.binary, args: []string{"-test.run", noTest},
		env: append(slices.Clone(r.env), hold.Var+"="+hold.Value, "GOCOVERDIR="+cover, coverDirVar+"="+cover), scratch: scratch,
	}
	if hold.CoverVar != "" {
		// Where the holder writes its coverage as its last act: what it
		// executed, kept beside the tests' records (holderCoverage).
		h.atEnd = filepath.Join(scratch, holderCoverDirName)
		newCoverDir(h.atEnd)
		call.env = append(call.env, hold.CoverVar+"="+h.atEnd)
	}
	process, err := r.tests.startHolder(call, line)
	if err != nil {
		return h, "its holder could not be started: " + err.Error()
	}
	h.process = process
	timer := r.clock.NewTimer(handoverLimit)
	defer timer.Stop()
	var handover string
	select {
	case handover = <-handed:
	case <-process.ended():
		select {
		case handover = <-handed:
			// Handed over and ended at once: the pool starts no test, and
			// release says that it ended before its input was closed.
		default:
			if end := process.end(); end.err != nil {
				return h, "its holder ended without a line that starts with " + strconv.Quote(hold.LinePrefix) + how(end)
			}
			_, _ = fmt.Fprintf(r.stdout, "testimpact: %s: its binary holds nothing; its tests run without a holder\n", p.dir)
			return h, ""
		}
	case <-timer.C():
		p.endHolder(process)
		return h, fmt.Sprintf("its holder wrote no line that starts with %s within %s, and was stopped", strconv.Quote(hold.LinePrefix), handoverLimit)
	case <-p.ctx.Done():
		p.endHolder(process)
		return h, "the recording was stopped"
	}
	if handover == "" {
		p.endHolder(process)
		return h, "its holder's line holds nothing after " + strconv.Quote(hold.LinePrefix)
	}
	h.holds, h.handover = true, secret.FromString(handover)
	_, _ = fmt.Fprintf(r.stdout, "testimpact: %s: its holder handed its fixture over after %d ms\n", p.dir, r.clock.Now().Sub(began).Milliseconds())
	return h, ""
}

// release ends the hold once the package's tests have ended: it closes the
// holder's input and waits for its end (endHolder). It returns why the
// package's tests are not to be kept: the holder ended before its input was
// closed, did not end in time after, or failed; "" for a holder that ended
// with success once its input was closed.
func (p *pool) release(h *holding) string {
	early := false
	select {
	case <-h.process.ended():
		early = true
	default:
	}
	stopped := p.endHolder(h.process)
	h.handover.Wipe()
	end := h.process.end()
	switch {
	case early:
		return "its holder ended before its input was closed" + how(end)
	case stopped:
		return fmt.Sprintf("its holder did not end within %s after its input was closed, and was stopped", releaseLimit)
	case end.err != nil:
		return "its holder failed after its input was closed" + how(end)
	}
	ended := "testimpact: " + p.dir + ": its holder ended"
	if end.left > 0 {
		ended += fmt.Sprintf(", and %d processes it left running were ended", end.left)
	}
	_, _ = fmt.Fprintln(p.r.stdout, ended)
	return ""
}

// holderCoverage returns what the package's holder executed, as the record
// of a holder (testimpact.Recorded.Holder), where the hold names a coverVar:
// the coverage the holder wrote into that variable's directory as its last
// act, with what the processes it started of its binary left in its own
// coverage directory (processesIn), folded into a text profile by go tool
// covdata. A binary built with coverage writes nothing at its end once its
// testing.M has run (go test's own profile is written then, of the run up
// to there): only the kit can write what the holder ran after, the hold and
// the removal of the fixture among it, so a holder that wrote nothing there
// gives no record. Neither does one that started a process of its binary
// that left no coverage: the record would lack what that one executed.
// Without one, or where the coverage cannot be read, ok is false and the
// map says nothing of the holder: a change to what it builds then reaches
// the package's tests as without a record (held.go of testimpact).
func (p *pool) holderCoverage(h *holding) (testimpact.Recorded, bool) {
	r := p.r
	if h.atEnd == "" {
		return testimpact.Recorded{}, false
	}
	skip := func(why string) (testimpact.Recorded, bool) {
		_, _ = fmt.Fprintf(r.stdout, "testimpact: %s: %s; the map keeps nothing of what its holder executed\n", p.dir, why)
		return testimpact.Recorded{}, false
	}
	if entries, err := os.ReadDir(h.atEnd); err != nil || len(entries) == 0 {
		return skip("its holder wrote no coverage into the directory " + r.config.Kit.Hold.CoverVar + " named")
	}
	inputs := []string{h.atEnd}
	if entries, err := os.ReadDir(h.cover); err == nil && len(entries) > 0 {
		inputs = append(inputs, h.cover)
	}
	if left := processesIn(h.cover, h.atEnd); left.started > 0 {
		if left.lost > 0 {
			return skip(fmt.Sprintf("%d of the processes of its holder's binary left no coverage", left.lost))
		}
		if err := gather(left.files, h.cover); err != nil {
			return skip("the coverage of the processes that its holder started could not be read: " + err.Error())
		}
		inputs = []string{h.cover}
	}
	for _, dir := range inputs {
		if strings.Contains(dir, ",") {
			return skip("the directory of its holder's coverage holds a comma, which go tool covdata's -i takes for a separator")
		}
	}
	profile := filepath.Join(filepath.Dir(h.atEnd), holderProfileName)
	_ = os.Remove(profile)
	if printed, err := r.programs.output(p.ctx, p.pkgDir, true, "go", "tool", "covdata", "textfmt", "-i="+strings.Join(inputs, ","), "-o="+profile); err != nil {
		return skip("go tool covdata could not read its holder's coverage: " + tail(string(printed), 5))
	}
	rec := testimpact.Recorded{Test: testimpact.Test{Package: p.dir, Passed: true}, Holder: true}
	if _, found, err := r.readProfile(profile, false, &rec); err != nil || !found {
		return skip("its holder's coverage profile could not be read")
	}
	_, _ = fmt.Fprintf(r.stdout, "testimpact: %s: its holder executed %d functions\n", p.dir, len(rec.Funcs))
	return rec, true
}

// endHolder closes a holder's input and waits for its end, at most
// releaseLimit; a holder that still runs then is stopped, and waited for.
// It reports whether the holder had to be stopped.
func (p *pool) endHolder(process holderProcess) bool {
	process.closeInput()
	timer := p.r.clock.NewTimer(releaseLimit)
	defer timer.Stop()
	select {
	case <-process.ended():
		return false
	case <-timer.C():
	}
	select {
	case <-process.ended():
		return false
	default:
	}
	process.stop()
	<-process.ended()
	return true
}

// how says how a holder that did not end with success ended.
func how(end testEnd) string {
	switch {
	case end.killed:
		return ": it was killed"
	case end.err != nil:
		return ": it failed"
	}
	return ""
}

// failSetup holds every test of the package as failed, why saying what
// became of its holder, which printed output. A test that ran keeps what it
// did; one that did not run is recorded as failed, with nothing.
func (p *pool) failSetup(names []string, tests []testimpact.Recorded, why, output string) []testimpact.Recorded {
	r := p.r
	_, _ = fmt.Fprintf(r.stderr, "testimpact: %s: %s; every test of the package is held as failed and always selected; the holder printed:\n%s\n", p.dir, why, tail(output, 40))
	ran := map[string]bool{}
	for i := range tests {
		// A test marked to run alone keeps the mark only while it passes.
		tests[i].Passed, tests[i].Alone = false, false
		ran[tests[i].Name] = true
	}
	for _, name := range names {
		if ran[name] {
			continue
		}
		_, _ = fmt.Fprintf(r.stdout, "testimpact: recorded %s %s: FAILED, not run: %s\n", p.dir, name, why)
		tests = append(tests, testimpact.Recorded{Test: testimpact.Test{Package: p.dir, Name: name}})
	}
	return tests
}

// lineWriter is a holder's standard output as the recorder reads it: it
// hands each whole line, without its end, to line, but a line longer than
// holdLineLimit, which is dropped. A last line without its end is no line.
type lineWriter struct {
	line func(string)
	part []byte
	long bool
}

func (w *lineWriter) Write(data []byte) (int, error) {
	n := len(data)
	for {
		at := bytes.IndexByte(data, '\n')
		if at < 0 {
			w.add(data)
			return n, nil
		}
		w.add(data[:at])
		if !w.long {
			w.line(string(w.part))
		}
		w.part, w.long = w.part[:0], false
		data = data[at+1:]
	}
}

// add adds a piece of the line being written.
func (w *lineWriter) add(piece []byte) {
	if w.long || len(w.part)+len(piece) > holdLineLimit {
		w.part, w.long = w.part[:0], true
		return
	}
	w.part = append(w.part, piece...)
}

// outputTail keeps the last holdOutputLimit bytes written to it.
type outputTail struct{ kept []byte }

func (t *outputTail) Write(data []byte) (int, error) {
	t.kept = append(t.kept, data...)
	if over := len(t.kept) - holdOutputLimit; over > 0 {
		t.kept = t.kept[:copy(t.kept, t.kept[over:])]
	}
	return len(data), nil
}
