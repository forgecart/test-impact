// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"reflect"
	"testing"

	"github.com/forgecart/test-impact"
)

// ownTrust is a trust section in shadow whose sometimes and stale may
// narrow one level, with the pull request's own level moved as given.
func ownTrust(onRed testimpact.Move, steps int, onGreen testimpact.Move) testimpact.Trust {
	t := sharedTrust()
	t.PR = testimpact.PRTrust{OnRed: onRed, Steps: steps, OnGreen: onGreen, Counts: []string{testimpact.CountTest}}
	return t
}

// mustLevels reads levels as Levels.String writes them.
func mustLevels(t *testing.T, text string) testimpact.Levels {
	t.Helper()
	l, err := testimpact.ParseLevels(text)
	if err != nil {
		t.Fatalf("levels %q: %v", text, err)
	}
	return l
}

// A pull request's own level starts at the shared level and moves by its
// own gate runs alone: its own red widens it by onRed, a green run brings
// it back by onGreen, nothing else moves it, and after every run no rule is
// narrower than shared.
func TestTheOwnLevelReplaysThePullRequestsRuns(t *testing.T) {
	t.Parallel()
	const shared = "sometimes=function,stale=came"
	red, green, nothing := testimpact.OwnRed, testimpact.OwnGreen, testimpact.OwnNothing
	for _, c := range []struct {
		name     string
		trust    testimpact.Trust
		outcomes []testimpact.OwnOutcome
		want     []string
	}{
		{"no run stays at shared", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStay), nil, nil},
		{"an own red resets", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStay), []testimpact.OwnOutcome{red}, []string{""}},
		{"step with steps 1", ownTrust(testimpact.MoveStep, 1, testimpact.MoveStay), []testimpact.OwnOutcome{red}, []string{""}},
		{"step with steps 2", ownTrust(testimpact.MoveStep, 2, testimpact.MoveStay), []testimpact.OwnOutcome{red, red}, []string{"", ""}},
		// A flake, an inherited, nontest or unjudged failure, a cancelled
		// run and a missing verdict are each OwnNothing (prlevels classes
		// them).
		{"what is no own red moves nothing", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStep), []testimpact.OwnOutcome{nothing, nothing}, []string{shared, shared}},
		{"what is no own red leaves a widened level", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStep), []testimpact.OwnOutcome{red, nothing}, []string{"", ""}},
		{"onGreen step goes one level toward shared", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStep), []testimpact.OwnOutcome{red, green, green}, []string{"", shared, shared}},
		{"onGreen shared goes straight back", ownTrust(testimpact.MoveReset, 1, testimpact.MoveShared), []testimpact.OwnOutcome{red, green}, []string{"", shared}},
		{"onGreen stay keeps it wide", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStay), []testimpact.OwnOutcome{red, green, green}, []string{"", "", ""}},
		{"a green at shared stays at shared", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStep), []testimpact.OwnOutcome{green}, []string{shared}},
		{"a red after a green widens again", ownTrust(testimpact.MoveReset, 1, testimpact.MoveShared), []testimpact.OwnOutcome{red, green, red}, []string{"", shared, ""}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			last, after := c.trust.ReplayOwn(mustLevels(t, shared), c.outcomes)
			got := make([]string, len(after))
			for i, l := range after {
				got[i] = l.String()
			}
			if len(c.want) == 0 && len(got) == 0 {
				got = nil
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("after each run %q, want %q", got, c.want)
			}
			want := shared
			if len(c.want) > 0 {
				want = c.want[len(c.want)-1]
			}
			if last.String() != want {
				t.Errorf("the own level %q, want %q", last.String(), want)
			}
		})
	}
}

