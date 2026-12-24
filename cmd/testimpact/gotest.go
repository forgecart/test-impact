// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// What go test -json says of each test (go doc test2json). A plain run
// (rest.go) is judged test by test, and go test says how a package ended:
// the tests' own ends are read from its events, and where there is none,
// what the end of the package's process says of them.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// How a test ended in a plain run.
const (
	ranPassed = "passed"
	ranFailed = "failed"
	// ranSkipped: it, or one of its subtests, skipped itself.
	ranSkipped = "skipped"
	// ranAbsent: go test ended its package well and said nothing of the
	// test: the package's TestMain ran no test, or the binary does not hold
	// it. It is no pass.
	ranAbsent = "absent"
	// ranNone: nothing says how it ended.
	ranNone = "none"
)

// ranTest is one test of a plain run and how it ended.
type ranTest struct {
	// ID is "<package> <name>".
	ID    string `json:"id"`
	Ended string `json:"ended"`
	// Millis is the test's part of the time its go test call took, the
	// building of the binaries with it.
	Millis int64 `json:"millis,omitempty"`
	// Why says what a test ended by that did not say so itself.
	Why string `json:"why,omitempty"`
	// Package is set where the whole package failed, and the test with it:
	// what one of its tests does when it runs again, each does.
	Package bool `json:"package,omitempty"`
	// Seed is how a failed test failed in Seed (testimpact.SeedFailure), and
	// Output what is kept of what it printed (kept), for tell.
	Seed   string `json:"seed,omitempty"`
	Output string `json:"output,omitempty"`
	// Run and Skip are the names of the -run or the -skip pattern a failed
	// test's package ran with: by them it runs again beside the same tests.
	Run  []string `json:"run,omitempty"`
	Skip []string `json:"skip,omitempty"`
}

// testEvent is one line of go test -json.
type testEvent struct {
	Action  string
	Package string
	Test    string
	Output  string
	Elapsed float64
	// ImportPath names the package a line of a build's output is of, and
	// FailedBuild, on a package's end, the one whose build failed.
	ImportPath  string
	FailedBuild string
}

// keptOutput bounds what is kept of the output of one test, or of one
// package outside its tests: its end.
const keptOutput = 256 << 10

// lastText keeps the end of a text.
type lastText struct{ data []byte }

func (t *lastText) add(text string) {
	t.data = append(t.data, text...)
	if len(t.data) > 2*keptOutput {
		t.data = append([]byte(nil), t.data[len(t.data)-keptOutput:]...)
	}
}

func (t *lastText) String() string { return string(t.data) }

// testState is what the events said of one top-level test.
type testState struct {
	text lastText
	// started is set once it ran. running is set until it ends, but for as
	// long as it waits for the other tests to end (t.Parallel): what ended
	// the process while it waited was not this test.
	started, running bool
	ended            bool
	failed, skipped  bool
	elapsed          float64
	// waited is set once it waited so.
	waited bool
}

// packageState is what the events said of one package.
type packageState struct {
	tests map[string]*testState
	// text is what it printed outside its tests, and the output of its
	// build.
	text lastText
	// ended is the Action of the package's end: pass, fail or skip; "" for
	// one that go test did not name.
	ended       string
	elapsed     float64
	failedBuild bool
	// timedOut is set where the package passed its -timeout.
	timedOut bool
	// failed is the last test that failed, and outlived is set once the
	// process went on after it: where that test ended the process, no other
	// starts, and, unless it had waited for the others itself, none that
	// waits goes on.
	failed   *testState
	outlived bool
}

func (p *packageState) test(name string) *testState {
	t := p.tests[name]
	if t == nil {
		t = &testState{}
		p.tests[name] = t
	}
	return t
}

// testStream reads the output of one go test -json call. A line that is no
// event (go's own, before the first package) is passed on to other.
type testStream struct {
	// dirOf returns the directory of a package by its import path.
	dirOf    func(importPath string) (string, bool)
	other    io.Writer
	packages map[string]*packageState
	// builds are the outputs of the builds that failed, by ImportPath.
	builds map[string]*lastText
	line   []byte
}

