// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// beside is what go test -json of a test's package says of the test, by
// "<commit> <package> <test>", in a run of the tests it failed beside; it
// fails where a test sets nothing.
type besideRuns map[string]string

// goTestBeside answers go test -json -count=1 of one package, and keeps the
// call as "beside <commit> <package> <what follows -count=1>".
func (w *attributeWorld) goTestBeside(dir string, args []string) ([]byte, error) {
	commit, base := w.head, w.root
	for path, c := range w.worktrees {
		if strings.HasPrefix(dir, path+string(filepath.Separator)) {
			commit, base = c, path
		}
	}
	rel, err := filepath.Rel(base, dir)
	if err != nil {
		w.t.Fatalf("go test ran in %s: %v", dir, err)
	}
	pkg := filepath.ToSlash(rel)
	w.calls = append(w.calls, strings.Join(append([]string{"beside", short(commit), pkg}, args[3:]...), " "))
	w.clock.Advance(w.takes)
	var out bytes.Buffer
	ended := "pass"
	for _, test := range goTestRuns(args, []string{"TestBroken", "TestPasses"}) {
		end := "pass"
		if test == "TestBroken" && w.beside[short(commit)] != rerunPasses {
			end, ended = "fail", "fail"
		}
		for _, action := range []string{"run", end} {
			out.Write(append(must(json.Marshal(map[string]any{"Action": action, "Package": fixturePrefix + pkg, "Test": test})), '\n'))
		}
	}
	out.Write(append(must(json.Marshal(map[string]any{"Action": ended, "Package": fixturePrefix + pkg})), '\n'))
	if ended == "fail" {
		return out.Bytes(), fail.New(codeProgram, "go: exit status 1")
	}
	return out.Bytes(), nil
}

// ranPlainly makes the run of the fixture one whose plan picked TestPasses
// alone: TestBroken ran plainly, and failed as how says.
func (r *attributionRun) ranPlainly(how plainFailure) {
	r.plan.Mode, r.plan.Full, r.plan.Instead = testimpact.ModePicked, nil, nil
	r.plan.Picks = []testimpact.Pick{{Package: "e2e/a", Name: "TestPasses", Reason: "executed libs/p/p.go F, which changed"}}
	r.plan.Rest = &restPlan{Recorded: 1, Tests: 1, Shards: []restShard{{Tests: map[string][]string{"e2e/a": {"TestBroken"}}}}}
	r.done.Recorded = []string{"e2e/a TestPasses"}
	r.done.Rest = &restDone{Ran: []string{broken}, Failed: map[string]plainFailure{broken: how}}
}

