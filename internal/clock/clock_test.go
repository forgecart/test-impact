// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package clock_test

import (
	"context"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/fail"
)

var start = time.Date(2026, 11, 11, 9, 0, 0, 0, time.UTC)

// received returns what ch holds right now, without waiting.
func received(ch <-chan time.Time) []time.Time {
	var got []time.Time
	for {
		select {
		case v := <-ch:
			got = append(got, v)
		default:
			return got
		}
	}
}

func TestFake(t *testing.T) {
	t.Parallel()

	berlin := time.FixedZone("CET", 3600)
	start := time.Date(2026, 11, 11, 9, 0, 0, 0, berlin)
	fake := clock.NewFake(start)

	if got := fake.Now(); !got.Equal(start) || got.Location() != time.UTC {
		t.Errorf("Now() = %v, want %v in UTC", got, start.UTC())
	}

	if got, want := fake.Advance(90*time.Second), start.Add(90*time.Second); !got.Equal(want) {
		t.Errorf("Advance() = %v, want %v", got, want)
	}
	if got, want := fake.Now(), start.Add(90*time.Second); !got.Equal(want) {
		t.Errorf("Now() after Advance = %v, want %v", got, want)
	}

	later := start.Add(48 * time.Hour)
	fake.Set(later)
	if got := fake.Now(); !got.Equal(later) || got.Location() != time.UTC {
		t.Errorf("Now() after Set = %v, want %v in UTC", got, later.UTC())
	}
}

func TestSystemFollowsSynctestTime(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		sys := clock.System()
		before := sys.Now()
		time.Sleep(3 * time.Hour)
		after := sys.Now()

		if got := after.Sub(before); got != 3*time.Hour {
			t.Errorf("elapsed = %v, want exactly 3h of virtual time", got)
		}
		if after.Location() != time.UTC {
			t.Errorf("Now() location = %v, want UTC", after.Location())
		}
	})
}

func TestTimerFiresAtItsExactDeadline(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	timer := fake.NewTimer(20 * time.Second)

	fake.Advance(19999 * time.Millisecond)
	if got := received(timer.C()); len(got) != 0 {
		t.Fatalf("after 19.999 s: received %v, want nothing", got)
	}
	fake.Advance(time.Millisecond)
	got := received(timer.C())
	if want := start.Add(20 * time.Second); len(got) != 1 || !got[0].Equal(want) {
		t.Fatalf("after 20 s: received %v, want [%v]", got, want)
	}
	fake.Advance(time.Hour)
	if got := received(timer.C()); len(got) != 0 {
		t.Fatalf("an hour later: received %v, want nothing more", got)
	}
}

func TestTickerDeliversOneTickPerPeriod(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	ticker, err := fake.NewTicker(20 * time.Second)
	if err != nil {
		t.Fatalf("NewTicker: %v", err)
	}

	fake.Advance(60 * time.Second)
	got := received(ticker.C())
	want := []time.Time{start.Add(20 * time.Second), start.Add(40 * time.Second), start.Add(60 * time.Second)}
	if len(got) != len(want) {
		t.Fatalf("ticks after 60 s = %v, want %v", got, want)
	}
	for i := range want {
		if !got[i].Equal(want[i]) {
			t.Fatalf("tick %d = %v, want %v", i, got[i], want[i])
		}
	}

	ticker.Stop()
	fake.Advance(60 * time.Second)
	if got := received(ticker.C()); len(got) != 0 {
		t.Fatalf("ticks after Stop = %v, want none", got)
	}
	if got := fake.Waiters(); got != 0 {
		t.Fatalf("Waiters() after Stop = %d, want 0", got)
	}
}

func TestStopDropsTicksNotYetReceived(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	ticker, err := fake.NewTicker(time.Second)
	if err != nil {
		t.Fatalf("NewTicker: %v", err)
	}
	fake.Advance(5 * time.Second)
	ticker.Stop()
	if got := received(ticker.C()); len(got) != 0 {
		t.Fatalf("ticks after Stop = %v, want none", got)
	}
}

