// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

// Package testimpact picks the tests a change reaches, from what each test
// did when it was last recorded.
//
// The map. A recording (cmd/testimpact record) runs every top-level
// test of a module's packages in a process of its own, of a test binary
// built with coverage of every package of the workspace, and writes for
// each test the functions it executed and the files of the repository it
// opened, with the commit it ran on. Tests of one package may run side by
// side: the functions are each test's own all the same (its process writes
// its own profile), and the files are never fewer than the test opened
// (Test.Read, Test.ReadBeside). The map is never committed: a workflow
// records it off the gate's path and publishes it, and the gate fetches the
// newest one.
//
// The selection (Select). Three commits are in play: the map's (M), the
// base of the change being judged (B: for a merge-queue entry, the commit
// it is merged onto) and the tree under test (H). The change is the files that differ between B and H
// (Input.Changes), and only they are judged by the rules below, FullRun
// among them: a workflow or a module
// file that another landing changed after the map's commit was judged by
// that landing's own run and makes no later change run every test. Each of
// those files is compared from M's version, not B's: the map's records are
// of M. But in a Go file that a landing changed too, between M and B, only
// what the change touched counts (landedOf): a function or a declaration
// it left as B has it, an import B holds as written, and //go: directives
// and build constraints as B has them came with the landing, which its own
// run judged, and mark the records older than their code, as a file only
// the landings touched does; one the change touched is compared from M,
// with what landed in it too. Where that cannot be told (B does not hold
// the file or holds one that does not parse, the change from B makes a name
// of the file mean something else, or the Source does not read B:
// BaseSource), the file is compared from M as a whole. What the change
// takes back of a landing is as M has it, so no rule of a change sees it
// from there, yet a test that has come to rest on the landing fails: a
// revert, an edit that ends at M's text, a file that came and goes again.
// Where the change takes back a function, a block of one that the map can
// judge, a declaration, a typed query, or a file that holds none of these,
// every test whose record is older than the code it runs is picked; a file
// that is back as a whole makes none older, unless a landed file that decides
// how every test runs stays. What it takes back of a test file reaches the
// tests that name it; and a file that came or went, the statements of a
// migration and the versions of modules are compared from B too. None of
// that, and no record is older, where the change takes back all that landed:
// H is M again then, but for what the change does beside (takenback.go). The files
// that differ between M and B and that the change does not touch
// (Input.Since) keep the selection honest about the map's age, and pick
// nothing by themselves: the tests they reach by the rules below (FullRun,
// Tooling and the module files left out) are those whose record is older
// than the code they now run, and such a test is picked for that only
// where a file of the change says what no record can answer: a migration,
// a fixture or the roles, which reach a test by what its record says it
// used of its database, where the test's code can come to a use of what the
// file touches now, or does not say whether it can (olduse.go), a file of the
// task runner that would run every test did its targets not run as before
// (SameRuns, onlyGrew; nx.json, or the file of a project the module is none of,
// only where a recorded test of the module opened it), where the test's code may
// open it (inputuse.go), or a data file that a
// test file of the test's package embeds
// (embedreaders.go), which reach one by what its record says it opened,
// or a file in or under a package that came between
// M and B: one of which M holds no Go file that the tests are built with but
// test files, that got another since, and that no recorded test of another
// package links (a file of the change in such a package is reached through
// them). That the map does not know a package is not enough: it knows the
// packages its module's tests build with, and none of the repository's
// others, however long they stood. A test file of another package than
// the test's own is no such file: the go command compiles it into its own
// package's test binary alone, so no code the test runs lies in it; a test
// whose record opened a Go file or the file's directory reads sources as
// data and is picked all the same. For any other file of the change an
// older record is trusted as it stands: its test runs where the record
// reaches the file by the rules below, and that its binary links the
// file's package picks it no more (in a large workspace an end-to-end
// binary links nearly every package). What such a record misses is named
// after the landing: a recording of every test after every push to the
// trunk, held against what the gate selected (testimpact backstop
// -selections), names a failed test the selection left out. But a file of the
// task runner such as the above picks every test that opened another file
// that differs between M and B too, for that one may lead the test to it
// (toldSince). Without a base (B = M) the change is everything since the map's
// commit, as the recording after a landing reads it. A test runs only for
// a reason that names it:
//
//   - it executed a function the change edits or removes (every function of
//     a file one of whose imports went or changed, or took a name of the
//     package). Where the change is
//     judged from its base (Input.Blocks) and the map holds the blocks the
//     test executed of the function (format 3, blocks.go), a change inside
//     the function's body reaches the test only through a block it
//     executed; where the blocks cannot say (touched), the function does;
//   - it executed a function that names a declaration the change edits or
//     removes: a constant, a variable, a type (its fields, their order, its
//     methods; an exported method that it gains has a rule of its own,
//     below), a field or a method by its name alone in
//     any package that can be handed a value of the type (a selector on an
//     import reads neither, and one that went with its type is looked for
//     only where the test's record is older than its code). A constant, a
//     variable or a type whose own declaration names one changed with it,
//     and so on to the end. The search goes by name, in test files too: a
//     test function that names one is its test, anything else of a test
//     file its package's tests;
//   - its binary links a package whose init functions came, changed or
//     went in a file, that has a new or changed variable whose initialiser
//     calls or receives (inert), or a //go: directive or a build
//     constraint that changed or acts on something else, or a file that
//     lost or swapped an import, or had one take a name of the package, and
//     has an init function or such a variable, changed or not: each runs, or
//     decides what runs, when a process starts, whatever the test executes
//     after.
//     Such an initialiser that is pure in both versions (pure.go: literals,
//     constants, conversions that cannot fail, composite literals, the
//     calls of a short list of the standard library with constant
//     arguments, the names reflect.TypeFor gives a type, and the calls of
//     a function of the workspace whose body only returns such a value of
//     its parameters and constants) registers nothing: it reaches the
//     tests that read its variable (the rule above), and the cheapest test
//     of each binary that links the package only where it may still fail
//     at start, as a pattern that does not compile does. One that looks a
//     name up in the descriptor of a proto file whose generated code the
//     tree does not hold is pure where the proto files only gained
//     declarations, and reaches the tests that can see those too
//     (protoinit.go). An init function
//     that only calls, with arguments that cannot fail, the writers of a
//     listed registry (Registries), in a file
//     with no new or changed variable whose initialiser may run code or
//     fail (inertStrict: anything but literals, names, the names of an
//     imported package, operators that cannot fail, function literals and
//     composite literals whose keys cannot fail to hash), in a package
//     that runs another init function already (one with a call statement,
//     which the compiler keeps), and whose package's imports, gained or
//     lost in any of its files since the map's commit, change no package's
//     place in the order the packages start in, is seen only by the tests
//     that executed the registry's readers, and its start by the cheapest
//     test of each binary that links the package (registryOnly,
//     startup.go). The two narrowed rules judge an initialiser by
//     inertStrict and the rule Live by inert, the looser, so that no
//     selection the rule Live made before is widened;
//   - its binary links a package that imports a package for the first time,
//     and what that links anew may act at start (an init function, an
//     initialiser that may run code or fail by inertStrict, a link
//     directive, cgo, a linked file that is not Go, generated code, or what
//     the source of a package outside the workspace shows of these, or a source
//     that is not at hand: outside.go) or move a package in the order the
//     packages start in
//     (orderKept, startup.go; movers, outside.go; inOrder, schedule.go),
//     and so may an import that any file of the importing package gained
//     or lost since the map's commit, or a file of it that came with a
//     //go: directive other than an embed pattern or that is linked and is
//     not Go (edgeRule), but where the order can be worked out and what acts
//     keeps its place in it; every such binary where the map does not list
//     what it links; but where the code the initialisers run is the listed
//     calls of a pure one, which act on nothing else, and no package moves in
//     that order, only the cheapest test of each binary, and none where they
//     cannot fail (besideListed), but for an initialiser of the importing
//     package, or of one that imports it, that may fail by what the import
//     brought (mayFail);
//   - its binary links a package that gained an import of one that the binary
//     links already, or lost an import, or that a variable's value may give a
//     place in the order the packages start in, or take it (startOrder,
//     startorder.go): where the binary may no longer link a package that acted
//     at start, or where the packages may start in another order and one that
//     starts at another point for it acts then, or reads what another may have
//     changed by then (movers), but where the order can be worked out and
//     those that act start in it as they did (inOrder, schedule.go);
//   - it executed generated code whose source changed: the query of a
//     changed .sql file, or the code of what changed in a .proto file or
//     holds that. One that executed other code of the .proto file, or of
//     another one of the change, is picked where it can meet the change
//     without that (protochange.go has the rule and every fallback to all
//     that executed code of the file). One under testdata, or outside
//     Generated.Proto.Root where the config names one, is a fixture that
//     generates nothing (ProtoSource);
//   - it shows whether what a .proto file generates now, or a package that
//     uses it, still compiles, where no other test does (compileProtos);
//   - it reads the descriptor of a changed .proto file: its test function,
//     or a declaration of the test files that it references, names the
//     variable the generated code declares for it;
//   - it executed, or its test files hold, code that has what a changed .proto
//     file declares at hand, by the registry of descriptors or by the file's, and
//     asks for what changed; or it opened a file that may be generated from it;
//     or it is the cheapest test of a binary with a type written by hand that
//     serves a service and lacks the method of a new rpc (protohand.go);
//   - it executed a function that names a type which gained an exported
//     method, as after any change of the type, where code that was there may
//     see the method: an interface type or a lookup by reflection has its
//     name, the type has the members of another and code selects that name,
//     or the method may decide whether the type, or a struct that embeds it,
//     has any at all; and where what the code outside the repository and
//     generated code ask for is not known. Elsewhere such a test runs only
//     where it may list the methods of a type, or render a template that
//     names this one, or where its record is older than its code and cannot
//     say so; and the cheapest test that compiles the package does
//     (methods.go, which says what the rule does not see);
//   - it executed a package that embeds a changed file or embeds from a
//     directory above it, or that stands for a changed tool (Tooling). A
//     changed file that an unexported //go:embed variable takes reaches
//     only the tests that executed a function that can read the variable,
//     where the package's own source shows every such function: one that
//     names it, or a package-level variable that holds it (embedreaders.go
//     has the rule and every fallback to the whole package: a file added or
//     removed, an exported or escaping variable, an init function or an
//     initialiser that reads it, reflection, a test file that names it or
//     embeds the file, code of the package that a landing changed since the
//     map's commit, a map without the package's functions). Where the change
//     edits the package's code too, it is one that can in either version.
//     One that a test file
//     of the package embeds reaches the package's own tests that name the
//     variable, directly or through other declarations of its test files, or
//     the cheapest of them where none does, and no other test where only
//     test files embed it. A new data file reaches all of them, for one may
//     have looked for it in vain when it was recorded (testEmbedReaders has
//     every other fallback to all of them). It does not see what a test reads
//     in a child process that it starts without -test.run, or by a function of
//     another package that holds that flag, nor by another package that uses an
//     exported declaration of the test files, or names one in a //go:linkname
//     directive (embedreaders.go has every such way). Of a JSON file the
//     config lists as keyed (KeyedEmbeds), a key that came, went or
//     changed its value reaches only the readers' tests that may have
//     asked for it: those of the embedding package, those that executed a
//     function that names the key or one that reads every key, and those
//     of a package whose test files name it (keyed.go);
//   - it opened a changed file, or the nearest directory above a file that
//     was added or removed, or the directory of a package a Go file of which,
//     a test file or another, imports what it did not or no longer imports what
//     it did: asked what a package or its test files import, the go command
//     lists the directory and may answer from its index, without opening a file;
//   - a changed migration or fixture touches what it used of its database
//     (dbuse.go): what its statements scanned, wrote or name, or what
//     depends on that. Seed is a use of every test that seeds its database,
//     but where a migration reaches what Seed uses, the tests the kit seeds
//     by the same rows (the kit's Seed) are answered for by one stand-in:
//     the cheapest that no rule but the database's picked, in the change or
//     in the files since the map's commit (the cheapest test of a binary
//     that the rule of init functions above picks for its start is none).
//     Of the others only those run that used what Seed's writes reach
//     (dbuse.go has every fallback). Where the record is older than the code
//     the test runs, the names in that code count beside it (olduse.go);
//   - its own test function changed, or that of a test whose name it hands
//     on in a package whose test files start a test in a child process
//     (startsTests); it names, directly or through other declarations of its
//     package's test files, a declaration of a test file of its package that
//     changed outside the test functions
//     (testrefs.go has the rule, and every fallback to all of the
//     package's tests: a file that came or went, TestMain, an init function
//     or an initialiser that runs at start, an import that leaves the
//     binary, one that enters it with something to run at start, one that
//     may change the order the packages start in (testImport, testLeft,
//     startup.go; inOrder, schedule.go), a directive, a build constraint, a method of a type of
//     the package's own code, a //go:linkname directive or cgo); it is the
//     cheapest of its package, a test file of which gained an import and has
//     a variable that may fail at start by it; or a file under its package no
//     test opened;
//   - a changed Go file is part of what one test process builds for the
//     others (Shared: the database template, the pool, the migrator): it
//     reaches every test that stands on what was built, whichever test's
//     recording happened to hold the building, unless the change is to the
//     bodies of functions alone and the share's builders reach none of
//     them by name (builders.go); of what the kit's holder
//     builds, where the map holds what the holder of the test's package
//     executed (Map.Holders), only a change the holder executed (held.go);
//   - a changed function is one a test was seen to execute in one recording
//     and not in another, both of which passed (Map.Sometimes; a mark that a
//     landing made by rewriting the test goes where no test needs it,
//     Rewritten): it reaches
//     every test that executed its package; a changed Go file lies in a
//     package of which the test executed a function the tree no longer has
//     under that name, and no recording says what it executes there now
//     (Test.Lost);
//   - the map does not hold it (a new test), or holds it as failed, as one
//     that skipped itself, or as one whose record is not whole (ReadsLost,
//     ChildLost).
//
// Where the selection cannot tell, the test runs. Everything runs only
// where no map can know (FullRun): the module files and the workspace, the
// tools that generate code, every script and workflow between the job and
// its go test (the workflow that records the map for the recording alone:
// the gate never runs it), the selector (its test files left out: each is
// built into its own package's test binary alone), and a map that is
// missing, of another format, of another module, or of a commit the trunk
// does not hold. A rule leaves out the files its Except names, and no rule
// takes a Go file of a package whose change is in its comments alone
// (CommentsOnly): each is judged as any file is. A project file
// (project.json) runs every test of the module it is the project of, or
// lies above or inside, and of no other module (ProjectOf): its targets
// decide how its own tests run. So it does not where the change leaves how
// they run as it was (SameRuns), as a new input of its target test does.
// Where no test opened such a file, it does not reach the tests of the
// package it stands in either, as another file does; one in testdata does.
// A project file the config lists under fullRun runs every test everywhere,
// as nx.json there does, but where the change is in comments and in inputs
// that only grew, where the new ones name files that the change does not touch
// and no generator has the file itself among its inputs by name (onlyGrew).
//
// For a file that decides merely how the tests run, one green run of every
// test is enough (Rule.Once): where an earlier commit of the change was tested
// in full for the file, and all that this commit changed is still as it was
// there, or where a later run of the change is of every test before it lands
// (Input.Proven), the file is judged as any file is. So is one that the gate
// alone reads (Rule.GateOnly) in the run after a merge that runs every test
// and records what the landing reaches (Input.RunsRest): how a test is
// recorded does not depend on the file.
//
// The recording after a landing records the tests the landing reaches, by
// the same selection, function by function and never block by block, and
// carries the others from the map before (Carry): every test that executed
// a function the landing changed is recorded on the function's new text,
// so no carried record holds blocks of a text the tree no longer has. A
// carried record must also say all that the test executes from then on, and
// the map all that its binary links. So the plan of such a recording
// (Input.Carries) picks tests that the landing does not reach yet, but whose
// process runs more of the workspace at start than it did: every test whose
// binary runs an initialiser that calls a function of the workspace, pure as
// it may be, where the initialiser or what it names is new or changed, or an
// init function, new or changed, that registers into a listed registry; and
// one test where a binary links a package anew and nothing else is recorded
// (relink).
// Every test is recorded together when the selection says every test, and
// again when that was last done too long ago (FullAt). A test recorded
// again keeps what it was seen to execute before: what a test executes
// differs from run to run. The tests a recording leaves out may run plainly
// beside it (testimpact plan -rest and run -rest): one that failed or
// skipped itself there is picked from then on as one whose recording did
// (Test.Plain), and the map says which commit every test last ran together
// on, recorded or not (Map.RanCommit).
//
// A plan says, with each pick, the first reason found and how many more
// there are; written with plan -attribution, it also lists every reason of
// each pick and every reason the files since the map's commit gave a test
// picked for an older record (Pick.All, Pick.Stale, Plan.PickReasons).
//
// In shadow (Compare) the gate runs every test and holds the plan against
// the run: a failed test the plan had not picked is a MISS, unless a
// stand-in answered for its Seed (Plan.SeedDropped) and the two failed in
// Seed alike in that run (SeedFailure): that one is ANSWERED. The recording
// of every test that takes the place of a plan (testimpact backstop) holds
// it so too; the run after a merge never answers so, for the stand-in ran
// in the gate and passed.
package testimpact

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"maps"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/forgecart/test-impact/internal/fail"
)

