// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
)

// Change is one file that differs between the map's commit and the tree
// under test.
type Change struct {
	// Path is the file's path under the root.
	Path string
	// Status is 'A' for a file only the tree under test has, 'D' for one
	// only the map's commit has, 'M' for one both have.
	Status byte
}

// Source reads the two trees a selection compares.
type Source interface {
	// Old returns the file as the map's commit has it, nil when it has none.
	Old(file string) []byte
	// New returns the file as the tree under test has it, nil when it has
	// none.
	New(file string) []byte
	// GoFiles returns the Go files, test files left out, of a package
	// directory of the tree under test.
	GoFiles(dir string) []string
	// TestFiles returns the test files of a package directory of the tree
	// under test.
	TestFiles(dir string) []string
}

// DirSource is a Source that also lists a directory of the tree under
// test. What a first-time import links anew is judged by every file of its
// packages, not only the Go ones: a .syso or an assembly file is linked
// too. A Source without it has every such package judged as one that may
// run code at start.
type DirSource interface {
	Source
	// Files returns the files directly in dir of the tree under test.
	Files(dir string) []string
}

// BaseSource is a Source that also reads the change's base. A Go file of
// the change that a landing changed too, between the map's commit and the
// base (Input.Since), is then judged by what the change itself did to it
// (landedOf), and any such file by what the change takes back of the landing
// too (takenBack). A Source without it has such a file judged from the map's
// commit as a whole: what landed there counts with the change, and what the
// change takes back is not seen.
type BaseSource interface {
	Source
	// Base returns the file as the change's base has it, nil when it has
	// none or no base is known.
	Base(file string) []byte
}

// Rule is a path whose change no map can follow: every test runs.
type Rule struct {
	// Pattern is a file, a directory with its closing slash, or "**/<name>"
	// for a file of that name in any directory.
	Pattern string
	// Why says what the path decides.
	Why string
	// Selector marks a path that holds the selector's own code or that of a
	// library its command is built on. A test file under it is none of it:
	// the go command compiles a test file into its own package's test
	// binary and into no other binary (the rule foreignTestFile rests on),
	// so the selector the gate runs is built without it, and it reaches
	// what any test file reaches.
	Selector bool
	// RecordingOnly marks a path that only the recording after a landing
	// runs, and the gate neither runs nor reads. Where a change is judged
	// from its base, the gate's question, such a file reaches the tests
	// that opened it, as any file does.
	RecordingOnly bool
	// GateOnly marks a path that only the gate runs and reads, such as its
	// workflow: how a test is recorded does not depend on it. Where every
	// test runs beside the recording (Input.RunsRest), such a file asks for
	// no new record, and reaches the tests that opened it, as any file does.
	// In every other plan the rule counts, for a plan of a recording may be
	// the gate's too.
	GateOnly bool
	// Except are globs of path.Match for the files of a rule of a
	// directory that it leaves out, such as a doc.go that holds only the
	// package's comment: such a file is judged as any file is, by the map,
	// and a later rule may still take it. A glob without a / matches a
	// file's name in any directory under the rule's; one with a / matches
	// the file's path under the rule's directory.
	Except []string
	// Once marks a path that decides merely how the tests run: one green
	// run of every test with its content is enough. The rule says nothing of
	// a file that such a run answers for, an earlier commit's or one to come
	// before the change lands (Input.Proven).
	Once bool
	// moduleFile marks the built-in rules of a module's go.mod and go.sum,
	// which Input.BuildList answers for where it is worked out.
	moduleFile bool
}

// Takes reports whether a changed file falls under the rule. A test file the
// go command builds into its package's test binary (packageTestFile) falls
// under no rule of the selector's own code (Selector), and a file that Except
// names under no rule that names it.
func (r Rule) Takes(file string) bool {
	return (!r.Selector || !packageTestFile(file)) && matches(r.Pattern, file) && !r.excepts(file)
}

// Tool is a file outside the Go code that stands behind a package: its
// change reaches the tests that executed the package. The tools are read
// before the rules of every test, so the pin of a test server's installer
// does not run everything.
type Tool struct {
	// Path is the file, or a directory with its closing slash.
	Path string
	// Package is the directory of the package that uses what the file sets
	// up.
	Package string
	// Why says what the file decides.
	Why string
}

// Share is state the test processes share and one of them builds: a
// database server's template, which the first process to come migrates and
// every later one copies. Only the builder's recording holds the code that
// built it, and which test that was is chance; the change reaches every
// test that stands on what was built, unless it is to the bodies of
// functions alone and none of them is among what the Builders reach. A
// file under the Paths of more than one share is judged by each.
type Share struct {
	// Paths are the Go files, each a file, a directory with its closing
	// slash, or the start of a file's name with a closing "*", whose change
	// reaches every test that executed Package.
	Paths []string
	// Package is the directory of the package whose users share the state;
	// Entry the function of it every process that stands on the state
	// executes. The tests that executed Entry are the ones reached: where
	// the map does not hold it, those that executed the package at all.
	Package string
	Entry   string
	// Builders are the functions of Package that build the state for the
	// others. Every function of the workspace they reach, by name, must lie
	// under Paths or under a path of Config.FullRun. Where there are any, a
	// change to the bodies of functions alone under Paths reaches the tests
	// that executed Entry only where the builders reach a changed function
	// by name, and is judged by the tests that executed it otherwise; a
	// change of any other kind, a file Paths names by itself, and a Held
	// share are judged as without them (builders.go).
	Builders []string
	// Why says what is shared.
	Why string
	// Held says that the state is the kit's held fixture (Kit.Hold), which
	// the holder of each package builds for the package's test processes:
	// where the map holds what that holder executed (Map.Holders), a
	// change reaches the package's tests only through what it executed
	// (held.go).
	Held bool
}

// Registry is package state that init functions fill through listed
// functions and that only listed functions read: an init function that
// does nothing but call a Writer is seen only by the tests that executed a
// Reader (registryOnly).
type Registry struct {
	// Package is the directory of the package that declares the state.
	Package string
	// Var is the package-level variable that holds it: a struct of a
	// mutex mu and a slice list, of no named type.
	Var string
	// Writers are the exported functions an init function calls to
	// register; Helpers the unexported ones they call to append.
	Writers, Helpers []string
	// Readers are the keys of the functions that read the state.
	Readers []string
	// OnCall says when an entry acts: false for as soon as the program that
	// reads it starts, true for a caller that names it and for no other
	// (oncall.go). Enumerators are then the keys of the functions that go
	// through all entries, or all names one may be called by.
	OnCall      bool
	Enumerators []string
	// Why says who reads the state.
	Why string
}

// matches reports whether file falls under a Rule's or a Tool's pattern.
func matches(pattern, file string) bool {
	switch {
	case strings.HasPrefix(pattern, "**/"):
		return path.Base(file) == pattern[3:]
	case strings.HasSuffix(pattern, "/"):
		return strings.HasPrefix(file, pattern)
	}
	return file == pattern
}

// Pick is one selected test and why.
type Pick struct {
	// Package is the directory of the test's package.
	Package string
	// Name is the test function's name.
	Name string
	// Reason is the first reason found; More counts the others.
	Reason string
	More   int
	// Millis is how long the test took when recorded; zero for a test the
	// map does not hold.
	Millis int64
	// All are every reason the test was picked for, in the order found, by
	// their places in Plan.PickReasons: the first is Reason, and there are
	// More+1 of them.
	All []int `json:"All,omitempty"`
	// Stale are, for a test picked because its record is older than the
	// code it runs, the reasons the files since the map's commit gave it,
	// each once, in the order first found, by their places in
	// Plan.PickReasons.
	Stale []int `json:"Stale,omitempty"`
}

// Plan is a selection: every test (Full), or the picked ones.
type Plan struct {
	// Module is the directory of the module, "e2e".
	Module string `json:"module"`
	// Variant is the variant whose pass the plan is for (testimpact plan
	// -variant, Config.Variants); "" for the plain pass. testimpact run
	// runs a plan of a variant only when told the same variant.
	Variant string `json:"variant,omitempty"`
	// MapCommit is the commit of the map the selection read; empty without
	// a map.
	MapCommit string `json:"mapCommit"`
	// MapRecordedAt is when the map the selection read was recorded, as the
	// map holds it (Map.RecordedAt); empty without a map the plan trusts.
	MapRecordedAt string `json:"mapRecordedAt,omitempty"`
	// MapCommitsBehind counts the commits from the map's commit to the
	// change's base (to the tree's HEAD without a base), so that a plan of an
	// old map is read as such; nil without a map the plan trusts.
	MapCommitsBehind *int `json:"mapCommitsBehind,omitempty"`
	// Mode is "full", "picked" or "empty".
	Mode string `json:"mode"`
	// Full are the reasons to run every test; empty for a picked plan.
	Full []string `json:"full,omitempty"`
	// Picks are the selected tests of a picked plan, by package and name.
	Picks []Pick `json:"picks,omitempty"`
	// PickReasons are the reasons of the picks, each once, in the order
	// first used: Pick.All and Pick.Stale name them by their place here,
	// for a test can be picked for hundreds of them and many tests share
	// each. (The name "reasons" is that of what plan -every adds.)
	PickReasons []string `json:"pickReasons,omitempty"`
	// Unreached are the changed files that reach no test.
	Unreached []string `json:"unreached,omitempty"`
	// Notes say, for a changed migration or fixture, what it was read to
	// touch and why the tests it does not reach cannot be affected
	// (dbuse.go), for a function judged by its blocks how many of the
	// tests that executed it the change reaches (blocks.go), and for a Go
	// file a landing changed too before the change's base, what of it
	// landed there and is no part of the change (landedOf). And, for a file
	// another run of the change answers for, that it does, or why that run
	// is not used (Proven.Notes).
	Notes []string `json:"notes,omitempty"`
	// Changed is the number of changed files.
	Changed int `json:"changed"`
	// Tests and Millis are all the tests of the tree under test, and the
	// time of those the map holds; PickedMillis the time of the picks.
	Tests        int   `json:"tests"`
	Millis       int64 `json:"millis"`
	PickedMillis int64 `json:"pickedMillis"`
	// Runs are the go test calls of a picked plan (GoRuns).
	Runs []Run `json:"runs,omitempty"`
	// Instead says, for a plan of every test made with a map (a file no map
	// can follow changed, or every test was last recorded together too long
	// ago), what the changes since the map's commit would have picked
	// otherwise, each "<package> <name>". A test that fails in a recording
	// of every test and is not among them is one the selection would have
	// let through.
	Instead *Instead `json:"instead,omitempty"`
	// SeedStandIns are the tests, each "<package> <name>", that the plan
	// picked to answer for Seed in place of the tests that seed their
	// databases by the fixtures' rows alike (dbuse.go, seedsOf); SeedDropped
	// those tests that only Seed reached and that a stand-in answered for,
	// which the plan does not pick. A dropped test whose Seed failed as a
	// stand-in's did in the same run is answered, not missed (Compare,
	// testimpact backstop). Sorted.
	SeedStandIns []string `json:"seedStandIns,omitempty"`
	SeedDropped  []string `json:"seedDropped,omitempty"`
	// Relinked are the test packages, by directory, whose binary the
	// changes link a package into anew without picking their tests for it,
	// in the plan of a recording that carries tests (Input.Carries). What
	// they link now is read with the recording: where every shard of it was
	// lost, testimpact merge carries none of their tests. Sorted.
	Relinked []string `json:"relinked,omitempty"`
	// Shards numbers the shards a recording of the plan is dealt over
	// (testimpact plan -shards).
	Shards []int `json:"shards,omitempty"`
	// ShardLoads says what each shard of Shards holds, the shard at the
	// same place: the jobs of a recording are dealt their shards by it
	// (testimpact matrix).
	ShardLoads []ShardLoad `json:"shardLoads,omitempty"`
	// Costs says, in the plan of a recording made with a map, what each
	// test of the tree cost when the map recorded it, by the test's ID
	// (Map.Costs): the recording deals its shards and sizes each test by
	// them, whichever tests the plan picks.
	Costs map[string]Cost `json:"costs,omitempty"`
	// Levels says, for a plan made from its base in trust mode shadow,
	// what the impact levels would have saved and left out (ShadowLevels);
	// in mode on, where the plan is the one at the levels, also what the
	// widest levels would have picked (OnLevels); nil otherwise, and in
	// mode off.
	Levels *PlanLevels `json:"levels,omitempty"`
	// read is what the selection read, for the plans of the same map and
	// trees at other levels (judgeLevels).
	read *reading
}

// DropAttribution leaves out of the plan every reason of a pick but its
// first (Pick.All, Pick.Stale and PickReasons): what the gate's plans
// carry, for a plan of a change behind many landings names hundreds of
// thousands of reasons.
func (p *Plan) DropAttribution() {
	p.PickReasons = nil
	for i := range p.Picks {
		p.Picks[i].All, p.Picks[i].Stale = nil, nil
	}
}

// Instead is the plan a plan of every test took the place of: what the
// changes since the map's commit would have picked by the other rules.
type Instead struct {
	// Since is the map's commit: the picks are for every change since it.
	Since string   `json:"since"`
	Mode  string   `json:"mode"`
	Picks []string `json:"picks,omitempty"`
	// SeedStandIns and SeedDropped are the plan's (Plan.SeedStandIns).
	SeedStandIns []string `json:"seedStandIns,omitempty"`
	SeedDropped  []string `json:"seedDropped,omitempty"`
}

// The modes of a plan.
const (
	ModeFull   = "full"
	ModePicked = "picked"
	ModeEmpty  = "empty"
)

// Input is what a selection reads.
type Input struct {
	// Map is the recording; nil when there is none, and MapProblem says why.
	Map        *Map
	MapProblem string
	// Module is the module's directory, for a plan without a map.
	Module string
	// Changes are the files of the change being judged: those that differ
	// between its base and the tree under test, each with its Status as
	// from the map's commit (Source.Old reads the map's commit). Without a
	// base, every file that differs between the map's commit and the tree.
	// A Go file of them that is in Since too is judged by what the change
	// itself did to it, where Source reads the base (BaseSource). One that
	// the change takes back to the map's commit's version is among them.
	Changes []Change
	// Since are the files that differ between the map's commit and the
	// change's base, Status as from the map's commit: what landed after the
	// recording. They are no part of the change; they say which records are
	// older than the code their tests now run (the package comment has the
	// rule).
	Since []Change
	// Tests are the top-level tests of the tree under test, by package
	// directory.
	Tests map[string][]string
	// Source reads both trees.
	Source Source
	// BuildList says what the changed go.mod and go.sum files did to the
	// versions every test binary is built from; nil when that was not
	// worked out, and those files then run every test (BuiltinFullRun).
	BuildList *BuildList
	// Config is what the repository says of itself. Without one every test
	// runs.
	Config *Config
	// Blocks asks for a function whose body changed to be judged by the
	// blocks the map holds of it (blocks.go). Set for a change judged from
	// its base, the gate's question; not for the recording after a landing,
	// which records every test that executed a changed function (Carry
	// says why). Being the gate's question, it also leaves out the paths of
	// FullRun only the recording runs (recordingOnly).
	Blocks bool
	// Carries is set for the plan of a recording that carries the tests it
	// does not pick from the map before (Carry). A carried record stands for
	// the landing's commit: the test must execute no more than it says, and
	// its binary link no more than the map lists, or a later change of what
	// came would not reach the test. So a landing that has a process run a
	// function of the workspace at start picks every test of the binary,
	// though none sees it yet: an initialiser that calls one is not pure
	// (workspaceCall), and an init function that registers runs the writers
	// of the registry (registryOnly). And where a binary links a package
	// anew one test is picked, for what the binaries link is read with a
	// recording (relink). It is not set for a recording of every test, which
	// carries none, and Select drops it where a file runs every test: what
	// the failures of such a recording are held against (Plan.Instead) is
	// what the gate's rules pick.
	Carries bool
	// RunsRest is set for the plan of a run after a merge that runs every
	// test: those it picks are recorded, and the others run plainly beside
	// them (testimpact plan -rest). A rule of every test then asks for a
	// recording of every test, and one marked GateOnly asks for none.
	RunsRest bool
	// Levels narrows the rules that have levels (levels.go): the zero
	// value is every rule at its widest, the selection as it always was. A
	// reason that only a narrower level gives ends with
	// " [level <rule>=<level>]". A narrower level only leaves tests out:
	// Seed's stand-in is chosen, and the records old are judged, as at the
	// widest levels (withhold); stale=came may still leave them out.
	Levels Levels
	// Proven is another run of the change, an earlier commit's or one to
	// come, and the files it answers for; nil for none. A recording has none.
	Proven *Proven
	// read is what an earlier selection of the same input but for its Levels
	// read (Plan.read); nil where there is none.
	read *reading
}

