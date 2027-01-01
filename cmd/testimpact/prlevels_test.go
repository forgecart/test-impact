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
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// The map commit of the shared level files of these tests, and the head
// branch of the pull request #12 they read the runs of.
const (
	ownMapCommit = "0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d0d"
	ownHeadRef   = "cart-sessions"
	ownPR        = 12
)

// gateGitHub answers as GitHub's REST API does for the runs and artifacts
// it holds, without the network, and keeps every request it was asked, in
// order. Its lists of runs hold every run it has, whatever the query asks
// for: the command must pass over what is not the pull request's own.
type gateGitHub struct {
	t     *testing.T
	runs  []fakeGateRun
	asked []string
}

// fakeGateRun is one run of the fake and what its jobs kept.
type fakeGateRun struct {
	id         int64
	event      string
	branch     string
	path       string
	repo       string
	conclusion string
	attempts   int
	prs        []int
	// ended are the conclusions of its earlier attempts, by attempt.
	ended map[int]string
	// kept are its selection artifacts.
	kept []keptArtifact
}

// keptArtifact is one selection artifact of a run: the plan of e2e of the
// map commit, and the verdict beside it where tests says one.
type keptArtifact struct {
	attempt int
	expired bool
	// module is the plan's module: e2e where empty.
	module string
	// tests are the verdict's failures as "<class>" or "<class> unpicked";
	// nil for an artifact without a verdict.
	tests []string
	// narrowed says that the plan is narrowed to the tests related to its change.
	narrowed bool
	// at is when it was kept: by default 30 s and more after its run was
	// made, in the order of the run's artifacts.
	at string
}

// createdAt is when the fake made a run: id minutes into the day, so that
// a later id is a later run.
func createdAt(id int64) string {
	return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(id) * time.Minute).Format(time.RFC3339)
}

// pullRun is a gate run of a pull request of the head branch.
func pullRun(id int64, conclusion string, kept ...keptArtifact) fakeGateRun {
	return fakeGateRun{id: id, event: "pull_request", branch: ownHeadRef, path: ".github/workflows/ci.yml", repo: "owner/repo", conclusion: conclusion, attempts: 1, prs: []int{ownPR}, kept: kept}
}

// queueRun is a merge-queue run of a pull request on main.
func queueRun(id int64, pr int, conclusion string, kept ...keptArtifact) fakeGateRun {
	return fakeGateRun{id: id, event: "merge_group", branch: "gh-readonly-queue/main/pr-" + strconv.Itoa(pr) + "-1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c", path: ".github/workflows/ci.yml", repo: "owner/repo", conclusion: conclusion, attempts: 1, kept: kept}
}

// planned is an artifact of the first attempt with a plan of e2e and a
// verdict of the failures given, none for a verdict of no failure; nil
// failures is no verdict.
func planned(tests ...string) keptArtifact {
	return keptArtifact{attempt: 1, tests: tests}
}

// withVerdict is the artifact of a plan with an empty verdict.
var withVerdict = []string{}

func (g *gateGitHub) RoundTrip(r *http.Request) (*http.Response, error) {
	g.asked = append(g.asked, r.URL.Path+"?"+r.URL.RawQuery)
	answer := func(status int, body []byte) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), Header: http.Header{}, Request: r}, nil
	}
	if r.Header.Get("Authorization") != "Bearer token-of-the-test" || r.URL.Host != "api.github.com" {
		return answer(http.StatusUnauthorized, nil)
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/repos/owner/repo/actions/"), "/")
	switch {
	case r.URL.Path == "/repos/owner/repo/actions/workflows/ci.yml/runs":
		var list []map[string]any
		newest := slices.Clone(g.runs)
		slices.SortStableFunc(newest, func(a, b fakeGateRun) int { return int(b.id - a.id) })
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		from, to := min(max(page-1, 0)*100, len(newest)), min(max(page, 0)*100, len(newest))
		{
			for _, run := range newest[from:to] {
				var prs []map[string]any
				for _, n := range run.prs {
					prs = append(prs, map[string]any{"number": n})
				}
				list = append(list, map[string]any{
					"id": run.id, "path": run.path, "event": run.event, "head_branch": run.branch, "conclusion": run.conclusion,
					"run_attempt": run.attempts, "created_at": createdAt(run.id),
					"repository": map[string]any{"full_name": run.repo}, "pull_requests": prs,
				})
			}
		}
		return answer(http.StatusOK, g.json(map[string]any{"total_count": len(list), "workflow_runs": list}))
	case len(parts) == 3 && parts[0] == "runs" && parts[2] == "artifacts":
		run := g.run(parts[1])
		if run == nil {
			return answer(http.StatusNotFound, nil)
		}
		var list []map[string]any
		for i, a := range run.kept {
			at := a.at
			if at == "" {
				at = strings.Replace(createdAt(run.id), ":00Z", fmt.Sprintf(":%02dZ", 30+i), 1)
			}
			list = append(list, map[string]any{"id": run.id*10 + int64(i), "name": fmt.Sprintf("test-impact-selection-e2e-e2e-%d", a.attempt), "expired": a.expired, "created_at": at})
		}
		list = append(list, map[string]any{"id": run.id*10 + 9, "name": "test-impact-plans", "expired": true, "created_at": "2026-12-01T09:00:00Z"})
		return answer(http.StatusOK, g.json(map[string]any{"total_count": len(list), "artifacts": list}))
	case len(parts) == 4 && parts[0] == "runs" && parts[2] == "attempts":
		run := g.run(parts[1])
		attempt, _ := strconv.Atoi(parts[3])
		if run == nil || attempt < 1 || attempt >= run.attempts {
			return answer(http.StatusNotFound, nil)
		}
		return answer(http.StatusOK, g.json(map[string]any{"id": run.id, "run_attempt": attempt, "conclusion": run.ended[attempt]}))
	case len(parts) == 3 && parts[0] == "artifacts" && parts[2] == "zip":
		id, _ := strconv.ParseInt(parts[1], 10, 64)
		run := g.run(strconv.FormatInt(id/10, 10))
		if run == nil || int(id%10) >= len(run.kept) {
			return answer(http.StatusNotFound, nil)
		}
		return answer(http.StatusOK, g.zip(run.kept[id%10]))
	}
	return answer(http.StatusNotFound, nil)
}

func (g *gateGitHub) run(id string) *fakeGateRun {
	for i := range g.runs {
		if strconv.FormatInt(g.runs[i].id, 10) == id {
			return &g.runs[i]
		}
	}
	return nil
}

func (g *gateGitHub) json(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		g.t.Fatalf("answer: %v", err)
	}
	return data
}

