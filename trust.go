// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The shared level. Only a recording of every test after a landing (a full
// run) moves it: testimpact levels works out, from the level file before
// and from what the gate's plans of the landings since said and what the
// recording found, the level file the map's workflow publishes beside the
// new map. A landing whose plan a rule's next narrower level would have
// reduced is an exposure of the rule. A test that level left out and that
// now runs a function the landing changed or added, which it did not run
// before and which few tests run, is a reach miss: the narrower level
// could not have seen that the change reaches it. A rule narrows after a
// window of exposures without more reach misses than allowed; a failed
// test of the recording that a landing's levels left out widens it. Time
// is the new map's RecordedAt, never the clock of the machine.

// LevelExposure is one landing whose gate plan a rule's next narrower level
// would have reduced.
type LevelExposure struct {
	// Landing is the landing's commit.
	Landing string `json:"landing"`
	// ReachMisses are the tests that next level left out that are reach
	// misses of the landing (ReachJudge.Misses), each "<package> <name>".
	// Sorted.
	ReachMisses []string `json:"reachMisses,omitempty"`
}

// LevelLanding is what the gate's plan of one landing said of the levels,
// as a full run holds it.
type LevelLanding struct {
	// Commit is the landing's commit.
	Commit string
	// Effective are the levels the plan was judged at, by rule
	// (PlanLevels.Effective).
	Effective map[RuleID]string
	// Exposed are, for each rule whose next level left out at least one
	// test the plan picked, the reach misses among those tests; a rule
	// whose next level left out none is not in it.
	Exposed map[RuleID][]string
}

// LevelEvidence is what a full run says of a module's shared levels.
type LevelEvidence struct {
	// Landings are the landings since the module's recording of every test
	// before, oldest first, whose gate plan was read and said what the
	// levels would do.
	Landings []LevelLanding
	// Missed are, by rule, the failed tests of the recording that a
	// landing's levels left out (PlanLevels.Dropped): each widens its rule
	// by trust.shared.onMiss. With testimpact attribute's classes, only
	// the narrowing misses.
	Missed map[RuleID][]string
	// Gaps are, by rule, the failed tests attribute found to be rule gaps
	// that the rule was judged narrower than its widest at: even the
	// widest levels would have left them out. Each moves its rule by
	// trust.shared.ruleGap.
	Gaps map[RuleID][]string
}

// LevelMove is what a full run did to one rule's shared level.
type LevelMove struct {
	Rule RuleID
	// From and To are the rule's level before and after.
	From, To string
	// Why says why it moved, or why it did not.
	Why string
}

// ScopeKey is the key of a module's levels in a level file: the module's
// directory for ScopeModule, "" for ScopeRepo (LevelFile.Shared).
func (t Trust) ScopeKey(module string) string {
	if t.Scope == ScopeRepo {
		return ""
	}
	return module
}

// CarryLevels returns the level file f carried on to the map of mapCommit
// of module, as a recording that is no evidence leaves it: the same levels
// under every key, and every rule at its widest under the scope's key
// where f holds none there. A nil f holds none. A rule that the config does
// not judge (Trust.Rules) stands under no key.
func (t Trust) CarryLevels(f *LevelFile, module, mapCommit string) *LevelFile {
	next := &LevelFile{Format: LevelFormat, Module: module, MapCommit: mapCommit, Levels: map[string]map[RuleID]RuleState{}}
	if f != nil {
		for key, rules := range f.Levels {
			next.Levels[key] = maps.Clone(rules)
			if !t.judges(RuleCommon) {
				delete(next.Levels[key], RuleCommon)
			}
		}
	}
	if key := t.ScopeKey(module); next.Levels[key] == nil {
		widest := map[RuleID]RuleState{}
		for _, ladder := range t.Rules() {
			widest[ladder.Rule] = RuleState{Level: ladder.Levels[0]}
		}
		next.Levels[key] = widest
	}
	return next
}

