// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"fmt"
	"io"
	"maps"
	"slices"
	"sort"
	"strings"
)

// Failure is a test that failed in a run of every test. A package that
// failed without naming a test (it did not build, its process died, it ran
// out of time) has the name "": any of its tests may have been the one.
type Failure struct {
	// Package is the directory of the test's package.
	Package string `json:"package"`
	// Name is the top-level test's name.
	Name string `json:"name"`
	// Seed is the test's failure in Seed, as SeedFailure gives it; empty
	// where it failed otherwise.
	Seed string `json:"seed,omitempty"`
}

// SeedFailure returns how a test failed in Seed, from what it printed: the
// fixture, cut to its last Kit.SeedFailure.Keep path elements
// ("<context>/<file>.sql" for two), and the server's error, from the first
// line whose message, after go test's "<file>.go:<line>: ", starts with the
// kit's one failure in Seed, "<Kit.SeedFailure.Prefix><path>: <error>"
// (Seed's other messages are logged, never failed). The kit names the copy
// of the fixtures it read, which a recording makes in a scratch directory
// of its own, so the fixture is cut to what every copy names alike. Empty
// where no line is such a failure, and for a config whose kit says no such
// failure.
func (c *Config) SeedFailure(text string) string {
	if c.Kit == nil || c.Kit.SeedFailure == nil {
		return ""
	}
	prefix, keep := c.Kit.SeedFailure.Prefix, c.Kit.SeedFailure.Keep
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		place, message, ok := strings.Cut(line, ": ")
		if !ok || !goPlace(place) {
			continue
		}
		rest, ok := strings.CutPrefix(message, prefix)
		if !ok {
			continue
		}
		file, why, ok := strings.Cut(rest, ".sql: ")
		if !ok {
			continue
		}
		parts := strings.Split(file, "/")
		if len(parts) > keep {
			parts = parts[len(parts)-keep:]
		}
		return strings.Join(parts, "/") + ".sql: " + why
	}
	return ""
}

