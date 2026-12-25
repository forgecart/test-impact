// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// The trunk, newest first, as git log names it: the three landings the
// recorded answers of testdata/aftermerge are of.
const (
	landedHead   = "3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a3a"
	landedFirst  = "2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b"
	landedBefore = "1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c"
	trunkLog     = landedHead + "\tfix(cart): keep a cart across sessions (#23)\n" +
		landedFirst + "\ttest(e2e): no order is due for a cart whose item is held (#22)\n" +
		landedBefore + "\tci: judge a change from its base (#21)\n"
	// The gate's merge-queue run of #22, whose head is the commit that
	// landed, and the artifact its job "Project e2e:e2e" kept its plan in.
	runOfFirst      = "9000000001"
	artifactOfFirst = "9100000001"
)

func recordedFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "aftermerge", name))
	if err != nil {
		t.Fatalf("read the recorded %s: %v", name, err)
	}
	return data
}

// gitHubOfLanding answers as GitHub does for the landing of #22 (the files
// of testdata/aftermerge: the list of runs with the commit as their head,
// the list of the run's artifacts, and the plan its e2e job kept, with the
// files of beside next to it, after it where beside does not place it), and
// for every other commit that no run has it.
func gitHubOfLanding(t *testing.T, asked *[]string, beside ...string) *httptest.Server {
	t.Helper()
	var archive bytes.Buffer
	zipped := zip.NewWriter(&archive)
	if !slices.Contains(beside, "e2e.plan.json") {
		beside = append([]string{"e2e.plan.json"}, beside...)
	}
	for _, name := range beside {
		file, err := zipped.Create(name)
		if err != nil {
			t.Fatalf("zip: %v", err)
		}
		if _, err := file.Write(recordedFile(t, name)); err != nil {
			t.Fatalf("zip: %v", err)
		}
	}
	if err := zipped.Close(); err != nil {
		t.Fatalf("zip: %v", err)
	}
	runs, artifacts := recordedFile(t, "runs.json"), recordedFile(t, "artifacts.json")
	troubled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.URL.Path+"?"+r.URL.RawQuery)
		if r.Header.Get("Authorization") != "Bearer token-of-the-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// GitHub's own trouble, once, where the test asks for it: the
		// command asks again.
		if r.Header.Get("X-Case") == "trouble once" && !troubled {
			troubled = true
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/repos/owner/repo/actions/runs":
			if r.URL.Query().Get("head_sha") == landedFirst && r.URL.Query().Get("event") == "merge_group" {
				_, _ = w.Write(runs)
				return
			}
			_, _ = io.WriteString(w, `{"total_count": 0, "workflow_runs": []}`)
		case "/repos/owner/repo/actions/runs/" + runOfFirst + "/artifacts":
			_, _ = w.Write(artifacts)
		case "/repos/owner/repo/actions/artifacts/" + artifactOfFirst + "/zip":
			_, _ = w.Write(archive.Bytes())
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// withGitHub runs the command in the clone's world with a token and the
// way to the test's server.
func (c *clone) withGitHub(stdout io.Writer, args ...string) error {
	return c.through(http.DefaultTransport, stdout, args...)
}

func (c *clone) through(transport http.RoundTripper, stdout io.Writer, args ...string) error {
	getenv := func(name string) string {
		if name == tokenVariable {
			return "token-of-the-test"
		}
		return ""
	}
	w := world{getenv: getenv, transport: transport, programs: c, clock: clock.NewFake(c.now), links: func() ([]string, bool) { return c.links, !c.blind }}
	args = withConfig(args, c.config)
	c.workspace(args)
	return command(context.Background(), args, w, stdout, io.Discard)
}

// planOfEveryTest writes the plan of a module's recording after a merge
// into dir/<slug>/plan.json, as plan -every does, and returns the file.
func planOfEveryTest(t *testing.T, dir string, p recordingPlan) string {
	t.Helper()
	p.Mode, p.Full = testimpact.ModeFull, []string{everyTest}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	file := filepath.Join(dir, testimpact.Slug(p.Module), "plan.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	return file
}

// The run after a merge asks for every test whatever the rules pick, and
// keeps what they picked with each reason and the commit every test was
// last recorded together on: the landings since it are what the recording
// is the first whole one after.
func TestThePlanOfTheRunAfterAMergeIsOfEveryTestAndKeepsWhatTheRulesPicked(t *testing.T) {
	t.Parallel()
	read := func(r *clone, m *testimpact.Map) recordingPlan {
		t.Helper()
		_, file := r.plan("-module", "e2e", "-map", r.writeMap("map", m), "-every", "-shards", "12")
		p, _, err := readRecordingPlan(file)
		if err != nil {
			t.Fatalf("read the plan: %v", err)
		}
		return *p
	}
	r, m := twoTests(t)
	p := read(r, m)
	if p.Mode != testimpact.ModeFull || !slices.Equal(p.Full, []string{everyTest}) || len(p.Shards) != 2 {
		// The two tests took 900 s when recorded, which fill three shards of
		// 300 s, and no shard is made for no test.
		t.Errorf("plan -every = %s %q in %d shards, want every test, for the run after a merge, in 2", p.Mode, p.Full, len(p.Shards))
	}
	if p.Instead == nil || p.Instead.Mode != testimpact.ModePicked || !slices.Equal(p.Instead.Picks, []string{"e2e/a TestF"}) {
		t.Errorf("plan -every took the place of %+v, want the plan that picked TestF", p.Instead)
	}
	if want := "executed libs/p/p.go F, which changed"; len(p.Reasons) != 1 || p.Reasons["e2e/a TestF"] != want {
		t.Errorf("the reasons kept = %q, want that of TestF alone, %q", p.Reasons, want)
	}
	if p.Since != firstCommit {
		t.Errorf("since = %q, want the map's commit %s", p.Since, firstCommit)
	}
	// A landing that reaches no test is recorded whole all the same.
	r.changed = ""
	if p = read(r, m); p.Mode != testimpact.ModeFull || p.Instead == nil || p.Instead.Mode != testimpact.ModeEmpty || len(p.Shards) != 2 {
		t.Errorf("plan -every of a landing that reaches no test = %s in %d shards, in place of %+v, want every test in 2, in place of an empty plan", p.Mode, len(p.Shards), p.Instead)
	}
	// A map carried on from a recording of a part: the tests that one did
	// not reach last ran at the whole recording before it.
	carried := *m
	carried.Commit, carried.FullCommit = secondCommit, firstCommit
	r.commits = append(r.commits, secondCommit)
	r.history = []string{firstCommit, secondCommit}
	r.ancestors = append(r.ancestors, secondCommit+" trunk", firstCommit+" "+secondCommit)
	r.blobs[secondCommit+":libs/p/p.go"] = libraryBefore
	r.blobs[secondCommit+":e2e/a/a_test.go"] = testsOfA
	if p = read(r, &carried); p.Since != firstCommit || p.MapCommit != secondCommit {
		t.Errorf("a map of %s whose last recording of every test is of %s: since = %q, map %q, want since the whole recording", short(secondCommit), short(firstCommit), p.Since, p.MapCommit)
	}
	// The gate does not ask, and its plan carries nothing of this.
	_, file := r.plan("-module", "e2e", "-map", r.writeMap("map", m))
	if p, _, err := readRecordingPlan(file); err != nil || p.Since != "" || p.Reasons != nil {
		t.Errorf("the gate's plan carries since %q and reasons %q, %v, want neither", p.Since, p.Reasons, err)
	}
}

// selections reads, for each commit of the trunk since a module's recording
// before, what the gate's merge-queue run of that commit selected, from the
// plans its jobs kept; a commit no such run has is written with the reason.
func TestSelectionsReadsWhatTheGatesMergeQueueRunsKeptForEachLanding(t *testing.T) {
	t.Parallel()
	var asked []string
	server := gitHubOfLanding(t, &asked)
	r := newClone(t)
	r.log = trunkLog
	dir := t.TempDir()
	planOfEveryTest(t, dir, recordingPlan{Plan: testimpact.Plan{Module: "e2e", Tests: 240}, afterMerge: afterMerge{Since: landedBefore}})
	planOfEveryTest(t, dir, recordingPlan{Plan: testimpact.Plan{Module: "libs/host", Tests: 120}, afterMerge: afterMerge{Since: landedFirst}})
	// A module without a map before, one without tests, and one whose
	// recording before is older than the landings read.
	planOfEveryTest(t, dir, recordingPlan{Plan: testimpact.Plan{Module: "db", Tests: 7}})
	planOfEveryTest(t, dir, recordingPlan{Plan: testimpact.Plan{Module: "libs/none"}, afterMerge: afterMerge{Since: landedBefore}})
	planOfEveryTest(t, dir, recordingPlan{Plan: testimpact.Plan{Module: "libs/old", Tests: 3}, afterMerge: afterMerge{Since: strings.Repeat("0", 40)}})
	out := filepath.Join(dir, "selections.json")
	var stdout bytes.Buffer
	if err := r.withGitHub(&stdout, "selections", "-root", r.root, "-repo", "owner/repo", "-api", server.URL, "-dir", dir, "-most", "2", "-out", out); err != nil {
		t.Fatalf("selections: %v", err)
	}
	if want := "git log --first-parent --format=%H%x09%s -n 3 HEAD"; !slices.Contains(r.calls, want) {
		t.Errorf("git was asked %q, want %q", r.calls, want)
	}
	wantAsked := []string{
		"/repos/owner/repo/actions/runs?event=merge_group&per_page=100&head_sha=" + landedHead,
		"/repos/owner/repo/actions/runs?event=merge_group&per_page=100&head_sha=" + landedFirst,
		"/repos/owner/repo/actions/runs/" + runOfFirst + "/artifacts?per_page=100&page=1",
		"/repos/owner/repo/actions/artifacts/" + artifactOfFirst + "/zip?",
	}
	if !slices.Equal(asked, wantAsked) {
		t.Errorf("GitHub was asked %q, want %q: the newest landing first, the run of each, its artifacts, and of them only the kept selections", asked, wantAsked)
	}
	var read selectionsRead
	if err := json.Unmarshal(mustRead(t, out), &read); err != nil {
		t.Fatalf("read the selections: %v", err)
	}
	if read.Head != landedHead || len(read.Landings) != 2 || read.Landings[0].Commit != landedFirst || read.Landings[1].Commit != landedHead {
		t.Fatalf("the landings = %+v at %s, want #22 then #23, the head", read.Landings, read.Head)
	}
	if got, want := read.After, map[string]int{"e2e": 2, "libs/host": 1, "libs/old": 2}; len(got) != len(want) || got["e2e"] != 2 || got["libs/host"] != 1 || got["libs/old"] != 2 {
		t.Errorf("the landings after each module's recording before = %v, want %v", got, want)
	}
	if !slices.Equal(read.Cut, []string{"libs/old"}) {
		t.Errorf("cut = %q, want libs/old alone: its recording before is older than the 2 landings read", read.Cut)
	}
	first := read.Landings[0]
	if first.PullRequest != 22 || !slices.Equal(first.Runs, []int64{9000000001}) || first.Conclusion != "success" || first.Problem != "" || len(first.Selections) != 1 {
		t.Fatalf("the landing of #22 = %+v, want its run 9000000001, green, with the plan of one module", first)
	}
	e2e := first.Selections["e2e"]
	if e2e.Run != 9000000001 || e2e.Mode != testimpact.ModePicked || e2e.Tests != 240 || e2e.Changed != 2 || len(e2e.Picks) != 23 || e2e.MapCommit != "0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d" {
		t.Errorf("what run 9000000001 selected of e2e = %+v, want 23 of 240 tests picked for 2 changed files", e2e)
	}
	if !e2e.selects("e2e/cart TestACartWhoseItemIsHeldIsNoOrderDue") || e2e.selects("e2e/boot TestTheWholeServerStartsInOneProcess") {
		t.Errorf("run 9000000001 selects %q, want the test #22 changed among them and the start of the whole server not", e2e.Picks)
	}
	if last := read.Landings[1]; last.PullRequest != 23 || last.Problem != "no merge-queue run of the gate has the commit as its head" || last.Selections != nil {
		t.Errorf("the landing of #23 = %+v, want it written with the reason that no run has it", last)
	}

	// A run that is not the gate's, not the merge queue's, not of this
	// repository or of another commit is not read, whatever it kept.
	if err := r.withGitHub(io.Discard, "selections", "-root", r.root, "-repo", "another/repository", "-api", server.URL, "-dir", dir, "-out", out); err != nil {
		t.Fatalf("selections: %v", err)
	}
	var other selectionsRead
	if err := json.Unmarshal(mustRead(t, out), &other); err != nil || len(other.Landings) != 3 {
		t.Fatalf("read the selections of another repository: %v, %d landings, want 3", err, len(other.Landings))
	}
	for _, l := range other.Landings {
		if l.Problem == "" || l.Selections != nil {
			t.Errorf("another repository's landing of %s = %+v, want no selection read", l.name(), l)
		}
	}
	// With requests for one landing only, the newest is the one read, and
	// the older one says why it was not.
	if err := r.withGitHub(io.Discard, "selections", "-root", r.root, "-repo", "owner/repo", "-api", server.URL, "-dir", dir, "-most", "2", "-requests", "1", "-out", out); err != nil {
		t.Fatalf("selections: %v", err)
	}
	var few selectionsRead
	if err := json.Unmarshal(mustRead(t, out), &few); err != nil || len(few.Landings) != 2 || few.Landings[0].Problem != "testimpact.fetch: the limit of requests to GitHub was reached before this landing" || few.Landings[1].Problem != "no merge-queue run of the gate has the commit as its head" {
		t.Errorf("with one request: %v, landings %+v, want the newest asked for and the older one left with the limit as its reason", err, few.Landings)
	}
	// An answer of GitHub's own trouble is asked for again, at once: the
	// landing is read all the same.
	asked = nil
	if err := r.through(withCase{"trouble once"}, io.Discard, "selections", "-root", r.root, "-repo", "owner/repo", "-api", server.URL, "-dir", dir, "-most", "2", "-out", out); err != nil {
		t.Fatalf("selections: %v", err)
	}
	var again selectionsRead
	if err := json.Unmarshal(mustRead(t, out), &again); err != nil || len(again.Landings) != 2 || again.Landings[0].Problem != "" || len(again.Landings[0].Selections["e2e"].Picks) != 23 {
		t.Errorf("after one answer 503: %v, landings %+v, want #22 read as without it", err, again.Landings)
	}
	if len(asked) != len(wantAsked)+1 || asked[0] != asked[1] {
		t.Errorf("after one answer 503 GitHub was asked %q, want the first question twice and the others once", asked)
	}
	// No token is the caller's fault, and GitHub is not asked.
	asked = nil
	if err := r.do(io.Discard, "selections", "-root", r.root, "-repo", "owner/repo", "-api", server.URL, "-dir", dir, "-out", out); !fail.Has(err, entry.CodeUsage) || len(asked) != 0 {
		t.Errorf("without a token: %v, asked %q, want %s and no request", err, asked, entry.CodeUsage)
	}
}

// With -at-once the landings are read side by side: here GitHub answers for
// the newest only once the one before it is read whole. What is written and
// what is said, the newest first, are the same as of one after the other.
func TestSelectionsReadsLandingsSideBySide(t *testing.T) {
	t.Parallel()
	var asked []string
	plain := gitHubOfLanding(t, &asked)
	older := make(chan struct{})
	var turn sync.Mutex
	held := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("head_sha") == landedHead {
			select {
			case <-older:
			case <-r.Context().Done():
				return
			}
		}
		turn.Lock()
		defer turn.Unlock()
		plain.Config.Handler.ServeHTTP(w, r)
		if strings.HasSuffix(r.URL.Path, "/"+artifactOfFirst+"/zip") {
			close(older)
		}
	}))
	t.Cleanup(held.Close)
	r := newClone(t)
	r.log = trunkLog
	dir := t.TempDir()
	planOfEveryTest(t, dir, recordingPlan{Plan: testimpact.Plan{Module: "e2e", Tests: 240}, afterMerge: afterMerge{Since: landedBefore}})
	read := func(server *httptest.Server, more ...string) (string, string) {
		t.Helper()
		out := filepath.Join(t.TempDir(), "selections.json")
		var stdout bytes.Buffer
		if err := r.withGitHub(&stdout, append([]string{"selections", "-root", r.root, "-repo", "owner/repo", "-api", server.URL, "-dir", dir, "-out", out}, more...)...); err != nil {
			t.Fatalf("selections %q: %v", more, err)
		}
		return string(mustRead(t, out)), stdout.String()
	}
	file, said := read(plain)
	fileOfTwo, saidOfTwo := read(held, "-at-once", "2")
	if fileOfTwo != file || !strings.Contains(file, `"run": `+runOfFirst) {
		t.Errorf("two landings read side by side are written as\n%s\nwant what one after the other gives, with the run of #22:\n%s", fileOfTwo, file)
	}
	if saidOfTwo != said || strings.Index(said, "#23") > strings.Index(said, "#22") {
		t.Errorf("two landings read side by side are said as\n%s\nwant the newest first, as one after the other are:\n%s", saidOfTwo, said)
	}
	if err := r.withGitHub(io.Discard, "selections", "-root", r.root, "-repo", "owner/repo", "-api", plain.URL, "-dir", dir, "-out", filepath.Join(dir, "none.json"), "-at-once", "0"); !fail.Has(err, entry.CodeUsage) {
		t.Errorf("-at-once 0: %v, want %s", err, entry.CodeUsage)
	}
}

