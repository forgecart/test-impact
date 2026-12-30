// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// attributeWorld are the programs of attribute's tests: git's worktrees,
// this command's record of one test again, and go test of one test, each
// answered by what the test says it does at each commit. No real go test,
// recording or git runs.
type attributeWorld struct {
	t    *testing.T
	root string
	// head is the commit the root is at: the recording's.
	head  string
	clock *clock.Fake
	// takes is the time each run of a test again takes on the clock.
	takes time.Duration
	// recorder is what each run of a test under the recorder does in turn
	// (rerunPasses or rerunFails), by "<package> <name>".
	recorder map[string][]string
	// recorderSays is what a run of a test under the recorder that fails
	// prints of it, by id, before the count.
	recorderSays map[string]string
	// atHead is what go test -run of a test does at the head, by id; it
	// fails where it is not set. headRuns, where it holds a test, says
	// what each such run does in turn before atHead answers.
	atHead   map[string]string
	headRuns map[string][]string
	// beside is what TestBroken does beside the tests it failed beside, by
	// the commit cut to 12 (goTestBeside); it fails where it is not set.
	beside besideRuns
	// landings are the commits of the landings, oldest first, and redFrom
	// the first of them each test is red at, by id: it passes before it,
	// and at every one where it has none.
	landings []string
	redFrom  map[string]string
	// packages are the package directories each worktree has, but at the
	// landings before the one addedBy names for a package.
	packages []string
	addedBy  map[string]string
	// worktrees are the worktrees made, by directory, each of its commit,
	// and removed the commits of those removed.
	worktrees map[string]string
	removed   []string
	// calls are the programs started: "git <arguments>", "record <commit>
	// <id>" and "go test <commit> <id>", commits cut to 12.
	calls []string
	// cancelOn stops the command when a run of that test again starts.
	cancelOn string
	cancel   context.CancelFunc
}

func (w *attributeWorld) output(ctx context.Context, dir string, _ bool, name string, args ...string) ([]byte, error) {
	refused := fail.New(codeProgram, "refused: "+name+" "+strings.Join(args, " "))
	switch {
	case name == "git" && slices.Equal(args, []string{"rev-parse", "HEAD"}):
		w.calls = append(w.calls, "git rev-parse HEAD")
		return []byte(w.head + "\n"), nil
	case name == "git" && len(args) == 5 && args[0] == "worktree" && args[1] == "add" && args[2] == "--detach":
		path, commit := args[3], args[4]
		w.calls = append(w.calls, "git worktree add "+short(commit))
		if !slices.Contains(w.landings, commit) || dir != w.root {
			w.t.Errorf("a worktree of %s was made from %s, want one of a landing from the root", commit, dir)
			return nil, refused
		}
		for _, pkg := range w.packages {
			if from, ok := w.addedBy[pkg]; ok && slices.Index(w.landings, commit) < slices.Index(w.landings, from) {
				continue
			}
			if err := os.MkdirAll(filepath.Join(path, filepath.FromSlash(pkg)), 0o755); err != nil {
				w.t.Fatalf("make the worktree: %v", err)
			}
		}
		w.worktrees[path] = commit
		return nil, nil
	case name == "git" && len(args) == 4 && args[0] == "worktree" && args[1] == "remove" && args[2] == "--force":
		w.removed = append(w.removed, w.worktrees[args[3]])
		return nil, nil
	case len(args) > 0 && args[0] == "record":
		return w.record(ctx, dir, args)
	case name == "go":
		return w.goTest(ctx, dir, args)
	}
	w.t.Errorf("attribute started %s %q, which the test does not answer", name, args)
	return nil, refused
}

func (w *attributeWorld) record(ctx context.Context, dir string, args []string) ([]byte, error) {
	flag := func(name string) string {
		at := slices.Index(args, name)
		if at < 0 || at+1 >= len(args) {
			w.t.Fatalf("record %q has no %s", args, name)
		}
		return args[at+1]
	}
	if dir != w.root || flag("-root") != w.root || flag("-module") != "e2e" || flag("-jobs") != "1" {
		w.t.Errorf("record %q in %s, want it in the root, of e2e, one test at a time", args, dir)
	}
	var p testimpact.Plan
	if err := json.Unmarshal(mustRead(w.t, flag("-plan")), &p); err != nil || p.Mode != testimpact.ModePicked || len(p.Picks) != 1 {
		w.t.Fatalf("record -plan %+v, %v: want a plan of one picked test", p, err)
	}
	pick := p.Picks[0]
	id := pick.Package + " " + pick.Name
	w.calls = append(w.calls, "record "+short(w.head)+" "+id)
	if id == w.cancelOn {
		w.cancel()
		return nil, ctx.Err()
	}
	w.clock.Advance(w.takes)
	left := w.recorder[id]
	if len(left) == 0 {
		w.t.Errorf("%s ran under the recorder more often than the test says what it does", id)
		return nil, fail.New(codeFailed, "1 of 1 tests failed")
	}
	w.recorder[id] = left[1:]
	passed := left[0] == rerunPasses || left[0] == rerunSkips
	m := testimpact.Build(w.head, "e2e", nil, []testimpact.Recorded{{Test: testimpact.Test{Package: pick.Package, Name: pick.Name, Passed: passed, Skipped: left[0] == rerunSkips}}}, nil)
	var gz bytes.Buffer
	if err := m.Write(&gz); err != nil {
		w.t.Fatalf("write the map: %v", err)
	}
	if err := os.WriteFile(flag("-out"), gz.Bytes(), 0o600); err != nil {
		w.t.Fatalf("write the map: %v", err)
	}
	if !passed {
		return []byte(w.recorderSays[id] + "testimpact: 1 of 1 tests failed\n"), fail.New(codeFailed, "1 of 1 tests failed")
	}
	return nil, nil
}