// BuildList is the workspace's resolved module versions at the map's
// commit held against those of the tree under test. In a workspace the
// versions are one answer for all modules, the highest any of them asks
// for: a go.mod can move a module under a binary whose own module does not
// require the one that changed. So the question is never who requires
// what, only which versions moved and which binaries link them.
type BuildList struct {
	// Problem says why the two could not be compared, or that something
	// but a requirement changed (the go or toolchain line, a replace, the
	// set of modules): every test runs.
	Problem string
	// Moved are the modules outside the workspace whose version differs,
	// that came or that went.
	Moved []Moved
	// Selector are the modules the selecting command itself is built
	// with. It is built from the tree under test: when one of them moved,
	// the changed thing would judge its own change, and every test runs.
	Selector []string
}

// Moved is a module whose resolved version differs between the trees; From
// is empty for one that came, To for one that went.
type Moved struct {
	Path, From, To string
}

// moduleFile reports whether file is a module's go.mod or go.sum: the
// files Input.BuildList answers for.
func moduleFile(file string) bool {
	base := path.Base(file)
	return base == "go.mod" || base == "go.sum"
}

// moved picks the tests whose binary links a package of a module whose
// version moved, and those of a binary the map does not say the links of.
func (s *selection) moved() {
	for _, mod := range s.in.BuildList.Moved {
		what := "its version went from " + mod.From + " to " + mod.To
		switch {
		case mod.From == "":
			what = "it is new at " + mod.To
		case mod.To == "":
			what = "it is gone, " + mod.From + " before"
		}
		for at, t := range s.in.Map.Tests {
			if !s.head[t.ID()] {
				continue
			}
			paths, known := s.ix.linked[t.Package]
			if !known {
				s.pick(at, "what its binary links is not in the map, and the module "+mod.Path+" moved: "+what)
				continue
			}
			for linked := range paths {
				if linked == mod.Path || strings.HasPrefix(linked, mod.Path+"/") {
					s.pick(at, "its binary links the module "+mod.Path+", and "+what)
					break
				}
			}
		}
	}
}

// selection is a Select call under way.
type selection struct {
	in Input
	// read is what the selection shares with the others of its plan
	// (reading.go). What is read once below, from the index to the values a
	// package names, are its maps, the same for all of them.
	read *reading
	ix   *index
	// head are the tests of the tree under test, by ID, and held says of
	// each recorded test, by its place in the map, whether it is one.
	head  map[string]bool
	held  []bool
	picks map[int]*Pick
	// place is each recorded test's place in the map by its ID.
	place map[string]int
	// spread are the names already followed to their users, by package.
	spread map[string]bool
	// reasons are the reasons already counted for each pick; texts every
	// reason of the selection, each once, and interned the place of each
	// in texts (Plan.PickReasons).
	reasons  map[int]map[string]bool
	texts    []string
	interned map[string]int
	extra    map[string]*Pick
	// dbs is the reading of the migrations and fixtures of each database,
	// "" the unnamed one, made when the first of it is met (dbuse.go).
	dbs map[string]*dbState
	// bodies are the two versions of each changed Go file read for its
	// statements, and notes what the blocks said of each function judged
	// by them (blocks.go).
	bodies map[string][2]*bodies
	notes  []string
	// structs are the struct types each package declares, by "old <dir>"
	// or "new <dir>" (structIn); declared the names it declares (declaredIn)
	// and clauses the name of its package clause (clauseOf), by the same
	// keys; interfaces the methods its interface types have, nil for a
	// package that may have any (interfacesIn).
	structs    map[string]map[string]bool
	declared   map[string]map[string]bool
	clauses    map[string]string
	interfaces map[string]map[string]bool
	// within holds, while it is not nil, every pick to its tests (gained).
	within *readerSet
	// pure are the constants and the convertible types each package
	// declares, by the same keys (pureIn).
	pure map[string]pureDecls
	// protos is what the proto files code is generated from say
	// (protoinit.go), shared with the selection of stale. left reports a Go
	// file that is not in the tree under test, but was left in the working
	// tree by a build, which users then passes by; nil where all are asked
	// (protoSeers).
	protos *protoSources
	left   func(file string) bool
	// start is what the startup rules read of the trees (startup.go),
	// shared with the selection of stale.
	start *startState
	// relinked are the tests, by their places, whose binary an import of the
	// change links a package into anew without picking them, each with the
	// import (linksAnew).
	relinked map[int]string
	// inDB is set while the rules of a migration or fixture pick
	// (dbChange); codeReached are the tests any other rule picked, which
	// no stand-in for Seed may be (resolveSeeds).
	inDB        bool
	codeReached map[int]bool
	// embedded is what the source of each package says of its //go:embed
	// variables, read when a file it embeds first changes (embedreaders.go).
	embedded map[string]*embedSource
	// testData is the first changed data file that a test file embeds, by the
	// package: such a file reaches the tests with an older record too (stale).
	testData map[string]string
	// testDecls is what the test files of each package directory declare
	// and name, read when a test file of it first changes outside its test
	// functions (testrefs.go).
	testDecls map[string]*testRefs
	// keyed is what each changed keyed file reaches, by the package that
	// embeds it and the file (keyedOf).
	keyed map[string]*keyReach
	// builders is what the builders of each share reach, by the share's
	// builders (builderReachOf); values the names each package directory
	// names as values (valuesIn), nil for one whose file does not parse.
	builders map[string]*builderReach
	values   map[string]map[string]bool
	// keeps is set where names are followed to who has what they stand for at
	// hand (atHand): a variable that is set to it keeps it, and does no more as
	// the process starts.
	keeps bool
	// protoReads are the changed proto files as they were read, for what is
	// asked of all of them (meetProtos, compileProtos), and protoLeft, by the
	// file, the tests that were asked whether they can meet what changed in one,
	// for they executed none of the code generated for it.
	protoReads []protoRead
	protoLeft  map[string]map[int]string
	// seedCalls are the calls of Seed's rule that wait for the stand-in
	// (seedsOf); standIns are the stand-ins resolveSeeds picked, and
	// dropped the tests a stand-in answered for.
	seedCalls []seedCall
	standIns  []int
	dropped   map[int]bool
	// answered are the calls a stand-in answered for, one of each file,
	// with what Seed's writes reach through what the file touches (the
	// stale pass's are noted in the plan where it left tests out).
	answered []answeredSeed
	// older is what the files since the map's commit reach, by a selection of
	// their own (readSince): its picks are the tests whose record is older than
	// the code they run. The first that asks has it read. Behind many landings
	// that costs more than all the rest of a plan, and most changes ask for
	// nothing of it (stale). staleDropped are the tests that a stand-in of the
	// landings answered for and that a rule of stale would have picked.
	older        func() *selection
	staleDropped map[int]bool
	// withholding is set while what a rule's widest level picks runs
	// where a narrower level leaves it out (withhold).
	withholding bool
	// twice are the files of the change that also differ between the map's
	// commit and the change's base, where the source reads the base
	// (BaseSource); landings is what a landing left in each of them, read
	// when its Go code is first judged, nil where what the change did to it
	// cannot be told (landedOf). The stale pass shares both, and is
	// sinceBase: it judges such a file from the map's commit to the base,
	// by what landed alone.
	twice     map[string]bool
	landings  map[string]*landing
	sinceBase bool
	// asked notes the files landedOf is asked for while a reading is made
	// that the selections of the plan share (keep); nil while none is.
	asked *[]string
	// gone are the members that went with their type (GoChange.Gone), and
	// gainers the types that gained a method which only a test may see that
	// lists methods or renders a template (GoChange.Gained). only are, where
	// it is not nil, the tests that alone may be picked: the stale pass
	// follows both to the tests whose record is old.
	gone, gainers []changedNames
	only          map[int]*Pick
	// asBefore are the changed files of the task runner that run no test by
	// themselves, for the targets run as before (onlyGrew, sameRuns).
	asBefore map[string]bool
}

// changedNames are declarations of the package pkg in dir, and members of its
// types, that changed with a changed file, or went.
type changedNames struct {
	dir, pkg, file string
	names, members []string
}

// landing is a Go file of the change that a landing changed too, between
// the map's commit and the change's base, as the base has it (landedOf).
type landing struct {
	// src is the file's text, and file the same read (readGo).
	src  []byte
	file *goFile
}

// seedCall is a call of Seed's rule for an object a migration reaches,
// answered by a stand-in once every other rule has picked (resolveSeeds):
// left are the tests that seed by the fixtures' rows alone, are in the
// tree, and used none of objects, what Seed's writes reach through it;
// used those that used one, each with why. database is the migration's
// database: Seed writes the rows of each database apart, so a stand-in
// answers for its own database's Seed alone.
type seedCall struct {
	database       string
	file, did, why string
	left           []int
	used           map[int]string
	objects        []string
}

// answeredSeed is a file whose calls of Seed's rule a stand-in answered
// for, and what Seed's writes reach through what it touches.
type answeredSeed struct {
	file, did string
	objects   []string
}

// resolveSeeds answers the calls of Seed's rule that wait (seedsOf). The
// stand-in is the cheapest test that seeds its database by the fixtures'
// rows alone, passed and neither skipped itself nor opened more than its
// recording followed, is in the tree, stands in no package a changed file
// lies in, and no rule but the database's picked (code: in this selection
// and in the stale pass's), so that by the selection's own rules it comes to
// Seed as it was recorded to: a change that could make it skip, return or
// reach its database before Seed changes what it executed. Without one,
// every waiting test runs as before.
func (s *selection) resolveSeeds(code func(at int) bool, plan *Plan) {
	if len(s.seedCalls) == 0 {
		return
	}
	m := s.in.Map
	changed := map[string]bool{}
	for _, c := range s.in.Changes {
		changed[path.Dir(c.Path)] = true
	}
	// The stand-in of each database, by what the tests used of it.
	standIns := map[string]int{}
	standInOf := func(database string) int {
		if at, ok := standIns[database]; ok {
			return at
		}
		standIn := -1
		for at, t := range s.db(database).in.Map.Tests {
			if !t.DB.fromRows() || !t.Passed || t.Skipped || t.ReadsLost || !s.head[t.ID()] || changed[t.Package] || code(at) {
				continue
			}
			if standIn < 0 || t.Millis < m.Tests[standIn].Millis {
				standIn = at
			}
		}
		standIns[database] = standIn
		return standIn
	}
	s.inDB = true
	defer func() { s.inDB = false }()
	var files []string
	objects := map[string]map[string]bool{}
	did := map[string]string{}
	answeredBy := map[string]int{}
	for _, call := range s.seedCalls {
		standIn := standInOf(call.database)
		used := slices.Sorted(maps.Keys(call.used))
		if len(call.left) == 0 {
			// Every test that seeds so used what Seed's writes reach:
			// each runs for that, and no stand-in answers for any.
			for _, at := range used {
				s.pick(at, call.used[at])
			}
			continue
		}
		if standIn < 0 {
			// As before: every test that seeds runs, for Seed.
			for _, at := range append(used, call.left...) {
				s.pick(at, "seeds its database, and "+call.why)
			}
			s.seedNote(plan, call.file+": Seed is not answered by a stand-in: no test that seeds its database by the fixtures' rows alone passed when it was recorded, is in the tree, stands outside the changed packages and was picked by no rule but the database's")
			continue
		}
		for _, at := range used {
			s.pick(at, call.used[at])
		}
		s.pick(standIn, s.in.Config.standInReason()+call.why)
		for _, at := range call.left {
			if at != standIn {
				s.dropped[at] = true
			}
		}
		if objects[call.file] == nil {
			objects[call.file] = map[string]bool{}
			files = append(files, call.file)
			did[call.file] = call.did
			answeredBy[call.file] = standIn
		}
		for _, k := range call.objects {
			objects[call.file][k] = true
		}
	}
	s.seedCalls = nil
	if len(files) == 0 {
		return
	}
	for _, file := range files {
		standIn := answeredBy[file]
		if !slices.Contains(s.standIns, standIn) {
			s.standIns = append(s.standIns, standIn)
		}
		answered := answeredSeed{file: file, did: did[file], objects: sortedKeys(objects[file])}
		s.answered = append(s.answered, answered)
		s.seedNote(plan, file+" "+did[file]+": Seed is answered by "+m.Tests[standIn].ID()+", which seeds its database by the fixtures' rows: a test that seeds so and used none of "+strings.Join(answered.objects, ", ")+" is not picked for Seed.")
	}
}

// seedNote adds a note of Seed's rule to the plan, once.
func (s *selection) seedNote(plan *Plan, note string) {
	if !slices.Contains(plan.Notes, note) {
		plan.Notes = append(plan.Notes, note)
	}
}

// seedAnswers sets what the plan says of Seed's stand-ins: those that are
// among its picks, and the tests a stand-in answered for that no rule
// picked, of this selection and of the stale pass's.
func (s *selection) seedAnswers(plan *Plan) {
	standIns, dropped := map[string]bool{}, map[string]bool{}
	chosen := s.standIns
	for at := range s.picks {
		if !s.codeReached[at] {
			// A test that the change reaches by code is no stand-in of the
			// stale pass either (selectSince): where every pick is one, none
			// is among them.
			chosen = slices.Concat(chosen, s.older().standIns)
			break
		}
	}
	for _, at := range chosen {
		if _, picked := s.picks[at]; picked {
			standIns[s.in.Map.Tests[at].ID()] = true
		}
	}
	stale := false
	for i, set := range []map[int]bool{s.dropped, s.staleDropped} {
		for at := range set {
			if _, picked := s.picks[at]; !picked {
				dropped[s.in.Map.Tests[at].ID()] = true
				stale = stale || i == 1
			}
		}
	}
	// A test the stale pass's stand-in answered for that the plan leaves
	// out is not stale: the plan says why.
	if stale {
		for _, a := range s.older().answered {
			s.seedNote(plan, a.file+" "+a.did+" since the map's commit: a test that seeds its database by the fixtures' rows and used none of "+strings.Join(a.objects, ", ")+" is not stale for it: Seed writes the same rows into every such test, and the landing's own "+s.in.Config.GateName()+" ran Seed after it (seedDropped).")
		}
	}
	if len(standIns) > 0 {
		plan.SeedStandIns = sortedKeys(standIns)
	}
	if len(dropped) > 0 {
		plan.SeedDropped = sortedKeys(dropped)
	}
}