// zip is the archive of an artifact: the plan of its module, and the
// verdict beside it where it has one.
func (g *gateGitHub) zip(a keptArtifact) []byte {
	module := a.module
	if module == "" {
		module = "e2e"
	}
	var archive bytes.Buffer
	zipped := zip.NewWriter(&archive)
	put := func(name string, v any) {
		file, err := zipped.Create(name)
		if err != nil {
			g.t.Fatalf("zip: %v", err)
		}
		if _, err := file.Write(g.json(v)); err != nil {
			g.t.Fatalf("zip: %v", err)
		}
	}
	plan := testimpact.Plan{Module: module, MapCommit: ownMapCommit, Mode: testimpact.ModePicked, Tests: 2, Picks: []testimpact.Pick{{Package: module + "/a", Name: "TestF"}}}
	if a.narrowed {
		plan.Related = &testimpact.RelatedLeft{Services: []string{"a"}, Picked: 2, LeftOut: []string{module + "/b TestG"}}
	}
	put(module+".plan.json", plan)
	if a.tests != nil {
		v := verdictFile{Format: verdictFormat, Module: module, MapCommit: ownMapCommit, Rerun: 1, Base: testimpact.BaseKnown}
		for i, test := range a.tests {
			class, unpicked := strings.CutSuffix(test, " unpicked")
			v.Tests = append(v.Tests, verdictTest{ID: fmt.Sprintf("%s/a Test%d", module, i), Class: class, Picked: !unpicked})
		}
		put(module+".verdict.json", v)
	}
	if err := zipped.Close(); err != nil {
		g.t.Fatalf("zip: %v", err)
	}
	return archive.Bytes()
}

// ownTrust is a trust section in shadow whose sometimes and stale may
// narrow one level, with the pull request's own level moved as pr says.
func ownTrust(t *testing.T, pr string) string {
	t.Helper()
	return shadowConfig(t, "{mode: shadow, ladders: {sometimes: [package, function], stale: [db+came, came]}, pr: "+pr+"}")
}

// sharedAtFloor is the shared level file of e2e with sometimes and stale
// at their floors.
var sharedAtFloor = `{"format": 1, "module": "e2e", "mapCommit": "` + ownMapCommit + `", "levels": {"e2e": {"sometimes": {"level": "function"}, "stale": {"level": "came"}}}}`

// prLevelsRun runs prlevels for #12 through the fake, with the config and
// the shared level file given, and returns what it printed, the own file
// (nil where none was written) and the error.
func prLevelsRun(t *testing.T, g *gateGitHub, config, shared string, args ...string) (string, *ownFile, error) {
	t.Helper()
	dir := t.TempDir()
	sharedFile := filepath.Join(dir, "e2e.levels.json")
	if shared != "" {
		if err := os.WriteFile(sharedFile, []byte(shared), 0o600); err != nil {
			t.Fatalf("write the shared level file: %v", err)
		}
	}
	out := filepath.Join(dir, "e2e.own.json")
	getenv := func(name string) string {
		if name == tokenVariable {
			return "token-of-the-test"
		}
		return ""
	}
	var stdout bytes.Buffer
	args = append([]string{"prlevels", "-config", config, "-root", dir, "-repo", "owner/repo", "-pr", strconv.Itoa(ownPR), "-head-ref", ownHeadRef, "-shared", sharedFile, "-out", out}, args...)
	err := command(context.Background(), args, world{getenv: getenv, transport: g, clock: clock.NewFake(theDay)}, &stdout, io.Discard)
	data, readErr := os.ReadFile(out)
	if readErr != nil {
		return stdout.String(), nil, err
	}
	var own ownFile
	if jsonErr := json.Unmarshal(data, &own); jsonErr != nil {
		t.Fatalf("read the own file: %v\n%s", jsonErr, data)
	}
	return stdout.String(), &own, err
}

// ownOf is the own level of e2e in the file, as plan prints levels.
func ownOf(t *testing.T, own *ownFile) string {
	t.Helper()
	if own == nil {
		t.Fatalf("no own file was written")
	}
	var l testimpact.Levels
	for rule, level := range own.Levels["e2e"] {
		l = l.With(rule, level)
	}
	if len(own.Levels["e2e"]) != len((testimpact.Trust{}).Rules()) {
		t.Errorf("the own file names %d rules under e2e, want every rule: %v", len(own.Levels["e2e"]), own.Levels)
	}
	return levelText(l)
}

// eventsOf are the classes of the file's events, "<run>/<attempt> <event> <class>".
func eventsOf(own *ownFile) []string {
	var out []string
	for _, e := range own.Events {
		out = append(out, fmt.Sprintf("%d/%d %s %s", e.Run, e.Attempt, e.Event, e.Class))
	}
	return out
}

// The replay of a pull request's own gate runs, oldest first, one attempt
// at a time: an own red resets, or steps by steps; a flake, an inherited
// or nontest failure, one that is not judged, a cancelled run and a missing
// verdict move nothing; onGreen step, shared and stay each do what they
// say; and a merge-queue run counts as the pull request's own.
func TestPrLevelsReplaysThePullRequestsOwnRuns(t *testing.T) {
	t.Parallel()
	const atFloor = "sometimes=function,stale=came"
	ownRed := planned("own")
	for _, c := range []struct {
		name    string
		pr      string
		runs    []fakeGateRun
		want    string
		classes []string
	}{
		{"an own red resets", "{onRed: reset}",
			[]fakeGateRun{pullRun(101, "failure", ownRed)}, "widest", []string{"101/1 pull_request own"}},
		{"step with steps 2", "{onRed: step, steps: 2}",
			[]fakeGateRun{pullRun(101, "failure", ownRed)}, "widest", []string{"101/1 pull_request own"}},
		{"an own red counts beside failures that are not judged", "{onRed: reset}",
			[]fakeGateRun{pullRun(101, "failure", planned("unjudged", "own", "unjudged"))}, "widest", []string{"101/1 pull_request own"}},
		{"flake, inherited, nontest, unjudged, unpicked, cancelled and a missing verdict move nothing", "{onRed: reset}",
			[]fakeGateRun{
				pullRun(101, "failure", planned("flake")),
				pullRun(102, "failure", planned("inherited", "flake")),
				pullRun(103, "failure", planned("nontest")),
				pullRun(104, "failure", planned("own unpicked")),
				pullRun(105, "cancelled", planned()),
				pullRun(106, "failure", keptArtifact{attempt: 1}),
				pullRun(107, "failure"),
				pullRun(108, "failure", planned("flake", "nontest", "own unpicked", "unjudged")),
			}, atFloor,
			[]string{"101/1 pull_request flake", "102/1 pull_request inherited", "103/1 pull_request nontest", "104/1 pull_request unpicked", "105/1 pull_request cancelled", "106/1 pull_request none", "107/1 pull_request none", "108/1 pull_request unjudged"}},
		{"onGreen step goes one level back toward shared", "{onRed: reset, onGreen: step}",
			[]fakeGateRun{pullRun(101, "failure", ownRed), pullRun(102, "success", planned())}, atFloor,
			[]string{"101/1 pull_request own", "102/1 pull_request green"}},
		{"onGreen shared goes straight back", "{onRed: reset, onGreen: shared}",
			[]fakeGateRun{pullRun(101, "failure", ownRed), pullRun(102, "success", keptArtifact{attempt: 1})}, atFloor,
			[]string{"101/1 pull_request own", "102/1 pull_request green"}},
		{"onGreen stay keeps it wide", "{onRed: reset, onGreen: stay}",
			[]fakeGateRun{pullRun(101, "failure", ownRed), pullRun(102, "success", planned())}, "widest",
			[]string{"101/1 pull_request own", "102/1 pull_request green"}},
		{"a success that did not plan the module is no green", "{onRed: reset, onGreen: shared}",
			[]fakeGateRun{pullRun(101, "failure", ownRed), pullRun(102, "success", keptArtifact{attempt: 1, module: "web"})}, "widest",
			[]string{"101/1 pull_request own", "102/1 pull_request none"}},
		{"a merge-queue run counts", "{onRed: reset}",
			[]fakeGateRun{pullRun(101, "success", planned()), queueRun(102, ownPR, "failure", ownRed)}, "widest",
			[]string{"101/1 pull_request green", "102/1 merge_group own"}},
		{"oldest first", "{onRed: reset, onGreen: shared}",
			[]fakeGateRun{pullRun(102, "success", planned()), pullRun(101, "failure", ownRed)}, atFloor,
			[]string{"101/1 pull_request own", "102/1 pull_request green"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			g := &gateGitHub{t: t, runs: c.runs}
			printed, own, err := prLevelsRun(t, g, ownTrust(t, c.pr), sharedAtFloor)
			if err != nil {
				t.Fatalf("prlevels: %v\n%s", err, printed)
			}
			if got := ownOf(t, own); got != c.want {
				t.Errorf("own level %q, want %q\n%s", got, c.want, printed)
			}
			if got := eventsOf(own); !slices.Equal(got, c.classes) {
				t.Errorf("events %q, want %q", got, c.classes)
			}
			if own.Fallback != "" || own.PR != ownPR || own.Module != "e2e" || own.MapCommit != ownMapCommit || own.Format != ownFormat {
				t.Errorf("own file %+v, want #12 of e2e at the shared file's map commit, with no fallback", own)
			}
			if want := "testimpact: e2e: prlevels: #12: the own level is " + c.want + ", the shared level " + atFloor; !strings.Contains(printed, want) {
				t.Errorf("printed\n%s\nwant %q in it", printed, want)
			}
		})
	}
}

