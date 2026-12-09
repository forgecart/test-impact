// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package clock_test

import (
	"reflect"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/forgecart/test-impact/internal/clock"
)

// thisTest is the function the runtime names for the test of the inspector
// below, the maker of the timers and tickers its body makes.
var thisTest = here + ".TestTheInspectorIsToldWhatAMoveForwardFiresBeforeItFires"

func TestTheInspectorIsToldWhatAMoveForwardFiresBeforeItFires(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	inMethod := maker{}.timer(fake, 10*time.Second)
	fake.Advance(5 * time.Second)
	// Reset begins the timer's wait again, from the fake's time then.
	inMethod.Reset(10 * time.Second)
	ticker, err := fake.NewTicker(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer ticker.Stop()
	later := fake.NewTimer(time.Hour)
	defer later.Stop()

	var moves []clock.Move
	var sentBefore int
	fake.OnMove(func(m clock.Move) {
		moves = append(moves, m)
		sentBefore += len(inMethod.C()) + len(ticker.C()) + len(later.C())
	})
	fake.Advance(2 * time.Minute)

	from := start.Add(5 * time.Second)
	want := []clock.Move{{
		From: from,
		To:   from.Add(2 * time.Minute),
		// The ticker ticks twice in the move and is named once, at its
		// first deadline; the timer of an hour is not reached.
		Fires: []clock.Firing{
			{Maker: here + ".maker.timer", Armed: from, When: from.Add(10 * time.Second)},
			{Maker: thisTest, Armed: from, When: from.Add(time.Minute)},
		},
	}}
	if !reflect.DeepEqual(moves, want) {
		t.Fatalf("the inspector was told %+v, want %+v", moves, want)
	}
	if sentBefore != 0 {
		t.Errorf("the timers and the ticker had sent %d times when the inspector was told, want 0: it is told before the move", sentBefore)
	}
	if got := len(received(inMethod.C())); got != 1 {
		t.Errorf("the timer of the method sent %d times after the move, want 1", got)
	}

	// A ticker's next wait begins at its tick before.
	moves = nil
	fake.Advance(time.Minute)
	tick := from.Add(2 * time.Minute)
	if want := []clock.Firing{{Maker: thisTest, Armed: tick, When: tick.Add(time.Minute)}}; len(moves) != 1 || !slices.Equal(moves[0].Fires, want) {
		t.Fatalf("after a further minute the inspector was told %+v, want one move that fires %+v", moves, want)
	}

	// A move back, a move by nothing and a move after the inspector is
	// removed are not told.
	moves = nil
	fake.Advance(-time.Second)
	fake.Advance(0)
	fake.Set(fake.Now())
	fake.OnMove(nil)
	fake.Advance(time.Hour)
	if len(moves) != 0 {
		t.Errorf("the inspector was told %+v of moves back, by nothing and after its removal, want nothing", moves)
	}
}

func TestSetTellsTheInspectorOfItsMove(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	timer := fake.NewTimer(time.Minute)
	defer timer.Stop()
	var moves []clock.Move
	fake.OnMove(func(m clock.Move) { moves = append(moves, m) })
	to := start.Add(time.Hour)
	fake.Set(to)
	want := []clock.Move{{From: start, To: to, Fires: []clock.Firing{{Maker: here + ".TestSetTellsTheInspectorOfItsMove", Armed: start, When: start.Add(time.Minute)}}}}
	if !reflect.DeepEqual(moves, want) {
		t.Fatalf("Set(%s) told the inspector %+v, want %+v", to, moves, want)
	}
}

func TestAMoveWhoseInspectorEndsItsGoroutineIsNotMade(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	timer := fake.NewTimer(10 * time.Second)
	defer timer.Stop()
	fake.OnMove(func(clock.Move) { runtime.Goexit() })
	var mover sync.WaitGroup
	mover.Go(func() { fake.Advance(time.Minute) })
	mover.Wait()

	// The fake's lock was let go: its methods answer.
	if now := fake.Now(); !now.Equal(start) {
		t.Errorf("the fake stands at %s after the refused move, want %s", now, start)
	}
	if got := len(timer.C()); got != 0 {
		t.Errorf("the timer sent %d times, want 0: the move that would fire it was not made", got)
	}
	if got := fake.WaitersOf(here); got != 1 {
		t.Errorf("WaitersOf(%q) = %d after the refused move, want 1, the timer", here, got)
	}
}

func TestAHeldMoveIsMadeOnceItsHoldLetsItGo(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	// work stands for a piece of work whose deadline the move would reach.
	work := fake.NewTimer(5 * time.Second)
	asked := make(chan clock.Move, 4)
	release := make(chan time.Time)
	fake.HoldMoves(func(m clock.Move) <-chan time.Time {
		asked <- m
		if len(m.Fires) > 0 {
			return release
		}
		return nil
	})
	var mover sync.WaitGroup
	var moved time.Time
	mover.Go(func() { moved = fake.Advance(time.Minute) })

	first := <-asked
	if want := start.Add(time.Minute); !first.To.Equal(want) || len(first.Fires) != 1 {
		t.Fatalf("the hold was first asked about %+v, want the move to %s that fires the work's timer", first, want)
	}
	// While the move waits, the fake's lock is let go: the work ends and
	// stops its timer.
	if !work.Stop() {
		t.Fatal("the work's timer had fired before the hold let the move go, want it waiting")
	}
	close(release)
	mover.Wait()

	if want := start.Add(time.Minute); !moved.Equal(want) {
		t.Errorf("Advance returned %s, want %s", moved, want)
	}
	if again := <-asked; len(again.Fires) != 0 {
		t.Errorf("the hold was asked again about %+v, want the move with nothing to fire", again)
	}
	if got := len(work.C()); got != 0 {
		t.Errorf("the stopped work's timer sent %d times, want 0", got)
	}
}

func TestAHeldAdvanceCountsItsDurationFromTheTimeItIsMade(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	release := make(chan time.Time)
	held := make(chan struct{})
	var once sync.Once
	fake.HoldMoves(func(m clock.Move) <-chan time.Time {
		if !m.From.Equal(start) {
			return nil
		}
		// Only the first move is held, until the test lets it go.
		wait := (<-chan time.Time)(nil)
		once.Do(func() {
			wait = release
			close(held)
		})
		return wait
	})
	var mover sync.WaitGroup
	var moved time.Time
	mover.Go(func() { moved = fake.Advance(time.Minute) })
	<-held
	fake.Set(start.Add(time.Second))
	close(release)
	mover.Wait()
	if want := start.Add(time.Second + time.Minute); !moved.Equal(want) {
		t.Errorf("the held Advance(1m) returned %s, want %s: a minute from the fake's time when it was made", moved, want)
	}
}
