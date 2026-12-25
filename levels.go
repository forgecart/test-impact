// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/forgecart/test-impact/internal/fail"
)

// Impact levels. Some rules of the selection are broad on purpose: a
// function that a test executes only sometimes reaches every test of its
// package, a change to what runs at start reaches every test whose binary
// links the package, an older record is picked again for a migration by all
// that the test's code can come to.
// Each such rule has a ladder of levels, widest first: the widest is the
// rule as it always was, and each level after it picks fewer tests. A
// repository narrows a rule one level at a time, while the recordings of
// every test after each landing keep showing that the narrower level left
// out no test it should have run (the trust section of the config).

// CodeLevels is a level or a rule that is not known, and a level file that
// cannot be read.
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
	// is picked again for a changed migration, fixture or roles file that its
	// code can come to a use of (olduse.go), for a keyed file it read and of
	// which a key came or went that it may ask for, for a part of a proto file
	// that it is not seen to meet (meetProtos), for a data file that a test
	// file of its package embeds, and for a file in
	// a package that came after the map's commit (one of which the
	// repository held no Go file but test files at the map's commit, and
	// holds another now). For a change that takes back what landed it is at
	// every level (takenback.go).
	RuleStale RuleID = "stale"
	// RuleRegistration is an init function that only registers into a
	// listed registry: at its widest it reaches the readers' tests and the
	// cheapest test of each binary that links the package. Its narrowest level
	// is for new entries of a registry whose entries act on call (oncall.go).
	RuleRegistration RuleID = "registration"
	// RuleStartup is a change to what runs when a process starts: at its
	// widest it reaches every test whose binary links the package.
	RuleStartup RuleID = "startup"
	// RuleDeclUses is a changed declaration followed to the code that
	// names it: at its widest it follows the declarations that name it in
	// turn, to the end.
	RuleDeclUses RuleID = "declUses"
	// RuleCommon is a change of code that a large part of the tests execute,
	// of which most of them learn the same: at its widest it reaches each of
	// them (common.go). A version that does not know a rule sets a level file
	// aside that names it, and this one came later than the others: it is
	// judged, and stands in a level file, only where the config's
	// trust.ladders names it (Trust.Rules).
	RuleCommon RuleID = "common"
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
	{Rule: RuleRegistration, Levels: []string{"readers+probe", levelReaders, levelOnCall}},
	{Rule: RuleStartup, Levels: []string{"every-linker", levelProbe}},
	{Rule: RuleDeclUses, Levels: []string{"transitive", levelDirect}},
	{Rule: RuleCommon, Levels: []string{"every", levelCover}},
}

// Rules returns every rule that has levels, each with the ladder of every
// level this version knows, widest first, in the order a level set is
// written in (Levels.String). Trust.Rules are those that a config judges.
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
	// under a package that came after the map's commit, for a data file that a
	// test file of its package embeds, and for a keyed file
	// a changed key of which code that came since names (stale).
	levelCame = "came"
	// levelReaders: an init function that only registers reaches the
	// readers' tests alone (pickRegistry).
	levelReaders = "readers"
	// levelOnCall: as levelReaders, but a new entry of a registry whose
	// entries act on call reaches the tests that look at the entries, and the
	// cheapest test of each binary, instead of the readers' tests
	// (pickRegistry); and a package that is linked for the first time and
	// does nothing at start but register is judged by its entries
	// (pickEntering).
	levelOnCall = "on-call"
	// levelProbe: what runs at start reaches the cheapest test of each
	// binary that links the package (pickStart).
	levelProbe = "probe"
	// levelDirect: a changed declaration reaches the code that names it,
	// and is followed no further (usersOf). What it would reach further is
	// still walked, withheld, so the level saves no selection time.
	levelDirect = "direct"
	// levelCover: of the tests that nothing but common code picks, those run
	// that together execute what stands behind it (sampleCommon).
	levelCover = "cover"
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
	Sometimes, Stale, Registration, Startup, DeclUses, Common string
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
	case RuleCommon:
		return &l.Common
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

// LevelFormat is the version of the level file's layout. A file of another
// format is not read: every rule is then at its widest.
const LevelFormat = 1

