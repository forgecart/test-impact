// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// The attribution of a full run's failures. After the recording of every
// test that follows the landings (plan -every), attribute gives each failed
// test one class (testimpact.FailureClass) and the landing that broke it,
// in this order: it runs again under the recorder at the recording's
// commit (record -plan of that one test; a pass is a flake), then under go
// test -run (a pass there: it fails under the recorder alone); the map
// before is asked whether it was red already (inherited); the landings
// since the module's recording of every test before are searched for the
// one that broke it, by running it at each landing's commit in a worktree
// of the clone, bisected among more than testimpact.LinearMost; and that
// landing's gate plan, as selections read it, says the rest
// (testimpact.GuiltyPlan.Attribute). Every run goes through the command's
// programs. backstop -attribution prints the classes beside its verdicts,
// and levels -attribution widens a rule by its narrowing misses alone.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// attributionFormat is the version of the attribution file's layout.
const attributionFormat = 1

// How a run of a test again ended.
const (
	endPassed = "passed"
	endFailed = "failed"
	// endNotRun: the run ended well without saying that the test passed:
	// it skipped itself, matched no test, or its package is not there at
	// the commit.
	endNotRun = "not run"
)

// The ways a test runs again.
const (
	// byRecorder: testimpact record -plan of the test alone.
	byRecorder = "record"
	// byGoTest: go test -count=1 -v -run '^<name>$' in its package.
	byGoTest = "go test"
	// byGoTestBeside: go test -count=1 -json in its package of the tests it
	// ran beside when it failed plainly.
	byGoTestBeside = "go test beside others"
)

// attributionFile is what attribute writes.
type attributionFile struct {
	Format int    `json:"format"`
	Module string `json:"module"`
	// Commit is the recording's, MapCommit the map before's, and Since the
	// commit every test of the module was last recorded together on.
	Commit    string `json:"commit"`
	MapCommit string `json:"mapCommit"`
	Since     string `json:"since,omitempty"`
	// Rerun is how often a failed test ran again under the recorder at
	// most, and Budget the time the runs again may take.
	Rerun  int    `json:"rerun"`
	Budget string `json:"budget"`
	// Problem says why no failed test is attributed: the recording is not
	// of every test.
	Problem string `json:"problem,omitempty"`
	// Tests are the recording's failed tests, sorted, each with its class.
	Tests []attributed `json:"tests,omitempty"`
}

// attributed is one failed test of the recording and its class.
type attributed struct {
	// ID is "<package> <name>".
	ID    string                  `json:"id"`
	Class testimpact.FailureClass `json:"class"`
	// Landing is the commit of the landing that broke it, and PullRequest
	// its number where its subject names one.
	Landing     string `json:"landing,omitempty"`
	PullRequest int    `json:"pullRequest,omitempty"`
	// Suspects are, for an unknown test without such a landing, the
	// landings any of which may have broken it: none of them is evidence
	// for narrowing.
	Suspects []string `json:"suspects,omitempty"`
	// Rules are, for a narrowing miss, the rules that left it out, which
	// widen; for a rule gap, the rules the plan was judged narrower than
	// their widest at, which trust.shared.ruleGap moves.
	Rules []testimpact.RuleID `json:"rules,omitempty"`
	// Reruns are the runs of it again, in the order done.
	Reruns []rerunDone `json:"reruns,omitempty"`
	// Why says what made the class.
	Why string `json:"why"`
	// Variant is the variant in whose pass alone it failed; "" where it failed in
	// the plain one, or nothing says which.
	Variant string `json:"variant,omitempty"`
}

// rerunDone is one run of a failed test again.
type rerunDone struct {
	// Commit is the commit it ran at: the recording's, or a landing's.
	Commit string `json:"commit"`
	// By is byRecorder, byGoTest or byGoTestBeside, and Ended how it ended.
	By    string `json:"by"`
	Ended string `json:"ended"`
}

// classes are the class of each failed test, by "<package> <name>".
func (a *attributionFile) classes() map[string]testimpact.FailureClass {
	out := map[string]testimpact.FailureClass{}
	for _, t := range a.Tests {
		out[t.ID] = t.Class
	}
	return out
}

