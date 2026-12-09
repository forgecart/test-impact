// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package clock

import (
	"context"
	"sync"
	"time"
)

// RunsOnAfter returns a Clock that is f until ctx ends, and the func that
// stops it. Until ctx ends the Clock reads f's time and its timers and
// tickers are f's own: a move of f fires them, and Waiters, WaitersOf and
// WaitersMadeBy count them for the function that asked for them, as when
// it asks f. Once ctx has ended it runs on in real time from f's time at
// that moment, as a pod's clock runs on after its pod was told to stop:
// each of its timers and tickers that still waits on f leaves f and fires
// once the rest of its wait has passed in real time (a ticker then ticks
// every period), timers and tickers made later wait in real time, and Now
// is f's time at the end plus the real time since. A call made once ctx
// has ended finds the Clock running on, also when it comes before the
// watch of ctx has run, and a Clock made with ctx ended runs on from its
// first call. f and every waiter not made through the Clock stay as they
// are.
//
// The returned func, called before the Clock runs on, keeps the Clock f for
// good. Called after, it ends the run in real time: each of the Clock's
// timers and tickers that still waits in real time waits on f again for the
// rest of its wait, counted for the function that made it, and the Clock is
// f again for what comes later. It may be called more than once.
//
// ctx is watched with context.AfterFunc, so a Clock whose func was called
// before ctx ended leaves nothing running.
func (f *Fake) RunsOnAfter(ctx context.Context) (Clock, func()) {
	r := &runsOn{f: f, ctx: ctx, pruneAt: runsOnPruneMin}
	if ctx.Err() != nil {
		r.mu.Lock()
		r.releaseLocked()
		r.mu.Unlock()
		r.unwatch = func() bool { return false }
		return r, r.keep
	}
	r.unwatch = context.AfterFunc(ctx, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.releaseLocked()
	})
	return r, r.keep
}

// runsOnPhase is where the time of a Clock of RunsOnAfter comes from.
type runsOnPhase int

const (
	// runsOnFake is the phase before ctx ends: the Clock is f.
	runsOnFake runsOnPhase = iota
	// runsOnReal is the phase once ctx has ended: the Clock runs on in real
	// time from f's time at the end.
	runsOnReal
	// runsOnKept is the phase once its stop func ran: the Clock is f for
	// good.
	runsOnKept
)

// runsOnPruneMin is the least length of runsOn.waiters at which a listing
// first lets go of the waiters that no longer need to be listed.
const runsOnPruneMin = 64

// runsOn is the Clock of Fake.RunsOnAfter.
type runsOn struct {
	f   *Fake
	ctx context.Context
	// unwatch stops the watch of ctx.
	unwatch func() bool

	// mu guards the fields below and those of every runsOnWaiter of the
	// Clock. It is taken before f.mu, never while f.mu is held: so a waiter
	// is armed on f, and the phase it is armed in is read, in one step that
	// the release cannot cut in two.
	mu    sync.Mutex
	phase runsOnPhase
	// base is f's time when the Clock began to run on, and since the
	// reading of the wall clock then, with its monotonic part: in phase
	// runsOnReal the Clock's time is base plus the real time since.
	base, since time.Time
	// waiters lists the waiters made or reset through the Clock that the
	// next change of phase may have to move: in phase runsOnFake those that
	// may wait on f, in phase runsOnReal those that may wait in real time.
	// Others may stay listed until the next prune.
	waiters []*runsOnWaiter
	// pruneAt is the length of waiters at which the next listing first
	// lets go of the waiters that no longer wait.
	pruneAt int
}

// runsOnWaiter is a timer or ticker made through a runsOn.
type runsOnWaiter struct {
	// w is its waiter of f. Its channel is the one C returns in every
	// phase, and its maker is the function that asked the Clock for it; it
	// is on f's list of waiters only while it waits on f.
	w *fakeWaiter
	// period is the ticker's period, zero for a timer.
	period time.Duration
	// listed reports whether it is in runsOn.waiters.
	listed bool
	// real is the time package's timer that sends its next time while it
	// waits in real time, nil otherwise; due is the Clock's time of that
	// send.
	real *time.Timer
	due  time.Time
	// gen counts the real timers it has had: the func of a real timer that
	// runs after that timer was stopped or replaced sends nothing.
	gen uint64
}

// settleLocked makes the Clock run on when ctx has ended and the watch of
// ctx has not run yet. r.mu must be held.
func (r *runsOn) settleLocked() {
	if r.phase == runsOnFake && r.ctx.Err() != nil {
		r.releaseLocked()
	}
}

