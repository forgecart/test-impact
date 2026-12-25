// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// The rest. After a merge every test may have to run, but not every test
// has to be recorded: a recording takes several times what go test takes,
// and the records of the tests a landing does not reach still hold. plan
// -rest is the plan of a run after a merge that records what the landing
// reaches (the picks) and runs every other test plainly (the rest):
//
//   - plan -rest deals both over the same shards, balanced by time. The
//     shards that record come first (restPlan).
//   - record -shard k/n records the shard's part of the picks, and run
//     -rest -shard k/n runs its part of the rest with go test (runrest.go).
//   - merge folds the plain results in with the shards' maps (foldRest): a
//     test that failed plainly is held as failed, and the map says which
//     commit every test last ran on.
//   - backstop, attribute and levels hold a test that failed plainly
//     against the gate as they hold one that failed when recorded.
//
// A record that is only carried is not refreshed, so plan -rest asks for a
// recording of every test now and then: by the time and the landings since
// the last one (-full-after, -full-landings), where the recorder records
// otherwise than it did, and wherever a plan is of every test anyway.
//
// A test of the rest without a result has not run: its job died, or never
// started. It is named as not judged, never as passed, and until every test
// has run the landings since count for the next run too.

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// restPlan is what plan -rest adds to a plan: the rest, the tests of the
// tree the plan does not record, and where each of them runs plainly. In a
// plan of every test it is there and empty.
type restPlan struct {
	// Recorded is how many of the shards record: the first ones. The picks
	// are dealt over them alone, so that no shard lists the module's
	// packages and writes a map for no test.
	Recorded int `json:"recorded"`
	// Tests is the number of the rest's tests, and Millis what their plain
	// runs are taken to cost (testimpact.Cost.Plain).
	Tests  int   `json:"tests"`
	Millis int64 `json:"millis"`
	// Shards say what each shard runs plainly, at the shard's place in
	// Plan.Shards; one shard for a plan made without -shards.
	Shards []restShard `json:"shards"`
}

// restShard is one shard's part of the rest.
type restShard struct {
	Millis int64 `json:"millis,omitempty"`
	// Tests are the tests' names by package directory, sorted.
	Tests map[string][]string `json:"tests,omitempty"`
}

// count is the number of the shard's tests.
func (s restShard) count() int {
	n := 0
	for _, names := range s.Tests {
		n += len(names)
	}
	return n
}

// holds reports whether a test of the package is in the rest.
func (r *restPlan) holds(dir string) bool {
	return slices.ContainsFunc(r.Shards, func(s restShard) bool { return len(s.Tests[dir]) > 0 })
}

// checkRestFlags says what is wrong with the flags of plan -rest, empty for
// nothing. A rest without a bound would leave a hole in the map for ever.
func checkRestFlags(every bool, base, variant, tests string, bounded bool) string {
	switch {
	case every:
		return "-rest and -every: -every records every test and leaves none to run plainly"
	case base != "":
		return "-rest and -base: -rest plans the run after a merge, which is of every file since the map's commit"
	case variant != "":
		return "-rest and -variant: the plan of a run after a merge is of the plain pass, and record and run -rest run its tests in a variant's pass too (-variant)"
	case tests != "":
		return "-rest and -tests: what a plan leaves out runs with go test, and -tests names tests that are no Go tests"
	case !bounded:
		return "-rest takes -full-after and -full-landings: how long, and after how many landings, a test may go unrecorded that no landing reaches"
	}
	return ""
}

// landedSince says why a recording after this map records every test by the
// landings since the last recording of every test, empty when it need not:
// more than most of them came, or how many is not known.
func landedSince(g *git, m *testimpact.Map, head string, most int) string {
	if !isCommitID(m.FullCommit) {
		return "the map does not say when every test was last recorded together"
	}
	behind := commitsBehind(g, m.FullCommit, "", head)
	if behind == nil {
		return "every test was last recorded together at " + m.FullCommit + ", and the landings since cannot be counted"
	}
	if *behind > most {
		return fmt.Sprintf("every test was last recorded together %d landings ago (at %s): more than %d", *behind, m.FullCommit, most)
	}
	return ""
}