// Select picks the tests the changes reach.
func Select(in Input) Plan {
	plan, _ := selectReached(in)
	return plan
}

// selectReached is Select, and returns too what tells, when it is asked, the
// tests any rule but the database's reached by code, in the selection or in
// its stale pass (codeReached), by "<package> <name>": the tests no stand-in
// for Seed may be. It is nil for a plan without a config or a map.
func selectReached(in Input) (Plan, func() map[string]bool) {
	plan := Plan{Module: in.Module, Changed: len(in.Changes), Notes: in.Proven.Notes()}
	for _, names := range in.Tests {
		plan.Tests += len(names)
	}
	if in.Config == nil {
		plan.Mode = ModeFull
		plan.Full = []string{"no config was given"}
		return plan, nil
	}
	if in.Map == nil {
		plan.Mode = ModeFull
		plan.Full = []string{"no map: " + in.MapProblem}
		return plan, nil
	}
	cfg := in.Config
	plan.Module, plan.MapCommit = in.Map.Module, in.Map.Commit
	read := in.read
	if read == nil {
		read = newReading(in)
	}
	plan.read = read
	s := read.selection(in)
	for at, t := range in.Map.Tests {
		if !s.held[at] {
			continue
		}
		plan.Millis += t.Millis
		switch {
		case t.Plain && t.Skipped:
			s.pick(at, "it skipped itself when it last ran, after its recording: what it executes now is not known")
		case t.Plain && !t.Passed:
			s.pick(at, "it failed when it last ran, after its recording")
		case t.Skipped:
			s.pick(at, "it skipped itself when it was recorded, so what it executes is not known")
		case !t.Passed:
			s.pick(at, "it failed when it was recorded, so what it executes is not known")
		case t.ReadsLost:
			s.pick(at, "it opened more files than the recording could follow")
		case t.ChildLost:
			s.pick(at, "a process of its test binary that it started left no coverage when it was recorded, so not all that it executes is known")
		}
	}
	for dir, names := range in.Tests {
		for _, name := range names {
			if _, recorded := s.place[dir+" "+name]; !recorded {
				const unheld = "the map does not hold it: new, or never recorded"
				s.extra[dir+" "+name] = &Pick{Package: dir, Name: name, Reason: unheld, All: []int{s.intern(unheld)}}
			}
		}
	}

	changes := append([]Change(nil), in.Changes...)
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	for _, c := range changes {
		if tool, ok := cfg.toolOf(c.Path); ok {
			if !s.pickFuncs(s.ix.packageFuncs(tool.Package), func(string) string {
				return fmt.Sprintf("executed the package %s, and %s changed: %s", tool.Package, c.Path, tool.Why)
			}) {
				plan.Unreached = append(plan.Unreached, c.Path)
			}
			continue
		}
		if build := in.BuildList; build != nil && moduleFile(c.Path) {
			// Every other rule of FullRun comes first: a go.mod under a
			// path that runs every test (a pinned tool's, built on its
			// own outside the workspace) is not narrowed by the
			// workspace's versions, here or by any later rule.
			if rule, ok := s.everyTest(c, true); ok {
				plan.Full = append(plan.Full, c.Path+" changed: "+rule.Why)
				continue
			}
			// The versions of both trees are known: the file decides
			// nothing beyond them (s.moved below), and a test that reads
			// it is picked as the reader of any file.
			if build.Problem != "" {
				plan.Full = append(plan.Full, c.Path+" changed: "+build.Problem)
			} else if !s.change(c, &plan) {
				plan.Unreached = append(plan.Unreached, c.Path)
			}
			continue
		}
		if rule, ok := s.everyTest(c, false); ok {
			plan.Full = append(plan.Full, c.Path+" changed: "+rule.Why)
			continue
		}
		if why := cfg.ProjectOf(c.Path, in.Map.Module); why != "" {
			if !s.marksAsBefore(c.Path, s.sameRuns(c)) {
				plan.Full = append(plan.Full, c.Path+" changed: "+why)
				continue
			}
		}
		if s.asBefore[c.Path] {
			s.notes = append(s.notes, c.Path+" changed, but not how its targets run (the inputs of test or lint, inputs that only grew, or a comment alone): it runs no test by itself")
		} else if s.unlisted(c.Path) {
			plan.Full = append(plan.Full, c.Path+" changed: no rule of the config says what it reaches (otherFiles: full)")
			continue
		}
		if !s.change(c, &plan) {
			plan.Unreached = append(plan.Unreached, c.Path)
		}
	}
	s.meetProtos(&plan)
	// A version that moved beside a proto file runs every test (below).
	s.compileProtos(&plan)
	if in.BuildList != nil && in.BuildList.Problem == "" {
		s.moved()
		for _, mod := range in.BuildList.Moved {
			if slices.Contains(in.BuildList.Selector, mod.Path) {
				plan.Full = append(plan.Full, "the version of "+mod.Path+" moved, and the selector itself is built with "+mod.Path+": it cannot judge a change to what it is made of")
			}
		}
		if len(in.BuildList.Moved) > 0 {
			// The link lists are of binaries built from the generated
			// code of the map's commit. Code generated anew could link a
			// moved module where no list says so.
			for _, c := range changes {
				if cfg.GeneratedFrom(c.Path) || s.sqlcSource(c.Path) {
					plan.Full = append(plan.Full, c.Path+" changed together with a version the workspace is built from: code generated from it may link a module no recording has seen")
				}
			}
		}
	}

	plan.Notes = append(plan.Notes, s.notes...)

	s.older = func() *selection { return &selection{} }
	if len(in.Since) > 0 && !s.read.undone {
		// As the change's own rules leave the files that a landing changed
		// too: a rule that asks may read one more of them first (addedHere).
		landings := maps.Clone(s.landings)
		s.older = sync.OnceValue(func() *selection { return s.readSince(changes, landings) })
		s.stale(changes, &plan)
	}
	// Seed's stand-in is chosen once every other rule has picked: one a
	// later file or the stale pass picks is no stand-in.
	s.resolveSeeds(func(at int) bool { return s.codeReached[at] || s.older().codeReached[at] }, &plan)
	s.seedAnswers(&plan)
	s.relink(&plan)

	full := len(plan.Full) > 0
	if full && in.Carries {
		// Every test is recorded: none is carried. What a type table says
		// of an initialiser differs then (resolver), so nothing is shared.
		in.Carries, in.read = false, nil
		return selectReached(in)
	}
	for at, p := range s.picks {
		t := in.Map.Tests[at]
		p.Package, p.Name, p.Millis = t.Package, t.Name, t.Millis
		plan.Picks = append(plan.Picks, *p)
		plan.PickedMillis += t.Millis
	}
	for _, p := range s.extra {
		plan.Picks = append(plan.Picks, *p)
	}
	if len(plan.Picks) > 0 {
		plan.PickReasons = s.texts
	}
	sort.Slice(plan.Picks, func(i, j int) bool {
		if plan.Picks[i].Package != plan.Picks[j].Package {
			return plan.Picks[i].Package < plan.Picks[j].Package
		}
		return plan.Picks[i].Name < plan.Picks[j].Name
	})
	plan.Mode = ModePicked
	if len(plan.Picks) == 0 {
		plan.Mode = ModeEmpty
	}
	if full {
		// Every test runs; what the other rules picked is kept, for the
		// recording of every test to be held against.
		plan.Stead()
		plan.Mode = ModeFull
	}
	return plan, func() map[string]bool {
		reached := map[string]bool{}
		for _, set := range []map[int]bool{s.codeReached, s.older().codeReached} {
			for at := range set {
				reached[in.Map.Tests[at].ID()] = true
			}
		}
		return reached
	}
}

// stale picks the tests whose record is older than the code they now run:
// those the files of Input.Since reach by the rules of a change (FullRun,
// Tooling and the module files left out: they decide how every test runs,
// not what one executes). A file of the change among them is judged from
// the map's commit already, what landed in it with the change, unless the
// change was judged by what it did to the file alone (landedOf, readKeyReach), or took
// something of the file back (takenBack): then the file reaches them by what
// landed in it, from the map's commit to the change's base, but one that is
// back as a whole reaches none (stillLanded). All of them are
// picked where the change takes something back of a file that is no test file
// (takesBack), and those that the code of the files left out else reaches
// are among them then. Else such a test is picked for that only where a file
// of the change says what no record can answer: a migration, a fixture or
// the roles (dbKind), which reach a test by what its record says it used of
// its database, where the test's code can come to a use of what the file
// touches now or to code that the change changes too, or does not say whether
// it can (olduse.go; but at the level stale=came), a file of the task runner whose
// targets run as before (asBefore; one that is not the module's own, where a
// recorded test opened it; toldSince asks the other files a test opened), where
// the test's code may open it (inputuse.go), or a
// data file that a test file of the test's package embeds (pickTestEmbedded),
// which reach a test by what its record says it opened, or a file in or under a
// package that came after the map's commit, which no record knows: one that no
// recorded test of another package links and of which the repository held no Go
// file that the tests are built with but test files at the map's commit
// (heldGo), and holds one now; and a keyed file of which such a
// package, or a function that a landing added to another, names a changed
// key (namedSince), for the tests that may run that code (mayRun), or of which a key came or went, or which a landing changed
// too, for the tests that read it and may ask for that (keysSince; but at the level stale=came). A file of the
// change that picks one is reached. Which records are old is judged at every rule's
// widest level. For any other file of the change an older record is trusted
// as it stands: its test runs where the record reaches the file by the rules
// of a change, as every test does, and that its binary links the file's
// package picks it no more (in a large workspace an end-to-end binary links
// nearly every package). What such a record misses is named after the
// landing: a recording of every test after every push to the trunk, held
// against what the gate selected (testimpact backstop -selections), names a
// failed test the selection left out.
//
// The members of a type that went with the change (GoChange.Gone) are
// followed by name to these tests, and to no other: whether one can have
// held a value of the type, an old record does not say. So are the
// declarations that the change changed since its base (changedSince).
//
// Which records are old is read only where one of these rules asks for it
// (selection.older).
func (s *selection) stale(changes []Change, plan *Plan) {
	came := s.cameSince()
	s.staleDropped = map[int]bool{}
	// What follows repeats what the stale pass picked: whether a rule other
	// than the database's picked a test there is in its own record
	// (codeReached), so these picks are none such here.
	s.inDB = true
	defer func() { s.inDB = false }()
	reached := map[string]bool{}
	// pickStale picks the test at place at and, the first time it does,
	// keeps with the pick every reason the files since the map's commit
	// gave it (Pick.Stale): those reasons do not change from one pick to
	// the next.
	merged := map[int]bool{}
	pickStale := func(at int, reason string) bool {
		if !s.pick(at, reason) {
			return false
		}
		if !merged[at] {
			merged[at] = true
			p, old := s.picks[at], s.older()
			for _, inner := range old.picks[at].All {
				p.Stale = append(p.Stale, s.intern(old.texts[inner]))
			}
		}
		return true
	}
	stale := sync.OnceValue(func() []int { return slices.Sorted(maps.Keys(s.older().picks)) })
	// pickOlder picks, for a changed file, those of the tests with an older
	// record of which does says what the change does that no record can answer.
	// Where it says so of no recorded test at all, nothing is read.
	pickOlder := func(file string, does func(at int) string) {
		if !s.anyHeld(func(at int) bool { return does(at) != "" }) {
			return
		}
		old := s.older()
		for _, at := range stale() {
			if does := does(at); does != "" {
				reached[file] = pickStale(at, "its record is older than the code it runs ("+old.picks[at].Reason+", since the map's commit), and the change "+does) || reached[file]
			}
		}
		// The tests a stand-in answered for in the stale pass, which it would
		// have picked otherwise: those this rule would then have picked here
		// are the ones the stand-in answered for in this plan, but for those
		// it picks (Plan.SeedDropped).
		for at := range old.dropped {
			if does(at) != "" {
				s.staleDropped[at] = true
			}
		}
	}
	// ask is pickOlder for a file that the change touches and the tests that of
	// takes; why says what of the file no record can answer.
	ask := func(file, why string, of func(at int) bool) {
		does := "touches " + file + why
		pickOlder(file, func(at int) string {
			if !of(at) {
				return ""
			}
			return does
		})
	}
	for _, c := range changes {
		if s.takesBack(c) {
			// An older record says what the test executed before the landing
			// that is taken back, and not whether it comes to that by now.
			does := "takes back " + s.takenBack(c.Path)
			pickOlder(c.Path, func(int) string { return does })
			continue
		}
		if s.in.Config.dbKind(c.Path) != "" && s.narrowed(RuleStale, levelCame) {
			// At the level stale=came an older record is trusted for a
			// migration, a fixture or the roles as for any other file that
			// lies in no package that came after the map's commit.
			continue
		}
		if s.in.Config.dbKind(c.Path) != "" {
			// A migration or a fixture reaches a test by what its record
			// says it used of its database (dbuse.go), and lies in no
			// package. What the test may use now its code says (olduse.go).
			pickOlder(c.Path, func(at int) string {
				now := s.usesNow(c)[at]
				if now == "" {
					return ""
				}
				return "touches " + c.Path + ", which reaches a test by what its record says it used of its database, and " + now
			})
			continue
		}
		if s.asBefore[c.Path] && (len(s.ix.readers[c.Path]) > 0 || s.in.Config.ProjectOf(c.Path, s.in.Map.Module) != "") {
			// A file of the task runner that runs no test by itself, for the
			// targets run as before, reaches the tests that opened it, and
			// an older record does not say what the test opens now. At
			// stale=came too: any other change of the file runs every test.
			// But nx.json, and the file of a project the module is none of,
			// are of every module: where no recorded test of this one opened
			// the file, an older record is trusted as for any other.
			// What the test may open now its code says (inputuse.go).
			pickOlder(c.Path, func(at int) string {
				now := s.opensNow(c.Path)[at]
				if now == "" {
					return ""
				}
				return "touches " + c.Path + ", which reaches a test by what its record says it opened, and " + now
			})
			continue
		}
		// A file in or under a package that came after the map's commit is
		// code no record knows: only a test whose code changed since can run
		// it. A package the map knows is answered by the records themselves.
		for dir := path.Dir(c.Path); dir != "." && dir != "/"; dir = path.Dir(dir) {
			if came[dir] {
				ask(c.Path, " in "+dir+", a package that came after the map's commit", func(at int) bool { return !s.foreignTestFile(c.Path, at) })
				break
			}
		}
		// So may such a package, or a function that landed since, ask for a
		// changed key of a keyed file, in a test that may run its code: as far
		// as is known, for nothing says what a program holds that it starts since.
		if asks := once(s, "asked for since", c, func() []landedAsk { return s.namedSince(c.Path, came) }); len(asks) > 0 {
			pickOlder(c.Path, func(at int) string {
				for _, landed := range asks {
					if s.mayRun(at, landed.in) {
						return "touches " + c.Path + ", " + landed.why
					}
				}
				if now := s.startsNow(at); now != "" {
					return "touches " + c.Path + ", " + asks[0].why + ", and " + now
				}
				return ""
			})
		}
		// Which test asks for a key is read off what its record says it
		// executed, as what a test uses of its database is: at the same
		// level an older record is trusted for a key that came or went.
		if !s.narrowed(RuleStale, levelCame) {
			asks, what := s.keysSince(c.Path), "came or went"
			if len(asks) > 0 && !s.keysMoved(c.Path) {
				what = "changed its value"
			}
			for _, why := range slices.Compact(slices.Sorted(maps.Values(asks))) {
				ask(c.Path, ", which it read and of which a key "+what+": "+why, func(at int) bool { return asks[at] == why })
			}
		}
		// So is which part of a proto file a test meets (meetProtos). Where each
		// of the tests that are asked runs in any case, nothing is read.
		if left := s.protoLeft[c.Path]; !s.narrowed(RuleStale, levelCame) {
			ask(c.Path, ", in a part that the record does not show its test to meet: the test may come to that through a function its record does not hold", func(at int) bool { return left[at] != "" && s.picks[at] == nil })
		}
	}
	// A data file that a test file embeds reaches the tests of the package that
	// name the variable (pickTestEmbedded), and those that opened it, and an older
	// record does not say what its test opens now. At stale=came too: where names
	// do not tell who reads the variable, every test of the package runs. One file
	// stands for all of the package.
	for _, dir := range slices.Sorted(maps.Keys(s.testData)) {
		ask(s.testData[dir], ", which reaches a test by what its record says it opened", func(at int) bool { return s.in.Map.Tests[at].Package == dir })
	}
	// Which code can have held a value of a type that went, and calls
	// another type's method now, a record says that is no older than that
	// code (GoChange.Gone). A test with an old one is reached by the name,
	// as it is by that of a declaration that a landing brought. Nor does an old
	// one say whether its test lists the methods of a type by now, or renders a
	// template: a type that gained a method reaches it by its name, as any
	// changed type does (gained).
	if named := append(s.changedSince(changes), s.gone...); len(named)+len(s.gainers) > 0 && len(stale()) > 0 {
		s.only = s.older().picks
		for _, n := range named {
			reached[n.file] = s.users(n.dir, n.pkg, n.names, n.members, n.file) || reached[n.file]
		}
		for _, n := range s.gainers {
			reached[n.file] = s.users(n.dir, n.pkg, n.names, nil, n.file+" (a new method, which a test whose record is older than its code may see by now)") || reached[n.file]
		}
		s.only = nil
	}
	unreached := plan.Unreached[:0]
	for _, file := range plan.Unreached {
		if !reached[file] {
			unreached = append(unreached, file)
		}
	}
	plan.Unreached = unreached
}