// unknownLandings are the landings an unknown failed test may be of (its
// landing, or its suspects), each with the first such test: none of them
// is an exposure.
func (a *attributionFile) unknownLandings() map[string]string {
	out := map[string]string{}
	for _, t := range a.Tests {
		if t.Class != testimpact.ClassUnknown {
			continue
		}
		for _, commit := range append([]string{t.Landing}, t.Suspects...) {
			if _, ok := out[commit]; commit != "" && !ok {
				out[commit] = t.ID
			}
		}
	}
	return out
}

// readAttribution reads what attribute wrote of the recording of module at
// commit. A file that cannot be read, or is of another format, fails with
// testimpact.read; one of another module or recording, with the usage
// code.
func readAttribution(file, module, commit string) (*attributionFile, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fail.Wrap(err, codeRead, "read the attribution "+file)
	}
	var a attributionFile
	if err := json.Unmarshal(data, &a); err != nil {
		return nil, fail.Wrap(err, codeRead, "read the attribution "+file)
	}
	switch {
	case a.Format != attributionFormat:
		return nil, fail.Newf(codeRead, "the attribution %s is of format %d, and this version reads format %d", file, a.Format, attributionFormat)
	case a.Module != module || a.Commit != commit:
		return nil, fail.Newf(entry.CodeUsage, "the attribution %s is of %q at %s, the recording of %q at %s", file, a.Module, short(a.Commit), module, short(commit))
	}
	return &a, nil
}

// errBudget is a run again that the budget leaves no time for.
var errBudget = errors.New("past the budget")