// The failure codes of the package.
const (
	// CodeMap is a map that cannot be read or written.
	CodeMap fail.Code = "testimpact.map"
	// CodeProfile is a coverage profile that cannot be read.
	CodeProfile fail.Code = "testimpact.profile"
)

// Format is the version of the map's layout: 3, which keeps for each test
// the blocks it executed of each function (blocks.go). A map of format 2,
// which holds the functions alone, is read as before, every rule deciding
// by the function. A map of another format is not read: the gate then runs
// every test.
const Format = 3

// formatFuncs is the format before the blocks.
const formatFuncs = 2

// MaxBytes bounds a map as it is read, unzipped: far above any map seen so
// far. A larger one is refused before it fills the memory.
const MaxBytes = 512 << 20

// VarsFunc names what a file executes outside every function: the function
// literals of its package-level variables.
const VarsFunc = "(vars)"

// Map is what the tests of one module did when they were recorded.
type Map struct {
	// Format is the layout's version (Format).
	Format int `json:"format"`
	// Commit is the commit the tests ran on.
	Commit string `json:"commit"`
	// Module is the directory of the module whose tests it holds, "e2e".
	Module string `json:"module"`
	// FullCommit and FullAt say when every test was last recorded together
	// (RFC 3339, UTC): a recording after a landing records the tests the
	// landing reaches and carries the others from the map before it
	// (Carry), and carries these two with them.
	FullCommit string `json:"fullCommit,omitempty"`
	FullAt     string `json:"fullAt,omitempty"`
	// RanCommit is the commit every test last ran together on, some of them
	// recorded and the others plainly (testimpact plan -rest and run -rest):
	// the landings after it are those a failed test of the next run may be
	// of. It is older than FullCommit where a test of that recording has no
	// result. Empty in a map whose tests never ran plainly: FullCommit then
	// says it.
	RanCommit string `json:"ranCommit,omitempty"`
	// RecordedAt says when the recording that wrote the map wrote it (RFC
	// 3339, UTC), whether it recorded tests or only carried the map before
	// to its commit (testimpact merge and import set it). The recording
	// after a landing waits while the newest map is younger than its least
	// age (testimpact plan -min-age); a map without it counts as old. A
	// commit's date cannot stand for it: a commit can land hours after it
	// was made. The selection never reads it.
	RecordedAt string `json:"recordedAt,omitempty"`
	// Imported is set for a map of tests that are no Go tests (testimpact
	// import): each ran against a Go program, and the map holds what that
	// program executed. What a change to the tests' own files reaches is
	// not in it: whoever runs those tests answers that, and Select answers
	// for changes to the Go side alone.
	Imported bool `json:"imported,omitempty"`
	// Variant is the variant a shard was recorded in (testimpact record
	// -variant, Config.Variants); "" for the plain pass, and in a map that
	// Merge made.
	Variant string `json:"variant,omitempty"`
	// Shard says which part of its pass a shard holds, as it was told when it
	// was recorded: "<k>/<n>" for shard k of the n that the pass was dealt over
	// (testimpact record -shard), ShardNamed for packages it was given by name.
	// Merge learns from it whether a shard of a pass is lost (passes.go). Empty
	// in a shard of a version that did not say it, and in a map that Merge made.
	Shard string `json:"shard,omitempty"`
	// Variants are the variants whose recordings the map holds beside the
	// plain pass's, sorted: each test holds what it did in every pass
	// recorded together (Merge). A plan for a variant the map does not
	// hold has no record of what only the variant runs. Absent from a map
	// of the plain pass alone, as from every map before variants.
	Variants []string `json:"variants,omitempty"`
	// Funcs are the functions of the workspace that some recorded test
	// binary could have executed, each "<file>#<function>", sorted; a test
	// names the ones it executed by their place here.
	Funcs []string `json:"funcs"`
	// Tests are the recorded tests, sorted by package and name.
	Tests []Test `json:"tests"`
	// Packages are the packages of the workspace the module's tests build
	// with, by directory.
	Packages map[string]Package `json:"packages"`
	// Paths are the import paths of every package some test binary links,
	// the standard library's and other modules' among them, sorted; Linked
	// names, for each package of the module with tests, by directory, the
	// ones its test binary links, by their place in Paths.
	Paths  []string         `json:"paths,omitempty"`
	Linked map[string][]int `json:"linked,omitempty"`
	// Sometimes are the functions, by their place in Funcs, that one
	// recording of a test showed executed and another of the same test did
	// not, both of which passed (Carry): a background pass that fired or
	// did not. A change to one reaches every test that executed its
	// package, whichever recording happened to hold it. A function that is
	// one only because a landing rewrote a test, and that no test needs to
	// be one, is left out (Rewritten).
	Sometimes []int `json:"sometimes,omitempty"`
	// CoverVersion is the version of what the recorder records of a test's
	// coverage (CoverVersion) that the map's tests were recorded at: the
	// oldest of them, where a carried test was recorded at an older one
	// (Carry). A map without it was recorded before the versions were
	// kept, and counts as older than every version.
	CoverVersion int `json:"coverVersion,omitempty"`
	// Catalog is the catalog of the tests' database; nil in a map recorded
	// without the kit's use, whose migrations and fixtures are then read
	// as any other file a test opened (dbuse.go).
	Catalog *Catalog `json:"catalog,omitempty"`
	// Catalogs are the catalogs of the databases of a named kind
	// (Database.Kinds of the config), by kind; nil in a map of one
	// database. A kind without one is read as a map without a catalog is.
	Catalogs map[string]*Catalog `json:"catalogs,omitempty"`
	// Blocks are the blocks of each function of Funcs, at the function's
	// place; nil for a function no test's record names blocks of (none
	// executed it, or the recording could not lay it out: code outside
	// every function declaration, a function a file declares twice), and
	// empty in a map without blocks (blocks.go). A holder's record (Holders)
	// names blocks as a test's does.
	Blocks []*FuncBlocks `json:"blocks,omitempty"`
	// Holders are what the holder of each package (the config's kit.hold)
	// executed, sorted by package, where the recording kept it (the
	// config's kit.hold.coverVar): its functions and their blocks, by the
	// places of Funcs and of each function's FuncBlocks.Seen, as a test's
	// record names them. Absent from a map recorded before holders were
	// kept, and for a package whose holder wrote no coverage: a change to
	// what the holder builds then reaches the package's tests as before
	// (held.go).
	Holders []Holder `json:"holders,omitempty"`
	// Methods are what the code of the test binaries that is in no tree of
	// the repository asks of the methods of a type; nil where the recording
	// could not read it all, and in a map recorded before it was kept: an
	// exported method that a type gains is then a change of the type, as any
	// other (methods.go).
	Methods *Methods `json:"methods,omitempty"`
	// passes are what the shards that Merge put together say of each test in
	// each pass, for Carry (passes.go); nil for a recording of one pass, and in
	// a map that was read.
	passes passRecords
}

