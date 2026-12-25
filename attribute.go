// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"maps"
	"slices"
	"strings"
)

// The attribution of a failed test of a full run. A test that fails in the
// recording of every test after the landings is not always one a narrower
// level let through: it may be a flake, it may fail under the recorder
// alone, it may have been red before the landings, and the landing that
// broke it may have run it in its gate and landed red all the same. Only a
// narrowing miss widens the shared level, and only the rule that left the
// test out; testimpact attribute gives each failed test one class, checked
// in the order of FailureClasses, with the landing that broke it.

// FailureClass is the class of a failed test of a recording of every test.
type FailureClass string

// The values of FailureClass, in the order a failed test is checked for
// them.
const (
	// ClassFlake: a run of the test again under the recorder, at the
	// recording's commit, passed.
	ClassFlake FailureClass = "flake"
	// ClassRecorderOnly: it failed again under the recorder, and passed
	// under go test -run.
	ClassRecorderOnly FailureClass = "recorder-only"
	// ClassInherited: the map before holds it as failed or skipped: it was
	// red before the landings, and no later landing is blamed for it.
	ClassInherited FailureClass = "inherited"
	// ClassLandedRed: the gate's run of the landing that broke it ran it,
	// it failed there, and the pull request landed all the same (an admin
	// merge).
	ClassLandedRed FailureClass = "landed-red"
	// ClassUnknown: no landing that broke it was found, or what its gate
	// ran cannot be read: that landing is no evidence for narrowing.
	ClassUnknown FailureClass = "unknown"
	// ClassMetBy: it failed in a variant's pass alone, and the gate's plan of that
	// pass, of the landing that broke it, left it out by the variant's metBy: no
	// evidence for or against a level of a rule.
	ClassMetBy FailureClass = "met-by"
	// ClassNarrowingMiss: the gate's plan of the landing that broke it left
	// it out, and a wider level of a rule picks it: that rule widens.
	ClassNarrowingMiss FailureClass = "narrowing-miss"
	// ClassRuleGap: the gate's plan left it out, and even the widest levels
	// do not pick it.
	ClassRuleGap FailureClass = "rule-gap"
)

// FailureClasses are the classes in the order a failed test is checked for
// them: a run again (flake), the recorder, the map before, the landing that
// broke it, then its plans.
func FailureClasses() []FailureClass {
	return []FailureClass{ClassFlake, ClassRecorderOnly, ClassInherited, ClassLandedRed, ClassUnknown, ClassMetBy, ClassNarrowingMiss, ClassRuleGap}
}

// LinearMost is the most landings the search for the one that broke a test
// runs the test at one by one; among more it bisects.
const LinearMost = 3