// releaseLocked makes the Clock run on in real time from f's time now: each
// waiter still waiting on f leaves f and waits the rest of its wait in real
// time, into its own channel. It does nothing outside phase runsOnFake.
// r.mu must be held.
func (r *runsOn) releaseLocked() {
	if r.phase != runsOnFake {
		return
	}
	r.f.mu.Lock()
	defer r.f.mu.Unlock()
	r.phase = runsOnReal
	r.base, r.since = r.f.now, time.Now()
	waiters := r.waiters
	r.waiters, r.pruneAt = nil, runsOnPruneMin
	for _, rw := range waiters {
		rw.listed = false
		rw.period = rw.w.period
		if !rw.w.active {
			continue
		}
		rest := rw.w.when.Sub(r.f.now)
		r.f.disarm(rw.w)
		r.armRealLocked(rw, r.base, rest)
	}
}

// keep is the stop func of RunsOnAfter.
func (r *runsOn) keep() {
	r.unwatch()
	r.mu.Lock()
	defer r.mu.Unlock()
	switch r.phase {
	case runsOnFake:
	case runsOnReal:
		r.returnToFakeLocked()
	case runsOnKept:
		return
	}
	r.phase = runsOnKept
	r.waiters = nil
}

// returnToFakeLocked stops every waiter that waits in real time and has it
// wait on f for the rest of its wait. A time that came due and was not sent
// yet (its real timer's func waits for r.mu) is sent first, as that func
// would. r.mu must be held, in phase runsOnReal.
func (r *runsOn) returnToFakeLocked() {
	now := r.nowLocked()
	r.f.mu.Lock()
	defer r.f.mu.Unlock()
	for _, rw := range r.waiters {
		if !stopRealLocked(rw) {
			continue
		}
		rest := rw.due.Sub(now)
		if rest <= 0 {
			send(rw.w.ch, now)
			if rw.period == 0 {
				continue
			}
			rest = rw.period - now.Sub(rw.due)%rw.period
		}
		rw.w.period = rw.period
		r.f.arm(rw.w, r.f.now.Add(rest))
	}
}

// nowLocked returns the Clock's time. r.mu must be held.
func (r *runsOn) nowLocked() time.Time {
	if r.phase == runsOnReal {
		return r.base.Add(time.Since(r.since))
	}
	return r.f.Now()
}

// listLocked lists rw, first letting go of the listed waiters for which
// waits reports false when the list has grown to pruneAt. r.mu must be
// held, and whatever waits reads.
func (r *runsOn) listLocked(rw *runsOnWaiter, waits func(*runsOnWaiter) bool) {
	if rw.listed {
		return
	}
	if len(r.waiters) >= r.pruneAt {
		kept := r.waiters[:0]
		for _, o := range r.waiters {
			if waits(o) {
				kept = append(kept, o)
				continue
			}
			o.listed = false
		}
		clear(r.waiters[len(kept):])
		r.waiters = kept
		r.pruneAt = max(runsOnPruneMin, 2*len(kept))
	}
	rw.listed = true
	r.waiters = append(r.waiters, rw)
}

// listOnFakeLocked lists rw, which may wait on f, for the release; in any
// phase but runsOnFake it does nothing. r.mu must be held, f.mu not.
func (r *runsOn) listOnFakeLocked(rw *runsOnWaiter) {
	if r.phase != runsOnFake {
		return
	}
	r.f.mu.Lock()
	defer r.f.mu.Unlock()
	r.listLocked(rw, func(o *runsOnWaiter) bool { return o.w.active })
}

// armRealLocked has rw send the Clock's time once wait has passed in real
// time from now, the Clock's time. r.mu must be held, in phase runsOnReal.
func (r *runsOn) armRealLocked(rw *runsOnWaiter, now time.Time, wait time.Duration) {
	rw.gen++
	gen := rw.gen
	rw.due = now.Add(wait)
	rw.real = time.AfterFunc(wait, func() { r.fire(rw, gen) })
	r.listLocked(rw, func(o *runsOnWaiter) bool { return o.real != nil })
}

// startTimerLocked makes the timer rw fire once d has passed in real time,
// at once when d is zero or less. r.mu must be held, in phase runsOnReal.
func (r *runsOn) startTimerLocked(rw *runsOnWaiter, d time.Duration) {
	now := r.nowLocked()
	if d <= 0 {
		send(rw.w.ch, now)
		return
	}
	r.armRealLocked(rw, now, d)
}

// fire is the func of rw's real timer of generation gen: it sends the
// Clock's time, and has a ticker tick again at its next time after now,
// keeping its phase. A real timer stopped or replaced since sends nothing.
func (r *runsOn) fire(rw *runsOnWaiter, gen uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rw.gen != gen || rw.real == nil || r.phase != runsOnReal {
		return
	}
	now := r.nowLocked()
	send(rw.w.ch, now)
	if rw.period == 0 {
		rw.real = nil
		return
	}
	next := rw.due.Add(rw.period)
	if !next.After(now) {
		next = rw.due.Add((now.Sub(rw.due)/rw.period + 1) * rw.period)
	}
	rw.due = next
	rw.real = time.AfterFunc(next.Sub(now), func() { r.fire(rw, gen) })
}

