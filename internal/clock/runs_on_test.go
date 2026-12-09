// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package clock_test

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/fail"
)

// The tests below that wait in real time run in a testing/synctest bubble,
// where the time package's timers follow the bubble's virtual time: a wait
// of a second takes no time on the machine, and each time a Clock of
// RunsOnAfter sends once it runs on is exact.

// The functions the runtime names for the makers of a pod's waits below.
var (
	podTimerMaker  = here + ".podTimer"
	podTickerMaker = here + ".podTicker"
)

// podTimer makes a timer of c, as a pod's program asks its pod's clock.
func podTimer(c clock.Clock, d time.Duration) clock.Timer { return c.NewTimer(d) }

// podTicker makes a ticker of c, as a pod's program asks its pod's clock.
func podTicker(t *testing.T, c clock.Clock, period time.Duration) clock.Ticker {
	t.Helper()
	ticker, err := c.NewTicker(period)
	if err != nil {
		t.Fatalf("NewTicker(%s): %v", period, err)
	}
	return ticker
}

// realWait waits d of real time (in a bubble, of the bubble's time).
func realWait(d time.Duration) { <-clock.System().NewTimer(d).C() }

func TestARunOnClockIsTheFakeUntilItsContextEnds(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	clk, keep := fake.RunsOnAfter(ctx)
	defer keep()

	timer := podTimer(clk, time.Second)
	ticker := podTicker(t, clk, 2*time.Second)
	defer ticker.Stop()
	for _, c := range []struct {
		maker string
		want  int
	}{
		{podTimerMaker, 1},
		{podTickerMaker, 1},
		{here + ".TestARunOnClockIsTheFakeUntilItsContextEnds", 0},
	} {
		if got := fake.WaitersMadeBy(c.maker); got != c.want {
			t.Errorf("WaitersMadeBy(%q) of the fake = %d, want %d: the Clock's waiters are the fake's, counted for the function that asked", c.maker, got, c.want)
		}
	}
	if got := fake.WaitersOf(here); got != 2 {
		t.Errorf("WaitersOf(%q) of the fake = %d, want 2", here, got)
	}
	if got := clk.Now(); !got.Equal(start) {
		t.Errorf("Now() of the Clock = %s, want the fake's %s", got, start)
	}

	// A move of the fake fires them, at their deadlines.
	fake.Advance(time.Second)
	if got, want := received(timer.C()), []time.Time{start.Add(time.Second)}; !slices.Equal(got, want) {
		t.Errorf("the timer after a move of the fake by its wait sent %v, want %v", got, want)
	}
	if got := fake.WaitersMadeBy(podTimerMaker); got != 0 {
		t.Errorf("WaitersMadeBy(%q) once the timer fired = %d, want 0", podTimerMaker, got)
	}
	fake.Advance(3 * time.Second)
	if got, want := received(ticker.C()), []time.Time{start.Add(2 * time.Second), start.Add(4 * time.Second)}; !slices.Equal(got, want) {
		t.Errorf("the ticker after a move of the fake by two periods sent %v, want %v", got, want)
	}
	if got, want := clk.Now(), start.Add(4*time.Second); !got.Equal(want) {
		t.Errorf("Now() of the Clock after the moves = %s, want the fake's %s", got, want)
	}
}