// trust.pr.reds is how many reds of its own, since the last green run, widen
// a pull request's own level: the reds before move nothing, the one that
// reaches the number widens, and so does each after it. A green run sets the
// count to 0, and an outcome that moves nothing leaves it.
func TestTheOwnLevelWidensAtTheNumberOfRedsTheConfigSays(t *testing.T) {
	t.Parallel()
	const shared = "sometimes=function,stale=came"
	red, green, nothing := testimpact.OwnRed, testimpact.OwnGreen, testimpact.OwnNothing
	for _, c := range []struct {
		name     string
		onGreen  testimpact.Move
		outcomes []testimpact.OwnOutcome
		want     []string
		reds     []int
	}{
		{"two reds", testimpact.MoveStay, []testimpact.OwnOutcome{red, red}, []string{shared, shared}, []int{1, 2}},
		{"three reds, and one after", testimpact.MoveStay, []testimpact.OwnOutcome{red, red, red, red}, []string{shared, shared, "", ""}, []int{1, 2, 3, 4}},
		{"a green sets the count to 0", testimpact.MoveStay, []testimpact.OwnOutcome{red, red, green, red}, []string{shared, shared, shared, shared}, []int{1, 2, 0, 1}},
		{"what moves nothing leaves the count", testimpact.MoveStay, []testimpact.OwnOutcome{red, red, nothing, red}, []string{shared, shared, shared, ""}, []int{1, 2, 2, 3}},
		{"onGreen stay keeps it wide", testimpact.MoveStay, []testimpact.OwnOutcome{red, red, red, green, red}, []string{shared, shared, "", "", ""}, []int{1, 2, 3, 0, 1}},
		{"onGreen shared, and the count starts again", testimpact.MoveShared, []testimpact.OwnOutcome{red, red, red, green, red, red, red}, []string{shared, shared, "", shared, shared, shared, ""}, []int{1, 2, 3, 0, 1, 2, 3}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			trust := ownTrust(testimpact.MoveReset, 1, c.onGreen)
			trust.PR.Reds = 3
			last, after := trust.ReplayOwn(mustLevels(t, shared), c.outcomes)
			got := make([]string, len(after))
			for i, l := range after {
				got[i] = l.String()
			}
			if !reflect.DeepEqual(got, c.want) || last != after[len(after)-1] {
				t.Errorf("after each run %q, the last %q; want %q", got, last, c.want)
			}
			if reds := testimpact.OwnReds(c.outcomes); !reflect.DeepEqual(reds, c.reds) {
				t.Errorf("reds after each run %v, want %v", reds, c.reds)
			}
		})
	}
}

// With trust.pr.reds 1, and without one, every outcome moves the own level
// by itself, as MoveOwn does: after every order of outcomes.
func TestOneRedIsEnoughWhereTheConfigSaysNoMore(t *testing.T) {
	t.Parallel()
	shared := mustLevels(t, "sometimes=function,stale=came")
	orders := [][]testimpact.OwnOutcome{nil}
	for range 5 {
		var longer [][]testimpact.OwnOutcome
		for _, order := range orders {
			for _, next := range []testimpact.OwnOutcome{testimpact.OwnNothing, testimpact.OwnRed, testimpact.OwnGreen} {
				longer = append(longer, append(order[:len(order):len(order)], next))
			}
		}
		orders = longer
	}
	for _, onRed := range []testimpact.Move{testimpact.MoveReset, testimpact.MoveStep} {
		for _, onGreen := range []testimpact.Move{testimpact.MoveStep, testimpact.MoveShared, testimpact.MoveStay} {
			for _, reds := range []int{0, testimpact.NeutralReds} {
				trust := ownTrust(onRed, 1, onGreen)
				trust.PR.Reds = reds
				for _, order := range orders {
					want, own := []testimpact.Levels{}, shared
					for _, outcome := range order {
						own = trust.MoveOwn(own, shared, outcome)
						want = append(want, own)
					}
					if last, after := trust.ReplayOwn(shared, order); last != own || !reflect.DeepEqual(after, want) {
						t.Errorf("onRed %s, onGreen %s, reds %d: after %q %v, want %v", onRed, onGreen, reds, order, after, want)
					}
				}
			}
		}
	}
}

// On a ladder of three levels each move goes as far as it says: onRed step
// by steps levels toward the widest, onGreen step one level toward shared,
// onGreen shared straight back, stay nowhere; and no move leaves a rule
// narrower than shared, even one whose own level is.
func TestMoveOwnStepsAlongALadderOfThreeLevels(t *testing.T) {
	t.Parallel()
	ladders := []testimpact.Ladder{{Rule: testimpact.RuleSometimes, Levels: []string{"a", "b", "c"}}}
	at := func(level string) map[testimpact.RuleID]string {
		return map[testimpact.RuleID]string{testimpact.RuleSometimes: level}
	}
	for _, c := range []struct {
		name              string
		trust             testimpact.Trust
		own, shared, want string
		outcome           testimpact.OwnOutcome
	}{
		{"red reset", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStay), "c", "c", "a", testimpact.OwnRed},
		{"red step 1", ownTrust(testimpact.MoveStep, 1, testimpact.MoveStay), "c", "c", "b", testimpact.OwnRed},
		{"red step 2", ownTrust(testimpact.MoveStep, 2, testimpact.MoveStay), "c", "c", "a", testimpact.OwnRed},
		{"red step 2 from the middle stops at the widest", ownTrust(testimpact.MoveStep, 2, testimpact.MoveStay), "b", "c", "a", testimpact.OwnRed},
		{"green step from the widest", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStep), "a", "c", "b", testimpact.OwnGreen},
		{"green step from the middle", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStep), "b", "c", "c", testimpact.OwnGreen},
		{"green step at shared", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStep), "c", "c", "c", testimpact.OwnGreen},
		{"green shared", ownTrust(testimpact.MoveReset, 1, testimpact.MoveShared), "a", "c", "c", testimpact.OwnGreen},
		{"green stay", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStay), "a", "c", "a", testimpact.OwnGreen},
		{"nothing", ownTrust(testimpact.MoveReset, 1, testimpact.MoveShared), "a", "c", "a", testimpact.OwnNothing},
		{"an own level narrower than shared is put back", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStay), "c", "b", "b", testimpact.OwnNothing},
		{"a green step never goes past shared", ownTrust(testimpact.MoveReset, 1, testimpact.MoveStep), "c", "b", "b", testimpact.OwnGreen},
		{"a red step from narrower than shared", ownTrust(testimpact.MoveStep, 2, testimpact.MoveStay), "c", "b", "a", testimpact.OwnRed},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := testimpact.MoveOwnOn(c.trust, ladders, at(c.own), at(c.shared), c.outcome)
			if !reflect.DeepEqual(got, at(c.want)) {
				t.Errorf("%s from %s at shared %s = %v, want %s", c.outcome, c.own, c.shared, got, c.want)
			}
		})
	}
}