// trust.pr.reds is how many attempts with an own red, since the last green
// one, widen the own level. One attempt is one red, however many tests
// failed in it, and a cancelled one counts; each event says how many stood
// after it. With 1, or no key, the first red widens.
func TestPrLevelsWidensAtTheNumberOfRedsTheConfigSays(t *testing.T) {
	t.Parallel()
	const atFloor = "sometimes=function,stale=came"
	red := planned("own")
	for _, c := range []struct {
		name string
		pr   string
		runs []fakeGateRun
		// want is the own level and the reds standing after each attempt.
		want []string
	}{
		{"two reds", "{reds: 3}",
			[]fakeGateRun{pullRun(101, "failure", red), pullRun(102, "failure", red)},
			[]string{"1 " + atFloor, "2 " + atFloor}},
		{"three reds", "{reds: 3}",
			[]fakeGateRun{pullRun(101, "failure", red), pullRun(102, "failure", red), queueRun(103, ownPR, "failure", red)},
			[]string{"1 " + atFloor, "2 " + atFloor, "3 widest"}},
		{"a green run sets the count to 0", "{reds: 3}",
			[]fakeGateRun{pullRun(101, "failure", red), pullRun(102, "failure", red), pullRun(103, "success", planned()), pullRun(104, "failure", red)},
			[]string{"1 " + atFloor, "2 " + atFloor, "0 " + atFloor, "1 " + atFloor}},
		{"a flake alone leaves the count", "{reds: 3}",
			[]fakeGateRun{pullRun(101, "failure", red), pullRun(102, "failure", red), pullRun(103, "failure", planned("flake")), pullRun(104, "failure", red)},
			[]string{"1 " + atFloor, "2 " + atFloor, "2 " + atFloor, "3 widest"}},
		{"what moves nothing leaves the count", "{reds: 2}",
			[]fakeGateRun{
				pullRun(101, "failure", red),
				pullRun(102, "failure", planned("inherited")),
				pullRun(103, "failure", planned("nontest")),
				pullRun(104, "success", planned("unjudged")),
				pullRun(105, "cancelled", planned()),
				pullRun(106, "failure", keptArtifact{attempt: 1}),
				pullRun(107, "success", keptArtifact{attempt: 1, narrowed: true}),
				pullRun(108, "failure", red),
			},
			[]string{"1 " + atFloor, "1 " + atFloor, "1 " + atFloor, "1 " + atFloor, "1 " + atFloor, "1 " + atFloor, "1 " + atFloor, "2 widest"}},
		{"a cancelled run with an own red counts", "{reds: 3}",
			[]fakeGateRun{pullRun(101, "failure", red), pullRun(102, "failure", red), pullRun(103, "cancelled", red)},
			[]string{"1 " + atFloor, "2 " + atFloor, "3 widest"}},
		{"three failed tests in one attempt are one red", "{reds: 3}",
			[]fakeGateRun{pullRun(101, "failure", planned("own", "own", "own"))},
			[]string{"1 " + atFloor}},
		{"onGreen stay keeps it wide", "{reds: 3, onGreen: stay}",
			[]fakeGateRun{pullRun(101, "failure", red), pullRun(102, "failure", red), pullRun(103, "failure", red), pullRun(104, "success", planned())},
			[]string{"1 " + atFloor, "2 " + atFloor, "3 widest", "0 widest"}},
		{"reds 1", "{reds: 1, onGreen: shared}",
			[]fakeGateRun{pullRun(101, "failure", red), pullRun(102, "success", planned()), pullRun(103, "failure", red)},
			[]string{"1 widest", "0 " + atFloor, "1 widest"}},
		{"no key", "{onGreen: shared}",
			[]fakeGateRun{pullRun(101, "failure", red), pullRun(102, "success", planned()), pullRun(103, "failure", red)},
			[]string{"1 widest", "0 " + atFloor, "1 widest"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			printed, own, err := prLevelsRun(t, &gateGitHub{t: t, runs: c.runs}, ownTrust(t, c.pr), sharedAtFloor)
			if err != nil {
				t.Fatalf("prlevels: %v\n%s", err, printed)
			}
			level := ownOf(t, own)
			var got []string
			for _, e := range own.Events {
				got = append(got, fmt.Sprintf("%d %s", e.Reds, e.Levels))
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("reds and level after each attempt %q, want %q\n%s", got, c.want, printed)
			}
			if _, last, _ := strings.Cut(c.want[len(c.want)-1], " "); level != last {
				t.Errorf("own level %q, want %q", level, last)
			}
		})
	}
	// The output says how many stand, and how many it takes.
	g := &gateGitHub{t: t, runs: []fakeGateRun{pullRun(101, "failure", red)}}
	printed, _, err := prLevelsRun(t, g, ownTrust(t, "{reds: 3}"), sharedAtFloor)
	if want := "reds of its own since its last green run: 1, trust.pr.reds is 3: the own level is " + atFloor; err != nil || !strings.Contains(printed, want) {
		t.Errorf("%v: printed\n%s\nwant %q in it", err, printed, want)
	}
}