// A test that failed plainly and that no gate run had selected is a MISS as
// one that failed in a recording is: named with the pull requests, with how
// it failed and the command that runs it so, and the step is red. It runs
// again without the recorder, and stays a MISS whatever that says.
func TestAPlainFailureTheGateLeftOutIsAMiss(t *testing.T) {
	t.Parallel()
	const how = "It failed in a plain run (go test -count=1 -skip '^(TestPasses)$' . in e2e/a)."
	for _, c := range []struct {
		name  string
		again string
		says  string
	}{
		{"it fails again alone", rerunFails, "it failed in a plain run, and under go test -run at " + short(landingCommit(1)) + " it failed"},
		{"it passes alone", rerunPasses, "it failed in a plain run and passed alone under go test -run at " + short(landingCommit(1)) + ": a flake, or it fails only beside the tests it ran beside"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newBackstopRun(t)
			r.ranPlainly(plainFailure{Skip: []string{"TestPasses"}})
			r.w.atHead[broken] = c.again
			printed, summary, err := r.backstop()
			if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "1 tests failed that the selection had not picked: "+broken) {
				t.Errorf("backstop: %v, want it to fail for the test", err)
			}
			if got := errorLines(printed); len(got) != 1 || !strings.HasPrefix(got[0], "::error title=Missed by the selection::MISS e2e: "+broken+" failed after the merge, and the gate selected it for none of the pull requests of the push: #102, #101.") ||
				!strings.HasSuffix(got[0], "The plan of every file since the map's commit "+short(mapBeforeCommit)+" does not pick it either: no rule of the selection links those changes to this test. "+how) {
				t.Errorf("the error lines = %q, want one that names the test, the pull requests and how it failed", got)
			}
			for _, line := range []string{
				"testimpact: e2e: backstop at " + r.done.Commit + ": 1 of 1 tests that were to be recorded were recorded, 0 were not, 1 failed\n",
				"testimpact: e2e: backstop: 1 of 1 tests of the rest ran plainly, 0 were not judged\n",
				"testimpact: e2e: backstop: after the merge 1 tests were recorded and 1 ran plainly; every test last ran together at " + short(mapBeforeCommit) + ", 2 landed since: #101, #102; held against what the gate's merge-queue runs selected: 1 MISS, 0 failed though selected, 0 not judged\n",
				c.says,
			} {
				if !strings.Contains(printed, line) {
					t.Errorf("backstop printed\n%s\nwant %q", printed, line)
				}
			}
			for _, words := range []string{"**1 of 1** tests that the plan left out of the recording ran plainly, **0 were not judged**.", "After the merge 1 tests were recorded and 1 ran plainly. Every test last ran together at", "**MISS: 1**", "- MISS `" + broken + "`"} {
				if !strings.Contains(summary, words) {
					t.Errorf("the summary\n%s\nwant %q", summary, words)
				}
			}
			if want := []string{"git rev-parse HEAD", "go test " + short(r.w.head) + " " + broken}; !slices.Equal(r.w.calls, want) {
				t.Errorf("backstop started %q, want %q: once alone, and never the recorder", r.w.calls, want)
			}
		})
	}
	// The newest gate run had selected it: a flake, or a fault of the queue.
	r := newBackstopRun(t)
	r.ranPlainly(plainFailure{Skip: []string{"TestPasses"}})
	s := r.selection(1)
	s.Picks = []string{broken}
	r.set(1, s)
	if printed, _, err := r.backstop(); err != nil || !strings.Contains(printed, "0 MISS, 1 failed though selected") || len(errorLines(printed)) != 0 {
		t.Errorf("a plain failure the gate had selected: %v, printed\n%s", err, printed)
	}
	// One that failed in a variant's pass, for its package, says so.
	r = newBackstopRun(t)
	r.ranPlainly(plainFailure{Variant: "proxy", Why: "its package does not build, or go vet refuses it"})
	printed, _, err := r.backstop("-confirm", "0")
	if want := "It failed in a plain run of the variant proxy (go test -count=1 . in e2e/a): its package does not build, or go vet refuses it."; !fail.Has(err, codeFailed) || !strings.Contains(printed, want) {
		t.Errorf("a failure of the variant's pass: %v, printed\n%s\nwant %q", err, printed, want)
	}
	// The gate does not run the variant here: the run again says so.
	r = newBackstopRun(t)
	r.ranPlainly(plainFailure{Variant: "proxy"})
	printed, _, err = r.backstop()
	if !fail.Has(err, codeFailed) || !strings.Contains(printed, "it failed in the pass of the variant proxy, which does not run here") || len(r.w.calls) != 1 {
		t.Errorf("a variant this job cannot run: %v, started %q, printed\n%s", err, r.w.calls, printed)
	}
}

// Without what the gate selected the run is held against its own plan: a
// test the plan left out and that failed plainly is a MISS, a pick that
// failed is none.
func TestAPlainFailureIsHeldAgainstThePlanOfItsOwnRun(t *testing.T) {
	t.Parallel()
	r := newBackstopRun(t)
	r.ranPlainly(plainFailure{Skip: []string{"TestPasses"}})
	r.done.Failed = []string{broken, "e2e/a TestPasses"}
	backstop := func() (string, error) {
		files := r.files()
		at := func(flag string) string { return files[slices.Index(files, flag)+1] }
		var stdout bytes.Buffer
		err := command(context.Background(), []string{"backstop", "-root", r.w.root, "-config", r.config, "-plan", at("-plan"), "-recorded", at("-recorded"), "-tests", r.tests},
			world{getenv: func(string) string { return "" }, programs: r.w, clock: r.w.clock}, &stdout, io.Discard)
		return stdout.String(), err
	}
	printed, err := backstop()
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "1 tests failed that the selection had not picked: "+broken) {
		t.Errorf("backstop: %v, want TestBroken alone missed", err)
	}
	for _, line := range []string{
		"testimpact: e2e: backstop: the tests the plan for the changes since the map's commit " + mapBeforeCommit + " left out ran plainly beside its 1 picks; 1 MISS\n",
		"testimpact: MISS " + broken + ": the plan for the changes since the map's commit had not picked it. It failed in a plain run (go test -count=1 -skip '^(TestPasses)$' . in e2e/a).\n",
	} {
		if !strings.Contains(printed, line) {
			t.Errorf("backstop printed\n%s\nwant %q", printed, line)
		}
	}
	// A stand-in for Seed answers for a test that failed as it did.
	r.done.SeedFailures = map[string]string{broken: "no such table", "e2e/a TestPasses": "no such table"}
	r.plan.SeedStandIns, r.plan.SeedDropped = []string{"e2e/a TestPasses"}, []string{broken}
	if printed, err := backstop(); err != nil || !strings.Contains(printed, "testimpact: ANSWERED "+broken+": it failed in Seed as the stand-in e2e/a TestPasses did") {
		t.Errorf("a failure a stand-in answers for: %v, printed\n%s", err, printed)
	}
	// What says nothing of the rest is not the result of such a plan.
	r.done.Rest = nil
	if _, err := backstop(); !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), "says nothing of them") {
		t.Errorf("results without the rest: %v, want %s", err, entry.CodeUsage)
	}
}

