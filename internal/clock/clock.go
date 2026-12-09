// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

// Package clock is the only place that reads the wall clock and the only
// place that waits on it.
//
// Code that needs the time, or must wait (a heartbeat, a deadline, a retry),
// takes a Clock and waits on its timers and tickers. Code outside this
// package may not call time.Now, time.Since or time.Until, nor wait on the
// time package itself (time.Sleep, After, AfterFunc, NewTimer, NewTicker,
// Tick). Tests pass a Fake, whose timers fire when the test moves it
// forward, or run inside testing/synctest, where System follows the
// bubble's virtual time.
package clock

import (
	"cmp"
	"context"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/forgecart/test-impact/internal/fail"
)

// Codes of this package.
const (
	// CodePeriod marks a ticker asked for a period of zero or less.
	CodePeriod fail.Code = "clock.period"
	// CodeWait marks a Fake.WaitForWaiters whose context ended before the
	// count was reached.
	CodeWait fail.Code = "clock.wait"
)

// Clock tells the current time and makes the timers and tickers that wait
// on it.
type Clock interface {
	// Now returns the current time in UTC.
	Now() time.Time
	// NewTimer returns a Timer that sends the time on its channel once d
	// has passed. A d of zero or less fires at once.
	NewTimer(d time.Duration) Timer
	// NewTicker returns a Ticker that sends the time on its channel once
	// every period. A period of zero or less is refused with CodePeriod.
	NewTicker(period time.Duration) (Ticker, error)
}

// Timer sends one time on its channel when its deadline comes. It answers
// as the time package's timer does since Go 1.23, whose channel holds no
// stale time.
type Timer interface {
	// C returns the channel the time is sent on.
	C() <-chan time.Time
	// Stop keeps the timer from firing and drops a time it sent that was
	// not received. It reports false when the time was received already or
	// the timer was stopped already, and true otherwise, also when the
	// deadline has passed but nobody received the time: then Stop dropped
	// it. After Stop returns, a receive from C gets no time from before the
	// call, so `if !t.Stop() { <-t.C() }` is never needed.
	Stop() bool
	// Reset makes the timer fire once d has passed from now, as NewTimer
	// would. It reports what Stop would have reported at that moment.
	// After Reset returns, a receive from C gets no time from before the
	// call.
	Reset(d time.Duration) bool
}

// Ticker sends the time on its channel once every period until stopped.
type Ticker interface {
	// C returns the channel the ticks are sent on.
	C() <-chan time.Time
	// Stop ends the ticks. After Stop returns, a receive from C gets no
	// tick from before the call.
	Stop()
	// Reset makes the ticks come every period from now on, the first one
	// period from now; it restarts a stopped ticker. A period of zero or
	// less is refused with CodePeriod and changes nothing.
	Reset(period time.Duration) error
}

func periodError(period time.Duration) error {
	return fail.New(CodePeriod, "a ticker needs a period above zero, not "+period.String())
}

// System returns the clock that reads the machine's wall clock. Its timers
// and tickers are the time package's, so inside a testing/synctest bubble
// they follow the bubble's virtual time. The times they send are the time
// package's, in the machine's local zone; Now is in UTC.
func System() Clock { return systemClock{} }

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

func (systemClock) NewTimer(d time.Duration) Timer {
	return &systemTimer{t: time.NewTimer(d)}
}

func (systemClock) NewTicker(period time.Duration) (Ticker, error) {
	if period <= 0 {
		return nil, periodError(period)
	}
	return &systemTicker{t: time.NewTicker(period)}, nil
}

type systemTimer struct{ t *time.Timer }

func (s *systemTimer) C() <-chan time.Time        { return s.t.C }
func (s *systemTimer) Stop() bool                 { return s.t.Stop() }
func (s *systemTimer) Reset(d time.Duration) bool { return s.t.Reset(d) }

type systemTicker struct{ t *time.Ticker }

func (s *systemTicker) C() <-chan time.Time { return s.t.C }
func (s *systemTicker) Stop()               { s.t.Stop() }

func (s *systemTicker) Reset(period time.Duration) error {
	if period <= 0 {
		return periodError(period)
	}
	s.t.Reset(period)
	return nil
}