// anyHeld reports whether of takes a recorded test that the tree under test
// still has.
func (s *selection) anyHeld(of func(at int) bool) bool {
	for at, held := range s.held {
		if held && of(at) {
			return true
		}
	}
	return false
}

// cameSince returns the directories of the Go packages that came after the
// map's commit: a Go file that is no test file was added to the directory
// since, or edited so that a build of the tests takes it, the map knows no test
// of another package that links it, and the repository held no such file of it
// at the map's commit that a build of the tests takes (heldGo). That the map does not know a package says nothing of
// when it came: the map's packages are those the module's tests build with,
// and a package of the repository that no test of the module builds with, as
// an application package beside a library module, is one the map does not know
// however long it stood. Nor does a package come with a test file: it is in no
// binary but its own package's, so a directory of test files alone is no code
// that a recorded test may run now. One that the map knows by its own tests
// alone comes with its first other file. They are read once for a plan.
func (s *selection) cameSince() map[string]bool {
	if s.read.came != nil {
		return s.read.came
	}
	came := map[string]bool{}
	for _, c := range s.in.Since {
		dir := path.Dir(c.Path)
		if c.Status == 'D' || !strings.HasSuffix(c.Path, ".go") || packageTestFile(c.Path) || came[dir] || s.linkedByOthers(dir) {
			continue
		}
		// An edit brings a package where a build takes the file since, which none did.
		if (c.Status == 'A' || s.in.Config.somePass(c.Path, s.before(c.Path))) && !s.heldGo(dir) {
			came[dir] = true
		}
	}
	s.read.came = came
	return came
}

// selectSince makes the selection of the stale pass: what the files since
// the map's commit reach, by the rules of a change. It is the same at every
// level of the plan (readSince).
func (s *selection) selectSince(changes []Change, landings map[string]*landing) *selection {
	touched := map[string]bool{}
	for _, c := range changes {
		touched[c.Path] = true
	}
	old := s.read.selection(s.in)
	old.landings, old.sinceBase = landings, true
	// A record is older than its code by the function, as before: which
	// tests the landings since the map reach is not narrowed by blocks, nor
	// by levels.
	old.in.Blocks = false
	old.in.Levels = Levels{}
	since := s.stillLanded()
	sort.Slice(since, func(i, j int) bool { return since[i].Path < since[j].Path })
	var scratch Plan
	back := slices.ContainsFunc(changes, s.takesBack)
	for _, c := range since {
		if touched[c.Path] && landings[c.Path] == nil && s.takenBack(c.Path) == "" && (!s.twice[c.Path] || s.keyedEntry(c.Path) == nil) {
			// The change's own file, judged from the map's commit already,
			// what landed in it with the change. One the change judged by
			// what it did to it alone (landedOf, readKeyReach) is judged
			// here by what landed in it.
			continue
		}
		if tool, ok := s.in.Config.toolOf(c.Path); ok {
			old.pickFuncs(s.ix.packageFuncs(tool.Package), func(string) string { return "executed the package " + tool.Package + ", and " + c.Path + " changed" })
			continue
		}
		if !back && s.forEveryTest(c.Path) {
			continue
		}
		full := len(scratch.Full)
		old.change(c, &scratch)
		if s.in.Config.dbKind(c.Path) != "" && len(scratch.Full) > full {
			// A migration or a fixture that changes how every test runs
			// (dbuse.go): every record is older than it.
			for at := range s.in.Map.Tests {
				old.pick(at, scratch.Full[len(scratch.Full)-1])
			}
		}
	}
	// Seed's stand-in of the landings since the map is chosen once their
	// every other rule, and the change's, has picked.
	old.resolveSeeds(func(at int) bool { return s.codeReached[at] || old.codeReached[at] }, &scratch)
	return old
}

// linkedByOthers reports whether a recorded test of another package than the
// one in dir links it.
func (s *selection) linkedByOthers(dir string) bool {
	return slices.ContainsFunc(s.ix.linkers[dir], func(at int) bool { return s.in.Map.Tests[at].Package != dir })
}

// heldGo reports whether the map's commit has a Go file, test files left
// out, directly in dir (Source.Old): one the tree under test still has, or
// one a change since the map's commit (Input.Since, Input.Changes) removed.
// A file either marks as added since the map's commit is not read, as the
// map's commit has none such: for a package whose every file came, nothing
// is. A directory that held only test files at the map's commit, or beside
// them only files that no build of the tests takes (Config.somePass), as a
// program that generates code, held no package another could import, and
// held no Go file here.
func (s *selection) heldGo(dir string) bool {
	added := map[string]bool{}
	files := slices.Clone(s.in.Source.GoFiles(dir))
	for _, list := range [][]Change{s.in.Since, s.in.Changes} {
		for _, c := range list {
			if path.Dir(c.Path) != dir {
				continue
			}
			if c.Status == 'A' {
				added[c.Path] = true
			}
			files = append(files, c.Path)
		}
	}
	slices.Sort(files)
	for _, file := range slices.Compact(files) {
		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") || added[file] {
			continue
		}
		if src := s.in.Source.Old(file); src != nil && s.in.Config.somePass(file, src) {
			return true
		}
	}
	return false
}

// foreignTestFile reports whether file is a test file that the binary of
// the recorded test at place at cannot hold and that the test does not read
// as a file: a _test.go file of another package than the test's own. The go
// command compiles a test file into the test binary of its own package and
// into no other binary, so whatever the test executes now, in code its
// record is too old to know, none of it lies in that file. A test whose
// record opened a Go file, or the directory the file stands in or one above
// it, reads sources as data and is not answered for here: it stays a test
// the file may reach.
func (s *selection) foreignTestFile(file string, at int) bool {
	t := s.in.Map.Tests[at]
	if !strings.HasSuffix(file, "_test.go") || path.Dir(file) == t.Package {
		return false
	}
	for _, read := range t.Read {
		if strings.HasSuffix(read, ".go") || (strings.HasSuffix(read, "/") && strings.HasPrefix(file, read)) {
			return false
		}
	}
	return true
}

// Stead turns the plan into one of every test and keeps what it picked as
// the plan it took the place of.
func (p *Plan) Stead() {
	instead := &Instead{Since: p.MapCommit, Mode: p.Mode, SeedStandIns: p.SeedStandIns, SeedDropped: p.SeedDropped}
	for _, pick := range p.Picks {
		instead.Picks = append(instead.Picks, pick.Package+" "+pick.Name)
	}
	p.Mode, p.Picks, p.PickedMillis, p.Instead, p.PickReasons = ModeFull, nil, 0, instead, nil
	p.SeedStandIns, p.SeedDropped = nil, nil
}

// packageTestFile reports whether the go command builds file into the test
// binary of its package: a file named *_test.go in no directory it leaves
// out, testdata and those whose name starts with "." or "_", and not itself
// so named (go help packages, go help test).
func packageTestFile(file string) bool {
	return strings.HasSuffix(file, "_test.go") && !unbuilt(file)
}

// unbuilt reports whether the go command builds file into no package: one in a
// directory testdata, or named, or in a directory named, with a leading "." or
// "_" (go help packages). Its use only what reads it as text knows.
func unbuilt(file string) bool {
	return slices.ContainsFunc(strings.Split(file, "/"), func(part string) bool {
		return part == "testdata" || strings.HasPrefix(part, ".") || strings.HasPrefix(part, "_")
	})
}

// PackageTestFile reports whether the go command builds file into the test
// binary of its package, by the file's path alone.
func PackageTestFile(file string) bool { return packageTestFile(file) }

// pick selects the recorded test at place at, if the tree under test still
// has it, and reports whether it does. While a narrower level withholds a
// pick (withhold) it selects nothing and reports false, and the test still
// counts as reached by code.
func (s *selection) pick(at int, reason string) bool {
	if !s.held[at] || s.only != nil && s.only[at] == nil {
		return false
	}
	if s.within != nil && !s.reads(at) {
		return false
	}
	if !s.inDB {
		s.codeReached[at] = true
	}
	if s.withholding {
		return false
	}
	if s.reasons[at] == nil {
		s.reasons[at] = map[string]bool{}
	}
	if s.reasons[at][reason] {
		return true
	}
	s.reasons[at][reason] = true
	if p, ok := s.picks[at]; ok {
		p.More++
		p.All = append(p.All, s.intern(reason))
		return true
	}
	s.picks[at] = &Pick{Reason: reason, All: []int{s.intern(reason)}}
	return true
}

// intern returns the place of a reason in the selection's reasons, adding
// it at its first use.
func (s *selection) intern(reason string) int {
	if at, ok := s.interned[reason]; ok {
		return at
	}
	if s.interned == nil {
		s.interned = map[string]int{}
	}
	s.interned[reason] = len(s.texts)
	s.texts = append(s.texts, reason)
	return len(s.texts) - 1
}

// pickFuncs selects the tests that executed one of the functions; reason
// words it for the function's key. It reports whether any test was picked.
func (s *selection) pickFuncs(funcs []int, reason func(key string) string) bool {
	picked := false
	for _, f := range funcs {
		tests := s.ix.byFunc[f]
		if len(tests) == 0 {
			continue
		}
		why := reason(s.in.Map.Funcs[f])
		for _, at := range tests {
			picked = s.pick(at, why) || picked
		}
	}
	return picked
}

// pickKey is pickFuncs for one function by its key. A function that a test
// executes only sometimes reaches every test that executed its package;
// at the level sometimes=function, only the tests that executed it.
func (s *selection) pickKey(key, reason string) bool {
	return s.pickKeyAs(key, reason, show(key)+" changed, which a test executes in one run and not in another")
}

// pickKeyAs is pickKey where what reaches the function is not that it
// changed: spread words, after "executed the package <dir>, and ", why a
// function executed only sometimes reaches its package. It picks what
// pickKey picks.
func (s *selection) pickKeyAs(key, reason, spread string) bool {
	at, ok := s.ix.place[key]
	if !ok {
		return false
	}
	picked := s.pickFuncs([]int{at}, func(string) string { return reason })
	if s.ix.sometimes[at] {
		file, _ := splitKey(key)
		dir := path.Dir(file)
		spread := func() bool {
			why, any := "executed the package "+dir+", and "+spread, false
			for _, at := range s.ix.testsOf(dir) {
				any = s.pick(at, why) || any
			}
			return any
		}
		if s.narrowed(RuleSometimes, levelFunction) {
			s.withhold(spread)
		} else {
			picked = spread() || picked
		}
	}
	return picked
}

// narrowed reports whether a rule is at a narrower level, except while
// what the widest levels pick is withheld (withhold): every rule is then at
// its widest.
func (s *selection) narrowed(rule RuleID, level string) bool {
	return !s.withholding && s.in.Levels.at(rule, level)
}

// withhold runs what a rule's widest level picks where a narrower level
// leaves it out: it picks nothing and reaches nothing, and each test it
// would have picked still counts as reached by code (codeReached). So Seed's
// stand-in, and what the stale pass judges old, are those of the widest
// levels: a narrower level leaves tests out, and never makes another test
// a stand-in. What widest returns is ignored.
func (s *selection) withhold(widest func() bool) {
	was := s.withholding
	s.withholding = true
	widest()
	s.withholding = was
}

// pickPackage selects every test of the tree under test in a package.
func (s *selection) pickPackage(dir, reason string) bool {
	picked := false
	for at, t := range s.in.Map.Tests {
		if t.Package == dir {
			picked = s.pick(at, reason) || picked
		}
	}
	// Tests the map does not hold are picked already (extra).
	return picked || s.within == nil && len(s.in.Tests[dir]) > 0
}