// CoverVersion is the version of what the recorder records of a test's
// coverage (Map.CoverVersion) this selector writes: 3, what the test's
// process executed and what the processes of the test's binary it started
// did, however each ended, and in Test.Read what was opened below a directory of
// generated code; at version 2 nothing of that but the outermost of these
// directories, where the test listed it; at version 1, of those processes only
// what the ones that called os.Exit wrote out. A recording at another version than
// the map before's can show a test executing more than it was seen to
// before without the test doing anything else: Carry does not read that as
// a function the test executes only sometimes.
const CoverVersion = 3

// HolderVersion is the version of a holder's record (Holder.Version) this
// selector writes and reads: 1, what the holder executed when it was last
// recorded, block by block, from its start to its end. A record of another
// version is not read: the package's tests are then judged as without one.
const HolderVersion = 1

// Holder is what one package's holder executed: the process of the
// package's test binary that holds the kit's fixture for the package's test
// processes (the config's kit.hold), from its start to its end.
type Holder struct {
	// Version is the version of the record (HolderVersion).
	Version int `json:"version"`
	// Package is the directory of the package, "e2e/orders".
	Package string `json:"package"`
	// Executed and Seen are what it executed, as a test's (Test.Executed,
	// Test.Seen).
	Executed []int `json:"executed"`
	Seen     []int `json:"seen,omitempty"`
	// Lost are the package directories of functions an earlier recording
	// showed it executed and that the tree no longer has under that name: all
	// of them, where a test's are those alone of which no recording says what
	// it executes there now (Test.Lost).
	Lost []string `json:"lost,omitempty"`
}

// record returns the holder as a test's record of what it executed, for
// what reads the one as the other.
func (h Holder) record() Test {
	return Test{Package: h.Package, Executed: h.Executed, Seen: h.Seen, Lost: h.Lost}
}

// Test is one top-level test and what it did.
type Test struct {
	// Package is the directory of the test's package, "e2e/orders".
	Package string `json:"package"`
	// Name is the test function's name.
	Name string `json:"name"`
	// Millis is how long the test took when it was recorded, its process's
	// start included: alone, or beside as many other tests as Beside says.
	Millis int64 `json:"millis"`
	// Passed is false for a test that failed when recorded: what it did is
	// then not trusted, and the test is always selected.
	Passed bool `json:"passed"`
	// Skipped is true for a test that skipped itself when recorded: it
	// executed too little to judge a change by, and is always selected.
	Skipped bool `json:"skipped,omitempty"`
	// ReadsLost is true when the test opened more files than the recorder
	// could follow; the test is then always selected.
	ReadsLost bool `json:"readsLost,omitempty"`
	// ChildLost is true when a process of its test binary that the test
	// started left no coverage, as one that is killed leaves none: what it
	// executed is not in Executed, and the test is always selected.
	ChildLost bool `json:"childLost,omitempty"`
	// Executed are the places in Map.Funcs of the functions it executed,
	// ascending.
	Executed []int `json:"executed"`
	// Seen says, for the function at the same place of Executed, which of
	// its blocks the test executed: the place of the set in the function's
	// FuncBlocks.Seen, or -1 where that is not known (the function has no
	// blocks in the map, or the test's record of it is of another text of
	// the function). Empty where it is known of none.
	Seen []int `json:"seen,omitempty"`
	// Read are the tracked files it opened, and the directories it opened,
	// each of those with a closing slash; sorted. A file that a build put into
	// a directory of generated code (generated.dirs) is not tracked, and "*"
	// stands in the place of its name. A test recorded beside
	// other tests also holds here what they opened while it ran: no notice
	// of an open names the process that made it (cmd/testimpact,
	// ledger.go), so Read never lacks an open of the test and may hold
	// more.
	Read []string `json:"read,omitempty"`
	// ReadBeside are those of Read that the test was only ever seen to
	// open while it ran beside other tests: opened by it or by one of
	// them. The others it opened itself, alone. The selection reads Read;
	// this only keeps an SQL file the test was merely handed from standing
	// for the names of the test's own statements (usetext.go, nameUse),
	// and a recording sizes a test by what it opened itself. Sorted.
	ReadBeside []string `json:"readBeside,omitempty"`
	// Lost are the package directories of functions an earlier recording
	// showed the test executed and that the tree no longer has under that
	// name (moved, renamed, in a file that does not parse), where which
	// function it executes there now is not known: any change to a Go file of
	// the package selects it. A recording that runs the test to its end on the
	// tree without the function, in every pass that may have executed it, says
	// it, and lists none but those of LostSometimes and those of a function a
	// block of which a test executes only sometimes (FuncBlocks.Sometimes); one
	// in which the test fails, skips itself or loses a process (ChildLost) in
	// one of these passes, or that lost a shard of one, does not. Its next
	// recording clears them.
	Lost []string `json:"lost,omitempty"`
	// LostSometimes are those of Lost that stand alone for functions a test
	// executes only sometimes (Map.Sometimes): that one recording of the test
	// lacks such a function does not say that the test left it. They select it
	// as the others do, but not at the level sometimes=function.
	LostSometimes []string `json:"lostSometimes,omitempty"`
	// Idle are the passes of the map, the plain one as "" and the others by
	// their variant (Map.Variants), that do not run the test: none of their
	// recordings ran it, or the last one left it out (passes.go). A recording
	// says what the test executes in place of a function that went (Lost)
	// without them. None in a map of the plain pass alone, and in one of a
	// version that did not list them: any pass of the map may then have run the
	// test.
	Idle []string `json:"idle,omitempty"`
	// DB is what the test used of the databases the kit handed it; nil for
	// a test that held none, and in a map recorded without the kit's use
	// (dbuse.go).
	DB *DBUse `json:"db,omitempty"`
	// DBs is what the test used of the databases of a named kind
	// (Database.Kinds of the config), by kind, as DB is of the unnamed
	// one; nil for a test that held none.
	DBs map[string]*DBUse `json:"dbs,omitempty"`
	// PeakKiB is the most memory the test's processes held when it was
	// recorded, in KiB, and CPUMillis the processor time they took, user
	// and system: what the next recording sizes the test by when it runs
	// tests side by side. Zero where a recording did not measure them. The
	// selection never reads them.
	PeakKiB   int64 `json:"peakKiB,omitempty"`
	CPUMillis int64 `json:"cpuMillis,omitempty"`
	// Beside is the most other tests that ran at one time while the test
	// was recorded; zero for a test recorded alone.
	Beside int `json:"beside,omitempty"`
	// Share is the test's share of the time its recording took, in
	// milliseconds, where it ran beside others: each moment of its run
	// counted by one part in as many tests as ran at that moment. The
	// shares of the tests that ran together add up to the time they took
	// together, which their Millis, each a test's own time, do not. Zero
	// for a test recorded alone: its share is its time.
	Share int64 `json:"share,omitempty"`
	// Alone marks a test that failed when it was recorded beside other
	// tests and passed when it was recorded again alone: a recording runs
	// it alone from then on, and keeps the mark while it passes.
	Alone bool `json:"alone,omitempty"`
	// PlainMillis is what the test took when it last ran plainly (testimpact
	// run -rest), in milliseconds: its part of the time its shard's plain
	// runs took together, the building of their binaries with it. Zero for a
	// test that never ran so. The next recording deals the tests it leaves
	// out by it; the selection never reads it.
	PlainMillis int64 `json:"plainMillis,omitempty"`
	// Plain marks a test that Passed and Skipped are of its last plain run
	// for, which came after its recording and in which it failed or skipped
	// itself. Its next recording clears it.
	Plain bool `json:"plain,omitempty"`
	// SeedFailure is how the test failed in Seed in the recording of a
	// shard (SeedFailure): testimpact merge hands it to backstop, which
	// holds it against a stand-in's (Plan.SeedStandIns), and writes no map
	// that holds it.
	SeedFailure string `json:"seedFailure,omitempty"`
	// Output is the end of what the test printed when it failed in the
	// recording of a shard, without the secrets of its environment
	// (cmd/testimpact, printed.go): testimpact merge hands it to tell, and
	// writes no map that holds it.
	Output string `json:"output,omitempty"`
}

// Cost is what the map before says a test cost when it was recorded: what
// a recording's plan hands the recording, which sizes each test by it.
type Cost struct {
	// Millis, PeakKiB, CPUMillis and Share are the test's (Test).
	Millis    int64 `json:"millis,omitempty"`
	PeakKiB   int64 `json:"peakKiB,omitempty"`
	CPUMillis int64 `json:"cpuMillis,omitempty"`
	Share     int64 `json:"share,omitempty"`
	// Reads is the number of files and directories the test opened itself
	// (Test.Read without Test.ReadBeside).
	Reads int `json:"reads,omitempty"`
	// Alone is the map's mark of a test that failed beside other tests
	// and passed alone (Test.Alone). Failed is set for a test the map
	// holds as failed, or as one that opened more files than the recorder
	// could follow. A recording runs a test of either kind with no other
	// beside it.
	Alone  bool `json:"alone,omitempty"`
	Failed bool `json:"failed,omitempty"`
	// PlainMillis is the test's (Test.PlainMillis).
	PlainMillis int64 `json:"plainMillis,omitempty"`
	// Blank is set for a test whose record names no function it executed:
	// nothing in it shows that the test's process left a coverage profile,
	// which the first test of a binary is chosen for (cmd/testimpact,
	// pool.first).
	Blank bool `json:"blank,omitempty"`
}

// Wall is what the test took of its recording's time, in milliseconds: its
// share where it ran beside others, its own time where it ran alone. A
// recording is dealt over its shards, and its shards are counted, by this:
// tests that ran side by side each took longer than they would have alone,
// and all of them together less.
func (c Cost) Wall() int64 {
	if c.Share > 0 {
		return c.Share
	}
	return c.Millis
}

// plainShare is the part of a test's recorded time its plain run is taken
// for while no plain run of it was timed: measured on a large workspace, a
// recording takes about four times what go test takes for the same tests,
// the building of the binaries included.
const plainShare = 4

// Plain is what the test is taken to cost when it runs plainly, in
// milliseconds: what its last plain run took, else a part (plainShare) of
// its recorded time.
func (c Cost) Plain() int64 {
	if c.PlainMillis > 0 {
		return c.PlainMillis
	}
	return c.Wall() / plainShare
}

// Costs returns the cost of every test of tests (by package directory) the
// map holds, by the test's ID.
func (m *Map) Costs(tests map[string][]string) map[string]Cost {
	costs := map[string]Cost{}
	for _, t := range m.Tests {
		if !slices.Contains(tests[t.Package], t.Name) {
			continue
		}
		costs[t.ID()] = Cost{
			Millis: t.Millis, PeakKiB: t.PeakKiB, CPUMillis: t.CPUMillis, Share: t.Share,
			Reads: max(len(t.Read)-len(t.ReadBeside), 0), Alone: t.Alone, Failed: !t.Passed || t.ReadsLost,
			Blank: len(t.Executed) == 0, PlainMillis: t.PlainMillis,
		}
	}
	return costs
}

// Package is a package of the workspace as the recording saw it.
type Package struct {
	// Imports are the directories of the workspace's packages it imports,
	// its tests' imports included.
	Imports []string `json:"imports,omitempty"`
	// Embeds are the files it embeds.
	Embeds []string `json:"embeds,omitempty"`
	// Patterns are its //go:embed patterns, relative to its directory, as
	// go list gives them. A recording that knows them says exactly which
	// new file the package would embed; one without them is answered from
	// Embeds, by the directories the embedded files stand in.
	Patterns []string `json:"patterns,omitempty"`
	// Builds say of a package whose code the repository does not hold
	// (Generated.Dirs of the config) all that it imports, packages outside the
	// workspace too, in each build of the tests (ImportsOfBuilds): the order
	// the packages of a test binary start in hangs on that. nil for any other
	// package, and in a map that was recorded before the maps told it.
	Builds []BuildImports `json:"builds,omitempty"`
}