func TestARunOnClockRunsOnInRealTimeOnceItsContextEnded(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		fake := clock.NewFake(start)
		ctx, cancel := context.WithCancel(t.Context())
		clk, keep := fake.RunsOnAfter(ctx)
		defer keep()
		own := maker{}.deadline(fake, time.Hour)
		defer own.Stop()
		before := podTimer(clk, 3*time.Second)
		ticker := podTicker(t, clk, 2*time.Second)
		defer ticker.Stop()
		end := fake.Advance(time.Second)

		cancel()
		synctest.Wait()
		// The watch of the context ran: the Clock's waiters left the fake;
		// the fake's own timer still waits, and the fake did not move.
		if got := fake.WaitersMadeBy(podTimerMaker) + fake.WaitersMadeBy(podTickerMaker); got != 0 {
			t.Errorf("the Clock's waiters on the fake once its context ended = %d, want 0", got)
		}
		after := podTimer(clk, 500*time.Millisecond)
		if got := fake.WaitersMadeBy(podTimerMaker); got != 0 {
			t.Errorf("WaitersMadeBy(%q) of the fake with a timer made after the end = %d, want 0: it waits in real time", podTimerMaker, got)
		}
		for _, c := range []struct {
			what string
			ch   <-chan time.Time
			want time.Time
		}{
			{"the timer made after the end", after.C(), end.Add(500 * time.Millisecond)},
			{"the ticker's first tick, the rest of its period", ticker.C(), start.Add(2 * time.Second)},
			{"the timer made before the end, the rest of its wait", before.C(), start.Add(3 * time.Second)},
			{"the ticker's second tick, a period later", ticker.C(), start.Add(4 * time.Second)},
		} {
			if got := <-c.ch; !got.Equal(c.want) {
				t.Errorf("%s sent %s, want %s", c.what, got, c.want)
			}
		}
		if got, want := clk.Now(), start.Add(4*time.Second); !got.Equal(want) {
			t.Errorf("Now() of the Clock three seconds after the end = %s, want %s: the fake's time at the end plus the real time since", got, want)
		}
		if got := received(before.C()); len(got) != 0 {
			t.Errorf("the timer made before the end sent again: %v", got)
		}
		if got := fake.Now(); !got.Equal(end) {
			t.Errorf("Now() of the fake = %s, want %s: the Clock running on does not move it", got, end)
		}
		if got := fake.WaitersMadeBy(deadlineMaker); got != 1 {
			t.Errorf("WaitersMadeBy(%q), the fake's own timer = %d, want 1: a waiter not made through the Clock stays", deadlineMaker, got)
		}
	})
}

func TestStopOfARunOnTimerKeepsItsContractOnceTheClockRunsOn(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		fake := clock.NewFake(start)
		ctx, cancel := context.WithCancel(t.Context())
		clk, keep := fake.RunsOnAfter(ctx)
		defer keep()
		waiting := podTimer(clk, 2*time.Second)
		unread := podTimer(clk, time.Second)
		read := podTimer(clk, time.Second)

		cancel()
		synctest.Wait()
		if !waiting.Stop() {
			t.Errorf("Stop of a timer that waits in real time = false, want true")
		}
		<-read.C()
		synctest.Wait()
		if !unread.Stop() {
			t.Errorf("Stop of a timer whose time came and was not received = false, want true: Stop dropped it")
		}
		if got := received(unread.C()); len(got) != 0 {
			t.Errorf("the timer stopped with its time unreceived still sent %v", got)
		}
		if read.Stop() {
			t.Errorf("Stop of a timer whose time was received = true, want false")
		}
		// Nothing comes once the stopped timer's deadline has passed.
		realWait(5 * time.Second)
		if got := received(waiting.C()); len(got) != 0 {
			t.Errorf("the timer stopped before its deadline sent %v after its deadline", got)
		}
		if waiting.Stop() {
			t.Errorf("Stop of a stopped timer = true, want false")
		}
	})
}

func TestResetOfARunOnTimerMovesItsWaitBeforeAndAfterTheEnd(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		fake := clock.NewFake(start)
		ctx, cancel := context.WithCancel(t.Context())
		clk, keep := fake.RunsOnAfter(ctx)
		defer keep()

		// Before the end it is the fake's timer.
		timer := podTimer(clk, time.Hour)
		if !timer.Reset(time.Second) {
			t.Errorf("Reset of a timer waiting on the fake = false, want true")
		}
		fake.Advance(time.Second)
		if got, want := received(timer.C()), []time.Time{start.Add(time.Second)}; !slices.Equal(got, want) {
			t.Fatalf("the timer set again to a second sent %v once the fake moved a second, want %v", got, want)
		}
		if timer.Reset(2 * time.Second) {
			t.Errorf("Reset of a timer whose time was received = true, want false")
		}
		if got := fake.WaitersMadeBy(podTimerMaker); got != 1 {
			t.Errorf("WaitersMadeBy(%q) of the fake after the Reset = %d, want 1", podTimerMaker, got)
		}
		pending := podTimer(clk, time.Second)
		end := fake.Advance(time.Second)

		// After it, Reset moves the real wait; and the time a timer sent on
		// the fake and nobody received is dropped, not received after it.
		cancel()
		synctest.Wait()
		if !timer.Reset(3 * time.Second) {
			t.Errorf("Reset of a timer that waits in real time = false, want true")
		}
		if !pending.Reset(time.Second) {
			t.Errorf("Reset of a timer whose time from before the end was not received = false, want true")
		}
		for _, c := range []struct {
			what string
			ch   <-chan time.Time
			want time.Time
		}{
			{"the timer whose time came on the fake, set again after the end", pending.C(), end.Add(time.Second)},
			{"the timer set again after the end, not at the rest of its first wait", timer.C(), end.Add(3 * time.Second)},
		} {
			if got := <-c.ch; !got.Equal(c.want) {
				t.Errorf("%s sent %s, want %s", c.what, got, c.want)
			}
		}
		if timer.Reset(0) {
			t.Errorf("Reset(0) of a timer whose time was received = true, want false")
		}
		if got, want := received(timer.C()), []time.Time{end.Add(3 * time.Second)}; !slices.Equal(got, want) {
			t.Errorf("the timer set again to zero sent %v, want %v at once: the Clock's time", got, want)
		}
	})
}