func (w *attributeWorld) goTest(ctx context.Context, dir string, args []string) ([]byte, error) {
	if len(args) > 3 && args[1] == "-json" {
		return w.goTestBeside(dir, args)
	}
	at := slices.Index(args, "-run")
	if len(args) < 3 || args[0] != "test" || args[1] != "-count=1" || args[2] != "-v" || at < 0 || at+2 != len(args)-1 || args[len(args)-1] != "." {
		w.t.Errorf("attribute ran go %q, which is no run of one test in its package", args)
		return nil, fail.New(codeProgram, "refused")
	}
	commit, base := w.head, w.root
	for path, c := range w.worktrees {
		if strings.HasPrefix(dir, path+string(filepath.Separator)) {
			commit, base = c, path
		}
	}
	rel, err := filepath.Rel(base, dir)
	if err != nil || strings.HasPrefix(rel, "..") {
		w.t.Errorf("go test ran in %s, under neither the root nor a worktree", dir)
	}
	pkg := filepath.ToSlash(rel)
	test := strings.TrimSuffix(strings.TrimPrefix(args[at+1], "^"), "$")
	id := pkg + " " + test
	w.calls = append(w.calls, "go test "+short(commit)+" "+id)
	if id == w.cancelOn {
		w.cancel()
		return nil, ctx.Err()
	}
	w.clock.Advance(w.takes)
	outcome := rerunFails
	if commit == w.head {
		if got, ok := w.atHead[id]; ok {
			outcome = got
		}
		if runs := w.headRuns[id]; len(runs) > 0 {
			outcome, w.headRuns[id] = runs[0], runs[1:]
		}
	} else if from := w.redFrom[id]; from == "" || slices.Index(w.landings, commit) < slices.Index(w.landings, from) {
		outcome = rerunPasses
	}
	ran := "=== RUN   " + test + "\n"
	switch outcome {
	case rerunPasses:
		return []byte(ran + "--- PASS: " + test + " (0.00s)\nPASS\nok  \t" + fixturePrefix + pkg + "\t0.010s\n"), nil
	case rerunSkips:
		return []byte(ran + "--- SKIP: " + test + " (0.00s)\nPASS\nok  \t" + fixturePrefix + pkg + "\t0.010s\n"), nil
	}
	return []byte(ran + "--- FAIL: " + test + " (0.00s)\nFAIL\nFAIL\t" + fixturePrefix + pkg + "\t0.010s\n"), fail.New(codeProgram, "go: exit status 1")
}

func (w *attributeWorld) stream(_ context.Context, _ string, _, _ io.Writer, name string, args ...string) error {
	w.t.Errorf("attribute streamed %s %q, which the test does not answer", name, args)
	return fail.New(codeProgram, "refused")
}

func (w *attributeWorld) blob(_ context.Context, _, rev, file string) ([]byte, error) {
	w.t.Errorf("attribute asked git for %s:%s, which the test does not answer", rev, file)
	return nil, fail.New(codeGit, "refused")
}

// probes are the runs of a test at the landings' commits: those of the
// search for the landing that broke it.
func (w *attributeWorld) probes() []string {
	var probes []string
	for _, call := range w.calls {
		if strings.HasPrefix(call, "go test ") && !strings.HasPrefix(call, "go test "+short(w.head)+" ") {
			probes = append(probes, call)
		}
	}
	return probes
}

// broken is the failed test of the fixtures, in the package e2e/a.
const broken = "e2e/a TestBroken"

// mapBeforeCommit is the commit of the map before the recording: every
// test was last recorded together at it.
var mapBeforeCommit = strings.Repeat("f", 40)

// landingCommit is the commit of the landing at place i, oldest first.
func landingCommit(i int) string {
	return strings.Repeat(fmt.Sprintf("%x", i+1), 40)
}

// narrowEffective are the levels the fixtures' gate plans were judged at:
// sometimes and stale narrower than their widest.
func narrowEffective() map[testimpact.RuleID]string {
	effective := widestLevels()
	effective[testimpact.RuleSometimes] = "function"
	effective[testimpact.RuleStale] = "came"
	return effective
}

// attributionRun is the inputs of attribute for a recording of every test
// of e2e at the newest of n landings since the map before, in which the
// fixture's failed tests failed. Each landing's gate run is the merge
// queue's, green, and its plan was judged at narrowEffective, picked none
// of e2e's tests and left none out by its levels.
type attributionRun struct {
	t      *testing.T
	w      *attributeWorld
	config string
	plan   recordingPlan
	done   recordedTests
	before *testimpact.Map
	read   selectionsRead
	// stdout is what the command last printed.
	stdout string
}

func newAttributionRun(t *testing.T, n int, failed ...string) *attributionRun {
	t.Helper()
	if len(failed) == 0 {
		failed = []string{broken}
	}
	r := &attributionRun{t: t, config: shadowConfig(t, shadowTwoRules)}
	r.w = &attributeWorld{
		t: t, root: t.TempDir(), clock: clock.NewFake(theDay), recorder: map[string][]string{}, atHead: map[string]string{},
		redFrom: map[string]string{}, packages: []string{"e2e/a"}, worktrees: map[string]string{},
	}
	if err := os.MkdirAll(filepath.Join(r.w.root, "e2e", "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	var recorded []testimpact.Recorded
	for _, id := range append([]string{"e2e/a TestPasses"}, failed...) {
		pkg, name, _ := strings.Cut(id, " ")
		recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true}})
	}
	r.before = testimpact.Build(mapBeforeCommit, "e2e", nil, recorded, nil)
	for i := range n {
		commit := landingCommit(i)
		r.w.landings = append(r.w.landings, commit)
		r.read.Landings = append(r.read.Landings, landing{Commit: commit, PullRequest: 101 + i, Runs: []int64{int64(i + 1)}, Conclusion: "success", Selections: map[string]gateSelection{"e2e": {
			Run: int64(i + 1), Mode: testimpact.ModePicked, MapCommit: mapBeforeCommit, Tests: len(recorded),
			Levels: &gateLevels{Effective: narrowEffective()},
		}}})
	}
	r.w.head = r.w.landings[n-1]
	r.read.Head, r.read.After = r.w.head, map[string]int{"e2e": n}
	r.plan = recordingPlan{
		Plan:       testimpact.Plan{Module: "e2e", MapCommit: mapBeforeCommit, Mode: testimpact.ModeFull, Full: []string{everyTest}, Tests: len(recorded)},
		afterMerge: afterMerge{Since: mapBeforeCommit},
	}
	r.done = recordedTests{Commit: r.w.head, Failed: failed}
	for _, t := range recorded {
		r.done.Recorded = append(r.done.Recorded, t.ID())
	}
	return r
}

// selection returns the gate's selection of e2e of the landing at place i,
// for a change to it.
func (r *attributionRun) selection(i int) *gateSelection {
	s := r.read.Landings[i].Selections["e2e"]
	return &s
}

// set puts a selection back as the landing at place i's.
func (r *attributionRun) set(i int, s *gateSelection) {
	r.read.Landings[i].Selections["e2e"] = *s
}

// files writes the inputs beside each other and returns the arguments of
// attribute for them, -out first.
func (r *attributionRun) files() []string {
	r.t.Helper()
	dir := r.t.TempDir()
	write := func(name string, v any) string {
		data, err := json.Marshal(v)
		if err != nil {
			r.t.Fatalf("write %s: %v", name, err)
		}
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, data, 0o600); err != nil {
			r.t.Fatalf("write %s: %v", name, err)
		}
		return file
	}
	var gz bytes.Buffer
	if err := r.before.Write(&gz); err != nil {
		r.t.Fatalf("write the map before: %v", err)
	}
	before := filepath.Join(dir, "before.json.gz")
	if err := os.WriteFile(before, gz.Bytes(), 0o600); err != nil {
		r.t.Fatalf("write the map before: %v", err)
	}
	return []string{
		"-out", filepath.Join(dir, "e2e.attribution.json"), "-root", r.w.root, "-config", r.config, "-module", "e2e",
		"-plan", write("plan.json", r.plan), "-recorded", write("recorded.json", r.done), "-selections", write("selections.json", r.read), "-map-before", before,
	}
}