// FindGuilty searches n landings, oldest first, for the first at which a
// test is red: the newest is known red (the recording is of its commit),
// and the test was green before the oldest. red runs the test at the
// landing of a place and says whether it failed there. With at most
// LinearMost landings it runs at each from the oldest until one is red;
// with more it bisects, which takes at most ceil(log2 n) runs: 4 for 14.
// It returns the places the guilty landing lies between, lo == hi where
// it was found, and the error of a run that could not be done, with the
// places still in question. One landing is the guilty one without a run.
func FindGuilty(n int, red func(place int) (bool, error)) (lo, hi int, err error) {
	lo, hi = 0, n-1
	if n <= LinearMost {
		for ; lo < hi; lo++ {
			failed, err := red(lo)
			if err != nil {
				return lo, hi, err
			}
			if failed {
				return lo, lo, nil
			}
		}
		return lo, hi, nil
	}
	for lo < hi {
		mid := lo + (hi-lo)/2
		failed, err := red(mid)
		if err != nil {
			return lo, hi, err
		}
		if failed {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	return lo, hi, nil
}

// GuiltyPlan is what the gate's run of the landing that broke a test said
// of it: whether it ran the test and the test failed there, and the plan's
// levels block (PlanLevels).
type GuiltyPlan struct {
	// Ran is set where the run ran the test: its plan picked it, or was of
	// every test. In shadow the plan is the widest one.
	Ran bool
	// FailedThere is set where the test failed in that run.
	FailedThere bool
	// Effective, Dropped and CombinedBy are the plan's levels block; all
	// nil for a plan without one, which ran at the widest levels.
	Effective  map[RuleID]string
	Dropped    map[string][]string
	CombinedBy map[string][]RuleID
	// MetBy says how the plan left the test out by the metBy of its variant
	// (MetByLeft.Said); "" where it did not.
	MetBy string
}

// Attribute gives the class of a failed test, "<package> <name>", by the
// gate's run of the landing that broke it, the rules it widens or names,
// and why:
//
//   - the run ran it and it failed there: landed red;
//   - the run ran it and it passed there: unknown, for the runs again and
//     the gate do not agree;
//   - the plan left it out by the metBy of its variant (MetBy): no rule's;
//   - the plan's levels left it out (Dropped): a narrowing miss of each
//     rule that left it out (DroppedRules);
//   - else a rule gap: even the widest levels leave it out. The rules are
//     those the plan was judged narrower than their widest at
//     (NarrowedRules), which trust.shared.ruleGap moves.
func (p GuiltyPlan) Attribute(id string) (FailureClass, []RuleID, string) {
	dropped := DroppedRules(p.Dropped, p.CombinedBy, p.Effective, id)
	wouldLeave := ""
	if len(dropped) > 0 {
		wouldLeave = ", though its levels would have left it out (" + ruleList(dropped) + ")"
	}
	switch {
	case p.Ran && p.FailedThere:
		return ClassLandedRed, nil, "its gate ran it and it failed there, and the pull request landed all the same" + wouldLeave
	case p.Ran:
		return ClassUnknown, nil, "its gate ran it and it passed there: the runs again and the gate do not agree" + wouldLeave
	case p.MetBy != "":
		return ClassMetBy, nil, "its gate's plan did not run it: " + p.MetBy
	case len(dropped) > 0:
		return ClassNarrowingMiss, dropped, "its gate's plan left it out, and the wider level of " + ruleList(dropped) + " picks it"
	}
	narrowed := NarrowedRules(p.Effective)
	why := "its gate's plan left it out, and even the widest levels do not pick it"
	if len(narrowed) > 0 {
		why += "; the plan was judged narrower than the widest at " + ruleList(narrowed)
	}
	return ClassRuleGap, narrowed, why
}

// DroppedRules are the rules that left a test out by a plan's levels block,
// in the order of Rules: each rule a key of dropped that lists it names;
// under Combined, the rules combinedBy names for it, and where it names
// none, every rule the plan was judged narrower than its widest at.
func DroppedRules(dropped map[string][]string, combinedBy map[string][]RuleID, effective map[RuleID]string, id string) []RuleID {
	found := map[RuleID]bool{}
	for _, key := range slices.Sorted(maps.Keys(dropped)) {
		if !slices.Contains(dropped[key], id) {
			continue
		}
		if key != Combined {
			found[RuleID(key)] = true
			continue
		}
		rules := combinedBy[id]
		if len(rules) == 0 {
			rules = NarrowedRules(effective)
		}
		for _, rule := range rules {
			found[rule] = true
		}
	}
	var rules []RuleID
	for _, ladder := range ladders {
		if found[ladder.Rule] {
			rules = append(rules, ladder.Rule)
		}
	}
	return rules
}

// NarrowedRules are the rules a plan was judged narrower than their widest
// at, by its levels.effective, in the order of Rules.
func NarrowedRules(effective map[RuleID]string) []RuleID {
	var rules []RuleID
	for _, ladder := range ladders {
		if level, ok := effective[ladder.Rule]; ok && level != ladder.Levels[0] {
			rules = append(rules, ladder.Rule)
		}
	}
	return rules
}

func ruleList(rules []RuleID) string {
	names := make([]string, len(rules))
	for i, rule := range rules {
		names[i] = string(rule)
	}
	return strings.Join(names, ", ")
}