// The reds are counted for each module: two in one and one in another are
// no three.
func TestPrLevelsCountsTheRedsOfEachModuleByItself(t *testing.T) {
	t.Parallel()
	web := keptArtifact{attempt: 1, module: "web", tests: []string{"own"}}
	runs := []fakeGateRun{pullRun(101, "failure", planned("own")), pullRun(102, "failure", planned("own")), pullRun(103, "failure", web)}
	for module, want := range map[string][]int{"e2e": {1, 2, 2}, "web": {0, 0, 1}} {
		shared := strings.ReplaceAll(sharedAtFloor, `"e2e"`, `"`+module+`"`)
		printed, own, err := prLevelsRun(t, &gateGitHub{t: t, runs: runs}, ownTrust(t, "{reds: 3}"), shared)
		if err != nil || own == nil {
			t.Fatalf("%s: prlevels: %v\n%s", module, err, printed)
		}
		var reds []int
		for _, e := range own.Events {
			reds = append(reds, e.Reds)
		}
		if levels := own.Levels[module]; !slices.Equal(reds, want) || levels[testimpact.RuleSometimes] != "function" || levels[testimpact.RuleStale] != "came" {
			t.Errorf("%s: reds %v, levels %v; want %v and the shared level\n%s", module, reds, levels, want, printed)
		}
	}
}

// Each attempt of a run is read on its own: an earlier attempt's own red
// is not lost to a later attempt's green, and an earlier attempt that
// ended in success is green by what GitHub says of that attempt.
func TestPrLevelsReadsEachAttemptOfARun(t *testing.T) {
	t.Parallel()
	run := pullRun(101, "success", keptArtifact{attempt: 1, tests: []string{"own"}}, keptArtifact{attempt: 2, tests: withVerdict})
	run.attempts = 2
	run.ended = map[int]string{1: "failure"}
	g := &gateGitHub{t: t, runs: []fakeGateRun{run}}
	printed, own, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset, onGreen: stay}"), sharedAtFloor)
	if err != nil {
		t.Fatalf("prlevels: %v", err)
	}
	if got := ownOf(t, own); got != "widest" || !slices.Equal(eventsOf(own), []string{"101/1 pull_request own", "101/2 pull_request green"}) {
		t.Errorf("own %q, events %q; want the first attempt's red kept and the second green\n%s", got, eventsOf(own), printed)
	}
	// An earlier attempt is asked how it ended only where that can make it
	// green: here it was red already.
	if slices.ContainsFunc(g.asked, func(q string) bool { return strings.Contains(q, "/attempts/") }) {
		t.Errorf("asked %q, want no attempt asked how it ended", g.asked)
	}
	// A green first attempt, then a red second one.
	run = pullRun(101, "failure", keptArtifact{attempt: 1, tests: withVerdict}, keptArtifact{attempt: 2, tests: []string{"own"}})
	run.attempts = 2
	run.ended = map[int]string{1: "success"}
	g = &gateGitHub{t: t, runs: []fakeGateRun{run}}
	_, own, err = prLevelsRun(t, g, ownTrust(t, "{onRed: reset, onGreen: shared}"), sharedAtFloor)
	if err != nil || ownOf(t, own) != "widest" || !slices.Equal(eventsOf(own), []string{"101/1 pull_request green", "101/2 pull_request own"}) {
		t.Errorf("%v: own %q, events %q; want green then own", err, ownOf(t, own), eventsOf(own))
	}
	if !slices.Contains(g.asked, "/repos/owner/repo/actions/runs/101/attempts/1?") {
		t.Errorf("asked %q, want the first attempt asked how it ended", g.asked)
	}
}

// Two pull requests in one listing: an own red of one leaves the other at
// the shared level, and none of its artifacts is read for the other.
func TestPrLevelsReadsOnlyThePullRequestsOwnRuns(t *testing.T) {
	t.Parallel()
	other := pullRun(201, "failure", planned("own"))
	other.branch, other.prs = "another-branch", []int{13}
	runs := []fakeGateRun{other, queueRun(202, 13, "failure", planned("own")), pullRun(101, "success", planned())}
	g := &gateGitHub{t: t, runs: runs}
	printed, own, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset, onGreen: shared}"), sharedAtFloor)
	if err != nil {
		t.Fatalf("prlevels: %v", err)
	}
	if got := ownOf(t, own); got != "sometimes=function,stale=came" || !slices.Equal(eventsOf(own), []string{"101/1 pull_request green"}) {
		t.Errorf("#12: own %q, events %q; want the shared level, by its own run alone\n%s", got, eventsOf(own), printed)
	}
	for _, q := range g.asked {
		if strings.Contains(q, "/runs/20") || strings.Contains(q, "/artifacts/20") {
			t.Errorf("#12 asked %q, a run of #13", q)
		}
	}
	// #13 itself, on its own branch, is widened by its red.
	dir := t.TempDir()
	sharedFile := filepath.Join(dir, "e2e.levels.json")
	if err := os.WriteFile(sharedFile, []byte(sharedAtFloor), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	out := filepath.Join(dir, "own13.json")
	getenv := func(name string) string { return map[string]string{tokenVariable: "token-of-the-test"}[name] }
	g = &gateGitHub{t: t, runs: runs}
	if err := command(context.Background(), []string{"prlevels", "-config", ownTrust(t, "{onRed: reset}"), "-repo", "owner/repo", "-pr", "13", "-head-ref", "another-branch", "-shared", sharedFile, "-out", out}, world{getenv: getenv, transport: g}, io.Discard, io.Discard); err != nil {
		t.Fatalf("prlevels of #13: %v", err)
	}
	var thirteen ownFile
	if err := json.Unmarshal(mustRead(t, out), &thirteen); err != nil {
		t.Fatalf("read: %v", err)
	}
	if got := ownOf(t, &thirteen); got != "widest" || !slices.Equal(eventsOf(&thirteen), []string{"201/1 pull_request own", "202/1 merge_group own"}) {
		t.Errorf("#13: own %q, events %q; want its two reds", got, eventsOf(&thirteen))
	}
}

// Runs of another repository, workflow, event or branch are not read, nor
// a merge-queue run of another trunk or of a pull request whose number
// starts with this one's: none of their artifacts is asked for.
func TestPrLevelsReadsNoRunOfAnotherRepositoryWorkflowEventOrBranch(t *testing.T) {
	t.Parallel()
	red := planned("own")
	decoy := func(id int64, change func(*fakeGateRun)) fakeGateRun {
		r := pullRun(id, "failure", red)
		change(&r)
		return r
	}
	runs := []fakeGateRun{
		decoy(301, func(r *fakeGateRun) { r.repo = "another/repository" }),
		decoy(302, func(r *fakeGateRun) { r.path = ".github/workflows/record.yml" }),
		decoy(303, func(r *fakeGateRun) { r.path = ".github/workflows/other/ci.yml" }),
		decoy(304, func(r *fakeGateRun) { r.event = "push" }),
		decoy(305, func(r *fakeGateRun) { r.event = "workflow_dispatch" }),
		decoy(306, func(r *fakeGateRun) { r.branch = "another-branch" }),
		decoy(307, func(r *fakeGateRun) { r.prs = []int{13} }),
		decoy(308, func(r *fakeGateRun) { r.prs = nil }),
		queueRun(309, 120, "failure", red),
		queueRun(310, 1, "failure", red),
		decoy(311, func(r *fakeGateRun) {
			r.event, r.branch = "merge_group", "gh-readonly-queue/release/pr-12-1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c"
		}),
		decoy(312, func(r *fakeGateRun) { r.event, r.branch = "merge_group", ownHeadRef }),
		decoy(313, func(r *fakeGateRun) {
			r.event, r.branch = "push", "gh-readonly-queue/main/pr-12-1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c"
		}),
		pullRun(101, "success", planned()),
	}
	g := &gateGitHub{t: t, runs: runs}
	printed, own, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), sharedAtFloor)
	if err != nil {
		t.Fatalf("prlevels: %v", err)
	}
	if got := ownOf(t, own); got != "sometimes=function,stale=came" || !slices.Equal(eventsOf(own), []string{"101/1 pull_request green"}) {
		t.Errorf("own %q, events %q; want the shared level by run 101 alone\n%s", got, eventsOf(own), printed)
	}
	want := []string{
		"/repos/owner/repo/actions/workflows/ci.yml/runs?event=pull_request&branch=" + ownHeadRef + "&per_page=100&page=1",
		"/repos/owner/repo/actions/workflows/ci.yml/runs?event=merge_group&per_page=100&page=1",
		"/repos/owner/repo/actions/runs/101/artifacts?per_page=100&page=1",
		"/repos/owner/repo/actions/artifacts/1010/zip?",
	}
	if !slices.Equal(g.asked, want) {
		t.Errorf("asked\n%q\nwant\n%q", g.asked, want)
	}
}

