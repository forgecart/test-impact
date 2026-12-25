// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// The shared level. After the recording of every test that follows the
// landings (plan -every, the run after a merge), levels works out a
// module's next shared level file from the one before, what the gate's
// merge-queue plans of the landings since the module's recording of every
// test before said of the levels (selections keeps each plan's levels
// block), the failed tests of the recording, and the maps before and after
// it (testimpact.Trust.MoveShared). The map's workflow publishes the file
// beside the new map, fetch -levels-out hands it to the gate with the map,
// and plan -levels reads it. Only such a recording moves the level: no run
// of a pull request does, and a recording of a part of the tests is no
// evidence, the file before is carried on to the new map's commit.
//
// With -attribution (testimpact attribute's classes of the recording's
// failed tests) only a narrowing miss widens a rule, and only the rules
// that left the test out; a rule gap moves the rules by ruleGap; every
// other class moves nothing; and a landing an unknown failure may be of is
// no exposure. Without it, the interim rule of the first version holds:
// any failed test a landing's levels left out widens the rule.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

func sharedLevels(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact levels", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root: the clone the landings' commits are read from")
	configFile := configFlag(flags)
	module := flags.String("module", "", "the module's directory, relative to the root")
	beforeFile := flags.String("before", "", "the level file published with the map before (fetch -levels-out); where there is none, every rule starts at its widest")
	selectionsFile := flags.String("selections", "", "what the gate's merge-queue runs selected for the landings since the recording before (testimpact selections)")
	planFile := flags.String("plan", "", "the plan the recording was made by (plan -every)")
	recordedFile := flags.String("recorded", "", "what the recording's shards hold (testimpact merge -recorded)")
	mapBeforeFile := flags.String("map-before", "", "the map the recording's plan was made from")
	mapFile := flags.String("map", "", "the map the recording wrote, published with the level file")
	out := flags.String("out", "", "write the next level file to this file as JSON; the map's workflow uploads it beside the map, in the map's artifact, as <module, with - for each />.levels.json, the name fetch -levels-out takes")
	attributionPath := flags.String("attribution", "", "what testimpact attribute said of the recording's failed tests: only a narrowing miss widens its rules, a rule gap moves them by trust.shared.ruleGap, and a landing an unknown failure may be of is no exposure; without it, any failed test a landing's levels left out widens that rule")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	if *module == "" || *beforeFile == "" || *selectionsFile == "" || *planFile == "" || *recordedFile == "" || *mapBeforeFile == "" || *mapFile == "" || *out == "" {
		return fail.New(entry.CodeUsage, "levels takes -module <dir>, -before <level file>, -selections <file>, -plan <recording plan>, -recorded <file>, -map-before <map>, -map <map> and -out <level file>")
	}
	cfg, err := readConfig(*configFile, *root)
	if err != nil {
		return err
	}
	dir := path.Clean(filepath.ToSlash(*module))
	trust := cfg.Trust
	if trust.Mode == "" || trust.Mode == testimpact.TrustOff {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: levels: trust.mode is off: no level file is written\n", dir)
		return nil
	}
	fresh, problem := readMap(*mapFile)
	if fresh == nil {
		return fail.New(codeRead, "levels reads the map the recording wrote: "+problem)
	}
	whole, _, err := readRecordingPlan(*planFile)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(*recordedFile)
	if err != nil {
		return fail.Wrap(err, codeRead, "read the recorded tests "+*recordedFile)
	}
	var done recordedTests
	if err := json.Unmarshal(data, &done); err != nil {
		return fail.Wrap(err, codeRead, "read the recorded tests "+*recordedFile)
	}
	switch {
	case fresh.Module != dir || whole.Module != dir:
		return fail.Newf(entry.CodeUsage, "levels of %s: the map is of %q, the plan of %q", dir, fresh.Module, whole.Module)
	case done.Commit != fresh.Commit:
		return fail.Newf(entry.CodeUsage, "levels of %s: the recorded tests are of %s, the map of %s", dir, short(done.Commit), short(fresh.Commit))
	}
	var attributed *attributionFile
	if *attributionPath != "" {
		if attributed, err = readAttribution(*attributionPath, dir, fresh.Commit); err != nil {
			return err
		}
		if attributed.MapCommit != whole.MapCommit {
			return fail.Newf(entry.CodeUsage, "levels of %s: the attribution was made against the map of %s, and the recording's plan was made from the map of %s", dir, short(attributed.MapCommit), short(whole.MapCommit))
		}
	}
	before, why, err := readLevelsBefore(*beforeFile, dir, whole.MapCommit)
	if err != nil {
		return err
	}
	if why != "" {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: levels: every rule starts at its widest: %s\n", dir, why)
	}
	if noEvidence := partial(whole, &done, fresh); noEvidence != "" {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: levels: %s: no evidence, the levels are carried on to %s\n", dir, noEvidence, short(fresh.Commit))
		return writeLevels(trust.CarryLevels(before, dir, fresh.Commit), *out, stdout)
	}
	ev, noEvidence, notes, err := evidence(ctx, w, *root, cfg, dir, whole, &done, *selectionsFile, *mapBeforeFile, fresh, attributed)
	if err != nil {
		return err
	}
	for _, note := range notes {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: levels: %s\n", dir, note)
	}
	at, timeErr := time.Parse(time.RFC3339, fresh.RecordedAt)
	if noEvidence == "" && timeErr != nil {
		noEvidence = fmt.Sprintf("the map does not say when it was recorded (%q)", fresh.RecordedAt)
	}
	if noEvidence != "" {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: levels: %s: no evidence, the levels are carried on to %s\n", dir, noEvidence, short(fresh.Commit))
		if len(done.Failed) > 0 {
			_, _ = fmt.Fprintf(stdout, "testimpact: %s: levels: %d failed tests of the recording are not held against the levels: %s\n", dir, len(done.Failed), strings.Join(done.Failed, ", "))
		}
		return writeLevels(trust.CarryLevels(before, dir, fresh.Commit), *out, stdout)
	}
	next, moves := trust.NextLevels(before, dir, fresh.Commit, ev, at)
	exposures := 0
	for _, l := range ev.Landings {
		if len(l.Exposed) > 0 {
			exposures++
		}
	}
	_, _ = fmt.Fprintf(stdout, "testimpact: %s: levels (%s): the recording of every test at %s, recorded %s: %d landings whose plans said what the levels would do, %d of them an exposure of some rule, %d failed tests that the levels left out\n",
		dir, trust.Mode, short(fresh.Commit), fresh.RecordedAt, len(ev.Landings), exposures, missedCount(ev))
	for _, m := range moves {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: levels (%s): %s=%s: %s\n", dir, trust.Mode, m.Rule, m.To, m.Why)
	}
	return writeLevels(next, *out, stdout)
}