// Wider takes, rule by rule, the level nearer the widest of its ladder, in
// either order, for every rule.
func TestWiderTakesTheWiderLevelOfEveryRule(t *testing.T) {
	t.Parallel()
	for _, ladder := range testimpact.Rules() {
		wide, narrow := ladder.Levels[0], ladder.Levels[len(ladder.Levels)-1]
		for _, c := range []struct{ a, b, want string }{
			{wide, narrow, wide},
			{narrow, wide, wide},
			{narrow, narrow, narrow},
			{wide, wide, wide},
		} {
			a := testimpact.Levels{}.With(ladder.Rule, c.a)
			b := testimpact.Levels{}.With(ladder.Rule, c.b)
			if got := testimpact.Wider(a, b).Of(ladder.Rule); got != c.want {
				t.Errorf("%s: the wider of %s and %s = %s, want %s", ladder.Rule, c.a, c.b, got, c.want)
			}
		}
	}
	// Each rule on its own: one set wider in some rules, the other in
	// others.
	a := mustLevels(t, "sometimes=function,startup=probe")
	b := mustLevels(t, "stale=came,startup=probe,declUses=direct")
	if got := testimpact.Wider(a, b).String(); got != "startup=probe" {
		t.Errorf("the wider of %s and %s = %q, want startup=probe alone", a, b, got)
	}
}

// The own level is never narrower than shared: after an own reset, a shared
// level that narrows later leaves the effective level at the own level;
// one that widens takes the effective level with it.
func TestTheOwnLevelIsNeverNarrowerThanShared(t *testing.T) {
	t.Parallel()
	trust := ownTrust(testimpact.MoveReset, 1, testimpact.MoveStay)
	own, _ := trust.ReplayOwn(mustLevels(t, "stale=came"), []testimpact.OwnOutcome{testimpact.OwnRed})
	if own != (testimpact.Levels{}) {
		t.Fatalf("after an own red the own level is %q, want the widest", own)
	}
	// Shared narrows after the reset: the own level stays wider.
	if got := testimpact.Wider(mustLevels(t, "sometimes=function,stale=came"), own); got != own {
		t.Errorf("shared narrowed after an own reset: effective %q, want the own level, the widest", got)
	}
	// Shared widens: the effective level follows it.
	narrowOwn := mustLevels(t, "sometimes=function,stale=came")
	if got := testimpact.Wider(mustLevels(t, "stale=came"), narrowOwn); got.String() != "stale=came" {
		t.Errorf("shared widened sometimes: effective %q, want stale=came alone", got)
	}
	// And a replay from a shared level never leaves a rule narrower than it.
	for _, outcomes := range [][]testimpact.OwnOutcome{nil, {testimpact.OwnGreen}, {testimpact.OwnRed, testimpact.OwnGreen}, {testimpact.OwnNothing}} {
		for _, move := range []testimpact.Move{testimpact.MoveStep, testimpact.MoveShared, testimpact.MoveStay} {
			shared := mustLevels(t, "sometimes=function")
			got, _ := ownTrust(testimpact.MoveReset, 1, move).ReplayOwn(shared, outcomes)
			if testimpact.Wider(got, shared) != got {
				t.Errorf("onGreen %s, %q: own %q is narrower than shared %q", move, outcomes, got, shared)
			}
		}
	}
}