// Where an artifact has expired, no run can be read or the request limit
// is reached, the own level is the shared level, and the file and the
// output say why. The limit is honoured to the request.
func TestPrLevelsFallsBackToTheSharedLevel(t *testing.T) {
	t.Parallel()
	const shared = "sometimes=function,stale=came"
	red := planned("own")
	expired := keptArtifact{attempt: 1, tests: []string{"own"}, expired: true}
	for _, c := range []struct {
		name, args, why string
		runs            []fakeGateRun
	}{
		{"an expired artifact", "", "the artifact test-impact-selection-e2e-e2e-1 of the run 100 has expired", []fakeGateRun{pullRun(100, "failure", expired), pullRun(101, "failure", red)}},
		{"no run", "", "no gate run of the pull request can be read", nil},
		{"the request limit", "-requests 4", "the limit of 4 requests to GitHub was reached", []fakeGateRun{pullRun(101, "failure", red), pullRun(102, "failure", red)}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			g := &gateGitHub{t: t, runs: c.runs}
			printed, own, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), sharedAtFloor, strings.Fields(c.args)...)
			if err != nil {
				t.Fatalf("prlevels: %v", err)
			}
			if got := ownOf(t, own); got != shared || !strings.Contains(own.Fallback, c.why) {
				t.Errorf("own %q, fallback %q, events %q; want the shared level and the fallback %q", got, own.Fallback, eventsOf(own), c.why)
			}
			if !strings.Contains(printed, "testimpact: e2e: prlevels: #12: the own level is the shared level, "+shared+": ") || !strings.Contains(printed, c.why) {
				t.Errorf("printed\n%s\nwant the fallback said", printed)
			}
		})
	}
	// Two runs need six requests: two lists of runs, then the artifacts and
	// one archive of each. Six read them; five stop at five, and fall back.
	runs := []fakeGateRun{pullRun(101, "failure", red), pullRun(102, "success", planned())}
	g := &gateGitHub{t: t, runs: runs}
	_, own, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), sharedAtFloor, "-requests", "6")
	if err != nil || own.Fallback != "" || len(g.asked) != 6 || ownOf(t, own) != "widest" {
		t.Errorf("-requests 6: %v, fallback %q, %d asked; want both runs read in 6", err, own.Fallback, len(g.asked))
	}
	// The events read before the limit are kept to audit by, and moved
	// nothing: run 101's red was read, run 102's archive was not.
	g = &gateGitHub{t: t, runs: runs}
	_, own, _ = prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), sharedAtFloor, "-requests", "5")
	if got := eventsOf(own); ownOf(t, own) != shared || !slices.Equal(got, []string{"101/1 pull_request own"}) || own.Events[0].Levels != "" || own.Events[0].Reds != 1 {
		t.Errorf("-requests 5: own %q, events %+v; want the shared level, with run 101's red kept and counted, and no level after it", ownOf(t, own), own.Events)
	}
	// An expired artifact met on the last request allowed is said to be
	// one, not the limit.
	g = &gateGitHub{t: t, runs: []fakeGateRun{pullRun(100, "failure", expired)}}
	_, own, _ = prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), sharedAtFloor, "-requests", "3")
	if len(g.asked) != 3 || !strings.Contains(own.Fallback, "has expired") || strings.Contains(own.Fallback, "limit") {
		t.Errorf("an expired artifact on the third of 3 requests: %d asked, fallback %q; want it said to have expired", len(g.asked), own.Fallback)
	}
	for limit := 1; limit < 6; limit++ {
		g = &gateGitHub{t: t, runs: runs}
		printed, own, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), sharedAtFloor, "-requests", strconv.Itoa(limit))
		if err != nil || len(g.asked) != limit || ownOf(t, own) != shared || !strings.Contains(own.Fallback, "the limit of "+strconv.Itoa(limit)+" requests") {
			t.Errorf("-requests %d: %v, %d asked, own %q, fallback %q; want exactly %d asked and the shared level\n%s", limit, err, len(g.asked), ownOf(t, own), own.Fallback, limit, printed)
		}
	}
	// A shared level at the widest of every rule asks GitHub nothing: no
	// run can move it.
	g = &gateGitHub{t: t, runs: runs}
	_, own, err = prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), `{"format": 1, "module": "e2e", "mapCommit": "`+ownMapCommit+`", "levels": {"e2e": {}}}`)
	if err != nil || len(g.asked) != 0 || ownOf(t, own) != "widest" || own.Fallback != "" {
		t.Errorf("a shared level at the widest: %v, asked %q, own %+v; want the widest and no request", err, g.asked, own)
	}
}

// prlevels needs its flags, a token and the trust mode; without a shared
// level file, with one of another format, or with one it sets aside as
// fetch -levels-out does (not JSON, or naming a rule or a level this
// version does not know), it writes none and plan -own takes the shared
// level.
func TestPrLevelsTakesItsInputs(t *testing.T) {
	t.Parallel()
	g := &gateGitHub{t: t}
	for _, c := range []struct {
		name, config, shared string
		args                 []string
		code                 fail.Code
		said                 string
	}{
		{"no pull request", "", sharedAtFloor, []string{"-pr", "0"}, entry.CodeUsage, ""},
		{"no limit", "", sharedAtFloor, []string{"-requests", "0"}, entry.CodeUsage, ""},
		{"a shared file that is not JSON", "", "not json", nil, "", "e2e.levels.json is set aside: testimpact.levels: read the level file "},
		{"a shared file of a rule this version does not know", "", strings.Replace(sharedAtFloor, `"stale"`, `"flaky"`, 1), nil, "",
			`e2e.levels.json names the rule "flaky" under "e2e": the rules are sometimes, stale, registration, startup, declUses, common: no own level file is written`},
		{"a shared file of a level this version does not know", "", strings.Replace(sharedAtFloor, `"came"`, `"block"`, 1), nil, "",
			`e2e.levels.json gives stale under "e2e" the level "block": its levels are db+came, came: no own level file is written`},
		{"no shared file", "", "", nil, "", "the shared level file "},
		{"a shared file of another format", "", `{"format": 2}`, nil, "", "is of format 2"},
		{"mode off", "{mode: off}", sharedAtFloor, nil, "", "trust.mode is off: no own level file is written"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			config := ownTrust(t, "{onRed: reset}")
			if c.config != "" {
				config = shadowConfig(t, c.config)
			}
			printed, own, err := prLevelsRun(t, g, config, c.shared, c.args...)
			switch {
			case c.code != "" && !fail.Has(err, c.code):
				t.Errorf("err %v, want %s", err, c.code)
			case c.code == "" && err != nil:
				t.Errorf("err %v, want none", err)
			case own != nil:
				t.Errorf("an own file %+v was written", own)
			case !strings.Contains(printed, c.said):
				t.Errorf("printed\n%s\nwant %q in it", printed, c.said)
			}
		})
	}
	if len(g.asked) != 0 {
		t.Errorf("asked %q, want nothing", g.asked)
	}
	// No token is the caller's fault.
	dir := t.TempDir()
	err := command(context.Background(), []string{"prlevels", "-config", ownTrust(t, "{}"), "-repo", "owner/repo", "-pr", "12", "-head-ref", "b", "-shared", filepath.Join(dir, "s.json"), "-out", filepath.Join(dir, "o.json")}, world{getenv: func(string) string { return "" }, transport: g}, io.Discard, io.Discard)
	if !fail.Has(err, entry.CodeUsage) {
		t.Errorf("without a token: %v, want %s", err, entry.CodeUsage)
	}
}