// fakeTickBuffer is how many ticks a Fake's ticker holds for a receiver
// that has not taken them yet. Advance delivers one tick per period up to
// this many; further ticks are dropped, as a real ticker drops ticks for a
// receiver that does not keep up.
const fakeTickBuffer = 1024

// Fake is a clock that moves only when told to. Its timers and tickers fire
// when Advance or Set moves it to or past their deadlines, in the order of
// their deadlines, each sending the time of its deadline; a timer made with
// a d of zero or less fires at once. A test that runs code which waits on
// the Fake calls WaitForWaiters before it moves the clock, in place of a
// pause. Fake is safe for use by several goroutines.
//
// Where more code than the code under test waits on one Fake (a whole
// server with its background loops), the count of all waiters says nothing
// about one of them: it falls whenever a loop's timer fires and rises when
// the loop arms it again, at a moment the test does not choose. The Fake
// therefore remembers which package made each timer and ticker, and such a
// test counts the waiters of the package it waits for (WaitersOf,
// WaitForWaitersOf), or of the one function whose wait it waits for
// (WaitersMadeBy); a test that moves the clock for such a wait moves it with
// AdvanceIf, only while that wait still stands.
type Fake struct {
	mu  sync.Mutex
	now time.Time
	// waiting holds the timers and tickers that wait on the clock.
	waiting []*fakeWaiter
	// made counts the waiters ever armed; it orders waiters with one
	// deadline by the moment they were armed.
	made uint64
	// changed is closed and replaced whenever len(waiting) changes.
	changed chan struct{}
	// inspect, when not nil, is told of each move forward before it is
	// made (OnMove).
	inspect func(Move)
	// hold, when not nil, is asked before each move forward whether to
	// make it now (HoldMoves).
	hold func(Move) <-chan time.Time
}

// fakeWaiter is one timer or ticker of a Fake.
type fakeWaiter struct {
	ch     chan time.Time
	when   time.Time
	period time.Duration // zero for a timer
	order  uint64
	active bool // in Fake.waiting
	// armed is the fake's time when the waiter's wait for when began: when
	// it was made or reset, or, for a ticker, its tick before.
	armed time.Time
	// maker is the function whose code made the waiter (makerFunction), and
	// owner its package's import path.
	maker string
	owner string
}

// Move is a move of a Fake forward, as Advance or Set is about to make it.
type Move struct {
	// From is the fake's time before the move, To its time after.
	From, To time.Time
	// Fires holds each timer and ticker the move fires, at the first of its
	// deadlines the move reaches, earliest first.
	Fires []Firing
}

// Firing is a timer or ticker of a Fake that a Move fires.
type Firing struct {
	// Maker is the function whose code made it, as the runtime names it
	// ("<import path>.<function>", a method as "<import path>.(*T).Method"):
	// the first function on the stack outside this package when NewTimer or
	// NewTicker was called. Its package is the one WaitersOf counts it for.
	Maker string
	// Armed is the fake's time when its wait for When began: when it was
	// made or reset, or, for a ticker, its tick before.
	Armed time.Time
	// When is the deadline at which the move fires it.
	When time.Time
}

// NewFake returns a Fake set to start.
func NewFake(start time.Time) *Fake {
	return &Fake{now: start.UTC()}
}

// Now returns the fake's current time in UTC.
func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

// Set moves the fake to t, once the hold set with HoldMoves lets it. Moving
// forward fires every timer and tick due at or before t; moving back fires
// nothing.
func (f *Fake) Set(t time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.holdLocked(t.UTC)
	f.inspectLocked(t.UTC())
	f.moveTo(t.UTC())
}

// Advance moves the fake forward by d, once the hold set with HoldMoves
// lets it, firing every timer and tick due on the way, and returns the new
// time. A negative d moves it back and fires nothing.
func (f *Fake) Advance(d time.Duration) time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.holdLocked(func() time.Time { return f.now.Add(d) })
	f.inspectLocked(f.now.Add(d))
	f.moveTo(f.now.Add(d))
	return f.now
}