// attribute gives each failed test of a module's recording of every test
// its class and the landing that broke it, and writes them. It fails only
// for an input it cannot read, one that does not fit, or a command stopped
// mid-run: whatever it finds, the recording has passed or failed already.
func attribute(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact attribute", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root: the clone at the recording's commit, whose worktrees the landings' commits are run in")
	configFile := configFlag(flags)
	module := flags.String("module", "", "the module's directory, relative to the root")
	planFile := flags.String("plan", "", "the plan the recording was made by (plan -every)")
	recordedFile := flags.String("recorded", "", "what the recording's shards hold (testimpact merge -recorded)")
	selectionsFile := flags.String("selections", "", "what the gate's runs selected for the landings since the recording before (testimpact selections, with -pull-request-runs for admin merges)")
	mapBeforeFile := flags.String("map-before", "", "the map the recording's plan was made from: a test it holds as failed or skipped is inherited")
	out := flags.String("out", "", "write the attribution to this file as JSON")
	reruns := flags.Int("reruns", 0, "how often a failed test runs again under the recorder (record -plan of it alone) at the recording's commit before it counts as failed: a run that passes makes it a flake (default: the config's trust.checks.rerun); 0 runs none under the recorder and makes no test recorder-only; go test -run still runs once at the recording's commit before the landing that broke a test is searched for")
	budget := flags.Duration("budget", 30*time.Minute, "the time the runs again may take; a test whose class needs a run past it is unknown")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	if *module == "" || *planFile == "" || *recordedFile == "" || *selectionsFile == "" || *mapBeforeFile == "" || *out == "" {
		return fail.New(entry.CodeUsage, "attribute takes -module <dir>, -plan <recording plan>, -recorded <file>, -selections <file>, -map-before <map> and -out <file>")
	}
	cfg, err := readConfig(*configFile, *root)
	if err != nil {
		return err
	}
	runs := cfg.Trust.Checks.Rerun
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "reruns" {
			runs = *reruns
		}
	})
	if runs < 0 || *budget <= 0 {
		return fail.Newf(entry.CodeUsage, "attribute -reruns %d -budget %s: the count is 0 or more, the budget more than 0", runs, *budget)
	}
	dir := path.Clean(filepath.ToSlash(*module))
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
	before, problem := readMap(*mapBeforeFile)
	switch {
	case before == nil:
		return fail.New(codeRead, "attribute reads the map before: "+problem)
	case whole.Module != dir || before.Module != dir:
		return fail.Newf(entry.CodeUsage, "attribute of %s: the plan is of %q, the map before of %q", dir, whole.Module, before.Module)
	case before.Commit != whole.MapCommit:
		return fail.Newf(entry.CodeUsage, "attribute of %s: the map before is of %s, and the recording's plan was made from the map of %s", dir, short(before.Commit), short(whole.MapCommit))
	}
	file := attributionFile{Format: attributionFormat, Module: dir, Commit: done.Commit, MapCommit: whole.MapCommit, Since: whole.Since, Rerun: runs, Budget: budget.String()}
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(stdout, format+"\n", args...) }
	if whole.Mode != testimpact.ModeFull && whole.Rest == nil || whole.Since == "" {
		file.Problem = "the recording is not of every test (plan -every): its failed tests are not attributed"
		line("testimpact: %s: attribute: %s", dir, file.Problem)
		return writeAttribution(&file, *out)
	}
	abs, err := filepath.Abs(*root)
	if err != nil {
		return fail.Wrap(err, codeRead, "find the root")
	}
	a := &attributor{
		ctx: ctx, w: w, cfg: cfg, says: "attribute", root: abs, module: dir, commit: done.Commit, runs: runs, budget: *budget, start: w.clock.Now(),
		stdout: stdout, git: &git{ctx: ctx, root: abs, programs: w.programs}, worktrees: map[string]string{}, held: map[string]testimpact.Test{},
		passes: done.passesOf,
	}
	if *configFile != "" {
		if a.configFile, err = filepath.Abs(*configFile); err != nil {
			return fail.Wrap(err, codeRead, "find the config "+*configFile)
		}
	}
	if len(done.Failed) > 0 {
		// Every run again at the recording's commit is in the root.
		head, err := a.git.output("rev-parse", "HEAD")
		if err != nil {
			return err
		}
		if got := strings.TrimSpace(string(head)); got != done.Commit {
			return fail.Newf(entry.CodeUsage, "attribute of %s: the root is at %s, the recording of %s: -root is the clone at the recording's commit", dir, short(got), short(done.Commit))
		}
	}
	for _, t := range before.Tests {
		a.held[t.ID()] = t
	}
	if done.Rest != nil {
		a.plain = done.Rest.Failed
		// A test that failed plainly runs again beside others too, where go
		// test names its package by the import path (goTestBeside).
		if err := needPrefix(cfg, abs); err != nil {
			return err
		}
	}
	a.candidates, a.cut, a.problem = candidatesOf(*selectionsFile, dir, done.Commit)
	if a.scratch, err = os.MkdirTemp("", "testimpact-attribute"); err != nil {
		return fail.Wrap(err, codeRead, "make a scratch directory")
	}
	defer a.close()
	if self, err := os.Executable(); err == nil {
		a.self = self
	} else {
		a.self = "testimpact"
	}
	failed := slices.Clone(done.Failed)
	slices.Sort(failed)
	count := map[testimpact.FailureClass]int{}
	for _, id := range slices.Compact(failed) {
		t, err := a.attribute(id)
		if err != nil {
			return err
		}
		if said := a.leftOutBefore(id); said != "" && t.Class != testimpact.ClassMetBy {
			t.Why += "; " + said
		}
		count[t.Class]++
		file.Tests = append(file.Tests, t)
		line("testimpact: %s: attribute: %s %s: %s", dir, strings.ToUpper(string(t.Class)), t.ID, t.Why)
	}
	var counts []string
	for _, class := range testimpact.FailureClasses() {
		counts = append(counts, fmt.Sprintf("%d %s", count[class], class))
	}
	line("testimpact: %s: attribute: %d failed tests of the recording at %s: %s", dir, len(file.Tests), short(done.Commit), strings.Join(counts, ", "))
	return writeAttribution(&file, *out)
}

func writeAttribution(a *attributionFile, out string) error {
	data, err := json.MarshalIndent(a, "", " ")
	if err != nil {
		return fail.Wrap(err, codeRead, "write the attribution")
	}
	return writeFile(out, append(data, '\n'))
}