// recordedOtherwise says why the records of the map are not carried any
// further, empty where they are: the recorder that made them records less
// than this one does, or keeps it in another form.
func recordedOtherwise(m *testimpact.Map) string {
	switch {
	case m.CoverVersion != testimpact.CoverVersion:
		return fmt.Sprintf("the map holds tests recorded at coverage version %d, and this version records at %d: a test that is not recorded again would keep the older record", m.CoverVersion, testimpact.CoverVersion)
	case m.Format != testimpact.Format:
		return fmt.Sprintf("the map is of format %d, and this version writes format %d: a test that is not recorded again would keep the older record", m.Format, testimpact.Format)
	}
	return ""
}

// allRanAt is the commit every test of the module last ran together on: the
// next run after a merge is the first whole one after the landings since it.
// Where tests ran plainly the map says it (Map.RanCommit). Else it is the
// map's commit, or, where that map was carried on from a recording of a
// part, the commit of the whole one before it: the tests the part did not
// reach have not run since.
func allRanAt(g *git, m *testimpact.Map) string {
	if isCommitID(m.RanCommit) && (m.RanCommit == m.Commit || g.isAncestor(m.RanCommit, m.Commit)) {
		return m.RanCommit
	}
	if isCommitID(m.FullCommit) && m.FullCommit != m.Commit && g.isAncestor(m.FullCommit, m.Commit) {
		return m.FullCommit
	}
	return m.Commit
}

// dealRest deals the tests of the tree over the shards of a run after a
// merge, at most most of them: what the plan records over as many as it
// fills (recordingShards), and the rest over those and as many more as both
// fill at shardSeconds each. A package goes whole to one shard where it
// fits, since each part of it is built and started anew. Where that leaves a
// shard with more than it is given, there is one shard more.
func dealRest(p testimpact.Plan, m *testimpact.Map, tests map[string][]string, most int) ([]int, []testimpact.ShardLoad, *restPlan) {
	recorded := toRecord(p, tests)
	_, loads := recordingShards(p, m, recorded, most)
	rest := &restPlan{Recorded: len(loads)}
	var costs map[string]testimpact.Cost
	if m != nil {
		costs = m.Costs(tests)
	}
	left, weights := map[string][]string{}, map[string]int64{}
	for dir, names := range tests {
		for _, name := range slices.Compact(slices.Sorted(slices.Values(names))) {
			if slices.Contains(recorded[dir], name) {
				continue
			}
			id := dir + " " + name
			left[dir] = append(left[dir], name)
			weights[id] = max(costs[id].Plain(), 1)
			rest.Tests++
			rest.Millis += weights[id]
		}
	}
	const given = shardSeconds * 1000
	// What the shards that record hold: each test's process with it, and
	// for tests no recording has a time of what they are counted for.
	held := make([]int64, len(loads))
	filled := rest.Millis
	for i, load := range loads {
		held[i] = load.Millis + int64(load.Tests)*processMillis
		if load.Millis == 0 {
			held[i] = int64(load.Tests) * unrecordedSeconds * 1000
		}
		filled += held[i]
	}
	count := max(len(loads), int(min((filled+given-1)/given, int64(most))), 1)
	for ; ; count++ {
		all := append(slices.Clone(held), make([]int64, count-len(held))...)
		rest.Shards = make([]restShard, count)
		over := false
		for i, parts := range testimpact.DealBeside(left, weights, all) {
			shard := &rest.Shards[i]
			for _, part := range parts {
				for _, name := range left[part.Package] {
					if !part.Holds(name) {
						continue
					}
					if shard.Tests == nil {
						shard.Tests = map[string][]string{}
					}
					shard.Tests[part.Package] = append(shard.Tests[part.Package], name)
					shard.Millis += weights[part.Package+" "+name]
				}
			}
			// A test alone in its shard is as short as it can be.
			many := shard.count() > 1 || shard.count() == 1 && all[i] > 0
			over = over || many && all[i]+shard.Millis > given
		}
		if !over || count >= most {
			break
		}
	}
	// Whole packages may leave a shard without a test: nothing is started
	// for it.
	last := rest.Shards[len(loads):]
	last = slices.DeleteFunc(last, func(s restShard) bool { return len(s.Tests) == 0 })
	rest.Shards = append(rest.Shards[:len(loads)], last...)
	numbers := make([]int, len(rest.Shards))
	for i := range numbers {
		numbers[i] = i
	}
	loads = append(loads, make([]testimpact.ShardLoad, len(rest.Shards)-len(loads))...)
	if len(rest.Shards) == 0 {
		// A module without a test: one shard that runs nothing, for a caller
		// that deals none.
		rest.Shards = []restShard{{}}
	}
	return numbers, loads, rest
}