// ownLevelFile writes an own level file of e2e with the levels given.
func ownLevelFile(t *testing.T, levels map[testimpact.RuleID]string, fallback string) string {
	t.Helper()
	data, err := json.Marshal(ownFile{Format: ownFormat, PR: ownPR, Module: "e2e", MapCommit: firstCommit, Levels: map[string]map[testimpact.RuleID]string{"e2e": levels}, Fallback: fallback})
	if err != nil {
		t.Fatalf("write the own file: %v", err)
	}
	return levelFile(t, string(data))
}

// everyLadder is a trust section in shadow in which every rule may narrow
// to the last level of its ladder.
const everyLadder = "{mode: shadow, ladders: {sometimes: [package, function], stale: [db+came, came], registration: [readers+probe, readers], startup: [every-linker, probe], declUses: [transitive, direct]}}"

// plan -levels … -own … records the shared, the own and the effective
// levels, and the effective level of every rule is the wider of its shared
// and its own: when shared narrows after an own reset the own level stays,
// and when shared widens the effective level follows.
func TestPlanWithOwnJudgesEachRuleAtTheWiderOfSharedAndOwn(t *testing.T) {
	t.Parallel()
	shared := `{"format": 1, "module": "e2e", "mapCommit": "` + firstCommit + `", "levels": {"e2e": {"sometimes": {"level": "function"}, "stale": {"level": "db+came"}, "registration": {"level": "readers"}, "startup": {"level": "probe"}, "declUses": {"level": "transitive"}}}}`
	own := map[testimpact.RuleID]string{
		testimpact.RuleSometimes:    "package",      // shared narrowed after an own reset: own stays wider
		testimpact.RuleStale:        "came",         // shared widened: effective follows
		testimpact.RuleRegistration: "readers",      // the same
		testimpact.RuleStartup:      "every-linker", // own wider
		testimpact.RuleDeclUses:     "direct",       // own narrower
	}
	want := map[testimpact.RuleID]string{
		testimpact.RuleSometimes:    "package",
		testimpact.RuleStale:        "db+came",
		testimpact.RuleRegistration: "readers",
		testimpact.RuleStartup:      "every-linker",
		testimpact.RuleDeclUses:     "transitive",
	}
	c, file := sometimesClone(t)
	c.config = shadowConfig(t, everyLadder)
	ownFileName := ownLevelFile(t, own, "")
	printed, written := planBytes(t, c, "-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit, "-levels", levelFile(t, shared), "-own", ownFileName)
	var p testimpact.Plan
	if err := json.Unmarshal(written, &p); err != nil {
		t.Fatalf("read the plan: %v", err)
	}
	l := p.Levels
	if l == nil {
		t.Fatalf("no levels in the plan")
	}
	wantShared := map[testimpact.RuleID]string{
		testimpact.RuleSometimes: "function", testimpact.RuleStale: "db+came", testimpact.RuleRegistration: "readers", testimpact.RuleStartup: "probe", testimpact.RuleDeclUses: "transitive",
	}
	if !reflect.DeepEqual(l.Shared, wantShared) || !reflect.DeepEqual(l.Own, own) || !reflect.DeepEqual(l.Effective, want) {
		t.Errorf("shared %v, own %v, effective %v; want shared %v, own %v, effective %v", l.Shared, l.Own, l.Effective, wantShared, own, want)
	}
	for _, ladder := range (testimpact.Trust{}).Rules() {
		if got := testimpact.Wider(testimpact.Levels{}.With(ladder.Rule, l.Shared[ladder.Rule]), testimpact.Levels{}.With(ladder.Rule, l.Own[ladder.Rule])).Of(ladder.Rule); l.Effective[ladder.Rule] != got {
			t.Errorf("%s: effective %s, want the wider of %s and %s, %s", ladder.Rule, l.Effective[ladder.Rule], l.Shared[ladder.Rule], l.Own[ladder.Rule], got)
		}
	}
	if l.OwnFrom == nil || l.OwnFrom.PR != ownPR || l.OwnFrom.MapCommit != firstCommit || len(l.OwnFrom.SHA256) != 12 || l.OwnFrom.Problem != "" {
		t.Errorf("ownFrom %+v, want #12 at %s with its sha256", l.OwnFrom, firstCommit)
	}
	// sometimes at package picks TestG again: nothing is left out.
	if len(l.Dropped) != 0 || l.Picked != 2 {
		t.Errorf("dropped %v, picked %d; want nothing left out at the own sometimes=package", l.Dropped, l.Picked)
	}
	for _, line := range []string{
		"testimpact: e2e: levels (shadow): registration=readers: 2 of 2 tests would run",
		"testimpact: e2e: levels (shadow): the pull request's own level of #12: stale=came,registration=readers,declUses=direct; the shared level: sometimes=function,registration=readers,startup=probe; the plan is judged at the wider of the two\n",
	} {
		if !strings.Contains(string(printed), line) {
			t.Errorf("printed\n%s\nwant %q in it", printed, line)
		}
	}
	// Without -own the plan is as it was: no own, no ownFrom.
	_, written = planBytes(t, c, "-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit, "-levels", levelFile(t, shared))
	if strings.Contains(string(written), `"own"`) || strings.Contains(string(written), `"ownFrom"`) {
		t.Errorf("a plan without -own wrote own or ownFrom:\n%s", written)
	}
}

// An own file the plan cannot take leaves the own level at the shared one
// and says why; one that fell back says why it did; one that is not JSON,
// or that names a rule or a level this version does not know, is set aside
// and says why.
func TestPlanWithOwnTakesOnlyAnOwnFileOfItsModule(t *testing.T) {
	t.Parallel()
	shared := `{"format": 1, "module": "e2e", "mapCommit": "` + firstCommit + `", "levels": {"e2e": {"sometimes": {"level": "function"}}}}`
	write := func(t *testing.T, f ownFile) string {
		data, err := json.Marshal(f)
		if err != nil {
			t.Fatalf("write: %v", err)
		}
		return levelFile(t, string(data))
	}
	widest := map[testimpact.RuleID]string{testimpact.RuleSometimes: "package"}
	for _, c := range []struct {
		name    string
		file    func(t *testing.T) string
		problem string
		own     string
	}{
		{"none there", func(t *testing.T) string { return filepath.Join(t.TempDir(), "none.json") }, "is not there", "function"},
		{"another module", func(t *testing.T) string {
			return write(t, ownFile{Format: ownFormat, PR: ownPR, Module: "web", Levels: map[string]map[testimpact.RuleID]string{"web": widest}})
		}, "the own level file is of the module \"web\", not e2e", "function"},
		{"another format", func(t *testing.T) string {
			return write(t, ownFile{Format: 2, PR: ownPR, Module: "e2e", Levels: map[string]map[testimpact.RuleID]string{"e2e": widest}})
		}, "is of format 2", "function"},
		{"no scope key", func(t *testing.T) string {
			return write(t, ownFile{Format: ownFormat, PR: ownPR, Module: "e2e", Levels: map[string]map[testimpact.RuleID]string{"": widest}})
		}, "no levels for the scope key \"e2e\"", "function"},
		{"a fallback", func(t *testing.T) string {
			return ownLevelFile(t, map[testimpact.RuleID]string{testimpact.RuleSometimes: "function"}, "the limit of 60 requests to GitHub was reached")
		}, "the limit of 60 requests", "function"},
		{"another map commit is taken", func(t *testing.T) string {
			return write(t, ownFile{Format: ownFormat, PR: ownPR, Module: "e2e", MapCommit: secondCommit, Levels: map[string]map[testimpact.RuleID]string{"e2e": widest}})
		}, "", "package"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			cl, file := sometimesClone(t)
			cl.config = shadowConfig(t, "{mode: shadow, ladders: {sometimes: [package, function]}}")
			p, _ := cl.plan("-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit, "-levels", levelFile(t, shared), "-own", c.file(t))
			l := p.Levels
			if l == nil || l.OwnFrom == nil || !strings.Contains(l.OwnFrom.Problem, c.problem) || (c.problem == "") != (l.OwnFrom.Problem == "") {
				t.Fatalf("levels %+v, want the own problem %q", l, c.problem)
			}
			if l.Own[testimpact.RuleSometimes] != c.own || l.Effective[testimpact.RuleSometimes] != c.own {
				t.Errorf("own %v, effective %v; want sometimes at %s", l.Own, l.Effective, c.own)
			}
		})
	}
	for _, bad := range []struct{ text, why string }{
		{"not json", "read the own level file %s: "},
		{`{"format": 1, "pr": 12, "module": "e2e", "levels": {"e2e": {"sometimes": "block"}}}`, `the own level file %s gives sometimes under "e2e" the level "block": its levels are package, function`},
		{`{"format": 1, "pr": 12, "module": "e2e", "levels": {"e2e": {"flaky": "all"}}}`, `the own level file %s names the rule "flaky" under "e2e"`},
	} {
		t.Run(bad.text, func(t *testing.T) {
			t.Parallel()
			cl, file := sometimesClone(t)
			cl.config = shadowConfig(t, "{mode: shadow, ladders: {sometimes: [package, function]}}")
			own := levelFile(t, bad.text)
			p, _ := cl.plan("-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit, "-levels", levelFile(t, shared), "-own", own)
			l := p.Levels
			want := "the own level file " + own + " is set aside: " + string(testimpact.CodeLevels) + ": " + fmt.Sprintf(bad.why, own)
			if l == nil || l.OwnFrom == nil || !strings.HasPrefix(l.OwnFrom.Problem, want) || strings.Count(l.OwnFrom.Problem, string(testimpact.CodeLevels)) != 1 || l.OwnFrom.SHA256 != "" {
				t.Fatalf("levels %+v, want the own problem %q, its code once, and no file read from", l, want)
			}
			if l.Problem != "" || l.Own[testimpact.RuleSometimes] != "function" || l.Effective[testimpact.RuleSometimes] != "function" {
				t.Errorf("problem %q, own %v, effective %v; want sometimes at the shared level, function", l.Problem, l.Own, l.Effective)
			}
		})
	}
}

// prlevels writes what plan -own reads: the replay's own level judges the
// plan, and a shared level that narrows after it leaves it wide.
func TestPrLevelsWritesWhatPlanOwnReads(t *testing.T) {
	t.Parallel()
	g := &gateGitHub{t: t, runs: []fakeGateRun{pullRun(101, "failure", planned("own"))}}
	_, own, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), strings.ReplaceAll(sharedAtFloor, ownMapCommit, firstCommit))
	if err != nil || own == nil {
		t.Fatalf("prlevels: %v", err)
	}
	data, err := json.Marshal(own)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	c, file := sometimesClone(t)
	c.config = shadowConfig(t, "{mode: shadow, ladders: {sometimes: [package, function]}}")
	p, _ := c.plan("-module", "e2e", "-map", file, "-trunk", "trunk", "-base", secondCommit, "-levels", levelFile(t, atFunction), "-own", levelFile(t, string(data)))
	if l := p.Levels; l == nil || l.Effective[testimpact.RuleSometimes] != "package" || l.Shared[testimpact.RuleSometimes] != "function" || len(l.Dropped) != 0 {
		t.Errorf("levels %+v, want sometimes judged at the own package, over the shared function", l)
	}
}

// What moves nothing never brings a widened level back either: after an
// own red, a flake, an inherited, nontest or unpicked failure, one that is
// not judged, a cancelled run and a missing verdict each leave it at the
// widest, with onGreen shared. A success whose verdict holds a flake is
// green, and one that holds a picked test that is not judged is not: that
// test may be the pull request's own red. A cancelled run whose verdict
// holds an own red widens, for that red was found.
func TestPrLevelsMovesNothingButOnAnOwnRedOrASuccess(t *testing.T) {
	t.Parallel()
	const atFloor = "sometimes=function,stale=came"
	for _, c := range []struct {
		name string
		then fakeGateRun
		want string
	}{
		{"a flake", pullRun(102, "failure", planned("flake")), "widest"},
		{"an inherited failure", pullRun(102, "failure", planned("inherited")), "widest"},
		{"a nontest failure", pullRun(102, "failure", planned("nontest")), "widest"},
		{"an own failure the plan did not pick", pullRun(102, "failure", planned("own unpicked")), "widest"},
		{"a cancelled run", pullRun(102, "cancelled", planned()), "widest"},
		{"a missing verdict", pullRun(102, "failure", keptArtifact{attempt: 1}), "widest"},
		{"a run still going", pullRun(102, "", planned()), "widest"},
		{"a success with a flake", pullRun(102, "success", planned("flake")), atFloor},
		{"a failure that is not judged", pullRun(102, "failure", planned("unjudged")), "widest"},
		{"a success with a failure that is not judged", pullRun(102, "success", planned("flake", "unjudged")), "widest"},
		{"a success with one that is not judged and the plan did not pick", pullRun(102, "success", planned("unjudged unpicked")), atFloor},
		{"a success of a plan narrowed to the related tests", pullRun(102, "success", keptArtifact{attempt: 1, tests: withVerdict, narrowed: true}), "widest"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			g := &gateGitHub{t: t, runs: []fakeGateRun{pullRun(101, "failure", planned("own")), c.then}}
			printed, own, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset, onGreen: shared}"), sharedAtFloor)
			if err != nil || ownOf(t, own) != c.want {
				t.Errorf("%v: own %q, want %q\n%s", err, ownOf(t, own), c.want, printed)
			}
		})
	}
	g := &gateGitHub{t: t, runs: []fakeGateRun{pullRun(101, "cancelled", planned("own"))}}
	_, own, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), sharedAtFloor)
	if err != nil || ownOf(t, own) != "widest" || !slices.Equal(eventsOf(own), []string{"101/1 pull_request own"}) {
		t.Errorf("a cancelled run with an own red: %v, own %q, events %q; want it widened", err, ownOf(t, own), eventsOf(own))
	}
}

