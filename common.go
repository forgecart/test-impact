// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"cmp"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"
)

// The rule common.
//
// The start of a program, the wiring of its services, a loop that every
// running program goes through: such code nearly every end-to-end test
// executes, and a change of it picks nearly every test, though most of them
// learn the same from it, that the program still starts. What the change did
// can only tell a test that goes on to what stands behind that code. At its
// widest (common=every) the rule changes nothing. At common=cover a sample
// answers for the others: tests that together execute everything that stands
// behind the files the change reached.
//
// Common is a function, or a block where the map holds blocks, of a file
// outside the planned module that at least Trust.CommonShare percent of the
// tests of the map executed, and at least commonLeast of them. The rule takes
// the reasons that name such code as executed: a changed function or block, a
// function that uses a changed declaration, a function of a package-level
// variable, a query, code generated from a proto file (byExecution). A test
// that any other reason picks runs, and so does one that such a reason picks
// for code that is not common. An init function is what the rule startup
// judges: the reasons that name one stay. A reason that names a function which
// a test executes only sometimes is taken as any other. What the rule sometimes
// adds to it stays: at sometimes=package every test runs that executed the
// package of the function.
//
// Behind a file stand the functions that some test executed, and fewer than
// that share: those of the file, of the packages it imports, and of the
// packages these import, by the tree under test without its test files
// (behindOf). One step of imports would be too few: the wiring of a program
// imports the packages that it puts together, and what these do for a few
// tests alone often stands one import further. Of a package of generated code
// that the tree does not hold (Config.GeneratedDir), the map says what it
// imports.
//
// Of the tests that this rule alone would pick the sample keeps what it takes
// for every function behind the files that one of them executed to be executed
// by one that it keeps (sampleCommon). A test that runs for another reason
// stands for none of them: its own code may have changed, or its record may be
// old, and what it executed then says little of what it executes now. In the
// pass of a variant one that metBy leaves out stands for none either, for it does
// not run (leaveUnmet).
//
// A test may miss a function in the next run that it executes only sometimes.
// Where a reason names such a function the sample holds at least seldomLeast
// tests that a reason picks for it, or all there are (addForSeldom).
//
// In doubt a file is judged as at common=every: where nothing stands behind
// it, or nothing that a test picked for it executed, and where its imports, or
// those of a package that it imports, cannot be read. A reason that names no
// Go file is none that the rule takes.

// commonLeast is how many tests have to execute a function or a block, at
// least, for it to be common: a smaller module runs its tests soon enough.
const commonLeast = 100

// seldomLeast is how many tests of the sample have to have executed a function
// that a test executes only sometimes, at least: one alone may miss it in the
// next run.
const seldomLeast = 10

// commonPicks is what a selection at common=cover keeps of its picks until
// every other rule has picked (sampleCommon).
type commonPicks struct {
	// taking is set while the rule takes the reasons of what is common
	// (byExecution).
	taking bool
	// uses are, by the test's place, the common code that the reasons of each
	// pick name, in the order picked; stays are the tests that a reason of
	// another rule picks, or one of code that is not common.
	uses  map[int][]commonUse
	stays map[int]bool
	// shows are the tests of which one has to run whatever the sample keeps
	// (compileProtos).
	shows []showing
}

// newCommonPicks begins what the rule common keeps of the picks. A test that is
// picked by now, before the change is judged, runs for what its record says of
// itself.
func (s *selection) newCommonPicks() *commonPicks {
	begun := &commonPicks{uses: map[int][]commonUse{}, stays: map[int]bool{}}
	for at := range s.picks {
		begun.stays[at] = true
	}
	return begun
}

// commonUse is the common code that a reason names: the function, by its
// place in Map.Funcs, and how many tests executed it, or, with block set, the
// block of it that changed.
type commonUse struct {
	at, runners int
	block       bool
}

// showing are tests of which one runs, and why.
type showing struct {
	tests []int
	why   string
}

// isCommon reports whether code that so many tests executed is common.
func (s *selection) isCommon(runners int) bool {
	return runners >= commonLeast && !s.underShare(runners)
}