func TestTickerDropsTicksBeyondItsBuffer(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	ticker, err := fake.NewTicker(time.Second)
	if err != nil {
		t.Fatalf("NewTicker: %v", err)
	}

	// A day of ticks with nobody receiving: the first 1024 are kept, the
	// rest dropped, and the ticker keeps its phase.
	fake.Advance(24 * time.Hour)
	got := received(ticker.C())
	if len(got) != 1024 || !got[0].Equal(start.Add(time.Second)) || !got[1023].Equal(start.Add(1024*time.Second)) {
		t.Fatalf("ticks = %d from %v to %v, want 1024 from %v to %v", len(got), first(got), last(got),
			start.Add(time.Second), start.Add(1024*time.Second))
	}
	fake.Advance(time.Second)
	got = received(ticker.C())
	if want := start.Add(24*time.Hour + time.Second); len(got) != 1 || !got[0].Equal(want) {
		t.Fatalf("next tick = %v, want [%v]", got, want)
	}
}

func first(ts []time.Time) time.Time {
	if len(ts) == 0 {
		return time.Time{}
	}
	return ts[0]
}

func last(ts []time.Time) time.Time {
	if len(ts) == 0 {
		return time.Time{}
	}
	return ts[len(ts)-1]
}

func TestStoppedTimerNeverFires(t *testing.T) {
	t.Parallel()
	t.Run("stopped before its deadline", func(t *testing.T) {
		t.Parallel()
		fake := clock.NewFake(start)
		timer := fake.NewTimer(20 * time.Second)
		fake.Advance(19 * time.Second)
		if got := timer.Stop(); !got {
			t.Fatalf("Stop() at 19 s = false, want true")
		}
		fake.Advance(time.Hour)
		if got := received(timer.C()); len(got) != 0 {
			t.Fatalf("received %v after Stop, want nothing", got)
		}
		if got := timer.Stop(); got {
			t.Fatalf("second Stop() = true, want false")
		}
	})
	t.Run("stopped after it fired and its time was received", func(t *testing.T) {
		t.Parallel()
		fake := clock.NewFake(start)
		timer := fake.NewTimer(20 * time.Second)
		fake.Advance(20 * time.Second)
		if got, want := received(timer.C()), start.Add(20*time.Second); len(got) != 1 || !got[0].Equal(want) {
			t.Fatalf("received %v at 20 s, want [%v]", got, want)
		}
		if got := timer.Stop(); got {
			t.Fatalf("Stop() after the time was received = true, want false")
		}
	})
	// As the time package's timer since Go 1.23: a deadline that passed
	// unseen does not make the timer stopped. Stop drops the time and
	// reports true, so `if !t.Stop() { <-t.C() }` does not block.
	t.Run("stopped after it fired, before its time was received", func(t *testing.T) {
		t.Parallel()
		fake := clock.NewFake(start)
		timer := fake.NewTimer(20 * time.Second)
		fake.Advance(20 * time.Second)
		if got := timer.Stop(); !got {
			t.Fatalf("Stop() with the time not received = false, want true")
		}
		if got := received(timer.C()); len(got) != 0 {
			t.Fatalf("received %v after Stop, want nothing", got)
		}
		if got := timer.Stop(); got {
			t.Fatalf("second Stop() = true, want false")
		}
	})
}

func TestResetMovesTheDeadline(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	timer := fake.NewTimer(20 * time.Second)
	fake.Advance(10 * time.Second)
	if got := timer.Reset(20 * time.Second); !got {
		t.Fatalf("Reset() of a waiting timer = false, want true")
	}
	fake.Advance(19 * time.Second)
	if got := received(timer.C()); len(got) != 0 {
		t.Fatalf("received %v at 29 s, want nothing: the deadline moved to 30 s", got)
	}
	fake.Advance(time.Second)
	if got, want := received(timer.C()), start.Add(30*time.Second); len(got) != 1 || !got[0].Equal(want) {
		t.Fatalf("received %v at 30 s, want [%v]", got, want)
	}
	if got := timer.Reset(5 * time.Second); got {
		t.Fatalf("Reset() of a fired timer = true, want false")
	}
	fake.Advance(5 * time.Second)
	if got, want := received(timer.C()), start.Add(35*time.Second); len(got) != 1 || !got[0].Equal(want) {
		t.Fatalf("received %v after the second Reset, want [%v]", got, want)
	}
}

func TestATimerOfZeroOrLessFiresAtOnce(t *testing.T) {
	t.Parallel()
	for _, d := range []time.Duration{0, -time.Second} {
		t.Run(d.String(), func(t *testing.T) {
			t.Parallel()
			fake := clock.NewFake(start)
			timer := fake.NewTimer(d)
			if got := received(timer.C()); len(got) != 1 || !got[0].Equal(start) {
				t.Fatalf("received %v, want [%v]", got, start)
			}
			if got := fake.Waiters(); got != 0 {
				t.Fatalf("Waiters() = %d, want 0", got)
			}
		})
	}
}

