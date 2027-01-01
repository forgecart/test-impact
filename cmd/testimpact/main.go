// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

// Command testimpact records what each test of a module does when it runs
// in a process of its own, and picks from that record the tests a change
// reaches (package testimpact has the rules).
//
//	testimpact record -module e2e [-plan <plan.json>] [-shard 0/8] [-jobs auto|<n>] [-variant <name>] -out <shard.json.gz>
//	testimpact import -module web/e2e -serves cmd/server -profiles <file.json> -out <map.json.gz>
//	testimpact prune -matrix <file> -plans <dir> -mode on [-base <commit> -head <commit> [-proven <commit> | -full-later]] -out <outputs file>
//	testimpact modules
//	testimpact matrix -dir <plans> -out <outputs file>
//	testimpact merge [-previous <map.json.gz> -plan <plan.json> [-tests <tests.json>]] -out <map.json.gz> <shard.json.gz>...
//	testimpact backstop -plan <plan.json> -recorded <file> [-selections <file> [-attribution <file>]] [-confirm <n>] [-confirm-budget <duration>] [-summary <file>]
//	testimpact selections -repo owner/name -dir <plans> [-pull-request-runs] -out <file>
//	testimpact attribute -module e2e -plan <plan.json> -recorded <file> -selections <file> -map-before <map.json.gz> [-reruns <n>] [-budget <duration>] -out <file>
//	testimpact levels -module e2e -before <levels.json> -selections <file> -plan <plan.json> -recorded <file> -map-before <map.json.gz> -map <map.json.gz> [-attribution <file>] -out <levels.json>
//	testimpact fetch -repo owner/name -module e2e -out <map.json.gz> [-levels-out <levels.json>]
//	testimpact prlevels -repo owner/name -pr <n> -head-ref <branch> -shared <levels.json> -out <own.json> [-requests 60]
//	testimpact plan -module e2e -map <map.json.gz> [-trunk <ref>] [-base <commit> [-proven <commit> | -full-later] [-related] [-levels <levels.json> [-own <own.json>]]] [-every | [-rest] -full-after <d> -full-landings <n> -min-age <d>] [-variant <name>] -out <plan.json>
//	testimpact action -plan <plan.json> -mode shadow|on
//	testimpact run [-count <n>] [-packages <dir,...>] [-variant <name>] -plan <plan.json>
//	testimpact run -rest [-shard 0/8 | -packages <dir,...>] [-count <n>] [-variant <name>] -plan <plan.json> -out <ran.json.gz>
//	testimpact compare -plan <plan.json> -log <file> [-summary <file>] [-out <file>]
//	testimpact verdict -plan <plan.json> -log <file> -map <map.json.gz> [-rerun <n>] -out <module.verdict.json>
//
// record builds each package's test binary with coverage of every package
// of the workspace and runs each top-level test in a process of its own:
// the functions the test executed come from its coverage profile, the files
// it opened from the kernel's notices on the repository's directories
// (Linux). It needs what the tests need (the databases, servers and
// settings they read) and generated code in place. A test that fails is
// recorded as failed, one that skips itself or a part of itself as skipped,
// one still running at its limit (testLimit) is stopped with its goroutines
// printed and recorded as failed, the recording goes on, and the command
// ends with testimpact.failed when one failed.
//
// The tests of a package run side by side, as many as the container the
// recorder runs in has processors and memory for (-jobs auto; cgroup.go
// reads the container's own limits and use, admit.go decides which test
// starts when, from what the map before says each test cost: Plan.Costs).
// -jobs 1 runs them one after another, a number at most that many at a
// time. No notice of an open file names the process that opened it, so a
// test that ran beside others is handed what was opened while it ran
// (ledger.go): never less than it opened, and what it may hold of the
// others is bounded (spillLimit). A test that failed, passed its limit or
// was killed while others ran beside it is recorded again alone before
// anything of it is kept (pool.go). Each test's binary is started through
// a launcher, this command as "testimpact launch", which measures it
// (launch.go), and writes its coverage profile through a pipe (carry.go),
// with the counters of its processes of the same binary that ended before
// it folded in (childcover.go). A test one of whose processes left no
// counters is recorded as one whose record is not whole.
//
// -variant records the pass of one of the config's variants: the test
// binaries built with its build tags added, the packages listed as they
// are, and the tests run in the recorder's environment, which must set the
// variant's variables. The shard says which variant it holds, and merge
// folds the passes of a test into one record (testimpact.Merge). plan
// -variant counts the tests of the variant's build and refuses a map that
// holds no recording of it; run -variant runs such a plan's picks with the
// variant's tags. Made with -base, such a plan leaves out the tests that
// come to none of the functions of the variant's metBy, and says which.
//
// -shard k/n records what is dealt to shard k of n: the tests are dealt by
// what they took when they were recorded before, a package heavier than a
// shard's share cut into parts (testimpact.DealParts); with -plan only the
// tests the plan picks are recorded. merge folds the shards into the map;
// with -previous it carries every test the shards do not hold from the map
// before (the recording after a landing), but for one the plan picked and
// no shard holds, and, without any shard, for those whose binary links a
// package it did not (testimpact.Plan.Relinked).
//
// fetch downloads the newest map published as the artifact
// test-impact-map-<module>, with the token in GH_TOKEN, and takes it only
// from a run of the recording's workflow file for a push to the trunk in
// this repository, whose commit the map names. Any other artifact of that
// name is passed over, with a line on standard error, for the next newest,
// up to maxArtifactPages pages of GitHub's list and maxRunLookups runs asked
// about; one that the list itself shows to be another repository's is
// passed over without asking for its run. With -levels-out it also writes
// the shared level file the same artifact holds beside the map (levels),
// where that file is of the map's module and commit; an artifact without
// one still gives the map, and says so.
//
// plan compares the map's commit with the working tree (or, with -head, a
// commit; -base names the base of the change being judged, whose files
// alone are the change, testimpact.Input.Changes), prints the selection
// with the reason of every picked test, and writes it. Without a readable
// map, with a map of another module, or with a map whose commit the clone
// does not hold or, with -trunk, the trunk does not hold, the plan is to
// run everything, and says why. For a recording, -full-after says after
// what time every test is recorded together again, -shards in how many
// shards at most (the plan then says what each shard holds, in tests and in
// the time they took when recorded before, by which matrix deals the shards
// over the jobs), and -min-age how old the map must be before a landing is
// recorded again: a plan whose map was recorded more recently, and that
// nothing makes a plan of every test, says so (recordingPlan.Young). With
// -every the recording is of every test whatever the rules pick, and the
// plan keeps what they picked, each with its reason: the run after a merge,
// which backstop holds against what the gate selected before the merge
// (selections reads that from the gate's merge-queue runs; missed.go).
// With -rest every test runs after the merge too, but only what the rules
// pick is recorded: the plan deals the others, the rest, over the same
// shards, run -rest runs them with go test, and merge folds how they ended
// into the map (rest.go). Such a plan is of every test when the last
// recording of every test is older than -full-after or more than
// -full-landings landings back, and when the recorder records otherwise
// than it did when the map was made.
// With -base and the config's trust.mode shadow, -levels names the shared
// level file: the plan stays the one at the widest levels, and records what
// the impact levels would have saved and left out (testimpact.ShadowLevels),
// which compare then holds against the run's failures (LEVELS). -own
// names the pull request's own level file, which prlevels works out from
// that pull request's earlier gate runs alone (prlevels.go): each rule is
// then judged at the wider of its shared and its own level. A level file
// this version cannot use (not JSON, or naming a rule or a level it does
// not know, as a newer version's may) is set aside, as fetch -levels-out
// sets it aside, and the plan does not fail: without the shared file every
// rule is at its widest, without the own file the own level is the shared
// one (in mode on, every rule at its widest), and the plan says why.
//
// With -base, -proven names an earlier commit of the change that was tested in
// full and was green, for plan and for prune (proven.go): a rule of every test
// marked once does not count for a file that this commit ran every test for,
// while all that the commit changed is still as it was there. -full-later says
// instead that a later run of the change, planned without it, runs every test
// for such a file before the change can land, as a merge queue does: the rule
// does not count then, whatever the file holds. The queue's own run refuses it.
//
// With -base, -related narrows the plan to the tests related to the change, by the
// config's section related (testimpact.Plan.Relate): those of the services that the
// change touches, and those that something else than common code reaches. The plan
// lists the others, which a later run of the change, planned without the flag, has
// to run before it lands: the queue's own run refuses the flag, and so does a
// recording (related.go). In doubt the plan stays as it is without the flag, byte
// for byte, and the output says why.
//
// modules prints the Go modules of the workspace, each of which has a map
// of its own, and matrix turns their recording plans into the jobs of the
// recording's workflow: none at all when every module's plan says its map
// is younger than -min-age.
//
// action prints what the gate's step does with a plan: in the mode "on"
// the picked tests run (run: the go test calls of a picked plan in the
// module's directory, each with -count=1, or the -count given above 1, and a
// -run pattern of exactly the picked tests); in any other mode every test
// runs and compare holds the plan against that run's output: a test that
// failed and that the plan had not picked is printed as MISS, but for one
// a stand-in answered for in Seed that failed in Seed as the stand-in did
// (testimpact.Compare), printed as ANSWERED. A picked test
// is never answered from Go's test cache: that cache keys a result by the
// test's binary, its arguments, the environment it read and the files it
// opened under its own module's root, and so answers a change outside the
// module (say, migrations the tests' kit applies) or in a database with the
// result of a tree without it.
// run refuses -count 0, which would leave the flag out. With -packages it
// makes only the calls of those package directories, each with only those
// of its packages, and refuses a directory the plan picks no test in.
//
// run -rest runs the tests a plan made with plan -rest leaves out of the
// recording, those of one shard or of the packages named, in one process a
// package as the gate does, and writes how each ended (runrest.go). A test
// that ended its process takes no other with it: they run again without it.
// A test without a result is written as one: merge names it, and nothing
// takes it for passed.
//
// verdict sorts each failure of a gate job's run of its tests (verdict.go):
// a flake where a run of it again passes, inherited where the map the plan
// read holds it as failed or skipped, unjudged where a run of it again was
// cut or never began, the pull request's own otherwise, and nontest where no
// test is named. It writes <module>.verdict.json beside the plan in the
// selection artifact, and never fails for what it finds. Stopped by a time
// limit around it, it leaves the answers it had.
//
// attribute gives each failed test of a recording of every test one class
// and the landing that broke it (attribute.go): a flake, one that fails
// under the recorder alone, one inherited from the map before, one its
// landing's gate ran and landed red, a narrowing miss of the rule that
// left it out, a rule gap, or unknown. backstop -attribution prints the
// class beside each verdict, and levels -attribution widens by it. A test
// that failed when it ran plainly runs again plainly (restagain.go).
//
// tell files an issue for each failed test of a run after a merge, as urgent
// as the class attribute gave it (tell.go), and one for the modules the run
// did not judge. It is the one command that writes to GitHub.
package main

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"hash/fnv"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
	"github.com/forgecart/test-impact/internal/secret"
	"github.com/forgecart/test-impact/internal/workspace"
)

const (
	codeRead   fail.Code = "testimpact.read"
	codeGit    fail.Code = "testimpact.git"
	codeBuild  fail.Code = "testimpact.build"
	codeFailed fail.Code = "testimpact.failed"
	codeFetch  fail.Code = "testimpact.fetch"
	codeWatch  fail.Code = "testimpact.watch"
	// codeProgram is a program the command started that failed.
	codeProgram fail.Code = "testimpact.program"
)

const subcommands = "record, import, merge, backstop, selections, attribute, levels, tell, prlevels, fetch, plan, action, run, compare, verdict, prune, modules, matrix or uses"

// tokenVariable is the environment variable that holds GitHub's token.
const tokenVariable = "GH_TOKEN"

// requestTimeout bounds each call to GitHub.
const requestTimeout = 60 * time.Second

func main() {
	os.Exit(entry.Main("testimpact", func(ctx context.Context, args []string, stdout, stderr io.Writer) error {
		return run(ctx, args, os.Getenv, http.DefaultTransport, stdout, stderr)
	}))
}

// recorderGCPercent is how far a recording lets its own heap grow over
// what it holds live before it collects, in percent, in place of Go's 100.
// The recorder holds the layout of every function of the workspace and
// every recorded test's blocks, and computes little between two tests:
// collecting more often costs it next to nothing and leaves the memory to
// the tests.
const recorderGCPercent = 25

// world is what the command reaches outside itself: the environment, the
// way to GitHub, the programs it starts and the time.
type world struct {
	getenv    func(string) string
	transport http.RoundTripper
	programs  programs
	clock     clock.Clock
	// links answers which modules the command itself is built with, and
	// false when it cannot tell.
	links func() ([]string, bool)
	// tests start the test binaries of a recording, and budget reads what
	// the container the recording runs in may use (cgroup.go).
	tests  testProcesses
	budget func() budget
}

// ownModules are the modules this binary is built with, as the binary
// itself says.
func ownModules() ([]string, bool) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return nil, false
	}
	modules := make([]string, 0, len(info.Deps))
	for _, dep := range info.Deps {
		modules = append(modules, dep.Path)
	}
	return modules, true
}

// run is the command with its environment and its way to GitHub passed in.
func run(ctx context.Context, args []string, getenv func(string) string, transport http.RoundTripper, stdout, stderr io.Writer) error {
	system := &system{clock: clock.System()}
	defer system.close()
	if len(args) > 0 && args[0] == "record" {
		// A recording shares its container's memory with the tests it runs:
		// what the recorder holds, no test can use.
		debug.SetGCPercent(recorderGCPercent)
	}
	return command(ctx, args, world{
		getenv: getenv, transport: transport, programs: system, clock: system.clock, links: ownModules,
		tests:  system,
		budget: func() budget { return newCgroupBudget(os.DirFS("/"), runtime.NumCPU()) },
	}, stdout, stderr)
}

// command is the command in a world passed in.
func command(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return fail.New(entry.CodeUsage, "testimpact takes a subcommand: "+subcommands)
	}
	switch args[0] {
	case "record":
		return record(ctx, args[1:], w, stdout, stderr)
	case "launch":
		// A recording's own: one test's binary, started for its measure
		// (launch.go).
		return launch(ctx, args[1:], stderr)
	case "merge":
		return merge(ctx, args[1:], w, stdout, stderr)
	case "fetch":
		return fetch(ctx, args[1:], w, stdout, stderr)
	case "plan":
		return plan(ctx, args[1:], w, stdout, stderr)
	case "run":
		return runPlan(ctx, args[1:], w, stdout, stderr)
	case "compare":
		return compare(args[1:], stdout, stderr)
	case "verdict":
		return gateVerdict(ctx, args[1:], w, stdout, stderr)
	case "uses":
		return uses(args[1:], stdout, stderr)
	case "action":
		return action(args[1:], stdout, stderr)
	case "prune":
		return prune(ctx, args[1:], w, stdout, stderr)
	case "modules":
		return modules(args[1:], stdout, stderr)
	case "matrix":
		return matrix(args[1:], stdout, stderr)
	case "backstop":
		return backstop(ctx, args[1:], w, stdout, stderr)
	case "selections":
		return gateSelections(ctx, args[1:], w, stdout, stderr)
	case "attribute":
		return attribute(ctx, args[1:], w, stdout, stderr)
	case "levels":
		return sharedLevels(ctx, args[1:], w, stdout, stderr)
	case "prlevels":
		return prLevels(ctx, args[1:], w, stdout, stderr)
	case "tell":
		return tell(ctx, args[1:], w, stdout, stderr)
	case "import":
		return importProfiles(ctx, args[1:], w, stdout, stderr)
	}
	return fail.Newf(entry.CodeUsage, "testimpact has no subcommand %q: %s", args[0], subcommands)
}

// ---- plan