// underShare reports whether so many tests are fewer than the share of the
// map's tests from which on code is common.
func (s *selection) underShare(runners int) bool {
	return runners*100 < s.in.Config.Trust.commonShare()*len(s.in.Map.Tests)
}

// byExecution runs pick, which picks the tests that executed a function by
// what the change did to that function or to what it uses: the reasons that the
// rule common takes, where the function is common (commonUseOf).
func (s *selection) byExecution(pick func() bool) bool {
	if s.common == nil {
		return pick()
	}
	was := s.common.taking
	s.common.taking = true
	picked := pick()
	s.common.taking = was
	return picked
}

// commonUseOf returns the function at a place of Map.Funcs as a reason of the
// rule common names it; nil where it is not common.
func (s *selection) commonUseOf(f int) *commonUse {
	runners := len(s.ix.byFunc[f])
	if s.common == nil || !s.isCommon(runners) || !s.mayBeCommon(f) {
		return nil
	}
	return &commonUse{at: f, runners: runners}
}

// mayBeCommon reports whether the rule common judges a function at all: one of
// a file outside the planned module that is no init function.
func (s *selection) mayBeCommon(f int) bool {
	file, fn := splitKey(s.in.Map.Funcs[f])
	module := s.in.Map.Module
	return fn != "init" && module != "" && module != "." && !strings.HasPrefix(file, module+"/")
}

// commonBlocks returns, for each set of blocks that tests executed of the
// function at a place of Map.Funcs (FuncBlocks.Seen), the changed blocks of it,
// marked in hit, as a reason of the rule common names them: with as many
// runners as the one of them has that the fewest tests executed. It is nil for
// a set that holds a changed block that is not common.
func (s *selection) commonBlocks(f int, hit []bool) []*commonUse {
	sets := s.in.Map.Blocks[f].Seen
	uses := make([]*commonUse, len(sets))
	if s.common == nil || !s.mayBeCommon(f) {
		return uses
	}
	// changed are the changed blocks that each set holds, and runners how many
	// tests executed each block.
	changed, runners := make([][]int, len(sets)), make([]int, len(hit))
	for block, on := range hit {
		if !on {
			continue
		}
		alone := make([]bool, len(hit))
		alone[block] = true
		for i, set := range sets {
			if meets(set, alone) {
				changed[i] = append(changed[i], block)
			}
		}
	}
	for _, test := range s.ix.byFunc[f] {
		if set := s.in.Map.seenAt(test, f); set >= 0 {
			for _, block := range changed[set] {
				runners[block]++
			}
		}
	}
	for i, blocks := range changed {
		if len(blocks) == 0 {
			continue
		}
		rarest := slices.MinFunc(blocks, func(a, b int) int { return cmp.Compare(runners[a], runners[b]) })
		if s.isCommon(runners[rarest]) {
			uses[i] = &commonUse{at: f, runners: runners[rarest], block: true}
		}
	}
	return uses
}

// runs reports whether a test is picked for good: by a reason that the rule
// common does not take.
func (s *selection) runs(at int) bool {
	return s.picks[at] != nil && (s.common == nil || s.common.stays[at])
}

// behind is what stands behind a file.
type behind struct {
	// funcs are the functions behind it, by their places in Map.Funcs,
	// ascending.
	funcs []int
	// doubt says why the file is judged as at common=every; "" where it is not.
	doubt string
}

// workspaceImports are the workspace's packages that the Go files of a package
// import, test files left out, by directory; problem says why they cannot be
// read.
type workspaceImports struct {
	dirs    []string
	problem string
}

// behindOf returns what stands behind a file, read once for a plan.
func (s *selection) behindOf(file string) *behind {
	if read, ok := s.read.behind[file]; ok {
		return read
	}
	found := &behind{}
	s.read.behind[file] = found
	set := map[int]bool{}
	add := func(funcs []int) {
		for _, f := range funcs {
			runners := len(s.ix.byFunc[f])
			if in, _ := splitKey(s.in.Map.Funcs[f]); runners > 0 && s.underShare(runners) && !strings.HasSuffix(in, "_test.go") {
				set[f] = true
			}
		}
	}
	add(s.ix.byFile[file])
	imported, ok := s.fileImports(file)
	if !ok {
		found.doubt = "the imports of " + file + " cannot be read"
		return found
	}
	for _, dir := range imported {
		add(s.ix.byDir[dir])
		further := s.importsIn(dir)
		if further.problem != "" {
			found.doubt = "it imports " + dir + ", and " + further.problem
			return found
		}
		for _, next := range further.dirs {
			add(s.ix.byDir[next])
		}
	}
	if found.funcs = slices.Sorted(maps.Keys(set)); len(set) == 0 {
		found.doubt = "nothing stands behind it that fewer tests execute"
	}
	return found
}