// recordNothing writes the map of a shard that records no test: the plan's
// picks are in the shards before it, and it only runs its part of the rest.
// Nothing is listed or built for it.
func recordNothing(commit, module, variant, shard, out string, stdout io.Writer) error {
	_, _ = fmt.Fprintf(stdout, "testimpact: %s: shard %s records no test: it only runs its part of the rest (testimpact run -rest)\n", module, shard)
	m := testimpact.Build(commit, module, nil, nil, nil)
	m.Variant, m.CoverVersion = variant, testimpact.CoverVersion
	return writeMap(m, out, stdout)
}

// print says of a plan what runs beside its recording.
func (r *restPlan) print(module string, tests int, stdout io.Writer) {
	if r.Tests == 0 {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: every test is recorded: no test is left to run plainly\n", module)
		return
	}
	_, _ = fmt.Fprintf(stdout, "testimpact: %s: the rest, %d of %d tests, run plainly beside the recording (testimpact run -rest), taken for %d s; %d of the %d shards record\n",
		module, r.Tests, tests, r.Millis/1000, r.Recorded, len(r.Shards))
}

// ---- the results

// ranFormat is the version of the layout of what run -rest writes.
const ranFormat = 1

// ranFile is what run -rest writes of one shard, or of the packages it was
// given, in one pass.
type ranFile struct {
	// Ran is the layout's version, and by its place at the start of the file
	// what tells it from a shard's map.
	Ran    int    `json:"ran"`
	Commit string `json:"commit"`
	Module string `json:"module"`
	// Variant is the variant's pass the tests ran in; "" for the plain pass.
	Variant string `json:"variant,omitempty"`
	// Shard is the shard whose part of the rest ran, "k/n"; "" where the
	// packages were named (-packages).
	Shard string    `json:"shard,omitempty"`
	Tests []ranTest `json:"tests"`
}

// ranStart is how the text of a ranFile starts, and that of no map.
const ranStart = `{"ran":`

func (f *ranFile) write(file string) error {
	var buf bytes.Buffer
	zipped := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zipped).Encode(f); err != nil {
		return fail.Wrap(err, codeRead, "write the plain runs' results")
	}
	if err := zipped.Close(); err != nil {
		return fail.Wrap(err, codeRead, "write the plain runs' results")
	}
	return writeFile(file, buf.Bytes())
}

// readRan reads what run -rest wrote; false for a file that is none, such
// as a shard's map.
func readRan(data []byte, file string) (*ranFile, bool, error) {
	unzipped, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, false, nil
	}
	start := make([]byte, len(ranStart))
	if n, _ := io.ReadFull(unzipped, start); string(start[:n]) != ranStart {
		return nil, false, nil
	}
	var f ranFile
	if err := json.NewDecoder(io.MultiReader(bytes.NewReader(start), io.LimitReader(unzipped, testimpact.MaxBytes))).Decode(&f); err != nil {
		return nil, true, fail.Wrap(err, codeRead, "read the plain runs' results "+file)
	}
	if f.Ran != ranFormat {
		return nil, true, fail.Newf(codeRead, "the plain runs' results %s are of format %d, and this version reads format %d", file, f.Ran, ranFormat)
	}
	return &f, true, nil
}

// ---- folding the results into the map

