// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"slices"
	"strings"

	"github.com/forgecart/test-impact/internal/fail"
)

// Impact levels. Some rules of the selection are broad on purpose: a
// function that a test executes only sometimes reaches every test of its
// package, a change to what runs at start reaches every test whose binary
// links the package, an older record is picked again for every migration.
// Each such rule has a ladder of levels, widest first: the widest is the
// rule as it always was, and each level after it picks fewer tests. A
// repository narrows a rule one level at a time, while the recordings of
// every test after each landing keep showing that the narrower level left
// out no test it should have run (the trust section of the config).

// CodeLevels is a level or a rule that is not known.
const CodeLevels fail.Code = "testimpact.levels"

// RuleID names a rule of the selection that has a ladder of levels.
type RuleID string

// The rules that have a ladder of levels.
const (
	// RuleSometimes is a changed function that a test executes in one run
	// and not in another: at its widest it reaches every test that executed
	// a function of its package.
	RuleSometimes RuleID = "sometimes"
	// RuleStale is a record older than the code it runs: at its widest it
	// is picked again for a changed migration, fixture or roles file, and
	// for a file in a package that came after the map's commit.
	RuleStale RuleID = "stale"
	// RuleRegistration is an init function that only registers into a
	// listed registry: at its widest it reaches the readers' tests and the
	// cheapest test of each binary that links the package.
	RuleRegistration RuleID = "registration"
	// RuleStartup is a change to what runs when a process starts: at its
	// widest it reaches every test whose binary links the package.
	RuleStartup RuleID = "startup"
	// RuleDeclUses is a changed declaration followed to the code that
	// names it: at its widest it follows the declarations that name it in
	// turn, to the end.
	RuleDeclUses RuleID = "declUses"
)

// Ladder is a rule's levels, widest first.
type Ladder struct {
	// Rule is the rule the levels are of.
	Rule RuleID
	// Levels are its levels, widest first: the first is the rule as it
	// always was.
	Levels []string
}

// ladders are the ladders Rules returns copies of.
var ladders = []Ladder{
	{Rule: RuleSometimes, Levels: []string{"package", levelFunction}},
	{Rule: RuleStale, Levels: []string{"db+came", levelCame}},
	{Rule: RuleRegistration, Levels: []string{"readers+probe", levelReaders}},
	{Rule: RuleStartup, Levels: []string{"every-linker", levelProbe}},
	{Rule: RuleDeclUses, Levels: []string{"transitive", levelDirect}},
}

// Rules returns every rule that has levels, each with the ladder of every
// level this version knows, widest first, in the order a level set is
// written in (Levels.String).
func Rules() []Ladder {
	out := make([]Ladder, len(ladders))
	for i, l := range ladders {
		out[i] = Ladder{Rule: l.Rule, Levels: slices.Clone(l.Levels)}
	}
	return out
}

// The narrower level of each rule, as the selection asks for it. The
// widest levels need no name of their own: an empty Levels field is one.
const (
	// levelFunction: a changed function that a test executes only
	// sometimes reaches the tests that executed it, of any block (pickKey).
	levelFunction = "function"
	// levelCame: an older record is picked again only for a file in or
	// under a package that came after the map's commit (stale).
	levelCame = "came"
	// levelReaders: an init function that only registers reaches the
	// readers' tests alone (pickRegistry).
	levelReaders = "readers"
	// levelProbe: what runs at start reaches the cheapest test of each
	// binary that links the package (pickStart).
	levelProbe = "probe"
	// levelDirect: a changed declaration reaches the code that names it,
	// and is followed no further (usersOf). What it would reach further is
	// still walked, withheld, so the level saves no selection time.
	levelDirect = "direct"
)

// LadderOf returns the ladder of every level this version knows of a rule,
// widest first; false for a rule it does not know.
func LadderOf(rule RuleID) ([]string, bool) {
	ladder := ladderOf(rule)
	return slices.Clone(ladder), ladder != nil
}