// importsIn returns the workspace's packages that the package in dir imports
// in the tree under test, read once for a plan.
func (s *selection) importsIn(dir string) workspaceImports {
	read, ok := s.read.imports[dir]
	if !ok {
		read = s.readImports(dir)
		s.read.imports[dir] = read
	}
	return read
}

// readImports is importsIn, read anew. The tree under test does not hold the
// packages of generated code that a build makes (Config.GeneratedDir): what one of
// these imports the map says, by the recording's build of it.
func (s *selection) readImports(dir string) workspaceImports {
	files := s.in.Source.GoFiles(dir)
	if len(files) == 0 {
		if !s.in.Config.GeneratedDir(dir) {
			return workspaceImports{problem: "the tree holds no Go file of that package"}
		}
		pkg, held := s.in.Map.Packages[dir]
		if !held {
			return workspaceImports{problem: "neither the tree nor the map holds that package of generated code"}
		}
		return workspaceImports{dirs: pkg.Imports}
	}
	set := map[string]bool{}
	for _, file := range files {
		imported, ok := s.fileImports(file)
		if !ok {
			return workspaceImports{problem: "the imports of " + file + " cannot be read"}
		}
		for _, next := range imported {
			set[next] = true
		}
	}
	return workspaceImports{dirs: sortedKeys(set)}
}

// fileImports returns the directories of the workspace's packages that a Go
// file of the tree under test imports, sorted; false for a file that the tree
// does not hold, or whose imports do not parse.
func (s *selection) fileImports(file string) ([]string, bool) {
	src := s.in.Source.New(file)
	if src == nil {
		return nil, false
	}
	specs, ok := importSpecs(src)
	if !ok {
		return nil, false
	}
	var dirs []string
	for _, spec := range specs {
		if dir, inside := s.in.Config.PackageDir(spec.path); inside {
			dirs = append(dirs, dir)
		}
	}
	return sortedSet(dirs), true
}

// commonFile is a file of the common code that the plan's reasons name.
type commonFile struct {
	*behind
	// tests are the tests that executed what changed in it.
	tests map[int]bool
	// doubt says why it is judged as at common=every: behind's, or that none
	// of its tests executed anything that stands behind it.
	doubt string
}