// LevelFile is the shared level of each rule, which only recordings of
// every test after a landing move, as the map's workflow publishes it
// beside the map: of one module and one map commit, the level of each rule
// by scope key (the module's directory for ScopeModule, "" for ScopeRepo).
type LevelFile struct {
	Format    int    `json:"format"`
	Module    string `json:"module"`
	MapCommit string `json:"mapCommit"`
	// Levels are the state of each rule by scope key and rule.
	Levels map[string]map[RuleID]RuleState `json:"levels"`
	// Digest is the first 12 hex digits of the SHA-256 of the file as it
	// was read, so that a plan made from it can be made again.
	Digest string `json:"-"`
}

// RuleState is what a level file holds of one rule under one scope key.
type RuleState struct {
	// Level is the rule's shared level.
	Level string `json:"level"`
	// Exposures are the rule's last exposures at Level, oldest first: at
	// most trust.shared.narrow.window of them. Any step of the level
	// starts them empty (Trust.MoveShared).
	Exposures []LevelExposure `json:"exposures,omitempty"`
	// LastNarrow and LastWiden say when the level last narrowed and last
	// widened: the RecordedAt of the map of that full run (RFC 3339, UTC).
	LastNarrow string `json:"lastNarrow,omitempty"`
	LastWiden  string `json:"lastWiden,omitempty"`
}

// ReadLevelFile reads a level file; name says the file in what fails. A
// file that is not JSON, or that names a rule or a level this version does
// not know, fails with CodeLevels. A file of another format, JSON null and
// {} (format 0) among them, is read as far as its format, module and map
// commit, and Shared says why its levels are not taken.
func ReadLevelFile(data []byte, name string) (*LevelFile, error) {
	var f LevelFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fail.Wrap(err, CodeLevels, "read the level file "+name)
	}
	sum := sha256.Sum256(data)
	f.Digest = hex.EncodeToString(sum[:])[:12]
	if f.Format != LevelFormat {
		return &f, nil
	}
	for _, key := range slices.Sorted(maps.Keys(f.Levels)) {
		rules := f.Levels[key]
		for _, rule := range slices.Sorted(maps.Keys(rules)) {
			ladder := ladderOf(rule)
			switch {
			case ladder == nil:
				return nil, fail.Newf(CodeLevels, "the level file %s names the rule %q under %q: the rules are %s", name, rule, key, ruleNames())
			case !slices.Contains(ladder, rules[rule].Level):
				return nil, fail.Newf(CodeLevels, "the level file %s gives %s under %q the level %q: its levels are %s", name, rule, key, rules[rule].Level, strings.Join(ladder, ", "))
			}
		}
	}
	return &f, nil
}

// Shared returns the levels the file holds for a plan of module from the
// map of mapCommit, by the scope's key; and, where it holds none that
// apply, every rule at its widest and why: a file of another format, of
// another module or map commit, or without the scope's key.
func (f *LevelFile) Shared(module, mapCommit string, scope TrustScope) (Levels, string) {
	key := module
	if scope == ScopeRepo {
		key = ""
	}
	switch {
	case f.Format != LevelFormat:
		return Levels{}, fmt.Sprintf("the level file is of format %d, and this version reads format %d", f.Format, LevelFormat)
	case f.Module != module:
		return Levels{}, fmt.Sprintf("the level file is of the module %q, not %s", f.Module, module)
	case f.MapCommit != mapCommit:
		return Levels{}, fmt.Sprintf("the level file is of the map commit %q, and the plan's map is of %q", f.MapCommit, mapCommit)
	}
	rules, ok := f.Levels[key]
	if !ok {
		return Levels{}, fmt.Sprintf("the level file holds no levels for the scope key %q", key)
	}
	var l Levels
	for rule, state := range rules {
		l = l.With(rule, state.Level)
	}
	return l, ""
}

// Clamp returns l with no rule narrower than its floor (Trust.Floor).
func (t Trust) Clamp(l Levels) Levels {
	for _, ladder := range ladders {
		if at, floor := slices.Index(ladder.Levels, l.Of(ladder.Rule)), slices.Index(ladder.Levels, t.Floor(ladder.Rule)); at > floor {
			l = l.With(ladder.Rule, ladder.Levels[max(floor, 0)])
		}
	}
	return l
}

// Combined is the key of Dropped under which a test goes that no single
// rule owns.
const Combined = "combined"

