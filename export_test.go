// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// NameUseWalks is NameUse, and says how many walks of a unit's text and of
// what it names it made (textIndex.walks).
func NameUseWalks(cfg *Config, m *Map, src TextSource) int {
	ix := nameUse(cfg, m, src)
	if ix == nil {
		return 0
	}
	return ix.walks
}

// PathToPrefix is pathToPrefix: the linker's symbol prefix of an import
// path, by which the order check sorts packages.
var PathToPrefix = pathToPrefix

// OwnStart is ownStart: variables of the standard library whose values are made
// at start by code that only reads.
var OwnStart = ownStart

// FuncTokens returns the tokens of a function of the file, by name, as the
// blocks of its layout count them.
func FuncTokens(f *FileFuncs, name string) ([]string, bool) {
	s, ok := f.spanOf(name)
	if !ok {
		return nil, false
	}
	f.lay()
	return f.tokens.texts[sort.SearchInts(f.tokens.offsets, s.from):sort.SearchInts(f.tokens.offsets, s.to)], true
}

// Spans is spans: the blocks' token places of a layout, read from its At.
var Spans = spans

// SelectReached is Select, and returns too the tests a rule but the
// database's reached by code, in the selection or its stale pass, by
// "<package> <name>".
func SelectReached(in Input) (Plan, map[string]bool) {
	plan, reached := selectReached(in)
	if reached == nil {
		return plan, nil
	}
	return plan, reached()
}

// OnlyGrew is onlyGrew of a changed file of the task runner.
func OnlyGrew(in Input, c Change) bool { return (&selection{in: in}).onlyGrew(c) }

// Covers reports whether an input that came to a list of a project's file, or
// of nx.json, may take a file (arrival.covers).
func Covers(input, project, file string) bool {
	return arrivalOf(plainInput.FindStringSubmatch(strconv.Quote(input)), said{}.root(project)).covers(file, false)
}

// Widened and Narrowed are widened and narrowed: the place on a ladder a
// level moves to, for a ladder longer than any rule has yet.
var (
	Widened  = widened
	Narrowed = narrowed
)

// MoveSharedOn is Trust.MoveShared on the ladders given, which may be
// longer than any rule's is yet.
func MoveSharedOn(t Trust, ladders []Ladder, before map[RuleID]RuleState, ev LevelEvidence, at time.Time) (map[RuleID]RuleState, []LevelMove) {
	return t.moveShared(ladders, before, ev, at)
}

// MoveOwnOn is Trust.MoveOwn on the ladders given, which may be longer
// than any rule's is yet.
func MoveOwnOn(t Trust, ladders []Ladder, own, shared map[RuleID]string, outcome OwnOutcome) map[RuleID]string {
	return t.moveOwn(ladders, own, shared, outcome)
}

// WritersOf is goWords: how a Go file writes each of the names, by the name:
// "code" somewhere in its code, "head" where an interface type may declare
// it, "member" after the dot of a selector, "call" there where it is called
// (called), "text" after a dot in a string.
func WritersOf(src []byte, names ...string) map[string][]string {
	var wanted wantedNames
	for _, name := range names {
		wanted.add(name)
	}
	how := map[string]manner{}
	goWords(slices.Clip(src), &wanted, func(name string, in manner) { how[name] |= in })
	out := map[string][]string{}
	for name, in := range how {
		for at, said := range []string{"code", "head", "member", "call", "text"} {
			if in&(1<<at) != 0 {
				out[name] = append(out[name], said)
			}
		}
	}
	return out
}

// LookedForAtOnce returns the names whose writers a plan looks for in one
// scan of the code that was there, when it asks who writes one of them; and
// so for each further name that it asks for after the first. sinceBase says
// that it judges the landings since the map's commit.
func LookedForAtOnce(in Input, sinceBase bool, names ...string) (scans [][]string) {
	s := newReading(in).selection(in)
	s.sinceBase = sinceBase
	before := map[string]bool{}
	for _, name := range names {
		s.writersOf(name)
		var looked []string
		for _, name := range slices.Sorted(maps.Keys(s.standing().writers)) {
			if !before[name] {
				before[name], looked = true, append(looked, name)
			}
		}
		scans = append(scans, looked)
	}
	return scans
}

// SelectAfter is Select with what the selection of plan read (reading.go), as
// the plan of another level of the same input takes it (judgeLevels).
func SelectAfter(plan Plan, in Input) Plan {
	in.read = plan.read
	return Select(in)
}

// SinceRead is the selection of the files since the map's commit that the
// selections of a plan share (readSince), for a test to see it is made once;
// nil where none of them asked for it.
func SinceRead(plan Plan) *sinceRead { return plan.read.since }

// CodeRead reports whether the code of the tests with an old record was read
// for a plan (codeOf).
func CodeRead(plan Plan) bool { return plan.read.oldCode != nil }

// TextsHeld returns how often a plan held a text of the code of the tests with an old
// record against a file that the code may open by it (usingFile.asks).
func TextsHeld(plan Plan) int {
	held := 0
	for _, f := range plan.read.oldCode.ix.want.files {
		held += f.asks
	}
	return held
}

// KeptNotes lets two selections of one plan take a reading that makes a note
// (keep), the second of them twice, and returns the notes of each and how
// often it was read.
func KeptNotes(note string) (first, second []string, reads int) {
	table, r := map[string]kept[int]{}, &reading{}
	by := []*selection{r.selection(Input{}), r.selection(Input{})}
	for _, s := range append(by, by[1]) {
		keep(s, table, "a file", func() int { reads++; s.note(note); return reads })
	}
	return by[0].notes, by[1].notes, reads
}