// candidatesOf returns the landings any of which may have broken a test of
// the module: those since its recording of every test before, oldest
// first, as selections read them, the recording's own commit last; cut
// where more landed than were read; and where none can be named, why.
func candidatesOf(file, module, commit string) (candidates []landing, cut bool, problem string) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, false, "no file " + filepath.Base(file)
	}
	var read selectionsRead
	if err := json.Unmarshal(data, &read); err != nil {
		return nil, false, filepath.Base(file) + " is no list of selections"
	}
	if read.Head != commit {
		return nil, false, "the selections are of " + short(read.Head) + ", the recording of " + short(commit)
	}
	after, known := read.After[module]
	switch {
	case !known:
		return nil, false, "the module had no map before this recording: nothing says since when its tests had not all run"
	case after > len(read.Landings):
		return nil, false, "the selections know no landing since the module's recording of every test before"
	case after == 0:
		return nil, false, "nothing landed since every test of the module was last recorded together"
	}
	return read.Landings[len(read.Landings)-after:], contains(read.Cut, module), ""
}

// attributor gives the failed tests of one recording their classes.
type attributor struct {
	ctx context.Context
	w   world
	cfg *testimpact.Config
	// says is the command that runs the tests again, as its lines name
	// it: attribute, or backstop (recordedonly.go).
	says string
	// root is the clone at the recording's commit, module the module's
	// directory under it, commit the recording's, and configFile the
	// -config given, made absolute, or "".
	root, module, commit, configFile string
	// runs is -reruns; budget the time all runs again may take from start.
	runs   int
	budget time.Duration
	start  time.Time
	stdout io.Writer
	git    *git
	// self is this command's own program, which records a test again.
	self string
	// scratch holds the worktrees, by commit, and the recordings again,
	// counted by recordings.
	scratch    string
	worktrees  map[string]string
	recordings int
	// recorded is what the last run again under the recorder printed.
	recorded []byte
	// held are the tests of the map before, by "<package> <name>".
	held map[string]testimpact.Test
	// plain says of each failed test that failed when it ran plainly how it
	// did, by "<package> <name>" (restDone.Failed), and packages how the runs
	// again of a package that failed as a whole ended (onceForPackage).
	plain map[string]plainFailure
	// passes returns the variants in whose passes alone a test failed
	// (recordedTests.passesOf): it runs again in the first of them (passOf).
	passes   func(id string) []string
	packages map[string]string
	// candidates are the landings since the module's recording of every
	// test before (candidatesOf), cut set where more landed; problem says
	// why there are none.
	candidates []landing
	cut        bool
	problem    string
}

// close removes the worktrees and the scratch directory.
func (a *attributor) close() {
	// Even after the command was stopped: the clone keeps no worktree.
	g := &git{ctx: context.WithoutCancel(a.ctx), root: a.root, programs: a.w.programs}
	for _, commit := range slices.Sorted(maps.Keys(a.worktrees)) {
		_, _ = g.output("worktree", "remove", "--force", a.worktrees[commit])
	}
	_ = os.RemoveAll(a.scratch)
}

// spent reports whether the budget leaves no time for another run again.
func (a *attributor) spent() bool {
	return a.w.clock.Now().Sub(a.start) >= a.budget
}