// restDone is what a run's plain results came to: merge writes it beside
// the recorded tests, for backstop, attribute and levels.
type restDone struct {
	// Ran are the tests of the rest that have a result, Skipped those of
	// them that skipped themselves: none of these passed.
	Ran     []string `json:"ran"`
	Skipped []string `json:"skipped,omitempty"`
	// Failed says how each test that failed plainly did, by its ID. They
	// are among the recording's failed tests too (recordedTests.Failed).
	Failed map[string]plainFailure `json:"failed,omitempty"`
	// Unjudged are the tests of the rest without a result, by the reason.
	Unjudged map[string][]string `json:"unjudged,omitempty"`
	// Lost are the tests that were to be recorded, that the map before holds
	// and that no shard does: a shard was lost.
	Lost []string `json:"lost,omitempty"`
	// LostPasses are the variants of whose pass, of its plain runs or of a
	// shard of them, nothing is there (lostOfPass).
	LostPasses []string `json:"lostPasses,omitempty"`
}

// plainFailure is how a test failed in a plain run.
type plainFailure struct {
	// Variant is the pass it failed in; "" for the plain pass.
	Variant string `json:"variant,omitempty"`
	// Run and Skip are the names its package ran with (ranTest).
	Run  []string `json:"run,omitempty"`
	Skip []string `json:"skip,omitempty"`
	Why  string   `json:"why,omitempty"`
	// Package is set where its whole package failed (ranTest.Package).
	Package bool `json:"package,omitempty"`
	// Seed is how it failed in Seed, and Output what is kept of what it
	// printed (ranTest).
	Seed   string `json:"seed,omitempty"`
	Output string `json:"output,omitempty"`
}

// whole reports whether every test ran, recorded or plainly.
func (d *restDone) whole() bool {
	return len(d.Unjudged) == 0 && len(d.Lost) == 0 && len(d.LostPasses) == 0
}

// unjudged is the number of the tests without a result.
func (d *restDone) unjudged() int {
	n := 0
	for _, ids := range d.Unjudged {
		n += len(ids)
	}
	return n
}

// missing says in words why not every test ran; "" where each did.
func (d *restDone) missing() string {
	var parts []string
	if n := d.unjudged(); n > 0 {
		parts = append(parts, fmt.Sprintf("%d tests of the rest have no result", n))
	}
	if n := len(d.Lost); n > 0 {
		parts = append(parts, fmt.Sprintf("%d tests that were to be recorded were not (%s first)", n, d.Lost[0]))
	}
	if len(d.LostPasses) > 0 {
		parts = append(parts, "nothing is there of the pass of "+strings.Join(d.LostPasses, ", "))
	}
	return strings.Join(parts, ", ")
}

// print says in one line what the plain runs came to; tests is the number of
// the rest's tests.
func (d *restDone) print(module string, tests int, stdout io.Writer) {
	_, _ = fmt.Fprintf(stdout, "testimpact: %s: %d of %d tests of the rest ran plainly: %d failed, %d skipped themselves; %d have no result\n", module, len(d.Ran), tests, len(d.Failed), len(d.Skipped), d.unjudged())
	if why := d.missing(); why != "" {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: not every test ran: %s; the next run counts the landings from the one before this\n", module, why)
	}
}

// ranText says for a verdict's line how the tests of the run ran, of which
// recorded were recorded.
func (d *restDone) ranText(recorded int) string {
	text := fmt.Sprintf("after the merge %d tests were recorded and %d ran plainly", recorded, len(d.Ran))
	if why := d.missing(); why != "" {
		text += ", and not every test ran (" + why + ")"
	}
	return text
}

// reasonOf returns the reason the plan picks the test for, of a recording
// of every test the one it would have been picked for (afterMerge.Reasons).
func (p *recordingPlan) reasonOf(id string) (string, bool) {
	if reason, ok := p.Reasons[id]; ok {
		return reason, true
	}
	if p.Rest != nil {
		for _, pick := range p.Picks {
			if pick.Package+" "+pick.Name == id {
				return pick.Reason, true
			}
		}
	}
	return "", false
}