func TestATickerOfARunOnClockStopsAndResetsAcrossTheEnd(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		fake := clock.NewFake(start)
		ctx, cancel := context.WithCancel(t.Context())
		clk, keep := fake.RunsOnAfter(ctx)
		defer keep()
		// Before the end: one ticker is set again on the fake to four
		// seconds, and two tick every two seconds.
		reset := podTicker(t, clk, time.Hour)
		defer reset.Stop()
		if err := reset.Reset(4 * time.Second); err != nil {
			t.Fatalf("Reset(4s) of a ticker on the fake: %v", err)
		}
		stopped := podTicker(t, clk, 2*time.Second)
		moved := podTicker(t, clk, 2*time.Second)
		defer moved.Stop()
		end := fake.Advance(time.Second)

		// After it, one is stopped and one set again to five seconds.
		cancel()
		synctest.Wait()
		stopped.Stop()
		if err := moved.Reset(5 * time.Second); err != nil {
			t.Fatalf("Reset(5s) of a ticker that ticks in real time: %v", err)
		}
		for _, c := range []struct {
			what string
			ch   <-chan time.Time
			want time.Time
		}{
			{"the ticker set again before the end, the rest of its new period", reset.C(), start.Add(4 * time.Second)},
			{"the ticker set again after the end, a new period from the end", moved.C(), end.Add(5 * time.Second)},
			{"the ticker set again before the end, a new period later", reset.C(), start.Add(8 * time.Second)},
			{"the ticker set again after the end, a new period later", moved.C(), end.Add(10 * time.Second)},
			{"the ticker set again before the end, two new periods later", reset.C(), start.Add(12 * time.Second)},
		} {
			if got := <-c.ch; !got.Equal(c.want) {
				t.Errorf("%s sent %s, want %s", c.what, got, c.want)
			}
		}
		if got := received(stopped.C()); len(got) != 0 {
			t.Errorf("the ticker stopped after the end sent %v in the eleven seconds since, want nothing", got)
		}
		if got := received(moved.C()); len(got) != 0 {
			t.Errorf("the ticker set again after the end sent %v besides its new ticks, want nothing", got)
		}
		if got := fake.WaitersMadeBy(podTickerMaker); got != 0 {
			t.Errorf("WaitersMadeBy(%q) of the fake after the end = %d, want 0: the tickers tick in real time", podTickerMaker, got)
		}
	})
}

func TestARunOnClockRefusesATickerPeriodOfZeroOrLessBeforeAndAfterTheEnd(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		fake := clock.NewFake(start)
		ctx, cancel := context.WithCancel(t.Context())
		clk, keep := fake.RunsOnAfter(ctx)
		defer keep()
		ticker := podTicker(t, clk, 2*time.Second)
		defer ticker.Stop()
		refused := func(when string) {
			t.Helper()
			for _, period := range []time.Duration{0, -time.Second} {
				if got, err := clk.NewTicker(period); !fail.Has(err, clock.CodePeriod) || got != nil {
					t.Errorf("%s: NewTicker(%s) = %v, %v, want no ticker and %s", when, period, got, err, clock.CodePeriod)
				}
				if err := ticker.Reset(period); !fail.Has(err, clock.CodePeriod) {
					t.Errorf("%s: Reset(%s) of a ticker = %v, want %s", when, period, err, clock.CodePeriod)
				}
			}
		}

		// A refused Reset changes nothing: the ticker keeps its period.
		refused("before the end")
		fake.Advance(2 * time.Second)
		if got, want := received(ticker.C()), []time.Time{start.Add(2 * time.Second)}; !slices.Equal(got, want) {
			t.Errorf("the ticker after refused Resets and a move of the fake by its period sent %v, want %v", got, want)
		}
		cancel()
		synctest.Wait()
		refused("after the end")
		if got, want := <-ticker.C(), start.Add(4*time.Second); !got.Equal(want) {
			t.Errorf("the ticker after refused Resets once the Clock runs on sent %s, want %s: a period after its last tick", got, want)
		}
		if got := fake.WaitersMadeBy(podTickerMaker); got != 0 {
			t.Errorf("WaitersMadeBy(%q) of the fake after refused NewTicker calls = %d, want 0", podTickerMaker, got)
		}
	})
}