func newTestStream(dirOf func(string) (string, bool), other io.Writer) *testStream {
	return &testStream{dirOf: dirOf, other: other, packages: map[string]*packageState{}, builds: map[string]*lastText{}}
}

// Write takes the next bytes of the output, whole lines or not.
func (s *testStream) Write(data []byte) (int, error) {
	s.line = append(s.line, data...)
	for {
		at := bytes.IndexByte(s.line, '\n')
		if at < 0 {
			return len(data), nil
		}
		s.event(s.line[:at+1])
		s.line = s.line[at+1:]
	}
}

// end takes a last line without its newline, as a stopped go test leaves.
func (s *testStream) end() {
	if len(s.line) > 0 {
		s.event(append(s.line, '\n'))
		s.line = nil
	}
}

func (s *testStream) event(line []byte) {
	var e testEvent
	if len(line) == 0 || line[0] != '{' || json.Unmarshal(line, &e) != nil || e.Action == "" {
		_, _ = s.other.Write(line)
		return
	}
	if e.Package == "" {
		if e.Action == "build-output" {
			if s.builds[e.ImportPath] == nil {
				s.builds[e.ImportPath] = &lastText{}
			}
			s.builds[e.ImportPath].add(e.Output)
		}
		return
	}
	dir, ok := s.dirOf(e.Package)
	if !ok {
		// A package go could not name by its import path (it is not there).
		dir = e.Package
	}
	p := s.packages[dir]
	if p == nil {
		p = &packageState{tests: map[string]*testState{}}
		s.packages[dir] = p
	}
	if e.Action == "output" && strings.HasPrefix(e.Output, timedOut) {
		p.timedOut = true
	}
	if e.Test == "" {
		switch e.Action {
		case "output":
			p.text.add(e.Output)
		case "pass", "fail", "skip":
			p.ended, p.elapsed = e.Action, e.Elapsed
			if e.FailedBuild != "" {
				p.failedBuild = true
				if out := s.builds[e.FailedBuild]; out != nil {
					p.text = *out
				}
			}
		}
		return
	}
	name, _, sub := strings.Cut(e.Test, "/")
	t := p.test(name)
	switch e.Action {
	case "output":
		t.text.add(e.Output)
	case "skip":
		// A subtest that skipped itself counts for its test, as it does in
		// a recording.
		t.skipped = true
	}
	if sub {
		return
	}
	switch e.Action {
	case "run":
		t.started, t.running, t.ended = true, true, false
		p.outlived = true
	case "pause":
		t.running, t.waited = false, true
	case "cont":
		t.running = true
		if p.failed != nil && !p.failed.waited {
			p.outlived = true
		}
	case "pass", "skip", "fail":
		t.running, t.ended = false, true
		t.elapsed += e.Elapsed
		if e.Action == "fail" {
			t.failed = true
			p.failed, p.outlived = t, false
		} else if !t.failed {
			t.text = lastText{}
		}
	}
}

// withSeen are the tests due of a package and those go test ran beside them
// that no test file of the tree declares: they are judged as the others are.
func (p *packageState) withSeen(due []string) []string {
	if p == nil {
		return due
	}
	due = slices.Clone(due)
	for name := range p.tests {
		if !slices.Contains(due, name) {
			due = append(due, name)
		}
	}
	slices.Sort(due)
	return due
}