// NextLevels returns the level file after a full run of module, which
// recorded the map of mapCommit at the time at: f carried on to that map
// (CarryLevels), with the rules under the scope's key moved by the run's
// evidence (MoveShared) and every other key as it was.
func (t Trust) NextLevels(f *LevelFile, module, mapCommit string, ev LevelEvidence, at time.Time) (*LevelFile, []LevelMove) {
	next := t.CarryLevels(f, module, mapCommit)
	key := t.ScopeKey(module)
	var moves []LevelMove
	next.Levels[key], moves = t.MoveShared(next.Levels[key], ev, at)
	return next, moves
}

// MoveShared works out the shared level of each rule under one scope key
// after a full run, from the state before and the run's evidence, at the
// time at (the new map's RecordedAt). It returns the state of every rule that
// the config judges (Trust.Rules) and, for each in that order, what moved it or
// held it.
//
//   - A level narrower than the config's floor is first put back to the
//     floor.
//   - A rule that Missed names widens by trust.shared.onMiss: to its
//     widest, or by trust.shared.steps levels. It counts no exposure of
//     this run and does not narrow in it.
//   - A rule that Gaps names, and Missed does not, moves so by
//     trust.shared.ruleGap: not at all (none), by trust.shared.steps
//     levels (step), or to its widest (reset).
//   - Each landing whose plan was judged at the rule's level and whose
//     next level left out a test is an exposure; the last
//     trust.shared.narrow.window are kept, and a landing is counted once.
//   - The rule narrows by trust.shared.narrow.step levels, never past its
//     floor, when it holds a whole window of exposures with at most
//     maxReachMisses reach misses, it last narrowed at least every ago, and
//     it last widened at least cooldown ago.
//
// Any step of the level starts its window empty. Only the rules of the one
// scope key the state is of move. A rule at its floor still counts its
// exposures: they are of its next level, and a floor lowered later may
// narrow by them.
func (t Trust) MoveShared(before map[RuleID]RuleState, ev LevelEvidence, at time.Time) (map[RuleID]RuleState, []LevelMove) {
	return t.moveShared(t.Rules(), before, ev, at)
}

