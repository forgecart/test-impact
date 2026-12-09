// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"slices"
	"testing"
)

// An open whose notice is read while two tests run is counted for both: no
// notice says which of them opened the file.
func TestAnOpenWhileTwoTestsRunReachesBoth(t *testing.T) {
	t.Parallel()
	l := newLedger()
	l.begin(0)
	l.begin(1)
	l.apply("e2e/host/data/row.txt")
	first, lost, beside := l.end(0)
	if !slices.Equal(first, []string{"e2e/host/data/row.txt"}) || lost || beside != 1 {
		t.Errorf("the first test: %q, lost %v, beside %d; want the file, nothing lost, 1 beside", first, lost, beside)
	}
	second, lost, beside := l.end(1)
	if !slices.Equal(second, []string{"e2e/host/data/row.txt"}) || lost || beside != 1 {
		t.Errorf("the second test: %q, lost %v, beside %d; want the file, nothing lost, 1 beside", second, lost, beside)
	}
}

// What was opened before a test began is not the test's, and what is
// opened after it ended is not either: the recorder reads the queue to its
// end at both moments.
func TestATestIsHandedOnlyWhatWasOpenedWhileItRan(t *testing.T) {
	t.Parallel()
	l := newLedger()
	l.begin(0)
	l.apply("a.txt")
	l.begin(1)
	l.apply("b.txt")
	l.apply("dir/")
	l.apply("b.txt")
	first, _, firstBeside := l.end(0)
	l.apply("c.txt")
	second, _, secondBeside := l.end(1)
	if want := []string{"a.txt", "b.txt", "dir/"}; !slices.Equal(first, want) {
		t.Errorf("the first test was handed %q, want %q", first, want)
	}
	if want := []string{"b.txt", "c.txt", "dir/"}; !slices.Equal(second, want) {
		t.Errorf("the second test was handed %q, want %q: not a.txt, opened before it began", second, want)
	}
	if firstBeside != 1 || secondBeside != 1 {
		t.Errorf("beside = %d and %d, want 1 and 1", firstBeside, secondBeside)
	}
	// Nothing runs: an open now is nobody's.
	l.apply("d.txt")
	l.begin(0)
	alone, lost, beside := l.end(0)
	if len(alone) != 0 || lost || beside != 0 {
		t.Errorf("a test begun after an open: %q, lost %v, beside %d; want nothing, and nothing beside it", alone, lost, beside)
	}
}

// Notices the kernel dropped may have named any running test's open: each
// of them is marked, and no test that began after.
func TestDroppedNoticesMarkEveryRunningTest(t *testing.T) {
	t.Parallel()
	l := newLedger()
	l.begin(0)
	l.begin(1)
	l.overflow()
	_, firstLost, _ := l.end(0)
	l.begin(2)
	_, secondLost, _ := l.end(1)
	_, thirdLost, _ := l.end(2)
	if !firstLost || !secondLost || thirdLost {
		t.Errorf("lost = %v, %v, %v; want the two that ran marked and the one begun after not", firstLost, secondLost, thirdLost)
	}
}

// Beside is the most other tests that ran at one time while a test ran,
// not how many ran in all.
func TestBesideIsTheMostTestsAtOneTime(t *testing.T) {
	t.Parallel()
	l := newLedger()
	l.begin(0)
	l.begin(1)
	l.end(1)
	l.begin(1)
	l.end(1)
	l.begin(1)
	l.begin(2)
	_, _, short := l.end(2)
	_, _, last := l.end(1)
	_, _, long := l.end(0)
	if long != 2 || short != 2 || last != 2 {
		t.Errorf("beside = %d, %d and %d; want 2 for each: three ran at one time, never four", long, short, last)
	}
	l.begin(5)
	if _, _, beside := l.end(5); beside != 0 {
		t.Errorf("beside of a test that ran alone = %d, want 0", beside)
	}
	// A lane that holds no test ends nothing.
	if opened, lost, beside := l.end(9); opened != nil || lost || beside != 0 {
		t.Errorf("the end of a lane without a test = %q, %v, %d; want nothing", opened, lost, beside)
	}
}