// SetLinked notes what each test binary links: links holds, by the
// directory of a package with tests, the import paths its binary links.
func (m *Map) SetLinked(links map[string][]string) {
	set := map[string]bool{}
	for _, paths := range links {
		for _, importPath := range paths {
			set[importPath] = true
		}
	}
	m.Paths = make([]string, 0, len(set))
	for importPath := range set {
		m.Paths = append(m.Paths, importPath)
	}
	sort.Strings(m.Paths)
	place := make(map[string]int, len(m.Paths))
	for at, importPath := range m.Paths {
		place[importPath] = at
	}
	m.Linked = map[string][]int{}
	for dir, paths := range links {
		places := make([]int, 0, len(paths))
		for _, importPath := range paths {
			places = append(places, place[importPath])
		}
		slices.Sort(places)
		m.Linked[dir] = slices.Compact(places)
	}
}

// links returns what SetLinked noted, by directory.
func (m *Map) links() map[string][]string {
	links := map[string][]string{}
	for dir, places := range m.Linked {
		paths := make([]string, 0, len(places))
		for _, at := range places {
			paths = append(paths, m.Paths[at])
		}
		links[dir] = paths
	}
	return links
}

// Slug names a module where a slash cannot stand, in an artifact's or a
// file's name: its directory with a dash for each slash ("libs-orders").
func Slug(module string) string { return strings.ReplaceAll(module, "/", "-") }

// ID names a test across packages: "<package> <name>".
func (t Test) ID() string { return t.Package + " " + t.Name }

// FuncKey names a function of a file: "<file>#<function>".
func FuncKey(file, function string) string { return file + "#" + function }

// splitKey returns the file and the function of a key of Map.Funcs.
func splitKey(key string) (file, function string) {
	file, function, _ = strings.Cut(key, "#")
	return file, function
}

// Write writes the map as gzipped JSON.
func (m *Map) Write(w io.Writer) error {
	zipped := gzip.NewWriter(w)
	if err := json.NewEncoder(zipped).Encode(m); err != nil {
		return fail.Wrap(err, CodeMap, "write the map")
	}
	if err := zipped.Close(); err != nil {
		return fail.Wrap(err, CodeMap, "write the map")
	}
	return nil
}

// Read reads a map written by Write and refuses one of another format.
func Read(r io.Reader) (*Map, error) {
	unzipped, err := gzip.NewReader(r)
	if err != nil {
		return nil, fail.Wrap(err, CodeMap, "the map is not gzipped JSON")
	}
	data, err := io.ReadAll(io.LimitReader(unzipped, MaxBytes+1))
	if err != nil {
		return nil, fail.Wrap(err, CodeMap, "read the map")
	}
	if len(data) > MaxBytes {
		return nil, fail.Newf(CodeMap, "the map is larger than %d bytes unzipped", MaxBytes)
	}
	var m Map
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fail.Wrap(err, CodeMap, "read the map")
	}
	if m.Format != Format && m.Format != formatFuncs {
		return nil, fail.Newf(CodeMap, "the map has format %d, this selector reads formats %d and %d", m.Format, formatFuncs, Format)
	}
	for _, t := range m.Tests {
		for _, at := range t.Executed {
			if at < 0 || at >= len(m.Funcs) {
				return nil, fail.Newf(CodeMap, "the map's test %s names function %d of %d", t.ID(), at, len(m.Funcs))
			}
		}
	}
	for _, h := range m.Holders {
		for _, at := range h.Executed {
			if at < 0 || at >= len(m.Funcs) {
				return nil, fail.Newf(CodeMap, "the map's holder of %s names function %d of %d", h.Package, at, len(m.Funcs))
			}
		}
	}
	for _, at := range m.Sometimes {
		if at < 0 || at >= len(m.Funcs) {
			return nil, fail.Newf(CodeMap, "the map marks function %d of %d", at, len(m.Funcs))
		}
	}
	for dir, places := range m.Linked {
		for _, at := range places {
			if at < 0 || at >= len(m.Paths) {
				return nil, fail.Newf(CodeMap, "the map's package %s links path %d of %d", dir, at, len(m.Paths))
			}
		}
	}
	if problem := m.checkBlocks(); problem != "" {
		return nil, fail.New(CodeMap, problem)
	}
	return &m, nil
}

// ReadBytes is Read over data.
func ReadBytes(data []byte) (*Map, error) { return Read(bytes.NewReader(data)) }

// Recorded is one test as a recording hands it over: what it executed by
// name rather than by place.
type Recorded struct {
	Test
	// Funcs are the keys of the functions it executed.
	Funcs []string
	// Seen are the blocks it executed of the function at the same place of
	// Funcs, as a set of the function's layout (FuncBlocks.Seen), "" where
	// that is not known; nil where it is known of none.
	Seen []string
	// Holder marks the record of the holder of the package Package
	// (Map.Holders), which is no test: Name is empty, and of Test only
	// what it executed and Lost are read.
	Holder bool
}

// Build makes a map from recorded tests. known are the keys of every
// function the test binaries held, executed or not.
func Build(commit, module string, known []string, tests []Recorded, packages map[string]Package) *Map {
	return BuildBlocks(commit, module, known, tests, packages, nil)
}

// executions sorts a test's functions by their place, each with its set.
type executions struct {
	places []int
	sets   []string
}

func (e executions) Len() int           { return len(e.places) }
func (e executions) Less(i, j int) bool { return e.places[i] < e.places[j] }
func (e executions) Swap(i, j int) {
	e.places[i], e.places[j] = e.places[j], e.places[i]
	e.sets[i], e.sets[j] = e.sets[j], e.sets[i]
}

// BuildBlocks is Build for a recording that kept the blocks: layouts says
// where the blocks of each function stand, by the function's key, and each
// test which of them it executed (Recorded.Seen). A set that is not of its
// function's layout is not kept: of that function the map then says only
// that the test executed it.
func BuildBlocks(commit, module string, known []string, tests []Recorded, packages map[string]Package, layouts map[string]Layout) *Map {
	set := map[string]bool{}
	for _, key := range known {
		set[key] = true
	}
	for _, t := range tests {
		for _, key := range t.Funcs {
			set[key] = true
		}
	}
	funcs := make([]string, 0, len(set))
	for key := range set {
		funcs = append(funcs, key)
	}
	sort.Strings(funcs)
	place := make(map[string]int, len(funcs))
	for i, key := range funcs {
		place[key] = i
	}
	m := &Map{Format: Format, Commit: commit, Module: module, Funcs: funcs, Packages: packages}
	for key, layout := range layouts {
		if at, ok := place[key]; ok && len(layout.At)%2 == 0 {
			if m.Blocks == nil {
				m.Blocks = make([]*FuncBlocks, len(funcs))
			}
			m.Blocks[at] = &FuncBlocks{Sum: layout.Sum, At: layout.At}
			if layout.Sometimes != "" && validSet(layout.Sometimes, len(layout.At)/2) {
				m.Blocks[at].Sometimes = layout.Sometimes
			}
		}
	}
	// The tests in the map's order, so that the sets of a function stand in
	// the same order whatever order the recording handed the tests over in.
	// A package's holder recorded in more than one part or pass is one
	// record, of what it executed in any of them.
	tests = joinHolders(tests)
	sort.SliceStable(tests, func(i, j int) bool { return tests[i].ID() < tests[j].ID() })
	// sets are the places of each function's sets in its FuncBlocks.Seen.
	sets := map[int]map[string]int{}
	for _, t := range tests {
		test := t.Test
		done := executions{places: make([]int, 0, len(t.Funcs)), sets: make([]string, 0, len(t.Funcs))}
		for i, key := range t.Funcs {
			done.places = append(done.places, place[key])
			if i < len(t.Seen) {
				done.sets = append(done.sets, t.Seen[i])
			} else {
				done.sets = append(done.sets, "")
			}
		}
		sort.Stable(done)
		test.Executed, test.Seen = done.places[:0], nil
		var seen []int
		some := false
		for i, at := range done.places {
			if i > 0 && at == done.places[i-1] {
				// A function named twice: the blocks of both, or not known.
				done.sets[len(test.Executed)-1] = joinSets(done.sets[len(test.Executed)-1], done.sets[i])
				continue
			}
			done.sets[len(test.Executed)] = done.sets[i]
			test.Executed = append(test.Executed, at)
		}
		for i, at := range test.Executed {
			set := -1
			if m.Blocks != nil && m.Blocks[at] != nil && done.sets[i] != "" && validSet(done.sets[i], len(m.Blocks[at].At)/2) {
				places := sets[at]
				if places == nil {
					places = map[string]int{}
					sets[at] = places
				}
				had, ok := places[done.sets[i]]
				if !ok {
					had = len(m.Blocks[at].Seen)
					places[done.sets[i]] = had
					m.Blocks[at].Seen = append(m.Blocks[at].Seen, done.sets[i])
				}
				set, some = had, true
			}
			seen = append(seen, set)
		}
		if some {
			test.Seen = seen
		}
		if t.Holder {
			m.Holders = append(m.Holders, Holder{Version: HolderVersion, Package: test.Package, Executed: test.Executed, Seen: test.Seen, Lost: test.Lost})
			continue
		}
		sort.Strings(test.Read)
		test.Read = slices.Compact(test.Read)
		test.ReadBeside = among(test.ReadBeside, test.Read)
		m.Tests = append(m.Tests, test)
	}
	// The blocks of a function no test's record names a set of answer for
	// no test: they are not kept.
	kept := false
	for at, blocks := range m.Blocks {
		if blocks != nil && len(blocks.Seen) == 0 {
			m.Blocks[at] = nil
		}
		kept = kept || m.Blocks[at] != nil
	}
	if !kept {
		m.Blocks = nil
	}
	return m
}

// joinHolders returns a copy of recs in which each package has at most one
// holder's record, at the place of its first: what any of them executed
// (joinPasses; BuildBlocks joins a function named twice).
func joinHolders(recs []Recorded) []Recorded {
	out := make([]Recorded, 0, len(recs))
	at := map[string]int{}
	for _, rec := range recs {
		if !rec.Holder {
			out = append(out, rec)
			continue
		}
		if i, ok := at[rec.Package]; ok {
			out[i] = joinPasses(out[i], rec)
			continue
		}
		at[rec.Package] = len(out)
		out = append(out, rec)
	}
	return out
}

// holderRecord returns the record of a holder of m as a recording hands it
// over: what it executed by name.
func holderRecord(m *Map, h Holder) Recorded {
	t := h.record()
	rec := Recorded{Test: t, Holder: true}
	for i, f := range t.Executed {
		rec.Funcs = append(rec.Funcs, m.Funcs[f])
		if len(t.Seen) > 0 {
			rec.Seen = append(rec.Seen, m.seen(t, i))
		}
	}
	return rec
}

// among returns those of files that all (sorted) holds, sorted and each
// once; nil for none.
func among(files, all []string) []string {
	var out []string
	for _, file := range files {
		if _, found := slices.BinarySearch(all, file); found {
			out = append(out, file)
		}
	}
	sort.Strings(out)
	return slices.Compact(out)
}

// without returns those of files that not does not hold; nil for none.
func without(files, not []string) []string {
	var out []string
	for _, file := range files {
		if !slices.Contains(not, file) {
			out = append(out, file)
		}
	}
	return out
}