// KeptLanding lets two selections of in take a reading that asks what a
// landing left in file (keep), and reports whether each of them knows it from
// then on.
func KeptLanding(in Input, file string) (first, second bool) {
	table, r := map[string]kept[bool]{}, newReading(in)
	by := []*selection{r.selection(in), r.selection(in)}
	for _, s := range by {
		keep(s, table, file, func() bool { return s.landedOf(file) != nil })
	}
	return by[0].landings[file] != nil, by[1].landings[file] != nil
}

// KeptSyntaxes returns the parse of a store of parsed files (syntaxes), and
// RoundBytes how much text a round of it holds.
func KeptSyntaxes() func(src []byte) (*ast.File, error) { return (&syntaxes{}).parse }

const RoundBytes = roundBytes

// EveryBuild is everyBuild, and CountedBuilds the systems and processors it
// asks for.
var (
	EveryBuild    = everyBuild
	CountedBuilds = countedBuilds
)

// Executors returns the places of the tests of m that executed a function of
// the package in dir (index.testsOf).
func Executors(cfg *Config, m *Map, dir string) []int { return newIndex(m, cfg).testsOf(dir) }

// DiffFromBase is diffGo of a file a landing changed too, base being the
// file as the change's base has it, and landedOnly of the same.
func DiffFromBase(old, base, updated []byte) (change GoChange, landed []string) {
	held, _ := readGo(base, nil)
	return diffGo(old, updated, nil, nil, held), landedOnly(old, updated, held)
}

// TookBack is tookBack: what a change took back of a file, by its versions at
// the map's commit, at the change's base and in the tree under test: names, or
// the whole.
var TookBack = tookBack

// ReachOfTestFile is the reading of a package's test files (testrefs.go) on
// its own. files are the package's Go files, test files among them, as both
// trees have them, but for file, one of them, which was old at the map's
// commit. No map says what the test binary links: an import that came is
// quiet where every test binary links it or another file has it, and one
// that went where the binary still links it. It returns the test functions
// the change reaches, each with why, or why it cannot tell.
func ReachOfTestFile(files map[string]string, file, old string) (map[string]string, string) {
	var tests, others []parsedFile
	all := map[string][]byte{}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		all[name] = []byte(files[name])
		f, _ := parseForEmbeds(name, all[name])
		if strings.HasSuffix(name, "_test.go") {
			tests = append(tests, f)
		} else {
			others = append(others, f)
		}
	}
	elsewhere := importedElsewhere(file, all)
	came := func(importPath string) (string, bool) {
		if testBinaryStd[importPath] || elsewhere[importPath] {
			return "", true
		}
		return "no map says what it links anew", false
	}
	change := testChange{file: file, old: []byte(old), updated: all[file], files: all, came: came, left: func(string) string { return "" }, clause: func(string) (string, bool) { return "", false }}
	judged, why := judgeTestFile(readTestRefs(tests, others, map[string][]byte{file: []byte(old)}, nil), change)
	maps.DeleteFunc(judged.reasons, func(name, _ string) bool { return !isTestName(name) })
	return judged.reasons, why
}

// OrderStays reports whether the plan tells the order in which the packages of the
// test binary of the package in dir start, before the change and after it, and that
// no two of those that act changed places in it.
func OrderStays(in Input, dir string) bool {
	order := newReading(in).selection(in).startsTold(dir)
	return order.told && order.later == nil
}

// SqlcAlways and SqlcTyped are the packages that sqlc has the code import that
// uses pgx v5, and those that it chooses for a type.
var (
	SqlcAlways = sqlcAlways
	SqlcTyped  = sqlcTyped
)

// StartOrder is what the plan works out of the test binary of a package in the
// tree under test, for the first build of the tests (schedule).
type StartOrder struct {
	// Order are the packages that have a place in the order they start in, or
	// may, but that what the runtime waits for comes first.
	Order []string
	// Runs says of each whether what it holds itself runs at start: yes, no,
	// or "may".
	Runs map[string]string
	// Doubt are those that may start earlier than in Order.
	Doubt []string
}

// StartOrderOf returns the StartOrder of the test binary of the package in dir,
// and why it cannot be told, "" where it can.
func StartOrderOf(in Input, dir string) (StartOrder, string) {
	s := newReading(in).selection(in)
	was := s.linkedIn(dir, nil)
	if was.why != "" {
		return StartOrder{}, was.why
	}
	is := s.linkedIn(dir, &was)
	order, ok := s.schedule(is, 0)
	if !ok {
		return StartOrder{}, "the packages do not import each other as listed"
	}
	first := map[string]bool{}
	for _, n := range order {
		if n.importPath == "runtime" {
			startsFirst(n, first)
		}
	}
	out := StartOrder{Runs: map[string]string{}}
	for _, ofRuntime := range []bool{true, false} {
		for _, n := range order {
			if first[n.importPath] != ofRuntime {
				continue
			}
			out.Order = append(out.Order, n.importPath)
			out.Runs[n.importPath] = map[placing]string{unplaced: "no", mayPlace: "may", placed: "yes"}[s.ownPlace(n.starter, 0)]
			if n.doubt {
				out.Doubt = append(out.Doubt, n.importPath)
			}
		}
	}
	return out, ""
}

// ServiceIn is serviceIn: the name of a service that a pattern of Related reads from
// a path, and whether a folder has it.
var ServiceIn = serviceIn