func TestEachTimerAndTickSendsItsOwnDeadline(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	var order []string
	late := fake.NewTimer(30 * time.Second)
	early := fake.NewTimer(10 * time.Second)
	ticker, err := fake.NewTicker(20 * time.Second)
	if err != nil {
		t.Fatalf("NewTicker: %v", err)
	}
	fake.Advance(time.Minute)
	for _, c := range []struct {
		name string
		ch   <-chan time.Time
	}{{"late", late.C()}, {"early", early.C()}, {"ticker", ticker.C()}} {
		for _, v := range received(c.ch) {
			order = append(order, c.name+"@"+v.Sub(start).String())
		}
	}
	want := []string{"late@30s", "early@10s", "ticker@20s", "ticker@40s", "ticker@1m0s"}
	if len(order) != len(want) {
		t.Fatalf("fired = %q, want %q", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("fired = %q, want %q", order, want)
		}
	}
}

func TestMovingBackFiresNothing(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	timer := fake.NewTimer(time.Second)
	fake.Advance(-time.Hour)
	fake.Set(start.Add(-2 * time.Hour))
	if got := received(timer.C()); len(got) != 0 {
		t.Fatalf("received %v after moving back, want nothing", got)
	}
	// The deadline stays where it was: an hour and a second ahead now.
	fake.Set(start)
	if got := received(timer.C()); len(got) != 0 {
		t.Fatalf("received %v at the start, want nothing", got)
	}
	fake.Set(start.Add(time.Second))
	if got := received(timer.C()); len(got) != 1 {
		t.Fatalf("received %v at the deadline, want one time", got)
	}
}

func TestTheFakeReportsItsWaiters(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	if got := fake.Waiters(); got != 0 {
		t.Fatalf("Waiters() before any timer = %d, want 0", got)
	}

	var mu sync.Mutex
	woke := map[time.Duration]time.Time{}
	var wg sync.WaitGroup
	for _, d := range []time.Duration{20 * time.Second, 40 * time.Second} {
		wg.Go(func() {
			at := <-fake.NewTimer(d).C()
			mu.Lock()
			defer mu.Unlock()
			woke[d] = at
		})
	}

	if err := fake.WaitForWaiters(t.Context(), 2); err != nil {
		t.Fatalf("WaitForWaiters(2): %v", err)
	}
	if got := fake.Waiters(); got != 2 {
		t.Fatalf("Waiters() with two goroutines waiting = %d, want 2", got)
	}
	fake.Advance(20 * time.Second)
	if got := fake.Waiters(); got != 1 {
		t.Fatalf("Waiters() after Advance(20 s) = %d, want 1", got)
	}
	fake.Advance(20 * time.Second)
	wg.Wait()

	if got := fake.Waiters(); got != 0 {
		t.Fatalf("Waiters() after both fired = %d, want 0", got)
	}
	for d, want := range map[time.Duration]time.Time{20 * time.Second: start.Add(20 * time.Second), 40 * time.Second: start.Add(40 * time.Second)} {
		if got := woke[d]; !got.Equal(want) {
			t.Errorf("the goroutine waiting %v woke with %v, want %v", d, got, want)
		}
	}
}

// here is the import path of this test package, as the runtime names the
// package of its functions.
var here = reflect.TypeFor[maker]().PkgPath()

// maker makes timers in a method, and armIn in a generic function: the
// runtime names both otherwise than a plain function.
type maker struct{}

func (maker) timer(c clock.Clock, d time.Duration) clock.Timer { return c.NewTimer(d) }

func armIn[T any](c clock.Clock, d time.Duration, _ T) clock.Timer { return c.NewTimer(d) }