// AdvanceIf is Advance made only when ok reports true, and reports whether
// the move was made; it returns the fake's time either way. ok is asked once
// the hold set with HoldMoves has let the move go, with the fake's lock
// held, and is given WaitersMadeBy as the waiters stand at that moment: a
// test that moves the clock for a wait it saw a moment before moves it only
// while that wait still stands, and a timer that was made and stopped in
// between (a read that found what it waited for, or whose context had
// ended) moves nothing. ok must not call the fake.
func (f *Fake) AdvanceIf(d time.Duration, ok func(madeBy func(maker string) int) bool) (time.Time, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.holdLocked(func() time.Time { return f.now.Add(d) })
	if !ok(f.madeByLocked) {
		return f.now, false
	}
	f.inspectLocked(f.now.Add(d))
	f.moveTo(f.now.Add(d))
	return f.now, true
}

// OnMove makes Advance and Set tell inspect of each move forward, before
// they make it: a test's guard against a move the code under test cannot
// follow. inspect is called with the fake's lock held, so that what it is
// told is what the move does; it must not call the fake. When inspect ends
// its goroutine (a test's FailNow, runtime.Goexit), the move is not made
// and the fake's lock is let go. A move back, or by nothing, is not told. A
// nil inspect removes the one set before.
func (f *Fake) OnMove(inspect func(Move)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inspect = inspect
}

// HoldMoves makes Advance and Set ask hold, before each move forward,
// whether to make it now: a test's wait for the code under test to come to
// a point where the move does what the test means, such as the end of a
// piece of work the move would cut. hold is called with the fake's lock
// held, so that what it is told is what the move would do then; it must not
// call the fake. It returns nil to have the move made at once (and then
// told to the inspector of OnMove), or a channel: the fake then lets go of
// its lock, so that the code under test reads and waits on it, waits until
// the channel yields a value or is closed, and asks hold again about the
// move as it then stands (Advance's d counted from the fake's time then,
// Set's t as given). A move back, or by nothing, is not asked about. A nil
// hold removes the one set before.
func (f *Fake) HoldMoves(hold func(Move) <-chan time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hold = hold
}

// holdLocked asks the hold set with HoldMoves about the move to target(),
// again after each wait it asks for, until it lets the move be made.
// f.mu must be held; it is let go while a wait lasts.
func (f *Fake) holdLocked(target func() time.Time) {
	for f.hold != nil && target().After(f.now) {
		wait := f.hold(f.moveLocked(target()))
		if wait == nil {
			return
		}
		f.mu.Unlock()
		<-wait
		f.mu.Lock()
	}
}

// inspectLocked tells the inspector set with OnMove of the move to target,
// when it is forward. f.mu must be held.
func (f *Fake) inspectLocked(target time.Time) {
	if f.inspect == nil || !target.After(f.now) {
		return
	}
	f.inspect(f.moveLocked(target))
}

// moveLocked describes the move from the fake's time to target, which is
// after it. f.mu must be held.
func (f *Fake) moveLocked(target time.Time) Move {
	var due []*fakeWaiter
	for _, w := range f.waiting {
		if !w.when.After(target) {
			due = append(due, w)
		}
	}
	slices.SortFunc(due, func(a, b *fakeWaiter) int {
		if c := a.when.Compare(b.when); c != 0 {
			return c
		}
		return cmp.Compare(a.order, b.order)
	})
	m := Move{From: f.now, To: target, Fires: make([]Firing, 0, len(due))}
	for _, w := range due {
		m.Fires = append(m.Fires, Firing{Maker: w.maker, Armed: w.armed, When: w.when})
	}
	return m
}

// Waiters returns how many timers and tickers wait on the fake: made and
// neither fired (a timer), stopped nor dropped.
func (f *Fake) Waiters() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.waiting)
}

// WaitersOf returns how many of the timers and tickers that wait on the
// fake were made by code of the package with the import path pkg: the
// package of the function that called NewTimer or NewTicker. A timer made
// through a function of another package counts for that other package.
func (f *Fake) WaitersOf(pkg string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.countLocked(&pkg)
}

// WaitersMadeBy returns how many of the timers and tickers that wait on the
// fake were made by the function maker, named as Firing.Maker names it: the
// first function on the stack outside this package when NewTimer or
// NewTicker was called. Where the code of one package waits on more than one
// timer (a pause beside the deadline of the work around it), a test that
// waits for one of those waits counts that one alone.
func (f *Fake) WaitersMadeBy(maker string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.madeByLocked(maker)
}