// unlisted reports whether a changed file runs every test because no rule
// of the config says what it reaches (OtherFilesFull): it is no Go file
// and no module's go.mod or go.sum, lies outside the planned module, and
// is no quiet file, no file of typed queries or of their generator
// (sqlcListed), no proto file code is generated from (ProtoSource), no
// project file, no file of the database in a map that holds a catalog to
// judge it by or says that no test held one (Map.unused), no file a package
// embeds, and none that a rule marked Once lists and another run of the change
// answers for (Config.Spared).
// The callers read the tools and the rules of every test before. A script
// a test opens may still decide how every test runs, so a reader does not
// answer for it.
func (s *selection) unlisted(file string) bool {
	cfg := s.in.Config
	if !cfg.otherFilesFull() || strings.HasSuffix(file, ".go") || moduleFile(file) || strings.HasPrefix(file, s.in.Map.Module+"/") {
		return false
	}
	if anyMatches(cfg.Quiet, file) || cfg.queryFile(file) || cfg.ProtoSource(file) || cfg.IsProjectFile(file) {
		return false
	}
	if cfg.Spared(s.in.Proven, file) || cfg.gateAlone(file, true) {
		// A rule of every test lists it, and everyTest left it out.
		return false
	}
	if _, ok := cfg.sqlcConfig(file); ok || s.sqlcListed(file) {
		return false
	}
	if name := cfg.dbOf(file); cfg.dbKind(file) != "" && (s.in.Map.catalogOf(name) != nil || s.in.Map.unused(cfg, name)) {
		return false
	}
	if len(s.ix.embeds(file)) > 0 {
		return false
	}
	for in := path.Dir(file); in != "." && in != "/"; in = path.Dir(in) {
		if len(s.ix.embedders[in]) > 0 {
			return false
		}
	}
	return true
}

// change applies the rules to one changed file and reports whether it
// reached a test.
func (s *selection) change(c Change, plan *Plan) bool {
	c = s.asSince(c)
	reached := false
	for _, at := range s.ix.readers[c.Path] {
		reached = s.pick(at, s.ix.opened(at, c.Path)+", which changed") || reached
	}
	if s.asBefore[c.Path] {
		reached = s.toldSince(c) || reached
	}
	if c.Status != 'M' {
		// A test that listed a directory finds what was added to it or
		// under it: the nearest directory a test opened answers for a new
		// one below it, which no recording can have seen.
		for dir := path.Dir(c.Path); dir != "." && dir != "/"; dir = path.Dir(dir) {
			readers := s.ix.readers[dir+"/"]
			for _, at := range readers {
				reached = s.pick(at, s.ix.opened(at, dir+"/")+", under which "+c.Path+" was added or removed") || reached
			}
			if len(readers) > 0 {
				break
			}
		}
	}

	s.inDB = true
	dbReached, handled := s.dbChange(c, plan)
	s.inDB = false
	reached = reached || dbReached
	// What sqlc generates from the file (sqlc.go), a migration that is
	// also a schema file of the typed queries among them: the database's
	// rules do not judge generated code.
	reached = s.typedQueries(c, plan) || reached
	if handled {
		// A migration, a fixture or the roles, in a map whose tests make
		// their databases from the files, or whose filesMap is exclusive:
		// the database's rules stand for the file's every reach.
		return reached
	}

	dir := path.Dir(c.Path)
	inModule := strings.HasPrefix(c.Path, s.in.Map.Module+"/")
	// judged is set where the rule of the file's kind knows whom it reaches,
	// and that may be nobody.
	judged := false
	switch {
	case strings.HasSuffix(c.Path, "_test.go"):
		if inModule {
			reached = s.testFile(c) || reached
		}
		reached = s.listImports(c) || reached
	case strings.HasSuffix(c.Path, ".go"):
		reached = s.goFile(c) || reached
		reached = s.startOrder(c) || reached
		reached = s.listImports(c) || reached
		reached = s.sharedFile(c) || reached
	case s.in.Config.ProtoSource(c.Path):
		var picked bool
		picked, judged = s.protoFile(c, plan)
		reached = picked || reached
	}

	// A package may embed any file, a Go file among them. The tests that
	// can read it are those that executed a reader of the variable that
	// takes it, where the package's source shows them (pickEmbedded).
	for _, embedder := range s.ix.embeds(c.Path) {
		reached = s.pickEmbedded(embedder, c, "executed the package "+embedder+", one of whose //go:embed patterns takes "+c.Path+", which changed") || reached
	}
	// The nearest directory a package embeds from answers for a new one
	// below it: an embed pattern takes whole trees.
	for in := dir; in != "." && in != "/"; in = path.Dir(in) {
		embedders := s.ix.embedders[in]
		for _, embedder := range embedders {
			// A Go file of the embedding package itself is its code, not
			// what it embeds, unless the map lists it as embedded.
			if strings.HasSuffix(c.Path, ".go") && in == embedder && !slices.Contains(s.in.Map.Packages[embedder].Embeds, c.Path) {
				continue
			}
			reached = s.pickEmbedded(embedder, c, "executed the package "+embedder+", which embeds from "+in+"/, under which "+c.Path+" changed") || reached
		}
		if len(embedders) > 0 {
			break
		}
	}
	// A project file of the module, or under a rule of every test, gets here
	// only where its targets run as before (asBefore), where another run of the
	// change answers for it (Input.Proven), or where the gate alone reads it
	// (Rule.GateOnly). Outside testdata it is the task runner's and no test
	// data: it reaches the tests that opened it alone.
	projectFile := s.in.Config.IsProjectFile(c.Path) && !inTestdata(c.Path)
	if !strings.HasSuffix(c.Path, ".go") && inModule && !reached && !judged && !s.in.Map.Imported && !moduleFile(c.Path) && !projectFile {
		// A file under a test package that no recorded test opened: test
		// data the recording could not attribute, or new. Not for an
		// imported map (Map.Imported): its tests' own files are not Go's
		// to follow, and whoever runs those tests answers for them.
		if pkg, ok := s.testPackageOf(dir); ok {
			reached = s.pickPackage(pkg, c.Path+" under its package changed, and no recorded test opened it") || reached
		}
	}
	return reached
}

// commentsOnly reports whether a changed file is a Go file of a package
// whose two versions differ in comments and spacing alone (CommentsOnly):
// the go command builds the same code from both, so a rule of every test
// (Config.FullRun), which stands for what the file's code decides, does
// not take it. It is judged as any file is: it reaches the tests that
// opened it, and the packages that embed it. A test file is left out, for
// the go command reads the output comment of an example as the test's
// assertion; and so is a file the go command builds into no package (in
// testdata, or named, or in a directory named, with a leading "." or
// "_"), whose use only what reads it as text knows. A file a landing changed
// too has to be only comments apart from the change's base as well: code
// that the change takes back to the text of the map's commit is code it
// changed, and a test the landing edited with it may now fail.
func (s *selection) commentsOnly(c Change) bool {
	if c.Status != 'M' || !strings.HasSuffix(c.Path, ".go") || strings.HasSuffix(c.Path, "_test.go") || unbuilt(c.Path) {
		return false
	}
	updated := s.in.Source.New(c.Path)
	if s.twice[c.Path] && !CommentsOnly(s.in.Source.(BaseSource).Base(c.Path), updated) {
		return false
	}
	return CommentsOnly(s.in.Source.Old(c.Path), updated)
}

// testPackageOf returns the nearest directory at or above dir, inside the
// module, that holds tests.
func (s *selection) testPackageOf(dir string) (string, bool) {
	for d := dir; d != "." && d != "/" && strings.HasPrefix(d+"/", s.in.Map.Module+"/"); d = path.Dir(d) {
		if len(s.in.Tests[d]) > 0 {
			return d, true
		}
	}
	return "", false
}

// testFile: a changed test file of the module. Where only test functions
// changed, those tests run, and those that start one of them in a child
// process (startsTests). Anything else in the file (a helper, TestMain,
// a declaration, an import that came or went, the package clause, a
// directive) reaches the tests that name a changed declaration, directly or
// through the package's other test-file declarations, where the package's
// test files show them (testrefs.go), and every test of its package where
// they do not. An example whose output comment changed what go test checks
// of it runs too, though comments are no code otherwise (changedChecks). A
// file that a landing changed too is held against the change's base as well:
// what the change took back of it is as the map's commit has it.
func (s *selection) testFile(c Change) bool {
	if once(s, "in no test binary", c, func() bool { return s.inNoTestBinary(c) }) {
		s.notes = append(s.notes, c.Path+" changed, and no pass of the tests builds it, before the change or after it, for its build line or the system in its name: its code is in no test binary, and reaches no test")
		return s.vetsUnbuilt(c)
	}
	change, _ := s.changeOf(c, false)
	reached := s.testFileCode(c, change, false)
	if s.againstBase(c.Path) {
		status := once(s, "status since the base", c, func() byte { return became(s.from(c.Path, true), s.in.Source.New(c.Path)) })
		reached = s.testFileCode(Change{Path: c.Path, Status: status}, s.ownChange(c.Path, nil), true) || reached
	}
	for _, name := range once(s, "checks", c, func() []string { return s.changedChecks(c) }) {
		reached = s.pickTest(path.Dir(c.Path), name, "the output its example checks changed in "+c.Path) || reached
	}
	return reached
}

// inNoTestBinary reports whether no build of the tests holds a changed test
// file (Config.someBuild), as any of the trees it is held against has it or as the
// tree under test does: nothing in it can run in a test, or change what another
// file of its package means. Where the config counts every test file, whatever its
// build constraint (AllConstraints), some run may build it.
func (s *selection) inNoTestBinary(c Change) bool {
	updated := s.judged(c.Path)
	if s.in.Config.AllConstraints() || updated == nil && c.Status != 'D' {
		return false
	}
	versions := slices.DeleteFunc(append(s.former(c.Path), updated), func(src []byte) bool { return src == nil })
	return len(versions) > 0 && !slices.ContainsFunc(versions, func(src []byte) bool { return s.in.Config.someBuild(c.Path, src) })
}

// vetsUnbuilt picks the cheapest test of the package of a changed test file that
// no build of the tests holds, where go vet may refuse the file (vetMayRefuse).
func (s *selection) vetsUnbuilt(c Change) bool {
	if !vetMayRefuse(s.judged(c.Path)) {
		return false
	}
	at := s.cheapest(s.testsIn(path.Dir(c.Path)))
	return at >= 0 && s.pick(at, "go vet, which go test runs on a package, may refuse "+c.Path+" for a comment, though no pass of the tests builds it, and no test of the package runs then: the cheapest")
}