func plan(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact plan", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root")
	configFile := configFlag(flags)
	module := flags.String("module", "", "the module's directory, relative to the root")
	mapFile := flags.String("map", "", "the map (testimpact record, merge or fetch)")
	base := flags.String("base", "", "the base of the change being judged: only the files that differ between it and the tree under test are the change, each compared from the map's commit (default: the map's commit, every file since it)")
	head := flags.String("head", "", "the commit under test (default: the working tree)")
	trunk := flags.String("trunk", "", "refuse a map whose commit this commit does not descend from: the trunk's tip as the clone has it")
	fullAfter := flags.Duration("full-after", 0, "for a recording: every test when the map's last full recording is older than this")
	fullSpread := flags.Duration("full-spread", 0, "for a recording: take up to this off -full-after, by the module's name, so that the modules' recordings of every test do not all fall due at once")
	fullLandings := flags.Int("full-landings", 0, "for a recording: every test when more than this many landings came since the map's last full recording")
	leaveRest := flags.Bool("rest", false, "for a recording: every test runs whatever the rules pick, as with -every, but only what they pick is recorded; the plan deals the others, the rest, over the same shards, where testimpact run -rest runs them with go test (the run after a merge). Takes -full-after and -full-landings: every test is recorded when either is past, when the recorder records otherwise than the map's did, and wherever a plan is of every test")
	every := flags.Bool("every", false, "for a recording: record every test whatever the rules pick, and keep what they picked, each with its reason, for the recording to be held against (the run after a merge)")
	instead := flags.Bool("instead", true, "with -rest: a plan of every test says what the rules would have picked, and why (instead and reasons in the plan). With =false the rules are not asked where every test is recorded anyway (-full-after, -full-landings, another recorder): such a plan takes no longer for each landing since the map's commit, and backstop holds its failed tests against the gate's runs alone (-selections)")
	minAge := flags.Duration("min-age", 0, "for a recording: when the map was recorded less than this ago and the plan is not of every test, say so in the plan (\"young\"); testimpact matrix records nothing when every module's plan says so")
	shards := flags.Int("shards", 0, "for a recording: write into the plan the shards to record it in: as many as its tests fill at 300 s each, by the time the map says their last recording took (10 s for a test it holds no time of), and at most this many")
	shardsOut := flags.String("shards-out", "", "with -shards: append \"shards=<JSON list>\" and \"count=<n>\" to this file (a job's outputs)")
	testsFile := flags.String("tests", "", "the tests of the tree under test, as JSON {\"<package>\": [\"<name>\", ...]}, for tests that are no Go tests (testimpact import); default: the Go tests of the module's test files")
	out := flags.String("out", "", "write the plan to this file as JSON")
	attribution := flags.Bool("attribution", false, "with -out: write with each pick every reason it was picked for and every reason the files since the map's commit gave it (All and Stale, places in pickReasons); a plan of many stale tests grows by megabytes")
	levelsFile := flags.String("levels", "", "the shared level file, which the map's workflow publishes beside the map: read with -base where the config's trust.mode is shadow or on; without it, or with one this version cannot use (fetch -levels-out would not have written it), every rule is at its widest and the plan says why")
	ownFile := flags.String("own", "", "the pull request's own level file (testimpact prlevels -out), read with -levels: each rule is judged at the wider of its shared and its own level")
	variant := variantFlag(flags, "plan the tests")
	proven, later := provenFlag(flags), laterFlag(flags)
	related := flags.Bool("related", false, "with -base: narrow the plan to the tests related to the change, those of the services that it touches and those that something else than common code reaches (the config's section related), and list the others in the plan: for an early run of a change that cannot land before a run of every picked test. In doubt the plan stays as it is without the flag, and the output says why")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	if err := checkLater("plan", *proven, *later, flags.Args(), w.getenv); err != nil {
		return err
	}
	if *module == "" {
		return fail.New(entry.CodeUsage, "plan takes -module <dir>, the module's directory under the root")
	}
	if *fullLandings < 0 {
		return fail.New(entry.CodeUsage, "plan -full-landings takes a number of landings, 1 or more")
	}
	if !*instead && !*leaveRest {
		return fail.New(entry.CodeUsage, "plan takes -instead=false with -rest alone: any other plan is what the rules pick")
	}
	if *leaveRest {
		if problem := checkRestFlags(*every, *base, *variant, *testsFile, *fullAfter > 0 && *fullLandings > 0); problem != "" {
			return fail.New(entry.CodeUsage, "plan "+problem)
		}
	}
	cfg, err := readConfig(*configFile, *root)
	if err != nil {
		return err
	}
	if *related {
		recording := *every || *leaveRest || *fullAfter > 0 || *fullLandings > 0 || *minAge > 0 || *shards > 0
		if err := checkRelated(cfg, *base, recording, flags.Args(), w.getenv); err != nil {
			return err
		}
	}
	// A variant's plan counts the test files its build holds.
	if cfg, err = forVariant(cfg, *variant, "plan", w.getenv, false); err != nil {
		return err
	}
	g := &git{ctx: ctx, root: *root, programs: w.programs}

	in := testimpact.Input{Module: path.Clean(filepath.ToSlash(*module)), Config: cfg}
	in.Proven = provenBy(g, cfg, *proven, *trunk, *base, *head)
	if *later {
		in.Proven = laterBy(*base)
	}
	m, problem := readMap(*mapFile)
	if m != nil {
		if problem = distrust(g, m, in.Module, *trunk); problem != "" {
			m = nil
		}
	}
	if m != nil && *variant != "" && !slices.Contains(m.Variants, *variant) {
		// What only the variant's build and environment run is in no
		// record of the map: no test of the pass can be left out.
		m, problem = nil, "the map holds no recording of the variant "+*variant+" (testimpact record -variant "+*variant+"): what only its pass runs is in no record"
	}
	// The map's commit is what every file is compared from (its records
	// are of it); the change's base says which files are the change.
	from := ""
	if m != nil {
		from = m.Commit
	}
	if m != nil && *base != "" && !g.hasCommit(*base) {
		m, problem = nil, "the change's base "+*base+" is not in this clone"
	}
	in.Map, in.MapProblem = m, problem
	// due says why a recording records every test whatever the rules pick,
	// -every aside: the map's last recording of every test is too old, or
	// what the map holds is not to be carried any further.
	due := ""
	if m != nil && *fullAfter > 0 {
		due = stale(m, w.clock.Now(), *fullAfter-phase(in.Module, *fullSpread))
	}
	if m != nil && *fullLandings > 0 && due == "" {
		due = landedSince(g, m, *head, *fullLandings)
	}
	if m != nil && *leaveRest && due == "" {
		due = recordedOtherwise(m)
	}
	// Where every test is recorded whatever the rules pick, their answer is
	// only what a failed test is held against (backstop).
	unasked := due != "" && *leaveRest && !*instead
	src := &trees{git: g, root: *root, base: from, head: *head, changeBase: *base, cfg: cfg}
	src.proven = in.Proven
	// The config's module prefix holds for the tree under test, or is
	// derived from it. Where git did not hand over go.work or a go.mod,
	// that is the failure.
	if err := config.Resolve(cfg, src.New); err != nil {
		if g.failed != nil {
			return g.failed
		}
		return err
	}
	if in.Tests, err = src.testsOrGiven(in.Module, *testsFile); err != nil {
		return err
	}
	if m != nil {
		if in.Changes, in.Since, err = g.judged(from, *base, *head); err != nil {
			return err
		}
		src.since = in.Since
		if len(in.Since) > 0 {
			_, _ = fmt.Fprintf(stdout, "testimpact: %s: the change is %d files from %s; %d files differ between the map's commit and it, which only mark the records older than their code\n", in.Module, len(in.Changes), *base, len(in.Since))
		}
		in.Source = src
		// A change judged from its base is judged block by block where the
		// map holds blocks; the recording after a landing (no base) records
		// every test that executed a changed function, and carries the
		// others where it is not of every test (testimpact.Carry).
		in.Blocks = *base != ""
		in.Carries = *base == "" && !*every && due == ""
		in.RunsRest = *leaveRest
		// Only the gate's question of a variant's pass leaves tests out by its
		// metBy: a recording keeps each test's record of every pass.
		in.MetBy = *base != "" && *variant != "" && !*every && !*leaveRest && due == ""
	}
	if m != nil && !unasked {
		in.BuildList = selectorBuildList(g, src, w, in.Changes)
		if in.BuildList != nil && in.BuildList.Problem == "" {
			_, _ = fmt.Fprintf(stdout, "testimpact: %s: module files changed; of the versions the workspace is built from, %d moved\n", in.Module, len(in.BuildList.Moved))
			for _, mod := range in.BuildList.Moved {
				_, _ = fmt.Fprintf(stdout, "  %s: %q to %q\n", mod.Path, mod.From, mod.To)
			}
		}
	}
	var result testimpact.Plan
	if unasked {
		result = recordedWhole(in, due)
	} else {
		result = testimpact.Select(in)
	}
	if g.failed != nil {
		// A file git did not hand over read as one that is not there.
		return g.failed
	}
	result.Variant = *variant
	if m != nil {
		// How old the trusted map is, so that a plan of an old map is read
		// as such: when it was recorded and how far behind the change's
		// base it lies. An age git cannot tell is left out, never a reason
		// to fail the plan.
		result.MapRecordedAt = m.RecordedAt
		result.MapCommitsBehind = commitsBehind(g, m.Commit, *base, *head)
	}
	// The run after a merge records every test: what the rules picked is
	// kept with each pick's reason, and the commit every test of the module
	// was last recorded together on says which landings the recording is
	// the first whole one after.
	var whole afterMerge
	switch {
	case m == nil:
	case *every:
		whole = wholeRecording(g, m, &result, everyTest)
	case *leaveRest && due != "":
		whole = wholeRecording(g, m, &result, due)
	case *leaveRest:
		whole.Since = allRanAt(g, m)
	}
	if due != "" && result.Mode != testimpact.ModeFull {
		// What the plan would have been is kept: the recording of every
		// test is then held against it (backstop).
		result.Stead()
		result.Full = []string{due}
	}
	// The impact levels judge the gate's question alone, a change from its
	// base, once every reason to run every test is known. In shadow the
	// plan stays the one at the widest levels, and only says what the
	// levels would have saved and left out. In on the plan is the one at
	// the levels, and says what the widest levels would have picked.
	var levelsTook time.Duration
	levelSelections := 0
	if *base != "" && (cfg.Trust.Mode == testimpact.TrustShadow || cfg.Trust.Mode == testimpact.TrustOn) {
		var shared testimpact.Levels
		var from *testimpact.LevelFrom
		var own *testimpact.OwnLevels
		problem := "no map: " + in.MapProblem
		if m != nil {
			shared, problem, from = readLevels(*levelsFile, in.Module, result.MapCommit, cfg.Trust.Scope)
			if *ownFile != "" {
				var doubt string
				own, doubt = readOwn(*ownFile, in.Module, cfg.Trust, shared)
				if cfg.Trust.Mode == testimpact.TrustOn && doubt != "" && problem == "" {
					// The plan that runs is never narrower than the pull
					// request's own level may be: where that is in doubt,
					// every rule is at its widest.
					shared, own.Levels = testimpact.Levels{}, testimpact.Levels{}
					problem = "in mode on the pull request's own level is in doubt: " + doubt
				}
			}
		}
		start := w.clock.Now()
		if cfg.Trust.Mode == testimpact.TrustOn {
			result, levelSelections = testimpact.OnLevels(in, result, shared, own, problem, from)
		} else {
			result.Levels, levelSelections = testimpact.ShadowOwnLevels(in, result, shared, own, problem, from)
		}
		levelsTook = w.clock.Now().Sub(start)
		if g.failed != nil {
			return g.failed
		}
	}
	// The plan that the levels gave is narrowed, once each test has every reason
	// there is.
	asItWas := ""
	if *related {
		asItWas = result.Relate(in)
	}
	// After every reason to record every test: a plan of every test is
	// never young, whatever the map's age.
	var fresh *youngMap
	if m != nil && *minAge > 0 && result.Mode != testimpact.ModeFull {
		fresh = young(m, w.clock.Now(), *minAge)
	}
	result.Runs = result.GoRuns(in.Tests)
	if *shards > 0 {
		if m != nil {
			// What each test cost when the map recorded it: the recording
			// is counted in shards, deals them and sizes its tests by it
			// (record).
			result.Costs = m.Costs(in.Tests)
		}
		result.Shards, result.ShardLoads = recordingShards(result, m, toRecord(result, in.Tests), *shards)
	}
	var rest *restPlan
	if *leaveRest {
		numbers, loads, left := dealRest(result, m, in.Tests, max(*shards, 1))
		if rest = left; *shards > 0 {
			result.Shards, result.ShardLoads = numbers, loads
		}
	}
	if *variant != "" {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: the plan is of the variant %s: go test -tags=%s\n", result.Module, *variant, strings.Join(cfg.Build.Tags, ","))
	}
	result.Print(stdout)
	if asItWas != "" {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: the plan is not narrowed to the tests related to the change: %s\n", result.Module, asItWas)
	}
	if result.Levels != nil && (result.Tests > 0 || len(result.Picks) > 0) {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: levels (%s): %d selections at the levels took %.1f s\n", result.Module, result.Levels.ModeText(), levelSelections, levelsTook.Seconds())
	}
	if rest != nil && result.Tests > 0 {
		rest.print(result.Module, result.Tests, stdout)
	}
	if fresh != nil {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: the map was recorded %d minutes ago (%s), under the least age of %d minutes, and the plan is not of every test: this module alone asks for no recording\n", in.Module, fresh.Minutes, fresh.RecordedAt, fresh.LimitMinutes)
	}
	if *shardsOut != "" {
		numbers, err := json.Marshal(result.Shards)
		if err != nil {
			return fail.Wrap(err, codeRead, "write the shards")
		}
		file, err := os.OpenFile(*shardsOut, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return fail.Wrap(err, codeRead, "open "+*shardsOut)
		}
		_, _ = fmt.Fprintf(file, "shards=%s\ncount=%d\n", numbers, len(result.Shards))
		if err := file.Close(); err != nil {
			return fail.Wrap(err, codeRead, "write "+*shardsOut)
		}
	}
	if *out == "" {
		return nil
	}
	if !*attribution {
		result.DropAttribution()
	}
	// Without -min-age, Young is nil and the file is the plan alone, as
	// the gate reads it.
	data, err := json.MarshalIndent(recordingPlan{Plan: result, Young: fresh, afterMerge: whole, Rest: rest}, "", " ")
	if err != nil {
		return fail.Wrap(err, codeRead, "write the plan")
	}
	return writeFile(*out, data)
}

// selectorBuildList is buildList with the modules the selector itself is
// built with: the selector is built from the tree under test, and must know
// its own modules to say none of them moved. Where a module file landed after
// the map's commit, the versions of the change's base are held against the
// tree under test as well: one that the landing moved and the change moved
// back is the map's. Not so where nothing that landed stays, for the tree under
// test is the recorded one then, but for what the change does beside.
func selectorBuildList(g *git, src *trees, w world, changes []testimpact.Change) *testimpact.BuildList {
	list := buildList(g, src, changes)
	if list != nil && list.Problem == "" && slices.ContainsFunc(src.since, saysVersions) && slices.ContainsFunc(src.since, src.stays) {
		from := *src
		from.base = src.changeBase
		since := buildList(g, &from, changes)
		list.Problem = since.Problem
		for _, moved := range since.Moved {
			if !slices.ContainsFunc(list.Moved, func(m testimpact.Moved) bool { return m.Path == moved.Path }) {
				list.Moved = append(list.Moved, moved)
			}
		}
	}
	if list == nil || list.Problem != "" {
		return list
	}
	selector, ok := []string(nil), false
	if w.links != nil {
		selector, ok = w.links()
	}
	if !ok {
		list = &testimpact.BuildList{Problem: "the selector cannot read what it is built with, so it cannot say that no module of its own moved"}
	}
	list.Selector = selector
	return list
}

// recordingPlan is a plan as plan writes it: the selection's plan and, for
// a recording asked with -min-age, whether the map is young enough that
// this module asks for no recording.
type recordingPlan struct {
	testimpact.Plan
	// Young is set when the map was recorded less than -min-age ago and
	// the plan is not of every test (no FullRun file changed, the map is
	// there and trusted, its last recording of every test is not due).
	// testimpact matrix records nothing, not even a carry, when every
	// module's plan is young, and records as without it when one is not:
	// whole runs wait, never single modules.
	Young *youngMap `json:"young,omitempty"`
	// What plan -every added (missed.go).
	afterMerge
	// Rest is what plan -rest added (rest.go); nil for any other plan.
	Rest *restPlan `json:"rest,omitempty"`
}

// youngMap is a map recorded less than the least age ago.
type youngMap struct {
	// RecordedAt is the map's Map.RecordedAt.
	RecordedAt string `json:"recordedAt"`
	// Minutes is how long ago, in whole minutes; LimitMinutes the least
	// age, in whole minutes.
	Minutes      int64 `json:"minutes"`
	LimitMinutes int64 `json:"limitMinutes"`
}

// young says how long ago the map was recorded, when that is less than
// limit; nil when it is not, and for a map that does not say when it was
// recorded (every map published before Map.RecordedAt) or says a time yet
// to come: an age that cannot be told counts as old, and the landing is
// recorded as it was before the least age.
func young(m *testimpact.Map, now time.Time, limit time.Duration) *youngMap {
	at, err := time.Parse(time.RFC3339, m.RecordedAt)
	if err != nil || at.After(now) {
		return nil
	}
	age := now.Sub(at)
	if age >= limit {
		return nil
	}
	return &youngMap{RecordedAt: m.RecordedAt, Minutes: int64(age / time.Minute), LimitMinutes: int64(limit / time.Minute)}
}

// commitsBehind counts the trunk's commits from the map's commit to the
// change's base, or to head, or to the tree's HEAD, whichever is given
// first, along the first parents; nil when git cannot count them.
func commitsBehind(g *git, mapCommit, base, head string) *int {
	to := base
	if to == "" {
		to = head
	}
	if to == "" {
		to = "HEAD"
	}
	count := 0
	if to == mapCommit {
		return &count
	}
	out, err := g.output("rev-list", "--count", "--first-parent", mapCommit+".."+to)
	if err != nil {
		return nil
	}
	count, err = strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || count < 0 {
		return nil
	}
	return &count
}

// distrust says why a map is not to be trusted with a selection, empty when
// it is: it is of this module, names a whole commit, and that commit is one
// the trunk holds. A map of a commit the trunk never held (a branch's, a
// forged one) would be compared with the tree under test as if the tests
// had passed there.
func distrust(g *git, m *testimpact.Map, module, trunk string) string {
	if m.Module != module {
		return "the map is of the module " + m.Module + ", not of " + module
	}
	if !isCommitID(m.Commit) {
		return "the map names no whole commit"
	}
	if !g.hasCommit(m.Commit) {
		return "the commit " + m.Commit + " the map was recorded on is not in this clone"
	}
	if trunk == "" {
		return ""
	}
	if !g.hasCommit(trunk) {
		return "the trunk " + trunk + " is not in this clone, so the map's commit cannot be checked against it"
	}
	if !g.isAncestor(m.Commit, trunk) {
		return "the commit " + m.Commit + " the map was recorded on is not on the trunk " + trunk
	}
	return ""
}

// isCommitID reports whether text is a commit's full name: 40 hex digits.
func isCommitID(text string) bool {
	if len(text) != 40 {
		return false
	}
	for _, r := range text {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// stale says why a recording after this map records every test, empty when
// it need not: the last recording of every test together is the backstop
// for whatever a selection got wrong, and is repeated after limit.
func stale(m *testimpact.Map, now time.Time, limit time.Duration) string {
	at, err := time.Parse(time.RFC3339, m.FullAt)
	if err != nil {
		return "the map does not say when every test was last recorded together"
	}
	if at.After(now) {
		return "the map says every test was last recorded together at " + m.FullAt + ", which is yet to come"
	}
	if age := now.Sub(at); age > limit {
		return fmt.Sprintf("every test was last recorded together %s ago (%s, at %s): more than %s", age.Round(time.Hour), m.FullAt, m.FullCommit, limit)
	}
	return ""
}

// phase is the part of spread a module's name stands for: the same for the
// same module every time, and different from module to module, in whole
// minutes: a spread under a minute is none.
func phase(module string, spread time.Duration) time.Duration {
	if spread < time.Minute {
		return 0
	}
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(module))
	return time.Duration(int64(hash.Sum32())%int64(spread/time.Minute)) * time.Minute
}

// shardSeconds is what one shard of a recording is given, in seconds of
// tests as recorded (recordingShards). What a shard costs beside its tests,
// the listing of the module's packages and the writing of its map, is paid
// once for each, and a package cut over two of them is built in both: a
// recording is dealt over no more shards than its tests fill.
const shardSeconds = 300

// unrecordedSeconds is what a test counts for that no recording has a time
// of: one the map does not hold, and every test without a map. Nothing is
// known of such a test, and a module recorded for the first time is dealt
// over several shards rather than left in one that may be long.
const unrecordedSeconds = 10

// processMillis is what a recording takes for each test beside the time the
// map holds of it, in which its process's start and end are: the reading of
// its coverage profile and the choice of the next test. Measured over the
// recordings of a large workspace, as what they took longer than the map
// says their tests did together (Cost.Wall): one or two hundredths of the
// tests' time, and more only where each profile lists the code of a whole
// server.
const processMillis = 20

// recordingMillis is what a recording of the plan is taken to cost, in
// milliseconds of tests as recorded: each test counts for what the map says
// its own recording took, and for its process, and one no recording has a
// time of for unrecordedSeconds. Where the plan says what each test cost
// (Plan.Costs), a test that was recorded beside others counts for its share
// of the time they took together (Cost.Wall), not for its own time, which
// was longer for the tests beside it: a recording that ran its tests side by
// side is over sooner, and needs fewer shards.
//
// A plan of every test that does not say what each test cost counts what
// the map holds of all of them together, or unrecordedSeconds for each where
// that is more: which of them the map holds no time of is not known.
func recordingMillis(p testimpact.Plan) int64 {
	const unrecorded = unrecordedSeconds * 1000
	if p.Mode == testimpact.ModeFull {
		if len(p.Costs) == 0 {
			return max(p.Millis, int64(p.Tests)*unrecorded)
		}
		millis := int64(max(p.Tests-len(p.Costs), 0)) * unrecorded
		for _, cost := range p.Costs {
			if took := cost.Wall(); took > 0 {
				millis += took + processMillis
			} else {
				millis += unrecorded
			}
		}
		return millis
	}
	millis := p.PickedMillis
	for _, pick := range p.Picks {
		if pick.Millis == 0 {
			millis += unrecorded
			continue
		}
		millis += processMillis
		if cost, known := p.Costs[pick.Package+" "+pick.Name]; known && cost.Wall() > 0 && cost.Wall() < pick.Millis {
			millis -= pick.Millis - cost.Wall()
		}
	}
	return max(millis, 0)
}

// recordingShards numbers the shards a recording of the plan is dealt over
// and says what each holds (testimpact.ShardLoads): as many as its tests
// fill at shardSeconds each, but at most most, and no more than there are
// tests; none for a plan with no test to record: nothing is installed,
// generated or started for it. m is the map the plan was made from, nil
// without one, and tests are the tests to record (toRecord).
//
// A package that fits into a shard is dealt whole, so a shard may hold more
// than its even part of the recording. Where that is more than shardSeconds,
// the recording is dealt over one shard more, until none holds more but one
// of a single test, or there are most.
func recordingShards(p testimpact.Plan, m *testimpact.Map, tests map[string][]string, most int) ([]int, []testimpact.ShardLoad) {
	held := 0
	for _, names := range tests {
		held += len(names)
	}
	most = min(most, held)
	if most == 0 {
		return []int{}, []testimpact.ShardLoad{}
	}
	const given = shardSeconds * 1000
	over := func(load testimpact.ShardLoad) bool {
		return load.Tests > 1 && load.Millis+int64(load.Tests)*processMillis > given
	}
	count := int(min(max((recordingMillis(p)+given-1)/given, 1), int64(most)))
	loads := testimpact.ShardLoads(m, tests, count)
	for count < most && slices.ContainsFunc(loads, over) {
		count++
		loads = testimpact.ShardLoads(m, tests, count)
	}
	numbers := make([]int, count)
	for i := range numbers {
		numbers[i] = i
	}
	return numbers, loads
}

// toRecord are the tests a recording of the plan records, by package
// directory: every test of the tree for a plan of every test, else the
// plan's picks. record deals the same over its shards.
func toRecord(p testimpact.Plan, tests map[string][]string) map[string][]string {
	if p.Mode == testimpact.ModeFull {
		return tests
	}
	picked := map[string][]string{}
	for _, pick := range p.Picks {
		picked[pick.Package] = append(picked[pick.Package], pick.Name)
	}
	return picked
}

// shardWeights is what each shard of the plan counts for where the shards
// are dealt over the jobs: its tests, and in Millis its weight, the
// milliseconds the plan says those tests took when they were recorded
// (Plan.ShardLoads). In a module the map holds no time of, each test of a
// shard weighs mean, the mean recorded test of the other modules. A plan
// that does not say what its shards hold weighs in equal parts of what its
// recording is taken to cost.
func shardWeights(p testimpact.Plan, mean int64) []testimpact.ShardLoad {
	weights := make([]testimpact.ShardLoad, len(p.Shards))
	if len(p.ShardLoads) != len(p.Shards) {
		for i := range weights {
			weights[i].Millis = recordingMillis(p) / int64(len(p.Shards))
		}
		return weights
	}
	timed := recordedLoad(p) > 0
	for i, load := range p.ShardLoads {
		weights[i] = load
		if !timed {
			weights[i].Millis = int64(load.Tests) * mean
		}
	}
	return weights
}

// recordedLoad is the recorded time the plan's shards hold together, zero
// for a plan that names none.
func recordedLoad(p testimpact.Plan) int64 {
	var millis int64
	if len(p.ShardLoads) == len(p.Shards) {
		for _, load := range p.ShardLoads {
			millis += load.Millis
		}
	}
	return millis
}

// readMap reads the map file; without one it returns why there is none.
func readMap(file string) (*testimpact.Map, string) {
	if file == "" {
		return nil, "no map file was given"
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "the map file " + file + " is not there (none published yet, or none fetched)"
	}
	if err != nil {
		return nil, "the map file " + file + " cannot be read"
	}
	m, err := testimpact.ReadBytes(data)
	if err != nil {
		return nil, err.Error()
	}
	return m, ""
}

// readLevels reads the shared level file for a plan of module from the map
// of mapCommit: its levels by the scope's key, and where it gives none,
// every rule at its widest and why (no file, one that cannot be read, one
// of another format, module or map commit). A file that is not JSON, or
// names a rule or a level this version does not know (a newer version's
// may), is set aside as fetch -levels-out sets it aside, by the same
// testimpact.ReadLevelFile: every rule is at its widest, the plan says why,
// and its levels name no file they were read from (PlanLevels.From).
func readLevels(file, module, mapCommit string, scope testimpact.TrustScope) (testimpact.Levels, string, *testimpact.LevelFrom) {
	if file == "" {
		return testimpact.Levels{}, "no level file was given (-levels)", nil
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return testimpact.Levels{}, "the level file " + file + " is not there (none published yet, or none fetched)", nil
	}
	if err != nil {
		return testimpact.Levels{}, "the level file " + file + " cannot be read: " + err.Error(), nil
	}
	f, err := testimpact.ReadLevelFile(data, file)
	if err != nil {
		return testimpact.Levels{}, "the level file " + file + " is set aside: " + err.Error(), nil
	}
	shared, problem := f.Shared(module, mapCommit, scope)
	return shared, problem, &testimpact.LevelFrom{MapCommit: f.MapCommit, SHA256: f.Digest}
}

// writeFile writes a file whole and renames it into place.
func writeFile(file string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return fail.Wrap(err, codeRead, "make the directory of "+file)
	}
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fail.Wrap(err, codeRead, "write "+file)
	}
	if err := os.Rename(tmp, file); err != nil {
		return fail.Wrap(err, codeRead, "write "+file)
	}
	return nil
}

