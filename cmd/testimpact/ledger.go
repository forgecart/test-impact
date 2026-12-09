// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import "sort"

// ledger says what was opened in the repository while each of the tests
// that run side by side ran. The kernel's notice of an open names no
// process (watch_linux.go), so the ledger cannot tell which test opened a
// file: it adds every notice to every test that runs when the notice is
// read. No open of a test is lost that way, and a test is also handed what
// the tests beside it opened.
//
// Why none is lost. The recorder reads the kernel's queue to its end
// (watcher.drain) before a test begins, before a test ends and in between.
// A test begins before its process exists and ends after its process has
// ended, and the kernel queues the notice of an open before the open
// returns to the process that made it. So the notice of an open a test's
// process made is read no later than at the test's end, while the test is
// still among the running ones. The kernel folds a notice into the one
// before it only while that one is unread and names the same file: the
// folded notice is read after the later of the two opens, when every test
// that made one of them still runs, for a test that ended in between read
// the earlier notice at its own end.
type ledger struct {
	// running are the tests that run, by lane.
	running map[int]*held
}

// held is what the ledger holds of one running test.
type held struct {
	opened map[string]bool
	// lost is set when the kernel dropped notices while the test ran.
	lost bool
	// beside is the most other tests that ran at a time while it ran.
	beside int
}

func newLedger() *ledger { return &ledger{running: map[int]*held{}} }

// begin starts the test of a lane. The caller has read the queue to its
// end first, so that what was opened before is not this test's.
func (l *ledger) begin(lane int) {
	l.running[lane] = &held{opened: map[string]bool{}}
	for _, test := range l.running {
		test.beside = max(test.beside, len(l.running)-1)
	}
}

// apply notes one notice: a tracked file, or a directory with its closing
// slash, was opened.
func (l *ledger) apply(file string) {
	for _, test := range l.running {
		test.opened[file] = true
	}
}

// overflow notes that the kernel dropped notices: every running test may
// have opened what no notice named.
func (l *ledger) overflow() {
	for _, test := range l.running {
		test.lost = true
	}
}

// end ends the test of a lane and returns what was opened while it ran,
// sorted, whether notices were lost, and the most other tests that ran at
// a time beside it. The caller has read the queue to its end first, after
// the test's process ended.
func (l *ledger) end(lane int) (opened []string, lost bool, beside int) {
	test := l.running[lane]
	if test == nil {
		return nil, false, 0
	}
	delete(l.running, lane)
	opened = make([]string, 0, len(test.opened))
	for file := range test.opened {
		opened = append(opened, file)
	}
	sort.Strings(opened)
	return opened, test.lost, test.beside
}