// PlanLevels is what the impact levels say of a plan made from its base
// (Plan.Levels): the levels it was judged at, and what they would have
// saved and left out.
type PlanLevels struct {
	// Mode and Scope are the config's (Trust).
	Mode  TrustMode  `json:"mode"`
	Scope TrustScope `json:"scope"`
	// From is the level file the shared levels were read from; nil
	// without one.
	From *LevelFrom `json:"from,omitempty"`
	// Shared are the levels of the file, Own the pull request's own level
	// (plan -own; nil without it), and Effective those the plan is judged
	// at: the wider of Shared and Own, rule by rule (Wider), with no rule
	// narrower than its floor. Each names every rule that the config judges
	// (Trust.Rules).
	Shared    map[RuleID]string `json:"shared"`
	Own       map[RuleID]string `json:"own,omitempty"`
	Effective map[RuleID]string `json:"effective"`
	// OwnFrom is the own level file Own was read from; nil without -own.
	OwnFrom *OwnFrom `json:"ownFrom,omitempty"`
	// Problem says why every rule is at its widest: no file, or one of
	// another map commit or module.
	Problem string `json:"problem,omitempty"`
	// Picked is how many tests the effective levels pick, PickedMillis
	// their time as recorded.
	Picked       int   `json:"picked"`
	PickedMillis int64 `json:"pickedMillis"`
	// Widest is, in mode on, the plan at the widest levels, which the plan
	// written is not: how many tests it picks and their time as recorded.
	// Nil in shadow, where the plan written is that plan.
	Widest *WidestPlan `json:"widest,omitempty"`
	// Dropped are the tests, each "<package> <name>", that the plan at the
	// widest levels picks and the effective levels do not, by the rule
	// that owns each: the one rule that, put back to its widest alone,
	// picks the test again, and not merely for the sample of the rule common.
	// A test that no rule picks again so, or more than one does, goes under
	// Combined. Sorted.
	Dropped map[string][]string `json:"dropped,omitempty"`
	// CombinedBy are, for each test under Combined, the rules that left it
	// out together: those that each pick it again put back alone, or,
	// where none does, every rule narrower than its widest. Sorted in the
	// order of Rules.
	CombinedBy map[string][]RuleID `json:"combinedBy,omitempty"`
	// Next is, for each rule, the plan with that rule one level narrower
	// than its effective level and every other rule at its effective level;
	// a rule at the end of its ladder has none.
	Next map[RuleID]NextLevel `json:"next,omitempty"`
}

// ModeText words the levels' mode for the plan's lines.
func (l *PlanLevels) ModeText() string {
	return string(l.Mode)
}

// WidestPlan is the size of the plan at the widest levels.
type WidestPlan struct {
	// Picks is how many tests it picks, every test for a plan of every
	// test; Millis their time as recorded.
	Picks  int   `json:"picks"`
	Millis int64 `json:"millis"`
}

// LevelFrom names the level file a plan's shared levels were read from.
type LevelFrom struct {
	// MapCommit is the file's map commit.
	MapCommit string `json:"mapCommit"`
	// SHA256 is the first 12 hex digits of the SHA-256 of the file.
	SHA256 string `json:"sha256"`
}

// OwnFrom names the own level file a plan's own levels were read from
// (testimpact prlevels).
type OwnFrom struct {
	// PR is the pull request the file is of, and MapCommit the map commit
	// of the shared level file it was worked out from.
	PR        int    `json:"pr,omitempty"`
	MapCommit string `json:"mapCommit,omitempty"`
	// SHA256 is the first 12 hex digits of the SHA-256 of the file; empty
	// where none was read.
	SHA256 string `json:"sha256,omitempty"`
	// Problem says why the own level is the shared one: the file's own
	// fallback, or why the plan did not take the file.
	Problem string `json:"problem,omitempty"`
}

// OwnLevels is a pull request's own level of a module as a plan takes it.
type OwnLevels struct {
	// Levels are the own levels: the shared ones where From.Problem says
	// why.
	Levels Levels
	From   OwnFrom
}