// changedChecks returns the examples of a changed test file whose output,
// as go test checks it (exampleChecks), differs from the map's commit:
// those go test runs in the tree under test and ran with another output or
// did not run. One whose output comment went is no test any more, and has
// nothing to run. Where a landing changed the file too, what the change did
// to it counts: an output the change left as the base has it is the
// landing's alone, and one it took back is not.
func (s *selection) changedChecks(c Change) []string {
	versions := s.former(c.Path)
	was := exampleChecks(versions[len(versions)-1])
	var names []string
	for name, check := range exampleChecks(s.judged(c.Path)) {
		if old, ok := was[name]; !ok || old != check {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// testFileCode: the code of a changed test file (testFile), which differs in
// change from the map's commit's version or, with base set, from the one of the
// change's base.
func (s *selection) testFileCode(c Change, change GoChange, base bool) bool {
	dir := path.Dir(c.Path)
	head := once(s, fromBase("head", base), c, func() bool { return s.headChanged(c.Path, base) })
	if change.Empty() && !head {
		return false
	}
	onlyTests := !head && !change.File && len(change.Names)+len(change.Members)+len(change.Vars)+len(change.Imports) == 0 && !once(s, "starts tests", Change{Path: dir}, func() bool { return s.startsTests(dir) })
	held := once(s, "functions", c, func() []string { return ParseFuncs(s.judged(c.Path)).Names() })
	var changed []string
	for _, fn := range append(append([]string(nil), change.Funcs...), change.Added...) {
		switch {
		case !isTestName(fn):
			onlyTests = false
		case contains(held, fn):
			changed = append(changed, fn)
		}
		// A test function the new tree no longer has is gone, not changed.
	}
	if !onlyTests {
		reached, why := s.testFileDecls(c, dir, base)
		if why == "" && once(s, "takes a name", c, func() bool { return s.takesName(c, dir) }) {
			why = "an import of it takes a name that the package declared, and what kept its text may read the import now"
		}
		if why == "" {
			return reached
		}
		return s.pickPackage(dir, "the test file "+c.Path+" of its package changed outside its test functions: "+why)
	}
	reached := false
	for _, name := range changed {
		reached = s.pickTest(dir, name, "its test function changed in "+c.Path) || reached
	}
	return reached
}

// startsTests reports whether a test file of the package in dir holds the
// flag by which a test may start another one, in a child process: what
// changed in a test's own function reaches the one that starts it then.
func (s *selection) startsTests(dir string) bool {
	return slices.ContainsFunc(s.in.Source.TestFiles(dir), func(file string) bool {
		return bytes.Contains(s.in.Source.New(file), []byte(startFlag))
	})
}

// takesName reports whether an import that came to a changed test file takes
// a name that the file held and its package declared at the map's commit
// (importTakes).
func (s *selection) takesName(c Change, dir string) bool {
	was, had := readGo(s.in.Source.Old(c.Path), nil)
	is, has := readGo(s.judged(c.Path), nil)
	return had && has && slices.ContainsFunc(is.imports, func(spec string) bool {
		return !slices.Contains(was.imports, spec) && importTakes(spec, was, s.resolver(dir, true), s.resolver(dir, false))
	})
}

// headChanged reports whether the change took an import from a test file, or
// moved the file to the other of its directory's two packages, its own and
// the external test package. The test binary may link less then, and its
// packages may start in another order: that reaches tests the file does not
// hold, though nothing but test functions changed with it, or nothing at all
// (changedTestDecls judges it). What the base of the change has already is of
// the landing that wrote it, as for the file's code (goChange), and the
// stale pass counts it. With base set, the file is compared from there.
func (s *selection) headChanged(file string, base bool) bool {
	old, updated := s.from(file, base), s.judged(file)
	landed := old
	if l := s.landedOf(file); l != nil && !s.sinceBase {
		landed = l.src
	}
	if clause := clauseOf(updated); !bytes.Equal(clauseOf(old), clause) && !bytes.Equal(clauseOf(landed), clause) {
		return true
	}
	before, _ := importSpecs(old)
	held, _ := importSpecs(landed)
	after, _ := importSpecs(updated)
	return slices.ContainsFunc(before, func(spec importSpec) bool {
		return importsPath(held, spec.path) && !importsPath(after, spec.path)
	})
}

// pickTest selects one test of the tree under test by package and name. A
// test the map does not hold is picked already.
func (s *selection) pickTest(dir, name, reason string) bool {
	if at, ok := s.place[dir+" "+name]; ok {
		return s.pick(at, reason)
	}
	return s.head[dir+" "+name]
}

// pickLinks selects every test whose binary links the package in dir: what
// runs when a process starts (an init function, a variable's initialiser)
// runs in all of them, whatever each executes after.
func (s *selection) pickLinks(dir, reason string) bool {
	picked := false
	for _, at := range s.ix.linkers[dir] {
		picked = s.pick(at, reason) || picked
	}
	return picked
}

// pickStart is the startup rule: pickLinks at its widest level. At the
// level startup=probe, the cheapest test of each binary that links the
// package answers for every test of it (pickCheapest): what runs when the
// binary starts runs in each of its tests alike; the others are withheld.
func (s *selection) pickStart(dir, reason string) bool {
	if s.narrowed(RuleStartup, levelProbe) {
		s.withhold(func() bool { return s.pickLinks(dir, reason) })
		return s.pickCheapest(dir, reason+": the cheapest test of its binary, for what runs when the binary starts runs in every test of it alike"+levelTag(RuleStartup, levelProbe))
	}
	return s.pickLinks(dir, reason)
}

// pickInitialisers is the startup rule for changed initialisers of
// package-level variables that call or receive (GoChange.Live, Uses.Live):
// where one is not pure in a version (impure says why), every test whose
// binary links the package in dir (pickStart); where each is pure, one test
// of each such binary when one may still fail at start (probe), else none.
// A pure initialiser registers nothing and acts on no state but its
// variable's value (pure.go): the tests that read the value are those that
// executed a function that names the variable, which the rule of changed
// declarations picks.
func (s *selection) pickInitialisers(dir, reason, impure string, probe bool) bool {
	switch {
	case impure != "":
		return s.pickStart(dir, reason+", and "+impure)
	case probe:
		return s.pickCheapest(dir, reason+": it is pure, so it registers nothing and acts alike in every test of the binary, where it may still fail at start: the cheapest test of its binary")
	}
	s.notes = append(s.notes, reason+": it is pure and cannot fail, so no test is picked for the start of the binaries that link "+dir)
	return false
}

// isTestName reports whether name is that of a function go test runs by
// name: a test, a fuzz target (its seed corpus) or an example. An example
// runs only when it says what it prints (TestsOf); one that does not is
// compiled alone.
func isTestName(name string) bool {
	for _, kind := range []string{"Test", "Fuzz", "Example"} {
		if rest, ok := strings.CutPrefix(name, kind); ok {
			return name != "TestMain" && (rest == "" || rest[0] < 'a' || rest[0] > 'z')
		}
	}
	return false
}

// IsTestName reports whether name can be that of a function go test runs
// by name.
func IsTestName(name string) bool { return isTestName(name) && !strings.Contains(name, ".") }

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

// goChange is what a changed Go file differs in (diffGo), from the map's
// commit to the tree under test; for one a landing changed too, between
// the map's commit and the change's base, what the change itself did to it
// (landedOf), and in the stale pass what landed in it, from the map's
// commit to the base.
func (s *selection) goChange(c Change, oldTypes, newTypes *typeResolver) GoChange {
	old, updated := s.in.Source.Old(c.Path), s.judged(c.Path)
	if l := s.landedOf(c.Path); l != nil && !s.sinceBase {
		return diffGo(old, updated, oldTypes, newTypes, l.file)
	}
	return diffGo(old, updated, oldTypes, newTypes, nil)
}

// landedOf returns a Go file of the change that a landing changed too,
// between the map's commit and the change's base, as the base has it; nil
// where what the change did to it cannot be told, and the file is judged
// from the map's commit as a whole: the base does not hold it or holds one
// that does not parse, or the change from the base counts the file whole
// (GoChange.File: a //go: directive, a build constraint, or an import that
// may give a name of it another meaning, whose names are judged by its
// package both at the map's commit and in the tree under test). The records
// are of the map's commit, and the change is judged from there, but only in
// what it touched: a function or a declaration it left as the base has it
// is the landing's alone (diffGo). That landing's gate judged it, and it
// marks the records older than their code, as it does in a file only the
// landings touched (stale). The plan notes what the change left so.
func (s *selection) landedOf(file string) *landing {
	if !s.twice[file] {
		return nil
	}
	if s.asked != nil {
		*s.asked = append(*s.asked, file)
	}
	if l, read := s.landings[file]; read {
		return l
	}
	found := keep(s, s.read.landings, file, func() landingRead { return s.readLanding(file) })
	s.landings[file] = found.landing
	if len(found.left) > 0 {
		s.note(file + " changed before the change's base too: what the change left as the base has it (" + strings.Join(found.left, ", ") + ") landed there, and only marks the records older than their code")
	}
	return found.landing
}

// readLanding reads what landedOf returns, and what of the file is the
// landing's alone, for its note.
func (s *selection) readLanding(file string) landingRead {
	src := s.in.Source.(BaseSource).Base(file)
	if src == nil {
		return landingRead{}
	}
	parsed, ok := readGo(src, nil)
	if !ok {
		return landingRead{}
	}
	updated := s.in.Source.New(file)
	dir := path.Dir(file)
	newTypes := s.resolver(dir, false)
	for _, names := range []*typeResolver{s.resolver(dir, true), newTypes} {
		if diffGo(src, updated, names, newTypes, nil).File {
			return landingRead{}
		}
	}
	return landingRead{landing: &landing{src: src, file: parsed}, left: landedOnly(s.in.Source.Old(file), updated, parsed)}
}

// goFile: a changed Go file that is no test file.
func (s *selection) goFile(c Change) bool {
	dir := path.Dir(c.Path)
	change, protos := s.changeOf(c, true)
	if change.Empty() {
		return false
	}
	reached := false
	if change.Unreadable {
		reached = s.pickFuncs(s.ix.byFile[c.Path], func(key string) string {
			return "executed " + show(key) + ", whose file changed and does not parse"
		})
		return s.pickLinks(dir, "its binary links the package "+dir+", whose file "+c.Path+" changed and does not parse") || reached
	}
	for _, fn := range change.Funcs {
		if fn == "init" && s.newOnCall(c, change) {
			// Its new entries answer for it (initChange).
			s.withhold(func() bool { return s.pickKey(FuncKey(c.Path, fn), "executed "+c.Path+" "+fn+", which changed") })
			continue
		}
		if picked, judged := s.pickBlocks(c, change, fn); judged {
			// The function's blocks answered for the change to its body.
			reached = picked || reached
			continue
		}
		reached = s.pickKey(FuncKey(c.Path, fn), "executed "+c.Path+" "+fn+", which changed") || reached
	}
	if len(change.Vars) > 0 {
		reached = s.pickKey(FuncKey(c.Path, VarsFunc), "executed a function of a package-level variable of "+c.Path+", which changed") || reached
	}
	// What runs or may change when a process starts, each case on its
	// own: one that is narrowed hides no other.
	if change.InitChanged {
		reached = s.initChange(c, change) || reached
	}
	if change.File && change.HasInit && !change.Directives && !change.Constraints {
		// An import went or changed, or a new one takes a name of the package
		// or a predeclared one or is a dot import, in a file with an init
		// function: what the init function runs may differ, and a record
		// carried after a narrowed landing (registryOnly) need not hold the
		// init function.
		reached = s.pickStart(dir, "its binary links the package "+dir+", whose file "+c.Path+" has an init function and an import that went, changed or takes a predeclared name") || reached
	}
	if change.Live {
		how := " changed or is new"
		if change.File && !change.Directives && !change.Constraints {
			how = " changed, is new, or stands under an import that did"
		}
		reached = s.pickLive(dir, "its binary links the package "+dir+", and the initialiser of "+strings.Join(change.Vars, ", ")+" in "+c.Path+how, change.Impure, change.Probe, change.FromProto, protos) || reached
	}
	if change.Directives {
		reached = s.pickStart(dir, "its binary links the package "+dir+", and a //go: directive of "+c.Path+" changed") || reached
	}
	if change.Constraints {
		reached = s.pickStart(dir, "its binary links the package "+dir+", and a build constraint of "+c.Path+", or a comment that names one, changed") || reached
	}
	for _, imported := range change.Imports {
		reached = s.newImport(c.Path, imported) || reached
	}
	if len(change.Names)+len(change.Members) > 0 {
		reached = s.users(dir, change.Package, change.Names, change.Members, c.Path) || reached
	}
	if len(change.Gone) > 0 {
		s.gone = append(s.gone, changedNames{dir: dir, pkg: change.Package, file: c.Path, members: change.Gone})
	}
	return s.gained(dir, change.Package, change.Gained, c.Path) || reached
}

// sharedFile: a changed Go file that is part of what one test process
// builds for the others (Shared), of each share whose paths it is under and
// whose builders may reach the change (reachesChange), or of a package a
// test lost a function of (Test.Lost). What a builder meets is in no test's
// record: the package's types are not asked here, so an exported method that
// one of them gains is a change of it (GoChange.Gained).
func (s *selection) sharedFile(c Change) bool {
	dir := path.Dir(c.Path)
	shares, lost := s.in.Config.sharesOf(c.Path), s.ix.lost[dir]
	if len(shares)+len(lost) == 0 {
		return false
	}
	change, _ := s.changeOf(c, false)
	if change.Empty() {
		return false
	}
	reached := false
	for _, share := range shares {
		// A change to the bodies of functions alone that no builder of the
		// share reaches is judged as any Go file is (builders.go).
		if ok, changed := s.reachesChange(share, c, change); !ok {
			s.notes = append(s.notes, fmt.Sprintf("%s changed (%s): its builders reach none of the functions that changed (%s): the tests that stand on what they build are not picked for it",
				c.Path, share.Why, strings.Join(changed, ", ")))
			continue
		}
		reached = s.pickShared(share, c, change, c.Path+" changed") || reached
	}
	for _, at := range lost {
		reached = s.pick(at, c.Path+" changed, in a package a function of which it executed and the tree no longer has under that name") || reached
	}
	return reached
}

// batch is a set of changed names of one package to follow to their users.
type batch struct {
	dir, pkg string
	names    map[string]bool
	members  map[string]bool
	origin   string
	// withheld marks a batch that only the widest level of declUses
	// follows: at declUses=direct its picks are withheld (withhold).
	withheld bool
}

// users follows changed declarations to the code that names them, and that
// code's own declarations to theirs, until nothing new is named. A function
// that names one reaches the tests that executed it; a test function is its
// test; anything else of a test file is its package's tests; a constant, a
// variable or a type whose declaration names one changed with it. At the
// level declUses=direct, what those declarations reach is withheld.
func (s *selection) users(dir, pkg string, names, members []string, origin string) bool {
	first := batch{dir: dir, pkg: pkg, names: map[string]bool{}, members: map[string]bool{}, origin: origin}
	for _, name := range names {
		first.names[name] = true
	}
	for _, member := range members {
		first.members[member] = true
	}
	reached := false
	for queue := []batch{first}; len(queue) > 0; queue = queue[1:] {
		b := queue[0]
		// A withheld batch is followed apart, so that a name it reaches
		// first is still followed as a real batch where the change itself
		// names it.
		withheld := ""
		if b.withheld {
			withheld = "withheld "
		}
		for name := range b.names {
			if s.spread[withheld+b.dir+" "+name] {
				delete(b.names, name)
			}
			s.spread[withheld+b.dir+" "+name] = true
		}
		for member := range b.members {
			if s.spread[withheld+b.dir+" ."+member] {
				delete(b.members, member)
			}
			s.spread[withheld+b.dir+" ."+member] = true
		}
		if len(b.names)+len(b.members) == 0 {
			continue
		}
		var next []batch
		if b.withheld {
			s.withhold(func() bool { next, _ = s.usersOf(b); return false })
		} else {
			var hit bool
			next, hit = s.usersOf(b)
			reached = reached || hit
		}
		queue = append(queue, next...)
	}
	return reached
}

// usersOf is one round of users: the packages that can name a declaration
// of b.dir are itself and those that import it; a member can be read by
// any package that imports it through others.
func (s *selection) usersOf(b batch) ([]batch, bool) {
	what := strings.Join(append(sortedKeys(b.names), sortedKeys(b.members)...), ", ")
	asks, onlyDirect := b.asks(), s.narrowed(RuleDeclUses, levelDirect)
	direct := map[string]bool{b.dir: true}
	for _, importer := range s.ix.importers[b.dir] {
		direct[importer] = true
	}
	scope := []string{b.dir}
	if len(b.members) > 0 {
		scope = append(scope, s.ix.dependents(b.dir)...)
	} else {
		scope = append(scope, s.ix.importers[b.dir]...)
	}
	var next []batch
	reached := false
	for _, user := range scope {
		if s.within != nil && !s.readable(user) {
			// None of the tests the picks are held to runs code of it.
			continue
		}
		names := b.names
		if !direct[user] {
			names = nil
		}
		exported := map[string]bool{}
		for name := range names {
			if user == b.dir || ast.IsExported(name) {
				exported[name] = true
			}
		}
		// A member that is not exported is read in its own package alone.
		members := b.members
		if user != b.dir {
			members = map[string]bool{}
			for member := range b.members {
				if ast.IsExported(member) {
					members[member] = true
				}
			}
		}
		if len(exported)+len(members) == 0 {
			continue
		}
		// At the level declUses=direct, the declarations that name one are
		// followed only to withhold what they reach.
		follow := batch{dir: user, names: map[string]bool{}, origin: b.origin, withheld: b.withheld || onlyDirect}
		for _, found := range s.usersIn(user, b, asks, exported, members) {
			file, uses, protos := found.file, found.uses, found.protos
			if !found.ok {
				// A file that does not parse may name anything.
				reached = s.pickFuncs(s.ix.byFile[file], func(key string) string {
					return "executed " + show(key) + ", whose file does not parse and may use " + what + ", changed in " + b.origin
				}) || reached
				continue
			}
			why := ", which uses " + what + ", changed in " + b.origin
			// A function that uses one did not change itself: the reason
			// of its spread, where a test executes it only sometimes, says
			// what it uses.
			sometimes := ", which a test executes in one run and not in another, uses " + what + ", changed in " + b.origin
			if strings.HasSuffix(file, "_test.go") {
				decls, helper := len(uses.Decls) > 0, false
				for _, fn := range uses.Funcs {
					if !isTestName(fn) {
						helper = true
						continue
					}
					reached = s.pickTest(user, fn, "its test function in "+file+" uses "+what+", changed in "+b.origin) || reached
				}
				whole := func() bool {
					return s.pickPackage(user, "the test file "+file+" of its package uses "+what+" outside its test functions, changed in "+b.origin)
				}
				switch {
				case helper || (decls && !onlyDirect):
					reached = whole() || reached
				case decls:
					// At the level declUses=direct, a declaration of a test
					// file that names one reaches no test: only a helper
					// that names one reaches the whole package.
					s.withhold(whole)
				}
				continue
			}
			for _, fn := range uses.Funcs {
				reached = s.pickKeyAs(FuncKey(file, fn), "executed "+file+" "+fn+why, file+" "+fn+sometimes) || reached
			}
			if len(uses.Decls) == 0 {
				continue
			}
			follow.pkg = uses.Package
			for _, name := range uses.Decls {
				// A blank variable or type is named by no code: what it
				// runs is answered by Vars and Live below.
				if name != "_" {
					follow.names[name] = true
				}
			}
			// At the level declUses=direct, the declarations that name one
			// reach neither the functions of their initialisers nor what
			// runs at start: what those pick is withheld.
			if uses.Vars {
				vars := func() bool {
					return s.pickKeyAs(FuncKey(file, VarsFunc), "executed a function of a package-level variable of "+file+why, "a function of a package-level variable of "+file+sometimes)
				}
				if onlyDirect {
					s.withhold(vars)
				} else {
					reached = vars() || reached
				}
			}
			if uses.Live && !s.keeps {
				live := func() bool {
					return s.pickLive(user, "its binary links the package "+user+", and the initialiser of a variable of "+file+" uses "+what+", changed in "+b.origin, uses.Impure, uses.Probe, uses.FromProto, protos)
				}
				if onlyDirect {
					s.withhold(live)
				} else {
					reached = live() || reached
				}
			}
		}
		if len(follow.names) > 0 {
			next = append(next, follow)
		}
	}
	return next, reached
}

// filesAtMap returns the Go files of the package in dir, or its test files,
// that the map's commit may hold (Source.Old): those the tree under test
// lists, and those that went since.
func (s *selection) filesAtMap(dir string, tests bool) []string {
	list := s.in.Source.GoFiles
	if tests {
		list = s.in.Source.TestFiles
	}
	files := slices.Clone(list(dir))
	for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
		if c.Status == 'D' && path.Dir(c.Path) == dir && strings.HasSuffix(c.Path, ".go") && strings.HasSuffix(c.Path, "_test.go") == tests {
			files = append(files, c.Path)
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}

// structIn answers whether a name is a struct type the Go files of the
// package in dir declare (structTypes), in the map's commit when old is
// true, else in the tree under test. The package's files are read at the
// first question, which only a nil converted to a pointer asks. They are
// the tree under test's: a type declared only in a file it no longer has is
// no struct type of the old tree here, and a nil converted to a pointer to
// it still counts as a call.
func (s *selection) structIn(dir string, old bool) func(string) bool {
	key := "new " + dir
	read := s.in.Source.New
	if old {
		key, read = "old "+dir, s.in.Source.Old
	}
	return func(name string) bool {
		structs, ok := s.structs[key]
		if !ok {
			var files [][]byte
			for _, file := range s.in.Source.GoFiles(dir) {
				files = append(files, read(file))
			}
			structs = structTypes(files, s.read.syntax)
			if s.structs == nil {
				s.structs = map[string]map[string]bool{}
			}
			s.structs[key] = structs
		}
		return structs[name]
	}
}

// resolver answers what inertStrict asks of the package in dir, in the
// map's commit when old is true, else in the tree under test: each part is
// read at its first question. The files are those the tree under test
// lists, as for structIn. What a package outside the workspace imports of
// others outside it is answered for too (packageAt).
func (s *selection) resolver(dir string, old bool) *typeResolver {
	at := s.in.Config.PackageDir
	if outsidePath(dir) {
		at = s.packageAt
	}
	return &typeResolver{
		dir:      dir,
		carries:  s.in.Carries && !old,
		inTurn:   func(names []string) bool { return s.inTurn(dir, old, false, names) },
		syntax:   s.read.syntax,
		dirOf:    at,
		declares: s.declaredIn(dir, old),
		structs:  s.structIn(dir, old),
		clause: func(importPath string) string {
			inner, ok := at(importPath)
			if !ok {
				return ""
			}
			return s.clauseOf(inner, old)
		},
		importedStructs: func(importPath, name string) bool {
			inner, ok := at(importPath)
			return ok && s.structIn(inner, old)(name)
		},
		gain: func(receiver, method string, pointer bool) string {
			return s.methodGain(dir, receiver, method, pointer)
		},
		interfaces: s.interfacesIn(dir, old),
		went:       s.wentFrom(dir),
		constants: func(name string) bool {
			return s.pureIn(dir, old).constants[name]
		},
		convertible: func(name string) bool {
			return s.convertibleIn(dir, old, name, 0)
		},
		typeNames: func(name string) bool {
			return s.pureIn(dir, old).typeNames[name]
		},
		importedConstants: func(importPath, name string) bool {
			inner, ok := at(importPath)
			return ok && s.pureIn(inner, old).constants[name]
		},
		importedConvertible: func(importPath, name string) bool {
			inner, ok := at(importPath)
			return ok && s.convertibleIn(inner, old, name, 0)
		},
		importedTypeNames: func(importPath, name string) bool {
			inner, ok := at(importPath)
			return ok && s.pureIn(inner, old).typeNames[name]
		},
		funcs: func(name string) (pureFunc, bool) {
			return s.pureFuncIn(dir, old, name)
		},
		importedFuncs: func(importPath, name string) (pureFunc, bool) {
			inner, ok := at(importPath)
			if !ok {
				return pureFunc{}, false
			}
			return s.pureFuncIn(inner, old, name)
		},
		vars: func(name string) (pureVar, bool) {
			return s.pureVarIn(dir, old, name)
		},
		importedVars: func(importPath, name string) (pureVar, bool) {
			inner, ok := at(importPath)
			if !ok {
				return pureVar{}, false
			}
			return s.pureVarIn(inner, old, name)
		},
		valueOf: func(name string) (pureVar, bool, bool) {
			return s.valueIn(dir, old, name)
		},
		importedValueOf: func(importPath, name string) (pureVar, bool, bool) {
			inner, ok := at(importPath)
			if !ok {
				return pureVar{}, false, false
			}
			return s.valueIn(inner, old, name)
		},
		outer: func(importPath string) (string, pureDecls, bool) {
			// The tree under test alone has their source. A module that has
			// another version there than in the map's commit reaches its tests by
			// a rule of its own.
			inner, ok := s.packageAt(importPath)
			if !ok || !outsidePath(inner) {
				return "", pureDecls{}, false
			}
			return s.clauseOf(inner, false), s.pureIn(inner, false), true
		},
	}
}

// pureVarIn returns the variable of that name the package in dir declares
// once (pureNames), in the map's commit when old is true, else in the tree
// under test, with the scope of its file in the same tree; false for any
// other name.
func (s *selection) pureVarIn(dir string, old bool, name string) (pureVar, bool) {
	v, ok := s.pureIn(dir, old).vars[name]
	if !ok {
		return pureVar{}, false
	}
	return s.scoped(dir, old, name, v), true
}

// scoped is a variable or a constant of the package in dir with the scope of its
// file.
func (s *selection) scoped(dir string, old bool, name string, v packageVar) pureVar {
	known := s.resolver(dir, old)
	scope := newInitScope(v.imports, known, nilConversions{isStruct: known.structTypes(), bare: true})
	return pureVar{packageVar: v, scope: scope, key: dir + " " + name}
}

// valueIn returns the variable or the constant of that name that the package in dir
// declares once, as pureVarIn does; false for any other name.
func (s *selection) valueIn(dir string, old bool, name string) (of pureVar, constant, ok bool) {
	decls := s.pureIn(dir, old)
	v, constant := decls.consts[name]
	if !constant {
		if v, ok = decls.vars[name]; !ok {
			return pureVar{}, false, false
		}
	}
	return s.scoped(dir, old, name, v), constant, true
}

// convertibleIn reports whether the package in dir declares a name as a type that a
// conversion to cannot fail (pureDecls.convertible), itself or by the name of
// another such type, deep of these names away from the one that is asked for.
func (s *selection) convertibleIn(dir string, old bool, name string, deep int) bool {
	decls := s.pureIn(dir, old)
	of, renamed := decls.renamed[name]
	if decls.convertible[name] || !renamed || deep >= pureDepth {
		return decls.convertible[name]
	}
	known := s.resolver(dir, old)
	scope := newInitScope(of.imports, known, nilConversions{})
	if inner, ok := of.typ.(*ast.Ident); ok {
		return s.convertibleIn(dir, old, inner.Name, deep+1)
	}
	pkg, inner := scope.imported(of.typ)
	if importPath := scope.importOf(pkg); importPath != "" {
		if at, ok := known.dirOf(importPath); ok {
			return s.convertibleIn(at, old, inner, deep+1)
		}
	}
	return scope.typeKind(of.typ) != "" || scope.outerConvertible(of.typ)
}

// pureFuncIn returns the function of that name the package in dir
// declares once (pureNames), in the map's commit when old is true, else in
// the tree under test, with the scope of its file in the same tree; false
// for any other name.
func (s *selection) pureFuncIn(dir string, old bool, name string) (pureFunc, bool) {
	fn, ok := s.pureIn(dir, old).funcs[name]
	if !ok {
		return pureFunc{}, false
	}
	known := s.resolver(dir, old)
	scope := newInitScope(fn.imports, known, nilConversions{isStruct: known.structTypes(), bare: true})
	return pureFunc{decl: fn.decl, scope: scope, key: dir + " " + name}, true
}

// pureIn returns what a pure initialiser asks of the names the package in
// dir declares (pureNames), in the map's commit when old is true, else in
// the tree under test, read from its Go files and its test files at the
// first question. The files are those the tree under test lists, as for
// structIn.
func (s *selection) pureIn(dir string, old bool) pureDecls {
	key, read := "new "+dir, s.in.Source.New
	if old {
		key, read = "old "+dir, s.in.Source.Old
	}
	if decls, ok := s.pure[key]; ok {
		return decls
	}
	var files [][]byte
	for _, file := range append(s.in.Source.GoFiles(dir), s.in.Source.TestFiles(dir)...) {
		files = append(files, read(file))
	}
	decls := pureNames(files, s.read.syntax)
	if s.pure == nil {
		s.pure = map[string]pureDecls{}
	}
	s.pure[key] = decls
	return decls
}

// inTurn reports whether another initialiser of the variables names of the package in
// dir may have two others of it run the other way round, in a way that can be told: in
// the map's commit when old is true, else in the tree under test. Go makes the
// variables in the order of their declaration, each after those that its initialiser
// names, by itself or by the functions that it names. So no two others change places
// for it unless one of them waits for one of names. Where it does by its own text,
// it uses the variable, and is followed for that (FindUses): what is asked here is
// whether one does by a function. That counts where it can tell what has run before
// it, as an initialiser can that is not pure and one that names a variable, and
// where there is another such, one of the two not pure.
//
// tests asks it for variables of test files. The compiler takes these after all
// others, which cannot name one of them.
func (s *selection) inTurn(dir string, old, tests bool, names []string) bool {
	key := fmt.Sprint(old, tests, " ", dir)
	of, ok := s.start.turns[key]
	if !ok {
		of = s.readTurns(dir, old, tests)
		s.start.turns[key] = of
	}
	return of.unread || of.mayTurn(names)
}

// startTurns is what inTurn reads of a package once.
type startTurns struct {
	// unread is set where a file does not parse.
	unread bool
	// tells are the variables whose initialiser can tell what has run before it.
	tells []turnTeller
	// vars and funcs hold, by the name of a variable and of a function or a method,
	// every name in its declaration: more than Go takes it to wait for, never less.
	vars, funcs map[string]map[string]bool
}

type turnTeller struct {
	name  string
	acts  bool
	named map[string]bool
}

// mayTurn is inTurn for the variables names.
func (t *startTurns) mayTurn(names []string) bool {
	acts, others := false, []turnTeller{}
	for _, teller := range t.tells {
		if teller.name == "_" || !slices.Contains(names, teller.name) {
			acts, others = acts || teller.acts, append(others, teller)
		}
	}
	if !acts || len(others) < 2 {
		return false
	}
	return slices.ContainsFunc(others, func(teller turnTeller) bool {
		// By a function, or by variables alone.
		type way struct {
			name string
			call bool
		}
		seen := map[way]bool{}
		var queue []way
		add := func(names map[string]bool, call bool) {
			for name := range names {
				if to := (way{name, call}); !seen[to] {
					seen[to] = true
					queue = append(queue, to)
				}
			}
		}
		for add(teller.named, false); len(queue) > 0; queue = queue[1:] {
			at := queue[0]
			if at.call && at.name != "_" && slices.Contains(names, at.name) {
				return true
			}
			add(t.vars[at.name], at.call)
			add(t.funcs[at.name], true)
		}
		return false
	})
}

// readTurns reads the startTurns of the package in dir, from the files that the tree
// under test lists and, for the map's commit, those that went since.
func (s *selection) readTurns(dir string, old, tests bool) *startTurns {
	known, read, files := s.resolver(dir, old), s.in.Source.New, slices.Clone(s.in.Source.GoFiles(dir))
	if tests {
		known, files = s.testResolver(dir, old), append(files, s.in.Source.TestFiles(dir)...)
	}
	if old {
		read = s.in.Source.Old
		for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
			if path.Dir(c.Path) == dir && strings.HasSuffix(c.Path, ".go") && !slices.Contains(files, c.Path) && (tests || !strings.HasSuffix(c.Path, "_test.go")) {
				files = append(files, c.Path)
			}
		}
	}
	known.apart = true
	of := &startTurns{vars: map[string]map[string]bool{}, funcs: map[string]map[string]bool{}}
	note := func(into map[string]map[string]bool, name string, decl ast.Node) {
		held := everyName(decl)
		maps.Copy(held, into[name])
		into[name] = held
	}
	for _, file := range files {
		src := read(file)
		if src == nil {
			continue
		}
		tree, err := s.read.syntax.parse(src)
		if err != nil {
			return &startTurns{unread: true}
		}
		for _, decl := range tree.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				note(of.funcs, fn.Name.Name, fn)
			}
		}
		scope := newInitScope(tree.Imports, known, nilConversions{isStruct: known.structTypes(), bare: true})
		for _, spec := range valued(tree) {
			for i, value := range spec.Values {
				names := spec.Names
				if len(names) == len(spec.Values) {
					names = names[i : i+1]
				}
				for _, name := range names {
					note(of.vars, name.Name, value)
				}
				made, uses := judgeInit(&ast.ValueSpec{Values: []ast.Expr{value}}, scope)
				acts := made.why != ""
				if strings.HasSuffix(file, "_test.go") == tests && (acts || made.varies || made.local || uses.reads) {
					of.tells = append(of.tells, turnTeller{name: names[0].Name, acts: acts, named: everyName(value)})
				}
			}
		}
	}
	return of
}

// everyName returns every name that a node holds.
func everyName(n ast.Node) map[string]bool {
	names := map[string]bool{}
	ast.Inspect(n, func(n ast.Node) bool {
		if name, ok := n.(*ast.Ident); ok {
			names[name.Name] = true
		}
		return true
	})
	return names
}

// interfacesIn answers whether an interface type of the package in dir has
// a method of a name (interfaceMethods), in the map's commit when old is
// true, else in the tree under test. Its Go files are read, test files among
// them, and in the map's commit also those the change deleted from dir. A
// package with a file that does not parse may have any.
func (s *selection) interfacesIn(dir string, old bool) func(string) bool {
	key, read := "new "+dir, s.in.Source.New
	if old {
		key, read = "old "+dir, s.in.Source.Old
	}
	return func(name string) bool {
		names, ok := s.interfaces[key]
		if !ok {
			names = s.readInterfaces(dir, old, read)
			if s.interfaces == nil {
				s.interfaces = map[string]map[string]bool{}
			}
			s.interfaces[key] = names
		}
		return names == nil || names[name]
	}
}

// readInterfaces reads the methods of the interface types of the package in
// dir from one tree (interfacesIn); nil when the package does not read: a
// file does not parse, the tree under test does not list a changed Go file
// it holds, or a file it lists does not read.
func (s *selection) readInterfaces(dir string, old bool, read func(string) []byte) map[string]bool {
	listed := append(s.in.Source.GoFiles(dir), s.in.Source.TestFiles(dir)...)
	for _, c := range s.in.Changes {
		if path.Dir(c.Path) != dir || !strings.HasSuffix(c.Path, ".go") || slices.Contains(listed, c.Path) {
			continue
		}
		if !old && c.Status != 'D' {
			return nil
		}
		if old && c.Status != 'A' {
			listed = append(listed, c.Path)
		}
	}
	files := make([][]byte, 0, len(listed))
	for _, file := range listed {
		src := read(file)
		if src == nil && !old {
			return nil
		}
		files = append(files, src)
	}
	names, readable := interfaceMethods(files, s.read.syntax)
	if !readable {
		return nil
	}
	return names
}

// wentFrom answers whether a type went from the package in dir: a file that
// changed since the map's commit, no test file, defined it there, and no
// file of the tree under test, test files among them, declares its name. A
// type that moved to another file of the package did not go, and none did
// from a package that does not read whole (readInterfaces). Nor did a name
// that such a file, one of another build, had as an alias: the type it stood
// for may stay.
func (s *selection) wentFrom(dir string) func(string) bool {
	return func(name string) bool {
		if s.interfacesIn(dir, false)("") || s.declaredIn(dir, false)(name) {
			return false
		}
		went := false
		for _, c := range append(slices.Clone(s.in.Changes), s.in.Since...) {
			if path.Dir(c.Path) == dir && strings.HasSuffix(c.Path, ".go") && !strings.HasSuffix(c.Path, "_test.go") {
				defined, declared := declaredTypes(s.in.Source.Old(c.Path), s.read.syntax)[name]
				if declared && !defined {
					return false
				}
				went = went || defined
			}
		}
		return went
	}
}

// declaredIn answers whether the package in dir declares a name at package
// level in one of its files, test files among them, in the map's commit
// when old is true, else in the tree under test. The map's commit has the
// files too that the tree under test has no more (Changes, Since). A file
// that does not parse may declare any name.
func (s *selection) declaredIn(dir string, old bool) func(string) bool {
	key, read := "new "+dir, s.in.Source.New
	if old {
		key, read = "old "+dir, s.in.Source.Old
	}
	return func(name string) bool {
		names, ok := s.declared[key]
		if !ok {
			names = map[string]bool{}
			files := append(s.in.Source.GoFiles(dir), s.in.Source.TestFiles(dir)...)
			if old {
				for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
					if path.Dir(c.Path) == dir && strings.HasSuffix(c.Path, ".go") && !slices.Contains(files, c.Path) {
						files = append(files, c.Path)
					}
				}
			}
			for _, file := range files {
				src := read(file)
				if src == nil {
					continue
				}
				parsed, err := s.read.syntax.parse(src)
				if err != nil {
					// The empty name stands for every name.
					names[""] = true
					continue
				}
				for name := range packageNames(parsed) {
					names[name] = true
				}
			}
			if s.declared == nil {
				s.declared = map[string]map[string]bool{}
			}
			s.declared[key] = names
		}
		return names[""] || names[name]
	}
}