// readLevelsBefore reads the level file published with the map the
// recording's plan was made from. Where there is no file, one set aside,
// or one of another format, module or map commit, it returns none, and
// why: every rule then starts at its widest. A file that is not JSON, or
// that names a rule or a level this version does not know (a newer
// version's may), is set aside: fetch -levels-out would not have written
// it.
func readLevelsBefore(file, module, mapCommit string) (*testimpact.LevelFile, string, error) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "there is no level file before (" + file + ")", nil
	}
	if err != nil {
		return nil, "", fail.Wrap(err, codeRead, "read the level file "+file)
	}
	f, err := testimpact.ReadLevelFile(data, file)
	if err != nil {
		return nil, "the level file before (" + file + ") is set aside: " + err.Error(), nil
	}
	switch {
	case f.Format != testimpact.LevelFormat:
		return nil, fmt.Sprintf("the level file before is of format %d, and this version reads format %d", f.Format, testimpact.LevelFormat), nil
	case f.Module != module:
		return nil, fmt.Sprintf("the level file before is of the module %q, not %s", f.Module, module), nil
	case f.MapCommit != mapCommit:
		return nil, fmt.Sprintf("the level file before is of the map commit %q, and the recording's plan was made from the map of %q", f.MapCommit, mapCommit), nil
	}
	return f, "", nil
}

// partial says why a recording is not of every test, and so no evidence:
// its plan was not made with -every, or a test of the map it wrote is not
// one the recording's shards hold (a shard was lost, and the map carried
// the test's record from before). A run whose rest ran plainly (plan -rest)
// is one of every test where each was recorded or ran. "" for a recording of
// every test.
func partial(whole *recordingPlan, done *recordedTests, fresh *testimpact.Map) string {
	if whole.Rest != nil && whole.Since != "" {
		// The tests the plan did not record ran plainly beside them.
		switch {
		case done.Rest == nil:
			return "nothing says how the tests ended that ran plainly"
		case !done.Rest.whole():
			return "not every test ran: " + done.Rest.missing()
		}
		return ""
	}
	if whole.Mode != testimpact.ModeFull || whole.Since == "" {
		return "the recording is not of every test (plan -every)"
	}
	recorded := map[string]bool{}
	for _, id := range done.Recorded {
		recorded[id] = true
	}
	lost := 0
	first := ""
	for _, t := range fresh.Tests {
		if !recorded[t.ID()] {
			if lost == 0 {
				first = t.ID()
			}
			lost++
		}
	}
	if lost > 0 {
		return fmt.Sprintf("%d tests of the map were not recorded (%s first): the recording is not of every test", lost, first)
	}
	return ""
}

