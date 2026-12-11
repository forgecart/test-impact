// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// The zero levels are every rule at the first level of its ladder: the
// widest, the selection as it always was.
func TestTheZeroLevelsAreEveryRuleAtItsWidest(t *testing.T) {
	t.Parallel()
	var zero testimpact.Levels
	for _, l := range testimpact.Rules() {
		if got := zero.Of(l.Rule); got != l.Levels[0] {
			t.Errorf("Levels{}.Of(%s) = %q, want %q, the first of its ladder %q", l.Rule, got, l.Levels[0], l.Levels)
		}
		if len(l.Levels) < 2 {
			t.Errorf("%s: ladder %q, want a widest level and a narrower one", l.Rule, l.Levels)
		}
	}
	if zero.String() != "" {
		t.Errorf("Levels{}.String() = %q, want \"\"", zero.String())
	}
}

// ParseLevels reads what Levels.String writes, keeps the widest level as
// written, and refuses a rule or a level it does not know.
func TestParseLevelsReadsWhatStringWrites(t *testing.T) {
	t.Parallel()
	if got, err := testimpact.ParseLevels(""); err != nil || got != (testimpact.Levels{}) {
		t.Errorf("ParseLevels(\"\") = %+v, %v; want Levels{}", got, err)
	}
	for _, c := range []struct {
		text, written string
		want          testimpact.Levels
	}{
		{"sometimes=function,stale=came", "sometimes=function,stale=came", testimpact.Levels{Sometimes: "function", Stale: "came"}},
		{"stale=came,sometimes=function", "sometimes=function,stale=came", testimpact.Levels{Sometimes: "function", Stale: "came"}},
		{"registration=readers,startup=probe,declUses=direct", "registration=readers,startup=probe,declUses=direct", testimpact.Levels{Registration: "readers", Startup: "probe", DeclUses: "direct"}},
		// Every rule named at its widest is Levels{}.
		{"sometimes=package,stale=db+came,registration=readers+probe,startup=every-linker,declUses=transitive", "", testimpact.Levels{}},
		{"sometimes=package,stale=came", "stale=came", testimpact.Levels{Stale: "came"}},
	} {
		got, err := testimpact.ParseLevels(c.text)
		if err != nil || got != c.want {
			t.Errorf("ParseLevels(%q) = %+v, %v; want %+v", c.text, got, err, c.want)
			continue
		}
		if got.String() != c.written {
			t.Errorf("ParseLevels(%q).String() = %q, want %q", c.text, got.String(), c.written)
		}
		again, err := testimpact.ParseLevels(got.String())
		if err != nil || again.String() != got.String() {
			t.Errorf("ParseLevels(%q) = %+v, %v; want it to write %q again", got.String(), again, err, got.String())
		}
	}
	for _, text := range []string{"sometimes=nope", "nope=function", "sometimes", "sometimes=function,sometimes=function", "sometimes=function,", "startup=Probe"} {
		if got, err := testimpact.ParseLevels(text); !fail.Has(err, testimpact.CodeLevels) {
			t.Errorf("ParseLevels(%q) = %+v, %v; want %s", text, got, err, testimpact.CodeLevels)
		}
	}
}

// With sets one rule and keeps the others, the widest level as the empty
// one; Of reads a level its ladder does not hold as the widest.
func TestWithSetsOneRule(t *testing.T) {
	t.Parallel()
	l := testimpact.Levels{}.With(testimpact.RuleStartup, "probe").With(testimpact.RuleStale, "came")
	if l.Of(testimpact.RuleStartup) != "probe" || l.Of(testimpact.RuleStale) != "came" || l.Of(testimpact.RuleSometimes) != "package" {
		t.Errorf("levels %+v, want startup=probe, stale=came, sometimes at its widest", l)
	}
	if back := l.With(testimpact.RuleStartup, "every-linker").With(testimpact.RuleStale, "db+came"); back != (testimpact.Levels{}) {
		t.Errorf("every rule set back to its widest: %+v, want Levels{}", back)
	}
	// Rules and LadderOf hand out copies.
	rules := testimpact.Rules()
	rules[0].Levels[0] = "changed"
	if ladder, ok := testimpact.LadderOf(rules[0].Rule); !ok || ladder[0] == "changed" || testimpact.Rules()[0].Levels[0] == "changed" {
		t.Errorf("a change to what Rules returned reached the ladders: %q", ladder)
	}
	if odd := (testimpact.Levels{Sometimes: "block"}); odd.Of(testimpact.RuleSometimes) != "package" || odd.String() != "" {
		t.Errorf("an unknown level reads as %q (%q), want the widest", odd.Of(testimpact.RuleSometimes), odd.String())
	}
	if (testimpact.Levels{}).With("flaky", "all") != (testimpact.Levels{}) || (testimpact.Levels{}).Of("flaky") != "" {
		t.Errorf("an unknown rule changed the levels")
	}
}