func TestTheFakeCountsTheWaitersOfThePackageThatMadeThem(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	const other = "example.com/elsewhere"
	if got := fake.WaitersOf(here); got != 0 {
		t.Fatalf("WaitersOf(%q) before any timer = %d, want 0", here, got)
	}

	plain := fake.NewTimer(10 * time.Second)
	inClosure := func() clock.Timer { return fake.NewTimer(20 * time.Second) }()
	inMethod := maker{}.timer(fake, 30*time.Second)
	inGeneric := armIn(fake, 40*time.Second, 0)
	ticker, err := fake.NewTicker(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if got := fake.WaitersOf(here); got != 5 {
		t.Fatalf("WaitersOf(%q) with four timers and a ticker made here = %d, want 5", here, got)
	}
	for _, pkg := range []string{other, "", ownerOfTheClock} {
		if got := fake.WaitersOf(pkg); got != 0 {
			t.Errorf("WaitersOf(%q) = %d, want 0: every waiter was made by %s", pkg, got, here)
		}
	}

	// A timer that fired or was stopped waits no longer; one set again
	// waits again, for the package that made it.
	fake.Advance(10 * time.Second)
	inClosure.Stop()
	if got := fake.WaitersOf(here); got != 3 {
		t.Fatalf("WaitersOf(%q) after one timer fired and one was stopped = %d, want 3", here, got)
	}
	plain.Reset(time.Hour)
	if got := fake.WaitersOf(here); got != 4 {
		t.Fatalf("WaitersOf(%q) after the fired timer was set again = %d, want 4", here, got)
	}
	// A ticker that ticks keeps waiting.
	fake.Advance(time.Minute)
	if got := fake.WaitersOf(here); got != 2 {
		t.Fatalf("WaitersOf(%q) after the two other timers fired and the ticker ticked = %d, want 2 (the timer set again and the ticker)", here, got)
	}
	ticker.Stop()
	plain.Stop()
	_, _ = inMethod, inGeneric
	if got, all := fake.WaitersOf(here), fake.Waiters(); got != 0 || all != 0 {
		t.Fatalf("after every waiter fired or was stopped: WaitersOf(%q) = %d, Waiters() = %d, want 0 and 0", here, got, all)
	}
}

// ownerOfTheClock is the clock package itself: its own frames are never
// the maker of a waiter.
var ownerOfTheClock = reflect.TypeFor[clock.Fake]().PkgPath()

func TestWaitForWaitersOfWaitsForThePackageNamed(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	const other = "example.com/elsewhere"
	fake.NewTimer(time.Second)
	if err := fake.WaitForWaitersOf(t.Context(), here, 1); err != nil {
		t.Fatalf("WaitForWaitersOf(%q, 1) with one timer made here: %v", here, err)
	}

	// One waiter of this package is not one of another: the wait for the
	// other package ends only with its context, and says who was asked for.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := fake.WaitForWaitersOf(ctx, other, 1)
	if got, want := fail.CodeOf(err), clock.CodeWait; got != want {
		t.Fatalf("code = %q, want %q (err %v)", got, want, err)
	}
	if got, want := err.Error(), "clock.wait: wait for 1 timers and tickers of "+other+" on the fake clock: 0 wait: context canceled"; got != want {
		t.Fatalf("error = %q, want %q", got, want)
	}

	// The wait returns when a second waiter of the package arrives.
	done := make(chan error, 1)
	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() { done <- fake.WaitForWaitersOf(t.Context(), here, 2) })
	fake.NewTimer(time.Second)
	if err := <-done; err != nil {
		t.Fatalf("WaitForWaitersOf(%q, 2) after a second timer was made here: %v", here, err)
	}
}

func TestWaitForWaitersEndsWithItsContext(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	fake.NewTimer(time.Second)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := fake.WaitForWaiters(ctx, 2)
	if got, want := fail.CodeOf(err), clock.CodeWait; got != want {
		t.Fatalf("code = %q, want %q (err %v)", got, want, err)
	}
	if got, want := err.Error(), "clock.wait: wait for 2 timers and tickers on the fake clock: 1 wait: context canceled"; got != want {
		t.Fatalf("error = %q, want %q", got, want)
	}
}

func TestWaitForWaitersReturnsAtOnceWhenEnoughWait(t *testing.T) {
	t.Parallel()
	var fake clock.Fake // the zero Fake works too, at the zero time
	if err := fake.WaitForWaiters(t.Context(), 0); err != nil {
		t.Fatalf("WaitForWaiters(0): %v", err)
	}
	fake.NewTimer(time.Second)
	if err := fake.WaitForWaiters(t.Context(), 1); err != nil {
		t.Fatalf("WaitForWaiters(1): %v", err)
	}
}

func TestATickerNeedsAPeriodAboveZero(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]clock.Clock{"fake": clock.NewFake(start), "system": clock.System()} {
		for _, period := range []time.Duration{0, -time.Nanosecond} {
			t.Run(name+" "+period.String(), func(t *testing.T) {
				t.Parallel()
				ticker, err := c.NewTicker(period)
				if got, want := fail.CodeOf(err), clock.CodePeriod; got != want || ticker != nil {
					t.Fatalf("NewTicker(%v) = %v, code %q; want nil, %q", period, ticker, got, want)
				}
			})
		}
	}
}