func mustRead(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read %s: %v", file, err)
	}
	return data
}

// The net after the merge: the gate's merge-queue run 9000000001 of #22
// selected 23 of the 240 end-to-end tests. A test that fails in the recording of every test after
// that landing is a MISS when that run had left it out, named with the
// pull request and the rule in one error line and in the summary, and the
// step is red for it and for nothing else; a failed test the run had
// selected is a flake or a fault of the queue, named apart; a green
// recording says so. The results (recorded-*.json) are in the form merge
// -recorded writes them, with a failure put where each case needs one.
func TestAFailedTestTheGateLeftOutBeforeTheMergeIsAMiss(t *testing.T) {
	t.Parallel()
	var asked []string
	server := gitHubOfLanding(t, &asked)
	r := newClone(t)
	// The recording is of the commit #22 landed as; every test was last
	// recorded together at the landing before it.
	_, r.log, _ = strings.Cut(trunkLog, "\n")
	r.commits = []string{landedFirst}
	dir := t.TempDir()
	const start = "e2e/boot TestTheWholeServerStartsInOneProcess"
	whole := recordingPlan{
		Plan:       testimpact.Plan{Module: "e2e", MapCommit: landedBefore, Tests: 24, Instead: &testimpact.Instead{Since: landedBefore, Mode: testimpact.ModePicked, Picks: []string{"e2e/cart TestACartWhoseItemIsHeldIsNoOrderDue"}}},
		afterMerge: afterMerge{Since: landedBefore, Reasons: map[string]string{"e2e/cart TestACartWhoseItemIsHeldIsNoOrderDue": "its test file e2e/cart/held_test.go changed"}},
	}
	plan := planOfEveryTest(t, dir, whole)
	selected := filepath.Join(dir, "selections.json")
	if err := r.withGitHub(io.Discard, "selections", "-root", r.root, "-repo", "owner/repo", "-api", server.URL, "-dir", dir, "-out", selected); err != nil {
		t.Fatalf("selections: %v", err)
	}
	// The tests of the tree are those the recorded results name.
	var result recordedTests
	if err := json.Unmarshal(recordedFile(t, "recorded-green.json"), &result); err != nil {
		t.Fatalf("read the recorded result: %v", err)
	}
	tree := map[string][]string{}
	for _, id := range result.Recorded {
		dir, name, _ := strings.Cut(id, " ")
		tree[dir] = append(tree[dir], name)
	}
	listed, err := json.Marshal(tree)
	if err != nil {
		t.Fatalf("write the tests: %v", err)
	}
	tests := filepath.Join(dir, "tests.json")
	if err := os.WriteFile(tests, listed, 0o600); err != nil {
		t.Fatalf("write the tests: %v", err)
	}
	backstopOf := func(planFile, result, selections string) (printed, summary string, err error) {
		t.Helper()
		var stdout bytes.Buffer
		file := filepath.Join(t.TempDir(), "summary.md")
		err = r.do(&stdout, "backstop", "-root", r.root, "-plan", planFile, "-recorded", filepath.Join("testdata", "aftermerge", result), "-tests", tests, "-selections", selections, "-summary", file)
		text, _ := os.ReadFile(file)
		return stdout.String(), string(text), err
	}
	const counted = "testimpact: e2e: backstop: every test was recorded after the merge; every test was last recorded together at 1c1c1c1c1c1c, 1 landed since: #22; held against what the gate's merge-queue runs selected: "

	// A green run: nothing failed, nothing is missed.
	printed, summary, err := backstopOf(plan, "recorded-green.json", selected)
	if err != nil || !strings.Contains(printed, "24 of 24 tests that were to be recorded were recorded, 0 were not, 0 failed") || !strings.Contains(printed, counted+"0 MISS, 0 failed though selected, 0 not judged\n") || strings.Contains(printed, "::error") {
		t.Errorf("a green recording: %v, printed %q, want no miss and no error line", err, printed)
	}
	if !strings.Contains(summary, "**MISS: 0**") {
		t.Errorf("the summary of a green recording %q, want MISS: 0", summary)
	}

	// A miss: the start of the whole server failed, and run 9000000001 had
	// picked 23 other tests.
	printed, summary, err = backstopOf(plan, "recorded-miss.json", selected)
	const miss = "MISS e2e: " + start + " failed after the merge, and the gate selected it for none of the pull requests of the push: #22. " +
		"The rule that left it out: #22: run 9000000001 picked 23 of 240 tests of e2e for 2 changed files, and not this one. " +
		"The plan of every file since the map's commit 1c1c1c1c1c1c does not pick it either: no rule of the selection links those changes to this test."
	if !fail.Has(err, codeFailed) {
		t.Errorf("a failed test the gate had left out: %v, want %s", err, codeFailed)
	}
	if got := errorLines(printed); !slices.Equal(got, []string{"::error title=Missed by the selection::" + miss}) {
		t.Errorf("the error lines of a miss = %q, want the one %q", got, "::error title=Missed by the selection::"+miss)
	}
	if !strings.Contains(printed, counted+"1 MISS, 0 failed though selected, 0 not judged\n") {
		t.Errorf("a miss: printed %q, want it counted", printed)
	}
	if want := "- MISS `" + start + "`: failed after the merge, and the gate selected it for none of the pull requests of the push: #22."; !strings.Contains(summary, "**MISS: 1**") || !strings.Contains(summary, want) {
		t.Errorf("the summary of a miss %q, want MISS: 1 and %q", summary, want)
	}

	// The plan of every file since the map's commit would have picked it:
	// the miss says that the plan from the change's base left it out.
	wide := whole
	wide.Instead = &testimpact.Instead{Since: landedBefore, Mode: testimpact.ModePicked, Picks: []string{start}}
	wide.Reasons = map[string]string{start: "executed apps/fleetd/boot/boot.go Start, which changed"}
	printed, _, err = backstopOf(planOfEveryTest(t, t.TempDir(), wide), "recorded-miss.json", selected)
	if want := "The plan of every file since the map's commit 1c1c1c1c1c1c picks it (executed apps/fleetd/boot/boot.go Start, which changed): the plan from the change's base is what left it out."; !fail.Has(err, codeFailed) || !strings.Contains(printed, want) {
		t.Errorf("a miss the wider plan holds: %v, printed %q, want %q", err, printed, want)
	}

	// A selected failure: the test #22 changed failed, and the run had
	// run it. Named apart, and the step is not red for it.
	printed, summary, err = backstopOf(plan, "recorded-selected.json", selected)
	const flake = "failed though selected, not a miss: e2e/cart TestACartWhoseItemIsHeldIsNoOrderDue: the gate's merge-queue run 9000000001 of #22 selected it: a flake, or a fault of the queue"
	if err != nil || !strings.Contains(printed, "testimpact: e2e: "+flake+"\n") || !strings.Contains(printed, counted+"0 MISS, 1 failed though selected, 0 not judged\n") || strings.Contains(printed, "::error") {
		t.Errorf("a failed test the gate had selected: %v, printed %q, want it named apart and no error line", err, printed)
	}
	if !strings.Contains(summary, "**MISS: 0**") || !strings.Contains(summary, "- failed though selected, not a miss: `e2e/cart TestACartWhoseItemIsHeldIsNoOrderDue`") {
		t.Errorf("the summary of a selected failure %q, want it named apart", summary)
	}

	// The selections are of another commit than the recording, or are not
	// there: the recording is held against its own plan, as before, and
	// the log says so.
	for _, file := range []string{filepath.Join(dir, "none.json"), plan} {
		printed, _, err = backstopOf(plan, "recorded-miss.json", file)
		if !fail.Has(err, codeFailed) || !strings.Contains(printed, "what the gate selected before the merge was not read") || !strings.Contains(printed, "testimpact: MISS "+start+": it failed in the recording of every test") {
			t.Errorf("selections that cannot be read (%s): %v, printed %q, want the recording held against its own plan", filepath.Base(file), err, printed)
		}
	}
}