// restOf is foldRest with what it needs read from the clone, whose working
// tree is at the run's commit: m is the map the run makes, before the map
// before (nil without one), fresh what its shards recorded.
func restOf(cfg *testimpact.Config, g *git, root string, m, before, fresh *testimpact.Map, whole *recordingPlan, shards []*testimpact.Map, ran []*ranFile) (*restDone, error) {
	src := &trees{git: g, root: root, cfg: cfg}
	tree, err := src.tests(m.Module)
	if err != nil {
		return nil, err
	}
	recorded := map[string]bool{}
	for _, t := range fresh.Tests {
		recorded[t.ID()] = true
	}
	plain := 0
	for _, shard := range shards {
		if shard.Variant == "" {
			plain++
		}
	}
	var lostPasses []string
	for _, v := range cfg.Variants {
		lostPasses = append(lostPasses, lostOfPass(v.Name, before, whole.Rest.Tests, len(whole.Rest.Shards), shards, ran)...)
	}
	return foldRest(m, before, whole, recorded, plain < len(whole.Rest.Shards), lostPasses, tree, ran), nil
}

// lostOfPass names what is not there of a variant's pass, for a verdict's
// line: the whole pass, where the map before holds the variant and neither a
// shard nor a result of it is there; its plain runs, where a shard is there
// and no result, though the plan leaves tests to run plainly (left); and,
// where its results are by shard, each of the plan's shards (of) without one.
// Of a pass whose packages were named (-packages) nothing says which others it
// was to run.
func lostOfPass(variant string, before *testimpact.Map, left, of int, shards []*testimpact.Map, ran []*ranFile) []string {
	recorded := slices.ContainsFunc(shards, func(shard *testimpact.Map) bool { return shard.Variant == variant })
	there, byShard := false, map[string]bool{}
	for _, file := range ran {
		if file.Variant != variant {
			continue
		}
		there = true
		if file.Shard != "" {
			byShard[file.Shard] = true
		}
	}
	switch {
	case there:
	case recorded && left > 0:
		return []string{variant + " (its plain runs)"}
	case !recorded && before != nil && slices.Contains(before.Variants, variant):
		return []string{variant}
	}
	var lost []string
	for shard := range of {
		if len(byShard) > 0 && !byShard[fmt.Sprintf("%d/%d", shard, of)] {
			lost = append(lost, fmt.Sprintf("%s (shard %d of %d)", variant, shard, of))
		}
	}
	return lost
}

