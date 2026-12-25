// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// The passes of a test after a merge. A module whose config has variants runs its
// tests once more for each (testimpact.Config.Variants), and the gate plans each
// pass by itself. The plan of a variant's pass may hold fewer tests than the plain
// one: its metBy leaves out those that never meet what the variant changes. So a
// test that failed in the pass of a variant alone is held against the gate's plan
// of that pass, and it runs again in it. A run that kept no such plan, and a test
// that failed in the plain pass too, are judged by the plain plan, as before.

import (
	"slices"
	"strings"

	"github.com/forgecart/test-impact"
)

// passesOf returns the variants in whose passes alone a test failed, "<package>
// <name>": in a recording (FailedIn) or in a plain run (restDone.Failed). nil for
// one that failed in the plain pass, and where the file does not say.
func (r recordedTests) passesOf(id string) []string {
	if passes := r.FailedIn[id]; len(passes) > 0 {
		return passes
	}
	if r.Rest != nil {
		if how := r.Rest.Failed[id]; how.Variant != "" {
			return []string{how.Variant}
		}
	}
	return nil
}

// failedIn says of the tests that failed in the shards of variants' passes and not
// in the plain pass in which they did, by "<package> <name>"; nil for none.
func failedIn(shards []*testimpact.Map) map[string][]string {
	out, plain := map[string][]string{}, map[string]bool{}
	for _, shard := range shards {
		for _, t := range shard.Tests {
			switch id := t.ID(); {
			case t.Passed:
			case shard.Variant == "":
				plain[id] = true
			case !slices.Contains(out[id], shard.Variant):
				out[id] = append(out[id], shard.Variant)
			}
		}
	}
	for id, passes := range out {
		slices.Sort(passes)
		if plain[id] {
			delete(out, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// keepSelection keeps what a run selected of a module's tests in one pass, in the
// place of an earlier plan of the same pass (gateSelection.Variants).
func keepSelection(selections map[string]gateSelection, module string, s gateSelection) {
	had, planned := selections[module]
	variants := had.Variants
	if s.Variant != "" {
		if variants == nil {
			variants = map[string]gateSelection{}
		}
		variants[s.Variant] = s
		if planned && had.Variant == "" {
			s = had
		}
	}
	s.Variants = variants
	selections[module] = s
}

// of returns the plan by which a test is judged that failed in the passes of these
// variants alone: that of the first of them which the run kept, one that did not
// pick the test before one that did. The run's plan of the plain pass where passes
// names none, and where the run kept no plan of them.
func (s gateSelection) of(id string, passes []string) gateSelection {
	var kept []gateSelection
	for _, variant := range passes {
		if plan, ok := s.Variants[variant]; ok {
			kept = append(kept, plan)
		}
	}
	if len(kept) == 0 {
		return s
	}
	if at := slices.IndexFunc(kept, func(plan gateSelection) bool { return !plan.selects(id) }); at >= 0 {
		return kept[at]
	}
	return kept[0]
}

// leftByMetBy says how the plan left a test out by the metBy of its variant, ""
// where it did not.
func (s gateSelection) leftByMetBy(id string) string {
	if !s.MetBy.Holds(id) {
		return ""
	}
	return s.MetBy.Said(s.Variant)
}

// leftByMetBy says how the gate of a landing left a test of the module that failed
// in the passes of these variants alone out of one, "" where it did not. It asks
// the plans of a pull request's run too, where no merge-queue run has the landing.
func (l landing) leftByMetBy(module, id string, passes []string) string {
	selections := l.Selections
	if l.ByPullRequest != nil {
		selections = l.ByPullRequest.Selections
	}
	return selections[module].of(id, passes).leftByMetBy(id)
}

// passOf returns the config of the pass a failed test runs again in: the plain one's
// or, for a test that failed in the passes of variants alone, that of the first of
// them. cannot says why it runs nowhere here: a variable of the variant is not set,
// for one.
func (a *attributor) passOf(f testimpact.Failure) (cfg *testimpact.Config, cannot string) {
	passes := a.passes(f.String())
	if len(passes) == 0 {
		return a.cfg, ""
	}
	cfg, err := forVariant(a.cfg, passes[0], a.says, a.w.getenv, true)
	if err != nil {
		return a.cfg, "it failed in the pass of the variant " + passes[0] + ", which does not run here: " + err.Error()
	}
	return cfg, ""
}

// leftOutBefore says of a test that failed in the pass of a variant alone which of
// the landings' gates had left it out of that pass by metBy, "" for none.
func (a *attributor) leftOutBefore(id string) string {
	passes := a.passes(id)
	if len(passes) == 0 {
		return ""
	}
	said, landings := "", []string{}
	for _, l := range a.candidates {
		if left := l.leftByMetBy(a.module, id, passes); left != "" {
			said, landings = left, append(landings, l.name())
		}
	}
	if said == "" {
		return ""
	}
	return "before the merge " + said + " (" + strings.Join(landings, ", ") + ")"
}