// packageNames returns the names a file declares at package level: its
// functions, but for init and the methods, and its constants, variables
// and types; the blank name left out.
func packageNames(file *ast.File) map[string]bool {
	names := map[string]bool{}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil && d.Name.Name != "init" {
				names[d.Name.Name] = true
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch sp := spec.(type) {
				case *ast.TypeSpec:
					names[sp.Name.Name] = true
				case *ast.ValueSpec:
					for _, name := range sp.Names {
						names[name.Name] = true
					}
				}
			}
		}
	}
	delete(names, "_")
	return names
}

// clauseOf returns the name in the package clause of the Go files of the
// package in dir, in the map's commit when old is true, else in the tree
// under test; "" when it has none, or files that do not parse or do not
// agree.
func (s *selection) clauseOf(dir string, old bool) string {
	key, read := "new "+dir, s.in.Source.New
	if old {
		key, read = "old "+dir, s.in.Source.Old
	}
	if name, ok := s.clauses[key]; ok {
		return name
	}
	name := ""
	for _, file := range s.in.Source.GoFiles(dir) {
		src := read(file)
		if src == nil {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), "", src, parser.PackageClauseOnly)
		if err != nil || (name != "" && parsed.Name.Name != name) {
			name = ""
			break
		}
		name = parsed.Name.Name
	}
	if s.clauses == nil {
		s.clauses = map[string]string{}
	}
	s.clauses[key] = name
	return name
}