func TestTheStopFuncBeforeTheEndKeepsTheClockTheFakes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		fake := clock.NewFake(start)
		ctx, cancel := context.WithCancel(t.Context())
		clk, keep := fake.RunsOnAfter(ctx)
		timer := podTimer(clk, time.Second)
		ticker := podTicker(t, clk, time.Second)
		defer ticker.Stop()

		keep()
		cancel()
		synctest.Wait()
		later := podTimer(clk, time.Second)
		if got := fake.WaitersMadeBy(podTimerMaker); got != 2 {
			t.Errorf("WaitersMadeBy(%q) of the fake once the context ended after the stop func = %d, want 2: the timers made before and after it wait on the fake", podTimerMaker, got)
		}
		if got := fake.WaitersMadeBy(podTickerMaker); got != 1 {
			t.Errorf("WaitersMadeBy(%q) of the fake once the context ended after the stop func = %d, want 1", podTickerMaker, got)
		}
		realWait(time.Minute)
		for what, ch := range map[string]<-chan time.Time{"timer": timer.C(), "ticker": ticker.C(), "later timer": later.C()} {
			if got := received(ch); len(got) != 0 {
				t.Errorf("the %s sent %v in real time, want nothing: the Clock is the fake's", what, got)
			}
		}
		if got := clk.Now(); !got.Equal(start) {
			t.Errorf("Now() of the Clock a minute after the end = %s, want the fake's %s", got, start)
		}
		fake.Advance(time.Second)
		for what, ch := range map[string]<-chan time.Time{"timer": timer.C(), "ticker": ticker.C(), "later timer": later.C()} {
			if got, want := received(ch), []time.Time{start.Add(time.Second)}; !slices.Equal(got, want) {
				t.Errorf("the %s sent %v once the fake moved a second, want %v", what, got, want)
			}
		}
		keep()
	})
}

func TestTheStopFuncAfterTheEndPutsTheRealWaitersBackOnTheFake(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		fake := clock.NewFake(start)
		ctx, cancel := context.WithCancel(t.Context())
		clk, keep := fake.RunsOnAfter(ctx)
		timer := podTimer(clk, 3*time.Second)
		ticker := podTicker(t, clk, 2*time.Second)
		defer ticker.Stop()

		cancel()
		synctest.Wait()
		realWait(time.Second)
		keep()
		// Each waits on the fake again for the rest of its wait: the timer
		// two seconds, the ticker one.
		if got := fake.WaitersMadeBy(podTimerMaker); got != 1 {
			t.Errorf("WaitersMadeBy(%q) of the fake after the stop func = %d, want 1", podTimerMaker, got)
		}
		if got := fake.WaitersMadeBy(podTickerMaker); got != 1 {
			t.Errorf("WaitersMadeBy(%q) of the fake after the stop func = %d, want 1", podTickerMaker, got)
		}
		later := podTimer(clk, time.Second)
		if got := fake.WaitersMadeBy(podTimerMaker); got != 2 {
			t.Errorf("WaitersMadeBy(%q) of the fake with a timer made after the stop func = %d, want 2", podTimerMaker, got)
		}
		if got := clk.Now(); !got.Equal(start) {
			t.Errorf("Now() of the Clock after the stop func = %s, want the fake's %s", got, start)
		}
		realWait(time.Minute)
		for what, ch := range map[string]<-chan time.Time{"timer": timer.C(), "ticker": ticker.C(), "later timer": later.C()} {
			if got := received(ch); len(got) != 0 {
				t.Errorf("the %s sent %v in real time after the stop func, want nothing", what, got)
			}
		}
		for i, step := range []struct {
			timer, ticker, later []time.Time
		}{
			{nil, []time.Time{start.Add(time.Second)}, []time.Time{start.Add(time.Second)}},
			{[]time.Time{start.Add(2 * time.Second)}, nil, nil},
			{nil, []time.Time{start.Add(3 * time.Second)}, nil},
		} {
			fake.Advance(time.Second)
			if got := received(timer.C()); !slices.Equal(got, step.timer) {
				t.Errorf("move %d of the fake: the timer sent %v, want %v", i+1, got, step.timer)
			}
			if got := received(ticker.C()); !slices.Equal(got, step.ticker) {
				t.Errorf("move %d of the fake: the ticker sent %v, want %v", i+1, got, step.ticker)
			}
			if got := received(later.C()); !slices.Equal(got, step.later) {
				t.Errorf("move %d of the fake: the later timer sent %v, want %v", i+1, got, step.later)
			}
		}
		keep()
	})
}