// ---- run

func runPlan(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact run", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root")
	configFile := configFlag(flags)
	planFile := flags.String("plan", "", "the plan (testimpact plan -out)")
	dryRun := flags.Bool("n", false, "print the commands and run nothing")
	count := flags.Int("count", 1, "go test's -count, 1 or more: each picked test runs that many times and is never answered from Go's test cache")
	only := flags.String("packages", "", "run only the picked tests of these package directories under the root, separated by commas, each one the plan picks tests in (default: every package of the plan)")
	variant := variantFlag(flags, "run the picked tests; the plan must be of the same variant (plan -variant),")
	rest := flags.Bool("rest", false, "run the tests that a plan made with plan -rest leaves out of the recording, and write how each ended to -out for testimpact merge; -packages then takes the rest of each package whole, whatever its shard, and -variant runs it in that variant's pass")
	shardText := flags.String("shard", "", "with -rest: run what the plan deals to shard k of n, as k/n (default: 0/1)")
	printed := flags.Bool("printed", false, "with -rest: keep in that file the end of what each failed test printed, as record -printed does")
	out := flags.String("out", "", "with -rest: write how each test ended to this file; testimpact merge takes it among the shards")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	if !*rest && (*shardText != "" || *out != "" || *printed) {
		return fail.New(entry.CodeUsage, "run takes -shard, -printed and -out with -rest alone")
	}
	// -packages given, even empty, names the packages to run; left out, the
	// plan runs whole.
	var listed []string
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "packages" {
			listed = []string{}
		}
	})
	if listed != nil {
		for dir := range strings.SplitSeq(*only, ",") {
			if strings.TrimSpace(dir) == "" {
				return fail.Newf(entry.CodeUsage, "testimpact run -packages %q names an empty package: it takes package directories under the root, separated by commas, such as libs/payments/fees", *only)
			}
			if dir = path.Clean(dir); !contains(listed, dir) {
				listed = append(listed, dir)
			}
		}
	}
	// A picked test runs: the plan picked it because the change reaches it,
	// and Go's test cache keys a result by the test's binary, its arguments,
	// the environment it read and the files it opened under its own module's
	// root only. A change the binary does not hold (a migration or fixture
	// outside the module, any other file outside the module, the state of a
	// database) would be answered "ok ... (cached)" with the result of a tree
	// without it. So go test always gets -count, and a count that would leave
	// it out is refused.
	if *count < 1 {
		return fail.Newf(entry.CodeUsage, "testimpact run -count %d: the count is 1 or more, since a picked test is never answered from Go's test cache, which does not see a file outside the test's module nor the state of a database; leave -count out for 1", *count)
	}
	cfg, err := readConfig(*configFile, *root)
	if err != nil {
		return err
	}
	if *rest {
		return runRest(ctx, w, cfg, restFlags{
			root: *root, plan: *planFile, shard: cmp.Or(*shardText, "0/1"), out: *out, packages: listed, variant: *variant, count: *count, dryRun: *dryRun, printed: *printed,
		}, stdout, stderr)
	}
	data, err := os.ReadFile(*planFile)
	if err != nil {
		return fail.Wrap(err, codeRead, "read the plan "+*planFile)
	}
	var p testimpact.Plan
	if err := json.Unmarshal(data, &p); err != nil {
		return fail.Wrap(err, codeRead, "read the plan "+*planFile)
	}
	if p.Mode != testimpact.ModePicked {
		return fail.Newf(entry.CodeUsage, "the plan's mode is %q: run takes a picked plan; a full plan runs the module's own target", p.Mode)
	}
	// A plan counts the tests of one pass's build: it runs in that pass
	// alone, built with its tags, in an environment that sets its
	// variables.
	if p.Variant != *variant {
		switch {
		case p.Variant == "":
			return fail.Newf(entry.CodeUsage, "run -variant %s: the plan is of the plain pass; plan it with -variant %s", *variant, *variant)
		default:
			return fail.Newf(entry.CodeUsage, "the plan is of the variant %s: run it with -variant %s", p.Variant, p.Variant)
		}
	}
	if cfg, err = forVariant(cfg, *variant, "run", w.getenv, true); err != nil {
		return err
	}
	// The plan is a file: where go test runs and on what is checked against
	// the workspace, not taken from it.
	modules, err := workspace.Uses(*root)
	if err != nil {
		return err
	}
	if !contains(modules, p.Module) {
		return fail.Newf(entry.CodeUsage, "the plan's module %q is no module of go.work", p.Module)
	}
	for _, r := range p.Runs {
		for _, pkg := range r.Packages {
			if !strings.HasPrefix(pkg, "./") || strings.Contains(pkg, "..") {
				return fail.Newf(entry.CodeUsage, "the plan names the package %q: a package of a run is a directory under the module, ./<dir>", pkg)
			}
		}
	}
	runs := p.Runs
	if listed != nil {
		if runs, err = runsOf(p, listed); err != nil {
			return err
		}
	}
	if says := p.RelatedSays(); says != "" {
		_, _ = fmt.Fprintln(stdout, says)
	}
	failed := 0
	for _, r := range runs {
		goArgs := []string{"test", "-count=" + strconv.Itoa(*count)}
		if tags := cfg.Build.Tags; len(tags) > 0 {
			// The tests are built as the config's build section says.
			goArgs = append(goArgs, "-tags="+strings.Join(tags, ","))
		}
		goArgs = append(append(goArgs, "-run", r.Pattern), r.Packages...)
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: go %s\n", p.Module, shellLine(goArgs))
		if *dryRun {
			continue
		}
		if err := w.programs.stream(ctx, filepath.Join(*root, filepath.FromSlash(p.Module)), stdout, stderr, "go", goArgs...); err != nil {
			failed++
		}
	}
	if failed > 0 {
		return fail.Newf(codeFailed, "tests failed in %d of %d go test calls", failed, len(runs))
	}
	return nil
}

// runsOf returns the go test calls of a picked plan that test the listed
// package directories (under the root, as the plan's picks name them), each
// call with only those of its packages. A call's pattern stays as it is: a
// package shares a call only when no name of the call is an unpicked test of
// it (testimpact.Plan.GoRuns), so the pattern runs exactly the picked tests
// of whichever of its packages remain. A listed package that no call of the
// plan tests is refused: a typo, or a package whose tests the plan did not
// pick, would otherwise run nothing and pass.
func runsOf(p testimpact.Plan, listed []string) ([]testimpact.Run, error) {
	// dirOf turns a call's package, ./<dir> under the module, into the
	// package's directory under the root.
	dirOf := func(pkg string) string {
		return path.Join(p.Module, strings.TrimPrefix(pkg, "./"))
	}
	var known []string
	for _, r := range p.Runs {
		for _, pkg := range r.Packages {
			if dir := dirOf(pkg); !contains(known, dir) {
				known = append(known, dir)
			}
		}
	}
	for _, dir := range listed {
		if !contains(known, dir) {
			sort.Strings(known)
			return nil, fail.Newf(entry.CodeUsage, "testimpact run -packages names %q, a package the plan picks no test in: it takes package directories under the root, and the plan's are %s", dir, strings.Join(known, ", "))
		}
	}
	var runs []testimpact.Run
	for _, r := range p.Runs {
		kept := testimpact.Run{Pattern: r.Pattern}
		for _, pkg := range r.Packages {
			if contains(listed, dirOf(pkg)) {
				kept.Packages = append(kept.Packages, pkg)
			}
		}
		if len(kept.Packages) > 0 {
			runs = append(runs, kept)
		}
	}
	return runs, nil
}

// shellLine joins args as a shell would read them back.
func shellLine(args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = arg
		plain := func(r rune) bool {
			return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:,+@%", r)
		}
		if arg == "" || strings.ContainsFunc(arg, func(r rune) bool { return !plain(r) }) {
			quoted[i] = "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
		}
	}
	return strings.Join(quoted, " ")
}

// ---- merge

func merge(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact merge", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root, for -previous")
	configFile := configFlag(flags)
	previous := flags.String("previous", "", "the map before: the shards hold the tests a landing reaches, every other test is carried from it")
	planFile := flags.String("plan", "", "the plan the shards were recorded by: a plan of every test carries no test, a plan of none needs no shard")
	recordedFile := flags.String("recorded", "", "write which tests the shards hold, and which of them failed, to this file (testimpact backstop)")
	testsFile := flags.String("tests", "", "with -previous: the tests of the tree, as plan -tests takes them, for tests that are no Go tests; default: the Go tests of the module's test files")
	forgetFile := flags.String("forget-sometimes", "", "a file of functions, one <file>#<function> a line, whose marks as executed only sometimes the map drops: once, for marks a change of the recorder made")
	out := flags.String("out", "", "write the map to this file")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	if *out == "" || (flags.NArg() == 0 && *planFile == "") {
		return fail.New(entry.CodeUsage, "merge takes -out <map> and the shard files")
	}
	cfg, err := readConfig(*configFile, *root)
	if err != nil {
		return err
	}
	g := &git{ctx: ctx, root: *root, programs: w.programs}
	var p *recordingPlan
	var picked map[string][]string
	if *planFile != "" {
		if p, picked, err = readRecordingPlan(*planFile); err != nil {
			return err
		}
	}
	// The shards' maps, and what the plain runs beside them came to
	// (testimpact run -rest).
	shards, ran, err := splitResults(flags.Args(), os.ReadFile)
	if err != nil {
		return err
	}
	if p == nil && len(shards) == 0 {
		return fail.New(entry.CodeUsage, "merge takes -out <map> and the shard files")
	}
	var m *testimpact.Map
	if len(shards) == 0 {
		// Nothing was recorded: a plan that picked nothing, or every shard
		// was lost. The map is of the clone's commit, with no test of its
		// own.
		commit, err := g.output("rev-parse", "HEAD")
		if err != nil {
			return err
		}
		m = testimpact.Build(strings.TrimSpace(string(commit)), p.Module, nil, nil, nil)
	} else {
		var err error
		if m, err = testimpact.Merge(shards); err != nil {
			return err
		}
	}
	if p != nil && p.Module != m.Module {
		return fail.Newf(entry.CodeUsage, "the plan is of the module %q, the recording of %q", p.Module, m.Module)
	}
	if err := checkRan(ran, p, m.Module, m.Commit); err != nil {
		return err
	}
	fresh := m
	all := p == nil || picked == nil
	if lost := lostPart(p, shards); all && lost != "" {
		// Nothing says what the tests of a lost shard did. A map without them
		// would have every plan select them, and one stamped as a recording of
		// every test would put the next one off, which records them.
		return fail.New(codeRead, lost+": no map is written, and the map before stays the newest")
	}
	now := w.clock.Now().UTC().Format(time.RFC3339)
	if all {
		// Every test was recorded: the map says so.
		m.FullCommit, m.FullAt = m.Commit, now
	}
	var before *testimpact.Map
	if *previous != "" {
		var problem string
		before, problem = readMap(*previous)
		switch {
		case before != nil && !g.hasCommit(before.Commit):
			// A trunk that was rewritten: the map before is of a commit
			// the clone no longer has, and nothing can be compared with
			// it. A recording of every test starts afresh.
			if !all {
				return fail.New(codeGit, "the map before is of "+before.Commit+", which is not in this clone, and the recording is not of every test")
			}
			_, _ = fmt.Fprintf(stdout, "testimpact: %s: the map before is of %s, which is not in this clone: nothing is kept from it\n", m.Module, before.Commit)
			before = nil
		case before != nil:
			var relinked []string
			if p != nil {
				relinked = p.Relinked
			}
			carried, err := carry(cfg, g, *root, before, m, all, picked, relinked, *testsFile)
			if err != nil {
				return err
			}
			if all {
				carried.FullCommit, carried.FullAt, carried.RanCommit = m.Commit, now, ""
			}
			_, _ = fmt.Fprintf(stdout, "testimpact: %s: %d tests recorded at %s, %d carried from the map of %s\n", m.Module, len(m.Tests), m.Commit, len(carried.Tests)-len(m.Tests), before.Commit)
			m = carried
		case !all:
			return fail.New(codeRead, "the map before: "+problem)
		}
	}
	if !all && *previous == "" {
		return fail.New(entry.CodeUsage, "the plan is not of every test: merge needs the map before, -previous")
	}
	// Every map merge writes says when: a recorded one and one carried to
	// the landing's commit alike (plan -min-age reads it).
	m.RecordedAt = now
	var rest *restDone
	if p != nil && p.Rest != nil {
		if rest, err = restOf(cfg, g, *root, m, before, fresh, p, shards, ran); err != nil {
			return err
		}
		rest.print(m.Module, p.Rest.Tests, stdout)
	}
	if *forgetFile != "" {
		keys, err := readForget(*forgetFile)
		if err != nil {
			return err
		}
		dropped := m.ForgetSometimes(keys)
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: %d of %d listed functions no longer marked as executed only sometimes\n", m.Module, dropped, len(keys))
	}
	if *recordedFile != "" {
		done := recordedTests{Commit: fresh.Commit, FailedIn: failedIn(shards), Rest: rest}
		seed := func(id, failure string) {
			if failure == "" {
				return
			}
			if done.SeedFailures == nil {
				done.SeedFailures = map[string]string{}
			}
			done.SeedFailures[id] = failure
		}
		for _, t := range fresh.Tests {
			done.Recorded = append(done.Recorded, t.ID())
			if !t.Passed {
				done.Failed = append(done.Failed, t.ID())
				seed(t.ID(), t.SeedFailure)
				if t.Output != "" {
					if done.Outputs == nil {
						done.Outputs = map[string]string{}
					}
					done.Outputs[t.ID()] = t.Output
				}
			}
		}
		if rest != nil {
			// A test that failed plainly is one of the failed ones.
			for _, id := range slices.Sorted(maps.Keys(rest.Failed)) {
				if !slices.Contains(done.Failed, id) {
					done.Failed = append(done.Failed, id)
				}
				seed(id, rest.Failed[id].Seed)
			}
		}
		data, err := json.MarshalIndent(done, "", " ")
		if err != nil {
			return fail.Wrap(err, codeRead, "write the recorded tests")
		}
		if err := writeFile(*recordedFile, data); err != nil {
			return err
		}
	}
	// A failure in Seed is the recording's to judge (backstop), and what a
	// failed test printed is tell's to show, not the map's to keep. Both are
	// cleared after the recorded tests are written:
	// without a map before, the map is the recording itself (fresh).
	for i := range m.Tests {
		m.Tests[i].SeedFailure, m.Tests[i].Output = "", ""
	}
	return writeMap(m, *out, stdout)
}

// lostPart says which part of a recording of every test is not there: all of
// it, or some of the shards that its plan deals the plain pass over
// (testimpact.Plan.Shards); "" for none, and where no plan says how many they
// are. A variant's pass does not count: no plan says over how many shards that
// is dealt, or whether the module still has one.
func lostPart(p *recordingPlan, shards []*testimpact.Map) string {
	if len(shards) == 0 {
		return "no shard of a recording of every test is there"
	}
	if p == nil {
		return ""
	}
	if of, there := len(p.Shards), plainShards(shards); there < of {
		return fmt.Sprintf("of the %d shards of a recording of every test only %d are there", of, there)
	}
	return ""
}

// plainShards counts the shards' maps of the plain pass.
func plainShards(shards []*testimpact.Map) int {
	plain := 0
	for _, shard := range shards {
		if shard.Variant == "" {
			plain++
		}
	}
	return plain
}

// readForget reads the functions of merge -forget-sometimes: one key a
// line, "<file>#<function>"; blank lines are left out.
func readForget(file string) ([]string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fail.Wrap(err, codeRead, "read the functions to forget "+file)
	}
	var keys []string
	for line := range strings.Lines(string(data)) {
		key := strings.TrimSpace(line)
		if key == "" {
			continue
		}
		if !strings.Contains(key, "#") {
			return nil, fail.Newf(entry.CodeUsage, "%s: %q is no function: one <file>#<function> a line", file, key)
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// recordedTests is what a recording's shards hold: merge writes it,
// backstop reads it.
type recordedTests struct {
	Commit   string   `json:"commit"`
	Recorded []string `json:"recorded"`
	Failed   []string `json:"failed,omitempty"`
	// FailedIn says of the failed tests that failed in the recordings of variants'
	// passes and not in that of the plain pass which variants these are, by
	// "<package> <name>" (failedIn).
	FailedIn map[string][]string `json:"failedIn,omitempty"`
	// SeedFailures are how the failed tests that failed in Seed failed
	// there (testimpact.SeedFailure), by "<package> <name>".
	SeedFailures map[string]string `json:"seedFailures,omitempty"`
	// Outputs are what is kept of what each failed test printed (kept), by
	// "<package> <name>": tell shows it in its issue.
	Outputs map[string]string `json:"outputs,omitempty"`
	// Rest is what the plain runs of the tests the plan left out came to
	// (plan -rest, rest.go); nil for the recording of any other plan. The
	// tests that failed plainly are in Failed too.
	Rest *restDone `json:"rest,omitempty"`
}

// readPlan reads a plan and the tests it picks, by package; nil for a plan
// of every test.
func readPlan(file string) (*testimpact.Plan, map[string][]string, error) {
	p, picked, err := readAnyPlan(file)
	if err != nil {
		return nil, nil, err
	}
	return &p.Plan, picked, nil
}

// readRecordingPlan reads the plan of a recording, with what plan -min-age added.
// A plan narrowed to the tests related to a change is refused: made by it, a map
// would carry the tests left out as if the change did not reach them.
func readRecordingPlan(file string) (*recordingPlan, map[string][]string, error) {
	p, picked, err := readAnyPlan(file)
	if err == nil && p.Related != nil {
		return nil, nil, fail.Newf(entry.CodeUsage, "the plan %s is narrowed to the tests related to a change (plan -related), and leaves %d picked tests to a later run: no recording is made or judged by it", file, len(p.Related.LeftOut))
	}
	return p, picked, err
}

// readAnyPlan reads a plan, whoever it is for.
func readAnyPlan(file string) (*recordingPlan, map[string][]string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, fail.Wrap(err, codeRead, "read the plan "+file)
	}
	var p recordingPlan
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, nil, fail.Wrap(err, codeRead, "read the plan "+file)
	}
	switch p.Mode {
	case testimpact.ModeFull:
		return &p, nil, nil
	case testimpact.ModePicked, testimpact.ModeEmpty:
	default:
		return nil, nil, fail.Newf(entry.CodeUsage, "the plan's mode is %q", p.Mode)
	}
	picked := map[string][]string{}
	for _, pick := range p.Picks {
		picked[pick.Package] = append(picked[pick.Package], pick.Name)
	}
	return &p, picked, nil
}