func TestResetOfATickerRestartsIt(t *testing.T) {
	t.Parallel()
	fake := clock.NewFake(start)
	ticker, err := fake.NewTicker(10 * time.Second)
	if err != nil {
		t.Fatalf("NewTicker: %v", err)
	}
	fake.Advance(15 * time.Second)
	if err := ticker.Reset(30 * time.Second); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if got := received(ticker.C()); len(got) != 0 {
		t.Fatalf("ticks after Reset = %v, want none from before it", got)
	}
	if err := ticker.Reset(0); fail.CodeOf(err) != clock.CodePeriod {
		t.Fatalf("Reset(0) = %v, want code %q", err, clock.CodePeriod)
	}
	fake.Advance(30 * time.Second)
	if got, want := received(ticker.C()), start.Add(45*time.Second); len(got) != 1 || !got[0].Equal(want) {
		t.Fatalf("ticks = %v, want [%v]", got, want)
	}
	ticker.Stop()
	if err := ticker.Reset(time.Second); err != nil {
		t.Fatalf("Reset after Stop: %v", err)
	}
	fake.Advance(time.Second)
	if got := received(ticker.C()); len(got) != 1 {
		t.Fatalf("ticks after restarting = %v, want one", got)
	}
}

func TestSystemTimerFollowsTheBubblesTime(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sys := clock.System()
		begin := sys.Now()
		timer := sys.NewTimer(43200 * time.Second)
		almost := sys.NewTimer(43200*time.Second - time.Millisecond)

		<-almost.C()
		if got, want := sys.Now().Sub(begin), 43200*time.Second-time.Millisecond; got != want {
			t.Fatalf("elapsed when the earlier timer fired = %v, want %v", got, want)
		}
		if got := received(timer.C()); len(got) != 0 {
			t.Fatalf("12 h timer fired %v, 1 ms early", got)
		}
		fired := <-timer.C()
		if got, want := sys.Now().Sub(begin), 43200*time.Second; got != want {
			t.Fatalf("elapsed when the 12 h timer fired = %v, want %v", got, want)
		}
		if want := begin.Add(43200 * time.Second); !fired.Equal(want) {
			t.Fatalf("the timer sent %v, want %v", fired, want)
		}
	})
}

// timerScenario drives one timer of c and writes down what it answers and
// what its channel holds. advance moves c forward by d; since is how long
// after the scenario's start a time is.
type timerScenario func(c clock.Clock, advance func(d time.Duration), since func(time.Time) time.Duration) []string

// note writes down one answer of a timer.
func note(what string, answer bool) string {
	if answer {
		return what + " true"
	}
	return what + " false"
}

// holds writes down the times ch holds now, as offsets from the start.
func holds(ch <-chan time.Time, since func(time.Time) time.Duration) string {
	got := "holds ["
	for i, v := range received(ch) {
		if i > 0 {
			got += " "
		}
		got += since(v).String()
	}
	return got + "]"
}