// attribute gives one failed test its class. It fails only for a command
// stopped mid-run.
func (a *attributor) attribute(id string) (attributed, error) {
	pkg, name, _ := strings.Cut(id, " ")
	f := testimpact.Failure{Package: pkg, Name: name}
	t := attributed{ID: id}
	var everyCandidate []string
	for _, l := range a.candidates {
		everyCandidate = append(everyCandidate, l.Commit)
	}
	unknown := func(why string, suspects []string) (attributed, error) {
		t.Class, t.Why, t.Suspects = testimpact.ClassUnknown, why, suspects
		return t, nil
	}
	// past names the run at the recording's commit the budget left no time
	// for: the map before may still say the test is inherited, which needs
	// no run. atHead is how go test -run ended there.
	// It runs again in the pass it failed in; cannot says why it runs nowhere.
	past, atHead := "", ""
	cfg, cannot := a.passOf(f)
	if passes := a.passes(id); len(passes) > 0 {
		t.Variant = passes[0]
	}
	headRun := func() error {
		if a.spent() {
			past = "it ran under go test -run"
			return nil
		}
		ended, err := a.goTestOf(cfg, a.root, a.commit, f)
		if err != nil {
			return err
		}
		t.Reruns = append(t.Reruns, rerunDone{Commit: a.commit, By: byGoTest, Ended: ended})
		atHead = ended
		return nil
	}
	// again runs it in the tree of a landing, as the search for the one that
	// broke it does, and by says how.
	again, by := func(dir, commit string) (string, error) { return a.goTestOf(cfg, dir, commit, f) }, byGoTest
	how, plainly := a.plain[id]
	runs := a.runs
	if cannot != "" {
		runs = 0
	}
	if plainly {
		// It failed when it ran plainly: the recorder has no part in it.
		done, err := a.plainAgain(f, how)
		if err != nil {
			return t, err
		}
		t.Reruns = done.reruns
		if done.flake != "" {
			t.Class, t.Why = testimpact.ClassFlake, done.flake
			return t, nil
		}
		past, atHead, cannot, again, by, runs = done.past, done.atHead, done.cannot, done.again, done.by, 0
	}
	// A run again under the recorder at the recording's commit: a pass is a
	// flake. Then go test -run there: a pass is a failure of the recorder
	// alone.
	for i := 0; i < runs && past == ""; i++ {
		if a.spent() {
			past = "it ran again under the recorder"
			break
		}
		ended, err := a.underRecorder(cfg, f)
		if err != nil {
			return t, err
		}
		t.Reruns = append(t.Reruns, rerunDone{Commit: a.commit, By: byRecorder, Ended: ended})
		if ended == endPassed {
			t.Class, t.Why = testimpact.ClassFlake, fmt.Sprintf("it passed under the recorder at %s on run %d of %d again", short(a.commit), i+1, runs)
			return t, nil
		}
	}
	if runs > 0 && past == "" {
		if err := headRun(); err != nil {
			return t, err
		}
		if atHead == endPassed {
			t.Class, t.Why = testimpact.ClassRecorderOnly, fmt.Sprintf("it did not pass under the recorder on %d runs again at %s, and passed under go test -run", runs, short(a.commit))
			return t, nil
		}
	}
	// Red in the map before: inherited, and no landing is blamed.
	if held, known := a.held[id]; known && (held.Skipped || !held.Passed) {
		t.Class, t.Why = testimpact.ClassInherited, "the map before holds it as "+endOf(held)+": it was red before the landings"
		return t, nil
	}
	// The landing that broke it. The search takes the test to be red under
	// go test at the recording's commit, the newest landing's: with
	// -reruns 0 it runs there once now.
	if a.problem != "" {
		return unknown("no landing that broke it can be searched for: "+a.problem, nil)
	}
	if a.runs == 0 && !plainly && past == "" && cannot == "" {
		if err := headRun(); err != nil {
			return t, err
		}
	}
	switch {
	case cannot != "":
		return unknown(cannot, everyCandidate)
	case past != "":
		return unknown(fmt.Sprintf("past the budget of %s, before %s", a.budget, past), everyCandidate)
	case atHead != endFailed:
		return unknown(fmt.Sprintf("go test -run at the recording's commit %s ended as %q, not failed: no landing that broke it can be searched for", short(a.commit), atHead), everyCandidate)
	}
	candidates := a.candidates
	searched := 0
	lo, hi, err := testimpact.FindGuilty(len(candidates), func(place int) (bool, error) {
		if a.spent() {
			return false, errBudget
		}
		searched++
		l := candidates[place]
		dir, err := a.treeAt(l.Commit)
		if err != nil {
			return false, err
		}
		ended, err := again(dir, l.Commit)
		if err != nil {
			return false, err
		}
		t.Reruns = append(t.Reruns, rerunDone{Commit: l.Commit, By: by, Ended: ended})
		return ended == endFailed, nil
	})
	if a.ctx.Err() != nil {
		return t, fail.Wrap(a.ctx.Err(), codeProgram, "run "+id+" again")
	}
	var suspects []string
	for _, l := range candidates[lo : hi+1] {
		suspects = append(suspects, l.Commit)
	}
	switch {
	case errors.Is(err, errBudget):
		return unknown(fmt.Sprintf("past the budget of %s, the landing that broke it is one of %d", a.budget, len(suspects)), suspects)
	case err != nil:
		return unknown("the landing that broke it was not found: "+err.Error(), suspects)
	case a.cut && lo == 0:
		return unknown("it is red at the oldest landing read, and more landed before it than the selections read", suspects)
	}
	guilty := candidates[lo]
	t.Landing, t.PullRequest = guilty.Commit, guilty.PullRequest
	found := "the one landing since every test was last recorded together"
	if len(candidates) > 1 {
		found = fmt.Sprintf("red there and not at the landing before it, by %d runs again at %d landings", searched, len(candidates))
	}
	plan, run, problem := guiltyPlan(guilty, a.module, id, a.passes(id))
	if problem != "" {
		t.Class, t.Why = testimpact.ClassUnknown, fmt.Sprintf("%s (%s) broke it (%s), and what its gate ran cannot be read: %s", guilty.name(), short(guilty.Commit), found, problem)
		return t, nil
	}
	var why string
	t.Class, t.Rules, why = plan.Attribute(id)
	t.Why = fmt.Sprintf("%s (%s) broke it (%s); %s: %s", guilty.name(), short(guilty.Commit), found, run, why)
	return t, nil
}