// A test of the rest without a result is named as not judged, with the
// reason, and is neither a MISS nor passed.
func TestATestThatDidNotRunIsNotJudged(t *testing.T) {
	t.Parallel()
	r := newBackstopRun(t)
	r.ranPlainly(plainFailure{})
	r.plan.Rest.Tests = 30
	var ids []string
	for i := range 28 {
		ids = append(ids, "e2e/b Test"+strings.Repeat("x", i+1))
	}
	r.done.Failed = nil
	r.done.Rest = &restDone{Ran: []string{"e2e/a TestO"}, Unjudged: map[string][]string{"its job died": ids, "the run was stopped before it ran": {broken}}, LostPasses: []string{"proxy"}}
	printed, summary, err := r.backstop()
	if err != nil || strings.Contains(printed, "::error") {
		t.Errorf("backstop: %v, want no error for tests without a result\n%s", err, printed)
	}
	for _, line := range []string{
		"testimpact: e2e: backstop: 1 of 30 tests of the rest ran plainly, 29 were not judged\n",
		"testimpact: e2e: not judged: 1 tests of the rest did not run (the run was stopped before it ran): " + broken + "\n",
		"testimpact: e2e: not judged: 28 tests of the rest did not run (its job died): e2e/b Testx, ",
		", " + ids[namedMost-1] + " and 8 more\n",
		"testimpact: e2e: not judged in the pass of the variant proxy: no result of it is there\n",
		"after the merge 1 tests were recorded and 1 ran plainly, and not every test ran (29 tests of the rest have no result, nothing is there of the pass of proxy); every test last ran together at",
	} {
		if !strings.Contains(printed, line) {
			t.Errorf("backstop printed\n%s\nwant %q", printed, line)
		}
	}
	for _, line := range []string{"**29 were not judged**", "- not judged: 1 tests of the rest did not run (the run was stopped before it ran): " + broken, "- not judged in the pass of the variant `proxy`"} {
		if !strings.Contains(summary, line) {
			t.Errorf("the summary\n%s\nwant %q", summary, line)
		}
	}
}