// Merge folds the maps of a recording's shards into one. The shards must be
// of one commit and one module; a test recorded twice in one pass is
// refused. A test recorded in more than one pass, the plain one and the
// variants (Map.Variant), holds what it did in all of them (joinPasses):
// what its pass alone runs is code a change to which reaches the test, and
// its plans run it in every pass. The packages and what each test binary
// links are joined the same way: a variant's build may import and link
// more, and so is what each package's holder executed (Map.Holders).
func Merge(shards []*Map) (*Map, error) {
	if len(shards) == 0 {
		return nil, fail.New(CodeMap, "no shard to merge")
	}
	first := shards[0]
	var known []string
	var tests []Recorded
	packages := map[string]Package{}
	// seen are the tests recorded so far, by pass and ID; at the place of
	// each test's record in tests, by ID.
	seen := map[string]bool{}
	at := map[string]int{}
	variants := map[string]bool{}
	passes := passRecords{}
	// The shards are of one commit: a function has one layout in all of
	// them. One that two shards lay out differently has none in the map.
	layouts := map[string]Layout{}
	differ := map[string]bool{}
	for _, shard := range shards {
		if shard.Commit != first.Commit || shard.Module != first.Module {
			return nil, fail.Newf(CodeMap, "the shards are of %s at %s and of %s at %s: one recording has one commit and one module",
				first.Module, first.Commit, shard.Module, shard.Commit)
		}
		if shard.Variant != "" {
			variants[shard.Variant] = true
		}
		for _, name := range shard.Variants {
			variants[name] = true
		}
		passes.add(shard)
		known = append(known, shard.Funcs...)
		for dir, pkg := range shard.Packages {
			if had, ok := packages[dir]; ok {
				pkg = joinPackage(had, pkg)
			}
			packages[dir] = pkg
		}
		for key, layout := range shard.layouts() {
			if had, ok := layouts[key]; ok && !had.same(layout) {
				differ[key] = true
			}
			layouts[key] = layout
		}
		for _, t := range shard.Tests {
			pass := shard.Variant + " " + t.ID()
			if seen[pass] {
				if shard.Variant != "" {
					return nil, fail.Newf(CodeMap, "two shards of the variant %s recorded the test %s", shard.Variant, t.ID())
				}
				return nil, fail.Newf(CodeMap, "two shards recorded the test %s", t.ID())
			}
			seen[pass] = true
			rec := Recorded{Test: t}
			for i, f := range t.Executed {
				rec.Funcs = append(rec.Funcs, shard.Funcs[f])
				if len(t.Seen) > 0 {
					rec.Seen = append(rec.Seen, shard.seen(t, i))
				}
			}
			if i, ok := at[t.ID()]; ok {
				tests[i] = joinPasses(tests[i], rec)
				continue
			}
			at[t.ID()] = len(tests)
			tests = append(tests, rec)
		}
		// A package's holder runs in every shard and pass that records
		// tests of the package: BuildBlocks joins its records.
		for _, h := range shard.Holders {
			if h.Version == HolderVersion {
				tests = append(tests, holderRecord(shard, h))
			}
		}
	}
	for key := range differ {
		delete(layouts, key)
	}
	m := BuildBlocks(first.Commit, first.Module, known, tests, packages, layouts)
	m.CoverVersion = first.CoverVersion
	for _, shard := range shards {
		m.Imported = m.Imported || shard.Imported
		m.CoverVersion = min(m.CoverVersion, shard.CoverVersion)
	}
	if len(variants) > 0 {
		m.Variants = sortedKeys(variants)
		m.passes = passes
		named := passNames(m)
		for i, t := range m.Tests {
			m.Tests[i].Idle = passes.idle(nil, nil, t.ID(), named)
		}
	}
	links := map[string][]string{}
	for _, shard := range shards {
		for dir, paths := range shard.links() {
			links[dir] = append(links[dir], paths...)
		}
	}
	m.SetLinked(links)
	catalogs := make([]*Catalog, 0, len(shards))
	kinds := map[string][]*Catalog{}
	for _, shard := range shards {
		catalogs = append(catalogs, shard.Catalog)
		for name, c := range shard.Catalogs {
			kinds[name] = append(kinds[name], c)
		}
	}
	for name := range kinds {
		kinds[name] = append(kinds[name], unread(shards, name))
	}
	m.Catalog = joinCatalogs(append(catalogs, unread(shards, ""))...)
	m.Catalogs = joinKindCatalogs(kinds)
	m.Methods = joinMethods(shards)
	return m, nil
}

// joinPasses returns one test's record of two passes (Config.Variants): what
// it executed, opened and used of its databases in either, each function's
// blocks of both (BuildBlocks joins a function named twice). It passed
// where it passed in both, and skipped itself where it did in both: a pass
// in which it ran says what it does, and the gate runs it in that pass as
// it was recorded there. What it cost is the more of the two, for a
// recording sizes each pass's run of it by it.
func joinPasses(a, b Recorded) Recorded {
	out := a
	out.Funcs = append(slices.Clone(a.Funcs), b.Funcs...)
	out.Seen = nil
	if len(a.Seen) > 0 || len(b.Seen) > 0 {
		out.Seen = append(padSets(a.Seen, len(a.Funcs)), padSets(b.Seen, len(b.Funcs))...)
	}
	out.Passed = a.Passed && b.Passed
	out.Skipped = a.Skipped && b.Skipped
	out.ReadsLost = a.ReadsLost || b.ReadsLost
	out.ChildLost = a.ChildLost || b.ChildLost
	out.Alone = a.Alone || b.Alone
	out.Millis, out.PeakKiB, out.CPUMillis = max(a.Millis, b.Millis), max(a.PeakKiB, b.PeakKiB), max(a.CPUMillis, b.CPUMillis)
	out.Share, out.Beside = max(a.Share, b.Share), max(a.Beside, b.Beside)
	// What it opened itself, alone, in either pass is its own; what it was
	// only seen to open beside other tests stays marked so (Test.ReadBeside).
	own := append(without(a.Read, a.ReadBeside), without(b.Read, b.ReadBeside)...)
	out.ReadBeside = without(append(slices.Clone(a.ReadBeside), b.ReadBeside...), own)
	out.Read = append(slices.Clone(a.Read), b.Read...)
	out.Lost = slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(a.Lost), b.Lost...))))
	if len(out.Lost) == 0 {
		out.Lost = nil
	}
	// A directory stands for functions executed only sometimes alone where each
	// of the two that lists it says so.
	out.LostSometimes = nil
	for _, dir := range out.Lost {
		if !a.lostForSure(dir) && !b.lostForSure(dir) {
			out.LostSometimes = append(out.LostSometimes, dir)
		}
	}
	out.DB = unionUse(a.DB, b.DB)
	if out.SeedFailure == "" {
		out.SeedFailure = b.SeedFailure
	}
	if out.Output == "" {
		out.Output = b.Output
	}
	return out
}

// lostForSure reports whether the test lost a function of the package in dir
// (Test.Lost) that is not one a test executes only sometimes
// (Test.LostSometimes).
func (t Test) lostForSure(dir string) bool {
	return slices.Contains(t.Lost, dir) && !slices.Contains(t.LostSometimes, dir)
}

// padSets returns sets with "" for each function of n it does not say the
// blocks of.
func padSets(sets []string, n int) []string {
	out := slices.Clone(sets)
	for len(out) < n {
		out = append(out, "")
	}
	return out[:n]
}

// joinPackage returns what two recordings saw of a package: what either
// saw it import and embed. Two shards of one pass see the same; a
// variant's build may hold more of it.
func joinPackage(a, b Package) Package {
	union := func(x, y []string) []string {
		if len(y) == 0 {
			return x
		}
		if len(x) == 0 {
			return y
		}
		return slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(x), y...))))
	}
	return Package{Imports: union(a.Imports, b.Imports), Embeds: union(a.Embeds, b.Embeds), Patterns: union(a.Patterns, b.Patterns), Builds: joinBuilds(a.Builds, b.Builds)}
}