func TestWaitersArmedWhileTheContextEndsAllFire(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		type wait struct {
			ch   <-chan time.Time
			stop func()
		}
		const arms = 8
		for round := range 100 {
			fake := clock.NewFake(start)
			ctx, cancel := context.WithCancel(t.Context())
			clk, keep := fake.RunsOnAfter(ctx)
			waits := make(chan wait, arms)
			var arming sync.WaitGroup
			for i := range arms {
				arming.Go(func() {
					if i%2 == 0 {
						timer := clk.NewTimer(time.Second)
						waits <- wait{ch: timer.C(), stop: func() { timer.Stop() }}
						return
					}
					ticker, err := clk.NewTicker(time.Second)
					if err != nil {
						t.Errorf("round %d: NewTicker: %v", round, err)
						return
					}
					waits <- wait{ch: ticker.C(), stop: ticker.Stop}
				})
			}
			cancel()
			arming.Wait()
			close(waits)
			n := 0
			for w := range waits {
				n++
				bound := clock.System().NewTimer(time.Minute)
				select {
				case <-w.ch:
				case <-bound.C():
					t.Errorf("round %d: a waiter armed while the context ended did not fire within a minute of real time", round)
				}
				bound.Stop()
				w.stop()
			}
			if n != arms {
				t.Errorf("round %d: %d waiters armed, want %d", round, n, arms)
			}
			if got := fake.Waiters(); got != 0 {
				t.Errorf("round %d: %d waiters left on the fake, want 0", round, got)
			}
			keep()
		}
	})
}

func TestARunOnClockOfAnEndedContextRunsInRealTimeFromItsFirstCall(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		fake := clock.NewFake(start)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		clk, keep := fake.RunsOnAfter(ctx)
		defer keep()

		timer := podTimer(clk, time.Second)
		if got := fake.WaitersMadeBy(podTimerMaker); got != 0 {
			t.Errorf("WaitersMadeBy(%q) of the fake = %d, want 0: the Clock runs in real time", podTimerMaker, got)
		}
		if got, want := received(podTimer(clk, 0).C()), []time.Time{start}; !slices.Equal(got, want) {
			t.Errorf("a timer of zero sent %v, want %v at once", got, want)
		}
		if got, want := <-timer.C(), start.Add(time.Second); !got.Equal(want) {
			t.Errorf("the timer of a second sent %s, want %s", got, want)
		}
	})
}

// endedUnseen is a context whose Err reports it ended while its Done
// channel stays open, so that the watch of RunsOnAfter never runs: what a
// call finds after the end is then the call's own doing.
type endedUnseen struct {
	context.Context

	ended atomic.Bool
	done  chan struct{}
}

func (c *endedUnseen) Done() <-chan struct{} { return c.done }

func (c *endedUnseen) Err() error {
	if c.ended.Load() {
		return context.Canceled
	}
	return nil
}

func TestACallAfterTheEndFindsTheClockRunningOnBeforeItsWatchRan(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		fake := clock.NewFake(start)
		ctx := &endedUnseen{Context: context.Background(), done: make(chan struct{})}
		clk, keep := fake.RunsOnAfter(ctx)
		defer keep()
		before := podTimer(clk, 3*time.Second)
		end := fake.Advance(time.Second)

		ctx.ended.Store(true)
		after := podTimer(clk, time.Second)
		if got := fake.WaitersMadeBy(podTimerMaker); got != 0 {
			t.Errorf("WaitersMadeBy(%q) of the fake after a call made once the context ended = %d, want 0: both timers wait in real time", podTimerMaker, got)
		}
		for _, c := range []struct {
			what string
			ch   <-chan time.Time
			want time.Time
		}{
			{"the timer made after the end", after.C(), end.Add(time.Second)},
			{"the timer made before the end", before.C(), start.Add(3 * time.Second)},
		} {
			if got := <-c.ch; !got.Equal(c.want) {
				t.Errorf("%s sent %s, want %s", c.what, got, c.want)
			}
		}
	})
}