// guiltyPlan is what the gate's run of the landing that broke a test said
// of it: the merge-queue run's plan of the module, or, for a landing
// without one (an admin merge), the plan its pull request's newest
// pull_request run kept. run names the run; problem says why there is
// none.
func guiltyPlan(l landing, module, id string, passes []string) (plan testimpact.GuiltyPlan, run, problem string) {
	selections, conclusion := l.Selections, l.Conclusion
	if l.Problem != "" {
		pr := l.ByPullRequest
		switch {
		case pr == nil:
			return plan, "", "what the gate selected for it is not known: " + l.Problem
		case pr.Problem != "":
			return plan, "", "what the gate selected for it is not known: " + l.Problem + ", nor its pull request's run: " + pr.Problem
		}
		selections, conclusion = pr.Selections, pr.Conclusion
		run = fmt.Sprintf("no merge-queue run has it (an admin merge), and its pull request's pull_request run %d of %s", pr.Run, short(pr.Head))
	}
	s, planned := selections[module]
	if !planned {
		return plan, "", "no plan of its gate's run is of the module"
	}
	if run == "" {
		run = fmt.Sprintf("its gate's merge-queue run %d", s.Run)
	}
	s = s.of(id, passes)
	if s.Related.Holds(id) {
		return plan, "", run + " picked it and left it to a later run, for its plan was narrowed to the tests related to the change, and what that run did is not known"
	}
	plan.Ran, plan.MetBy = s.selects(id), s.leftByMetBy(id)
	if s.Verdict != nil {
		// verdict names every test that failed in the job's log; one that
		// passed on a run again there (a flake) passed in that run.
		plan.FailedThere = slices.ContainsFunc(s.Verdict.Tests, func(v verdictTest) bool { return v.ID == id && v.Class != classFlake })
	} else {
		// Without a verdict, a run that did not succeed is taken to have
		// failed the tests it ran.
		plan.FailedThere = conclusion != "" && conclusion != "success"
	}
	if lv := s.Levels; lv != nil {
		plan.Effective, plan.Dropped, plan.CombinedBy = lv.Effective, lv.Dropped, lv.CombinedBy
	}
	return plan, run, ""
}

