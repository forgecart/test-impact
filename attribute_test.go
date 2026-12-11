// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The search for the landing that broke a test finds it wherever it lies
// among 14 landings in at most 4 runs, bisecting; among at most 3 it runs
// the test at each from the oldest; one is the guilty one without a run;
// and a run that cannot be done stops it with the places still in
// question.
func TestFindGuiltyBisectsFourteenLandingsInFourRuns(t *testing.T) {
	t.Parallel()
	for _, n := range []int{1, 2, 3, 4, 7, 14} {
		for guilty := range n {
			t.Run(fmt.Sprintf("%d of %d", guilty, n), func(t *testing.T) {
				t.Parallel()
				var asked []int
				lo, hi, err := testimpact.FindGuilty(n, func(place int) (bool, error) {
					if place == n-1 {
						t.Errorf("the newest landing, known red, was run at")
					}
					asked = append(asked, place)
					return place >= guilty, nil
				})
				if err != nil || lo != guilty || hi != guilty {
					t.Errorf("found %d..%d, %v; want %d", lo, hi, err, guilty)
				}
				most := 0
				for 1<<most < n {
					most++
				}
				if len(asked) > most {
					t.Errorf("%d runs (%v), want at most %d among %d landings", len(asked), asked, most, n)
				}
				if n == 14 && len(asked) > 4 {
					t.Errorf("among 14 landings: %d runs, want at most 4", len(asked))
				}
				if n <= testimpact.LinearMost {
					want := []int{}
					for place := 0; place < min(guilty+1, n-1); place++ {
						want = append(want, place)
					}
					if !slices.Equal(asked, want) && !(len(asked) == 0 && len(want) == 0) {
						t.Errorf("among %d landings the runs were at %v, want each from the oldest, %v", n, asked, want)
					}
				}
			})
		}
	}
	stop := errors.New("past the budget")
	lo, hi, err := testimpact.FindGuilty(14, func(place int) (bool, error) {
		if place == 6 {
			return false, nil
		}
		return false, stop
	})
	if !errors.Is(err, stop) || lo != 7 || hi != 13 {
		t.Errorf("a run that cannot be done: %d..%d, %v; want 7..13 still in question and its error", lo, hi, err)
	}
}