// Carry makes the map of a landing from the map before it and a recording
// made on the landing's commit (fresh). A recording of the tests the
// landing reaches carries every other test of the map before as it was:
// that holds because of what the plan of such a recording claims
// (Input.Carries), that a test it did not pick executes after the landing
// what its record says. What each binary links is the recording's, which
// lists every binary of the module however few tests it is of; one of no
// test claims that the map before's lists still hold. Imported tests all
// run against one program: what a recording of some says it links holds for
// the carried ones. A recording of every test (all) carries no test.
//
// A test recorded again keeps what the map before says it executed and
// opened, beside what it did this time: a test does not execute the same
// functions every time it runs (a background pass fires or does not, a pool
// is reset or is not), and a function it executes only sometimes is one a
// change to which reaches it. What a test has ever been seen to do only
// grows, but for the functions the tree no longer has. The blocks a test
// executed of a function grow the same way while the function's layout is
// the one its record was made on, and the blocks its two recordings do not
// share are marked as executed only sometimes (FuncBlocks.Sometimes); a
// record made on another text of the function says of it only that the
// test executed it, until the test is recorded again, and then the new
// recording's blocks stand alone.
//
// Marks are made only where both recordings of the test passed: one that
// failed, skipped itself, was stopped or ran out of time ended early, and
// what it executed or did not then is not what the test does from run to
// run. Nor does one say that which lacks what a child executed (ChildLost).
// Its record grows all the same, and the selection picks the test while its
// record says it did not pass or is not whole.
//
// A function a test executed this time and not before is marked only where
// it could have been seen before: the map before holds it (Map.Funcs), and
// was recorded at the recording's coverage version (Map.CoverVersion). A
// function the landing added, or one that a recorder which records more of
// a test showed, says nothing of what the test does from run to run. One
// the test executed before and not this time is marked whatever the
// versions. So is what a test did in one recording alone because the landing
// rewrote it: Rewritten names the marks of these that no test needs.
//
// Of a function that the tree no longer has the record keeps its package alone
// (Test.Lost), and that only where nobody knows what the test executes in its
// place: for a test that was carried, and for one whose recording ended early, as
// above, in a pass that may have run it before (Test.Idle), or lacks the test's
// record of such a pass. A recording that ran the test to its end in all of them says
// what it executes now. But that one recording lacks a function that the map before
// marked as executed only sometimes is what the mark says: its package stays
// (Test.LostSometimes). So does that of a function with a block marked so
// (FuncBlocks.Sometimes): the recording may lack the block by chance, and no mark
// says so of the function that took its place.
//
// One thing goes that a recording does not give again: the mark of a test that
// reads the system catalogs, which runs the test for every migration. It goes
// where the recording has read all that the test ever ran, and nothing of it
// gives the mark any more (joinUse).
//
// What a test of the map before says of the way Seed seeded its databases
// is read once more where the record says it seeded and not how (an older
// kit's): from the blocks it executed of the kit's Seed at a text whose
// blocks are known (Database.LegacySeed of cfg), else as seeded by the
// fixtures, which no stand-in answers for (dbuse.go). What the kit read
// for itself of a map without a catalog is told by cfg's Database too
// (ownReads).
//
// head are the tests the landing's tree has, by package directory: a test
// it no longer has is dropped. gone reports the functions of the map before
// that the tree no longer has; known are the functions of the files the
// landing changed.
func Carry(cfg *Config, previous, fresh *Map, all bool, head map[string][]string, gone func(key string) bool, known []string) (*Map, error) {
	if previous.Module != fresh.Module {
		return nil, fail.Newf(CodeMap, "the map before is of %s, the recording of %s", previous.Module, fresh.Module)
	}
	at := map[string]bool{}
	for dir, names := range head {
		for _, name := range names {
			at[dir+" "+name] = true
		}
	}
	changed := append([]string(nil), known...)
	known = append(known, fresh.Funcs...)
	for _, key := range previous.Funcs {
		if !gone(key) {
			known = append(known, key)
		}
	}
	before := map[string]Test{}
	for _, t := range previous.Tests {
		before[t.ID()] = t
	}
	// sometimes are the functions one recording of a test holds and
	// another does not: those the map before marked, and those this
	// recording shows.
	sometimes := map[string]bool{}
	for _, f := range previous.Sometimes {
		if key := previous.Funcs[f]; !gone(key) {
			sometimes[key] = true
		}
	}
	// could are the functions a test of the map before could have been
	// seen to execute: none where the recording is of another coverage
	// version than the map before.
	could := map[string]bool{}
	if previous.CoverVersion == fresh.CoverVersion {
		for _, key := range previous.Funcs {
			could[key] = true
		}
	}
	homes := homesOf(changed)
	// flickered reports whether a function went that the map before marked as
	// executed only sometimes, and parted whether one went of which it marked a
	// block so.
	branched := map[string]bool{}
	parted := func(key string) bool { return branched[key] }
	marked := map[string]bool{}
	for _, f := range previous.Sometimes {
		marked[previous.Funcs[f]] = true
	}
	flickered := func(key string) bool { return marked[key] && gone(key) }
	// layouts are where the blocks of each function stand at the landing's
	// commit: as the recording saw them, and for a function no recorded
	// binary held as the map before has them (the selection reads a layout
	// only while its sum is that of the function's text, touched). lasting
	// are the functions whose layout is the one of the map before: only of
	// those do the sets of the map before still say which blocks.
	layouts := fresh.layouts()
	lasting := map[string]bool{}
	// varying are the blocks of each function a test executed in one
	// recording and not in another (FuncBlocks.Sometimes): those the map
	// before marked, and those this recording shows. Of a function whose
	// text changed since they were marked, which blocks they are now is
	// not known: every block of it is marked.
	varying := map[string]string{}
	for key, layout := range previous.layouts() {
		if gone(key) {
			branched[key] = layout.Sometimes != ""
			continue
		}
		now, ok := layouts[key]
		if !ok {
			layouts[key] = layout
			now = layout
		}
		lasting[key] = now.same(layout)
		switch {
		case layout.Sometimes == "":
		case lasting[key]:
			varying[key] = layout.Sometimes
		default:
			varying[key] = setOf(slices.Repeat([]bool{true}, len(now.At)/2))
		}
	}
	// kept returns what the map before says a test executed and the tree
	// still has, each with the blocks it executed where they still say
	// which, and the packages of what the tree no longer has (lostBy).
	kept := func(was Test) (keys, sets, lost []string) {
		for i, f := range was.Executed {
			key := previous.Funcs[f]
			if gone(key) {
				continue
			}
			keys = append(keys, key)
			set := ""
			if lasting[key] {
				set = previous.seen(was, i)
			}
			sets = append(sets, set)
		}
		return keys, sets, previous.lostBy(was, gone, homes)
	}
	seedWay := seedWayOf(previous, cfg.Database.LegacySeed)
	// held are the functions that the recording's binaries hold, and their
	// packages.
	held := map[string]bool{}
	for _, key := range fresh.Funcs {
		file, _ := splitKey(key)
		held[key], held[path.Dir(file)] = true, true
	}
	// read are the catalogs of the recording by database kind, for what they
	// say of the code it read (Catalog.stillReads): none where it lacks a pass
	// of the tests that the map before holds and the config declares, whose
	// code it has not read.
	read := map[string]*Catalog{"": fresh.Catalog}
	maps.Copy(read, fresh.Catalogs)
	lacks := slices.ContainsFunc(cfg.Variants, func(v Variant) bool {
		return slices.Contains(previous.Variants, v.Name) && !slices.Contains(fresh.Variants, v.Name)
	})
	if lacks {
		read = nil
	}
	// passes are the recording's, test by test; named are those of both maps, and
	// asked those of them that the tests still run in: one that the config no
	// longer declares has no recording any more.
	passes, named := fresh.passRecords(), passNames(previous, fresh)
	asked := slices.DeleteFunc(slices.Clone(named), func(pass string) bool {
		_, declared := cfg.Variant(pass)
		return pass != "" && !declared && passes[pass] == nil
	})
	var tests []Recorded
	recorded := map[string]bool{}
	for _, t := range fresh.Tests {
		recorded[t.ID()] = true
		rec := Recorded{Test: t}
		// now is the place in rec.Funcs of each function it executed this
		// time.
		now := map[string]int{}
		for i, f := range t.Executed {
			now[fresh.Funcs[f]] = len(rec.Funcs)
			rec.Funcs = append(rec.Funcs, fresh.Funcs[f])
			rec.Seen = append(rec.Seen, fresh.seen(t, i))
		}
		rec.Idle = passes.idle(previous, nil, t.ID(), named)
		if was, ok := before[t.ID()]; ok {
			rec.Idle = passes.idle(previous, &was, t.ID(), named)
			rec.PlainMillis = was.PlainMillis
			// Only two recordings that ran the test to its end say what it
			// does from run to run: one that failed, skipped itself, was
			// stopped or ran out of time ended early, and what it did not
			// reach, or reached on its way out, is of that end alone.
			ended := t.ranToItsEnd()
			ran := ended && was.ranToItsEnd()
			keys, sets, lost := kept(was)
			then := map[string]bool{}
			for i, key := range keys {
				then[key] = true
				at, again := now[key]
				if !again {
					if ran {
						sometimes[key] = true
					}
					rec.Funcs = append(rec.Funcs, key)
					rec.Seen = append(rec.Seen, sets[i])
					continue
				}
				// Executed both times: the blocks of both recordings where
				// both say which. A record of the function's text before
				// says nothing of the blocks it has now.
				if rec.Seen[at] != "" && sets[i] != "" {
					if apart := differing(rec.Seen[at], sets[i]); ran && apart != "" {
						if had, ok := varying[key]; ok {
							apart = joinSets(had, apart)
						}
						varying[key] = apart
					}
					rec.Seen[at] = joinSets(rec.Seen[at], sets[i])
				}
			}
			for key := range now {
				if ran && !then[key] && could[key] {
					sometimes[key] = true
				}
			}
			// What the test opened itself, alone, in either recording is
			// its own from now on; what it was only seen to open beside
			// other tests stays marked so (Test.ReadBeside). Nothing it was
			// ever seen to open, or may have opened, leaves Read.
			before := ownReads(cfg, previous, was.Read)
			own := append(without(rec.Read, rec.ReadBeside), without(before, was.ReadBeside)...)
			rec.ReadBeside = without(append(append([]string(nil), rec.ReadBeside...), was.ReadBeside...), own)
			code := ranBefore{funcs: keys, lost: append(slices.Clone(lost), was.Lost...)}
			code.unread = slices.ContainsFunc(keys, func(key string) bool {
				// What the protobuf compiler writes sends no statement, and
				// is not known to go with the message (gone).
				file, _ := splitKey(key)
				return !held[key] && !strings.HasSuffix(file, ".pb.go")
			}) || slices.ContainsFunc(code.lost, func(dir string) bool {
				return !held[dir]
			}) || slices.ContainsFunc(before, func(file string) bool {
				return strings.HasSuffix(file, ".sql") && !slices.Contains(rec.Read, file)
			})
			rec.Read = append(append([]string(nil), rec.Read...), before...)
			// What it has ever been seen to use of its database grows the
			// same way, but for what joinUse says (dbuse.go).
			rec.DB = joinUse(rec.DB, seedWay(was), read[""], code)
			rec.DBs = joinUses(rec.DBs, was.DBs, read, code)
			// A recording of the test clears what an earlier one lost. What
			// this landing took away is lost now, unless the recording says
			// what the test executes without it: it ran the test to its end,
			// in every pass that may have run it before.
			rec.Lost, rec.LostSometimes = lost, nil
			if ended && passes.ranEverywhere(previous, was, asked) {
				rec.Lost = previous.lostBy(was, parted, homes)
				rec.LostSometimes = without(previous.lostBy(was, flickered, homes), rec.Lost)
				rec.Lost = append(rec.Lost, rec.LostSometimes...)
			}
		}
		tests = append(tests, rec)
	}
	for _, t := range previous.Tests {
		if all || recorded[t.ID()] || !at[t.ID()] {
			continue
		}
		rec := Recorded{Test: t}
		rec.DB = seedWay(t)
		keys, sets, lost := kept(t)
		rec.Funcs, rec.Seen = keys, sets
		for _, dir := range lost {
			if !slices.Contains(rec.Lost, dir) {
				rec.Lost = append(append([]string(nil), rec.Lost...), dir)
			}
		}
		// No recording of the test says what it executes in place of these.
		rec.LostSometimes = without(rec.LostSometimes, lost)
		tests = append(tests, rec)
	}
	tests = append(tests, carryHolders(previous, fresh, all, head, kept)...)
	packages, links := fresh.Packages, fresh.links()
	if len(packages) == 0 {
		packages = previous.Packages
	}
	if len(links) == 0 {
		links = previous.links()
	}
	if fresh.Imported {
		// The recording notes the program its tests ran against, and what
		// that links, for the packages of those tests alone (testimpact
		// import). The tests carried in other packages run against it too.
		var program Package
		var linked []string
		own := map[string]bool{}
		for _, t := range fresh.Tests {
			if !own[t.Package] {
				own[t.Package] = true
				program, linked = joinPackage(program, packages[t.Package]), append(linked, links[t.Package]...)
			}
		}
		packages = maps.Clone(packages)
		for _, t := range tests {
			if own[t.Package] {
				continue
			}
			packages[t.Package] = program
			if len(linked) > 0 {
				links[t.Package] = linked
			}
		}
	}
	for key, set := range varying {
		layout := layouts[key]
		layout.Sometimes = set
		layouts[key] = layout
	}
	m := BuildBlocks(fresh.Commit, fresh.Module, known, tests, packages, layouts)
	m.FullCommit, m.FullAt = previous.FullCommit, previous.FullAt
	m.RanCommit = previous.RanCommit
	m.Imported = fresh.Imported || previous.Imported
	// The map's tests are of the recording's version where it recorded
	// every test, and where it recorded none they are the map before's;
	// otherwise the carried ones may be older.
	switch {
	case all:
		m.CoverVersion = fresh.CoverVersion
	case len(fresh.Tests) == 0:
		m.CoverVersion = previous.CoverVersion
	default:
		m.CoverVersion = min(previous.CoverVersion, fresh.CoverVersion)
	}
	// A test recorded again keeps what the map before says it did, in every
	// pass the map before recorded (Merge), and a carried test is as it
	// was: the map holds the variants either holds.
	if len(fresh.Variants)+len(previous.Variants) > 0 {
		m.Variants = slices.Compact(slices.Sorted(slices.Values(append(slices.Clone(fresh.Variants), previous.Variants...))))
	}
	place := make(map[string]int, len(m.Funcs))
	for i, key := range m.Funcs {
		place[key] = i
	}
	for key := range sometimes {
		if i, ok := place[key]; ok {
			m.Sometimes = append(m.Sometimes, i)
		}
	}
	slices.Sort(m.Sometimes)
	m.SetLinked(links)
	// What each test used of its database rides with the test (Test.DB).
	// The catalog is the recording's, where it holds one: it is of the
	// landing's commit. What it says of the code was for this join alone.
	m.Catalog = joinCatalogs(fresh.Catalog.joined(), previous.Catalog.joined())
	kinds := map[string][]*Catalog{}
	for _, from := range []*Map{fresh, previous} {
		for name, c := range from.Catalogs {
			kinds[name] = append(kinds[name], c.joined())
		}
	}
	m.Catalogs = joinKindCatalogs(kinds)
	// So is what the code outside the repository asks of methods: a
	// recording that recorded nothing read no code, and the map before
	// says it. One that lacks a pass read neither the code that its build
	// alone has nor what its binaries link: nobody can say it until that pass
	// is recorded again.
	m.Methods = fresh.Methods
	switch {
	case len(fresh.Packages) == 0:
		m.Methods = previous.asked()
	case lacks:
		m.Methods = nil
	}
	return m, nil
}

// ranToItsEnd reports whether the recording of a test says what it executes from
// its start to its end: it passed, did not skip itself and lost no process of its
// binary.
func (t Test) ranToItsEnd() bool { return t.Passed && !t.Skipped && !t.ChildLost }