// goPlace reports whether text is the place go test puts before a test's
// message: "<file>.go:<line>".
func goPlace(text string) bool {
	file, line, ok := strings.Cut(text, ".go:")
	if !ok || file == "" || line == "" || strings.ContainsAny(file, " \t") {
		return false
	}
	for _, c := range line {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// Failures reads what go test printed, without -v or with it, for the
// tests that failed: "--- FAIL: <test>" lines, each counted for the package
// whose "FAIL <import path>" line follows them, an import path of the
// workspace (Config.PackageDir). A failure in Seed (SeedFailure) is read
// from the lines a test printed: without -v those after its "--- FAIL"
// line, with -v those after its "=== RUN", "=== CONT" or "=== NAME" line,
// up to the next such line or the next "--- " line.
func (c *Config) Failures(log []byte) []Failure {
	var failures []Failure
	seen := map[Failure]bool{}
	var names []string
	// current is the top-level test the lines are of; seeds the failures in
	// Seed of the package's tests so far.
	current := ""
	seeds := map[string]string{}
	top := func(rest string) string {
		name, _, _ := strings.Cut(rest, " ")
		name, _, _ = strings.Cut(name, "/")
		return name
	}
	for line := range strings.Lines(string(log)) {
		line = strings.TrimRight(line, "\r\n")
		trimmed := strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(trimmed, "--- FAIL: "); ok {
			name := top(rest)
			names = append(names, name)
			current = name
			continue
		}
		if rest, ok := strings.CutPrefix(trimmed, "--- "); ok {
			// A test that passed or skipped: what follows, without -v, is
			// its own.
			if _, after, ok := strings.Cut(rest, ": "); ok {
				current = top(after)
			}
			continue
		}
		if rest, ok := strings.CutPrefix(trimmed, "=== "); ok {
			// "=== RUN   TestX", "=== NAME  TestX": the words are padded.
			current = ""
			if words := strings.Fields(rest); len(words) > 1 {
				current = top(words[1])
			}
			continue
		}
		if why := c.SeedFailure(line); why != "" && current != "" && seeds[current] == "" {
			seeds[current] = why
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || (fields[0] != "FAIL" && fields[0] != "ok") {
			continue
		}
		dir, inside := c.PackageDir(fields[1])
		if !inside {
			continue
		}
		if fields[0] == "FAIL" {
			if len(names) == 0 {
				names = []string{""}
			}
			for _, name := range names {
				f := Failure{Package: dir, Name: name}
				if !seen[f] {
					seen[f] = true
					if name != "" {
						f.Seed = seeds[name]
					}
					failures = append(failures, f)
				}
			}
		}
		names, current, seeds = nil, "", map[string]string{}
	}
	sort.Slice(failures, func(i, j int) bool {
		if failures[i].Package != failures[j].Package {
			return failures[i].Package < failures[j].Package
		}
		return failures[i].Name < failures[j].Name
	})
	return failures
}

// Shadow is a selection held against a run of every test.
type Shadow struct {
	// Module, MapCommit and Mode are the plan's.
	Module    string `json:"module"`
	MapCommit string `json:"mapCommit"`
	Mode      string `json:"mode"`
	// Tests are all the tests; Picked those the plan would have run, in
	// PickedMillis as recorded, each test in a process of its own, against
	// Millis for all.
	Tests        int   `json:"tests"`
	Picked       int   `json:"picked"`
	Millis       int64 `json:"millis"`
	PickedMillis int64 `json:"pickedMillis"`
	// Failed are the tests that failed; Missed those of them the plan had
	// not picked. Answered are those the plan had not picked only because
	// a stand-in answered for their Seed (Plan.SeedDropped), and that
	// failed in Seed as a stand-in did in the same run: no miss.
	Failed   []Failure  `json:"failed,omitempty"`
	Missed   []Failure  `json:"missed,omitempty"`
	Answered []Answered `json:"answered,omitempty"`
	// LeftByMetBy are those of Missed that the plan, of a variant's pass, left out
	// by the variant's metBy (Plan.MetBy), and metBy says so.
	LeftByMetBy []Failure `json:"leftByMetBy,omitempty"`
	metBy       string
	// LevelsMissed are the failed tests the plan picked and the impact
	// levels would have left out (PlanLevels.Dropped): no MISS of the plan
	// that ran, and a narrowing miss of the levels.
	LevelsMissed []LevelsMiss `json:"levelsMissed,omitempty"`
	// RelatedLeft are the failed tests that the plan had picked before it was
	// narrowed to the tests related to its change (Plan.Related): no MISS, for a later
	// run of the change has to run them.
	RelatedLeft []Failure `json:"relatedLeft,omitempty"`
}

// LevelsMiss is a failed test that the impact levels would have left out.
type LevelsMiss struct {
	Failure
	// Rules are the keys of PlanLevels.Dropped that hold the test, or, for
	// a package that failed as a whole, its picked tests: the rule that owns
	// each, or Combined.
	Rules []string `json:"rules"`
	// CombinedBy are the rules that left the test out together, where it
	// is under Combined (PlanLevels.CombinedBy).
	CombinedBy []RuleID `json:"combinedBy,omitempty"`
}

// levelRules words a miss's rules for a line: each key, and the rules a
// combined one stands for.
func (m LevelsMiss) levelRules() string {
	words := slices.Clone(m.Rules)
	if len(m.CombinedBy) > 0 {
		by := make([]string, len(m.CombinedBy))
		for i, rule := range m.CombinedBy {
			by[i] = string(rule)
		}
		for i, word := range words {
			if word == Combined {
				words[i] = Combined + ": " + strings.Join(by, ", ")
			}
		}
	}
	return strings.Join(words, ", ")
}

// Answered is a failed test the plan had not picked whose failure a stand-in
// for Seed showed: both failed in Seed alike (SeedFailure).
type Answered struct {
	Failure
	// StandIn is the stand-in, "<package> <name>".
	StandIn string `json:"standIn"`
}

// SeedAnswer returns the stand-in that answers for a failed test the plan
// did not pick: the test is one only Seed reached and a stand-in answered
// for (dropped), it failed in Seed (seed, SeedFailure), and a stand-in
// failed in Seed alike in the same run (failedSeeds, by "<package> <name>").
// Empty where none does: the failure is then the selection's miss.
func SeedAnswer(id, seed string, standIns, dropped []string, failedSeeds map[string]string) string {
	if seed == "" || !slices.Contains(dropped, id) {
		return ""
	}
	for _, standIn := range standIns {
		if standIn != id && failedSeeds[standIn] == seed {
			return standIn
		}
	}
	return ""
}

// Compare holds a plan against the failures of a run of every test.
func Compare(p Plan, failures []Failure) Shadow {
	s := Shadow{Module: p.Module, MapCommit: p.MapCommit, Mode: p.Mode, Tests: p.Tests, Picked: len(p.Picks), Millis: p.Millis, PickedMillis: p.PickedMillis, Failed: failures}
	if p.Levels != nil {
		// A package that failed as a whole is left out by the levels where
		// they leave out a test of it and the plan picks no other: in
		// shadow the plan picks the tests the levels leave out, in on it
		// does not.
		dropped, keep := map[string][]string{}, map[string]bool{}
		for key, tests := range p.Levels.Dropped {
			for _, id := range tests {
				dropped[id] = append(dropped[id], key)
			}
		}
		for _, pick := range p.Picks {
			if _, out := dropped[pick.Package+" "+pick.Name]; !out {
				keep[pick.Package] = true
			}
		}
		for _, f := range failures {
			rules := map[string]bool{}
			if f.Name != "" {
				for _, key := range dropped[f.Package+" "+f.Name] {
					rules[key] = true
				}
			} else if !keep[f.Package] {
				for id, keys := range dropped {
					if pkg, _, _ := strings.Cut(id, " "); pkg == f.Package {
						for _, key := range keys {
							rules[key] = true
						}
					}
				}
			}
			if len(rules) > 0 {
				s.LevelsMissed = append(s.LevelsMissed, LevelsMiss{Failure: f, Rules: slices.Sorted(maps.Keys(rules)), CombinedBy: p.Levels.CombinedBy[f.Package+" "+f.Name]})
			}
		}
	}
	if p.Mode == ModeFull {
		s.Picked, s.PickedMillis = p.Tests, p.Millis
		return s
	}
	picked := map[string]bool{}
	inPackage := map[string]int{}
	for _, pick := range p.Picks {
		picked[pick.Package+" "+pick.Name] = true
		inPackage[pick.Package]++
	}
	seeds := map[string]string{}
	for _, f := range failures {
		if f.Name != "" && f.Seed != "" {
			seeds[f.Package+" "+f.Name] = f.Seed
		}
	}
	for _, f := range failures {
		// A package that failed as a whole is covered only where the plan
		// picked a test of it: the picked run would have failed the same.
		if (f.Name == "" && inPackage[f.Package] == 0) || (f.Name != "" && !picked[f.Package+" "+f.Name]) {
			if standIn := SeedAnswer(f.Package+" "+f.Name, f.Seed, p.SeedStandIns, p.SeedDropped, seeds); f.Name != "" && standIn != "" {
				s.Answered = append(s.Answered, Answered{Failure: f, StandIn: standIn})
				continue
			}
			if p.Related.leftOf(f) {
				s.RelatedLeft = append(s.RelatedLeft, f)
				continue
			}
			s.Missed = append(s.Missed, f)
			if p.MetBy.leftOf(f) {
				s.LeftByMetBy, s.metBy = append(s.LeftByMetBy, f), p.MetBy.Said(p.Variant)
			}
		}
	}
	return s
}

func (f Failure) String() string {
	if f.Name == "" {
		return f.Package + " (the package failed without naming a test)"
	}
	return f.Package + " " + f.Name
}

// leftBy ends the line of a missed test that metBy left out; "" for any other.
func (s Shadow) leftBy(f Failure) string {
	if !slices.Contains(s.LeftByMetBy, f) {
		return ""
	}
	return ": " + s.metBy
}

// Print writes the comparison as the job's log shows it: one MISS line for
// each failed test the plan had not picked.
func (s Shadow) Print(w io.Writer) {
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format+"\n", args...) }
	line("testimpact: %s: shadow: every test ran; the plan (%s) would have run %d of %d tests, %.0f s of %.0f s as recorded, each in a process of its own",
		s.Module, s.Mode, s.Picked, s.Tests, float64(s.PickedMillis)/1000, float64(s.Millis)/1000)
	for _, f := range s.Missed {
		line("testimpact: MISS %s: it failed, and the plan had not picked it%s", f, s.leftBy(f))
	}
	for _, a := range s.Answered {
		line("testimpact: ANSWERED %s: it failed in Seed as the stand-in %s did: %s", a.Failure, a.StandIn, a.Seed)
	}
	for _, m := range s.LevelsMissed {
		line("testimpact: LEVELS %s: it failed, and the levels would have left it out (%s)", m.Failure, m.levelRules())
	}
	for _, f := range s.RelatedLeft {
		line("testimpact: RELATED %s: it failed, and the plan narrowed to the related tests leaves it to a later run", f)
	}
	line("testimpact: %s: shadow: %d tests failed, %d MISS", s.Module, len(s.Failed), len(s.Missed))
	if len(s.Answered) > 0 {
		line("testimpact: %s: shadow: %d failed tests the plan had not picked are answered by a stand-in for Seed that failed alike: no MISS", s.Module, len(s.Answered))
	}
}

// Markdown writes the comparison for the job's summary.
func (s Shadow) Markdown(w io.Writer) {
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format+"\n", args...) }
	line("### Test selection in shadow: %s", s.Module)
	line("")
	line("Every test ran. The plan (%s, map of `%s`) would have run **%d of %d** tests: %.0f s of %.0f s as recorded, each in a process of its own.",
		s.Mode, s.MapCommit, s.Picked, s.Tests, float64(s.PickedMillis)/1000, float64(s.Millis)/1000)
	line("")
	line("Failed: %d. **MISS: %d** (a failed test the plan had not picked).", len(s.Failed), len(s.Missed))
	for _, f := range s.Missed {
		line("- MISS `%s`%s", f, s.leftBy(f))
	}
	if len(s.Answered) > 0 {
		line("")
		line("Answered: %d (a failed test the plan had not picked only because a stand-in answered for its Seed, and that failed in Seed as the stand-in did).", len(s.Answered))
		for _, a := range s.Answered {
			line("- ANSWERED `%s`: it failed in Seed as the stand-in `%s` did: %s", a.Failure, a.StandIn, a.Seed)
		}
	}
	if len(s.LevelsMissed) > 0 {
		line("")
		line("Levels: %d (a failed test the plan picked and the impact levels would have left out).", len(s.LevelsMissed))
		for _, m := range s.LevelsMissed {
			line("- LEVELS `%s`: it failed, and the levels would have left it out (%s)", m.Failure, m.levelRules())
		}
	}
	if len(s.RelatedLeft) > 0 {
		line("")
		line("Related: %d (a failed test that was picked, and that the plan narrowed to the related tests leaves to a later run).", len(s.RelatedLeft))
		for _, f := range s.RelatedLeft {
			line("- RELATED `%s`", f)
		}
	}
	line("")
}

// What the gate's step does with a plan (Plan.Action).
const (
	// ActionAffected: there is no map; the tests run as before there was
	// one, where the workspace finds their project affected.
	ActionAffected = "affected"
	// ActionShadow: every test runs, and the plan is held against the run.
	ActionShadow = "shadow"
	// ActionEvery: every test runs: the plan says so.
	ActionEvery = "every"
	// ActionPicked: the picked tests run.
	ActionPicked = "picked"
	// ActionNone: no test runs: the plan picked none.
	ActionNone = "none"
)

// ModeOn is the mode in which the gate runs the picked tests only. In any
// other, "shadow" by name, it runs every test and compares.
const ModeOn = "on"

// Action says what the gate's step does with the plan in a mode. Only the
// mode "on" lets a plan keep a test from running.
func (p Plan) Action(mode string) string {
	switch {
	case p.Mode == ModeFull && p.MapCommit == "":
		return ActionAffected
	case mode != ModeOn:
		return ActionShadow
	case p.Mode == ModePicked:
		return ActionPicked
	case p.Mode == ModeEmpty:
		return ActionNone
	}
	return ActionEvery
}