// underRecorder runs a failed test again under the recorder, at the
// recording's commit in the root: this command's record -plan of a plan
// that picks the test alone, one test at a time. It passed where the map it
// wrote holds the test as passed and not skipped.
func (a *attributor) underRecorder(cfg *testimpact.Config, f testimpact.Failure) (string, error) {
	a.recordings++
	plan, err := json.Marshal(testimpact.Plan{Module: a.module, Mode: testimpact.ModePicked, Tests: 1, Picks: []testimpact.Pick{{Package: f.Package, Name: f.Name}}})
	if err != nil {
		return "", fail.Wrap(err, codeRead, "write the plan of "+f.String())
	}
	planFile := filepath.Join(a.scratch, fmt.Sprintf("record-%d.plan.json", a.recordings))
	if err := os.WriteFile(planFile, plan, 0o600); err != nil {
		return "", fail.Wrap(err, codeRead, "write the plan of "+f.String())
	}
	out := filepath.Join(a.scratch, fmt.Sprintf("record-%d.json.gz", a.recordings))
	args := []string{"record", "-root", a.root, "-module", a.module, "-plan", planFile, "-jobs", "1", "-out", out}
	if variant := cfg.VariantName(); variant != "" {
		args = append(args, "-variant", variant)
	}
	if a.configFile != "" {
		args = append(args, "-config", a.configFile)
	}
	_, _ = fmt.Fprintf(a.stdout, "testimpact: %s: %s: at %s: testimpact %s\n", a.module, a.says, short(a.commit), shellLine(args))
	printed, _ := a.w.programs.output(a.ctx, a.root, true, a.self, args...)
	_, _ = a.stdout.Write(printed)
	a.recorded = printed
	if a.ctx.Err() != nil {
		return "", fail.Wrap(a.ctx.Err(), codeProgram, "record "+f.String()+" again")
	}
	m, _ := readMap(out)
	if m == nil {
		return endNotRun, nil
	}
	for _, t := range m.Tests {
		if t.Package != f.Package || t.Name != f.Name {
			continue
		}
		switch {
		case t.Skipped:
			return endNotRun, nil
		case t.Passed:
			return endPassed, nil
		}
		return endFailed, nil
	}
	return endNotRun, nil
}

// treeAt returns the directory of a worktree of the clone at a landing's
// commit, made for that commit once.
func (a *attributor) treeAt(commit string) (string, error) {
	dir, ok := a.worktrees[commit]
	if !ok {
		dir = filepath.Join(a.scratch, short(commit))
		if _, err := a.git.output("worktree", "add", "--detach", dir, commit); err != nil {
			return "", err
		}
		a.worktrees[commit] = dir
	}
	return dir, nil
}

// goTestOf runs a failed test once in its package under the tree at dir, as
// the gate runs it in the pass that cfg is of: go test -count=1 -v, with its
// build tags. It passed where go test ended well and says the test passed, and
// failed where go test did not end well; a run that skipped the test or matched
// none, and a package the tree does not have, did neither.
func (a *attributor) goTestOf(cfg *testimpact.Config, dir, commit string, f testimpact.Failure) (string, error) {
	pkgDir := filepath.Join(dir, filepath.FromSlash(f.Package))
	if !isDir(pkgDir) {
		return endNotRun, nil
	}
	goArgs := []string{"test", "-count=1", "-v"}
	if tags := cfg.Build.Tags; len(tags) > 0 {
		goArgs = append(goArgs, "-tags="+strings.Join(tags, ","))
	}
	goArgs = append(goArgs, "-run", "^"+regexp.QuoteMeta(f.Name)+"$", ".")
	_, _ = fmt.Fprintf(a.stdout, "testimpact: %s: %s: at %s in %s: go %s\n", a.module, a.says, short(commit), f.Package, shellLine(goArgs))
	printed, err := a.w.programs.output(a.ctx, pkgDir, true, "go", goArgs...)
	_, _ = a.stdout.Write(printed)
	if a.ctx.Err() != nil {
		return "", fail.Wrap(a.ctx.Err(), codeProgram, "run "+f.String()+" again")
	}
	if err != nil {
		return endFailed, nil
	}
	// go test -v puts a top-level test's end at the start of its line.
	for line := range strings.Lines(string(printed)) {
		if strings.HasPrefix(line, "--- PASS: "+f.Name+" ") {
			return endPassed, nil
		}
	}
	return endNotRun, nil
}