// attribute runs a test that failed plainly again without the recorder:
// alone, and where it passes, beside the tests it failed beside. The landing
// that broke it is searched the way it failed, and its class is told as for
// a recorded one.
func TestAttributeRunsAPlainFailureAgainTheWayItFailed(t *testing.T) {
	t.Parallel()
	head, first := landingCommit(1), landingCommit(0)
	did := func(commit, by, ended string) rerunDone { return rerunDone{Commit: commit, By: by, Ended: ended} }
	skip := plainFailure{Skip: []string{"TestPasses"}}
	const pattern = " -skip ^(TestPasses)$ ."
	cases := []struct {
		name   string
		how    plainFailure
		change func(r *attributionRun)
		args   []string
		want   attributed
		why    string
		calls  []string
	}{
		{
			name: "red alone, and the landing's own levels left it out",
			how:  skip,
			change: func(r *attributionRun) {
				r.w.redFrom[broken] = head
				s := r.selection(1)
				s.Levels.Dropped = map[string][]string{"sometimes": {broken}}
				r.set(1, s)
			},
			want: attributed{Class: testimpact.ClassNarrowingMiss, Landing: head, PullRequest: 102, Rules: []testimpact.RuleID{testimpact.RuleSometimes}, Reruns: []rerunDone{did(head, byGoTest, endFailed), did(first, byGoTest, endPassed)}},
			why:  "its gate's plan left it out, and the wider level of sometimes picks it",
		},
		{
			name:   "red alone, and no level picks it",
			how:    skip,
			change: func(r *attributionRun) { r.w.redFrom[broken] = head },
			want:   attributed{Class: testimpact.ClassRuleGap, Landing: head, PullRequest: 102, Rules: []testimpact.RuleID{testimpact.RuleSometimes, testimpact.RuleStale}, Reruns: []rerunDone{did(head, byGoTest, endFailed), did(first, byGoTest, endPassed)}},
			why:    "even the widest levels do not pick it",
		},
		{
			name: "red only beside the tests it ran beside",
			how:  skip,
			change: func(r *attributionRun) {
				r.w.atHead[broken] = rerunPasses
				r.w.beside = besideRuns{short(first): rerunPasses}
			},
			want:  attributed{Class: testimpact.ClassRuleGap, Landing: head, PullRequest: 102, Rules: []testimpact.RuleID{testimpact.RuleSometimes, testimpact.RuleStale}, Reruns: []rerunDone{did(head, byGoTest, endPassed), did(head, byGoTestBeside, endFailed), did(first, byGoTestBeside, endPassed)}},
			why:   "even the widest levels do not pick it",
			calls: []string{"go test " + short(head) + " " + broken, "beside " + short(head) + " e2e/a" + pattern, "beside " + short(first) + " e2e/a" + pattern},
		},
		{
			name: "green alone and beside them",
			how:  plainFailure{Run: []string{"TestBroken", "TestPasses"}},
			change: func(r *attributionRun) {
				r.w.atHead[broken] = rerunPasses
				r.w.beside = besideRuns{short(head): rerunPasses}
			},
			want:  attributed{Class: testimpact.ClassFlake, Reruns: []rerunDone{did(head, byGoTest, endPassed), did(head, byGoTestBeside, endPassed)}},
			why:   "it failed in a plain run and passed at " + short(head) + " again, alone and beside the tests it had run beside",
			calls: []string{"go test " + short(head) + " " + broken, "beside " + short(head) + " e2e/a -run ^(TestBroken|TestPasses)$ ."},
		},
		{
			name:   "it had run alone",
			how:    plainFailure{Run: []string{"TestBroken"}},
			change: func(r *attributionRun) { r.w.atHead[broken] = rerunPasses },
			want:   attributed{Class: testimpact.ClassFlake, Reruns: []rerunDone{did(head, byGoTest, endPassed)}},
			why:    "it failed in a plain run and passed under go test -run at " + short(head) + " on run 1 again",
			calls:  []string{"go test " + short(head) + " " + broken},
		},
		{
			name: "it passes on the second run again",
			how:  plainFailure{Run: []string{"TestBroken"}},
			args: []string{"-reruns", "3"},
			change: func(r *attributionRun) {
				r.w.headRuns = map[string][]string{broken: {rerunFails, rerunPasses}}
			},
			want: attributed{Class: testimpact.ClassFlake, Reruns: []rerunDone{did(head, byGoTest, endFailed), did(head, byGoTest, endPassed)}},
			why:  "on run 2 again",
		},
		{
			name:   "it runs again though -reruns is 0",
			how:    skip,
			args:   []string{"-reruns", "0"},
			change: func(r *attributionRun) { r.w.redFrom[broken] = head },
			want:   attributed{Class: testimpact.ClassRuleGap, Landing: head, PullRequest: 102, Rules: []testimpact.RuleID{testimpact.RuleSometimes, testimpact.RuleStale}, Reruns: []rerunDone{did(head, byGoTest, endFailed), did(first, byGoTest, endPassed)}},
			why:    "even the widest levels do not pick it",
		},
		{
			name:   "a variant this job has no environment for",
			how:    plainFailure{Variant: "proxy"},
			change: func(*attributionRun) {},
			want:   attributed{Class: testimpact.ClassUnknown, Variant: "proxy", Suspects: []string{first, head}},
			why:    "it failed in the pass of the variant proxy, which does not run here",
		},
		{
			name:   "past the budget",
			how:    skip,
			args:   []string{"-budget", "1h"},
			change: func(r *attributionRun) { r.w.takes, r.w.atHead[broken] = 2*time.Hour, rerunPasses },
			want:   attributed{Class: testimpact.ClassUnknown, Suspects: []string{first, head}, Reruns: []rerunDone{did(head, byGoTest, endPassed)}},
			why:    "past the budget of 1h0m0s, before it ran again beside the tests it failed beside",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newAttributionRun(t, 2)
			r.ranPlainly(c.how)
			c.change(r)
			got := r.one(c.args...)
			why := got.Why
			c.want.ID, got.Why = broken, ""
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("attributed\n%+v\nwant\n%+v\n%s", got, c.want, r.stdout)
			}
			if !strings.Contains(why, c.why) {
				t.Errorf("why = %q, want it to say %q", why, c.why)
			}
			calls := slices.DeleteFunc(slices.Clone(r.w.calls), func(call string) bool { return strings.HasPrefix(call, "git ") })
			if c.calls != nil && !slices.Equal(calls, c.calls) {
				t.Errorf("attribute ran %q, want %q", calls, c.calls)
			}
			if slices.ContainsFunc(calls, func(call string) bool { return strings.HasPrefix(call, "record ") }) {
				t.Errorf("a plain failure ran under the recorder: %q", calls)
			}
			if len(r.w.worktrees) != len(r.w.removed) {
				t.Errorf("%d worktrees made, %d removed", len(r.w.worktrees), len(r.w.removed))
			}
		})
	}
}