// backstop holds a recording against its plan. It says how many of the
// tests that were to be recorded were not (a lost shard, a job cut off):
// those are not in the map and so are always selected. And for a recording
// of every test that took the place of a plan (Plan.Instead), each test
// that failed and that the plan would not have picked is printed as MISS,
// in the summary too, and the command ends with testimpact.failed: the
// selection would have let that failure through. A test the plan left out
// only because a stand-in answered for its Seed (Instead.SeedDropped), and
// that failed in Seed as a stand-in did in this recording (merge -recorded
// keeps how each failed there), is printed as ANSWERED and is no MISS. It
// fails for nothing else, so that a red step of it means only that.
//
// With -selections (the run after a merge, whose plan is of every test
// each time) the failed tests are held against what the gate's merge-queue
// runs selected for the pull requests that landed since the recording
// before: a failed test the newest of them left out is a MISS, named with
// those pull requests and the rule that left it out; one the newest
// selected is a flake or a queue fault and is named apart (missed.go). No
// failure is answered by a stand-in there: the gate's run that left the
// test out passed, its stand-in with it; a stand-in that failed alike in
// the recording is named with the MISS.
//
// With -attribution (what attribute said of the recording's failed tests)
// each verdict is printed with the failed test's class beside it, "MISS
// (inherited)". The classes change no verdict and not the exit status; a
// file that cannot be read, or is of another recording, is said so and
// passed over.
//
// Each failed test that would be a MISS runs again first, in the root at
// the recording's commit (recordedonly.go): one that passes under go test
// -run and fails again under the recorder failed only when recorded. It is
// printed as a warning with what the recorder printed, counted apart, and
// is no MISS; anything that cannot tell keeps the MISS.
func backstop(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact backstop", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root")
	configFile := configFlag(flags)
	planFile := flags.String("plan", "", "the plan the recording was made by")
	recordedFile := flags.String("recorded", "", "what the recording's shards hold (testimpact merge -recorded)")
	summary := flags.String("summary", "", "append the comparison to this file as Markdown (the job's summary)")
	testsFile := flags.String("tests", "", "the tests of the tree, as plan -tests takes them, for tests that are no Go tests")
	selectionsFile := flags.String("selections", "", "what the gate's merge-queue runs selected for the landings since the recording before (testimpact selections): a failed test is held against them, pull request by pull request")
	attributionPath := flags.String("attribution", "", "what testimpact attribute said of the recording's failed tests: each one's class is printed beside its verdict, which it does not change")
	confirm := flags.Int("confirm", confirmMost, "how many failed tests that would be a MISS run again at most, at the recording's commit in the root (go test -run, then the recorder), before they count: one that passes under go test -run and fails again under the recorder failed only when recorded, and is no MISS; 0 runs none, and each stays a MISS")
	confirmWithin := flags.Duration("confirm-budget", confirmBudget, "the time those runs again may take; a test whose run is past it stays a MISS")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	cfg, err := readConfig(*configFile, *root)
	if err != nil {
		return err
	}
	whole, picked, err := readRecordingPlan(*planFile)
	if err != nil {
		return err
	}
	p := &whole.Plan
	data, err := os.ReadFile(*recordedFile)
	if err != nil {
		return fail.Wrap(err, codeRead, "read the recorded tests "+*recordedFile)
	}
	var done recordedTests
	if err := json.Unmarshal(data, &done); err != nil {
		return fail.Wrap(err, codeRead, "read the recorded tests "+*recordedFile)
	}
	// The tests that were to be recorded: the plan's picks, or every test
	// of the tree.
	var due []string
	if picked == nil {
		src := &trees{git: &git{ctx: ctx, root: *root, programs: w.programs}, root: *root, cfg: cfg}
		tests, err := src.testsOrGiven(p.Module, *testsFile)
		if err != nil {
			return err
		}
		for dir, names := range tests {
			for _, name := range names {
				due = append(due, dir+" "+name)
			}
		}
	}
	for dir, names := range picked {
		for _, name := range names {
			due = append(due, dir+" "+name)
		}
	}
	sort.Strings(due)
	if whole.Rest != nil && done.Rest == nil {
		return fail.Newf(entry.CodeUsage, "the plan %s leaves tests to run plainly, and %s says nothing of them: testimpact merge -plan writes it", *planFile, *recordedFile)
	}
	var lost, missed []string
	// answered are the failed tests a stand-in for Seed answered for, each
	// with the stand-in (testimpact.SeedAnswer).
	answered := map[string]string{}
	for _, id := range due {
		if !contains(done.Recorded, id) {
			lost = append(lost, id)
		}
	}
	// The run after a merge: the failed tests are held against what the
	// gate's runs selected before the merge (missed.go). Without that, or
	// when it cannot be read, against the recording's own plan.
	var held *heldAgainst
	unread := ""
	if *selectionsFile != "" {
		held, unread = holdAgainst(*selectionsFile, whole, done, cfg.GateName())
	}
	// What attribute said of each failed test, printed beside the verdict.
	var classes map[string]testimpact.FailureClass
	unattributed := ""
	if *attributionPath != "" {
		if a, err := readAttribution(*attributionPath, p.Module, done.Commit); err != nil {
			unattributed = err.Error()
		} else {
			classes = a.classes()
		}
	}
	if held != nil {
		held.classes = classes
	}
	switch {
	case held != nil:
		missed = held.missed()
	case p.Instead != nil:
		for _, id := range done.Failed {
			if contains(p.Instead.Picks, id) {
				continue
			}
			if standIn := testimpact.SeedAnswer(id, done.SeedFailures[id], p.Instead.SeedStandIns, p.Instead.SeedDropped, done.SeedFailures); standIn != "" {
				answered[id] = standIn
				continue
			}
			missed = append(missed, id)
		}
	case whole.Rest != nil && picked != nil:
		// The rest ran plainly beside the plan's picks: what the plan left
		// out and that failed.
		for _, id := range done.Failed {
			if _, isPick := whole.reasonOf(id); isPick {
				continue
			}
			if standIn := testimpact.SeedAnswer(id, done.SeedFailures[id], p.SeedStandIns, p.SeedDropped, done.SeedFailures); standIn != "" {
				answered[id] = standIn
				continue
			}
			missed = append(missed, id)
		}
	}
	var plain map[string]plainFailure
	if done.Rest != nil {
		plain = done.Rest.Failed
	}
	// A test that would be a MISS runs again: one that failed only when
	// recorded is no MISS (recordedonly.go).
	only, stays, err := confirmMisses(ctx, w, cfg, *root, *configFile, p.Module, done.Commit, missed, plain, done.passesOf, *confirm, *confirmWithin, stdout)
	if err != nil {
		return err
	}
	if held != nil {
		held.recordedOnly(only)
		missed = held.missed()
	} else {
		missed = slices.DeleteFunc(missed, func(id string) bool { _, ok := only[id]; return ok })
	}
	var text, mark strings.Builder
	_, _ = fmt.Fprintf(&text, "testimpact: %s: backstop at %s: %d of %d tests that were to be recorded were recorded, %d were not, %d failed\n", p.Module, done.Commit, len(due)-len(lost), len(due), len(lost), len(done.Failed))
	_, _ = fmt.Fprintf(&mark, "### Test selection, the backstop: %s\n\nAt `%s`: **%d of %d** tests that were to be recorded were recorded, **%d were not** (they are not in the map and are always selected), %d failed.\n\n", p.Module, done.Commit, len(due)-len(lost), len(due), len(lost), len(done.Failed))
	for _, id := range lost {
		_, _ = fmt.Fprintf(&text, "testimpact: not recorded: %s\n", id)
		_, _ = fmt.Fprintf(&mark, "- not recorded `%s`\n", id)
	}
	if done.Rest != nil && whole.Rest != nil {
		_, _ = fmt.Fprintf(&text, "testimpact: %s: backstop: %d of %d tests of the rest ran plainly, %d were not judged\n", p.Module, len(done.Rest.Ran), whole.Rest.Tests, done.Rest.unjudged())
		_, _ = fmt.Fprintf(&mark, "**%d of %d** tests that the plan left out of the recording ran plainly, **%d were not judged**.\n\n", len(done.Rest.Ran), whole.Rest.Tests, done.Rest.unjudged())
		done.Rest.printUnjudged(p.Module, &text, &mark)
	}
	if unread != "" {
		_, _ = fmt.Fprintf(&text, "testimpact: %s: backstop: what the %s selected before the merge was not read (%s): the recording is held against its own plan\n", p.Module, cfg.GateName(), unread)
	}
	if unattributed != "" {
		_, _ = fmt.Fprintf(&text, "testimpact: %s: backstop: the attribution was not read (%s): no class is printed\n", p.Module, unattributed)
	}
	for _, line := range stays {
		_, _ = fmt.Fprintf(&text, "testimpact: %s: backstop: %s\n", p.Module, line)
	}
	switch {
	case held != nil:
		held.print(&text, &mark)
	case p.Instead == nil && picked == nil:
		_, _ = fmt.Fprintf(&text, "testimpact: %s: backstop: every test was to be recorded, with no plan to hold the recording against\n", p.Module)
	case whole.Rest != nil && picked != nil:
		_, _ = fmt.Fprintf(&text, "testimpact: %s: backstop: the tests the plan for the changes since the map's commit %s left out ran plainly beside its %d picks; %d MISS%s\n", p.Module, p.MapCommit, len(p.Picks), len(missed), onlyCount(len(only)))
		_, _ = fmt.Fprintf(&mark, "The tests the plan for the changes since the map's commit `%s` left out ran plainly beside its %d picks. **MISS: %d** (a test that failed and that the plan had not picked)%s.\n\n", p.MapCommit, len(p.Picks), len(missed), onlyCount(len(only)))
	case p.Instead == nil:
		_, _ = fmt.Fprintf(&text, "testimpact: %s: backstop: the recording is of the plan's own picks: nothing to hold it against\n", p.Module)
	default:
		_, _ = fmt.Fprintf(&text, "testimpact: %s: backstop: every test was to be recorded in place of a plan of %d tests for the changes since the map's commit %s; %d MISS%s\n", p.Module, len(p.Instead.Picks), p.Instead.Since, len(missed), onlyCount(len(only)))
		_, _ = fmt.Fprintf(&mark, "Every test was to be recorded in place of a plan of %d tests for the changes since the map's commit `%s`. **MISS: %d** (a test that failed and that the plan had not picked)%s.\n\n", len(p.Instead.Picks), p.Instead.Since, len(missed), onlyCount(len(only)))
		for _, id := range slices.Sorted(maps.Keys(only)) {
			printRecordedOnly(&text, &mark, p.Module, id, classTag(classes, id), "the plan for the changes since the map's commit had not picked it", only[id])
		}
	}
	for _, id := range missed {
		if held != nil {
			// held.print named each with its pull requests and its rule.
			break
		}
		if how, plainly := plain[id]; plainly {
			_, _ = fmt.Fprintf(&text, "testimpact: MISS%s %s: the plan for the changes since the map's commit had not picked it. %s\n", classTag(classes, id), id, how.text(id))
			_, _ = fmt.Fprintf(&mark, "- MISS%s `%s`: %s\n", classTag(classes, id), id, how.text(id))
			continue
		}
		_, _ = fmt.Fprintf(&text, "testimpact: MISS%s %s: it failed in the recording of every test, and the plan for the changes since the map's commit had not picked it\n", classTag(classes, id), id)
		_, _ = fmt.Fprintf(&mark, "- MISS%s `%s`\n", classTag(classes, id), id)
	}
	for _, id := range slices.Sorted(maps.Keys(answered)) {
		_, _ = fmt.Fprintf(&text, "testimpact: ANSWERED%s %s: it failed in Seed as the stand-in %s did: %s\n", classTag(classes, id), id, answered[id], done.SeedFailures[id])
		_, _ = fmt.Fprintf(&mark, "- ANSWERED%s `%s`: it failed in Seed as the stand-in `%s` did: %s\n", classTag(classes, id), id, answered[id], done.SeedFailures[id])
	}
	_, _ = io.WriteString(stdout, text.String())
	if *summary != "" {
		file, err := os.OpenFile(*summary, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return fail.Wrap(err, codeRead, "open the summary "+*summary)
		}
		_, _ = io.WriteString(file, mark.String())
		if err := file.Close(); err != nil {
			return fail.Wrap(err, codeRead, "write the summary "+*summary)
		}
	}
	if len(missed) > 0 {
		return fail.Newf(codeFailed, "%d tests failed that the selection had not picked: %s", len(missed), strings.Join(missed, ", "))
	}
	return nil
}

// carry is testimpact.Carry with what it needs read from the clone, whose
// working tree is at the recording's commit: the tests the tree has, and
// the functions of the Go files that changed since the map before.
//
// picked are the tests the recording was to record. One of them that the
// shards do not hold (its shard was lost) is not carried: what the map
// before says of it is what the landing changed. The map then does not hold
// it, and a test the map does not hold is always selected.
//
// relinked are the test packages whose binaries link more than the map
// before lists (testimpact.Plan.Relinked). Where no shard says what the
// binaries link now, no test of these packages is carried either.
func carry(cfg *testimpact.Config, g *git, root string, before, fresh *testimpact.Map, all bool, picked map[string][]string, relinked []string, testsFile string) (*testimpact.Map, error) {
	src := &trees{git: g, root: root, base: before.Commit, cfg: cfg}
	head, err := src.testsOrGiven(fresh.Module, testsFile)
	if err != nil {
		return nil, err
	}
	for dir, names := range picked {
		head[dir] = slices.DeleteFunc(head[dir], func(name string) bool { return contains(names, name) })
	}
	if len(fresh.Linked) == 0 {
		for _, dir := range relinked {
			delete(head, dir)
		}
	}
	changes, err := g.changes(before.Commit, "")
	if err != nil {
		return nil, err
	}
	// The functions each changed Go file has now: nil for a file that went.
	now := map[string]map[string]bool{}
	var known []string
	for _, c := range changes {
		if !strings.HasSuffix(c.Path, ".go") || strings.HasSuffix(c.Path, "_test.go") {
			continue
		}
		names := map[string]bool{}
		if data := src.New(c.Path); data != nil {
			for _, name := range testimpact.ParseFuncs(data).Names() {
				names[name] = true
				// A function is known where the map knows its package.
				if _, ok := fresh.Packages[path.Dir(c.Path)]; ok {
					known = append(known, testimpact.FuncKey(c.Path, name))
				}
			}
		}
		now[c.Path] = names
	}
	gone := func(key string) bool {
		file, name, _ := strings.Cut(key, "#")
		names, changed := now[file]
		return changed && !names[name]
	}
	if len(fresh.Packages) == 0 {
		// Nothing was recorded, so nobody read the code outside the
		// repository, generated from sources that the landing may have
		// changed: Carry takes what the map before says of it. The module
		// prefix tells which packages are the workspace's own; where nothing
		// says that, the map says nothing of that code from now on.
		with := *cfg
		if needPrefix(&with, root) == nil {
			before.Methods = before.MethodsAfter(&with, changes, src)
			before.ForgetBuilds(&with, changes, src)
		} else {
			before.Methods = nil
			before.ForgetBuilds(nil, changes, src)
		}
	}
	if g.failed != nil {
		return nil, g.failed
	}
	m, err := testimpact.Carry(cfg, before, fresh, all, head, gone, known)
	if err != nil {
		return nil, err
	}
	m.ForgetSometimes(testimpact.Rewritten(testimpact.Input{Module: m.Module, Config: cfg, Map: m, Tests: head, Source: src, Changes: changes}, before, fresh))
	return m, nil
}

func writeMap(m *testimpact.Map, file string, stdout io.Writer) error {
	var buf bytes.Buffer
	if err := m.Write(&buf); err != nil {
		return err
	}
	if err := writeFile(file, buf.Bytes()); err != nil {
		return err
	}
	failed := 0
	var millis int64
	for _, t := range m.Tests {
		millis += t.Millis
		if !t.Passed {
			failed++
		}
	}
	lost := 0
	for _, t := range m.Tests {
		if len(t.Lost) > 0 {
			lost++
		}
	}
	_, _ = fmt.Fprintf(stdout, "testimpact: %s at %s: %d tests (%d failed), %d functions, %d of them executed only sometimes, %d tests with a lost function, %.0f s of tests, each in a process of its own, %d bytes in %s\n",
		m.Module, m.Commit, len(m.Tests), failed, len(m.Funcs), len(m.Sometimes), lost, float64(millis)/1000, buf.Len(), file)
	return nil
}

// ---- fetch

// artifactsPerPage is the most artifacts GitHub lists in one page.
const artifactsPerPage = 100

// maxArtifactPages bounds the pages of the list of a module's maps that
// fetch reads in search of one it trusts: 1,000 artifacts. A recording
// publishes one map of a module per run (a second attempt publishes over
// the first's), one run at a time, and GitHub keeps an artifact for as
// long as the repository's retention says. A list that runs past this
// holds far more artifacts than the recording makes, and fetch fails as it
// does without a map: every test runs.
const maxArtifactPages = 10

// maxRunLookups bounds the runs fetch asks GitHub about, one request each
// on the token of the job that plans, which shares GitHub's hourly limit of
// requests with every other job of the repository. A map the recording
// published is trusted at the first run asked about. A run is asked about
// only for an artifact of this name, unexpired, of a run on a branch named
// like the trunk and not of a fork, so one refused is of a run of another
// workflow, event or commit that uploaded under the recording's name, at
// worst one for each push to the trunk. While pushes keep coming the
// recordings run back to back, so the newest map trails the newest
// artifacts by about one recording; twenty leaves room for the pushes of a
// busy hour and a recording that published nothing. Past it fetch fails as
// it does without a map: every test runs. A fetch so asks at most 31
// questions (ten pages, twenty runs and the archive it takes); an archive
// refused because its map names another commit or module than its run,
// which only a run that passed every check can hold, adds one each. A
// question GitHub answers of its own trouble is put up to tries times
// (askGitHubAgain), so the requests sent are at most three times that.
const maxRunLookups = 20