// timerScenarios are what a caller of Timer relies on. Each runs on the Fake
// and on System inside a testing/synctest bubble, and both must answer what
// the time package's timer answers as of Go 1.23: Stop and Reset report
// false only when the time was received already or the timer was stopped,
// and a time not received is dropped, so `if !t.Stop() { <-t.C() }` never
// blocks.
var timerScenarios = []struct {
	name string
	run  timerScenario
	want []string
}{
	{"stopped before its deadline", func(c clock.Clock, advance func(time.Duration), since func(time.Time) time.Duration) []string {
		timer := c.NewTimer(20 * time.Second)
		advance(19 * time.Second)
		stopped := timer.Stop()
		advance(2 * time.Second)
		return []string{note("stop", stopped), holds(timer.C(), since), note("stop again", timer.Stop())}
	}, []string{"stop true", "holds []", "stop again false"}},
	{"stopped after its deadline, the time not received", func(c clock.Clock, advance func(time.Duration), since func(time.Time) time.Duration) []string {
		timer := c.NewTimer(20 * time.Second)
		advance(30 * time.Second)
		return []string{note("stop", timer.Stop()), holds(timer.C(), since), note("stop again", timer.Stop())}
	}, []string{"stop true", "holds []", "stop again false"}},
	{"stopped after the time was received", func(c clock.Clock, advance func(time.Duration), since func(time.Time) time.Duration) []string {
		timer := c.NewTimer(20 * time.Second)
		advance(30 * time.Second)
		return []string{holds(timer.C(), since), note("stop", timer.Stop())}
	}, []string{"holds [20s]", "stop false"}},
	{"stopped twice before its deadline", func(c clock.Clock, _ func(time.Duration), _ func(time.Time) time.Duration) []string {
		timer := c.NewTimer(20 * time.Second)
		return []string{note("stop", timer.Stop()), note("stop again", timer.Stop())}
	}, []string{"stop true", "stop again false"}},
	{"reset before its deadline", func(c clock.Clock, advance func(time.Duration), since func(time.Time) time.Duration) []string {
		timer := c.NewTimer(20 * time.Second)
		advance(10 * time.Second)
		reset := timer.Reset(20 * time.Second)
		advance(19 * time.Second)
		early := holds(timer.C(), since)
		advance(time.Second)
		return []string{note("reset", reset), early, holds(timer.C(), since)}
	}, []string{"reset true", "holds []", "holds [30s]"}},
	{"reset after its deadline, the time not received", func(c clock.Clock, advance func(time.Duration), since func(time.Time) time.Duration) []string {
		timer := c.NewTimer(20 * time.Second)
		advance(30 * time.Second)
		reset := timer.Reset(10 * time.Second)
		stale := holds(timer.C(), since)
		advance(10 * time.Second)
		return []string{note("reset", reset), stale, holds(timer.C(), since)}
	}, []string{"reset true", "holds []", "holds [40s]"}},
	{"reset after the time was received", func(c clock.Clock, advance func(time.Duration), since func(time.Time) time.Duration) []string {
		timer := c.NewTimer(20 * time.Second)
		advance(20 * time.Second)
		first := holds(timer.C(), since)
		reset := timer.Reset(5 * time.Second)
		advance(5 * time.Second)
		return []string{first, note("reset", reset), holds(timer.C(), since)}
	}, []string{"holds [20s]", "reset false", "holds [25s]"}},
	{"reset after a stop", func(c clock.Clock, advance func(time.Duration), since func(time.Time) time.Duration) []string {
		timer := c.NewTimer(20 * time.Second)
		stopped := timer.Stop()
		reset := timer.Reset(5 * time.Second)
		advance(5 * time.Second)
		return []string{note("stop", stopped), note("reset", reset), holds(timer.C(), since)}
	}, []string{"stop true", "reset false", "holds [5s]"}},
	{"a timer of zero, stopped before the time was received", func(c clock.Clock, _ func(time.Duration), since func(time.Time) time.Duration) []string {
		timer := c.NewTimer(0)
		return []string{note("stop", timer.Stop()), holds(timer.C(), since)}
	}, []string{"stop true", "holds []"}},
	{"a timer of zero, received", func(c clock.Clock, _ func(time.Duration), since func(time.Time) time.Duration) []string {
		timer := c.NewTimer(-time.Second)
		return []string{holds(timer.C(), since), note("stop", timer.Stop())}
	}, []string{"holds [0s]", "stop false"}},
}

func TestAFakeTimerAnswersAsASystemTimerDoes(t *testing.T) {
	t.Parallel()
	for _, sc := range timerScenarios {
		t.Run("fake "+sc.name, func(t *testing.T) {
			t.Parallel()
			fake := clock.NewFake(start)
			got := sc.run(fake, func(d time.Duration) { fake.Advance(d) }, func(v time.Time) time.Duration { return v.Sub(start) })
			if !slices.Equal(got, sc.want) {
				t.Fatalf("answers = %q, want %q", got, sc.want)
			}
		})
		t.Run("system "+sc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				sys := clock.System()
				begin := sys.Now()
				// Waiting on a second timer moves the bubble's time on by
				// exactly d without receiving from the timer under test.
				advance := func(d time.Duration) { <-sys.NewTimer(d).C() }
				got := sc.run(sys, advance, func(v time.Time) time.Duration { return v.Sub(begin) })
				if !slices.Equal(got, sc.want) {
					t.Fatalf("answers = %q, want %q", got, sc.want)
				}
			})
		})
	}
}

func TestSystemTickerFollowsTheBubblesTime(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		sys := clock.System()
		begin := sys.Now()
		ticker, err := sys.NewTicker(20 * time.Second)
		if err != nil {
			t.Fatalf("NewTicker: %v", err)
		}
		defer ticker.Stop()
		for i := 1; i <= 3; i++ {
			tick := <-ticker.C()
			if want := begin.Add(time.Duration(i) * 20 * time.Second); !tick.Equal(want) {
				t.Fatalf("tick %d = %v, want %v", i, tick, want)
			}
		}
	})
}