// What the gate's run of the landing that broke a test makes of it: landed
// red where it ran the test and the test failed there, unknown where it
// passed there, a narrowing miss of the rules whose levels left it out,
// and otherwise a rule gap of the rules the plan was judged narrower at.
func TestTheGuiltyLandingsPlanGivesTheClass(t *testing.T) {
	t.Parallel()
	const id = "e2e/a TestG"
	sometimes, stale, startup := testimpact.RuleSometimes, testimpact.RuleStale, testimpact.RuleStartup
	narrow := map[testimpact.RuleID]string{sometimes: "function", stale: "came", startup: "every-linker"}
	cases := []struct {
		name  string
		plan  testimpact.GuiltyPlan
		class testimpact.FailureClass
		rules []testimpact.RuleID
		why   string
	}{
		{"ran it and it failed there", testimpact.GuiltyPlan{Ran: true, FailedThere: true}, testimpact.ClassLandedRed, nil, "the pull request landed all the same"},
		{
			"ran it, failed there, though its levels would have left it out",
			testimpact.GuiltyPlan{Ran: true, FailedThere: true, Effective: narrow, Dropped: map[string][]string{"sometimes": {id}}},
			testimpact.ClassLandedRed, nil, "though its levels would have left it out (sometimes)",
		},
		{"ran it and it passed there", testimpact.GuiltyPlan{Ran: true}, testimpact.ClassUnknown, nil, "do not agree"},
		{
			"its levels left it out by one rule",
			testimpact.GuiltyPlan{Effective: narrow, Dropped: map[string][]string{"sometimes": {id}, "stale": {"e2e/a TestF"}}},
			testimpact.ClassNarrowingMiss, []testimpact.RuleID{sometimes}, "the wider level of sometimes picks it",
		},
		{
			"combined, by the rules combinedBy names",
			testimpact.GuiltyPlan{Effective: narrow, Dropped: map[string][]string{testimpact.Combined: {id}}, CombinedBy: map[string][]testimpact.RuleID{id: {stale, sometimes}}},
			testimpact.ClassNarrowingMiss, []testimpact.RuleID{sometimes, stale}, "sometimes, stale",
		},
		{
			"combined without combinedBy: each rule narrowed",
			testimpact.GuiltyPlan{Effective: narrow, Dropped: map[string][]string{testimpact.Combined: {id}}},
			testimpact.ClassNarrowingMiss, []testimpact.RuleID{sometimes, stale}, "sometimes, stale",
		},
		{
			"left out, and not by its levels",
			testimpact.GuiltyPlan{Effective: narrow, Dropped: map[string][]string{"sometimes": {"e2e/a TestF"}}},
			testimpact.ClassRuleGap, []testimpact.RuleID{sometimes, stale}, "even the widest levels do not pick it",
		},
		{"left out by a plan without levels", testimpact.GuiltyPlan{}, testimpact.ClassRuleGap, nil, "even the widest levels do not pick it"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			class, rules, why := c.plan.Attribute(id)
			if class != c.class || !reflect.DeepEqual(rules, c.rules) || !strings.Contains(why, c.why) {
				t.Errorf("= %s %v %q, want %s %v saying %q", class, rules, why, c.class, c.rules, c.why)
			}
		})
	}
	if got := testimpact.FailureClasses(); len(got) != 7 || got[0] != testimpact.ClassFlake || got[6] != testimpact.ClassRuleGap {
		t.Errorf("the classes = %v, want the seven in the order they are checked", got)
	}
}

// A rule gap moves the rules it names by ruleGap: none leaves them, step
// widens by steps levels, reset to the widest; a narrowing miss of the
// same rule widens it by onMiss instead.
func TestARuleGapMovesTheLevelByRuleGap(t *testing.T) {
	t.Parallel()
	sometimes := testimpact.RuleSometimes
	three := []string{"package", "middle", "function"}
	gap := map[testimpact.RuleID][]string{sometimes: {"e2e/a TestG"}}
	cases := []struct {
		name   string
		move   testimpact.Move
		missed bool
		want   string
		why    string
	}{
		{"none", testimpact.MoveNone, false, "function", "ruleGap none: 1 failed tests even the widest levels left out (e2e/a TestG) move nothing"},
		{"step", testimpact.MoveStep, false, "middle", "widened by ruleGap step: 1 failed tests even the widest levels left out (e2e/a TestG)"},
		{"reset", testimpact.MoveReset, false, "package", "widened by ruleGap reset"},
		{"a narrowing miss of the rule widens it by onMiss", testimpact.MoveStep, true, "package", "widened: 1 failed tests its narrower level left out"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			trust := sharedTrust()
			trust.Ladders = map[testimpact.RuleID][]string{sometimes: three}
			trust.Shared.RuleGap = c.move
			ev := testimpact.LevelEvidence{Gaps: gap}
			if c.missed {
				ev.Missed = gap
			}
			got, moves := testimpact.MoveSharedOn(trust, []testimpact.Ladder{{Rule: sometimes, Levels: three}}, map[testimpact.RuleID]testimpact.RuleState{sometimes: {Level: "function"}}, ev, fullRunAt)
			if got[sometimes].Level != c.want || !strings.Contains(moves[0].Why, c.why) {
				t.Errorf("sometimes = %+v, %q; want %s, saying %q", got[sometimes], moves[0].Why, c.want, c.why)
			}
			if widened := got[sometimes].LastWiden != ""; widened != (c.want != "function") {
				t.Errorf("lastWiden = %q, want it set only where the level widened", got[sometimes].LastWiden)
			}
		})
	}
}