// evidence reads what the landings since the module's recording of every
// test before say of the levels: for each whose gate plan was read with a
// levels block, the levels it was judged at and, for each rule whose next
// level left out a test, the reach misses among those tests; and, by rule,
// the failed tests of the recording that a landing's levels left out (until
// each failure is classified, any such test widens the rule; with the
// classes attribute gave, attributedEvidence). noEvidence
// says why there is none to be had: no map before, no selections of this
// recording, no landing known since the recording before. notes say which
// landings are no exposure, and why.
//
// A landing is an exposure only by a plan made from the map before the
// recording: a test's record before is its record in the map its plan was
// judged by. Where the gate's plan was made from another map, and the
// landing came after the map before (its first parent descends from the
// map's commit: the gate's merge-queue run started before that map was
// published), the landing is planned again from the map before (replan),
// as a gate with that map would have planned it, and that plan is the
// exposure: its next levels, the reach misses among what they leave out,
// and what its levels leave out of the recording's failed tests. A failed
// test that a rule's next level of the plan made again leaves out is a
// reach miss of the exposure (a failed test can be no clean exposure), and
// a landing whose plan made again leaves a failed test out at its own
// levels is no exposure at all; without -attribution the test widens the
// rule, as one the gate's plan left out does. A landing is one landing
// whichever plan judged it: MoveShared counts an exposure once by its
// commit. Where the landing cannot be planned again (the map before is of
// a commit after it, or the clone cannot answer for its trees), it is no
// exposure, as before: a plan of an older map was then followed by a
// recording of a part (the map before carried on from it), which recorded
// again every test the plan's widest levels picked, each next level's
// left-out tests among them, so that their records before already hold what
// the landing changed and no reach miss could be seen. Such a landing still
// widens a rule by a failed test its levels left out.
func evidence(ctx context.Context, w world, root string, cfg *testimpact.Config, module string, whole *recordingPlan, done *recordedTests, selectionsFile, mapBeforeFile string, fresh *testimpact.Map, attributed *attributionFile) (ev testimpact.LevelEvidence, noEvidence string, notes []string, err error) {
	fewRunners := cfg.Trust.Shared.Narrow.FewRunners
	before, problem := readMap(mapBeforeFile)
	if before == nil {
		return ev, "no map before: " + problem, nil, nil
	}
	if before.Commit != whole.MapCommit || before.Module != module {
		return ev, "", nil, fail.Newf(entry.CodeUsage, "levels of %s: the map before is of %s at %s, and the recording's plan was made from the map of %s", module, before.Module, short(before.Commit), short(whole.MapCommit))
	}
	data, err := os.ReadFile(selectionsFile)
	if err != nil {
		return ev, "no file " + filepath.Base(selectionsFile), nil, nil
	}
	var read selectionsRead
	if err := json.Unmarshal(data, &read); err != nil {
		return ev, filepath.Base(selectionsFile) + " is no list of selections", nil, nil
	}
	if read.Head != done.Commit {
		return ev, "the selections are of " + short(read.Head) + ", the recording of " + short(done.Commit), nil, nil
	}
	after, known := read.After[module]
	if !known || after > len(read.Landings) {
		return ev, "the selections know no landing since the module's recording of every test before", nil, nil
	}
	if contains(read.Cut, module) {
		notes = append(notes, "more landings since the recording of every test before than the selections read: those not read are no exposure")
	}
	judge := testimpact.NewReachJudge(before, fresh)
	// A reach miss is read off a test's new record, and a test that ran
	// plainly has none: its record is the one of before.
	plainly := map[string]bool{}
	if done.Rest != nil {
		for _, id := range done.Rest.Ran {
			plainly[id] = true
		}
	}
	failed := map[string]bool{}
	for _, id := range done.Failed {
		failed[id] = true
	}
	var unknown map[string]string
	if attributed != nil {
		unknown = attributed.unknownLandings()
	}
	for _, l := range read.Landings[len(read.Landings)-after:] {
		selection, planned := l.Selections[module]
		// A test that metBy left out of the pass it failed in tells nothing of a level.
		failed := maps.Clone(failed)
		maps.DeleteFunc(failed, func(id string, _ bool) bool { return l.leftByMetBy(module, id, done.passesOf(id)) != "" })
		test, isUnknown := unknown[l.Commit]
		switch {
		case isUnknown:
			notes = append(notes, fmt.Sprintf("%s (%s) is no exposure: attribute could not tell whether it broke %s", l.name(), short(l.Commit), test))
			continue
		case l.Problem != "":
			notes = append(notes, fmt.Sprintf("%s (%s) is no exposure: its selections were not read: %s", l.name(), short(l.Commit), l.Problem))
			continue
		case !planned || selection.Levels == nil:
			notes = append(notes, fmt.Sprintf("%s (%s) is no exposure: no plan of its gate run said what the levels would do", l.name(), short(l.Commit)))
			continue
		}
		levels := selection.Levels
		// judged are the levels the landing is judged by: its gate plan's,
		// or those of its plan made again from the map before.
		// picks are what the plan of them picks: in shadow the widest levels'
		// picks, in on those of the levels it was judged at.
		judged, again, picks := levels, false, selection.Picks
		landing := testimpact.LevelLanding{Commit: l.Commit, Effective: levels.Effective, Exposed: map[testimpact.RuleID][]string{}}
		exposed := leavesOut(levels)
		if exposed && selection.MapCommit != before.Commit {
			replanned, replannedPicks, why := replan(ctx, w, root, *cfg, module, before, l.Commit, levels.Effective)
			if why != "" {
				exposed = false
				notes = append(notes, fmt.Sprintf("%s (%s) is no exposure: its plan was made from the map of %s, not from the map before the recording, %s, and it cannot be planned again from that map: %s", l.name(), short(l.Commit), short(selection.MapCommit), short(before.Commit), why))
			} else {
				judged, again, picks = replanned, true, replannedPicks
				landing.Effective = replanned.Effective
				exposed = leavesOut(replanned)
				notes = append(notes, fmt.Sprintf("%s (%s) is judged by its plan made again from the map before the recording, %s: its gate's plan was made from the map of %s", l.name(), short(l.Commit), short(before.Commit), short(selection.MapCommit)))
				if lost := failedOf(replanned.Dropped, failed); exposed && len(lost) > 0 {
					exposed = false
					notes = append(notes, fmt.Sprintf("%s (%s) is no exposure: its plan made again from the map before the recording leaves out %d failed tests of the recording at its own levels (%s)", l.name(), short(l.Commit), len(lost), lost[0]))
				}
			}
		}
		var changed []string
		var unread error
		switch {
		case !exposed:
		default:
			// git's own failure for one commit (a clone without its
			// parent) makes that landing no exposure, not the run.
			if changed, unread = changedFuncs(&git{ctx: ctx, root: root, programs: w.programs}, l.Commit); unread != nil {
				exposed = false
				notes = append(notes, fmt.Sprintf("%s (%s) is no exposure: what it changed was not read: %v", l.name(), short(l.Commit), unread))
			}
		}
		for _, rule := range slices.Sorted(maps.Keys(judged.Next)) {
			next := judged.Next[rule]
			if !exposed || len(next.Dropped) == 0 {
				continue
			}
			if unseen := failedOf(map[string][]string{"": next.Dropped}, plainly); len(unseen) > 0 {
				notes = append(notes, fmt.Sprintf("%s (%s) is no exposure of %s: %d tests its next level leaves out ran plainly (%s first), and only a recording shows whether the landing reaches them", l.name(), short(l.Commit), rule, len(unseen), unseen[0]))
				continue
			}
			var misses []string
			if rule == testimpact.RuleCommon {
				misses = judge.CommonMisses(changed, next.Dropped, picksAtNext(picks, judged, next), fewRunners)
			} else {
				misses = judge.Misses(changed, next.Dropped, fewRunners)
			}
			if again {
				// The gate never ran the plan made again: a failed test
				// its next level leaves out is a miss of that level.
				misses = append(misses, failedOf(map[string][]string{"": next.Dropped}, failed)...)
				slices.Sort(misses)
				misses = slices.Compact(misses)
			}
			landing.Exposed[rule] = misses
		}
		ev.Landings = append(ev.Landings, landing)
		if attributed != nil {
			// The attribution's narrowing misses take the place of the
			// interim rule below (attributedEvidence).
			continue
		}
		// What the gate's plan left out widens, and so does what the plan
		// made again leaves out.
		for _, block := range slices.Compact([]*gateLevels{levels, judged}) {
			for _, by := range slices.Sorted(maps.Keys(block.Dropped)) {
				for _, id := range block.Dropped[by] {
					if !failed[id] {
						continue
					}
					for _, rule := range droppedBy(block, by, id) {
						if ev.Missed == nil {
							ev.Missed = map[testimpact.RuleID][]string{}
						}
						if !slices.Contains(ev.Missed[rule], id) {
							ev.Missed[rule] = append(ev.Missed[rule], id)
						}
					}
				}
			}
		}
	}
	if attributed != nil {
		ev.Missed, ev.Gaps, notes = attributedEvidence(attributed, done, notes)
	}
	for rule := range ev.Missed {
		slices.Sort(ev.Missed[rule])
	}
	return ev, "", notes, nil
}