// foldRest holds the results of a run's plain runs (ran) against its plan
// and writes what they say into the map m that the run makes, which carries
// the records of the rest from the map before:
//
//   - A test fails where it failed in one pass, and passed where one pass
//     says so and each it was to run in has a result: one that go test ran
//     its package well without (ranAbsent) may be in a variant's build
//     alone.
//   - One that failed is held as failed, and one that skipped itself as
//     skipped, though its record says that it ran: every plan picks it from
//     then on, and the next run records it.
//   - One that go test ran nothing of has no result, but in a package of
//     which every test's record says the same: none executed anything when
//     it was recorded either, for the package's TestMain runs no test.
//   - The map says that every test ran at its commit where each has a
//     result and none that was to be recorded is lost. Else it says what
//     the map before said, whole.Since: the next run counts the landings
//     from there.
//
// recorded are the tests the shards' maps hold, and lostMap says that fewer
// maps are there than the plan has shards; lostPasses is what is not there
// of the variants' passes (lostOfPass). tree are the tests of the tree by
// package. before is nil without a map before.
func foldRest(m, before *testimpact.Map, whole *recordingPlan, recorded map[string]bool, lostMap bool, lostPasses []string, tree map[string][]string, ran []*ranFile) *restDone {
	done := &restDone{Failed: map[string]plainFailure{}, Unjudged: map[string][]string{}, LostPasses: lostPasses}
	// What each pass says of a test: the worst of what its files say.
	said := map[string]map[string]ranTest{}
	for _, file := range ran {
		for _, t := range file.Tests {
			if said[t.ID] == nil {
				said[t.ID] = map[string]ranTest{}
			}
			if had, ok := said[t.ID][file.Variant]; !ok || worse(t.Ended, had.Ended) {
				said[t.ID][file.Variant] = t
			}
		}
	}
	// was are the tests the map before holds, and idle says of each package
	// it holds one of whether no record of its tests names a function.
	was, idle := map[string]bool{}, map[string]bool{}
	if before != nil {
		for _, t := range before.Tests {
			was[t.ID()] = true
			none, known := idle[t.Package]
			idle[t.Package] = (none || !known) && len(t.Executed) == 0
		}
	}
	at := map[string]int{}
	for i, t := range m.Tests {
		at[t.ID()] = i
	}
	failedIn := func(id string) (string, bool) {
		for _, variant := range slices.Sorted(maps.Keys(said[id])) {
			if said[id][variant].Ended == ranFailed {
				return variant, true
			}
		}
		return "", false
	}
	failed := func(id, variant string) {
		t := said[id][variant]
		done.Failed[id] = plainFailure{Variant: variant, Run: t.Run, Skip: t.Skip, Why: t.Why, Package: t.Package, Seed: t.Seed, Output: t.Output}
		if i, held := at[id]; held && !recorded[id] {
			m.Tests[i].Passed, m.Tests[i].Plain = false, true
		}
	}
	due := map[string]bool{}
	for shard, part := range whole.Rest.Shards {
		for _, dir := range slices.Sorted(maps.Keys(part.Tests)) {
			for _, name := range part.Tests[dir] {
				id := dir + " " + name
				due[id] = true
				i, held := at[id]
				if took := longest(said[id]); held && took > 0 {
					m.Tests[i].PlainMillis = took
				}
				if variant, red := failedIn(id); red {
					done.Ran = append(done.Ran, id)
					failed(id, variant)
					continue
				}
				ended, why := joinEnds(said[id])
				if ended == ranAbsent && idle[dir] {
					ended = ranPassed
				}
				switch ended {
				case ranPassed:
					done.Ran = append(done.Ran, id)
				case ranSkipped:
					done.Ran, done.Skipped = append(done.Ran, id), append(done.Skipped, id)
					if held && !m.Tests[i].Skipped {
						m.Tests[i].Skipped, m.Tests[i].Plain = true, true
					}
				default:
					if why == "" {
						why = fmt.Sprintf("no result of shard %d of %d is there: its job died, never started or did not run testimpact run -rest", shard, len(whole.Rest.Shards))
					}
					done.Unjudged[why] = append(done.Unjudged[why], id)
				}
			}
		}
	}
	// A test the plan did not name and that a package's binary holds all the
	// same: its failure counts as any other's.
	for _, id := range slices.Sorted(maps.Keys(said)) {
		if variant, red := failedIn(id); red && !due[id] {
			failed(id, variant)
		}
	}
	// The tests that were to be recorded. One the map before does not hold
	// may be in no binary of the run (a build constraint leaves its file
	// out): it is lost only where a shard's map is, and is picked again until
	// a map holds it.
	for dir, names := range toRecord(whole.Plan, tree) {
		for _, name := range names {
			if id := dir + " " + name; !recorded[id] && (was[id] || lostMap) {
				done.Lost = append(done.Lost, id)
			}
		}
	}
	slices.Sort(done.Ran)
	slices.Sort(done.Skipped)
	slices.Sort(done.Lost)
	m.RanCommit = m.Commit
	if !done.whole() {
		m.RanCommit = whole.Since
	}
	return done
}

// longest is what a test took in the longest of the passes that ran it to
// its end; zero where none did.
func longest(said map[string]ranTest) int64 {
	var most int64
	for _, t := range said {
		if t.Ended == ranPassed || t.Ended == ranFailed {
			most = max(most, t.Millis)
		}
	}
	return most
}

// worse reports whether a test ended worse by a than by b, where two results
// of one pass say something of it.
func worse(a, b string) bool {
	order := []string{ranPassed, ranSkipped, ranAbsent, ranNone, ranFailed}
	return slices.Index(order, a) > slices.Index(order, b)
}

