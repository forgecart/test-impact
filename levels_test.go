// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// selectPlan is testimpact.Select for every selection of the package's
// tests. Where in leaves every rule at its widest, it also selects
// with every rule at its widest by name, and fails the test unless both
// plans are the same JSON bytes: no level changes a plan until it narrows
// a rule. And it selects with each rule at each narrower level on its own,
// the others at their widest, and fails the test unless every test that
// plan picks is one the widest plan picks, and unless the plan is the same
// JSON bytes when it is made from what the widest plan read (reading.go).
func selectPlan(t testing.TB, in testimpact.Input) testimpact.Plan {
	t.Helper()
	plan := testimpact.Select(in)
	if in.Levels != (testimpact.Levels{}) {
		return plan
	}
	named := in
	named.Levels = widestByName
	want, err := json.Marshal(plan)
	if err != nil {
		t.Fatalf("marshal the plan: %v", err)
	}
	got, err := json.Marshal(testimpact.Select(named))
	if err != nil {
		t.Fatalf("marshal the plan at every rule's widest level by name: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("at every rule's widest level by name (%+v) the plan is\n%s\nwant the plan of Levels{}\n%s", named.Levels, got, want)
	}
	widest := pickedIDs(plan)
	_, wideReached := testimpact.SelectReached(in)
	for _, l := range testimpact.Rules() {
		for _, level := range l.Levels[1:] {
			narrow := in
			narrow.Levels = testimpact.Levels{}.With(l.Rule, level)
			narrowPlan, reached := testimpact.SelectReached(narrow)
			for id := range pickedIDs(narrowPlan) {
				if !widest[id] {
					t.Errorf("at %s=%s the plan picks %s, which the widest plan does not", l.Rule, level, id)
				}
			}
			// What a narrower level leaves out it withholds: the tests
			// reached by code, which no stand-in for Seed may be, are the
			// widest level's.
			if !maps.Equal(reached, wideReached) {
				t.Errorf("at %s=%s the tests reached by code are %v, want the widest level's %v", l.Rule, level, slices.Sorted(maps.Keys(reached)), slices.Sorted(maps.Keys(wideReached)))
			}
			alone, err := json.Marshal(narrowPlan)
			if err != nil {
				t.Fatalf("marshal the plan at %s=%s: %v", l.Rule, level, err)
			}
			after, err := json.Marshal(testimpact.SelectAfter(plan, narrow))
			if err != nil {
				t.Fatalf("marshal the plan at %s=%s after the widest one: %v", l.Rule, level, err)
			}
			if !bytes.Equal(after, alone) {
				t.Errorf("at %s=%s the plan made from what the widest one read is\n%s\nwant the plan that reads by itself\n%s", l.Rule, level, after, alone)
			}
		}
	}
	return plan
}

// Every selection of the package's tests goes through selectPlan: so each
// is held to the same plan at every rule's widest level by name, and to the
// picks of each narrower level being among the widest plan's.
func TestEverySelectionOfTheTestsGoesThroughSelectPlan(t *testing.T) {
	t.Parallel()
	// The test files that selected before the levels came.
	selecting := []string{
		"base_test.go", "blocks_test.go", "build_test.go", "dbshared_test.go", "dbuse_test.go", "initialiser_test.go", "neutral_test.go",
		"precision_test.go", "reach_test.go", "recording_test.go", "select_test.go", "shared_test.go", "standin_test.go", "startup_test.go",
	}
	files, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatalf("list the test files: %v", err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		text := string(data)
		if file == "levels_test.go" {
			// selectPlan's own body is the one place that selects.
			start := strings.Index(text, "func selectPlan(")
			if start < 0 {
				t.Fatalf("%s holds no selectPlan", file)
			}
			end := strings.Index(text[start:], "\n}\n")
			if end < 0 {
				t.Fatalf("%s: selectPlan has no end", file)
			}
			text = text[:start] + text[start+end:]
		}
		if calls := strings.Count(text, "testimpact."+"Select("); calls != 0 {
			t.Errorf("%s calls testimpact.Select %d times beside selectPlan", file, calls)
		}
		if slices.Contains(selecting, file) && !strings.Contains(text, "selectPlan(t, ") {
			t.Errorf("%s does not select through selectPlan", file)
		}
	}
}

// widestByName is every rule at its widest, each level written out in its
// field (With would keep it as the empty one).
var widestByName = testimpact.Levels{Sometimes: "package", Stale: "db+came", Registration: "readers+probe", Startup: "every-linker", DeclUses: "transitive", Common: "every"}

// pickedIDs are the tests a plan picks, "<package> <name>": for a plan of
// every test, those it would have picked otherwise (Plan.Instead).
func pickedIDs(p testimpact.Plan) map[string]bool {
	ids := map[string]bool{}
	for _, pick := range p.Picks {
		ids[pick.Package+" "+pick.Name] = true
	}
	if p.Instead != nil {
		for _, id := range p.Instead.Picks {
			ids[id] = true
		}
	}
	return ids
}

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
	// selectPlan's levels by name are each rule at its widest, written out.
	for _, l := range testimpact.Rules() {
		if got := widestByName.Of(l.Rule); got != l.Levels[0] {
			t.Errorf("widestByName.Of(%s) = %q, want %q", l.Rule, got, l.Levels[0])
		}
	}
	if widestByName == (testimpact.Levels{}) || widestByName.String() != "" {
		t.Errorf("widestByName = %+v (%q), want every field written out at the widest", widestByName, widestByName.String())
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
		{"common=cover,startup=probe", "startup=probe,common=cover", testimpact.Levels{Startup: "probe", Common: "cover"}},
		// Every rule named at its widest is Levels{}.
		{"sometimes=package,stale=db+came,registration=readers+probe,startup=every-linker,declUses=transitive,common=every", "", testimpact.Levels{}},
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