// moveShared is MoveShared on the ladders given, widest level first: those
// of Rules, or, in a test, ladders longer than any rule has yet.
func (t Trust) moveShared(ladders []Ladder, before map[RuleID]RuleState, ev LevelEvidence, at time.Time) (map[RuleID]RuleState, []LevelMove) {
	after := map[RuleID]RuleState{}
	var moves []LevelMove
	now := at.UTC().Format(time.RFC3339)
	for _, ladder := range ladders {
		rule := ladder.Rule
		state := before[rule]
		state.Exposures = slices.Clone(state.Exposures)
		place := max(slices.Index(ladder.Levels, state.Level), 0)
		floor := max(slices.Index(ladder.Levels, t.Floor(rule)), 0)
		move := LevelMove{Rule: rule, From: ladder.Levels[place]}
		var whys []string
		if place > floor {
			place, state.Exposures = floor, nil
			whys = append(whys, "put back to its floor "+ladder.Levels[floor])
		}
		gaps := ev.Gaps[rule]
		gap := len(gaps) > 0 && (t.Shared.RuleGap == MoveStep || t.Shared.RuleGap == MoveReset)
		if missed := ev.Missed[rule]; len(missed) > 0 || gap {
			if len(missed) > 0 {
				place = widened(place, t.Shared.OnMiss, t.Shared.Steps)
				whys = append(whys, fmt.Sprintf("widened: %d failed tests its narrower level left out (%s)", len(missed), missed[0]))
			} else {
				place = widened(place, t.Shared.RuleGap, t.Shared.Steps)
				whys = append(whys, fmt.Sprintf("widened by ruleGap %s: %d failed tests even the widest levels left out (%s)", t.Shared.RuleGap, len(gaps), gaps[0]))
			}
			state.Level, state.Exposures, state.LastWiden = ladder.Levels[place], nil, now
			move.To, move.Why = state.Level, strings.Join(whys, "; ")
			after[rule], moves = state, append(moves, move)
			continue
		}
		if len(gaps) > 0 {
			whys = append(whys, fmt.Sprintf("ruleGap none: %d failed tests even the widest levels left out (%s) move nothing", len(gaps), gaps[0]))
		}
		state.Level = ladder.Levels[place]
		for _, l := range ev.Landings {
			misses, exposed := l.Exposed[rule]
			if !exposed || l.Effective[rule] != state.Level || slices.ContainsFunc(state.Exposures, func(e LevelExposure) bool { return e.Landing == l.Commit }) {
				continue
			}
			misses = slices.Clone(misses)
			slices.Sort(misses)
			state.Exposures = append(state.Exposures, LevelExposure{Landing: l.Commit, ReachMisses: misses})
		}
		window := max(t.Shared.Narrow.Window, 1)
		if len(state.Exposures) > window {
			state.Exposures = state.Exposures[len(state.Exposures)-window:]
		}
		reachMisses := 0
		for _, e := range state.Exposures {
			reachMisses += len(e.ReachMisses)
		}
		held := ""
		switch {
		case place >= floor:
			held = "at its floor"
		case len(state.Exposures) < window:
			held = fmt.Sprintf("%d of %d exposures", len(state.Exposures), window)
		case reachMisses > t.Shared.Narrow.MaxReachMisses:
			held = fmt.Sprintf("%d reach misses in its last %d exposures, more than %d", reachMisses, window, t.Shared.Narrow.MaxReachMisses)
		default:
			held = t.waited(state, at)
		}
		if held == "" {
			place = narrowed(place, t.Shared.Narrow.Step, floor)
			state.Level, state.Exposures, state.LastNarrow = ladder.Levels[place], nil, now
			whys = append(whys, fmt.Sprintf("narrowed: %d exposures, %d reach misses", window, reachMisses))
		} else {
			whys = append(whys, fmt.Sprintf("held: %s (%d exposures, %d reach misses)", held, len(state.Exposures), reachMisses))
		}
		move.To, move.Why = state.Level, strings.Join(whys, "; ")
		if len(state.Exposures) == 0 {
			state.Exposures = nil
		}
		after[rule], moves = state, append(moves, move)
	}
	return after, moves
}

// waited says why a rule may not narrow yet by the time: it narrowed less
// than every ago, or widened less than cooldown ago; "" when it may. A time
// of the state that cannot be read, or that lies after at, holds it.
func (t Trust) waited(state RuleState, at time.Time) string {
	for _, last := range []struct {
		stamp, what string
		wait        time.Duration
	}{
		{state.LastNarrow, "narrowed", t.Shared.Narrow.Every},
		{state.LastWiden, "widened", t.Shared.Cooldown},
	} {
		if last.stamp == "" {
			continue
		}
		when, err := time.Parse(time.RFC3339, last.stamp)
		if err != nil {
			return fmt.Sprintf("it %s at %q, a time that cannot be read", last.what, last.stamp)
		}
		if at.Sub(when) < last.wait {
			return fmt.Sprintf("it %s at %s, less than %s before", last.what, last.stamp, durationText(last.wait))
		}
	}
	return ""
}

// widened returns the place on a ladder that a level at place widens to:
// the widest (0) for MoveReset, steps places toward it for MoveStep.
func widened(place int, move Move, steps int) int {
	if move == MoveStep {
		return max(place-max(steps, 1), 0)
	}
	return 0
}

// narrowed returns the place on a ladder that a level at place narrows to
// by step places, never past floor.
func narrowed(place, step, floor int) int {
	return min(place+max(step, 1), max(floor, place))
}

// durationText writes a duration as the config does: in whole days, hours
// or minutes.
func durationText(d time.Duration) string {
	switch {
	case d > 0 && d%(24*time.Hour) == 0:
		return strconv.FormatInt(int64(d/(24*time.Hour)), 10) + "d"
	case d > 0 && d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	}
	return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
}