// mentions reports whether a file's text holds one of the names at all, as
// a word of its own.
func mentions(src []byte, names, members map[string]bool) bool {
	for name := range names {
		if holdsWord(src, name) {
			return true
		}
	}
	for name := range members {
		if holdsWord(src, name) {
			return true
		}
	}
	return false
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// generatedFuncs are the recorded functions generated from a proto file into
// the package gen and those under it, by their place in the map, the
// registration every process runs left out.
func (s *selection) generatedFuncs(file, gen string) []int {
	base := strings.TrimSuffix(path.Base(file), ".proto")
	var funcs []int
	for at, key := range s.in.Map.Funcs {
		file, fn := splitKey(key)
		if !strings.HasPrefix(file, gen+"/") {
			continue
		}
		name := path.Base(file)
		if name != base+".pb.go" && name != base+".connect.go" {
			continue
		}
		if fn == "init" || fn == VarsFunc || strings.HasPrefix(fn, "file_") {
			continue
		}
		funcs = append(funcs, at)
	}
	return funcs
}

// show words a function key for a reason: "<file> <function>".
func show(key string) string {
	file, fn := splitKey(key)
	return file + " " + fn
}

// Print writes the plan as the job's log shows it: what was compared, then
// each reason to run everything, or each picked test with its reason.
func (p Plan) Print(w io.Writer) {
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(w, format+"\n", args...) }
	// A module without a test has no selection to speak of.
	if p.Tests == 0 && len(p.Picks) == 0 {
		return
	}
	if p.MapCommit != "" {
		line("testimpact: %s: map of %s, %d changed files since", p.Module, p.MapCommit, p.Changed)
		if p.MapRecordedAt != "" && p.MapCommitsBehind != nil {
			line("testimpact: %s: the map was recorded %s, %d commits before the change's base", p.Module, p.MapRecordedAt, *p.MapCommitsBehind)
		}
	}
	switch p.Mode {
	case ModeFull:
		line("testimpact: %s: ALL %d tests run", p.Module, p.Tests)
		for _, why := range p.Full {
			line("  %s", why)
		}
		for _, note := range p.Notes {
			// The others say how picks came to be, and there are none.
			if ofAnotherRun(note) {
				line("testimpact: %s", note)
			}
		}
		p.printLevels(line)
		return
	case ModeEmpty:
		line("testimpact: %s: no test runs: the change reaches none of %d", p.Module, p.Tests)
	case ModePicked:
		line("testimpact: %s: %d of %d tests run (%.0f s of %.0f s as recorded, each test in a process of its own)",
			p.Module, len(p.Picks), p.Tests, float64(p.PickedMillis)/1000, float64(p.Millis)/1000)
	}
	pkg := ""
	for _, pick := range p.Picks {
		if pick.Package != pkg {
			pkg = pick.Package
			line("  %s", pkg)
		}
		more := ""
		if pick.More > 0 {
			more = fmt.Sprintf(" (and %d more reasons)", pick.More)
		}
		line("    %s: %s%s", pick.Name, pick.Reason, more)
	}
	for _, note := range p.Notes {
		line("testimpact: %s", note)
	}
	if len(p.Unreached) > 0 {
		line("testimpact: %d changed files reach no test of %s:", len(p.Unreached), p.Module)
		for _, file := range p.Unreached {
			line("  %s", file)
		}
	}
	p.printLevels(line)
}

// printLevels writes what the impact levels say of the plan, where they
// say anything: the effective levels and what they would run and leave
// out, why every rule is at its widest, and each rule's next level.
func (p Plan) printLevels(line func(format string, args ...any)) {
	l := p.Levels
	if l == nil {
		return
	}
	effective := levelsText(l.Effective)
	left := 0
	for _, tests := range l.Dropped {
		left += len(tests)
	}
	mode := l.ModeText()
	if w := l.Widest; w != nil {
		// Mode on: the plan is the one at the levels.
		line("testimpact: %s: levels (%s): %s: %d of %d tests run (%.0f s of %.0f s as recorded), %d left out of the %d the widest levels pick (%.0f s)",
			p.Module, mode, effective, l.Picked, p.Tests, float64(l.PickedMillis)/1000, float64(p.Millis)/1000, left, w.Picks, float64(w.Millis)/1000)
	} else {
		line("testimpact: %s: levels (%s): %s: %d of %d tests would run (%.0f s of %.0f s as recorded), %d left out",
			p.Module, mode, effective, l.Picked, p.Tests, float64(l.PickedMillis)/1000, float64(p.Millis)/1000, left)
	}
	if l.Problem != "" {
		line("testimpact: %s: levels (%s): every rule is at its widest: %s", p.Module, mode, l.Problem)
	}
	if l.Own != nil {
		pr := ""
		if l.OwnFrom != nil && l.OwnFrom.PR > 0 {
			pr = fmt.Sprintf(" of #%d", l.OwnFrom.PR)
		}
		line("testimpact: %s: levels (%s): the pull request's own level%s: %s; the shared level: %s; the plan is judged at the wider of the two",
			p.Module, mode, pr, levelsText(l.Own), levelsText(l.Shared))
		if l.OwnFrom != nil && l.OwnFrom.Problem != "" {
			line("testimpact: %s: levels (%s): the own level is the shared level: %s", p.Module, mode, l.OwnFrom.Problem)
		}
	}
	for _, ladder := range ladders {
		next, ok := l.Next[ladder.Rule]
		if !ok {
			continue
		}
		beyond := ""
		if next.BeyondFloor {
			beyond = ", narrower than its floor"
		}
		line("testimpact: %s: levels (%s): next %s=%s%s: %d of %d tests would run (%.0f s as recorded), %d more left out",
			p.Module, mode, ladder.Rule, next.Level, beyond, next.Picks, p.Tests, float64(next.Millis)/1000, len(next.Dropped))
	}
}

// levelsText writes levels by rule as Levels.String does, "widest" where
// every rule is at its widest.
func levelsText(byRule map[RuleID]string) string {
	var at Levels
	for rule, level := range byRule {
		at = at.With(rule, level)
	}
	if text := at.String(); text != "" {
		return text
	}
	return "widest"
}

// Run is one go test call of a picked plan.
type Run struct {
	// Packages are the package directories, relative to the module: "./hold".
	Packages []string
	// Pattern is the -run pattern: exactly the picked tests' names.
	Pattern string
}

// GoRuns turns a picked plan into go test calls. One call takes one -run
// pattern for all its packages, so two packages share a call only when no
// name picked in one is a test of the other that was not picked. tests are
// the tests of the tree under test by package directory.
func (p Plan) GoRuns(tests map[string][]string) []Run {
	picked := map[string][]string{}
	var order []string
	for _, pick := range p.Picks {
		if _, ok := picked[pick.Package]; !ok {
			order = append(order, pick.Package)
		}
		picked[pick.Package] = append(picked[pick.Package], pick.Name)
	}
	type group struct {
		packages []string
		names    map[string]bool
	}
	var groups []*group
	for _, pkg := range order {
		placed := false
		for _, g := range groups {
			if fits(g.names, g.packages, pkg, picked, tests) {
				g.packages = append(g.packages, pkg)
				for _, name := range picked[pkg] {
					g.names[name] = true
				}
				placed = true
				break
			}
		}
		if !placed {
			g := &group{packages: []string{pkg}, names: map[string]bool{}}
			for _, name := range picked[pkg] {
				g.names[name] = true
			}
			groups = append(groups, g)
		}
	}
	var runs []Run
	for _, g := range groups {
		names := make([]string, 0, len(g.names))
		for name := range g.names {
			names = append(names, name)
		}
		sort.Strings(names)
		run := Run{Pattern: "^(" + strings.Join(names, "|") + ")$"}
		for _, pkg := range g.packages {
			run.Packages = append(run.Packages, "./"+strings.TrimPrefix(strings.TrimPrefix(pkg, p.Module), "/"))
		}
		runs = append(runs, run)
	}
	return runs
}

// fits reports whether pkg can join a group: no name of the group is an
// unpicked test of pkg, and no picked name of pkg an unpicked test of a
// package of the group.
func fits(names map[string]bool, packages []string, pkg string, picked, tests map[string][]string) bool {
	for _, name := range tests[pkg] {
		if names[name] && !contains(picked[pkg], name) {
			return false
		}
	}
	for _, other := range packages {
		for _, name := range tests[other] {
			if contains(picked[pkg], name) && !contains(picked[other], name) {
				return false
			}
		}
	}
	return true
}

// TestsOf returns the names of what go test runs of a test file: its
// tests, its fuzz targets, and its examples that end in an output comment.
func TestsOf(src []byte) []string {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		// What parses of it is still read by name.
		var names []string
		for _, name := range ParseFuncs(src).Names() {
			if IsTestName(name) && !strings.HasPrefix(name, "Example") {
				names = append(names, name)
			}
		}
		return names
	}
	var names []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || !isTestName(fn.Name.Name) {
			continue
		}
		if strings.HasPrefix(fn.Name.Name, "Example") && !printsOutput(file, fn) {
			continue
		}
		names = append(names, fn.Name.Name)
	}
	return names
}

// exampleChecks returns, by function name, what go test checks of each
// example of a test file that it runs: its output comment, as go test
// compares it with what the example prints. go test reads the comment as
// go/doc does (doc.Examples: the last comment of the body, when it starts
// with "Output:" or "Unordered output:", its text as ast.CommentGroup.Text
// gives it), and compares the two trimmed of the space around them, with
// their lines sorted where the comment says the order does not count
// (testing's InternalExample.processRunResult). So the space around the
// output, the space at the end of its lines and the order of an unordered
// one's lines change nothing go test checks; a space within a line, an
// empty line between two, or whether the order counts do. nil where the
// file is nil or does not parse.
func exampleChecks(src []byte) map[string]string {
	if src == nil {
		return nil
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return nil
	}
	checks := map[string]string{}
	for _, example := range doc.Examples(file) {
		if example.Output == "" && !example.EmptyOutput {
			// go test compiles it and does not run it.
			continue
		}
		want, kind := strings.TrimSpace(example.Output), "output"
		if example.Unordered {
			want, kind = strings.Join(slices.Sorted(strings.SplitSeq(want, "\n")), "\n"), "unordered output"
		}
		checks["Example"+example.Name] = kind + ":\n" + want
	}
	return checks
}

// printsOutput reports whether an example's body ends in a comment that
// says what it prints, "Output:" or "Unordered output:": go test runs
// only such an example.
func printsOutput(file *ast.File, fn *ast.FuncDecl) bool {
	if fn.Body == nil {
		return false
	}
	var last *ast.CommentGroup
	for _, group := range file.Comments {
		if group.Pos() >= fn.Body.Lbrace && group.End() <= fn.Body.Rbrace {
			last = group
		}
	}
	if last == nil {
		return false
	}
	text := strings.ToLower(strings.TrimSpace(last.Text()))
	return strings.HasPrefix(text, "output:") || strings.HasPrefix(text, "unordered output:")
}