// joinEnds says how a test ended that failed in no pass, by its results in
// the passes it was to run in, "" and why where one of them does not say.
func joinEnds(said map[string]ranTest) (ended, why string) {
	plain, ok := said[""]
	if !ok {
		return "", ""
	}
	ends := map[string]bool{}
	for _, variant := range slices.Sorted(maps.Keys(said)) {
		t := said[variant]
		if t.Ended == ranNone {
			if variant != "" {
				return "", "in the pass of the variant " + variant + ": " + t.Why
			}
			return "", t.Why
		}
		ends[t.Ended] = true
	}
	switch {
	case ends[ranPassed]:
		return ranPassed, ""
	case ends[ranSkipped]:
		return ranSkipped, ""
	}
	return ranAbsent, plain.Why
}

// splitResults reads the files a merge is given: the shards' maps, and what
// run -rest wrote.
func splitResults(files []string, read func(string) ([]byte, error)) (shards []*testimpact.Map, ran []*ranFile, err error) {
	for _, file := range files {
		data, err := read(file)
		if err != nil {
			return nil, nil, fail.Wrap(err, codeRead, "read the shard "+file)
		}
		results, isRan, err := readRan(data, file)
		if err != nil {
			return nil, nil, err
		}
		if isRan {
			ran = append(ran, results)
			continue
		}
		shard, err := testimpact.ReadBytes(data)
		if err != nil {
			return nil, nil, err
		}
		shards = append(shards, shard)
	}
	return shards, ran, nil
}

// checkRan says what is wrong with a merge's plain results, nil for nothing:
// a plan that names no rest, results of another module or commit, and none
// at all of a rest that is not empty. The last is a run whose jobs never
// call run -rest: without this it would be green for ever.
func checkRan(ran []*ranFile, p *recordingPlan, module, commit string) error {
	if p == nil || p.Rest == nil {
		if len(ran) > 0 {
			return fail.New(entry.CodeUsage, "merge was given results of testimpact run -rest, and no plan made with -rest (-plan)")
		}
		return nil
	}
	if len(ran) == 0 && p.Rest.Tests > 0 {
		return fail.Newf(codeRead, "the plan leaves %d tests to run plainly, and no file holds a result of them: every recording job runs testimpact run -rest -plan <plan> -shard k/n -out <file> beside testimpact record, and merge takes its files with the shards. No map is written, and the map before stays the newest", p.Rest.Tests)
	}
	for _, file := range ran {
		if file.Module != module || file.Commit != commit {
			return fail.Newf(entry.CodeUsage, "the plain runs' results are of %s at %s, the recording of %s at %s: one run has one commit and one module", file.Module, short(file.Commit), module, short(commit))
		}
	}
	return nil
}

// namedMost is how many tests of one reason are named; the others are
// counted.
const namedMost = 20

// printUnjudged names the tests of the rest without a result, to text one
// line a reason, to mark the same for the job's summary.
func (d *restDone) printUnjudged(module string, text, mark *strings.Builder) {
	for _, why := range slices.Sorted(maps.Keys(d.Unjudged)) {
		ids := d.Unjudged[why]
		names := strings.Join(ids[:min(len(ids), namedMost)], ", ")
		if more := len(ids) - namedMost; more > 0 {
			names += fmt.Sprintf(" and %d more", more)
		}
		_, _ = fmt.Fprintf(text, "testimpact: %s: not judged: %d tests of the rest did not run (%s): %s\n", module, len(ids), why, names)
		_, _ = fmt.Fprintf(mark, "- not judged: %d tests of the rest did not run (%s): %s\n", len(ids), why, names)
	}
	for _, variant := range d.LostPasses {
		_, _ = fmt.Fprintf(text, "testimpact: %s: not judged in the pass of the variant %s: no result of it is there\n", module, variant)
		_, _ = fmt.Fprintf(mark, "- not judged in the pass of the variant `%s`: no result of it is there\n", variant)
	}
}