// sampleCommon leaves out of the picks, once every other rule has picked, the
// tests that the rule common alone would pick and for which a sample of them
// stands. A test left out still counts as reached by code (codeReached), as one
// that a narrower level of another rule withholds (withhold).
func (s *selection) sampleCommon(plan *Plan) {
	if s.common == nil || len(s.common.uses) == 0 {
		return
	}
	// What metBy leaves out of a variant's pass does so at every level: such a
	// test stays among the picks, for that rule to leave out and to count, and is
	// none that the sample may choose. Nor does it show here that code compiles.
	unmet := s.leaveUnmet(&Plan{})
	maps.DeleteFunc(s.common.uses, func(at int, _ []commonUse) bool { return unmet[at] })
	files := s.commonFiles()
	alone := s.pickedByCommonAlone(files)
	stands := s.standFor(alone, files)
	seldom := s.addForSeldom(alone, stands)
	sampled := func(at int) bool {
		_, added := seldom[at]
		return added || len(stands[at]) > 0
	}
	for _, show := range s.common.shows {
		picked := slices.DeleteFunc(slices.Clone(show.tests), func(at int) bool { return s.picks[at] == nil || unmet[at] })
		if slices.ContainsFunc(picked, func(at int) bool { return s.runs(at) || sampled(at) }) {
			continue
		}
		if at := s.cheapest(picked); at >= 0 {
			s.pick(at, show.why)
		}
	}
	plan.sampled = map[string]bool{}
	for _, at := range alone {
		switch {
		case s.common.stays[at]:
		case sampled(at):
			what := s.standsForWhat(stands[at])
			if len(stands[at]) == 0 {
				what = fmt.Sprintf("this one is of the sample for %s, which a test executes in one run and not in another", show(s.in.Map.Funcs[seldom[at]]))
			}
			s.sayInSample(at, what)
			plan.sampled[s.in.Map.Tests[at].ID()] = true
		default:
			delete(s.picks, at)
			delete(s.reasons, at)
		}
	}
	s.dropUnusedTexts()
	apart := ""
	if len(unmet) > 0 {
		apart = " (beside those that metBy leaves out of this pass)"
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		f := files[name]
		said := fmt.Sprintf("%s: %d of the %d tests of the map%s executed what changed in it or uses what did, which is common code", name, len(f.tests), len(s.in.Map.Tests), apart)
		if f.doubt != "" {
			plan.Notes = append(plan.Notes, said+": each of them runs, as at common=every: "+f.doubt)
			continue
		}
		plan.Notes = append(plan.Notes, fmt.Sprintf("%s: %d functions stand behind it that fewer tests execute, and of the %d tests that run for common code alone the sample keeps %d%s",
			said, len(f.funcs), len(alone), len(plan.sampled), levelTag(RuleCommon, levelCover)))
	}
}

// commonFiles returns the files of the common code that the reasons of the
// plan name, by path, each with what stands behind it and the tests that
// executed what changed in it.
func (s *selection) commonFiles() map[string]*commonFile {
	files := map[string]*commonFile{}
	for at, uses := range s.common.uses {
		for _, use := range uses {
			name, _ := splitKey(s.in.Map.Funcs[use.at])
			if files[name] == nil {
				files[name] = &commonFile{behind: s.behindOf(name), tests: map[int]bool{}}
			}
			files[name].tests[at] = true
		}
	}
	for _, f := range files {
		f.doubt = f.behind.doubt
		reachesOne := func(fn int) bool {
			return slices.ContainsFunc(s.ix.byFunc[fn], func(at int) bool { return f.tests[at] })
		}
		if f.doubt == "" && !slices.ContainsFunc(f.funcs, reachesOne) {
			f.doubt = "none of them executed a function that stands behind it"
		}
	}
	return files
}

// pickedByCommonAlone returns the tests that nothing but common code picks
// whose files a sample may answer for, by package and name. The others that
// common code picks run (commonPicks.stays): one for a file in doubt is judged
// as at common=every.
func (s *selection) pickedByCommonAlone(files map[string]*commonFile) []int {
	var alone []int
	for at, uses := range s.common.uses {
		if slices.ContainsFunc(uses, func(use commonUse) bool {
			name, _ := splitKey(s.in.Map.Funcs[use.at])
			return files[name].doubt != ""
		}) {
			s.common.stays[at] = true
		}
		if !s.common.stays[at] {
			alone = append(alone, at)
		}
	}
	slices.SortFunc(alone, func(a, b int) int {
		ta, tb := s.in.Map.Tests[a], s.in.Map.Tests[b]
		return cmp.Or(strings.Compare(ta.Package, tb.Package), strings.Compare(ta.Name, tb.Name))
	})
	return alone
}