// leavesOut reports whether a rule's next level of a plan's levels leaves
// out a test the plan picks.
func leavesOut(levels *gateLevels) bool {
	for _, next := range levels.Next {
		if len(next.Dropped) > 0 {
			return true
		}
	}
	return false
}

// picksAtNext returns the tests that a plan with the levels given picks at a
// rule's next level: its picks without those that the levels it was judged at
// leave out, which the picks of a plan in shadow still hold, and without those
// that the next level leaves out.
func picksAtNext(picks []string, judged *gateLevels, next testimpact.NextLevel) []string {
	out := map[string]bool{}
	for _, ids := range judged.Dropped {
		for _, id := range ids {
			out[id] = true
		}
	}
	for _, id := range next.Dropped {
		out[id] = true
	}
	return slices.DeleteFunc(slices.Clone(picks), func(id string) bool { return out[id] })
}

// failedOf returns the failed tests among the tests of dropped, under any
// key. Sorted.
func failedOf(dropped map[string][]string, failed map[string]bool) []string {
	var out []string
	for _, ids := range dropped {
		for _, id := range ids {
			if failed[id] {
				out = append(out, id)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// replan plans a landing again from the map before the recording, as the
// gate's merge-queue run would have planned it had that map been the
// newest: the change from the landing's first parent to the landing, which
// is what the queue judged it from, every file compared from the map's
// commit, at the levels the gate's plan was judged at (the config's floors
// clamp them, as they clamped the gate's), and in shadow, so that each
// rule's next level says what it would leave out. It returns the plan's
// levels block and what the plan picks, or why it cannot be made: the map before is not of a
// commit the landing's first parent descends from (it came after the
// landing, whose change its records may hold already), or the clone cannot
// answer for the landing's trees. The config is the recording's: a config
// changed by the landing runs every test, and leaves no next level to judge.
func replan(ctx context.Context, w world, root string, cfg testimpact.Config, module string, before *testimpact.Map, commit string, effective map[testimpact.RuleID]string) (*gateLevels, []string, string) {
	g := &git{ctx: ctx, root: root, programs: w.programs}
	base := commit + "^"
	if !g.isAncestor(before.Commit, base) {
		return nil, nil, "the landing's first parent does not descend from the map's commit in this clone"
	}
	src := &trees{git: g, root: root, base: before.Commit, head: commit, changeBase: base, cfg: &cfg}
	if err := config.Resolve(&cfg, src.New); err != nil {
		return nil, nil, "the landing's workspace cannot be read: " + err.Error()
	}
	in := testimpact.Input{Module: module, Config: &cfg, Map: before, Source: src, Blocks: true}
	var err error
	if in.Tests, err = src.tests(module); err != nil {
		return nil, nil, "the landing's tests cannot be listed: " + err.Error()
	}
	if in.Changes, in.Since, err = g.judged(before.Commit, base, commit); err != nil {
		return nil, nil, "the landing's change cannot be read: " + err.Error()
	}
	src.since = in.Since
	in.BuildList = selectorBuildList(g, src, w, in.Changes)
	var shared testimpact.Levels
	for rule, level := range effective {
		shared = shared.With(rule, level)
	}
	widest := testimpact.Select(in)
	levels, _ := testimpact.ShadowLevels(in, widest, shared, "", nil)
	if g.failed != nil {
		return nil, nil, "git gave no answer about a file of the landing: " + g.failed.Error()
	}
	return &gateLevels{Effective: levels.Effective, Dropped: levels.Dropped, CombinedBy: levels.CombinedBy, Next: levels.Next}, selectionOf(0, widest).Picks, ""
}

// attributedEvidence returns, by rule, the failed tests attribute found to
// be narrowing misses of it, which widen it by onMiss, and the rule gaps
// of the rules a plan was judged narrower at, which move them by ruleGap:
// every other class moves nothing. A note counts the classes, and names
// the failed tests of the recording the attribution does not hold.
func attributedEvidence(a *attributionFile, done *recordedTests, notes []string) (missed, gaps map[testimpact.RuleID][]string, _ []string) {
	add := func(to *map[testimpact.RuleID][]string, rules []testimpact.RuleID, id string) {
		for _, rule := range rules {
			if *to == nil {
				*to = map[testimpact.RuleID][]string{}
			}
			if !slices.Contains((*to)[rule], id) {
				(*to)[rule] = append((*to)[rule], id)
			}
		}
	}
	count := map[testimpact.FailureClass]int{}
	held := map[string]bool{}
	for _, t := range a.Tests {
		count[t.Class]++
		held[t.ID] = true
		switch t.Class {
		case testimpact.ClassNarrowingMiss:
			add(&missed, t.Rules, t.ID)
		case testimpact.ClassRuleGap:
			add(&gaps, t.Rules, t.ID)
		}
	}
	var counts []string
	for _, class := range testimpact.FailureClasses() {
		counts = append(counts, fmt.Sprintf("%d %s", count[class], class))
	}
	notes = append(notes, fmt.Sprintf("the attribution of %d failed tests: %s; only a narrowing miss widens its rules", len(a.Tests), strings.Join(counts, ", ")))
	var unheld []string
	for _, id := range done.Failed {
		if !held[id] {
			unheld = append(unheld, id)
		}
	}
	if len(unheld) > 0 {
		slices.Sort(unheld)
		notes = append(notes, fmt.Sprintf("%d failed tests of the recording are not in the attribution, and move nothing: %s", len(unheld), strings.Join(slices.Compact(unheld), ", ")))
	}
	for rule := range gaps {
		slices.Sort(gaps[rule])
	}
	return missed, gaps, notes
}

// droppedBy are the rules that left a test out under a key of a plan's
// levels.dropped: the rule the key names, or, under combined, the rules
// that left it out together (combinedBy), and where the plan names none,
// every rule it was judged narrower than its widest at.
func droppedBy(levels *gateLevels, by, id string) []testimpact.RuleID {
	if by != testimpact.Combined {
		return []testimpact.RuleID{testimpact.RuleID(by)}
	}
	if rules := levels.CombinedBy[id]; len(rules) > 0 {
		return rules
	}
	var rules []testimpact.RuleID
	for _, ladder := range testimpact.Rules() {
		if level, ok := levels.Effective[ladder.Rule]; ok && level != ladder.Levels[0] {
			rules = append(rules, ladder.Rule)
		}
	}
	return rules
}

// changedFuncs returns the functions a landing changed or added, each
// "<file>#<function>" (testimpact.FuncKey): of each Go file that differs
// between the commit's first parent and the commit, those whose text
// changed or that came (testimpact.DiffGo). Sorted.
func changedFuncs(g *git, commit string) ([]string, error) {
	changes, err := g.changes(commit+"^", commit)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, c := range changes {
		if !strings.HasSuffix(c.Path, ".go") {
			continue
		}
		change := testimpact.DiffGo(g.show(commit+"^", c.Path), g.show(commit, c.Path))
		for _, fn := range slices.Concat(change.Funcs, change.Added) {
			keys = append(keys, testimpact.FuncKey(c.Path, fn))
		}
	}
	if g.failed != nil {
		return nil, g.failed
	}
	slices.Sort(keys)
	return slices.Compact(keys), nil
}

// missedCount is how many failed tests of the recording widen a rule: those
// a landing's levels left out by a rule this version knows.
func missedCount(ev testimpact.LevelEvidence) int {
	tests := map[string]bool{}
	for _, ladder := range testimpact.Rules() {
		for _, id := range ev.Missed[ladder.Rule] {
			tests[id] = true
		}
	}
	return len(tests)
}

// writeLevels writes a level file as levels writes every one, so that the
// same inputs give the same bytes.
func writeLevels(f *testimpact.LevelFile, out string, stdout io.Writer) error {
	data, err := json.MarshalIndent(f, "", " ")
	if err != nil {
		return fail.Wrap(err, codeRead, "write the level file")
	}
	if err := writeFile(out, append(data, '\n')); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "testimpact: %s: levels: wrote the level file of the map commit %s into %s\n", f.Module, short(f.MapCommit), out)
	return nil
}