// What prlevels says of an attempt counts the failures that are not judged,
// where there are some.
func TestPrLevelsCountsTheFailuresThatAreNotJudged(t *testing.T) {
	t.Parallel()
	g := &gateGitHub{t: t, runs: []fakeGateRun{
		pullRun(101, "failure", planned("flake", "unjudged", "unjudged")), pullRun(102, "success", planned("unjudged")), pullRun(103, "failure", planned("flake")),
	}}
	printed, _, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), sharedAtFloor)
	if err != nil {
		t.Fatalf("prlevels: %v", err)
	}
	const holds = "its verdict holds no failed test of the pull request's own that the plan picked "
	for _, says := range []string{
		"run 101 attempt 1 (pull_request): unjudged: " + holds + "(0 unpicked, 0 inherited, 1 flake, 0 nontest, 2 unjudged); it ended as failure: ",
		"run 102 attempt 1 (pull_request): unjudged: " + holds + "(0 unpicked, 0 inherited, 0 flake, 0 nontest, 1 unjudged); it ended as success: ",
		"run 103 attempt 1 (pull_request): flake: " + holds + "(0 unpicked, 0 inherited, 1 flake, 0 nontest); it ended as failure: ",
	} {
		if !strings.Contains(printed, says) {
			t.Errorf("printed\n%s\nwant %q in it", printed, says)
		}
	}
}