// attribute runs the command on the fixture's inputs, with the arguments
// given after them, and reads what it wrote.
func (r *attributionRun) attribute(args ...string) (attributionFile, error) {
	r.t.Helper()
	files := r.files()
	out := files[1]
	var stdout bytes.Buffer
	w := world{getenv: func(string) string { return "" }, programs: r.w, clock: r.w.clock}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.w.cancel = cancel
	err := command(ctx, append(append([]string{"attribute"}, files...), args...), w, &stdout, io.Discard)
	r.stdout = stdout.String()
	var a attributionFile
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal(mustRead(r.t, out), &a); err != nil {
		r.t.Fatalf("read the attribution: %v", err)
	}
	return a, nil
}

// one runs attribute and returns what it said of the one failed test.
func (r *attributionRun) one(args ...string) attributed {
	r.t.Helper()
	a, err := r.attribute(args...)
	if err != nil {
		r.t.Fatalf("attribute: %v\n%s", err, r.stdout)
	}
	if len(a.Tests) != 1 {
		r.t.Fatalf("attributed %+v, want one test", a.Tests)
	}
	return a.Tests[0]
}

// One fixture for each class but that of metBy (passes_test.go), each checked in
// its order: a
// run again under the recorder that passes is a flake; one that does not
// while go test -run passes fails under the recorder alone; a test the map
// before holds as failed is inherited; and the landing that broke it,
// found by a run at the landing before it, says the rest by its gate run.
func TestAttributeGivesEachClassItsFixture(t *testing.T) {
	t.Parallel()
	head := landingCommit(1)
	atHead := func(by, ended string) rerunDone { return rerunDone{Commit: head, By: by, Ended: ended} }
	// The runs of a test that failed again at the head: under the recorder,
	// under go test, then at the landing before the head, where it passed.
	searched := []rerunDone{atHead(byRecorder, endFailed), atHead(byGoTest, endFailed), {Commit: landingCommit(0), By: byGoTest, Ended: endPassed}}
	brokenByTheHead := func(r *attributionRun) {
		r.w.recorder[broken] = []string{rerunFails}
		r.w.redFrom[broken] = head
	}
	cases := []struct {
		class  testimpact.FailureClass
		change func(r *attributionRun)
		args   []string
		want   attributed
		why    string
	}{
		{
			class:  testimpact.ClassFlake,
			change: func(r *attributionRun) { r.w.recorder[broken] = []string{rerunFails, rerunPasses} },
			args:   []string{"-reruns", "2"},
			want:   attributed{Reruns: []rerunDone{atHead(byRecorder, endFailed), atHead(byRecorder, endPassed)}},
			why:    "it passed under the recorder at " + short(head) + " on run 2 of 2 again",
		},
		{
			class: testimpact.ClassRecorderOnly,
			change: func(r *attributionRun) {
				r.w.recorder[broken] = []string{rerunFails}
				r.w.atHead[broken] = rerunPasses
			},
			want: attributed{Reruns: []rerunDone{atHead(byRecorder, endFailed), atHead(byGoTest, endPassed)}},
			why:  "and passed under go test -run",
		},
		{
			class: testimpact.ClassInherited,
			change: func(r *attributionRun) {
				brokenByTheHead(r)
				r.before = testimpact.Build(mapBeforeCommit, "e2e", nil, []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/a", Name: "TestBroken"}}}, nil)
			},
			want: attributed{Reruns: []rerunDone{atHead(byRecorder, endFailed), atHead(byGoTest, endFailed)}},
			why:  "the map before holds it as failed: it was red before the landings",
		},
		{
			class: testimpact.ClassLandedRed,
			change: func(r *attributionRun) {
				brokenByTheHead(r)
				s := r.selection(1)
				s.Picks = []string{broken}
				s.Verdict = &verdictFile{Format: verdictFormat, Module: "e2e", MapCommit: mapBeforeCommit, Tests: []verdictTest{{ID: broken, Class: classOwn, Picked: true, Reruns: 1}}}
				r.set(1, s)
			},
			want: attributed{Landing: head, PullRequest: 102, Reruns: searched},
			why:  "#102 (" + short(head) + ") broke it (red there and not at the landing before it, by 1 runs again at 2 landings); its gate's merge-queue run 2: its gate ran it and it failed there",
		},
		{
			class: testimpact.ClassUnknown,
			change: func(r *attributionRun) {
				brokenByTheHead(r)
				r.read.Landings[1].Problem, r.read.Landings[1].Selections = "no merge-queue run of the gate has the commit as its head", nil
			},
			want: attributed{Landing: head, PullRequest: 102, Reruns: searched},
			why:  "and what its gate ran cannot be read: what the gate selected for it is not known: no merge-queue run of the gate has the commit as its head",
		},
		{
			class: testimpact.ClassUnknown,
			change: func(r *attributionRun) {
				brokenByTheHead(r)
				s := r.selection(1)
				s.Related = &testimpact.RelatedLeft{Services: []string{"a"}, LeftOut: []string{broken}}
				r.set(1, s)
			},
			want: attributed{Landing: head, PullRequest: 102, Reruns: searched},
			why:  "picked it and left it to a later run, for its plan was narrowed to the tests related to the change, and what that run did is not known",
		},
		{
			class: testimpact.ClassNarrowingMiss,
			change: func(r *attributionRun) {
				brokenByTheHead(r)
				s := r.selection(1)
				s.Levels.Dropped = map[string][]string{"sometimes": {broken}}
				r.set(1, s)
			},
			want: attributed{Landing: head, PullRequest: 102, Rules: []testimpact.RuleID{testimpact.RuleSometimes}, Reruns: searched},
			why:  "its gate's plan left it out, and the wider level of sometimes picks it",
		},
		{
			class:  testimpact.ClassRuleGap,
			change: brokenByTheHead,
			want:   attributed{Landing: head, PullRequest: 102, Rules: []testimpact.RuleID{testimpact.RuleSometimes, testimpact.RuleStale}, Reruns: searched},
			why:    "even the widest levels do not pick it; the plan was judged narrower than the widest at sometimes, stale",
		},
	}
	for _, c := range cases {
		t.Run(string(c.class), func(t *testing.T) {
			t.Parallel()
			r := newAttributionRun(t, 2)
			c.change(r)
			got := r.one(c.args...)
			c.want.ID, c.want.Class = broken, c.class
			why := got.Why
			got.Why = ""
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("attributed\n%+v\nwant\n%+v", got, c.want)
			}
			if !strings.Contains(why, c.why) {
				t.Errorf("why = %q, want it to say %q", why, c.why)
			}
			if line := "testimpact: e2e: attribute: " + strings.ToUpper(string(c.class)) + " " + broken + ": "; !strings.Contains(r.stdout, line) {
				t.Errorf("attribute printed\n%s\nwant the line %q", r.stdout, line)
			}
			// Every worktree made is removed.
			if made := len(r.w.worktrees); made != len(r.w.removed) || (c.want.Landing == "") != (made == 0) {
				t.Errorf("%d worktrees made, %d removed; want one only for a search, and each removed", made, len(r.w.removed))
			}
		})
	}
}