// Wider returns, rule by rule, the wider of the levels a and b: the one
// nearer the widest of the rule's ladder.
func Wider(a, b Levels) Levels {
	var out Levels
	for _, ladder := range ladders {
		at := min(slices.Index(ladder.Levels, a.Of(ladder.Rule)), slices.Index(ladder.Levels, b.Of(ladder.Rule)))
		out = out.With(ladder.Rule, ladder.Levels[max(at, 0)])
	}
	return out
}

// NextLevel is the plan at a rule's next narrower level.
type NextLevel struct {
	// Level is the rule's next level.
	Level string `json:"level"`
	// Picks is how many tests that plan picks, Millis their time as
	// recorded.
	Picks  int   `json:"picks"`
	Millis int64 `json:"millis"`
	// Dropped are the tests, each "<package> <name>", that the effective
	// levels pick and this level does not. Sorted.
	Dropped []string `json:"dropped,omitempty"`
	// BeyondFloor is set for a level narrower than the rule's floor: it is
	// shadowed only, and no level file may take it.
	BeyondFloor bool `json:"beyondFloor,omitempty"`
}

// ShadowLevels works out what the impact levels say of the plan widest,
// selected from in with every rule at its widest: the effective levels
// (shared clamped to the config's floors, Trust.Clamp), the plan at them,
// the tests they leave out by the rule that owns each, and the plan at each
// rule's next level. problem says why shared is every rule at its widest;
// from names the level file. selections is how many selections it made
// beside widest. A plan of every test stays one at every level: it is
// judged at none, and the levels say so.
func ShadowLevels(in Input, widest Plan, shared Levels, problem string, from *LevelFrom) (levels *PlanLevels, selections int) {
	return ShadowOwnLevels(in, widest, shared, nil, problem, from)
}

// ShadowOwnLevels is ShadowLevels with a pull request's own level: the
// effective levels are the wider of shared and own, rule by rule (Wider),
// clamped to the config's floors. A nil own is ShadowLevels.
func ShadowOwnLevels(in Input, widest Plan, shared Levels, own *OwnLevels, problem string, from *LevelFrom) (levels *PlanLevels, selections int) {
	levels, _, selections = judgeLevels(in, widest, shared, own, problem, from)
	return levels, selections
}

// OnLevels is ShadowOwnLevels for trust mode on: it returns the plan the
// gate runs, the plan at the effective levels, with what the levels say of
// it. Its levels block is ShadowOwnLevels' and Widest, the size of the
// plan at the widest levels, which it no longer is. A plan of every test
// stays one, and the widest plan is returned as it is, levels added, where
// the effective levels are every rule's widest: where the level file had a
// problem among them. The plan at the effective levels picks no test where
// it has none to pick, ModeEmpty. selections is how many selections it
// made beside widest.
func OnLevels(in Input, widest Plan, shared Levels, own *OwnLevels, problem string, from *LevelFrom) (plan Plan, selections int) {
	levels, at, selections := judgeLevels(in, widest, shared, own, problem, from)
	n, millis := picked(widest)
	levels.Widest = &WidestPlan{Picks: n, Millis: millis}
	plan = widest
	if widest.Mode != ModeFull {
		plan = at
		// What the caller set beside the selection is the widest plan's, and
		// the same for every level: the variant whose pass the plan is for,
		// and what it learnt of the map.
		plan.Variant = widest.Variant
		plan.MapRecordedAt, plan.MapCommitsBehind = widest.MapRecordedAt, widest.MapCommitsBehind
	}
	plan.Levels = levels
	return plan, selections
}