// A config need not name the module prefix: attribute derives it from go.work,
// and so knows what go test says of the package it runs the test in beside the
// others. A recording of every test needs none.
func TestAttributeDerivesTheModulePrefix(t *testing.T) {
	t.Parallel()
	head := landingCommit(1)
	without := func(r *attributionRun) {
		text := string(mustRead(t, r.config))
		bare := strings.Replace(text, "module:\n  prefix: "+fixturePrefix+"\n", "", 1)
		if bare == text {
			t.Fatalf("the config names no prefix:\n%s", text)
		}
		r.config = filepath.Join(t.TempDir(), "bare.testimpact.yaml")
		if err := os.WriteFile(r.config, []byte(bare), 0o600); err != nil {
			t.Fatalf("write the config: %v", err)
		}
	}
	r := newAttributionRun(t, 2)
	r.ranPlainly(plainFailure{Skip: []string{"TestPasses"}})
	without(r)
	for file, body := range map[string]string{"go.work": "go 1.27\n\nuse ./e2e\n", "e2e/go.mod": "module " + fixturePrefix + "e2e\n\ngo 1.27\n"} {
		if err := os.WriteFile(filepath.Join(r.w.root, file), []byte(body), 0o600); err != nil {
			t.Fatalf("write the workspace: %v", err)
		}
	}
	// It passes alone, and fails beside TestPasses since the last landing.
	r.w.atHead[broken] = rerunPasses
	r.w.beside = besideRuns{short(landingCommit(0)): rerunPasses}
	want := []rerunDone{{head, byGoTest, endPassed}, {head, byGoTestBeside, endFailed}, {landingCommit(0), byGoTestBeside, endPassed}}
	if got := r.one(); got.Class != testimpact.ClassRuleGap || got.Landing != head || !slices.Equal(got.Reruns, want) {
		t.Errorf("without module.prefix: attributed %+v, want a gap of the rules by the last landing after the runs %+v\n%s", got, want, r.stdout)
	}

	// A recorded failure, in a root whose go.work is not even there.
	r = newAttributionRun(t, 2)
	without(r)
	r.w.recorder[broken], r.w.redFrom[broken] = []string{rerunFails}, head
	if got := r.one(); got.Class != testimpact.ClassRuleGap || got.Landing != head {
		t.Errorf("a recorded failure: attributed %+v, want a gap of the rules by the last landing\n%s", got, r.stdout)
	}
}