// ReachJudge judges the tests a narrower level left out by the maps before
// and after a full run: the map the landings' plans were made from, and
// the map the full run recorded.
type ReachJudge struct {
	before, after *Map
	// runners are how many tests of after executed each function, by its
	// place in after.Funcs.
	runners []int
	// beforeTests and afterTests are the place of each test in its map, by
	// "<package> <name>"; beforeFuncs and afterFuncs the place of each
	// function in its map's Funcs, by key.
	beforeTests, afterTests map[string]int
	beforeFuncs, afterFuncs map[string]int
}

// NewReachJudge prepares the maps before and after a full run.
func NewReachJudge(before, after *Map) *ReachJudge {
	r := &ReachJudge{
		before: before, after: after, runners: make([]int, len(after.Funcs)),
		beforeTests: map[string]int{}, afterTests: map[string]int{}, beforeFuncs: map[string]int{}, afterFuncs: map[string]int{},
	}
	for at, key := range after.Funcs {
		r.afterFuncs[key] = at
	}
	for at, key := range before.Funcs {
		r.beforeFuncs[key] = at
	}
	for at, t := range after.Tests {
		r.afterTests[t.ID()] = at
		for _, f := range t.Executed {
			if f >= 0 && f < len(r.runners) {
				r.runners[f]++
			}
		}
	}
	for at, t := range before.Tests {
		r.beforeTests[t.ID()] = at
	}
	return r
}

// Misses returns the tests of dropped, each "<package> <name>", that are
// reach misses of a landing that changed or added the functions changed,
// each "<file>#<function>" (FuncKey): the test's record in the map after
// executes one of them that its record in the map before did not (or it
// has none there), and fewer than fewRunners tests of the map after
// execute that function. Sorted.
func (r *ReachJudge) Misses(changed, dropped []string, fewRunners int) []string {
	return r.misses(changed, dropped, func(place int) bool { return r.runners[place] < fewRunners })
}

// CommonMisses is Misses for the tests that the rule common left out of a plan
// that picks the tests picked, each "<package> <name>". Common code often
// brings a function to tests that did not execute it before, and the sample is
// there to stand for them: a function that a test of picked executes in the map
// after makes no reach miss.
func (r *ReachJudge) CommonMisses(changed, dropped, picked []string, fewRunners int) []string {
	return r.misses(changed, dropped, func(place int) bool {
		return r.runners[place] < fewRunners && !slices.ContainsFunc(picked, func(id string) bool {
			at, ok := r.afterTests[id]
			return ok && executes(r.after, at, place)
		})
	})
}

// misses is Misses, where counts says of which functions, by their place in the
// map after, a test can be a reach miss.
func (r *ReachJudge) misses(changed, dropped []string, counts func(place int) bool) []string {
	asked := map[string]int{}
	for _, key := range changed {
		if place, found := r.afterFuncs[key]; found && counts(place) {
			asked[key] = place
		}
	}
	var misses []string
	for _, id := range dropped {
		at, ok := r.afterTests[id]
		if !ok {
			continue
		}
		for key, place := range asked {
			if !executes(r.after, at, place) {
				continue
			}
			if was, ok := r.beforeTests[id]; ok {
				if old, known := r.beforeFuncs[key]; known && executes(r.before, was, old) {
					continue
				}
			}
			misses = append(misses, id)
			break
		}
	}
	slices.Sort(misses)
	return slices.Compact(misses)
}

// executes reports whether the test at place test of m executed the
// function at place f of m.Funcs.
func executes(m *Map, test, f int) bool {
	return slices.Contains(m.Tests[test].Executed, f)
}

// A pull request's own level. Before the gate plans, testimpact prlevels
// works out the pull request's own level of each rule from that pull
// request's earlier gate runs, and from them alone: its own red widens it,
// its green runs bring it back by policy, and it is never narrower than the
// shared level. A plan then takes the wider of the two (Wider). One pull
// request's runs never move another's level, nor the shared one.

// OwnOutcome is what one gate run of a pull request says of its own level
// of a module.
type OwnOutcome string