// standFor chooses the sample among the tests alone, which are in the order of
// their package and name: the test that adds the most functions behind the
// files for its recorded time, then the next, until each such function that one
// of alone executed is executed by one of the sample. Among equals it takes the
// first. It returns, for each test of the sample, the functions that it added.
func (s *selection) standFor(alone []int, files map[string]*commonFile) map[int][]int {
	chosen := make([]bool, len(s.in.Map.Tests))
	for _, at := range alone {
		chosen[at] = true
	}
	// open are the functions that no test of the sample executes yet, left how
	// many they are, and adds how many of them each test of alone executed.
	open, adds, left := make([]bool, len(s.in.Map.Funcs)), make([]int, len(s.in.Map.Tests)), 0
	for _, f := range files {
		for _, fn := range f.funcs {
			if open[fn] {
				continue
			}
			for _, at := range s.ix.byFunc[fn] {
				if chosen[at] {
					open[fn] = true
					adds[at]++
				}
			}
			if open[fn] {
				left++
			}
		}
	}
	millis := func(at int) int64 { return max(s.in.Map.Tests[at].Millis, 1) }
	stands := map[int][]int{}
	for left > 0 {
		best := alone[0]
		for _, at := range alone[1:] {
			if int64(adds[at])*millis(best) > int64(adds[best])*millis(at) {
				best = at
			}
		}
		for _, fn := range s.in.Map.Tests[best].Executed {
			if !open[fn] {
				continue
			}
			open[fn] = false
			left--
			stands[best] = append(stands[best], fn)
			for _, at := range s.ix.byFunc[fn] {
				if chosen[at] {
					adds[at]--
				}
			}
		}
	}
	return stands
}

// addForSeldom adds to the sample what it lacks for the functions that a test
// executes only sometimes: of the tests alone that a reason picks for such a
// function, seldomLeast have to be in the sample, or all where these are fewer.
// It takes the cheapest that are not, and among equals the first. stands is the
// sample by now (standFor). It returns, for each test that it adds, the function
// it is added for.
func (s *selection) addForSeldom(alone []int, stands map[int][]int) map[int]int {
	named := map[int][]int{}
	for _, at := range alone {
		for _, use := range s.common.uses[at] {
			if tests := named[use.at]; s.ix.sometimes[use.at] && (len(tests) == 0 || tests[len(tests)-1] != at) {
				named[use.at] = append(tests, at)
			}
		}
	}
	added := map[int]int{}
	for _, f := range slices.Sorted(maps.Keys(named)) {
		tests := named[f]
		others := slices.DeleteFunc(slices.Clone(tests), func(at int) bool {
			_, has := added[at]
			return has || len(stands[at]) > 0
		})
		slices.SortStableFunc(others, func(a, b int) int { return cmp.Compare(s.in.Map.Tests[a].Millis, s.in.Map.Tests[b].Millis) })
		lacks := seldomLeast - (len(tests) - len(others))
		for _, at := range others[:min(max(lacks, 0), len(others))] {
			added[at] = f
		}
	}
	return added
}

// standsForWhat words the functions that a test of the sample stands for; ""
// for none.
func (s *selection) standsForWhat(funcs []int) string {
	if len(funcs) == 0 {
		return ""
	}
	others := ""
	switch n := len(funcs) - 1; {
	case n == 1:
		others = " and 1 other function"
	case n > 1:
		others = fmt.Sprintf(" and %d other functions", n)
	}
	return "this one stands for " + show(s.in.Map.Funcs[funcs[0]]) + others + " behind such code"
}

// sayInSample ends the first reason of a test of the sample with how many tests
// executed the common code that it names, and with what the test is there for.
func (s *selection) sayInSample(at int, what string) {
	use, pick := s.common.uses[at][0], s.picks[at]
	executed := "it"
	if use.block {
		executed = "that block"
	}
	pick.Reason += fmt.Sprintf(": %d tests executed %s, and %s%s", use.runners, executed, what, levelTag(RuleCommon, levelCover))
	pick.All[0] = s.intern(pick.Reason)
}

// dropUnusedTexts leaves out of the selection's reasons those of tests that
// are picked no more, and keeps the others in their order.
func (s *selection) dropUnusedTexts() {
	var places [][]int
	for _, picks := range []iter.Seq[*Pick]{maps.Values(s.picks), maps.Values(s.extra)} {
		for p := range picks {
			places = append(places, p.All, p.Stale)
		}
	}
	used := make([]bool, len(s.texts))
	for _, of := range places {
		for _, place := range of {
			used[place] = true
		}
	}
	texts, moved := s.texts, make([]int, len(s.texts))
	s.texts, s.interned = nil, nil
	for place, text := range texts {
		if used[place] {
			moved[place] = s.intern(text)
		}
	}
	for _, of := range places {
		for i, place := range of {
			of[i] = moved[place]
		}
	}
}