// A package that failed as a whole runs again once for all of its tests: at
// the head, and at each landing the search asks for. A test that failed when
// it was recorded is not kept waiting by it, and takes its turn first.
func TestAPackageThatFailedAsAWholeRunsAgainOnce(t *testing.T) {
	t.Parallel()
	head, first := landingCommit(1), landingCommit(0)
	failed := []string{broken, "e2e/a TestOther", "e2e/a TestThird"}
	r := newAttributionRun(t, 2, failed...)
	r.ranPlainly(plainFailure{})
	r.done.Rest.Ran, r.done.Rest.Failed = failed, map[string]plainFailure{}
	for _, id := range failed {
		r.done.Rest.Failed[id] = plainFailure{Why: "its package does not build, or go vet refuses it", Package: true}
		r.w.redFrom[id] = head
	}
	a, err := r.attribute()
	if err != nil || len(a.Tests) != 3 {
		t.Fatalf("attribute: %v, %+v", err, a.Tests)
	}
	for _, got := range a.Tests {
		if got.Class != testimpact.ClassRuleGap || got.Landing != head || !slices.Equal(got.Reruns, []rerunDone{{head, byGoTest, endFailed}, {first, byGoTest, endPassed}}) {
			t.Errorf("attributed %+v, want a gap of the rules by the head's landing", got)
		}
	}
	runs := slices.DeleteFunc(slices.Clone(r.w.calls), func(call string) bool { return !strings.HasPrefix(call, "go test ") })
	if want := []string{"go test " + short(head) + " " + broken, "go test " + short(first) + " " + broken}; !slices.Equal(runs, want) {
		t.Errorf("go test ran %q, want %q: once at each commit for the three", runs, want)
	}

	// backstop: one run for the package's tests, and none in the place of the
	// test that fails only when it is recorded.
	b := newBackstopRun(t, append([]string{"e2e/z TestRecorded"}, failed...)...)
	if err := os.MkdirAll(filepath.Join(b.w.root, "e2e", "z"), 0o755); err != nil {
		t.Fatal(err)
	}
	b.ranPlainly(plainFailure{})
	b.plan.Picks, b.done.Rest.Ran, b.done.Rest.Failed = nil, failed, r.done.Rest.Failed
	b.done.Recorded = []string{"e2e/z TestRecorded"}
	b.w.atHead["e2e/z TestRecorded"], b.w.recorder["e2e/z TestRecorded"] = rerunPasses, []string{rerunFails}
	printed, _, err := b.backstop("-confirm", "3")
	if !fail.Has(err, codeFailed) || !strings.Contains(err.Error(), "3 tests failed that the selection had not picked") || !strings.Contains(printed, "3 MISS, 0 failed though selected, 0 not judged, 1 failed only when recorded") {
		t.Errorf("backstop: %v\n%s\nwant the three missed, and the recorded one failed only when recorded", err, printed)
	}
	if !strings.Contains(printed, "1 more tests that would be a MISS do not run again (-confirm 3): each stays a MISS: e2e/a TestThird") {
		t.Errorf("backstop printed\n%s\nwant the last plain failure left out of the runs again", printed)
	}
	if n := len(slices.DeleteFunc(slices.Clone(b.w.calls), func(call string) bool { return !strings.HasPrefix(call, "go test "+short(head)+" e2e/a ") })); n != 1 {
		t.Errorf("backstop ran %q, want the package once", b.w.calls)
	}
}