// ladderOf is LadderOf without the copy, for this package's own reading.
func ladderOf(rule RuleID) []string {
	for _, l := range ladders {
		if l.Rule == rule {
			return l.Levels
		}
	}
	return nil
}

// Levels is the level of each rule. A rule whose field is empty is at its
// widest, so the zero value is every rule at its widest: the selection as
// it always was. With and ParseLevels keep the widest level as the empty
// one, so that two Levels that say the same are equal. A field that names
// no level of its rule's ladder is read as the widest too; ParseLevels
// refuses one.
type Levels struct {
	Sometimes, Stale, Registration, Startup, DeclUses string
}

// field returns the place of a rule's level in l; nil for a rule this
// version does not know.
func (l *Levels) field(rule RuleID) *string {
	switch rule {
	case RuleSometimes:
		return &l.Sometimes
	case RuleStale:
		return &l.Stale
	case RuleRegistration:
		return &l.Registration
	case RuleStartup:
		return &l.Startup
	case RuleDeclUses:
		return &l.DeclUses
	}
	return nil
}

// Of returns the level of a rule: the widest of its ladder where l says
// none, or one its ladder does not hold; "" for a rule this version does
// not know.
func (l Levels) Of(rule RuleID) string {
	ladder := ladderOf(rule)
	if ladder == nil {
		return ""
	}
	if level := *l.field(rule); slices.Contains(ladder, level) {
		return level
	}
	return ladder[0]
}

// With returns l with the rule at level: the widest level as the empty
// one, any other as it is given. A rule this version does not know leaves
// l as it is.
func (l Levels) With(rule RuleID, level string) Levels {
	if f := l.field(rule); f != nil {
		if ladder := ladderOf(rule); level == ladder[0] {
			level = ""
		}
		*f = level
	}
	return l
}

// at reports whether a rule is at a level.
func (l Levels) at(rule RuleID, level string) bool { return l.Of(rule) == level }

// String writes the levels as ParseLevels reads them, "<rule>=<level>"
// for each rule narrower than its widest, joined by commas in the order of
// Rules: "" when every rule is at its widest.
func (l Levels) String() string {
	var parts []string
	for _, ladder := range ladders {
		if level := l.Of(ladder.Rule); level != ladder.Levels[0] {
			parts = append(parts, string(ladder.Rule)+"="+level)
		}
	}
	return strings.Join(parts, ",")
}

// ParseLevels reads levels written "<rule>=<level>,...": each rule at most
// once, each a rule of Rules and each level one of its ladder. A rule it
// does not name is at its widest, so "" is Levels{}, and so is every rule
// named at its widest (With).
func ParseLevels(text string) (Levels, error) {
	var l Levels
	if text == "" {
		return l, nil
	}
	seen := map[RuleID]bool{}
	for _, part := range strings.Split(text, ",") {
		name, level, ok := strings.Cut(part, "=")
		rule := RuleID(name)
		ladder := ladderOf(rule)
		known := ladder != nil
		switch {
		case !ok:
			return Levels{}, fail.Newf(CodeLevels, "the levels %q hold %q: each is <rule>=<level>", text, part)
		case !known:
			return Levels{}, fail.Newf(CodeLevels, "the levels %q name the rule %q: the rules are %s", text, name, ruleNames())
		case seen[rule]:
			return Levels{}, fail.Newf(CodeLevels, "the levels %q name the rule %s twice", text, name)
		case !slices.Contains(ladder, level):
			return Levels{}, fail.Newf(CodeLevels, "the levels %q give %s the level %q: its levels are %s", text, name, level, strings.Join(ladder, ", "))
		}
		seen[rule] = true
		l = l.With(rule, level)
	}
	return l, nil
}

// ruleNames lists the rules, for a message.
func ruleNames() string {
	var names []string
	for _, l := range ladders {
		names = append(names, string(l.Rule))
	}
	return strings.Join(names, ", ")
}

// levelTag ends the reason of a pick that only a narrower level of a rule
// gives: " [level <rule>=<level>]".
func levelTag(rule RuleID, level string) string {
	return " [level " + string(rule) + "=" + level + "]"
}