func fetch(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact fetch", flag.ContinueOnError)
	flags.SetOutput(stderr)
	repo := flags.String("repo", "", "the repository, owner/name")
	api := flags.String("api", "https://api.github.com", "the base of GitHub's REST API")
	configFile := configFlag(flags)
	module := flags.String("module", "", "the module whose map to fetch")
	branch := flags.String("branch", "", "the branch whose runs publish the map (default: the config's github.trunk)")
	workflow := flags.String("workflow", "", "the workflow file whose runs publish the map (default: the config's github.mapWorkflow)")
	out := flags.String("out", "", "write the map to this file")
	levelsOut := flags.String("levels-out", "", "write the shared level file the map's artifact holds beside the map (<module, with - for each />.levels.json) to this file, where it is of the map's module and commit; without one, nothing is written there and the map is fetched all the same")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	base, err := url.Parse(*api)
	if err != nil || base.Host == "" || *repo == "" || *out == "" {
		return fail.New(entry.CodeUsage, "fetch takes -repo owner/name, -out <file> and an -api URL")
	}
	cfg, err := readConfig(*configFile, ".")
	if err != nil {
		return err
	}
	if *branch == "" {
		*branch = cfg.GitHub.Trunk
	}
	if *workflow == "" {
		*workflow = cfg.GitHub.MapWorkflow
	}
	switch {
	case *module == "":
		return fail.New(entry.CodeUsage, "fetch takes -module <dir>, the module whose map to fetch")
	case *branch == "":
		return fail.New(entry.CodeUsage, "fetch takes -branch <branch>, or the config's github.trunk: the branch whose runs publish the map")
	case *workflow == "":
		return fail.New(entry.CodeUsage, "fetch takes -workflow <file>, or the config's github.mapWorkflow: the workflow file whose runs publish the map")
	}
	token := secret.FromString(w.getenv(tokenVariable))
	defer token.Wipe()
	if token.IsEmpty() {
		return fail.New(entry.CodeUsage, "set "+tokenVariable+" to a token that may read the repository's artifacts; a token is never a flag")
	}
	client := &http.Client{Transport: w.transport, Timeout: requestTimeout}
	// get returns GitHub's answer and the URL of the next page its Link
	// header names, or "". An answer of GitHub's own trouble is asked for
	// again after a short wait (askGitHubAgain): one 500 would otherwise
	// leave the job without a map, running every test of the module.
	get := func(target string) ([]byte, string, error) {
		return askGitHubAgain(ctx, w.clock, client, token, target)
	}
	name := cfg.GitHub.MapArtifact + testimpact.Slug(path.Clean(filepath.ToSlash(*module)))
	type artifact struct {
		ID          int64  `json:"id"`
		Expired     bool   `json:"expired"`
		CreatedAt   string `json:"created_at"`
		WorkflowRun struct {
			ID               int64  `json:"id"`
			RepositoryID     int64  `json:"repository_id"`
			HeadRepositoryID int64  `json:"head_repository_id"`
			HeadBranch       string `json:"head_branch"`
			HeadSHA          string `json:"head_sha"`
		} `json:"workflow_run"`
	}
	// refusedByTheList says why an artifact is passed over when the list
	// alone shows it, with the reason take gives once it has the run: a run
	// whose head repository is another than its repository is a fork's, and
	// one of the two is then not this repository. The list names the two by
	// id and fetch knows this repository only by its name, so whether either
	// is this one waits for the run, as does an artifact whose list leaves
	// an id out (0).
	refusedByTheList := func(a artifact, which string) error {
		if a.WorkflowRun.RepositoryID != 0 && a.WorkflowRun.HeadRepositoryID != 0 && a.WorkflowRun.HeadRepositoryID != a.WorkflowRun.RepositoryID {
			return fail.Newf(codeFetch, "%s was made by a run of another repository", which)
		}
		return nil
	}
	// take writes the map of one artifact to -out. refused says why the
	// artifact is passed over, named as which; err ends the fetch.
	take := func(a artifact, which string) (refused, err error) {
		// An artifact's name and its run's branch are what any workflow run can
		// give itself: a pull request's branch may be named like the trunk, and
		// any workflow may upload under this name. The run that made it is
		// asked for: of this repository, of the recording's workflow file,
		// started by a push to the branch.
		answer, _, err := get(base.JoinPath("repos", *repo, "actions", "runs", strconv.FormatInt(a.WorkflowRun.ID, 10)).String())
		if err != nil {
			return nil, err
		}
		var made struct {
			Path       string `json:"path"`
			Event      string `json:"event"`
			HeadBranch string `json:"head_branch"`
			HeadSHA    string `json:"head_sha"`
			Repository struct {
				FullName string `json:"full_name"`
			} `json:"repository"`
			HeadRepository struct {
				FullName string `json:"full_name"`
			} `json:"head_repository"`
		}
		if err := json.Unmarshal(answer, &made); err != nil {
			return nil, fail.Wrap(err, codeFetch, "read the run of the artifact")
		}
		// A run's path may carry the ref it was read at: "<file>@<ref>".
		file, _, _ := strings.Cut(made.Path, "@")
		switch {
		case made.Repository.FullName != *repo || made.HeadRepository.FullName != *repo:
			return fail.Newf(codeFetch, "%s was made by a run of another repository", which), nil
		case file != *workflow:
			return fail.Newf(codeFetch, "%s was made by the workflow %s, not by %s", which, file, *workflow), nil
		case made.Event != "push" || made.HeadBranch != *branch:
			return fail.Newf(codeFetch, "%s was made by a run for a %s on %s, not for a push to %s", which, made.Event, made.HeadBranch, *branch), nil
		case !isCommitID(made.HeadSHA) || made.HeadSHA != a.WorkflowRun.HeadSHA:
			return fail.Newf(codeFetch, "the run of %s names no one commit", which), nil
		}
		archive, _, err := get(base.JoinPath("repos", *repo, "actions", "artifacts", strconv.FormatInt(a.ID, 10), "zip").String())
		if err != nil {
			return nil, err
		}
		unzipped, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, fail.Wrap(err, codeFetch, "the artifact is no zip archive")
		}
		read := func(file *zip.File) ([]byte, error) {
			body, err := file.Open()
			if err != nil {
				return nil, fail.Wrap(err, codeFetch, "open "+file.Name+" of the artifact")
			}
			data, err := io.ReadAll(io.LimitReader(body, 256<<20))
			_ = body.Close()
			if err != nil {
				return nil, fail.Wrap(err, codeFetch, "read "+file.Name+" of the artifact")
			}
			return data, nil
		}
		for _, file := range unzipped.File {
			if !strings.HasSuffix(file.Name, ".json.gz") {
				continue
			}
			data, err := read(file)
			if err != nil {
				return nil, err
			}
			m, err := testimpact.ReadBytes(data)
			if err != nil {
				return nil, err
			}
			if m.Commit != made.HeadSHA || m.Module != *module {
				return fail.Newf(codeFetch, "the artifact's map is of %s at %s, its run recorded %s at %s", m.Module, m.Commit, *module, made.HeadSHA), nil
			}
			if err := writeFile(*out, data); err != nil {
				return nil, err
			}
			_, _ = fmt.Fprintf(stdout, "testimpact: fetched the map of %s at %s (%d tests), published %s, into %s\n", m.Module, m.Commit, len(m.Tests), a.CreatedAt, *out)
			if *levelsOut != "" {
				return nil, fetchLevels(unzipped, read, *module, m.Commit, *levelsOut, stdout)
			}
			return nil, nil
		}
		return nil, fail.Newf(codeFetch, "the artifact %s holds no map", name)
	}
	// GitHub documents no order for this list (the REST reference of "List
	// artifacts for a repository" names none; it has answered newest first).
	// So the artifacts of each page are judged newest first by created_at
	// and the first trusted one is taken; the next page is read only when
	// every artifact read so far was passed over. An older map than the
	// newest is no risk: the plan selects for what landed since it as well.
	target := base.JoinPath("repos", *repo, "actions", "artifacts").String() + "?per_page=" + strconv.Itoa(artifactsPerPage) + "&name=" + url.QueryEscape(name)
	var refusal error
	runsAsked := 0
	for page := 1; ; page++ {
		listing, next, err := get(target)
		if err != nil {
			return err
		}
		var list struct {
			Artifacts []artifact `json:"artifacts"`
		}
		if err := json.Unmarshal(listing, &list); err != nil {
			return fail.Wrap(err, codeFetch, "read the list of artifacts")
		}
		var candidates []artifact
		for _, a := range list.Artifacts {
			// created_at is RFC 3339 in UTC: the later text is the later time.
			// An artifact without one was never taken as the newest.
			if !a.Expired && a.WorkflowRun.HeadBranch == *branch && a.CreatedAt != "" {
				candidates = append(candidates, a)
			}
		}
		sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].CreatedAt > candidates[j].CreatedAt })
		for _, a := range candidates {
			which := "the newest artifact " + name
			if refusal != nil {
				which = "the artifact " + name + " published " + a.CreatedAt
			}
			refused := refusedByTheList(a, which)
			if refused == nil {
				runsAsked++
				refused, err = take(a, which)
				if err != nil {
					return err
				}
				if refused == nil {
					return nil
				}
			}
			_, _ = fmt.Fprintf(stderr, "testimpact: passed over an artifact: %v\n", refused)
			if refusal == nil {
				refusal = refused
			}
			// Every artifact is taken only after its run was asked about, so
			// once the bound is spent no other can be.
			if runsAsked == maxRunLookups {
				return fail.Newf(codeFetch, "fetch asked GitHub about the runs of %d artifacts %s and trusted none; it asks about no more", maxRunLookups, name)
			}
		}
		if next == "" {
			break
		}
		if page == maxArtifactPages {
			return fail.Newf(codeFetch, "GitHub's list of the artifacts %s runs past %d pages of %d without one fetch trusts; it reads no more", name, maxArtifactPages, artifactsPerPage)
		}
		following, err := base.Parse(next)
		if err != nil || following.Scheme != base.Scheme || following.Host != base.Host {
			return fail.Newf(codeFetch, "GitHub's next page of the artifacts %s is not on %s; the token is sent nowhere else", name, base.Host)
		}
		target = following.String()
	}
	if refusal != nil {
		return refusal
	}
	return fail.Newf(codeFetch, "no run on %s has published an artifact %s yet", *branch, name)
}

// levelFileName is the name of a module's shared level file in the map's
// artifact, beside its map.
func levelFileName(module string) string {
	return testimpact.Slug(path.Clean(filepath.ToSlash(module))) + ".levels.json"
}

// fetchLevels writes the shared level file of the trusted artifact unzipped
// to out, where it is of the module and of the map's commit. A file of
// another module or commit, of another format, or one this version cannot
// read is refused, and no file is left at out: the plans then judge every
// rule at its widest. The map was fetched either way, and so the fetch
// succeeds.
func fetchLevels(unzipped *zip.Reader, read func(*zip.File) ([]byte, error), module, mapCommit, out string, stdout io.Writer) error {
	want := levelFileName(module)
	none := func(why string) error {
		if err := os.Remove(out); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fail.Wrap(err, codeRead, "remove "+out)
		}
		_, _ = fmt.Fprintf(stdout, "testimpact: fetched no level file of %s: %s; none is written to %s, and the plans judge every rule at its widest\n", module, why, out)
		return nil
	}
	for _, file := range unzipped.File {
		if path.Base(file.Name) != want {
			continue
		}
		data, err := read(file)
		if err != nil {
			return none(err.Error())
		}
		f, err := testimpact.ReadLevelFile(data, want)
		switch {
		case err != nil:
			return none(err.Error())
		case f.Format != testimpact.LevelFormat:
			return none(fmt.Sprintf("the artifact's %s is of format %d, and this version reads format %d", want, f.Format, testimpact.LevelFormat))
		case f.Module != module || f.MapCommit != mapCommit:
			return none(fmt.Sprintf("the artifact's %s is of %s at %s, its map of %s at %s: refused", want, f.Module, f.MapCommit, module, mapCommit))
		}
		if err := writeFile(out, data); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "testimpact: fetched the level file of %s at %s (sha256 %s) into %s\n", module, mapCommit, f.Digest, out)
		return nil
	}
	return none("the artifact holds no " + want)
}

// nextLink returns the URL of rel="next" in a Link header, or "": GitHub
// names the next page of a list there and leaves it out on the last.
func nextLink(header string) string {
	for part := range strings.SplitSeq(header, ",") {
		target, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		for param := range strings.SplitSeq(params, ";") {
			if strings.TrimSpace(param) == `rel="next"` {
				return strings.Trim(strings.TrimSpace(target), "<>")
			}
		}
	}
	return ""
}

// ---- git and the two trees

// git asks the clone at root.
type git struct {
	ctx      context.Context
	root     string
	programs programs
	// failed is the first time git gave no answer about a file (show,
	// listCommit).
	failed error
}

func (g *git) output(args ...string) ([]byte, error) {
	out, err := g.programs.output(g.ctx, g.root, false, "git", args...)
	if err != nil {
		return nil, fail.Wrap(err, codeGit, "git "+strings.Join(args, " "))
	}
	return out, nil
}

func (g *git) hasCommit(rev string) bool {
	_, err := g.programs.output(g.ctx, g.root, false, "git", "cat-file", "-e", rev+"^{commit}")
	return err == nil
}

// isAncestor reports whether the commit old is one that rev descends from.
func (g *git) isAncestor(old, rev string) bool {
	_, err := g.programs.output(g.ctx, g.root, false, "git", "merge-base", "--is-ancestor", old, rev)
	return err == nil
}