// A variant whose environment is there runs again with its tags.
func TestAttributeRunsAVariantsFailureInItsPass(t *testing.T) {
	t.Parallel()
	r := newAttributionRun(t, 2)
	r.ranPlainly(plainFailure{Variant: "proxy"})
	r.config = filepath.Join(t.TempDir(), "variant.yaml")
	text := string(mustRead(t, shadowConfig(t, shadowTwoRules))) + "\nvariants:\n  - name: proxy\n    tags: [viaproxy]\n    env: [PATH]\n"
	if err := os.WriteFile(r.config, []byte(text), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	r.w.redFrom[broken] = landingCommit(1)
	files := r.files()
	var stdout bytes.Buffer
	w := world{getenv: os.Getenv, programs: r.w, clock: r.w.clock}
	if err := command(t.Context(), append([]string{"attribute"}, files...), w, &stdout, io.Discard); err != nil {
		t.Fatalf("attribute: %v", err)
	}
	if got := strings.Count(stdout.String(), "-tags=viaproxy"); got != 2 {
		t.Errorf("attribute ran the test %d times with the variant's tags, want at the head and at the landing before it\n%s", got, stdout.String())
	}
}

// levels counts a run whose tests were recorded or ran plainly as one of
// every test. A landing is no exposure of a rule whose next level leaves out
// a test that was not recorded, and a run in which a test did not run is no
// evidence. A plain failure that the levels left out widens the rule.
func TestLevelsCountsARunWhoseRestRanPlainly(t *testing.T) {
	t.Parallel()
	picked := func(r *fullRun, names ...string) {
		r.plan.Mode, r.plan.Full = testimpact.ModePicked, nil
		r.done.Recorded = nil
		for _, name := range names {
			r.plan.Picks = append(r.plan.Picks, testimpact.Pick{Package: "e2e/a", Name: name})
			r.done.Recorded = append(r.done.Recorded, "e2e/a "+name)
		}
		r.plan.Rest, r.done.Rest = &restPlan{Recorded: 1, Shards: []restShard{{}}}, &restDone{}
	}
	levels := func(r *fullRun) (string, map[testimpact.RuleID]testimpact.RuleState) {
		t.Helper()
		printed, data, err := r.levels(filepath.Join(t.TempDir(), "e2e.levels.json"))
		if err != nil {
			t.Fatalf("levels: %v\n%s", err, printed)
		}
		return printed, readLevelFile(t, data).Levels["e2e"]
	}
	// Both tests were recorded, another one ran plainly: as a recording of
	// every test, two exposures narrow the rule.
	r := newFullRun(t, shadowNarrows)
	picked(r, "TestF", "TestG")
	r.plan.Rest.Tests, r.done.Rest.Ran = 1, []string{"e2e/a TestO"}
	if printed, got := levels(r); got[testimpact.RuleSometimes].Level != "function" || !strings.Contains(printed, "sometimes=function: narrowed: 2 exposures") {
		t.Errorf("sometimes = %+v, want it narrowed\n%s", got[testimpact.RuleSometimes], printed)
	}
	// TestG, which the next level leaves out, ran plainly: only a recording
	// shows that the landings do not reach it.
	r = newFullRun(t, shadowNarrows)
	picked(r, "TestF")
	r.plan.Rest.Tests, r.done.Rest.Ran = 1, []string{"e2e/a TestG"}
	printed, got := levels(r)
	if want := (testimpact.RuleState{Level: "package"}); !reflect.DeepEqual(got[testimpact.RuleSometimes], want) || strings.Contains(printed, "no evidence") {
		t.Errorf("sometimes = %+v, want %+v, with no exposure\n%s", got[testimpact.RuleSometimes], want, printed)
	}
	if want := "is no exposure of sometimes: 1 tests its next level leaves out ran plainly (e2e/a TestG first), and only a recording shows whether the landing reaches them"; strings.Count(printed, want) != 2 {
		t.Errorf("levels printed\n%s\nwant for each landing %q", printed, want)
	}
	// A plain failure the levels left out widens as a recorded one does.
	r = newFullRun(t, shadowTwoRules)
	judgedNarrow(r)
	r.landings[0].Selections["e2e"].Levels.Dropped = map[string][]string{"sometimes": {"e2e/a TestG"}}
	picked(r, "TestF")
	r.plan.Rest.Tests, r.done.Failed = 1, []string{"e2e/a TestG"}
	r.done.Rest.Ran, r.done.Rest.Failed = []string{"e2e/a TestG"}, map[string]plainFailure{"e2e/a TestG": {}}
	if printed, got := levels(r); got[testimpact.RuleSometimes].Level != "package" || got[testimpact.RuleSometimes].LastWiden == "" {
		t.Errorf("sometimes = %+v, want it widened by the plain failure\n%s", got[testimpact.RuleSometimes], printed)
	}
	// A test without a result, a lost pass or nothing said of the rest: no
	// evidence, the levels are carried on.
	for _, c := range []struct {
		name string
		rest *restDone
		why  string
	}{
		{"a test without a result", &restDone{Unjudged: map[string][]string{"its job died": {"e2e/a TestO"}}}, "not every test ran: 1 tests of the rest have no result"},
		{"a lost shard", &restDone{Lost: []string{"e2e/a TestF"}}, "not every test ran: 1 tests that were to be recorded were not (e2e/a TestF first)"},
		{"a lost pass", &restDone{LostPasses: []string{"proxy"}}, "not every test ran: nothing is there of the pass of proxy"},
		{"nothing said", nil, "nothing says how the tests ended that ran plainly"},
	} {
		r = newFullRun(t, shadowNarrows)
		picked(r, "TestF", "TestG")
		r.done.Rest = c.rest
		if printed, got := levels(r); !reflect.DeepEqual(got[testimpact.RuleSometimes], testimpact.RuleState{Level: "package"}) || !strings.Contains(printed, "testimpact: e2e: levels: "+c.why+": no evidence, the levels are carried on to "+short(landingTwo)) {
			t.Errorf("%s: sometimes = %+v, want the levels carried on, for %q\n%s", c.name, got[testimpact.RuleSometimes], c.why, printed)
		}
	}
}