// judgeLevels is ShadowOwnLevels, and returns too the plan at the
// effective levels: widest for a plan of every test, and where they are
// every rule's widest.
func judgeLevels(in Input, widest Plan, shared Levels, own *OwnLevels, problem string, from *LevelFrom) (levels *PlanLevels, plan Plan, selections int) {
	trust := in.Config.Trust
	judged := shared
	if own != nil {
		judged = Wider(shared, own.Levels)
	}
	effective := trust.Clamp(judged)
	levels = &PlanLevels{Mode: trust.Mode, Scope: trust.Scope, From: from, Shared: trust.byRule(shared), Effective: trust.byRule(effective), Problem: problem}
	if own != nil {
		ownFrom := own.From
		levels.Own, levels.OwnFrom = trust.byRule(own.Levels), &ownFrom
	}
	if levels.Mode == "" {
		levels.Mode = TrustOff
	}
	if widest.Mode == ModeFull {
		levels.Picked, levels.PickedMillis = picked(widest)
		if levels.Problem == "" {
			levels.Problem = "the plan runs every test, which no level narrows"
		}
		return levels, widest, 0
	}
	plans := map[Levels]Plan{{}: widest}
	in.read = widest.read
	if left := widest.MetBy; left != nil {
		// What metBy leaves out is no level's, and the same at each.
		in.unmet = nameSet(left.Tests...)
	}
	at := func(l Levels) Plan {
		if p, ok := plans[l]; ok {
			return p
		}
		selections++
		with := in
		with.Levels = l
		plans[l] = Select(with)
		return plans[l]
	}
	plan = at(effective)
	levels.Picked, levels.PickedMillis = picked(plan)
	picks := pickSet(plan)
	dropped := missing(pickSet(widest), picks)
	if len(dropped) > 0 {
		owners := map[string][]RuleID{}
		for _, ladder := range ladders {
			if effective.Of(ladder.Rule) == ladder.Levels[0] {
				continue
			}
			wider := at(effective.With(ladder.Rule, ladder.Levels[0]))
			back := pickSet(wider)
			for _, id := range dropped {
				// Where the wider rule picks a test of common's sample, the
				// sample may take another test for it: common left that one out.
				if back[id] && !wider.sampled[id] {
					owners[id] = append(owners[id], ladder.Rule)
				}
			}
		}
		levels.Dropped = map[string][]string{}
		for _, id := range dropped {
			if len(owners[id]) == 1 {
				levels.Dropped[string(owners[id][0])] = append(levels.Dropped[string(owners[id][0])], id)
				continue
			}
			levels.Dropped[Combined] = append(levels.Dropped[Combined], id)
			by := owners[id]
			if len(by) == 0 {
				for _, ladder := range ladders {
					if effective.Of(ladder.Rule) != ladder.Levels[0] {
						by = append(by, ladder.Rule)
					}
				}
			}
			if levels.CombinedBy == nil {
				levels.CombinedBy = map[string][]RuleID{}
			}
			levels.CombinedBy[id] = by
		}
	}
	for _, ladder := range trust.Rules() {
		place := slices.Index(ladder.Levels, effective.Of(ladder.Rule))
		if place+1 >= len(ladder.Levels) {
			continue
		}
		level := ladder.Levels[place+1]
		next := at(effective.With(ladder.Rule, level))
		n := NextLevel{Level: level, Dropped: missing(picks, pickSet(next)), BeyondFloor: place+1 > slices.Index(ladder.Levels, trust.Floor(ladder.Rule))}
		n.Picks, n.Millis = picked(next)
		if levels.Next == nil {
			levels.Next = map[RuleID]NextLevel{}
		}
		levels.Next[ladder.Rule] = n
	}
	return levels, plan, selections
}

// byRule returns the level that l gives each rule the config judges, by rule.
func (t Trust) byRule(l Levels) map[RuleID]string {
	out := map[RuleID]string{}
	for _, ladder := range t.Rules() {
		out[ladder.Rule] = l.Of(ladder.Rule)
	}
	return out
}

// byRule returns the level of every rule, by rule.
func (l Levels) byRule() map[RuleID]string {
	out := map[RuleID]string{}
	for _, ladder := range ladders {
		out[ladder.Rule] = l.Of(ladder.Rule)
	}
	return out
}

// picked returns how many tests a plan runs and their time as recorded:
// every test for a plan of every test.
func picked(p Plan) (int, int64) {
	if p.Mode == ModeFull {
		return p.Tests, p.Millis
	}
	return len(p.Picks), p.PickedMillis
}

// pickSet returns the tests a plan picks, each "<package> <name>"; none
// for a plan of every test, which no level narrows.
func pickSet(p Plan) map[string]bool {
	set := map[string]bool{}
	if p.Mode == ModeFull {
		return set
	}
	for _, pick := range p.Picks {
		set[pick.Package+" "+pick.Name] = true
	}
	return set
}

// missing returns the tests of from that to does not hold, sorted.
func missing(from, to map[string]bool) []string {
	var out []string
	for id := range from {
		if !to[id] {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}