// madeByLocked returns how many waiters made by the function maker wait on
// the fake. f.mu must be held.
func (f *Fake) madeByLocked(maker string) int {
	n := 0
	for _, w := range f.waiting {
		if w.maker == maker {
			n++
		}
	}
	return n
}

// WaitForWaiters blocks until at least n timers and tickers wait on the
// fake, and returns nil then. When ctx ends first it returns CodeWait.
func (f *Fake) WaitForWaiters(ctx context.Context, n int) error {
	return f.waitFor(ctx, nil, n)
}

// WaitForWaitersOf blocks until at least n timers and tickers made by code
// of the package pkg (WaitersOf) wait on the fake, and returns nil then.
// When ctx ends first it returns CodeWait.
func (f *Fake) WaitForWaitersOf(ctx context.Context, pkg string, n int) error {
	return f.waitFor(ctx, &pkg, n)
}

// waitFor blocks until at least n waiters of the package *pkg, or of every
// package when pkg is nil, wait on the fake.
func (f *Fake) waitFor(ctx context.Context, pkg *string, n int) error {
	for {
		f.mu.Lock()
		count, changed := f.countLocked(pkg), f.changedLocked()
		f.mu.Unlock()
		if count >= n {
			return nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			of := ""
			if pkg != nil {
				of = " of " + *pkg
			}
			return fail.Wrap(ctx.Err(), CodeWait,
				"wait for "+strconv.Itoa(n)+" timers and tickers"+of+" on the fake clock: "+strconv.Itoa(count)+" wait")
		}
	}
}

// countLocked returns how many waiters of the package *pkg wait on the
// fake, or how many wait at all when pkg is nil. f.mu must be held.
func (f *Fake) countLocked(pkg *string) int {
	if pkg == nil {
		return len(f.waiting)
	}
	n := 0
	for _, w := range f.waiting {
		if w.owner == *pkg {
			n++
		}
	}
	return n
}

// ownPackage is the import path of this package.
var ownPackage = reflect.TypeFor[Fake]().PkgPath()

// makerFunction returns the function whose code called into this package
// to make a timer or ticker, as the runtime names it: the first function on
// the stack that is not of this package, or "" when the stack names none.
func makerFunction() string {
	var pcs [16]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		frame, more := frames.Next()
		if pkg := packageOf(frame.Function); pkg != "" && pkg != ownPackage {
			return frame.Function
		}
		if !more {
			return ""
		}
	}
}

// packageOf returns the import path in the name the runtime gives a
// function, "<import path>.<function>": everything before the first dot
// after the last slash. The function's part may hold dots of its own
// ("(*T).Method.func1"); a dot in the path's last element is written
// "%2e" there.
func packageOf(function string) string {
	slash := strings.LastIndexByte(function, '/')
	dot := strings.IndexByte(function[slash+1:], '.')
	if dot < 0 {
		return ""
	}
	return function[:slash+1+dot]
}

// NewTimer returns a timer of the fake that fires when the fake reaches
// Now()+d. A d of zero or less fires at once and does not wait.
func (f *Fake) NewTimer(d time.Duration) Timer {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := newFakeWaiter(1, 0)
	f.armTimer(w, d)
	return &fakeTimer{f: f, w: w}
}