// mergeBase returns the best common ancestor of the commits a and b. An
// error is a pair without one, or git not answering.
func (g *git) mergeBase(a, b string) (string, error) {
	out, err := g.output("merge-base", a, b)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// changes lists the files that differ between base and head, or between
// base and the working tree with its untracked files when head is empty.
// git is asked for the names as they are (-z): a name with a tab, a quote
// or a newline in it comes whole.
func (g *git) changes(base, head string) ([]testimpact.Change, error) {
	args := []string{"diff", "--name-status", "--no-renames", "-z", base}
	if head != "" {
		args = append(args, head)
	}
	out, err := g.output(args...)
	if err != nil {
		return nil, err
	}
	changes := parseNameStatus(out)
	if head == "" {
		out, err := g.output("ls-files", "--others", "--exclude-standard", "-z")
		if err != nil {
			return nil, err
		}
		for _, file := range splitZero(out) {
			changes = append(changes, testimpact.Change{Path: file, Status: 'A'})
		}
	}
	return changes, nil
}

// judged splits what differs between the map's commit and head into the
// change being judged, the files that differ between base and head, and
// the files that landed between the map's commit and base (Input.Since).
// Every file carries its status as from the map's commit, which is what the
// selection compares it from; a file of the change that is back to the
// map's version is kept as changed. Without a base, or with the map's
// commit as base, the change is everything since the map's commit.
func (g *git) judged(mapCommit, base, head string) (changes, since []testimpact.Change, err error) {
	all, err := g.changes(mapCommit, head)
	if err != nil || base == "" || base == mapCommit {
		return all, nil, err
	}
	own, err := g.changes(base, head)
	if err != nil {
		return nil, nil, err
	}
	status := map[string]byte{}
	for _, c := range all {
		status[c.Path] = c.Status
	}
	for _, c := range own {
		if s, ok := status[c.Path]; ok {
			c.Status = s
		} else {
			c.Status = 'M'
		}
		changes = append(changes, c)
	}
	out, err := g.output("diff", "--name-status", "--no-renames", "-z", mapCommit, base)
	if err != nil {
		return nil, nil, err
	}
	return changes, parseNameStatus(out), nil
}

// parseNameStatus reads "git diff --name-status --no-renames -z": for each
// file its status, a NUL, its name, a NUL.
func parseNameStatus(out []byte) []testimpact.Change {
	fields := splitZero(out)
	var changes []testimpact.Change
	for at := 0; at+1 < len(fields); at += 2 {
		status := fields[at]
		kind := byte('M')
		if status[0] == 'A' || status[0] == 'D' {
			kind = status[0]
		}
		changes = append(changes, testimpact.Change{Path: fields[at+1], Status: kind})
	}
	return changes
}

// splitZero splits what git prints with -z: fields that each end in a NUL.
func splitZero(out []byte) []string {
	var fields []string
	for _, field := range bytes.Split(out, []byte{0}) {
		if len(field) > 0 {
			fields = append(fields, string(field))
		}
	}
	return fields
}

// show returns a file of a commit, nil when the commit has none.
// When git gives no answer the file reads as not there, and failed says
// so: a selection made after that is not to be used.
func (g *git) show(rev, file string) []byte {
	data, err := g.programs.blob(g.ctx, g.root, rev, file)
	if err != nil && g.failed == nil {
		g.failed = fail.Wrap(err, codeGit, "read "+file+" of "+rev)
	}
	return data
}

// trees answers testimpact.Source: the map's commit from git, the tree
// under test from the files under root, or from git when head names a
// commit. With a change's base, it reads that from git too
// (testimpact.BaseSource).
type trees struct {
	git        *git
	root       string
	base, head string
	// changeBase is the change's base (plan -base); empty without one.
	changeBase string
	// listed is what stands directly in each directory listed so far (files):
	// of the commit head in all of them, once the first is asked for.
	listed map[string][]string
	// texts are the files of the commit head read so far: a selection asks
	// for the files of a package once for every change that may reach it.
	texts map[string][]byte
	// every is every file of the tree under test, once listed (List).
	every []string
	// cfg says which test files declare tests (Config.Built) and where
	// the fixtures lie (Database.FixturesDir).
	cfg *testimpact.Config
	// proven is another run of the change, an earlier commit's (-proven) or
	// one to come (-full-later); nil without one. buildList asks it.
	proven *testimpact.Proven
	// outside are the packages outside the workspace listed so far, by their
	// import path, for each build of the tests (Outside), and links what each
	// asked for by itself links, by those that are listed.
	outside []map[string]*outsidePackage
	links   map[string]outsideLinks
	// since are the files that landed between the map's commit and the
	// change's base (testimpact.Input.Since). selectorBuildList asks them.
	since []testimpact.Change
}

// stays reports whether the tree under test has a file that landed otherwise
// than the map's commit does.
func (t *trees) stays(c testimpact.Change) bool {
	return !bytes.Equal(t.Old(c.Path), t.New(c.Path))
}

func (t *trees) Old(file string) []byte { return t.git.show(t.base, file) }

// Base returns the file as the change's base has it, nil without a base.
func (t *trees) Base(file string) []byte {
	if t.changeBase == "" {
		return nil
	}
	return t.git.show(t.changeBase, file)
}

func (t *trees) New(file string) []byte {
	if strings.HasPrefix(file, "/") {
		return t.outsideFile(file)
	}
	if t.head != "" {
		text, read := t.texts[file]
		if !read {
			if t.texts == nil {
				t.texts = map[string][]byte{}
			}
			text = t.git.show(t.head, file)
			t.texts[file] = text
		}
		return text
	}
	data, err := os.ReadFile(filepath.Join(t.root, filepath.FromSlash(file)))
	if err != nil {
		return nil
	}
	return data
}

// Fixtures lists the fixture files of the tree under test
// (testimpact.FixtureSource), under the config's Database.FixturesDir: a
// config without one has fixtures that cannot be listed.
func (t *trees) Fixtures() ([]string, bool) { return t.FixturesIn(t.cfg.Database.FixturesDir) }

// FixturesIn lists the files of the tree under test under dir, the
// fixtures directory of one database (testimpact.FixtureDirSource); ""
// is a directory that cannot be listed.
func (t *trees) FixturesIn(dir string) ([]string, bool) {
	if dir == "" {
		return nil, false
	}
	var files []string
	if t.head != "" {
		out, err := t.git.output("ls-tree", "-r", "--name-only", "-z", t.head, dir+"/")
		if err != nil {
			return nil, false
		}
		files = splitZero(out)
	} else {
		err := filepath.WalkDir(filepath.Join(t.root, filepath.FromSlash(dir)), func(file string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				rel, err := filepath.Rel(t.root, file)
				if err != nil {
					return err
				}
				files = append(files, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, false
		}
	}
	sort.Strings(files)
	return files, true
}

// files lists the files directly in dir of the tree under test. Of a commit
// it is what git ls-tree says of the directory, which names the directories in
// it beside the files. A selection may ask for the directory of every package:
// git, a process of its own each time, is started once for all those of a
// commit. Where it gives no answer, a directory reads as empty, and failed
// says so (show).
func (t *trees) files(dir string) []string {
	if strings.HasPrefix(dir, "/") {
		return t.outsideFiles(dir)
	}
	if t.head != "" {
		if t.listed == nil {
			t.listCommit()
		}
		return t.listed[path.Clean(dir+"/")]
	}
	if files, ok := t.listed[dir]; ok {
		return files
	}
	var files []string
	entries, _ := os.ReadDir(filepath.Join(t.root, filepath.FromSlash(dir)))
	for _, e := range entries {
		if !e.IsDir() {
			files = append(files, dir+"/"+e.Name())
		}
	}
	if t.listed == nil {
		t.listed = map[string][]string{}
	}
	t.listed[dir] = files
	return files
}

// listCommit fills in what is listed of every directory of the commit head,
// from its files in the order git has them.
func (t *trees) listCommit() {
	files, ok := t.List()
	if !ok && t.git.failed == nil {
		t.git.failed = fail.New(codeGit, "list the files of "+t.head)
	}
	t.listed = map[string][]string{}
	for _, name := range files {
		// A directory is named in the one above it with its first file.
		for came := true; came; name = path.Dir(name) {
			in := path.Dir(name)
			came = t.listed[in] == nil && in != "."
			t.listed[in] = append(t.listed[in], name)
		}
	}
}

// Files lists the files directly in dir of the tree under test
// (testimpact.DirSource).
func (t *trees) Files(dir string) []string { return t.files(dir) }

var _ testimpact.KeepingSource = (*trees)(nil)

// Drop forgets what New read of a file (testimpact.KeepingSource).
func (t *trees) Drop(file string) { delete(t.texts, file) }

func (t *trees) GoFiles(dir string) []string {
	var files []string
	for _, file := range t.files(dir) {
		if strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go") {
			files = append(files, file)
		}
	}
	return files
}

func (t *trees) TestFiles(dir string) []string {
	var files []string
	for _, file := range t.files(dir) {
		if strings.HasSuffix(file, "_test.go") {
			files = append(files, file)
		}
	}
	return files
}

// tests returns the top-level tests of the module's test files in the tree
// under test, by package directory.
// testsOrGiven returns the tests the tree has: those the file names, as
// JSON {"<package>": ["<name>", ...]}, for tests that are no Go tests
// (testimpact import), and without a file the Go tests of the module's
// test files.
func (t *trees) testsOrGiven(module, file string) (map[string][]string, error) {
	if file == "" {
		return t.tests(module)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fail.Wrap(err, codeRead, "read the tests "+file)
	}
	var tests map[string][]string
	if err := json.Unmarshal(data, &tests); err != nil {
		return nil, fail.Wrap(err, codeRead, "read the tests "+file)
	}
	return tests, nil
}

func (t *trees) tests(module string) (map[string][]string, error) {
	var files []string
	if t.head != "" {
		out, err := t.git.output("ls-tree", "-r", "--name-only", "-z", t.head, module+"/")
		if err != nil {
			return nil, err
		}
		files = splitZero(out)
	} else {
		start := filepath.Join(t.root, filepath.FromSlash(module))
		err := filepath.WalkDir(start, func(file string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				rel, _ := filepath.Rel(t.root, file)
				files = append(files, filepath.ToSlash(rel))
			}
			return nil
		})
		if err != nil {
			return nil, fail.Wrap(err, codeRead, "list the test files of "+module)
		}
	}
	// The modules nested in the module have tests of their own maps.
	var nested []string
	for _, file := range files {
		if dir := path.Dir(file); path.Base(file) == "go.mod" && dir != module {
			nested = append(nested, dir+"/")
		}
	}
	tests := map[string][]string{}
	for _, file := range files {
		if !strings.HasSuffix(file, "_test.go") || strings.Contains(file, "/testdata/") {
			continue
		}
		if slices.ContainsFunc(nested, func(dir string) bool { return strings.HasPrefix(file, dir) }) {
			continue
		}
		// A file the gate's build leaves out declares no test of the tree
		// (Config.Built).
		src := t.New(file)
		if !t.cfg.Built(file, src) {
			continue
		}
		if names := testimpact.TestsOf(src); len(names) > 0 {
			dir := path.Dir(file)
			tests[dir] = append(tests[dir], names...)
		}
	}
	for dir := range tests {
		sort.Strings(tests[dir])
		if t.cfg.ManyBuilds() {
			// Every test file counts, whatever its build constraint, or
			// those of the plain build and of the variants' builds: two
			// files of different builds may declare one name.
			tests[dir] = slices.Compact(tests[dir])
		}
	}
	return tests, nil
}

// ---- record

func record(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact record", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root")
	configFile := configFlag(flags)
	module := flags.String("module", "", "the module's directory, relative to the root")
	shardText := flags.String("shard", "0/1", "record what is dealt to shard k of n, as k/n")
	only := flags.String("packages", "", "record only these package directories, each whole, separated by commas (default: the shard's)")
	planFile := flags.String("plan", "", "record only the tests this plan picks (testimpact plan -out); every test for a plan of every test")
	jobs := flags.String("jobs", "auto", "how many tests run at one time at most: \"auto\" by the processors and the memory the container may use, or a number; 1 runs them one after another")
	variant := variantFlag(flags, "record the tests")
	printed := flags.Bool("printed", false, "keep in the shard the end of what each failed test printed, for testimpact tell to show; the secrets it can tell by the environment are taken out, but GitHub masks none in a file, so read docs/after-merge.md first")
	out := flags.String("out", "", "write the shard's map to this file")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	shard, count, ok := parseShard(*shardText)
	if !ok || *out == "" {
		return fail.New(entry.CodeUsage, "record takes -out <file> and -shard k/n with 0 <= k < n")
	}
	if *module == "" {
		return fail.New(entry.CodeUsage, "record takes -module <dir>, the module's directory under the root")
	}
	if name := coverageFlag(w.getenv("GOFLAGS")); name != "" {
		// The recording's coverage is its own (recordPart): go refuses -race
		// beside -covermode=set (atomic with kit.hold.coverVar), and a coverage flag would be overridden by
		// it or change what it reads. Refused before anything is built, and
		// not stripped: the recording would then build what GOFLAGS did not
		// say.
		return fail.Newf(entry.CodeUsage, "GOFLAGS holds %s, which record cannot take: it builds each test binary with coverage of its own (-cover -covermode=set -coverpkg=<every package of the workspace>), go refuses -race beside -covermode=set, and a coverage flag of GOFLAGS would be overridden; leave it out of GOFLAGS for record, and keep it for the runs of the tests (testimpact run, go test)", name)
	}
	abs, err := filepath.Abs(*root)
	if err != nil {
		return fail.Wrap(err, codeRead, "find the root")
	}
	cfg, err := readConfig(*configFile, abs)
	if err != nil {
		return err
	}
	if err := config.Resolve(cfg, diskText{root: abs}.Read); err != nil {
		return err
	}
	// A variant's pass is built with its tags, and its tests run in the
	// recorder's environment, which must set the variant's variables.
	if cfg, err = forVariant(cfg, *variant, "record", w.getenv, true); err != nil {
		return err
	}
	r := &recorder{
		ctx: ctx, root: abs, module: path.Clean(filepath.ToSlash(*module)), programs: w.programs, tests: w.tests, clock: w.clock,
		stdout: stdout, stderr: stderr, linked: map[string][]string{}, names: map[string]string{}, external: map[string]bool{}, history: map[string]testimpact.Cost{},
		counts: counts{again: map[string]int{}, waited: map[string]int{}}, config: cfg,
		coverInit: !goflagNamed(w.getenv("GOFLAGS"), "overlay"), printed: *printed,
	}
	r.budget, r.jobs = w.budget(), *jobs
	r.limits = r.budget.limits()
	if r.lanes, err = lanesFor(r.jobs, r.limits, cfg.Record.MaxAutoLanes); err != nil {
		return err
	}
	r.state = &poolState{lanes: r.lanes}
	r.profiles = testimpact.NewProfiles(r.source)
	g := &git{ctx: ctx, root: abs, programs: w.programs}
	commit, err := g.output("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	// picked are the tests to record by package; nil for every test. rest are
	// those that run plainly beside them (plan -rest); nil without any.
	var picked map[string][]string
	var rest *restPlan
	if *planFile != "" {
		var p *recordingPlan
		if p, picked, err = readRecordingPlan(*planFile); err != nil {
			return err
		}
		rest = p.Rest
		if p.Module != r.module {
			return fail.Newf(entry.CodeUsage, "the plan is of the module %q, the recording of %q", p.Module, r.module)
		}
		if rest != nil && *only == "" {
			// The shards that record are the first ones: the others only run
			// their part of the rest (testimpact run -rest).
			if count != len(rest.Shards) {
				return fail.Newf(entry.CodeUsage, "record -shard %s: the plan deals the run over %d shards", *shardText, len(rest.Shards))
			}
			if count = rest.Recorded; shard >= count {
				return recordNothing(strings.TrimSpace(string(commit)), r.module, *variant, *shardText, *out, stdout)
			}
		}
		// What each test cost when it was recorded before sets its limit
		// this time (testLimit) and sizes it among the tests that run
		// beside it (admit.go). A plan made for a recording says it of
		// every test (Plan.Costs); any other of its picks, the time alone.
		for _, pick := range p.Picks {
			r.history[pick.Package+" "+pick.Name] = testimpact.Cost{Millis: pick.Millis}
		}
		for id, cost := range p.Costs {
			r.history[id] = cost
		}
	}
	packages, declared, err := r.list()
	if err != nil {
		return err
	}
	// toRecord are the tests the recording is of, by package: the shards
	// deal them between them, each by the same tests and the same costs.
	toRecord := map[string][]string{}
	// A plan of picks names what to record of each package. But where the
	// others run plainly beside the recording, a package of which none does is
	// recorded whole, as its binary holds it: a test that no test file of the
	// plan's tree declares, one of a file this job generated, would run
	// nowhere else.
	whole := func(dir string) bool { return picked == nil || rest != nil && !rest.holds(dir) }
	for dir, names := range declared {
		if !whole(dir) {
			names = picked[dir]
		}
		if len(names) > 0 {
			toRecord[dir] = names
		}
	}
	weights, _ := testimpact.Weights(r.history, toRecord)
	mine := testimpact.DealParts(toRecord, weights, count)[shard]
	if *only != "" {
		mine = nil
		for dir := range strings.SplitSeq(*only, ",") {
			mine = append(mine, testimpact.Part{Package: dir})
		}
	}
	tracked, err := g.output("ls-files", "-z")
	if err != nil {
		return err
	}
	scratch, err := os.MkdirTemp("", "testimpact")
	if err != nil {
		return fail.Wrap(err, codeRead, "make a scratch directory")
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	if r.coverInitDir = coverInitHome(w.getenv); r.coverInitDir == "" {
		r.coverInitDir = filepath.Join(scratch, coverInitDirName)
	}
	// Every test's process is told where the tests' kit writes the catalog
	// of the first database it hands over, once for the recording, with
	// database kinds also the directory it writes the catalog of each
	// kind into, and where the kit finds the files it applies for itself:
	// a copy outside the repository, made before the repository is
	// watched, so that the watch sees only what a test opens itself (the
	// kit protocol, the config's kit). Where each test's kit writes what
	// the test used of its databases, its process alone is told
	// (pool.start). Without a kit no variable is set and nothing is copied.
	kinds := cfg.Database.KindNames()
	if kit := cfg.Kit; kit != nil {
		r.env = []string{kit.CatalogVar + "=" + filepath.Join(scratch, catalogFileName)}
		if len(kinds) > 0 {
			if err := os.Mkdir(filepath.Join(scratch, catalogsDirName), 0o700); err != nil {
				return fail.Wrap(err, codeRead, "make the directory of the kinds' catalogs")
			}
			r.env = append(r.env, kit.CatalogsVar+"="+filepath.Join(scratch, catalogsDirName))
		}
		copied, err := copyKitFiles(abs, filepath.Join(scratch, dbDirName), kit.Copy)
		if err != nil {
			return err
		}
		if copied {
			r.env = append(r.env, kit.DirVar+"="+filepath.Join(scratch, dbDirName))
		}
	}
	// Read before the repository is watched, as what the kit copies is.
	methods := r.methods(splitZero(tracked))
	watch, err := newWatcher(abs, splitZero(tracked), cfg.Generated.Dirs)
	if err != nil {
		return err
	}
	defer watch.close()
	if *variant != "" {
		_, _ = fmt.Fprintf(r.stdout, "testimpact: recording the variant %s: go test -tags=%s\n", *variant, strings.Join(cfg.Build.Tags, ","))
	}
	_, _ = fmt.Fprintf(r.stdout, "testimpact: recording %s\n", r.fit())

	var tests []testimpact.Recorded
	var failed []string
	holders := 0
	for _, part := range mine {
		var names []string
		if !whole(part.Package) {
			names = picked[part.Package]
		}
		recorded, err := r.recordPart(ctx, part, declared[part.Package], names, scratch, watch)
		if err != nil {
			return err
		}
		for _, t := range recorded {
			if t.Holder {
				// What the package's holder executed (hold.go): no test.
				holders++
				continue
			}
			if !t.Passed {
				failed = append(failed, t.Package+" "+t.Name)
			}
		}
		tests = append(tests, recorded...)
	}
	if r.lanes > 1 {
		_, _ = fmt.Fprintf(r.stdout, "testimpact: %s\n", r.counts.summary())
	}
	// What follows reads the recorded tests' code; the line says where the
	// recording stands should that take long.
	_, _ = fmt.Fprintf(r.stdout, "testimpact: %d tests of %s recorded; reading what their code names\n", len(tests)-holders, r.module)
	m := testimpact.BuildBlocks(strings.TrimSpace(string(commit)), r.module, r.profiles.Known(), tests, packages, r.profiles.Layouts())
	m.SetLinked(r.linked)
	m.Methods = methods
	m.Variant, m.Shard = *variant, *shardText
	if *only != "" {
		m.Shard = testimpact.ShardNamed
	}
	m.CoverVersion = testimpact.CoverVersion
	// With the catalog the kit wrote for the first test that held a
	// database, the map tells what each test used of its own; without one
	// (no test of this shard held a database) it tells nothing of it. So
	// for each database kind, by the catalog the kit wrote of it.
	if data, err := os.ReadFile(filepath.Join(scratch, catalogFileName)); err == nil {
		catalog, err := testimpact.CatalogOf(data)
		if err != nil {
			return fail.Wrap(err, codeRead, "read the catalog the tests' kit wrote")
		}
		m.Catalog = catalog
	}
	for _, kind := range kinds {
		data, err := os.ReadFile(filepath.Join(scratch, catalogsDirName, kind+".json"))
		if err != nil {
			continue
		}
		catalog, err := testimpact.CatalogOf(data)
		if err != nil {
			return fail.Wrap(err, codeRead, "read the catalog the tests' kit wrote of the database kind "+kind)
		}
		if m.Catalogs == nil {
			m.Catalogs = map[string]*testimpact.Catalog{}
		}
		m.Catalogs[kind] = catalog
	}
	if m.Catalog != nil || len(m.Catalogs) > 0 {
		testimpact.NameUse(cfg, m, diskText{root: abs})
	}
	if err := writeMap(m, *out, stdout); err != nil {
		return err
	}
	if len(failed) > 0 {
		return fail.Newf(codeFailed, "%d of %d tests failed when recorded (%s); the map holds them as failed, and they are always selected", len(failed), len(tests)-holders, strings.Join(failed, ", "))
	}
	return nil
}

// coverageFlag returns the first flag of goflags, GOFLAGS as go reads it
// (flags separated by spaces, each -flag or -flag=value), that a recording's
// build of the test binaries cannot take: -race, which go refuses beside
// -covermode=set, and any coverage flag (-cover, -covermode, -coverpkg,
// -coverprofile and the like), which the recording sets for itself. A bool
// flag set false is no such flag. Empty when goflags holds none.
func coverageFlag(goflags string) string {
	for _, field := range strings.Fields(goflags) {
		name, value, valued := strings.Cut(strings.TrimLeft(field, "-"), "=")
		if !strings.HasPrefix(field, "-") || name != "race" && !strings.HasPrefix(name, "cover") {
			continue
		}
		if (name == "race" || name == "cover") && valued {
			if off, err := strconv.ParseBool(value); err == nil && !off {
				continue
			}
		}
		return field
	}
	return ""
}

// copyKitFiles copies what the tests' kit reads of the repository for its
// own setup (the config's kit.copy: directories and files of one
// directory, as they are on disk) to dir, and reports whether the
// repository has them: a tree where copy.requires is no directory has no
// kit that reads them, and a config without kit.copy copies nothing.
func copyKitFiles(root, dir string, copy *testimpact.KitCopy) (bool, error) {
	if copy == nil {
		return false, nil
	}
	from := filepath.Join(root, filepath.FromSlash(copy.From))
	if !isDir(filepath.Join(from, copy.Requires)) {
		return false, nil
	}
	for _, sub := range copy.Dirs {
		if !isDir(filepath.Join(from, sub)) {
			continue
		}
		if err := os.CopyFS(filepath.Join(dir, sub), os.DirFS(filepath.Join(from, sub))); err != nil {
			return false, fail.Wrap(err, codeRead, "copy "+copy.From+"/"+sub+" for the tests' kit")
		}
	}
	for _, name := range copy.Files {
		data, err := os.ReadFile(filepath.Join(from, name))
		if err == nil {
			// The directory is made for the file where no directory was
			// copied before it.
			if err = os.MkdirAll(dir, 0o700); err == nil {
				err = os.WriteFile(filepath.Join(dir, name), data, 0o600)
			}
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false, fail.Wrap(err, codeRead, "copy "+copy.From+"/"+name+" for the tests' kit")
		}
	}
	return true, nil
}

// A test is recorded within a limit: testTimes the time it took when it
// was recorded before, and never less than testFloor (also for a test
// recorded for the first time). Its binary is given the limit as its
// -test.timeout, so that a test still running then panics and prints every
// goroutine; and testGrace after the limit the recorder stops the binary
// itself (system.runTest: SIGQUIT, and after programWaitDelay a kill), for
// a binary that did not end or whose output a process it left behind held
// open. A test that passes its limit is recorded as failed: it is always
// selected, the recording goes on with the next test and ends with
// testimpact.failed, naming it.
const (
	testTimes = 10
	testFloor = 5 * time.Minute
	testGrace = time.Minute
)

// testLimit is the limit of a test that took last milliseconds when it was
// last recorded, zero when that is not known.
func testLimit(last int64) time.Duration {
	return max(testFloor, testTimes*time.Duration(last)*time.Millisecond)
}

// timedOut starts the line a test binary prints when a test passed its
// -test.timeout.
const timedOut = "panic: test timed out after "

// runTest runs one test's process within limit (testLimit). stopped says
// whether the recorder had to stop the binary itself.
func (r *recorder) runTest(ctx context.Context, call testCall, limit time.Duration) (end testEnd, stopped bool) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timer := r.clock.NewTimer(limit + testGrace)
	defer timer.Stop()
	var wg sync.WaitGroup
	var late atomic.Bool
	wg.Go(func() {
		select {
		case <-timer.C():
			late.Store(true)
			cancel()
		case <-ctx.Done():
		}
	})
	end = r.tests.runTest(ctx, call)
	cancel()
	wg.Wait()
	return end, late.Load()
}

func parseShard(text string) (shard, count int, ok bool) {
	k, n, found := strings.Cut(text, "/")
	shard, err1 := strconv.Atoi(k)
	count, err2 := strconv.Atoi(n)
	return shard, count, found && err1 == nil && err2 == nil && shard >= 0 && shard < count
}

// What those variables name in a recording's scratch directory: the use
// file in each lane's own directory (pool.lane), the catalog and the copy
// once.
const (
	useFileName     = "use.jsonl"
	catalogFileName = "catalog.json"
	catalogsDirName = "catalogs"
	dbDirName       = "db"
)

// diskText reads the Go files of the checkout a recording runs on.
type diskText struct{ root string }

func (d diskText) GoFilesOf(dir string) []string {
	entries, err := os.ReadDir(filepath.Join(d.root, filepath.FromSlash(dir)))
	if err != nil {
		return nil
	}
	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".go") {
			files = append(files, path.Join(dir, entry.Name()))
		}
	}
	return files
}

func (d diskText) Read(file string) []byte {
	data, err := os.ReadFile(filepath.Join(d.root, filepath.FromSlash(file)))
	if err != nil {
		return nil
	}
	return data
}

// recorder records the tests of a module.
type recorder struct {
	ctx            context.Context
	root, module   string
	programs       programs
	tests          testProcesses
	clock          clock.Clock
	stdout, stderr io.Writer
	// profiles folds each test's coverage profile into the functions it
	// executed and the blocks of each, and holds the keys of every function
	// the test binaries held.
	profiles *testimpact.Profiles
	// linked are the import paths each test binary links, by the directory
	// of its package, and names the name of each package.
	linked map[string][]string
	names  map[string]string
	// sources are the Go files each package is built from, and embedded
	// those it embeds, by its import path, and knows the packages that may
	// know a type of the workspace: its own, and those that depend on one.
	sources, embedded map[string][]string
	knows             map[string]bool
	// coverInit says that each test binary is built with the test file
	// that tells its processes a coverage directory (childcover.go): false
	// where GOFLAGS holds an -overlay of its own. coverInitDir is where the
	// file, the one beside it and their overlays are written
	// (coverInitHome), external are the packages that have an external test
	// package, by directory, and covers counts the tests' coverage
	// directories (pool.begin).
	coverInit    bool
	coverInitDir string
	external     map[string]bool
	covers       int
	// printed is set where the shard keeps what a failed test printed (kept).
	printed bool
	// history is what each test cost when it was recorded before, by
	// "<package> <name>", as the plan says: its limit (testLimit) and its
	// size among the tests that run beside it (admit.go).
	history map[string]testimpact.Cost
	// budget is what the container may use, limits what it last said (the
	// recording follows them: refit), jobs the -jobs it was started with,
	// lanes how many tests it runs at one time at most by them, and state
	// what it knows of the container between two tests.
	budget budget
	limits limits
	jobs   string
	lanes  int
	state  *poolState
	// env is what every test's process is told beside the recorder's own
	// environment.
	env []string
	// running is the number of tests that run now.
	running int
	counts  counts
	// config is the repository's: its module prefix, its kit, its build
	// tags and the most tests at one time.
	config *testimpact.Config
}