// A test its own gate picked and that failed there is still a flake when a
// run of it again passes: the flake is checked for first, and no landing
// is searched for.
func TestATestThatFailedInItsOwnGateAndPassesAgainIsAFlake(t *testing.T) {
	t.Parallel()
	r := newAttributionRun(t, 2)
	r.w.recorder[broken] = []string{rerunPasses}
	r.w.redFrom[broken] = landingCommit(1)
	s := r.selection(1)
	s.Picks = []string{broken}
	s.Verdict = &verdictFile{Format: verdictFormat, Module: "e2e", MapCommit: mapBeforeCommit, Tests: []verdictTest{{ID: broken, Class: classOwn, Picked: true, Reruns: 1}}}
	r.set(1, s)
	got := r.one()
	if got.Class != testimpact.ClassFlake || got.Landing != "" || len(got.Reruns) != 1 {
		t.Errorf("attributed %+v, want a flake after one run again, with no landing", got)
	}
	if want := []string{"git rev-parse HEAD", "record " + short(r.w.head) + " " + broken}; !slices.Equal(r.w.calls, want) {
		t.Errorf("the programs started = %q, want %q: no run at a landing", r.w.calls, want)
	}
}

// A run again under the recorder that skips the test is no pass, and a
// landing whose tree has not the test's package yet is not red: the test
// is run there not at all.
func TestASkipIsNoPassAndALandingBeforeTheTestsPackageIsNotRed(t *testing.T) {
	t.Parallel()
	const added = "e2e/b TestNew"
	r := newAttributionRun(t, 14, added)
	if err := os.MkdirAll(filepath.Join(r.w.root, "e2e", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.w.packages = []string{"e2e/a", "e2e/b"}
	r.w.addedBy = map[string]string{"e2e/b": landingCommit(5)}
	r.w.recorder[added] = []string{rerunSkips}
	r.w.redFrom[added] = landingCommit(5)
	got := r.one()
	if got.Class != testimpact.ClassRuleGap || got.Landing != landingCommit(5) || got.Reruns[0] != (rerunDone{Commit: r.w.head, By: byRecorder, Ended: endNotRun}) {
		t.Errorf("attributed %+v, want a rule gap of landing 5, its skip under the recorder not run", got)
	}
	notRun := 0
	for _, done := range got.Reruns[2:] {
		if slices.Index(r.w.landings, done.Commit) < 5 {
			notRun++
			if done.Ended != endNotRun {
				t.Errorf("the run at %s ended %q, want not run: the package is not there", short(done.Commit), done.Ended)
			}
		}
	}
	for _, probe := range r.w.probes() {
		commit := strings.Fields(probe)[2]
		if slices.IndexFunc(r.w.landings, func(c string) bool { return short(c) == commit }) < 5 {
			t.Errorf("go test ran at %s, before the package came", commit)
		}
	}
	if notRun == 0 {
		t.Errorf("the runs again %+v, want one at a landing before the package came", got.Reruns)
	}
}

// Bisecting among 14 landings finds the one that broke the test, wherever
// it lies, in at most 4 runs at the landings' commits, each in a worktree
// of its own that is removed after.
func TestBisectingFourteenLandingsFindsTheGuiltyOneInFourRuns(t *testing.T) {
	t.Parallel()
	for guilty := range 14 {
		t.Run(fmt.Sprintf("landing %d", guilty), func(t *testing.T) {
			t.Parallel()
			r := newAttributionRun(t, 14)
			r.w.recorder[broken] = []string{rerunFails}
			r.w.redFrom[broken] = landingCommit(guilty)
			s := r.selection(guilty)
			s.Levels.Dropped = map[string][]string{"stale": {broken}}
			r.set(guilty, s)
			got := r.one()
			if got.Class != testimpact.ClassNarrowingMiss || got.Landing != landingCommit(guilty) || !slices.Equal(got.Rules, []testimpact.RuleID{testimpact.RuleStale}) {
				t.Errorf("attributed %+v, want a narrowing miss of stale by landing %d", got, guilty)
			}
			probes := r.w.probes()
			if len(probes) > 4 || len(probes) == 0 {
				t.Errorf("%d runs at the landings (%q), want 1 to 4 among 14", len(probes), probes)
			}
			if done := len(got.Reruns) - 2; done != len(probes) {
				t.Errorf("the attribution names %d runs at the landings, the programs %d", done, len(probes))
			}
			if len(r.w.worktrees) != len(probes) || len(r.w.removed) != len(probes) {
				t.Errorf("%d worktrees made, %d removed, want one for each run, each removed", len(r.w.worktrees), len(r.w.removed))
			}
		})
	}
}

// Past -budget the class is unknown, and the landings still in question
// are its suspects; a recording before older than the landings read, a
// landing red at the oldest read, is unknown too.
func TestAttributeIsUnknownPastItsBudget(t *testing.T) {
	t.Parallel()
	r := newAttributionRun(t, 14)
	r.w.takes = 10 * time.Minute
	r.w.recorder[broken] = []string{rerunFails}
	r.w.redFrom[broken] = landingCommit(13)
	got := r.one("-budget", "25m")
	var want []string
	for i := 7; i < 14; i++ {
		want = append(want, landingCommit(i))
	}
	if got.Class != testimpact.ClassUnknown || got.Landing != "" || !slices.Equal(got.Suspects, want) || len(got.Reruns) != 3 || !strings.Contains(got.Why, "past the budget of 25m0s") {
		t.Errorf("attributed %+v, want unknown after 3 runs, the 7 landings left its suspects", got)
	}
	// Past the budget before the first run: every landing is a suspect.
	r = newAttributionRun(t, 2)
	r.w.takes = time.Hour
	r.w.recorder[broken] = []string{rerunFails}
	if got := r.one("-budget", "1h", "-reruns", "2"); got.Class != testimpact.ClassUnknown || len(got.Suspects) != 2 || len(got.Reruns) != 1 {
		t.Errorf("attributed %+v, want unknown after one run, both landings suspects", got)
	}
	// More landed than the selections read, and the test is red at the
	// oldest read.
	r = newAttributionRun(t, 3)
	r.read.Cut = []string{"e2e"}
	r.w.recorder[broken] = []string{rerunFails}
	r.w.redFrom[broken] = landingCommit(0)
	if got := r.one(); got.Class != testimpact.ClassUnknown || !slices.Equal(got.Suspects, []string{landingCommit(0)}) || !strings.Contains(got.Why, "more landed before it than the selections read") {
		t.Errorf("attributed %+v, want unknown, the oldest landing read its suspect", got)
	}
}

// attribute fails only for inputs it cannot read or that do not fit, and a
// command stopped mid-run, which writes no file; a recording that is not
// of every test, and selections it cannot hold the failures against, still
// write the file.
func TestAttributeJudgesItsInputs(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		change func(r *attributionRun)
		args   []string
		err    fail.Code
		// class and why, where err is not set, are what is said of the one
		// failed test; problem what is said of the file.
		class   testimpact.FailureClass
		why     string
		problem string
	}{
		{name: "-reruns below 0", args: []string{"-reruns", "-1"}, err: entry.CodeUsage},
		{name: "a budget of 0", args: []string{"-budget", "0s"}, err: entry.CodeUsage},
		{name: "a map before of another commit than the plan's", change: func(r *attributionRun) { r.before.Commit = sideCommit }, err: entry.CodeUsage},
		{name: "a root at another commit than the recording", change: func(r *attributionRun) { r.done.Commit = sideCommit }, err: entry.CodeUsage},
		{name: "a stopped command", change: func(r *attributionRun) { r.w.cancelOn = broken }, err: codeProgram},
		{
			name:    "a recording that is not of every test",
			change:  func(r *attributionRun) { r.plan.Since = "" },
			problem: "the recording is not of every test (plan -every): its failed tests are not attributed",
		},
		{
			name: "selections of another commit",
			change: func(r *attributionRun) {
				r.w.recorder[broken] = []string{rerunFails}
				r.read.Head = sideCommit
			},
			class: testimpact.ClassUnknown,
			why:   "no landing that broke it can be searched for: the selections are of " + short(sideCommit),
		},
		{
			name: "a module the selections hold no map before of",
			change: func(r *attributionRun) {
				r.w.recorder[broken] = []string{rerunFails}
				r.read.After = map[string]int{}
			},
			class: testimpact.ClassUnknown,
			why:   "the module had no map before this recording",
		},
		{
			name: "a test that skips itself at the recording's commit",
			change: func(r *attributionRun) {
				r.w.recorder[broken] = []string{rerunSkips}
				r.w.atHead[broken] = rerunSkips
				r.w.redFrom[broken] = landingCommit(1)
			},
			class: testimpact.ClassUnknown,
			why:   "go test -run at the recording's commit " + short(landingCommit(1)) + " ended as \"not run\", not failed",
		},
		{
			name: "-reruns 0 and a test that passes at the recording's commit",
			change: func(r *attributionRun) {
				r.w.atHead[broken] = rerunPasses
				r.w.redFrom[broken] = landingCommit(1)
			},
			args:  []string{"-reruns", "0"},
			class: testimpact.ClassUnknown,
			why:   "ended as \"passed\", not failed",
		},
		{
			name: "a gate whose verdict calls the test a flake passed it",
			change: func(r *attributionRun) {
				r.w.recorder[broken] = []string{rerunFails}
				r.w.redFrom[broken] = landingCommit(1)
				s := r.selection(1)
				s.Picks = []string{broken}
				s.Verdict = &verdictFile{Format: verdictFormat, Module: "e2e", MapCommit: mapBeforeCommit, Tests: []verdictTest{{ID: broken, Class: classFlake, Picked: true, Reruns: 1}}}
				r.set(1, s)
			},
			class: testimpact.ClassUnknown,
			why:   "its gate ran it and it passed there",
		},
		{
			name: "a gate whose verdict does not judge the test failed it",
			change: func(r *attributionRun) {
				r.w.recorder[broken] = []string{rerunFails}
				r.w.redFrom[broken] = landingCommit(1)
				s := r.selection(1)
				s.Picks = []string{broken}
				s.Verdict = &verdictFile{Format: verdictFormat, Module: "e2e", MapCommit: mapBeforeCommit, Tests: []verdictTest{{ID: broken, Class: classUnjudged, Picked: true}}}
				r.set(1, s)
			},
			class: testimpact.ClassLandedRed,
			why:   "its gate ran it and it failed there",
		},
		{
			name: "past the budget, a test red in the map before is still inherited",
			change: func(r *attributionRun) {
				r.w.takes = time.Hour
				r.w.recorder[broken] = []string{rerunFails}
				r.before = testimpact.Build(mapBeforeCommit, "e2e", nil, []testimpact.Recorded{{Test: testimpact.Test{Package: "e2e/a", Name: "TestBroken"}}}, nil)
			},
			args:  []string{"-budget", "1h", "-reruns", "2"},
			class: testimpact.ClassInherited,
			why:   "the map before holds it as failed",
		},
		{
			name:   "-reruns 0 runs nothing again",
			change: func(r *attributionRun) { r.w.redFrom[broken] = landingCommit(1) },
			args:   []string{"-reruns", "0"},
			class:  testimpact.ClassRuleGap,
			why:    "#102",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newAttributionRun(t, 2)
			if c.change != nil {
				c.change(r)
			}
			a, err := r.attribute(c.args...)
			if c.err != "" {
				if !fail.Has(err, c.err) {
					t.Errorf("attribute: %v, want %s", err, c.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("attribute: %v\n%s", err, r.stdout)
			}
			if a.Problem != c.problem {
				t.Errorf("problem = %q, want %q", a.Problem, c.problem)
			}
			if c.class == "" {
				if len(a.Tests) != 0 {
					t.Errorf("attributed %+v, want none", a.Tests)
				}
				return
			}
			if len(a.Tests) != 1 || a.Tests[0].Class != c.class || !strings.Contains(a.Tests[0].Why, c.why) {
				t.Errorf("attributed %+v, want %s saying %q", a.Tests, c.class, c.why)
			}
		})
	}
	// Without a failed test: an empty attribution, and git is not asked.
	r := newAttributionRun(t, 2)
	r.done.Failed = nil
	if a, err := r.attribute(); err != nil || len(a.Tests) != 0 || a.Format != attributionFormat || a.Commit != r.w.head || len(r.w.calls) != 0 {
		t.Errorf("a green recording: %+v, %v, programs %q; want an empty attribution and nothing run", a, err, r.w.calls)
	}
}

// A test red in the map before, at a later landing whose gate did not pick
// it, is inherited, and blamed on no landing; backstop -attribution prints
// "inherited" beside its MISS, and prints as without it otherwise: the
// verdict and the exit status do not change. An attribution it cannot read
// is said so, and changes nothing.
func TestAnInheritedFailureIsPrintedBesideItsMiss(t *testing.T) {
	t.Parallel()
	r := newAttributionRun(t, 2)
	r.w.recorder[broken] = []string{rerunFails}
	r.before = testimpact.Build(mapBeforeCommit, "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestPasses", Passed: true}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestBroken"}},
	}, nil)
	files := r.files()
	var stdout bytes.Buffer
	w := world{getenv: func(string) string { return "" }, programs: r.w, clock: r.w.clock}
	if err := command(context.Background(), append([]string{"attribute"}, files...), w, &stdout, io.Discard); err != nil {
		t.Fatalf("attribute: %v\n%s", err, stdout.String())
	}
	attribution := files[1]
	var a attributionFile
	if err := json.Unmarshal(mustRead(t, attribution), &a); err != nil || len(a.Tests) != 1 || a.Tests[0].Class != testimpact.ClassInherited || a.Tests[0].Landing != "" {
		t.Fatalf("attributed %+v, %v; want %s inherited, blamed on no landing", a.Tests, err, broken)
	}
	if probes := r.w.probes(); len(probes) != 0 {
		t.Errorf("runs at the landings %q, want none for an inherited failure", probes)
	}
	at := func(flag string) string { return files[slices.Index(files, flag)+1] }
	tests := filepath.Join(t.TempDir(), "tests.json")
	if err := os.WriteFile(tests, []byte(`{"e2e/a": ["TestPasses", "TestBroken"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	backstopOf := func(more ...string) (string, string, error) {
		t.Helper()
		summary := filepath.Join(t.TempDir(), "summary.md")
		args := append([]string{"backstop", "-root", r.w.root, "-config", r.config, "-plan", at("-plan"), "-recorded", at("-recorded"), "-tests", tests, "-selections", at("-selections"), "-summary", summary}, more...)
		var stdout bytes.Buffer
		err := command(context.Background(), args, w, &stdout, io.Discard)
		text, _ := os.ReadFile(summary)
		return stdout.String(), string(text), err
	}
	without, summaryWithout, errWithout := backstopOf()
	with, summaryWith, errWith := backstopOf("-attribution", attribution)
	if !fail.Has(errWithout, codeFailed) || !fail.Has(errWith, codeFailed) || errWith.Error() != errWithout.Error() {
		t.Errorf("backstop: %v without the attribution, %v with it; want the same MISS and %s", errWithout, errWith, codeFailed)
	}
	miss := "::error title=Missed by the selection::MISS (inherited) e2e: " + broken + " failed after the merge"
	if !strings.Contains(with, miss) || !strings.Contains(summaryWith, "- MISS (inherited) `"+broken+"`: failed after the merge") {
		t.Errorf("backstop -attribution printed\n%s\n%s\nwant %q beside the MISS", with, summaryWith, miss)
	}
	if got := strings.ReplaceAll(with, " (inherited)", ""); got != without {
		t.Errorf("backstop -attribution printed\n%s\nwant, but for the class,\n%s", with, without)
	}
	if got := strings.ReplaceAll(summaryWith, " (inherited)", ""); got != summaryWithout {
		t.Errorf("the summary with the attribution\n%s\nwant, but for the class,\n%s", summaryWith, summaryWithout)
	}
	// An attribution of another recording, or none at all: said so, and
	// nothing else changes.
	other := filepath.Join(t.TempDir(), "other.json")
	a.Commit = sideCommit
	data, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, data, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{other, filepath.Join(t.TempDir(), "none.json")} {
		printed, _, err := backstopOf("-attribution", file)
		lines := strings.SplitAfter(printed, "\n")
		said := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "backstop: the attribution was not read (") })
		if said < 0 || errWithout == nil || err == nil || err.Error() != errWithout.Error() {
			t.Errorf("backstop -attribution %s: %v, printed\n%s\nwant it said, and the same MISS", filepath.Base(file), err, printed)
			continue
		}
		if got := strings.Join(slices.Delete(lines, said, said+1), ""); got != without {
			t.Errorf("backstop -attribution %s printed\n%s\nwant, but for the line that says so,\n%s", filepath.Base(file), printed, without)
		}
	}
}

// An admin merge has no merge-queue run: selections -pull-request-runs
// reads its pull request's newest pull_request run, by the pull request's
// head commit, and attribute judges the landing by it. backstop still
// judges by merge-queue runs alone.
func TestAnAdminMergedLandingIsJudgedByItsPullRequestsRun(t *testing.T) {
	t.Parallel()
	const prHead = "4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d4d"
	const failing = "e2e/cart TestACartIsKeptAcrossSessions"
	zipOf := func(files map[string]any) []byte {
		var archive bytes.Buffer
		zipped := zip.NewWriter(&archive)
		for _, name := range []string{"e2e.plan.json", "e2e.verdict.json"} {
			v, ok := files[name]
			if !ok {
				continue
			}
			data, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			file, err := zipped.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := file.Write(data); err != nil {
				t.Fatal(err)
			}
		}
		if err := zipped.Close(); err != nil {
			t.Fatal(err)
		}
		return archive.Bytes()
	}
	var queued bytes.Buffer
	zipped := zip.NewWriter(&queued)
	file, _ := zipped.Create("e2e.plan.json")
	_, _ = file.Write(recordedFile(t, "e2e.plan.json"))
	_ = zipped.Close()
	ofThePullRequest := zipOf(map[string]any{
		"e2e.plan.json": testimpact.Plan{Module: "e2e", MapCommit: landedBefore, Mode: testimpact.ModePicked, Tests: 240, Picks: []testimpact.Pick{{Package: "e2e/cart", Name: "TestACartIsKeptAcrossSessions"}}},
		"e2e.verdict.json": verdictFile{Format: verdictFormat, Module: "e2e", MapCommit: landedBefore, Tests: []verdictTest{{ID: failing, Class: classOwn, Picked: true, Reruns: 1}},
			Counts: verdictCounts{Own: 1}},
	})
	pullRequestRuns := `{"workflow_runs": [
		{"id": 9000000002, "path": ".github/workflows/ci.yml", "event": "pull_request", "conclusion": "success", "head_sha": "` + prHead + `", "repository": {"full_name": "owner/repo"}},
		{"id": 9000000003, "path": ".github/workflows/ci.yml", "event": "pull_request", "conclusion": "failure", "head_sha": "` + prHead + `", "repository": {"full_name": "owner/repo"}},
		{"id": 9000000004, "path": ".github/workflows/other.yml", "event": "pull_request", "conclusion": "success", "head_sha": "` + prHead + `", "repository": {"full_name": "owner/repo"}}
	]}`
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+"?"+r.URL.RawQuery)
		q := r.URL.Query()
		switch r.URL.Path {
		case "/repos/owner/repo/actions/runs":
			switch {
			case q.Get("event") == "merge_group" && q.Get("head_sha") == landedFirst:
				_, _ = w.Write(recordedFile(t, "runs.json"))
			case q.Get("event") == "pull_request" && q.Get("head_sha") == prHead:
				_, _ = io.WriteString(w, pullRequestRuns)
			default:
				_, _ = io.WriteString(w, `{"total_count": 0, "workflow_runs": []}`)
			}
		case "/repos/owner/repo/pulls/23":
			_, _ = io.WriteString(w, `{"number": 23, "head": {"sha": "`+prHead+`"}}`)
		case "/repos/owner/repo/actions/runs/" + runOfFirst + "/artifacts":
			_, _ = w.Write(recordedFile(t, "artifacts.json"))
		case "/repos/owner/repo/actions/runs/9000000003/artifacts":
			_, _ = io.WriteString(w, `{"artifacts": [{"id": 9100000003, "name": "test-impact-selection-e2e-e2e-1", "expired": false, "created_at": "2000-01-01T14:00:00Z"}]}`)
		case "/repos/owner/repo/actions/artifacts/" + artifactOfFirst + "/zip":
			_, _ = w.Write(queued.Bytes())
		case "/repos/owner/repo/actions/artifacts/9100000003/zip":
			_, _ = w.Write(ofThePullRequest)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	c := newClone(t)
	c.log = trunkLog
	dir := t.TempDir()
	planOfEveryTest(t, dir, recordingPlan{Plan: testimpact.Plan{Module: "e2e", Tests: 240}, afterMerge: afterMerge{Since: landedBefore}})
	selectionsFile := filepath.Join(dir, "selections.json")
	var printed bytes.Buffer
	if err := c.withGitHub(&printed, "selections", "-root", c.root, "-repo", "owner/repo", "-api", server.URL, "-dir", dir, "-pull-request-runs", "-out", selectionsFile); err != nil {
		t.Fatalf("selections: %v", err)
	}
	var read selectionsRead
	if err := json.Unmarshal(mustRead(t, selectionsFile), &read); err != nil || len(read.Landings) != 2 {
		t.Fatalf("read the selections: %v, %+v", err, read.Landings)
	}
	admin := read.Landings[1]
	pr := admin.ByPullRequest
	if admin.Problem != "no merge-queue run of the gate has the commit as its head" || admin.Selections != nil || pr == nil {
		t.Fatalf("the landing of #23 = %+v, want it still without a merge-queue run, and its pull request's run read", admin)
	}
	if pr.Head != prHead || pr.Run != 9000000003 || pr.Conclusion != "failure" || pr.Problem != "" || !slices.Equal(pr.Selections["e2e"].Picks, []string{failing}) || pr.Selections["e2e"].Verdict == nil {
		t.Errorf("its pull request's run = %+v, want the newest of the gate's, 9000000003, with its plan and verdict", pr)
	}
	if read.Landings[0].ByPullRequest != nil {
		t.Errorf("the landing of #22, which the merge queue ran, = %+v, want no pull request's run", read.Landings[0])
	}
	if slices.ContainsFunc(asked, func(a string) bool { return strings.Contains(a, "9000000002/") || strings.Contains(a, "9000000004/") }) {
		t.Errorf("GitHub was asked %q, want nothing of an older run or another workflow's", asked)
	}
	if want := "testimpact: selections: #23 (" + short(landedHead) + "): the gate's pull_request run 9000000003 of its head " + short(prHead) + " kept the plans of 1 modules, which attribute judges it by\n"; !strings.Contains(printed.String(), want) {
		t.Errorf("selections printed\n%s\nwant %q", printed.String(), want)
	}
	// backstop holds the failure against merge-queue runs alone: #23's is
	// not known, as before.
	whole := &recordingPlan{Plan: testimpact.Plan{Module: "e2e", MapCommit: landedBefore, Mode: testimpact.ModeFull}, afterMerge: afterMerge{Since: landedBefore}}
	if held, _ := holdAgainst(selectionsFile, whole, recordedTests{Commit: landedHead, Failed: []string{failing}}, "gate"); held == nil || held.verdicts[0].class != classUnjudged {
		t.Errorf("backstop's verdict = %+v, want it not judged, as without the pull request's run", held)
	}
	// attribute judges #23 by its pull request's run: it ran the test, and
	// the test failed there, and #23 landed all the same.
	r := newAttributionRun(t, 2, failing)
	r.read = read
	r.w.head, r.w.landings = landedHead, []string{landedFirst, landedHead}
	r.w.packages = []string{"e2e/cart"}
	if err := os.MkdirAll(filepath.Join(r.w.root, "e2e", "cart"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.w.recorder[failing] = []string{rerunFails}
	r.w.redFrom[failing] = landedHead
	r.before.Commit = landedBefore
	r.plan.MapCommit, r.plan.Since = landedBefore, landedBefore
	r.done.Commit = landedHead
	got := r.one()
	if got.Class != testimpact.ClassLandedRed || got.Landing != landedHead || got.PullRequest != 23 {
		t.Errorf("attributed %+v, want landed red by #23", got)
	}
	if want := "no merge-queue run has it (an admin merge), and its pull request's pull_request run 9000000003 of " + short(prHead) + ": its gate ran it and it failed there"; !strings.Contains(got.Why, want) {
		t.Errorf("why = %q, want it to say %q", got.Why, want)
	}
}

// attribution writes an attribution of the full run's recording
// whose one failed test, TestG, has the class given and, for a landing,
// the first landing.
func (r *fullRun) attribution(class testimpact.FailureClass, rules ...testimpact.RuleID) {
	r.t.Helper()
	t := attributed{ID: "e2e/a TestG", Class: class, Rules: rules}
	switch class {
	case testimpact.ClassLandedRed, testimpact.ClassUnknown, testimpact.ClassNarrowingMiss, testimpact.ClassRuleGap:
		t.Landing = landingOne
	}
	r.done.Failed = []string{t.ID}
	file := r.write("attribution.json", attributionFile{Format: attributionFormat, Module: "e2e", Commit: landingTwo, MapCommit: firstCommit, Since: firstCommit, Tests: []attributed{t}})
	r.args = []string{"-attribution", file}
}

// With -attribution only a narrowing miss widens the shared level, and
// only the rules that left the test out; every other class moves nothing,
// though the landing's levels left the failed test out, which without it
// widens the rule.
func TestLevelsWithAnAttributionWidensOnlyByANarrowingMiss(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		class testimpact.FailureClass
		rules []testimpact.RuleID
		want  map[testimpact.RuleID]string
	}{
		{testimpact.ClassNarrowingMiss, []testimpact.RuleID{testimpact.RuleSometimes}, map[testimpact.RuleID]string{testimpact.RuleSometimes: "package", testimpact.RuleStale: "came"}},
		{testimpact.ClassNarrowingMiss, []testimpact.RuleID{testimpact.RuleStale}, map[testimpact.RuleID]string{testimpact.RuleSometimes: "function", testimpact.RuleStale: "db+came"}},
		{testimpact.ClassFlake, nil, nil},
		{testimpact.ClassRecorderOnly, nil, nil},
		{testimpact.ClassInherited, nil, nil},
		{testimpact.ClassLandedRed, nil, nil},
		{testimpact.ClassUnknown, nil, nil},
		{testimpact.ClassRuleGap, []testimpact.RuleID{testimpact.RuleSometimes, testimpact.RuleStale}, nil},
	} {
		t.Run(fmt.Sprintf("%s %v", c.class, c.rules), func(t *testing.T) {
			t.Parallel()
			r := newFullRun(t, shadowTwoRules)
			judgedNarrow(r)
			r.landings[0].Selections["e2e"].Levels.Dropped = map[string][]string{"sometimes": {"e2e/a TestG"}}
			r.attribution(c.class, c.rules...)
			printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
			if err != nil {
				t.Fatalf("levels: %v\n%s", err, printed)
			}
			want := c.want
			if want == nil {
				want = map[testimpact.RuleID]string{testimpact.RuleSometimes: "function", testimpact.RuleStale: "came"}
			}
			f := readLevelFile(t, data)
			for rule, level := range want {
				if got := f.Levels["e2e"][rule]; got.Level != level || (got.LastWiden != "") != (level != narrowBoth().Levels["e2e"][rule].Level) {
					t.Errorf("%s = %+v, want %s, widened only where it moved", rule, got, level)
				}
			}
			if !strings.Contains(printed, "testimpact: e2e: levels: the attribution of 1 failed tests: ") {
				t.Errorf("levels printed\n%s\nwant the attribution counted", printed)
			}
		})
	}
	// An attribution of another recording is the caller's fault.
	r := newFullRun(t, shadowTwoRules)
	r.attribution(testimpact.ClassFlake)
	file := r.write("other.json", attributionFile{Format: attributionFormat, Module: "e2e", Commit: sideCommit})
	r.args = []string{"-attribution", file}
	if _, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json")); !fail.Has(err, entry.CodeUsage) || data != nil {
		t.Errorf("levels with an attribution of another recording: %v, wrote %q; want %s and no file", err, data, entry.CodeUsage)
	}
}

// A landing an unknown failure may be of is no exposure: of two landings
// that would narrow sometimes, the one left holds it.
func TestLevelsCountsNoUnknownLandingAsAnExposure(t *testing.T) {
	t.Parallel()
	r := newFullRun(t, shadowNarrows)
	r.attribution(testimpact.ClassUnknown)
	printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if err != nil {
		t.Fatalf("levels: %v\n%s", err, printed)
	}
	if got, want := readLevelFile(t, data).Levels["e2e"][testimpact.RuleSometimes], (testimpact.RuleState{Level: "package", Exposures: []testimpact.LevelExposure{{Landing: landingTwo}}}); !reflect.DeepEqual(got, want) {
		t.Errorf("sometimes = %+v, want %+v: the unknown landing is no exposure", got, want)
	}
	if want := "is no exposure: attribute could not tell whether it broke e2e/a TestG"; !strings.Contains(printed, want) {
		t.Errorf("levels printed\n%s\nwant %q", printed, want)
	}
	// An unknown failure without a landing makes each of its suspects none.
	r = newFullRun(t, shadowNarrows)
	file := r.write("attribution.json", attributionFile{Format: attributionFormat, Module: "e2e", Commit: landingTwo, MapCommit: firstCommit, Tests: []attributed{
		{ID: "e2e/a TestG", Class: testimpact.ClassUnknown, Suspects: []string{landingOne, landingTwo}},
	}})
	r.done.Failed = []string{"e2e/a TestG"}
	r.args = []string{"-attribution", file}
	_, data, err = r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
	if got := readLevelFile(t, data).Levels["e2e"][testimpact.RuleSometimes]; err != nil || !reflect.DeepEqual(got, testimpact.RuleState{Level: "package"}) {
		t.Errorf("levels with both landings suspects: %+v, %v; want sometimes at package, with no exposure and no narrowing", got, err)
	}
	// An attribution made against another map before is the caller's fault.
	r = newFullRun(t, shadowNarrows)
	r.args = []string{"-attribution", r.write("other-map.json", attributionFile{Format: attributionFormat, Module: "e2e", Commit: landingTwo, MapCommit: sideCommit})}
	if _, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json")); !fail.Has(err, entry.CodeUsage) || data != nil {
		t.Errorf("levels with an attribution against another map: %v, wrote %q; want %s and no file", err, data, entry.CodeUsage)
	}
}

// A rule gap moves the rules the landing's plan was judged narrower at by
// ruleGap: none, step and reset.
func TestLevelsMovesARuleGapByRuleGap(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		gap  string
		want map[testimpact.RuleID]string
	}{
		{"none", map[testimpact.RuleID]string{testimpact.RuleSometimes: "function", testimpact.RuleStale: "came"}},
		{"step", map[testimpact.RuleID]string{testimpact.RuleSometimes: "package", testimpact.RuleStale: "db+came"}},
		{"reset", map[testimpact.RuleID]string{testimpact.RuleSometimes: "package", testimpact.RuleStale: "db+came"}},
	} {
		t.Run(c.gap, func(t *testing.T) {
			t.Parallel()
			r := newFullRun(t, "{mode: shadow, ladders: {sometimes: [package, function], stale: [db+came, came]}, shared: {narrow: {window: 2}, ruleGap: "+c.gap+"}}")
			judgedNarrow(r)
			r.attribution(testimpact.ClassRuleGap, testimpact.RuleSometimes, testimpact.RuleStale)
			printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
			if err != nil {
				t.Fatalf("levels: %v\n%s", err, printed)
			}
			f := readLevelFile(t, data)
			for rule, level := range c.want {
				if got := f.Levels["e2e"][rule].Level; got != level {
					t.Errorf("ruleGap %s: %s = %q, want %q", c.gap, rule, got, level)
				}
			}
			if c.gap != "none" && !strings.Contains(printed, "widened by ruleGap "+c.gap) {
				t.Errorf("levels printed\n%s\nwant the rules widened by ruleGap %s", printed, c.gap)
			}
		})
	}
}
