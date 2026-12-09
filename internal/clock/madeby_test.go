// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package clock_test

import (
	"sync"
	"testing"
	"time"

	"github.com/forgecart/test-impact/internal/clock"
)

// The functions the runtime names for the two makers below: one package's
// code that waits on a pause and, around it, on the deadline of its work.
var (
	pauseMaker    = here + ".maker.timer"
	deadlineMaker = here + ".maker.deadline"
)

// deadline makes a timer of c, as a second function of the same package as
// timer.
func (maker) deadline(c clock.Clock, d time.Duration) clock.Timer { return c.NewTimer(d) }

func TestTheFakeCountsTheWaitersOfTheFunctionThatMadeThem(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	if got := fake.WaitersMadeBy(pauseMaker); got != 0 {
		t.Fatalf("WaitersMadeBy(%q) before any timer = %d, want 0", pauseMaker, got)
	}
	bound := maker{}.deadline(fake, time.Hour)
	_ = maker{}.timer(fake, time.Second)
	again := maker{}.timer(fake, 2*time.Second)
	plain := fake.NewTimer(time.Second)
	defer plain.Stop()

	for _, c := range []struct {
		maker string
		want  int
	}{
		{pauseMaker, 2},
		{deadlineMaker, 1},
		{here + ".TestTheFakeCountsTheWaitersOfTheFunctionThatMadeThem", 1},
		{here, 0},
		{"", 0},
	} {
		if got := fake.WaitersMadeBy(c.maker); got != c.want {
			t.Errorf("WaitersMadeBy(%q) = %d, want %d", c.maker, got, c.want)
		}
	}
	if got := fake.WaitersOf(here); got != 4 {
		t.Errorf("WaitersOf(%q) = %d, want 4: the package counts every function's waiters", here, got)
	}

	// A timer that fired or was stopped waits no longer.
	fake.Advance(time.Second)
	again.Stop()
	if got := fake.WaitersMadeBy(pauseMaker); got != 0 {
		t.Errorf("WaitersMadeBy(%q) after one pause fired and the other was stopped = %d, want 0", pauseMaker, got)
	}
	if got := fake.WaitersMadeBy(deadlineMaker); got != 1 {
		t.Errorf("WaitersMadeBy(%q) while the deadline waits = %d, want 1", deadlineMaker, got)
	}
	bound.Stop()
}

func TestAnAdvanceIfIsMadeOnlyWhileItsWaitStillStands(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	bound := maker{}.deadline(fake, time.Hour)
	defer bound.Stop()

	// Only the deadline waits: a move for a pause is not made, and fires
	// nothing.
	pauses := -1
	at, moved := fake.AdvanceIf(time.Second, func(madeBy func(string) int) bool {
		pauses = madeBy(pauseMaker)
		return pauses > 0
	})
	if moved || !at.Equal(start) || !fake.Now().Equal(start) || pauses != 0 {
		t.Fatalf("AdvanceIf for a pause while none waits = %s, %t (ok counted %d pauses), fake at %s; want %s, false, 0 pauses, the fake unmoved",
			at, moved, pauses, fake.Now(), start)
	}

	// A pause seen a moment before that was stopped in between moves
	// nothing either.
	stopped := maker{}.timer(fake, time.Second)
	if got := fake.WaitersMadeBy(pauseMaker); got != 1 {
		t.Fatalf("WaitersMadeBy(%q) = %d, want 1", pauseMaker, got)
	}
	stopped.Stop()
	if _, moved := fake.AdvanceIf(time.Second, func(madeBy func(string) int) bool { return madeBy(pauseMaker) > 0 }); moved {
		t.Fatal("AdvanceIf for a pause stopped before the move moved the fake, want it unmoved")
	}

	// A pause that still waits is moved for, and fires.
	pause := maker{}.timer(fake, time.Second)
	at, moved = fake.AdvanceIf(time.Second, func(madeBy func(string) int) bool { return madeBy(pauseMaker) > 0 })
	if want := start.Add(time.Second); !moved || !at.Equal(want) {
		t.Fatalf("AdvanceIf for a waiting pause = %s, %t, want %s, true", at, moved, want)
	}
	if got := received(pause.C()); len(got) != 1 || !got[0].Equal(start.Add(time.Second)) {
		t.Errorf("the pause sent %v after the move, want its deadline %s once", got, start.Add(time.Second))
	}
}

func TestAnAdvanceIfAsksAboutTheWaitersAsTheyStandOnceItsHoldLetsItGo(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	pause := maker{}.timer(fake, time.Second)
	held := make(chan struct{})
	release := make(chan time.Time)
	var once sync.Once
	fake.HoldMoves(func(clock.Move) <-chan time.Time {
		wait := (<-chan time.Time)(nil)
		once.Do(func() {
			wait = release
			close(held)
		})
		return wait
	})
	var mover sync.WaitGroup
	var moved bool
	mover.Go(func() {
		_, moved = fake.AdvanceIf(time.Second, func(madeBy func(string) int) bool { return madeBy(pauseMaker) > 0 })
	})
	<-held
	// While the move is held, the fake's lock is let go: the pause the move
	// was for ends without it.
	if !pause.Stop() {
		t.Fatal("the pause had fired before the hold let the move go, want it waiting")
	}
	close(release)
	mover.Wait()
	if moved || !fake.Now().Equal(start) {
		t.Errorf("AdvanceIf whose pause was stopped while its move was held moved %t, the fake at %s; want no move, the fake at %s", moved, fake.Now(), start)
	}
}