// fit says how many tests the recording runs at one time and within what,
// as the lines of its start and of a change of its limits say it.
func (r *recorder) fit() string {
	// What the kernel's kills for memory took off is said too: the number
	// the recording goes by, and the number its limits would give.
	lanes := strconv.Itoa(r.lanes)
	if r.state != nil && r.state.lanes < r.lanes {
		lanes = fmt.Sprintf("%d (%d by the limits, less after the kernel killed for memory)", r.state.lanes, r.lanes)
	}
	text := fmt.Sprintf("up to %s tests at one time (%s", lanes, r.limits.Source)
	if r.limits.MemoryKiB > 0 {
		text += fmt.Sprintf(", of which %d MiB stay free", reserve(r.limits)/kib)
	}
	return text + ")"
}

// refit takes the container's limits as they are now. Where they moved
// since they were last read (a pod resized in place), the recording goes on
// within the new ones: with -jobs auto as many tests at one time as they
// give, less what the kernel's kills for memory took off before.
func (r *recorder) refit() {
	l := r.budget.limits()
	if l.Cores == r.limits.Cores && l.MemoryKiB == r.limits.MemoryKiB && l.GroupKill == r.limits.GroupKill {
		return
	}
	r.limits = l
	if lanes, err := lanesFor(r.jobs, l, r.config.Record.MaxAutoLanes); err == nil && lanes != r.lanes {
		r.state.lanes = max(r.state.lanes*lanes/max(r.lanes, 1), 1)
		r.lanes = lanes
	}
	_, _ = fmt.Fprintf(r.stdout, "testimpact: the container's limits changed: from now on %s\n", r.fit())
}

// source reads a Go file of the checkout for the recording's profiles. A
// file read while tests run is counted: its opening is taken for theirs
// (pool.go says why that is not to happen).
func (r *recorder) source(file string) []byte {
	if r.running > 0 {
		r.counts.lateReads++
	}
	return diskText{root: r.root}.Read(file)
}

// listed is a package as "go list -json" prints it.
type listed struct {
	ImportPath      string
	Name            string
	Dir             string
	GoFiles         []string
	CgoFiles        []string
	IgnoredGoFiles  []string
	Imports         []string
	TestImports     []string
	XTestImports    []string
	EmbedFiles      []string
	TestEmbedFiles  []string
	XTestEmbedFiles []string
	TestGoFiles     []string
	XTestGoFiles    []string
	// The //go:embed patterns, and, for a test binary (the package named
	// "<import path>.test"), every package it links.
	EmbedPatterns      []string
	TestEmbedPatterns  []string
	XTestEmbedPatterns []string
	Deps               []string
}

// list reads the packages the module's tests build with: the workspace's
// packages by directory, and the top-level tests the test files of each of
// the module's packages declare.
func (r *recorder) list() (map[string]testimpact.Package, map[string][]string, error) {
	list := []string{"list", "-e", "-deps", "-test"}
	if len(r.config.Build.Tags) > 0 {
		// A build with tags, a variant's among them, may hold other files,
		// imports and tests: the packages are listed as the test binaries are
		// built.
		list = append(list, "-tags="+strings.Join(r.config.Build.Tags, ","))
	}
	list = append(list, "-json=ImportPath,Name,Dir,GoFiles,CgoFiles,IgnoredGoFiles,Imports,TestImports,XTestImports,EmbedFiles,TestEmbedFiles,XTestEmbedFiles,TestGoFiles,XTestGoFiles,EmbedPatterns,TestEmbedPatterns,XTestEmbedPatterns,Deps", "./...")
	out, err := r.programs.output(r.ctx, filepath.Join(r.root, filepath.FromSlash(r.module)), false, "go", list...)
	if err != nil {
		return nil, nil, fail.Wrap(err, codeBuild, "go list in "+r.module)
	}
	dirOf := func(importPath string) (string, bool) {
		importPath, _, _ = strings.Cut(importPath, " [")
		// A test binary's main package, "<import path>.test", is named by
		// its package's directory and ".test".
		if tested, binary := strings.CutSuffix(importPath, ".test"); binary {
			dir, ok := r.config.PackageDir(tested)
			return dir + ".test", ok
		}
		return r.config.PackageDir(importPath)
	}
	packages := map[string]testimpact.Package{}
	declared := map[string][]string{}
	counted := map[string]bool{}
	decoder := json.NewDecoder(bytes.NewReader(out))
	for decoder.More() {
		var p listed
		if err := decoder.Decode(&p); err != nil {
			return nil, nil, fail.Wrap(err, codeBuild, "read go list's answer")
		}
		dir, ok := dirOf(p.ImportPath)
		r.addSources(p, ok)
		if tested, binary := strings.CutSuffix(dir, ".test"); ok && binary {
			// The test binary's main package: what it links.
			linked := make([]string, 0, len(p.Deps))
			for _, dep := range p.Deps {
				dep, _, _ = strings.Cut(dep, " [")
				if !strings.HasSuffix(dep, ".test") && !contains(linked, dep) {
					linked = append(linked, dep)
				}
			}
			r.linked[tested] = linked
		}
		if !ok || strings.HasSuffix(dir, ".test") || p.Dir == "" {
			continue
		}
		if r.names != nil && r.names[dir] == "" && !strings.HasSuffix(p.Name, "_test") {
			r.names[dir] = p.Name
		}
		if r.external != nil && len(p.XTestGoFiles) > 0 {
			r.external[dir] = true
		}
		pkg := packages[dir]
		for _, imported := range append(append(p.Imports, p.TestImports...), p.XTestImports...) {
			if d, ok := dirOf(imported); ok && d != dir && !contains(pkg.Imports, d) {
				pkg.Imports = append(pkg.Imports, d)
			}
		}
		for _, file := range append(append(p.EmbedFiles, p.TestEmbedFiles...), p.XTestEmbedFiles...) {
			if embedded := dir + "/" + filepath.ToSlash(file); !contains(pkg.Embeds, embedded) {
				pkg.Embeds = append(pkg.Embeds, embedded)
			}
		}
		for _, pattern := range append(append(p.EmbedPatterns, p.TestEmbedPatterns...), p.XTestEmbedPatterns...) {
			if !contains(pkg.Patterns, pattern) {
				pkg.Patterns = append(pkg.Patterns, pattern)
			}
		}
		sort.Strings(pkg.Imports)
		sort.Strings(pkg.Embeds)
		sort.Strings(pkg.Patterns)
		if len(pkg.Builds) == 0 && r.config.GeneratedDir(dir) {
			if pkg.Builds, err = r.generatedImports(dir, p); err != nil {
				return nil, nil, err
			}
		}
		packages[dir] = pkg
		if dir != r.module && !strings.HasPrefix(dir, r.module+"/") {
			continue
		}
		if counted[dir] {
			continue
		}
		counted[dir] = true
		for _, file := range append(p.TestGoFiles, p.XTestGoFiles...) {
			src, err := os.ReadFile(filepath.Join(p.Dir, file))
			if err != nil {
				return nil, nil, fail.Wrap(err, codeRead, "read "+file)
			}
			if names := testimpact.TestsOf(src); len(names) > 0 {
				declared[dir] = append(declared[dir], names...)
			}
		}
	}
	return packages, declared, nil
}

// generatedImports reads what a package of generated code, which stands in the
// tree while the tests are recorded and in no tree that a plan reads, imports in
// each build of the tests (testimpact.ImportsOfBuilds). The go command names its
// files for the one build it lists, and those that another build may have.
func (r *recorder) generatedImports(dir string, p listed) ([]testimpact.BuildImports, error) {
	files := map[string][]byte{}
	for _, file := range slices.Concat(p.GoFiles, p.CgoFiles, p.IgnoredGoFiles) {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(p.Dir, file))
		if err != nil {
			return nil, fail.Wrap(err, codeRead, "read the generated file "+dir+"/"+file)
		}
		files[file] = src
	}
	return testimpact.ImportsOfBuilds(r.config, dir, files), nil
}

// addSources notes the Go files of a package that go list named and the files
// it embeds, and whether it may know a type of the workspace. The test files
// of a package under test are the files of a package of their own there, or
// of the package as its test builds it. A test binary's main package, which
// go test writes, is left out.
func (r *recorder) addSources(p listed, workspace bool) {
	importPath, _, _ := strings.Cut(p.ImportPath, " [")
	if strings.HasSuffix(importPath, ".test") {
		return
	}
	if r.sources == nil {
		r.sources, r.embedded, r.knows = map[string][]string{}, map[string][]string{}, map[string]bool{}
	}
	if workspace || slices.ContainsFunc(p.Deps, func(dep string) bool { _, inside := r.config.PackageDir(dep); return inside }) {
		r.knows[importPath] = true
	}
	note := func(of map[string][]string, files []string) {
		for _, file := range files {
			if file = filepath.Join(p.Dir, file); !contains(of[importPath], file) {
				of[importPath] = append(of[importPath], file)
			}
		}
	}
	note(r.sources, slices.Concat(p.GoFiles, p.CgoFiles))
	note(r.embedded, p.EmbedFiles)
}

// methods reads what the code that the test binaries hold beside the files
// that a plan reads in the tree asks of the methods of a type
// (testimpact.Methods): the packages outside the workspace, wherever their
// code lies, and what a generator wrote in it. It is nil, and the recording
// says so, where a file cannot be read or go list names none of a package
// that a binary links.
func (r *recorder) methods(tracked []string) *testimpact.Methods {
	held := map[string]bool{}
	for _, file := range tracked {
		held[file] = true
	}
	// planned reports whether a plan reads a file of the package at an import
	// path in the tree: git tracks it, and it lies where the path says. The
	// path of an external test package ends with _test, and its files lie
	// beside those it tests.
	planned := func(importPath, file string) bool {
		dir, workspace := r.config.PackageDir(importPath)
		rel, err := filepath.Rel(r.root, file)
		rel = filepath.ToSlash(rel)
		return workspace && err == nil && held[rel] && (strings.HasPrefix(rel, dir+"/") || strings.HasPrefix(rel, strings.TrimSuffix(dir, "_test")+"/"))
	}
	var reader testimpact.MethodReader
	add := func(importPath string) error {
		var texts [2][][]byte
		for at, files := range [][]string{r.sources[importPath], r.embedded[importPath]} {
			for _, file := range files {
				if planned(importPath, file) {
					continue
				}
				text, err := os.ReadFile(file)
				if err != nil {
					return fail.Wrap(err, codeRead, "read a file of "+importPath)
				}
				texts[at] = append(texts[at], text)
			}
		}
		return reader.Add(importPath, texts[0], texts[1], r.knows[importPath])
	}
	err := func() error {
		for _, paths := range r.linked {
			for _, importPath := range paths {
				if _, workspace := r.config.PackageDir(importPath); !workspace && len(r.sources[importPath]) == 0 {
					return fail.New(codeRead, "go list names no Go file of "+importPath)
				}
			}
		}
		for importPath := range r.sources {
			if err := add(importPath); err != nil {
				return err
			}
		}
		return nil
	}()
	if err != nil {
		_, _ = fmt.Fprintf(r.stdout, "testimpact: the map does not say which methods the code outside the repository asks for (%v): an exported method that a type gains picks the tests of all that names the type\n", err)
		return nil
	}
	return reader.Methods()
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

// skipLine starts the line go test -v prints for a test or a subtest that
// skipped itself.
const skipLine = "--- SKIP: "

// recordPart builds the test binary of the part's package with coverage of
// the whole workspace and runs each of the part's top-level tests in a
// process of its own, fuzz targets (their seed corpus) and examples among
// them: the tests the binary lists, and those its test files declare that
// it does not list (a TestMain of its own may answer no listing); of those
// only the ones in only, when it names any, and only the part's.
func (r *recorder) recordPart(ctx context.Context, part testimpact.Part, declared, only []string, scratch string, watch *watcher) ([]testimpact.Recorded, error) {
	dir := part.Package
	pkgDir := filepath.Join(r.root, filepath.FromSlash(dir))
	binary := filepath.Join(scratch, "package.test")
	_ = os.Remove(binary)
	mode := "set"
	if kit := r.config.Kit; kit != nil && kit.Hold != nil && kit.Hold.CoverVar != "" {
		// A holder writes its coverage itself (hold.go), and
		// runtime/coverage writes counters only of a binary whose counters
		// are atomic.
		mode = "atomic"
	}
	build := []string{"test", "-c", "-cover", "-covermode=" + mode, "-coverpkg=" + r.config.CoverPackages(), "-o", binary}
	if tags := r.config.Build.Tags; len(tags) > 0 {
		build = append(build, "-tags="+strings.Join(tags, ","))
	}
	if r.coverInit {
		// A child the test starts of this binary is told where to write its
		// counters, however it ends (childcover.go).
		overlay, err := coverOverlay(r.coverInitDir, pkgDir, r.names[dir], r.external[dir])
		if err != nil {
			return nil, err
		}
		if overlay != "" {
			build = append(build, overlay)
		}
	}
	if built, err := r.programs.output(ctx, pkgDir, true, "go", append(build, ".")...); err != nil {
		return nil, fail.Wrap(err, codeBuild, "build the test binary of "+dir+": "+tail(string(built), 20))
	}
	// A package without tests builds no binary.
	if !isFile(binary) {
		return nil, nil
	}
	listing, err := r.programs.output(ctx, pkgDir, false, binary, "-test.list", "^(Test|Fuzz|Example)")
	if err != nil {
		return nil, fail.Wrap(err, codeBuild, "list the tests of "+dir)
	}
	var names []string
	for _, name := range append(strings.Fields(string(listing)), declared...) {
		if testimpact.IsTestName(name) && !contains(names, name) && (only == nil || contains(only, name)) && part.Holds(name) {
			names = append(names, name)
		}
	}
	p := &pool{r: r, ctx: ctx, watch: watch, dir: dir, pkgDir: pkgDir, binary: binary, scratch: scratch}
	if kit := r.config.Kit; kit != nil && kit.Hold != nil && len(names) > 0 {
		// The kit holds one fixture for the package's tests (hold.go).
		return p.runHeld(names)
	}
	return p.run(names)
}

// readProfile adds the functions the profile shows executed to rec, each
// with the blocks of it the profile shows executed; with all set it also
// notes every function the binary holds. found is false for a process that
// left no profile; blocks is the number of blocks the profile lists,
// executed or not.
func (r *recorder) readProfile(file string, all bool, rec *testimpact.Recorded) (blocks int, found bool, err error) {
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		// A process that ended without a profile ran no test: a TestMain of
		// its own that left before the tests (a TestMain that exits without
		// its settings). It executed nothing a change could reach.
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fail.Wrap(err, codeRead, "open the coverage profile")
	}
	defer func() { _ = f.Close() }()
	var listed []testimpact.Block
	err = testimpact.ReadProfile(f, r.config, func(b testimpact.Block) { listed = append(listed, b) })
	r.profiles.Add(listed, all, rec)
	return len(listed), true, err
}

// isFile reports whether file is there.
func isFile(file string) bool {
	info, err := os.Stat(file)
	return err == nil && !info.IsDir()
}

// isDir reports whether dir is there, as a directory.
func isDir(dir string) bool {
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

// tail returns the last lines of text.
func tail(text string, lines int) string {
	all := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n")
}

// ---- compare

// compare is the shadow of a selection: the gate ran every test, and the
// plan says which it would have run. A test that failed and that the plan
// had not picked is a MISS: the selection would have let the failure
// through.
func compare(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact compare", flag.ContinueOnError)
	flags.SetOutput(stderr)
	configFile := configFlag(flags)
	planFile := flags.String("plan", "", "the plan (testimpact plan -out)")
	logFile := flags.String("log", "", "what the run of every test printed")
	summary := flags.String("summary", "", "append the comparison to this file as Markdown (the job's summary)")
	out := flags.String("out", "", "write the comparison to this file as JSON")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	data, err := os.ReadFile(*planFile)
	if err != nil {
		return fail.Wrap(err, codeRead, "read the plan "+*planFile)
	}
	var p testimpact.Plan
	if err := json.Unmarshal(data, &p); err != nil {
		return fail.Wrap(err, codeRead, "read the plan "+*planFile)
	}
	log, err := os.ReadFile(*logFile)
	if err != nil {
		return fail.Wrap(err, codeRead, "read the log "+*logFile)
	}
	// The log names packages by import path, and the kit's failure in Seed
	// by its own message: both are the config's.
	cfg, err := readConfig(*configFile, ".")
	if err != nil {
		return err
	}
	if err := needPrefix(cfg, "."); err != nil {
		return err
	}
	shadow := testimpact.Compare(p, cfg.Failures(log))
	shadow.Print(stdout)
	if *summary != "" {
		file, err := os.OpenFile(*summary, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return fail.Wrap(err, codeRead, "open the summary "+*summary)
		}
		shadow.Markdown(file)
		if err := file.Close(); err != nil {
			return fail.Wrap(err, codeRead, "write the summary "+*summary)
		}
	}
	if *out == "" {
		return nil
	}
	encoded, err := json.MarshalIndent(shadow, "", " ")
	if err != nil {
		return fail.Wrap(err, codeRead, "write the comparison")
	}
	return writeFile(*out, encoded)
}

// ---- action

// action prints what the gate's step does with a plan in a mode
// (testimpact.Plan.Action), for the step to branch on.
func action(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact action", flag.ContinueOnError)
	flags.SetOutput(stderr)
	planFile := flags.String("plan", "", "the plan (testimpact plan -out)")
	mode := flags.String("mode", "shadow", "\"on\" to run the picked tests only; anything else runs every test and compares")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	data, err := os.ReadFile(*planFile)
	if err != nil {
		return fail.Wrap(err, codeRead, "read the plan "+*planFile)
	}
	var p testimpact.Plan
	if err := json.Unmarshal(data, &p); err != nil {
		return fail.Wrap(err, codeRead, "read the plan "+*planFile)
	}
	switch p.Mode {
	case testimpact.ModeFull, testimpact.ModePicked, testimpact.ModeEmpty:
	default:
		return fail.Newf(codeRead, "the plan's mode is %q", p.Mode)
	}
	_, _ = fmt.Fprintln(stdout, p.Action(*mode))
	return nil
}

// ---- import

// imported is one test that is no Go test, with the coverage profile of the
// Go program it ran against: a browser spec and the profile of the server
// while the spec ran.
type imported struct {
	// Package and Name name the test as the map and the plan will: a
	// directory and a name in it, "web/e2e" and "login.spec.ts".
	Package string `json:"package"`
	Name    string `json:"name"`
	// Profile is the coverage profile, as text (go tool covdata textfmt).
	Profile string `json:"profile"`
	Passed  bool   `json:"passed"`
	Millis  int64  `json:"millis"`
}

// importProfiles makes a map from coverage profiles taken outside go test:
// one per test, of the Go program the test ran against. plan then answers
// for those tests as for Go tests, with -tests naming the ones the tree
// has: which of them a change to the Go code reaches. What a change to
// the tests' own files reaches is not this command's to say.
func importProfiles(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact import", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root")
	configFile := configFlag(flags)
	module := flags.String("module", "", "the name the map is published under: the directory of the tests' project")
	serves := flags.String("serves", "", "the directory of the package whose test binary (go test -c) is the Go program the tests ran against: what the packages under it import stands for what each test's process links, and what go list says that binary links is each test's link list")
	profiles := flags.String("profiles", "", "the tests and their profiles, as JSON [{\"package\", \"name\", \"profile\", \"passed\", \"millis\"}, ...]")
	out := flags.String("out", "", "write the map to this file")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	if *module == "" || *serves == "" || *profiles == "" || *out == "" {
		return fail.New(entry.CodeUsage, "import takes -module, -serves, -profiles and -out")
	}
	abs, err := filepath.Abs(*root)
	if err != nil {
		return fail.Wrap(err, codeRead, "find the root")
	}
	cfg, err := readConfig(*configFile, abs)
	if err != nil {
		return err
	}
	if err := config.Resolve(cfg, diskText{root: abs}.Read); err != nil {
		return err
	}
	data, err := os.ReadFile(*profiles)
	if err != nil {
		return fail.Wrap(err, codeRead, "read the profiles "+*profiles)
	}
	var tests []imported
	if err := json.Unmarshal(data, &tests); err != nil {
		return fail.Wrap(err, codeRead, "read the profiles "+*profiles)
	}
	served := path.Clean(filepath.ToSlash(*serves))
	r := &recorder{ctx: ctx, root: abs, module: served, programs: w.programs, clock: w.clock, stdout: stdout, stderr: stderr, linked: map[string][]string{}, config: cfg}
	r.profiles = testimpact.NewProfiles(diskText{root: abs}.Read)
	g := &git{ctx: ctx, root: abs, programs: w.programs}
	commit, err := g.output("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	packages, _, err := r.list()
	if err != nil {
		return err
	}
	// Each test's process is the served program: its package stands for
	// the test's own in the graph of what links what.
	var programs []string
	for dir := range packages {
		if dir == served || strings.HasPrefix(dir, served+"/") {
			programs = append(programs, dir)
		}
	}
	sort.Strings(programs)
	var recorded []testimpact.Recorded
	for at, test := range tests {
		if test.Package == "" || test.Name == "" {
			return fail.Newf(entry.CodeUsage, "the test at place %d of %s has no package or no name", at, *profiles)
		}
		rec := testimpact.Recorded{Test: testimpact.Test{Package: test.Package, Name: test.Name, Passed: test.Passed, Millis: test.Millis}}
		if !isFile(test.Profile) {
			// Without a profile what the test did is not known: it is held
			// as failed, and is always selected.
			rec.Passed = false
		} else if _, _, err := r.readProfile(test.Profile, at == 0, &rec); err != nil {
			rec.Passed = false
		}
		packages[test.Package] = testimpact.Package{Imports: programs}
		recorded = append(recorded, rec)
	}
	// Without the blocks: a map of tests that are no Go tests decides by the
	// function, as before (the blocks' rule is proven on the Go tests'
	// recordings alone).
	m := testimpact.Build(strings.TrimSpace(string(commit)), path.Clean(filepath.ToSlash(*module)), r.profiles.Known(), recorded, packages)
	// What each test's process links is what go list says the served
	// program, the test binary of the package -serves names, links
	// (r.list): the list a map of Go tests keeps of each test binary, so
	// that a package the program links already is no new import to a
	// test. Where go list names no such binary the map keeps no list, and
	// the selection answers as for every map before the list.
	if linked, ok := r.linked[served]; ok {
		links := map[string][]string{}
		for _, rec := range recorded {
			links[rec.Package] = linked
		}
		m.SetLinked(links)
	}
	m.FullCommit, m.FullAt = m.Commit, w.clock.Now().UTC().Format(time.RFC3339)
	m.RecordedAt = m.FullAt
	m.Imported = true
	return writeMap(m, *out, stdout)
}

// ---- modules and matrix: the recording of every module

// modules prints the directories of the workspace's Go modules, one a
// line: each has a map of its own.
func modules(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact modules", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root")
	configFile := configFlag(flags)
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	// The config is read for what it refuses: no key of it changes the
	// modules of the workspace.
	if _, err := readConfig(*configFile, *root); err != nil {
		return err
	}
	uses, err := workspace.Uses(*root)
	if err != nil {
		return err
	}
	for _, module := range uses {
		_, _ = fmt.Fprintln(stdout, module)
	}
	return nil
}