// homesOf returns the package directories of the functions of each name, of
// those in the files that a landing changed: where a function that went may have
// gone to.
func homesOf(keys []string) map[string][]string {
	homes := map[string][]string{}
	for _, key := range keys {
		file, fn := splitKey(key)
		if dir := path.Dir(file); !slices.Contains(homes[fn], dir) {
			homes[fn] = append(homes[fn], dir)
		}
	}
	return homes
}

// lostBy returns the packages of the functions that a test of the map executed and
// that went: the one each was in, and any that a function of its name is in now
// (homesOf).
func (m *Map) lostBy(t Test, went func(key string) bool, homes map[string][]string) []string {
	var dirs []string
	for _, f := range t.Executed {
		if !went(m.Funcs[f]) {
			continue
		}
		file, fn := splitKey(m.Funcs[f])
		for _, dir := range append([]string{path.Dir(file)}, homes[fn]...) {
			if !slices.Contains(dirs, dir) {
				dirs = append(dirs, dir)
			}
		}
	}
	return dirs
}

// ForgetSometimes drops the marks of the functions keys names (each
// "<file>#<function>") as executed only sometimes (Map.Sometimes), and
// returns how many it dropped. It is for marks that say nothing of what a
// test does from run to run, such as those of a recorder that records more
// of each test than the one before it: once dropped, a mark comes back
// only when a test is seen to execute the function in one recording and
// not in another. The blocks a function's tests executed only sometimes
// (FuncBlocks.Sometimes) stay as they are.
func (m *Map) ForgetSometimes(keys []string) int {
	drop := map[string]bool{}
	for _, key := range keys {
		drop[key] = true
	}
	n := len(m.Sometimes)
	m.Sometimes = slices.DeleteFunc(m.Sometimes, func(f int) bool { return drop[m.Funcs[f]] })
	if len(m.Sometimes) == 0 {
		m.Sometimes = nil
	}
	return n - len(m.Sometimes)
}

// carryHolders returns the records of the holders (Map.Holders) of a
// landing's map, as Carry makes it: where the recording recorded a
// package's holder, what it executed this time and what the map before
// says it executed and the tree still has, as a test recorded again keeps
// both; where it recorded tests of a package and not its holder, none (the
// holder wrote no coverage, or the binary holds nothing now); and for a
// package none of whose tests it recorded, the map before's, carried as a
// test is (kept). A record of another version (HolderVersion) is not
// carried, nor one of a package the landing's tree has no test of, nor any
// after a recording of every test (all).
func carryHolders(previous, fresh *Map, all bool, head map[string][]string, kept func(Test) (keys, sets, lost []string)) []Recorded {
	before := map[string]Holder{}
	for _, h := range previous.Holders {
		if h.Version == HolderVersion {
			before[h.Package] = h
		}
	}
	var out []Recorded
	held := map[string]bool{}
	for _, h := range fresh.Holders {
		if h.Version != HolderVersion {
			continue
		}
		held[h.Package] = true
		rec := holderRecord(fresh, h)
		if was, ok := before[h.Package]; ok && !all {
			// As for a test recorded again: the blocks of both recordings
			// where both say which; a record of the function's text before
			// says nothing of the blocks it has now.
			rec.Seen = padSets(rec.Seen, len(rec.Funcs))
			now := map[string]int{}
			for i, key := range rec.Funcs {
				now[key] = i
			}
			keys, sets, lost := kept(was.record())
			for i, key := range keys {
				at, again := now[key]
				switch {
				case !again:
					rec.Funcs = append(rec.Funcs, key)
					rec.Seen = append(rec.Seen, sets[i])
				case rec.Seen[at] != "" && sets[i] != "":
					rec.Seen[at] = joinSets(rec.Seen[at], sets[i])
				}
			}
			rec.Lost = lost
		}
		out = append(out, rec)
	}
	if all {
		return out
	}
	recorded := map[string]bool{}
	for _, t := range fresh.Tests {
		recorded[t.Package] = true
	}
	for _, h := range previous.Holders {
		if h.Version != HolderVersion || held[h.Package] || recorded[h.Package] || len(head[h.Package]) == 0 {
			continue
		}
		keys, sets, lost := kept(h.record())
		rec := Recorded{Test: Test{Package: h.Package, Lost: h.Lost}, Funcs: keys, Seen: sets, Holder: true}
		for _, dir := range lost {
			if !slices.Contains(rec.Lost, dir) {
				rec.Lost = append(slices.Clone(rec.Lost), dir)
			}
		}
		out = append(out, rec)
	}
	return out
}

// seedWayOf returns what reads the way a test of the map before seeded its
// database, for a record that says it seeded and not how: by the fixtures'
// rows where its blocks of Seed hold the rows' block and none of the
// others, at a text of legacy's ways; by the fixtures in every other case,
// and in every case without legacy. A record that says how is returned as
// it is. A record of another text is never read by its blocks, as
// Database.ArgumentFunctions believes a function only at the digest it was
// reviewed at.
func seedWayOf(previous *Map, legacy *LegacySeed) func(t Test) *DBUse {
	place := -1
	way, known := SeedWay{}, false
	if legacy != nil {
		place = slices.Index(previous.Funcs, legacy.Func)
	}
	if place >= 0 && place < len(previous.Blocks) && previous.Blocks[place] != nil {
		blocks := previous.Blocks[place]
		way, known = legacy.Ways[blocks.Sum]
		known = known && len(blocks.At) == 2*way.Blocks
	}
	return func(t Test) *DBUse {
		if t.DB == nil || !t.DB.Seeded || t.DB.SeededFromRows || t.DB.SeededByFixtures {
			return t.DB
		}
		read := *t.DB
		read.SeededByFixtures = true
		if i := slices.Index(t.Executed, place); known && i >= 0 {
			set := previous.seen(t, i)
			hit := make([]bool, way.Blocks)
			hit[way.Rows] = true
			others := make([]bool, way.Blocks)
			for _, block := range way.Other {
				others[block] = true
			}
			if set != "" && validSet(set, way.Blocks) && meets(set, hit) && !meets(set, others) {
				read.SeededFromRows, read.SeededByFixtures = true, false
			}
		}
		return &read
	}
}

// Part is what one shard of a recording records of one package: the whole
// package, or, of a package too heavy for one shard, a part of its tests.
type Part struct {
	// Package is the package's directory.
	Package string
	// Tests are the tests the shard records, by name, sorted. Nil for the
	// whole package, and for the part of a cut package that records every
	// test but those of Not.
	Tests []string
	// Not are the tests of a cut package that other shards record, sorted:
	// this shard records every other test of the package, those among them
	// that the package's binary holds and no test file declares.
	Not []string
}

// Holds reports whether the part records the test.
func (p Part) Holds(name string) bool {
	if p.Tests != nil {
		return slices.Contains(p.Tests, name)
	}
	return !slices.Contains(p.Not, name)
}

// Weights says what each of the tests (by package directory) weighs where
// a recording is dealt over its shards, by the test's ID: the milliseconds
// it took of its recording's time when it was recorded (costs, Map.Costs,
// Cost.Wall); for a test without a recorded time the mean of the recorded
// tests of its package, and in a package without any the mean of the
// recorded tests of all. timed is false where no test has a recorded time:
// every test then weighs 1, and a shard's weight is the number of its
// tests.
func Weights(costs map[string]Cost, tests map[string][]string) (weights map[string]int64, timed bool) {
	type sum struct{ millis, tests int64 }
	var all sum
	packages := map[string]sum{}
	for dir, names := range tests {
		for _, name := range names {
			if took := costs[dir+" "+name].Wall(); took > 0 {
				p := packages[dir]
				packages[dir] = sum{p.millis + took, p.tests + 1}
				all = sum{all.millis + took, all.tests + 1}
			}
		}
	}
	weights = map[string]int64{}
	for dir, names := range tests {
		for _, name := range names {
			id := dir + " " + name
			switch p := packages[dir]; {
			case all.tests == 0:
				weights[id] = 1
			case costs[id].Wall() > 0:
				weights[id] = costs[id].Wall()
			case p.tests > 0:
				weights[id] = max(p.millis/p.tests, 1)
			default:
				weights[id] = max(all.millis/all.tests, 1)
			}
		}
	}
	return weights, all.tests > 0
}

// DealParts deals the tests of a recording (by package directory) over
// count shards and returns what each shard records, its parts sorted by
// package. weights is what each test weighs, by its ID (Weights); a test it
// does not name weighs 1.
//
// A shard is given the same share of the weight as near as whole tests
// allow. A package that weighs more than one shard's share and has more
// than one test is cut into as many parts as shares it fills (at most one a
// shard, and one a test), its tests dealt heaviest first, each to the part
// that weighs least so far; a package that fits is dealt whole, so that its
// binary is built once. The packages and the parts are then dealt heaviest
// first, each to the shard that carries least so far, ties to the lower
// shard. Every order is settled by name, so every shard of a recording
// computes the same deal from the same tests and weights.
//
// The first part of a cut package names the tests of the others (Part.Not)
// in place of its own: it records every other test of the package, so a
// test the package's binary holds and tests does not name is recorded once.
func DealParts(tests map[string][]string, weights map[string]int64, count int) [][]Part {
	if count <= 0 {
		return nil
	}
	return DealBeside(tests, weights, make([]int64, count))
}

// DealBeside is DealParts over shards that hold something already: held is
// what each of them weighs, in the unit of weights. A shard's share is of
// what they hold and of the tests together, and the packages go to the
// shards that carry least.
func DealBeside(tests map[string][]string, weights map[string]int64, held []int64) [][]Part {
	count := len(held)
	if count == 0 {
		return nil
	}
	weigh := func(dir, name string) int64 { return max(weights[dir+" "+name], 1) }
	dirs := make([]string, 0, len(tests))
	var total int64
	for dir, names := range tests {
		if len(names) == 0 {
			continue
		}
		dirs = append(dirs, dir)
		for _, name := range names {
			total += weigh(dir, name)
		}
	}
	for _, weight := range held {
		total += weight
	}
	sort.Strings(dirs)
	share := (total + int64(count) - 1) / int64(count)
	// A unit is dealt whole to one shard: a package, or one part of a cut
	// package (cut holds the tests of each part).
	type unit struct {
		dir    string
		part   int
		weight int64
	}
	var units []unit
	cut := map[string][][]string{}
	for _, dir := range dirs {
		names := slices.Clone(tests[dir])
		sort.Strings(names)
		names = slices.Compact(names)
		var weight int64
		for _, name := range names {
			weight += weigh(dir, name)
		}
		parts := int64(1)
		if weight > share && len(names) > 1 {
			parts = min(int64(count), int64(len(names)), (weight+share-1)/share)
		}
		if parts <= 1 {
			units = append(units, unit{dir: dir, part: -1, weight: weight})
			continue
		}
		sort.SliceStable(names, func(i, j int) bool { return weigh(dir, names[i]) > weigh(dir, names[j]) })
		cuts := make([][]string, parts)
		loads := make([]int64, parts)
		for _, name := range names {
			least := 0
			for i := range loads {
				if loads[i] < loads[least] {
					least = i
				}
			}
			loads[least] += weigh(dir, name)
			cuts[least] = append(cuts[least], name)
		}
		cut[dir] = cuts
		for i := range cuts {
			units = append(units, unit{dir: dir, part: i, weight: loads[i]})
		}
	}
	sort.Slice(units, func(i, j int) bool {
		a, b := units[i], units[j]
		if a.weight != b.weight {
			return a.weight > b.weight
		}
		if a.dir != b.dir {
			return a.dir < b.dir
		}
		return a.part < b.part
	})
	load := slices.Clone(held)
	// dealt are the parts of each cut package a shard was dealt.
	dealt := make([]map[string][]int, count)
	out := make([][]Part, count)
	for _, u := range units {
		least := 0
		for i := range load {
			if load[i] < load[least] {
				least = i
			}
		}
		load[least] += u.weight
		if u.part < 0 {
			out[least] = append(out[least], Part{Package: u.dir})
			continue
		}
		if dealt[least] == nil {
			dealt[least] = map[string][]int{}
		}
		dealt[least][u.dir] = append(dealt[least][u.dir], u.part)
	}
	for shard := range out {
		for dir, parts := range dealt[shard] {
			// The parts of one package a shard was dealt are one part of it.
			part := Part{Package: dir}
			if slices.Contains(parts, 0) {
				for i, names := range cut[dir] {
					if !slices.Contains(parts, i) {
						part.Not = append(part.Not, names...)
					}
				}
				sort.Strings(part.Not)
			} else {
				for _, i := range parts {
					part.Tests = append(part.Tests, cut[dir][i]...)
				}
				sort.Strings(part.Tests)
			}
			out[shard] = append(out[shard], part)
		}
		sort.Slice(out[shard], func(i, j int) bool { return out[shard][i].Package < out[shard][j].Package })
	}
	return out
}