func errorLines(printed string) []string {
	var lines []string
	for line := range strings.Lines(printed) {
		if strings.HasPrefix(line, "::error") {
			lines = append(lines, strings.TrimSuffix(line, "\n"))
		}
	}
	return lines
}

// Which pull requests a failed test is held against: the test passed where
// a run of the gate selected it and that pull request landed, so only the
// landings after the newest such run can have broken it unseen.
func TestAFailedTestIsHeldAgainstTheLandingsAfterTheLastThatSelectedIt(t *testing.T) {
	t.Parallel()
	const test, other = "libs/host/internal/store TestAWaiverIsStored", "libs/host/internal/store TestAnother"
	picks := func(run int64, ids ...string) map[string]gateSelection {
		return map[string]gateSelection{"libs/host": {Run: run, Mode: testimpact.ModePicked, Tests: 120, Changed: 3, Picks: ids, Unreached: []string{"db/migrations/0412_waivers.sql"}, UnreachedMore: 2}}
	}
	all := map[string]gateSelection{"libs/host": {Run: 7, Mode: testimpact.ModeFull, Tests: 120, Changed: 9}}
	elsewhere := map[string]gateSelection{"e2e": {Run: 8, Mode: testimpact.ModeFull, Tests: 240}}
	land := func(number int, selections map[string]gateSelection) landing {
		return landing{Commit: strings.Repeat(string(rune('a'+number%6)), 40), PullRequest: number, Runs: []int64{int64(number)}, Conclusion: "success", Selections: selections}
	}
	unread := landing{Commit: strings.Repeat("9", 40), PullRequest: 9, Problem: "testimpact.fetch: GitHub answered 502"}
	cancelled := landing{Commit: strings.Repeat("8", 40), Runs: []int64{80}, Conclusion: "cancelled", Selections: elsewhere}
	for _, c := range []struct {
		name     string
		landings []landing
		class    string
		left     []string
		said     string
	}{
		{
			"the newest run selected it",
			[]landing{land(1, picks(1, other)), land(2, picks(2, test))},
			classSelected, nil,
			"the gate's merge-queue run 2 of #2 selected it: a flake, or a fault of the queue",
		},
		{
			"the newest run ran every test",
			[]landing{land(1, picks(1, other)), land(2, all)},
			classSelected, nil,
			"the gate's merge-queue run 7 of #2 selected it: a flake, or a fault of the queue",
		},
		{
			"an older run selected it and the newer ones left it out",
			[]landing{land(1, picks(1, test)), land(2, picks(2, other)), land(3, picks(3))},
			classMiss,
			[]string{"#3", "#2"},
			"#3: run 3 picked 0 of 120 tests of libs/host for 3 changed files, and not this one (changed files that reached no test: db/migrations/0412_waivers.sql and 2 more); " +
				"#2: run 2 picked 1 of 120 tests of libs/host for 3 changed files, and not this one (changed files that reached no test: db/migrations/0412_waivers.sql and 2 more)",
		},
		{
			"no run planned the module's tests",
			[]landing{land(1, elsewhere), cancelled},
			classMiss,
			[]string{"commit 888888888888", "#1"},
			"commit 888888888888: run 80, which ended as cancelled, kept no plan of libs/host: no job planned the module's tests for the change; #1: run 1 kept no plan of libs/host: no job planned the module's tests for the change",
		},
		{
			"the newest landing's selection is not known",
			[]landing{land(1, picks(1, other)), unread},
			classUnjudged, nil,
			"what the gate selected for #9 is not known: testimpact.fetch: GitHub answered 502",
		},
		{
			"an older landing's selection is not known",
			[]landing{unread, land(2, picks(2, other))},
			classMiss,
			[]string{"#2"},
			"#2: run 2 picked 1 of 120 tests of libs/host for 3 changed files, and not this one (changed files that reached no test: db/migrations/0412_waivers.sql and 2 more)",
		},
		{
			"nothing landed", nil, classSelected, nil,
			"nothing landed since every test of the module was last recorded: a flake, or a test that was red before",
		},
	} {
		head := strings.Repeat("f", 40)
		read := selectionsRead{Head: head, Landings: c.landings, After: map[string]int{"libs/host": len(c.landings)}}
		data, err := json.Marshal(read)
		if err != nil {
			t.Fatalf("%s: write the selections: %v", c.name, err)
		}
		file := filepath.Join(t.TempDir(), "selections.json")
		if err := os.WriteFile(file, data, 0o600); err != nil {
			t.Fatalf("%s: write the selections: %v", c.name, err)
		}
		whole := &recordingPlan{Plan: testimpact.Plan{Module: "libs/host"}}
		held, problem := holdAgainst(file, whole, recordedTests{Commit: head, Failed: []string{test}}, fixtureConfig(t).GateName())
		if held == nil || len(held.verdicts) != 1 {
			t.Errorf("%s: held = %+v, %q, want one verdict", c.name, held, problem)
			continue
		}
		v := held.verdicts[0]
		var left, rules []string
		for _, l := range v.left {
			left = append(left, l.landing.name())
			rules = append(rules, l.landing.name()+": "+l.rule)
		}
		said := v.why
		if v.class == classMiss {
			said = strings.Join(rules, "; ")
		}
		if v.class != c.class || !slices.Equal(left, c.left) || said != c.said {
			t.Errorf("%s: %s, left out by %q, saying %q, want %s, left out by %q, saying %q", c.name, v.class, left, said, c.class, c.left, c.said)
		}
	}
	// A module that had no map before has nothing its failures are held
	// against, and says so.
	file := filepath.Join(t.TempDir(), "selections.json")
	if err := os.WriteFile(file, []byte(`{"head": "`+strings.Repeat("f", 40)+`", "landings": [], "after": {}}`), 0o600); err != nil {
		t.Fatalf("write the selections: %v", err)
	}
	held, _ := holdAgainst(file, &recordingPlan{Plan: testimpact.Plan{Module: "libs/host"}}, recordedTests{Commit: strings.Repeat("f", 40), Failed: []string{test}}, fixtureConfig(t).GateName())
	if held == nil || len(held.verdicts) != 1 || held.verdicts[0].class != classUnjudged {
		t.Errorf("a module without a map before: %+v, want its failure not judged", held)
	}
}

// A workflow command's data may hold no line end and no bare percent sign.
func TestAnErrorLineIsOneLineToTheRunner(t *testing.T) {
	t.Parallel()
	if got, want := commandData("a 100% miss\r\nof two lines"), "a 100%25 miss%0D%0Aof two lines"; got != want {
		t.Errorf("commandData = %q, want %q", got, want)
	}
}