// NewTicker returns a ticker of the fake whose first tick comes when the
// fake reaches Now()+period. A period of zero or less is refused with
// CodePeriod.
func (f *Fake) NewTicker(period time.Duration) (Ticker, error) {
	if period <= 0 {
		return nil, periodError(period)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	w := newFakeWaiter(fakeTickBuffer, period)
	f.arm(w, f.now.Add(period))
	return &fakeTicker{f: f, w: w}, nil
}

// newFakeWaiter returns a waiter whose channel holds buffer times, of the
// function that called NewTimer or NewTicker; period is zero for a timer.
func newFakeWaiter(buffer int, period time.Duration) *fakeWaiter {
	maker := makerFunction()
	return &fakeWaiter{ch: make(chan time.Time, buffer), period: period, maker: maker, owner: packageOf(maker)}
}

// changedLocked returns the channel that is closed at the next change of
// the number of waiters. f.mu must be held.
func (f *Fake) changedLocked() chan struct{} {
	if f.changed == nil {
		f.changed = make(chan struct{})
	}
	return f.changed
}

// countChanged wakes every WaitForWaiters. f.mu must be held.
func (f *Fake) countChanged() {
	close(f.changedLocked())
	f.changed = make(chan struct{})
}

// armTimer makes w wait until Now()+d, or fires it at once when d is zero
// or less. f.mu must be held.
func (f *Fake) armTimer(w *fakeWaiter, d time.Duration) {
	if d <= 0 {
		f.disarm(w)
		send(w.ch, f.now)
		return
	}
	f.arm(w, f.now.Add(d))
}

// arm makes w wait until when. f.mu must be held.
func (f *Fake) arm(w *fakeWaiter, when time.Time) {
	f.made++
	w.armed, w.when, w.order = f.now, when, f.made
	if !w.active {
		w.active = true
		f.waiting = append(f.waiting, w)
		f.countChanged()
	}
}

// disarm takes w off the waiters. f.mu must be held.
func (f *Fake) disarm(w *fakeWaiter) {
	if !w.active {
		return
	}
	w.active = false
	for i, other := range f.waiting {
		if other == w {
			f.waiting = append(f.waiting[:i], f.waiting[i+1:]...)
			break
		}
	}
	f.countChanged()
}

// moveTo sets the time to target. Moving forward fires the due waiters one
// deadline at a time, earliest first, each at its own deadline. f.mu must
// be held.
func (f *Fake) moveTo(target time.Time) {
	for {
		var next *fakeWaiter
		for _, w := range f.waiting {
			if w.when.After(target) {
				continue
			}
			if next == nil || w.when.Before(next.when) || (w.when.Equal(next.when) && w.order < next.order) {
				next = w
			}
		}
		if next == nil {
			break
		}
		send(next.ch, next.when)
		if next.period == 0 {
			f.disarm(next)
			continue
		}
		when := next.when.Add(next.period)
		if len(next.ch) == cap(next.ch) && !when.After(target) {
			// The buffer is full, so every further tick up to target would
			// be dropped: skip to the first one after target, keeping the
			// ticker's phase.
			skipped := target.Sub(when) / next.period
			when = when.Add((skipped + 1) * next.period)
		}
		f.made++
		next.armed, next.when, next.order = next.when, when, f.made
	}
	f.now = target
}

// send puts t on ch unless ch is full.
func send(ch chan time.Time, t time.Time) {
	select {
	case ch <- t:
	default:
	}
}

// drain empties ch of the times it holds and reports whether it held one.
func drain(ch chan time.Time) bool {
	drained := false
	for {
		select {
		case <-ch:
			drained = true
		default:
			return drained
		}
	}
}

type fakeTimer struct {
	f *Fake
	w *fakeWaiter
}

func (t *fakeTimer) C() <-chan time.Time { return t.w.ch }

// Stop and Reset report true when the timer was waiting or had sent a time
// nobody received, as the time package's timer does: its deadline passing
// unseen does not make it stopped.
func (t *fakeTimer) Stop() bool {
	t.f.mu.Lock()
	defer t.f.mu.Unlock()
	waiting := t.w.active
	t.f.disarm(t.w)
	drained := drain(t.w.ch)
	return waiting || drained
}

func (t *fakeTimer) Reset(d time.Duration) bool {
	t.f.mu.Lock()
	defer t.f.mu.Unlock()
	waiting := t.w.active
	drained := drain(t.w.ch)
	t.f.armTimer(t.w, d)
	return waiting || drained
}

type fakeTicker struct {
	f *Fake
	w *fakeWaiter
}

func (t *fakeTicker) C() <-chan time.Time { return t.w.ch }

func (t *fakeTicker) Stop() {
	t.f.mu.Lock()
	defer t.f.mu.Unlock()
	t.f.disarm(t.w)
	_ = drain(t.w.ch)
}

func (t *fakeTicker) Reset(period time.Duration) error {
	if period <= 0 {
		return periodError(period)
	}
	t.f.mu.Lock()
	defer t.f.mu.Unlock()
	_ = drain(t.w.ch)
	t.w.period = period
	t.f.arm(t.w, t.f.now.Add(period))
	return nil
}