// Two jobs of one attempt that each keep a plan of the module: one's own
// red is not hidden by the other's plan without a verdict, in either order.
func TestPrLevelsReadsEachArtifactOfAnAttemptOnItsOwn(t *testing.T) {
	t.Parallel()
	for _, kept := range [][]keptArtifact{{planned("own"), planned()}, {planned(), planned("own")}, {planned("flake"), {attempt: 1}, planned("own")}} {
		g := &gateGitHub{t: t, runs: []fakeGateRun{pullRun(101, "failure", kept...)}}
		_, own, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), sharedAtFloor)
		if err != nil || ownOf(t, own) != "widest" || !slices.Equal(eventsOf(own), []string{"101/1 pull_request own"}) {
			t.Errorf("%+v: %v, own %q, events %q; want the red of one job", kept, err, ownOf(t, own), eventsOf(own))
		}
	}
}

// Attempts are replayed in the order they ran: a run run again after a
// newer run comes after it, so its red is not undone by a green that came
// before it.
func TestPrLevelsReplaysAttemptsInTheOrderTheyRan(t *testing.T) {
	t.Parallel()
	old := pullRun(100, "failure", planned(), keptArtifact{attempt: 2, tests: []string{"own"}, at: createdAt(110)})
	old.attempts, old.ended = 2, map[int]string{1: "success"}
	g := &gateGitHub{t: t, runs: []fakeGateRun{old, pullRun(101, "success", planned())}}
	printed, own, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset, onGreen: shared}"), sharedAtFloor)
	if err != nil || ownOf(t, own) != "widest" || !slices.Equal(eventsOf(own), []string{"100/1 pull_request green", "101/1 pull_request green", "100/2 pull_request own"}) {
		t.Errorf("%v: own %q, events %q; want the re-run's red last\n%s", err, ownOf(t, own), eventsOf(own), printed)
	}
}

// The lists of runs are read page by page, newest first: every page of
// the pull request's own runs, and the merge queue's down to the first
// page older than its oldest pull request run; without one, the newest
// page alone.
func TestPrLevelsReadsTheListsOfRunsPageByPage(t *testing.T) {
	t.Parallel()
	var runs []fakeGateRun
	for id := int64(700); id < 1150; id++ {
		runs = append(runs, queueRun(id, 13, "failure"))
	}
	runs = slices.DeleteFunc(runs, func(r fakeGateRun) bool { return r.id == 900 || r.id == 950 })
	runs = append(runs, pullRun(900, "success", planned()), queueRun(950, ownPR, "failure", planned("own")))
	g := &gateGitHub{t: t, runs: runs}
	printed, own, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), sharedAtFloor, "-requests", "100")
	if err != nil || ownOf(t, own) != "widest" || !slices.Equal(eventsOf(own), []string{"900/1 pull_request green", "950/1 merge_group own"}) {
		t.Fatalf("%v: own %q, events %q; want the queue run on page 2 read\n%s", err, ownOf(t, own), eventsOf(own), printed)
	}
	list := func(query string, page int) string {
		return "/repos/owner/repo/actions/workflows/ci.yml/runs?" + query + "&per_page=100&page=" + strconv.Itoa(page)
	}
	pull, queue := "event=pull_request&branch="+ownHeadRef, "event=merge_group"
	want := []string{list(pull, 1), list(pull, 2), list(pull, 3), list(pull, 4), list(pull, 5), list(queue, 1), list(queue, 2), list(queue, 3)}
	if got := g.asked[:min(len(want), len(g.asked))]; !slices.Equal(got, want) {
		t.Errorf("asked\n%q\nwant first\n%q: page 3 of the queue's holds runs older than run 900, and is the last", got, want)
	}
	// Without a pull request run of its own, one page of the queue's.
	runs = slices.DeleteFunc(slices.Clone(runs), func(r fakeGateRun) bool { return r.id == 900 })
	g = &gateGitHub{t: t, runs: runs}
	if _, _, err := prLevelsRun(t, g, ownTrust(t, "{onRed: reset}"), sharedAtFloor, "-requests", "100"); err != nil {
		t.Fatalf("prlevels: %v", err)
	}
	if slices.Contains(g.asked, list(queue, 2)) || !slices.Contains(g.asked, list(queue, 1)) {
		t.Errorf("without a pull request run asked %q, want the queue's first page alone", g.asked)
	}
}

// The own level starts at the shared level clamped to the config's floors:
// a shared level narrower than a locked rule's floor is its widest, and no
// run is read.
func TestPrLevelsStartsAtTheSharedLevelClampedToTheFloors(t *testing.T) {
	t.Parallel()
	g := &gateGitHub{t: t, runs: []fakeGateRun{pullRun(101, "failure", planned("own"))}}
	_, own, err := prLevelsRun(t, g, shadowConfig(t, "{mode: shadow}"), sharedAtFloor)
	if err != nil || ownOf(t, own) != "widest" || len(g.asked) != 0 {
		t.Errorf("%v: own %q, asked %q; want the widest, and no request", err, ownOf(t, own), g.asked)
	}
}