// The values of OwnOutcome.
const (
	// OwnNothing moves nothing: a flake, a failure inherited from the
	// trunk, one that names no test, one that is not judged, a cancelled
	// run, a run without a verdict, or one that did not plan the module.
	OwnNothing OwnOutcome = ""
	// OwnRed is a run whose verdict holds the pull request's own red in
	// the module, however many tests failed in it: trust.pr.onRed, from
	// trust.pr.reds of them on.
	OwnRed OwnOutcome = "red"
	// OwnGreen is a run that ended in success and planned the module, and
	// whose verdict leaves no picked test without an answer:
	// trust.pr.onGreen.
	OwnGreen OwnOutcome = "green"
)

// ReplayOwn works out a pull request's own level of a module from its gate
// runs, oldest first: it starts at shared and moves by each run's outcome
// (MoveOwn), but an OwnRed moves nothing while fewer than trust.pr.reds of
// them stand (OwnReds). It returns the own level after the last run, and
// after each.
func (t Trust) ReplayOwn(shared Levels, outcomes []OwnOutcome) (Levels, []Levels) {
	own := shared
	reds := OwnReds(outcomes)
	after := make([]Levels, 0, len(outcomes))
	for i, outcome := range outcomes {
		if outcome == OwnRed && reds[i] < t.PR.Reds {
			outcome = OwnNothing
		}
		own = t.MoveOwn(own, shared, outcome)
		after = append(after, own)
	}
	return own, after
}

// OwnReds returns, after each of a pull request's gate runs of a module,
// oldest first, how many reds of its own stand: one for each OwnRed since
// the last OwnGreen. Any other outcome leaves the count as it was.
func OwnReds(outcomes []OwnOutcome) []int {
	standing := 0
	after := make([]int, 0, len(outcomes))
	for _, outcome := range outcomes {
		switch outcome {
		case OwnRed:
			standing++
		case OwnGreen:
			standing = 0
		}
		after = append(after, standing)
	}
	return after
}

// MoveOwn returns a pull request's own level of a module after one of its
// gate runs, from the own level before and the shared level. Each rule
// moves on its own:
//
//   - OwnRed widens it by trust.pr.onRed: to its widest (MoveReset), or by
//     trust.pr.steps levels toward it (MoveStep). Whether enough reds stand
//     for it (trust.pr.reds) one outcome cannot say: ReplayOwn counts them.
//   - OwnGreen brings it back by trust.pr.onGreen: one level toward the
//     shared level (MoveStep), straight back to it (MoveShared), or not at
//     all (MoveStay).
//   - Any other outcome leaves it.
//
// After the move no rule is narrower than its shared level.
func (t Trust) MoveOwn(own, shared Levels, outcome OwnOutcome) Levels {
	before, at := own.byRule(), shared.byRule()
	moved := t.moveOwn(ladders, before, at, outcome)
	var out Levels
	for rule, level := range moved {
		out = out.With(rule, level)
	}
	return out
}

// moveOwn is MoveOwn on the ladders given, widest level first, with each
// rule's level by name: those of Rules, or, in a test, ladders longer than
// any rule has yet. A level a ladder does not hold is read as its widest.
func (t Trust) moveOwn(ladders []Ladder, own, shared map[RuleID]string, outcome OwnOutcome) map[RuleID]string {
	out := map[RuleID]string{}
	for _, ladder := range ladders {
		rule := ladder.Rule
		floor := max(slices.Index(ladder.Levels, shared[rule]), 0)
		place := max(slices.Index(ladder.Levels, own[rule]), 0)
		switch outcome {
		case OwnRed:
			place = widened(place, t.PR.OnRed, t.PR.Steps)
		case OwnGreen:
			switch t.PR.OnGreen {
			case MoveStep:
				place = min(place+1, floor)
			case MoveShared:
				place = floor
			}
		}
		// Never narrower than the shared level.
		out[rule] = ladder.Levels[min(place, floor)]
	}
	return out
}