// stopRealLocked stops rw's real timer, so that its func sends nothing,
// and reports whether rw had one: whether it waited in real time. r.mu must
// be held.
func stopRealLocked(rw *runsOnWaiter) bool {
	if rw.real == nil {
		return false
	}
	rw.real.Stop()
	rw.real = nil
	rw.gen++
	return true
}

func (r *runsOn) Now() time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.settleLocked()
	return r.nowLocked()
}

func (r *runsOn) NewTimer(d time.Duration) Timer {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.settleLocked()
	if r.phase == runsOnReal {
		rw := &runsOnWaiter{w: newFakeWaiter(1, 0)}
		r.startTimerLocked(rw, d)
		return &runsOnTimer{r: r, rw: rw}
	}
	r.f.mu.Lock()
	w := newFakeWaiter(1, 0)
	r.f.armTimer(w, d)
	r.f.mu.Unlock()
	rw := &runsOnWaiter{w: w}
	r.listOnFakeLocked(rw)
	return &runsOnTimer{r: r, rw: rw}
}

func (r *runsOn) NewTicker(period time.Duration) (Ticker, error) {
	if period <= 0 {
		return nil, periodError(period)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.settleLocked()
	if r.phase == runsOnReal {
		rw := &runsOnWaiter{w: newFakeWaiter(fakeTickBuffer, period), period: period}
		r.armRealLocked(rw, r.nowLocked(), period)
		return &runsOnTicker{r: r, rw: rw}, nil
	}
	r.f.mu.Lock()
	w := newFakeWaiter(fakeTickBuffer, period)
	r.f.arm(w, r.f.now.Add(period))
	r.f.mu.Unlock()
	rw := &runsOnWaiter{w: w, period: period}
	r.listOnFakeLocked(rw)
	return &runsOnTicker{r: r, rw: rw}, nil
}

// runsOnTimer is a timer of a runsOn: f's own timer while the Clock is f,
// the time package's while it runs on.
type runsOnTimer struct {
	r  *runsOn
	rw *runsOnWaiter
}

func (t *runsOnTimer) C() <-chan time.Time { return t.rw.w.ch }

func (t *runsOnTimer) Stop() bool {
	r := t.r
	r.mu.Lock()
	defer r.mu.Unlock()
	r.settleLocked()
	if r.phase != runsOnReal {
		return (&fakeTimer{f: r.f, w: t.rw.w}).Stop()
	}
	waiting := stopRealLocked(t.rw)
	drained := drain(t.rw.w.ch)
	return waiting || drained
}

func (t *runsOnTimer) Reset(d time.Duration) bool {
	r := t.r
	r.mu.Lock()
	defer r.mu.Unlock()
	r.settleLocked()
	if r.phase != runsOnReal {
		was := (&fakeTimer{f: r.f, w: t.rw.w}).Reset(d)
		r.listOnFakeLocked(t.rw)
		return was
	}
	waiting := stopRealLocked(t.rw)
	drained := drain(t.rw.w.ch)
	r.startTimerLocked(t.rw, d)
	return waiting || drained
}

// runsOnTicker is a ticker of a runsOn: f's own ticker while the Clock is
// f, ticking in real time while it runs on.
type runsOnTicker struct {
	r  *runsOn
	rw *runsOnWaiter
}

func (t *runsOnTicker) C() <-chan time.Time { return t.rw.w.ch }

func (t *runsOnTicker) Stop() {
	r := t.r
	r.mu.Lock()
	defer r.mu.Unlock()
	r.settleLocked()
	if r.phase != runsOnReal {
		(&fakeTicker{f: r.f, w: t.rw.w}).Stop()
		return
	}
	stopRealLocked(t.rw)
	_ = drain(t.rw.w.ch)
}

func (t *runsOnTicker) Reset(period time.Duration) error {
	if period <= 0 {
		return periodError(period)
	}
	r := t.r
	r.mu.Lock()
	defer r.mu.Unlock()
	r.settleLocked()
	t.rw.period = period
	if r.phase != runsOnReal {
		err := (&fakeTicker{f: r.f, w: t.rw.w}).Reset(period)
		r.listOnFakeLocked(t.rw)
		return err
	}
	stopRealLocked(t.rw)
	_ = drain(t.rw.w.ch)
	r.armRealLocked(t.rw, r.nowLocked(), period)
	return nil
}