// recordingJob is one job of the recording: the shards of modules it
// records in turn, each "<module>:<slug>:<shard>:<shards>", with a space
// between them.
//
// Slug is set when the job records the whole of one module and nothing
// else: the job then folds and publishes that module's map itself, as soon
// as it is done, without waiting for the other jobs.
type recordingJob struct {
	Job   int    `json:"job"`
	Items string `json:"items"`
	Slug  string `json:"slug"`
}

// recordedModule is a module whose map is to be published.
type recordedModule struct {
	Module string `json:"module"`
	Slug   string `json:"slug"`
}

// matrix reads the recording plans of the modules, <dir>/<slug>/plan.json
// (testimpact plan -shards), and appends a workflow's outputs to -out:
// "shards=<JSON list>", the jobs that record, "carried=<JSON list>", the
// modules with nothing to record, whose map is carried and published at
// once, and "modules=<JSON list>", the modules whose map is published
// after the recording. A module with a test is in one of the three: in a
// job's slug when that job records the whole of it alone. The shards of all
// modules are packed into at most -jobs jobs, the heaviest first, each into
// the job that carries least so far: a small module is no job of its own
// with its own install, generated code and database, and the whole
// recording never asks for more runners than that. A shard weighs what its
// tests took when they were recorded before (shardWeights), not an equal part
// of its module: the shards of a module are cut by the number of their
// tests, and the one that holds the module's slowest package can take many
// times what the others do. Shards of equal weight are dealt by the
// module's name, then by their number, ties to the lower job: the same
// plans give the same jobs.
func matrix(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact matrix", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dir := flags.String("dir", "", "the directory of the plans, one directory a module")
	most := flags.Int("jobs", 12, "the most jobs the recording is packed into")
	out := flags.String("out", "", "append the outputs to this file")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	plans, err := filepath.Glob(filepath.Join(*dir, "*", "plan.json"))
	if err != nil || *dir == "" || *out == "" || *most < 1 {
		return fail.New(entry.CodeUsage, "matrix takes -dir <plans>, -out <file> and -jobs of at least 1")
	}
	sort.Strings(plans)
	// The modules with a test: each has a map to publish.
	var tested, waiting []*recordingPlan
	for _, file := range plans {
		p, _, err := readRecordingPlan(file)
		if err != nil {
			return err
		}
		if p.Tests == 0 {
			continue
		}
		tested = append(tested, p)
		if p.Young != nil {
			waiting = append(waiting, p)
		}
	}
	if len(tested) > 0 && len(waiting) == len(tested) {
		return matrixOfNothing(waiting, *out, stdout)
	}
	if len(waiting) > 0 {
		// Whole runs wait, never single modules: a module left out would be
		// carried to a commit its tests were not recorded on.
		i := slices.IndexFunc(tested, func(p *recordingPlan) bool { return p.Young == nil })
		why := "its map is older than the least age, or does not say when it was recorded"
		if p := tested[i]; p.Mode == testimpact.ModeFull && len(p.Full) > 0 {
			why = "its plan is of every test: " + p.Full[0]
		}
		_, _ = fmt.Fprintf(stdout, "testimpact: recorded: %d of %d modules' maps are younger than the least age, and %s asks for a recording (%s): every module is planned as without the least age\n", len(waiting), len(tested), tested[i].Module, why)
	}
	type item struct {
		name, module string
		shard        int
		millis       int64
		tests        int
		whole        string
	}
	var items []item
	// The mean recorded test of the modules whose map holds times stands
	// for a test of a module whose map holds none.
	var recorded, timed int64
	for _, rp := range tested {
		if millis := recordedLoad(rp.Plan); millis > 0 {
			recorded += millis
			for _, load := range rp.ShardLoads {
				timed += int64(load.Tests)
			}
		}
	}
	mean := int64(unrecordedSeconds) * 1000
	if timed > 0 {
		mean = recorded / timed
	}
	// Every module with a test has a map to publish. When: at once, with
	// nothing to record (carried); in the job that records the whole of it
	// alone (own); or after every job of the recording (published).
	modules, carried := []recordedModule{}, []recordedModule{}
	for _, rp := range tested {
		p := &rp.Plan
		slug := testimpact.Slug(p.Module)
		if len(p.Shards) == 0 {
			carried = append(carried, recordedModule{Module: p.Module, Slug: slug})
		} else {
			modules = append(modules, recordedModule{Module: p.Module, Slug: slug})
		}
		var all int64
		for i, weight := range shardWeights(*p, mean) {
			whole := ""
			if len(p.Shards) == 1 {
				whole = slug
			}
			all += weight.Millis
			if rp.Rest != nil && i < len(rp.Rest.Shards) {
				// What the shard runs plainly beside its recording.
				weight.Millis += rp.Rest.Shards[i].Millis
				weight.Tests += rp.Rest.Shards[i].count()
			}
			items = append(items, item{
				name:   fmt.Sprintf("%s:%s:%d:%d", p.Module, slug, p.Shards[i], len(p.Shards)),
				module: p.Module, shard: p.Shards[i], millis: weight.Millis, tests: weight.Tests, whole: whole,
			})
		}
		plainly := ""
		if rp.Rest != nil {
			plainly = fmt.Sprintf(", %d s of plain runs", rp.Rest.Millis/1000)
		}
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: %s, %d shards, %d s of tests as recorded%s\n", p.Module, p.Mode, len(p.Shards), all/1000, plainly)
	}
	slices.SortFunc(items, func(a, b item) int {
		return cmp.Or(cmp.Compare(b.millis, a.millis), strings.Compare(a.module, b.module), cmp.Compare(a.shard, b.shard))
	})
	jobs := make([]recordingJob, min(*most, len(items)))
	load := make([]int64, len(jobs))
	held := make([]int, len(jobs))
	tests := make([]int, len(jobs))
	for i := range jobs {
		jobs[i].Job = i
	}
	for _, it := range items {
		least := 0
		for i := range load {
			if load[i] < load[least] {
				least = i
			}
		}
		load[least] += it.millis
		held[least]++
		tests[least] += it.tests
		jobs[least].Items = strings.TrimSpace(jobs[least].Items + " " + it.name)
		jobs[least].Slug = it.whole
	}
	own := map[string]bool{}
	for i := range jobs {
		if held[i] != 1 {
			jobs[i].Slug = ""
		}
		own[jobs[i].Slug] = true
	}
	published := []recordedModule{}
	for _, module := range modules {
		if !own[module.Slug] {
			published = append(published, module)
		}
	}
	for i, job := range jobs {
		_, _ = fmt.Fprintf(stdout, "testimpact: job %d: %d s of tests as recorded, %d tests: %s\n", i, load[i]/1000, tests[i], job.Items)
	}
	shards, err := json.Marshal(jobs)
	if err != nil {
		return fail.Wrap(err, codeRead, "write the shards")
	}
	names, err := json.Marshal(published)
	if err != nil {
		return fail.Wrap(err, codeRead, "write the modules")
	}
	atOnce, err := json.Marshal(carried)
	if err != nil {
		return fail.Wrap(err, codeRead, "write the carried modules")
	}
	file, err := os.OpenFile(*out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fail.Wrap(err, codeRead, "open "+*out)
	}
	_, _ = fmt.Fprintf(file, "shards=%s\nmodules=%s\ncarried=%s\njobs=%d\n", shards, names, atOnce, len(jobs))
	if err := file.Close(); err != nil {
		return fail.Wrap(err, codeRead, "write "+*out)
	}
	return nil
}

// matrixOfNothing writes the outputs of a recording that waits: every
// module's map was recorded less than the least age ago and no plan is of
// every test (recordingPlan.Young). No job records, carries or publishes,
// so every published map stays as it is, of the commit it was recorded on:
// the landings since it are judged from that commit, by the gate and by the
// next recording alike, as for a landing whose recording another one took
// the place of while it waited. A map is never carried to a commit whose
// tests were not recorded.
func matrixOfNothing(waiting []*recordingPlan, out string, stdout io.Writer) error {
	oldest := waiting[0].Young
	for _, p := range waiting {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: the map was recorded %d minutes ago (%s): not recorded again\n", p.Module, p.Young.Minutes, p.Young.RecordedAt)
		if p.Young.Minutes > oldest.Minutes {
			oldest = p.Young
		}
	}
	_, _ = fmt.Fprintf(stdout, "testimpact: skipped: map is %d minutes old (the oldest of %d modules' maps), under the least age of %d minutes, and no module's plan is of every test: nothing is recorded, carried or published\n", oldest.Minutes, len(waiting), oldest.LimitMinutes)
	file, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fail.Wrap(err, codeRead, "open "+out)
	}
	_, _ = io.WriteString(file, "shards=[]\nmodules=[]\ncarried=[]\njobs=0\n")
	if err := file.Close(); err != nil {
		return fail.Wrap(err, codeRead, "write "+out)
	}
	return nil
}

// ---- prune: the jobs with nothing to run

// prune reads the matrix of CI's project jobs (a JSON list) and leaves out
// each job whose only work is tests and whose plan, made beforehand as
// <plans>/<the job's directory, a dash for each slash>.plan.json,
// keeps every test from running in the mode: the job would install, start a
// database and run nothing. A job without a plan there, or with one that
// cannot be read, stays and decides for itself. It appends to -out the
// outputs "matrix=<JSON>", "projects=<JSON list of names>" and "left=<the
// jobs left out, each with its reason>", and prints the reasons: a job left
// out is said, never silent.
func prune(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact prune", flag.ContinueOnError)
	flags.SetOutput(stderr)
	matrixFile := flags.String("matrix", "", "the file of the matrix, a JSON list of jobs with \"project\" and \"dir\"")
	plans := flags.String("plans", "", "the directory of the plans made beforehand")
	mode := flags.String("mode", "shadow", "the mode the jobs run in (the CI's mode: on or shadow)")
	root := flags.String("root", ".", "workspace root")
	configFile := configFlag(flags)
	base := flags.String("base", "", "with -head: judge the job of each Go module's project by the change from this commit, or from its merge base with head when head does not hold it")
	head := flags.String("head", "", "the commit under test, checked out in the working tree")
	maps := flags.String("maps", "", "the directory of the modules' maps, for what a module was built with when recorded and how much of that the repository held")
	candidates := flags.Bool("candidates", false, "print the directories of the Go modules whose job the change may leave out, one a line, and nothing else: the modules a plan is worth making for")
	out := flags.String("out", "", "append the outputs to this file")
	proven, later := provenFlag(flags), laterFlag(flags)
	trunk := flags.String("trunk", "", "with -proven: the trunk's tip as the clone has it (default: -base)")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	if err := checkLater("prune", *proven, *later, flags.Args(), w.getenv); err != nil {
		return err
	}
	if *matrixFile == "" || (*out == "" && !*candidates) {
		return fail.New(entry.CodeUsage, "prune takes -matrix <file> and -out <file>")
	}
	cfg, err := readConfig(*configFile, *root)
	if err != nil {
		return err
	}
	if cfg.Nx == nil {
		return fail.New(entry.CodeUsage, "prune needs the nx section of the config: the jobs it leaves out are those of the workspace's task runner")
	}
	// What the change reaches, read at the first module's job.
	var reached *reach
	data, err := os.ReadFile(*matrixFile)
	if err != nil {
		return fail.Wrap(err, codeRead, "read the matrix "+*matrixFile)
	}
	var jobs []json.RawMessage
	if err := json.Unmarshal(data, &jobs); err != nil {
		return fail.Wrap(err, codeRead, "read the matrix "+*matrixFile)
	}
	type namedJob struct {
		Project string `json:"project"`
		Dir     string `json:"dir"`
	}
	// judged reports whether what the change reaches decides about a job: a
	// project's own. A job of a target of its own (web:e2e) keeps its rules.
	judged := func(job namedJob) bool {
		return *base != "" && *head != "" && *mode == testimpact.ModeOn && job.Dir != "" && !strings.Contains(job.Project, ":")
	}
	all, dirs := make([]namedJob, len(jobs)), []string{}
	for i, job := range jobs {
		if err := json.Unmarshal(job, &all[i]); err != nil || all[i].Project == "" {
			return fail.Newf(codeRead, "the matrix %s holds a job without a project: %s", *matrixFile, job)
		}
		if judged(all[i]) {
			dirs = append(dirs, all[i].Dir)
		}
	}
	kept, names, left := []json.RawMessage{}, []string{}, []string{}
	// note prints what became of -proven or -full-later. The candidates stand
	// alone on the standard output.
	note := func(notes []string) {
		log := stdout
		if *candidates {
			log = stderr
		}
		for _, line := range notes {
			_, _ = fmt.Fprintln(log, "testimpact: "+line)
		}
	}
	if (*proven != "" || *later) && len(dirs) == 0 {
		note((&testimpact.Proven{Commit: *proven, Later: *later, Problem: "no job here is judged by the change (-base, -head and -mode on)"}).Notes())
	}
	for i, job := range jobs {
		named := all[i]
		if why := nothingToRun(cfg, named.Project, named.Dir, *plans, *mode); why != "" {
			left = append(left, named.Project+": "+why)
			continue
		}
		if judged(named) {
			if reached == nil {
				g := &git{ctx: ctx, root: *root, programs: w.programs}
				// The config's module prefix holds for the tree under
				// test, or is derived from it. Where git did not hand
				// over go.work or a go.mod, every job stays (below).
				if err := config.Resolve(cfg, (&trees{git: g, root: *root, head: *head, cfg: cfg}).New); err != nil && g.failed == nil {
					return err
				}
				reached = newReach(cfg, g, *root, *base, *head, *maps, dirs, stderr)
				// What an earlier commit answers for is asked of the change
				// that is judged: a head on an older trunk than that commit
				// lacks what the commit was tested with.
				other := provenBy(g, cfg, *proven, cmp.Or(*trunk, *base), reached.src.base, *head)
				if *later {
					other = laterBy(*base)
				}
				note(reached.beside(other))
			}
			if *candidates {
				if _, stays := reached.unreached(named.Dir, false); stays == "" {
					_, _ = fmt.Fprintln(stdout, named.Dir)
				}
				continue
			}
			why, stays := reached.moduleJob(named.Dir, *plans, *mode)
			if why != "" {
				left = append(left, named.Project+": "+why)
				continue
			}
			_, _ = fmt.Fprintln(stdout, "testimpact: stays in the matrix: "+named.Project+": "+stays)
		}
		kept = append(kept, job)
		names = append(names, named.Project)
	}
	if reached != nil && reached.git.failed != nil {
		// A file git did not hand over read as one that is not there: a
		// project file, a go.mod. Nothing was told; every job stays.
		if *candidates {
			return reached.git.failed
		}
		for _, line := range left {
			project, _, _ := strings.Cut(line, ": ")
			_, _ = fmt.Fprintln(stdout, "testimpact: stays in the matrix: "+project+": git gave no answer about a file ("+firstLine(reached.git.failed)+"), so nothing is told and no job is left out")
		}
		kept, names, left = jobs, nil, []string{}
		for _, named := range all {
			names = append(names, named.Project)
		}
	}
	if *candidates {
		return nil
	}
	matrix, err := json.Marshal(kept)
	if err != nil {
		return fail.Wrap(err, codeRead, "write the matrix")
	}
	projects, err := json.Marshal(names)
	if err != nil {
		return fail.Wrap(err, codeRead, "write the projects")
	}
	for _, line := range left {
		_, _ = fmt.Fprintln(stdout, "testimpact: left out of the matrix: "+line)
	}
	file, err := os.OpenFile(*out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fail.Wrap(err, codeRead, "open "+*out)
	}
	_, _ = fmt.Fprintf(file, "matrix=%s\nprojects=%s\nleftcount=%d\nleft=%s\n", matrix, projects, len(left), strings.Join(left, "; "))
	if err := file.Close(); err != nil {
		return fail.Wrap(err, codeRead, "write "+*out)
	}
	return nil
}

// nothingToRun says why a job has nothing to run, or "" when it has, or
// when that cannot be told. Only a job whose only work is tests that run
// by a plan (the config's nx.testsOnly) can have nothing to run: any other
// job lints or builds beside its tests, or runs tests no plan is made of,
// and is never left out.
func nothingToRun(cfg *testimpact.Config, project, dir, plans, mode string) string {
	if !slices.Contains(cfg.Nx.TestsOnly, project) || dir == "" || plans == "" {
		return ""
	}
	p, _, err := readPlan(filepath.Join(plans, testimpact.Slug(dir)+".plan.json"))
	if err != nil || p.Module != dir || p.Action(mode) != testimpact.ActionNone {
		return ""
	}
	// Only a plan made from a map, and one that names no test, says that
	// nothing runs: a file that claims so without either is not believed.
	if p.MapCommit == "" || len(p.Picks) != 0 {
		return ""
	}
	return fmt.Sprintf("the change reaches none of %d tests", p.Tests)
}