// ShardLoad is what one shard of a recording holds.
type ShardLoad struct {
	// Tests is the number of tests the shard records.
	Tests int `json:"tests"`
	// Millis is what those tests took when they were recorded before; zero
	// in every shard of a module the map before holds no time of.
	Millis int64 `json:"millis"`
}

// ShardLoads says what each of count shards of a recording holds. tests are
// the tests to record, by package directory, dealt as DealParts deals them
// by what the map before (m, nil without one) says each took when it was
// recorded (Weights): a test without a recorded time counts as the mean of
// the recorded tests of its package, and in a package without any as the
// mean of all the recorded ones. In a module without any, no shard has a
// time: only the number of its tests is known.
func ShardLoads(m *Map, tests map[string][]string, count int) []ShardLoad {
	var costs map[string]Cost
	if m != nil {
		costs = m.Costs(tests)
	}
	weights, timed := Weights(costs, tests)
	loads := make([]ShardLoad, max(count, 0))
	for shard, parts := range DealParts(tests, weights, count) {
		for _, part := range parts {
			for _, name := range tests[part.Package] {
				if !part.Holds(name) {
					continue
				}
				loads[shard].Tests++
				if timed {
					loads[shard].Millis += weights[part.Package+" "+name]
				}
			}
		}
	}
	return loads
}

// index is a map prepared for selection.
type index struct {
	m *Map
	// byFunc are the tests (places in m.Tests) that executed each function,
	// by its place in m.Funcs.
	byFunc [][]int
	// byFile and byDir are the functions (places in m.Funcs) of each file
	// and of each package directory.
	byFile, byDir map[string][]int
	// executors are the tests that executed a function of each package
	// directory, each once (testsOf), worked out at the first question.
	executors map[string][]int
	// place is each function key's place in m.Funcs.
	place map[string]int
	// readers are the tests that opened each file or directory.
	readers map[string][]int
	// importers are the packages that import each package.
	importers map[string][]string
	// embedders are the packages that embed a file of each directory or
	// of one below it, of the packages whose patterns the map does not
	// hold; patterns those of the others, by package directory.
	embedders map[string][]string
	patterns  map[string][]string
	// linked are the import paths each test package's binary links, where
	// the map says.
	linked map[string]map[string]bool
	// sometimes marks the functions of Map.Sometimes; lost are the tests
	// that lost a function of each package directory (Test.Lost).
	sometimes map[int]bool
	lost      map[string][]int
	// linkers are the tests whose binary links each package: those of the
	// packages that import it, directly or through others, and its own.
	linkers map[string][]int
	// past are the tests that a package has beside its linkers
	// (pastLinkers), worked out at the first question.
	past map[string][]int
	// config says the directory of each of the workspace's import paths
	// (Config.PackageDir).
	config *Config
}

// newIndex indexes the map; cfg says the workspace's import paths.
func newIndex(m *Map, cfg *Config) *index {
	ix := &index{
		config: cfg,
		m:      m, byFunc: executors(m), byFile: map[string][]int{}, byDir: map[string][]int{},
		place: map[string]int{}, readers: map[string][]int{}, importers: map[string][]string{}, embedders: map[string][]string{}, linkers: map[string][]int{},
		patterns: map[string][]string{}, linked: map[string]map[string]bool{},
		sometimes: map[int]bool{}, lost: map[string][]int{},
	}
	for at, key := range m.Funcs {
		file, _ := splitKey(key)
		ix.place[key] = at
		ix.byFile[file] = append(ix.byFile[file], at)
		ix.byDir[path.Dir(file)] = append(ix.byDir[path.Dir(file)], at)
	}
	for at, t := range m.Tests {
		for _, file := range t.Read {
			ix.readers[file] = append(ix.readers[file], at)
		}
		for _, dir := range t.Lost {
			ix.lost[dir] = append(ix.lost[dir], at)
		}
	}
	for _, f := range m.Sometimes {
		ix.sometimes[f] = true
	}
	dirs := make([]string, 0, len(m.Packages))
	for dir := range m.Packages {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		pkg := m.Packages[dir]
		for _, imported := range pkg.Imports {
			ix.importers[imported] = append(ix.importers[imported], dir)
		}
		if len(pkg.Patterns) > 0 {
			ix.patterns[dir] = pkg.Patterns
			continue
		}
		for _, file := range pkg.Embeds {
			// The file's directory, and those between it and the package's
			// own: a pattern may take a whole tree, and a new directory of
			// it has no file the map could list.
			for in := path.Dir(file); in == path.Dir(file) || strings.HasPrefix(in, dir+"/"); in = path.Dir(in) {
				if !slices.Contains(ix.embedders[in], dir) {
					ix.embedders[in] = append(ix.embedders[in], dir)
				}
			}
		}
	}
	tests := map[string][]int{}
	for at, t := range m.Tests {
		tests[t.Package] = append(tests[t.Package], at)
	}
	links := m.links()
	for dir := range tests {
		if _, ok := m.Packages[dir]; !ok {
			dirs = append(dirs, dir)
		}
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		if len(tests[dir]) == 0 {
			continue
		}
		// What the binary links: as the map says, or, for a map that does
		// not say, what the package imports, directly or through others.
		reached := ix.closure(dir, func(d string) []string { return m.Packages[d].Imports })
		if paths, ok := links[dir]; ok {
			ix.linked[dir] = map[string]bool{}
			reached = []string{dir}
			for _, importPath := range paths {
				ix.linked[dir][importPath] = true
				if inner, ok := cfg.PackageDir(importPath); ok && inner != dir {
					reached = append(reached, inner)
				}
			}
		}
		for _, linked := range reached {
			ix.linkers[linked] = append(ix.linkers[linked], tests[dir]...)
		}
	}
	return ix
}

// executors returns the tests that executed each function of the map, by the
// function's place. The map of a large module names millions of them, so they
// are counted first and stand in one block. A place that is no function's,
// which Read refuses, is passed by.
func executors(m *Map) [][]int {
	byFunc, counts, all := make([][]int, len(m.Funcs)), make([]int, len(m.Funcs)), 0
	each := func(do func(f, at int)) {
		for at, t := range m.Tests {
			for _, f := range t.Executed {
				if f >= 0 && f < len(byFunc) {
					do(f, at)
				}
			}
		}
	}
	each(func(f, _ int) { counts[f]++; all++ })
	block := make([]int, all)
	for f, count := range counts {
		byFunc[f], block = block[:0:count], block[count:]
	}
	each(func(f, at int) { byFunc[f] = append(byFunc[f], at) })
	return byFunc
}

// opened words, for a pick's reason, that the test at place at opened
// file: itself, or, where the map only knows that the file was opened
// while the test ran beside other tests, it or one of them.
func (ix *index) opened(at int, file string) string {
	what := file
	if strings.HasSuffix(file, "/") {
		what = "the directory " + file
	} else if dir, some := strings.CutSuffix(file, "*"); some {
		what = "a generated file of " + dir
	}
	if slices.Contains(ix.m.Tests[at].ReadBeside, file) {
		return "ran beside other tests while " + what + " was opened, by it or by one of them"
	}
	return "opened " + what
}

// links reports whether the binary of the test at place at links the
// package importPath; known is false when the map cannot say (it holds no
// list for the binary, and the package is of no module of the workspace).
func (ix *index) links(at int, importPath string) (links, known bool) {
	dir := ix.m.Tests[at].Package
	if paths, ok := ix.linked[dir]; ok {
		return paths[importPath], true
	}
	inner, ok := ix.config.PackageDir(importPath)
	if !ok {
		return false, false
	}
	return slices.Contains(ix.linkers[inner], at), true
}

// embeds returns the packages that would embed file: those one of whose
// patterns takes it, a pattern that names a directory taking all below it.
func (ix *index) embeds(file string) []string {
	var packages []string
	for dir := path.Dir(file); dir != "." && dir != "/"; dir = path.Dir(dir) {
		rel := strings.TrimPrefix(file, dir+"/")
		for _, pattern := range ix.patterns[dir] {
			if patternTakes(pattern, rel) {
				packages = append(packages, dir)
				break
			}
		}
	}
	return packages
}

// closure returns dir and every package reached from it by next, sorted.
func (ix *index) closure(dir string, next func(string) []string) []string {
	seen := map[string]bool{dir: true}
	for queue := []string{dir}; len(queue) > 0; queue = queue[1:] {
		for _, d := range next(queue[0]) {
			if !seen[d] {
				seen[d] = true
				queue = append(queue, d)
			}
		}
	}
	out := make([]string, 0, len(seen))
	for d := range seen {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
}

// dependents returns the packages that import dir, directly or through
// others.
func (ix *index) dependents(dir string) []string {
	all := ix.closure(dir, func(d string) []string { return ix.importers[d] })
	return slices.DeleteFunc(all, func(d string) bool { return d == dir })
}

// testsOf returns the tests that executed a function of the package in dir,
// each once, in the order its functions name them. A reason that is one for
// the whole package is given to each of them once: by its functions, each
// test would be asked again for every function of the package it executed,
// and that again for every function of the package that names a changed one.
func (ix *index) testsOf(dir string) []int {
	if tests, ok := ix.executors[dir]; ok {
		return tests
	}
	seen := map[int]bool{}
	var tests []int
	for _, f := range ix.byDir[dir] {
		for _, at := range ix.byFunc[f] {
			if !seen[at] {
				seen[at] = true
				tests = append(tests, at)
			}
		}
	}
	if ix.executors == nil {
		ix.executors = map[string][]int{}
	}
	ix.executors[dir] = tests
	return tests
}

// pastLinkers returns the tests that executed code of the package in dir, or
// of one that imports it, though the map does not say that their binary links
// that: a record keeps what the test ever did (Carry), also where a landing
// took the import away since.
func (ix *index) pastLinkers(dir string) []int {
	if ix.past == nil {
		ix.past = map[string][]int{}
		known := make([]bool, len(ix.m.Tests))
		for in, funcs := range ix.byDir {
			clear(known)
			for _, at := range ix.linkers[in] {
				known[at] = true
			}
			var past []int
			for _, f := range funcs {
				for _, at := range ix.byFunc[f] {
					if !known[at] {
						known[at] = true
						past = append(past, at)
					}
				}
			}
			if len(past) == 0 {
				continue
			}
			for _, d := range ix.closure(in, func(d string) []string { return ix.m.Packages[d].Imports }) {
				ix.past[d] = append(ix.past[d], past...)
			}
		}
	}
	return ix.past[dir]
}

// packageFuncs returns the functions that stand for the package in dir: its
// own, or, for a package without any (declarations only), those of the
// packages that import it, and so on upwards.
func (ix *index) packageFuncs(dir string) []int {
	seen := map[string]bool{}
	var funcs []int
	var walk func(string)
	walk = func(d string) {
		if seen[d] {
			return
		}
		seen[d] = true
		if own := ix.byDir[d]; len(own) > 0 {
			funcs = append(funcs, own...)
			return
		}
		for _, importer := range ix.importers[d] {
			walk(importer)
		}
	}
	walk(dir)
	return funcs
}