// judge says how each of the tests due of a package ended, by what one go
// test call said of it, and names those that are to run again. gone says,
// where go test ended without a word of the package, why.
//
// A test that said how it ended is taken by its word. Of the others:
//
//   - The package's build failed, or its process ended before any test ran:
//     each failed. None of them can pass as the tree stands.
//   - The process ended before its last test did (a panic, os.Exit, the
//     time limit): what was running then failed, and what had not had its
//     turn runs again. Where another test failed in the same process, and
//     nothing shows that the process went on after it (outlived), that one
//     may have ended it, and those that were running run again too.
//   - The package failed though each of its tests ended and none failed:
//     TestMain failed it, or what runs after the tests. Any of them may be
//     what it failed for, so each failed.
//   - The package ended well: nothing ran the test (ranAbsent).
func (p *packageState) judge(due []string, gone string) (done map[string]ranTest, again []string) {
	done = map[string]ranTest{}
	say := func(name, ended, why string) { done[name] = ranTest{Ended: ended, Why: why} }
	withPackage := func(name, why string) { done[name] = ranTest{Ended: ranFailed, Why: why, Package: true} }
	if p == nil || p.ended == "" {
		for _, name := range due {
			say(name, ranNone, gone)
			if p != nil {
				if t := p.tests[name]; t != nil && t.ended {
					say(name, t.result(), "")
				}
			}
		}
		return done, nil
	}
	// What the package's tests, those not due among them, say of its end.
	started := false
	var running []string
	for name, t := range p.tests {
		started = started || t.started
		if t.running {
			running = append(running, name)
		}
	}
	slices.Sort(running)
	var open []string
	for _, name := range due {
		if t := p.tests[name]; t != nil && t.ended {
			say(name, t.result(), "")
			continue
		}
		open = append(open, name)
	}
	switch {
	case p.ended != "fail":
		for _, name := range open {
			say(name, ranAbsent, "go test ended its package well and ran no such test")
		}
	case !started:
		why := "the process of its package ended before its first test"
		if p.failedBuild {
			why = "its package does not build, or go vet refuses it"
		}
		for _, name := range due {
			withPackage(name, why)
		}
	case len(open) == 0 && len(running) == 0:
		if p.failed == nil {
			for _, name := range due {
				if done[name].Ended != ranSkipped {
					withPackage(name, "its package failed though none of its tests did (TestMain, or what runs after the tests): it may be any of them")
				}
			}
		}
	case p.failed != nil && !p.timedOut && (!p.outlived || len(running) == 0):
		again = open
	default:
		why := "it was running when the process of its package ended"
		if p.timedOut {
			why = "it was running when its package passed its time limit"
		}
		for _, name := range open {
			switch {
			case slices.Contains(running, name):
				say(name, ranFailed, why)
			case len(running) == 0:
				withPackage(name, "the process of its package ended before it did, and no test was running")
			default:
				again = append(again, name)
			}
		}
	}
	return done, again
}

// printed is what a failed test printed and, where it did not say itself that
// it failed, what its package printed outside its tests after that.
func (p *packageState) printed(name string) string {
	text := ""
	if t := p.tests[name]; t != nil {
		if text = t.text.String(); t.failed {
			return text
		}
	}
	return text + p.text.String()
}

// result is how a test that said its end ended.
func (t *testState) result() string {
	switch {
	case t.failed:
		return ranFailed
	case t.skipped:
		return ranSkipped
	}
	return ranPassed
}

// times deals the time a go test call took over the tests that ran in it:
// what the building of the binaries and go itself took beside the packages'
// own times in equal parts to the packages, and each package's part to its
// tests by the time each took. Packages that ran side by side took less
// together than each for itself: their times are cut alike. So the parts of
// all tests add up to the call's time, which the next deal of the rest goes
// by.
func (s *testStream) times(took int64) map[string]int64 {
	var sum float64
	ran := 0
	for _, p := range s.packages {
		if len(p.tests) > 0 {
			sum += p.elapsed * 1000
			ran++
		}
	}
	parts := map[string]int64{}
	if ran == 0 {
		return parts
	}
	for dir, p := range s.packages {
		if len(p.tests) == 0 {
			continue
		}
		part := p.elapsed * 1000
		if float64(took) >= sum {
			part += (float64(took) - sum) / float64(ran)
		} else {
			part *= float64(took) / sum
		}
		var all float64
		for _, t := range p.tests {
			all += t.elapsed*1000 + 1
		}
		for name, t := range p.tests {
			parts[dir+" "+name] = max(int64(part*(t.elapsed*1000+1)/all), 1)
		}
	}
	return parts
}

// patternOf is a -run or -skip pattern of exactly the named tests.
func patternOf(names []string) string { return "^(" + strings.Join(names, "|") + ")$" }

// shownPattern is a pattern as a log line shows it: whole, or its first
// names and how many more there are.
func shownPattern(names []string) string {
	const shown = 8
	if len(names) <= shown {
		return patternOf(names)
	}
	return fmt.Sprintf("^(%s|... %d more)$", strings.Join(names[:shown], "|"), len(names)-shown)
}
