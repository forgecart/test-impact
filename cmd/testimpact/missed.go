// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// The net after the merge. Before a merge the gate runs the tests a change
// selects; after it, a workflow records every test of every module (plan
// -every). A test that fails there was either selected before the merge,
// and then it is a flake or a fault of the queue, or it was left out, and
// then the selection let a failure through: a MISS.
//
// What was selected is read where it was decided: each gate job keeps the
// plans it ran by as an artifact named <github.selectionArtifact><job>-
// <attempt>, one <module>.plan.json a module (and, where verdict judged the
// job's failures, a <module>.verdict.json beside it), and the merge queue's
// run of a pull request has the commit that landed as its head. selections
// reads them for every commit of the trunk since the recording before;
// backstop -selections holds the failed tests against them.

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
	"github.com/forgecart/test-impact/internal/secret"
)

// everyTest is why a plan asked with -every is of every test.
const everyTest = "the run after a merge records every test: the net for what a selection before the merge left out"

// afterMerge is what plan -every adds to a plan.
type afterMerge struct {
	// Since is the commit every test of the module was last recorded
	// together on: the recording is the first whole one after the landings
	// since it. Empty without a map before.
	Since string `json:"since,omitempty"`
	// Reasons says, for each test the rules picked for every file since the
	// map's commit, "<package> <name>", the first reason. A plan of every
	// test that a file no map can follow asked for has none.
	Reasons map[string]string `json:"reasons,omitempty"`
}

// wholeRecording turns the plan of a recording into one of every test, for
// the reason given, and returns what it was: the picks' reasons, and the
// commit the module's tests all last ran on (allRanAt).
func wholeRecording(g *git, m *testimpact.Map, result *testimpact.Plan, why string) afterMerge {
	whole := afterMerge{Since: allRanAt(g, m)}
	if result.Mode == testimpact.ModeFull {
		return whole
	}
	whole.Reasons = map[string]string{}
	for _, pick := range result.Picks {
		whole.Reasons[pick.Package+" "+pick.Name] = pick.Reason
	}
	result.Stead()
	result.Full = []string{why}
	return whole
}

// recordedWhole is the plan of a recording of every test, for the reason
// given, of which the rules were not asked what they would have picked (plan
// -instead=false). It says all that the recording is made by, and no Instead.
func recordedWhole(in testimpact.Input, why string) testimpact.Plan {
	p := testimpact.Plan{Module: in.Map.Module, MapCommit: in.Map.Commit, Mode: testimpact.ModeFull, Full: []string{why}, Notes: in.Proven.Notes(), Changed: len(in.Changes)}
	for _, names := range in.Tests {
		p.Tests += len(names)
	}
	for _, t := range in.Map.Tests {
		if contains(in.Tests[t.Package], t.Name) {
			p.Millis += t.Millis
		}
	}
	return p
}

// gateSelection is what one run of the gate selected of a module's tests.
type gateSelection struct {
	// Run is the run's number on GitHub.
	Run int64 `json:"run"`
	// Mode, MapCommit, Changed and Tests are the plan's own.
	Mode      string `json:"mode"`
	MapCommit string `json:"mapCommit,omitempty"`
	Changed   int    `json:"changed"`
	Tests     int    `json:"tests"`
	// Picks are the selected tests of a picked plan, "<package> <name>".
	Picks []string `json:"picks,omitempty"`
	// Levels are what the impact levels said of the plan, which levels
	// reads (sharedLevels); nil for a plan without them, and for one an
	// artifact kept before them.
	Levels *gateLevels `json:"levels,omitempty"`
	// Unreached are the first changed files that reached no test, and
	// UnreachedMore how many more there are.
	Unreached     []string `json:"unreached,omitempty"`
	UnreachedMore int      `json:"unreachedMore,omitempty"`
	// SeedStandIns are the tests the plan ran to answer for Seed in place
	// of others (testimpact.Plan.SeedStandIns).
	SeedStandIns []string `json:"seedStandIns,omitempty"`
	// Verdict is what verdict said of the job's failures, kept beside the
	// plan in the same artifact and of its map commit; nil where the job
	// kept none, or none this version reads (verdict.go). Like the plan, a
	// later attempt's takes the place of an earlier one's: a verdict of an
	// earlier attempt is not kept.
	Verdict *verdictFile `json:"verdict,omitempty"`
	// Variant is the variant whose pass the plan is of; "" for the plain pass, and
	// MetBy what its metBy left out of it (testimpact.Plan.MetBy).
	Variant string                `json:"variant,omitempty"`
	MetBy   *testimpact.MetByLeft `json:"metBy,omitempty"`
	// Related is what the plan's narrowing to the tests related to its change left out
	// (testimpact.Plan.Related): picked, and not run there.
	Related *testimpact.RelatedLeft `json:"related,omitempty"`
	// Variants are the plans of the variants' passes that the run kept beside the
	// plain pass's, by variant: a test that failed in one of these passes alone is
	// judged by the plan of it (of). Where a run kept none of the plain pass, one of
	// them stands in its place too.
	Variants map[string]gateSelection `json:"variants,omitempty"`
}

// gateLevels is what a gate plan's levels block said (testimpact.PlanLevels)
// that the shared level is moved by: the levels the plan was judged at, the
// tests they left out by rule, and each rule's next level.
type gateLevels struct {
	Effective  map[testimpact.RuleID]string               `json:"effective,omitempty"`
	Dropped    map[string][]string                        `json:"dropped,omitempty"`
	CombinedBy map[string][]testimpact.RuleID             `json:"combinedBy,omitempty"`
	Next       map[testimpact.RuleID]testimpact.NextLevel `json:"next,omitempty"`
}

// selects reports whether the run ran the test.
func (s gateSelection) selects(id string) bool {
	return s.Mode == testimpact.ModeFull || contains(s.Picks, id)
}

// narrowed reports whether the plan of a pass was narrowed to the tests related to
// its change (testimpact.Plan.Related).
func (s gateSelection) narrowed() bool {
	if s.Related != nil {
		return true
	}
	for _, variant := range s.Variants {
		if variant.Related != nil {
			return true
		}
	}
	return false
}

// landing is one commit of the trunk and what the gate's merge-queue run
// of it selected.
type landing struct {
	Commit  string `json:"commit"`
	Subject string `json:"subject,omitempty"`
	// PullRequest is the number the squashed commit's subject ends with.
	PullRequest int `json:"pullRequest,omitempty"`
	// Runs are the gate's merge-queue runs read, and Conclusion what the
	// newest of them ended as.
	Runs       []int64 `json:"runs,omitempty"`
	Conclusion string  `json:"conclusion,omitempty"`
	// Problem says why the selections of this commit are not known.
	Problem string `json:"problem,omitempty"`
	// Selections are the plans the runs kept, by module. A module without
	// one had no job that planned its tests.
	Selections map[string]gateSelection `json:"selections,omitempty"`
	// ByPullRequest is, for a landing no merge-queue run has (an admin
	// merge), what the gate's newest pull_request run of its pull
	// request's head commit kept, where selections -pull-request-runs read
	// it. Problem still says that no merge-queue run has it: backstop and
	// levels judge by merge-queue runs alone, and attribute by this too.
	ByPullRequest *pullRequestRun `json:"byPullRequest,omitempty"`
}

// pullRequestRun is the gate's newest pull_request run of a pull request's
// head commit, read for a landing without a merge-queue run.
type pullRequestRun struct {
	// Head is the pull request's head commit, and Run the newest run of
	// the gate's workflow file for a pull request with it as its head.
	Head       string `json:"head,omitempty"`
	Run        int64  `json:"run,omitempty"`
	Conclusion string `json:"conclusion,omitempty"`
	// Problem says why the run or its plans are not known.
	Problem string `json:"problem,omitempty"`
	// Selections are the plans the run kept, by module.
	Selections map[string]gateSelection `json:"selections,omitempty"`
}

// name is how a landing is named to a reader: its pull request, or its
// commit where the subject names none.
func (l landing) name() string {
	if l.PullRequest > 0 {
		return "#" + strconv.Itoa(l.PullRequest)
	}
	return "commit " + short(l.Commit)
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// selectionsRead is the file selections writes and backstop reads.
type selectionsRead struct {
	// Head is the commit the recording is of.
	Head string `json:"head"`
	// Landings are the commits of the trunk since the oldest recording
	// before, oldest first, Head last.
	Landings []landing `json:"landings"`
	// After says, by module, how many of the newest landings came after
	// the commit the module's tests were all last recorded on. A module
	// without a map before is not in it.
	After map[string]int `json:"after"`
	// Cut are the modules whose recording before is older than the
	// landings read: there are more landings than Landings holds.
	Cut []string `json:"cut,omitempty"`
}

// pullRequestOf finds the number a squashed commit's subject ends with.
var pullRequestOf = regexp.MustCompile(`\(#(\d+)\)$`)

// gateSelections reads what the gate's merge-queue runs selected for the
// landings since the recordings before. It fails only for what the caller
// got wrong (a flag, no token, a clone that does not answer): a commit
// whose run or artifacts GitHub does not hand over is written with the
// reason, and backstop then says that it could not judge by it.
func gateSelections(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact selections", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root")
	configFile := configFlag(flags)
	repo := flags.String("repo", "", "the repository, owner/name")
	api := flags.String("api", "https://api.github.com", "the base of GitHub's REST API")
	dir := flags.String("dir", "", "the directory of the recording's plans, one directory a module (plan -every -out <dir>/<module>/plan.json)")
	workflow := flags.String("workflow", "", "the workflow file whose merge-queue runs selected the tests (default: the config's github.gateWorkflow)")
	most := flags.Int("most", 30, "the most landings read: an older recording before is held against the newest of them only, and says so")
	requests := flags.Int("requests", 600, "the most requests to GitHub; the landings not read by then, the oldest, say so")
	atOnce := flags.Int("at-once", 1, "how many landings are read side by side, the newest first: each takes some seconds, for every plan its run kept is an artifact of its own")
	out := flags.String("out", "", "write the selections to this file as JSON")
	pullRequestRuns := flags.Bool("pull-request-runs", false, "for a landing no merge-queue run has (an admin merge), also read the gate's newest pull_request run of its pull request's head commit, which testimpact attribute judges the landing by; backstop and levels do not")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	base, err := url.Parse(*api)
	if err != nil || base.Host == "" || *repo == "" || *dir == "" || *out == "" || *most < 1 || *atOnce < 1 {
		return fail.New(entry.CodeUsage, "selections takes -repo owner/name, -dir <plans>, -out <file>, an -api URL, and -most and -at-once of at least 1")
	}
	cfg, err := readConfig(*configFile, *root)
	if err != nil {
		return err
	}
	if *workflow == "" {
		*workflow = cfg.GitHub.GateWorkflow
	}
	if *workflow == "" {
		return fail.New(entry.CodeUsage, "selections takes -workflow <file>, or the config's github.gateWorkflow: the workflow file whose merge-queue runs selected the tests")
	}
	token := secret.FromString(w.getenv(tokenVariable))
	defer token.Wipe()
	if token.IsEmpty() {
		return fail.New(entry.CodeUsage, "set "+tokenVariable+" to a token that may read the repository's runs and artifacts; a token is never a flag")
	}
	plans, err := filepath.Glob(filepath.Join(*dir, "*", "plan.json"))
	if err != nil {
		return fail.Wrap(err, entry.CodeUsage, "list the plans of "+*dir)
	}
	sort.Strings(plans)
	since := map[string]string{}
	for _, file := range plans {
		p, _, err := readRecordingPlan(file)
		if err != nil {
			return err
		}
		if p.Tests > 0 && p.Since != "" {
			since[p.Module] = p.Since
		}
	}
	// The trunk's newest commits, newest first: one more than the most
	// landings, so that a recording before exactly that far back is found.
	g := &git{ctx: ctx, root: *root, programs: w.programs}
	log, err := g.output("log", "--first-parent", "--format=%H%x09%s", "-n", strconv.Itoa(*most+1), "HEAD")
	if err != nil {
		return err
	}
	var trunk []landing
	for line := range strings.Lines(string(log)) {
		commit, subject, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "\t")
		if !isCommitID(commit) {
			continue
		}
		l := landing{Commit: commit, Subject: subject}
		if number := pullRequestOf.FindStringSubmatch(subject); number != nil {
			l.PullRequest, _ = strconv.Atoi(number[1])
		}
		trunk = append(trunk, l)
	}
	if len(trunk) == 0 {
		return fail.New(codeGit, "git log names no commit of HEAD")
	}
	read := selectionsRead{Head: trunk[0].Commit, After: map[string]int{}}
	need := 0
	for _, module := range slices.Sorted(maps.Keys(since)) {
		after := slices.IndexFunc(trunk, func(l landing) bool { return l.Commit == since[module] })
		if after < 0 {
			after = min(len(trunk), *most)
			read.Cut = append(read.Cut, module)
		}
		read.After[module] = after
		need = max(need, after)
	}
	read.Landings = slices.Clone(trunk[:need])
	slices.Reverse(read.Landings)
	reader := &gateReader{
		ctx: ctx, client: &http.Client{Transport: w.transport, Timeout: requestTimeout}, token: token, base: base, repo: *repo, workflow: *workflow, left: *requests,
		gate: cfg.GateName(), artifact: cfg.GitHub.SelectionArtifact, pullRequests: *pullRequestRuns,
	}
	// The newest first: a failed test is judged from the newest landing
	// back, and the requests may run out. Each is said in that order too, as
	// soon as it is read, whichever of those read side by side ends first.
	unread := 0
	landed := make([]chan struct{}, len(read.Landings))
	for i := range landed {
		landed[i] = make(chan struct{})
	}
	var next atomic.Int64
	next.Store(int64(len(read.Landings)))
	var reading sync.WaitGroup
	for range min(*atOnce, len(read.Landings)) {
		reading.Go(func() {
			for i := next.Add(-1); i >= 0; i = next.Add(-1) {
				l := &read.Landings[i]
				if err := reader.read(l); err != nil {
					l.Problem, l.Selections = err.Error(), nil
				}
				close(landed[i])
			}
		})
	}
	for i := len(read.Landings) - 1; i >= 0; i-- {
		<-landed[i]
		l := &read.Landings[i]
		if l.Problem != "" {
			unread++
			_, _ = fmt.Fprintf(stdout, "testimpact: selections: %s (%s): not read: %s\n", l.name(), short(l.Commit), l.Problem)
			if pr := l.ByPullRequest; pr != nil && pr.Problem != "" {
				_, _ = fmt.Fprintf(stdout, "testimpact: selections: %s (%s): its pull request's run not read either: %s\n", l.name(), short(l.Commit), pr.Problem)
			} else if pr != nil {
				_, _ = fmt.Fprintf(stdout, "testimpact: selections: %s (%s): the %s's pull_request run %d of its head %s kept the plans of %d modules, which attribute judges it by\n", l.name(), short(l.Commit), cfg.GateName(), pr.Run, short(pr.Head), len(pr.Selections))
			}
			continue
		}
		_, _ = fmt.Fprintf(stdout, "testimpact: selections: %s (%s): the %s's merge-queue run %s kept the plans of %d modules\n", l.name(), short(l.Commit), cfg.GateName(), runNames(l.Runs), len(l.Selections))
	}
	reading.Wait()
	_, _ = fmt.Fprintf(stdout, "testimpact: selections: %d landings since the recordings before of %d modules, %d of them not read; %d modules' recording before is older than the %d landings read\n", len(read.Landings), len(since), unread, len(read.Cut), *most)
	data, err := json.MarshalIndent(read, "", " ")
	if err != nil {
		return fail.Wrap(err, codeRead, "write the selections")
	}
	return writeFile(*out, data)
}

func runNames(runs []int64) string {
	names := make([]string, len(runs))
	for i, run := range runs {
		names[i] = strconv.FormatInt(run, 10)
	}
	return strings.Join(names, ", ")
}

// gateReader reads the gate's runs and their artifacts from GitHub.
type gateReader struct {
	ctx      context.Context
	client   *http.Client
	token    secret.Value
	base     *url.URL
	repo     string
	workflow string
	// left is how many requests may still be sent, and capped is set once
	// a request was refused for it. counting guards both: landings are read
	// side by side (selections -at-once).
	counting sync.Mutex
	left     int
	capped   bool
	// gate is how outputs name the CI check (names.gate), artifact what
	// the names of the artifacts of its jobs' plans start with
	// (github.selectionArtifact).
	gate, artifact string
	// pullRequests makes a landing without a merge-queue run read its pull
	// request's newest pull_request run (pullRequestRun).
	pullRequests bool
}

func (r *gateReader) get(target string) ([]byte, error) {
	var body []byte
	var err error
	for range tries {
		var again bool
		if body, again, err = r.ask(target); !again {
			break
		}
	}
	return body, err
}

// ask puts one question once (askGitHub); again says that the answer was
// GitHub's own trouble, which another try may not meet.
func (r *gateReader) ask(target string) (body []byte, again bool, err error) {
	if !r.count() {
		return nil, false, fail.New(codeFetch, "the limit of requests to GitHub was reached before this landing")
	}
	body, _, again, err = askGitHub(r.ctx, r.client, r.token, target)
	return body, again, err
}

// count takes one of the requests that may still be sent, false where none
// is left.
func (r *gateReader) count() bool {
	r.counting.Lock()
	defer r.counting.Unlock()
	if r.left <= 0 {
		r.capped = true
		return false
	}
	r.left--
	return true
}

// read fills a landing with the plans the gate's merge-queue runs of its
// commit kept. Only a run of this repository, of the gate's workflow file,
// for the merge queue, with the commit as its head, is read: an artifact's
// name is what any run can give itself.
func (r *gateReader) read(l *landing) error {
	runs, err := r.runs("merge_group", l.Commit)
	if err != nil {
		return err
	}
	l.Selections = map[string]gateSelection{}
	for _, run := range runs {
		l.Runs, l.Conclusion = append(l.Runs, run.ID), run.Conclusion
		if err := r.plans(run.ID, l.Selections); err != nil {
			return err
		}
	}
	if len(l.Runs) == 0 {
		l.Problem, l.Selections = "no merge-queue run of the "+r.gate+" has the commit as its head", nil
		if r.pullRequests && l.PullRequest > 0 {
			l.ByPullRequest = r.pullRequestRun(l.PullRequest)
		}
	}
	return nil
}

// gateRun is a run of the gate's workflow, as GitHub lists it.
type gateRun struct {
	ID         int64  `json:"id"`
	Path       string `json:"path"`
	Event      string `json:"event"`
	HeadSHA    string `json:"head_sha"`
	Conclusion string `json:"conclusion"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
}

// runs lists the runs of this repository, of the gate's workflow file, for
// the event, with the commit as their head, oldest first.
func (r *gateReader) runs(event, commit string) ([]gateRun, error) {
	listing, err := r.get(r.base.JoinPath("repos", r.repo, "actions", "runs").String() + "?event=" + event + "&per_page=100&head_sha=" + url.QueryEscape(commit))
	if err != nil {
		return nil, err
	}
	var list struct {
		Runs []gateRun `json:"workflow_runs"`
	}
	if err := json.Unmarshal(listing, &list); err != nil {
		return nil, fail.Wrap(err, codeFetch, "read the list of runs")
	}
	sort.Slice(list.Runs, func(i, j int) bool { return list.Runs[i].ID < list.Runs[j].ID })
	var runs []gateRun
	for _, run := range list.Runs {
		// A run's path may carry the ref it was read at: "<file>@<ref>".
		file, _, _ := strings.Cut(run.Path, "@")
		if file != r.workflow || run.Event != event || run.HeadSHA != commit || run.Repository.FullName != r.repo {
			continue
		}
		runs = append(runs, run)
	}
	return runs, nil
}

// pullRequestRun reads the gate's newest pull_request run of a pull
// request's head commit, and the plans it kept: what an admin merge, which
// has no merge-queue run, is judged by. What is not read is its Problem.
func (r *gateReader) pullRequestRun(number int) *pullRequestRun {
	pr := &pullRequestRun{}
	body, err := r.get(r.base.JoinPath("repos", r.repo, "pulls", strconv.Itoa(number)).String())
	if err != nil {
		pr.Problem = err.Error()
		return pr
	}
	var pull struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := json.Unmarshal(body, &pull); err != nil || !isCommitID(pull.Head.SHA) {
		pr.Problem = fmt.Sprintf("GitHub's answer names no head commit of #%d", number)
		return pr
	}
	pr.Head = pull.Head.SHA
	runs, err := r.runs("pull_request", pr.Head)
	if err != nil {
		pr.Problem = err.Error()
		return pr
	}
	if len(runs) == 0 {
		pr.Problem = "no pull_request run of the " + r.gate + " has the pull request's head " + short(pr.Head) + " as its head"
		return pr
	}
	newest := runs[len(runs)-1]
	pr.Run, pr.Conclusion, pr.Selections = newest.ID, newest.Conclusion, map[string]gateSelection{}
	if err := r.plans(newest.ID, pr.Selections); err != nil {
		pr.Problem, pr.Selections = err.Error(), nil
	}
	return pr
}

// plans reads the plans a run's jobs kept into selections, by module; a
// later attempt's plan of a module takes the place of an earlier one's.
func (r *gateReader) plans(run int64, selections map[string]gateSelection) error {
	kept, err := r.artifacts(run)
	if err != nil {
		return err
	}
	for _, a := range kept {
		if err := r.archive(run, a, selections); err != nil {
			return err
		}
	}
	return nil
}

// runArtifact is one artifact of a run, as GitHub lists it.
type runArtifact struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Expired   bool   `json:"expired"`
	CreatedAt string `json:"created_at"`
}

// artifacts lists the artifacts of a run whose names start with the
// selection artifact's, oldest first. One that has expired fails it.
func (r *gateReader) artifacts(run int64) ([]runArtifact, error) {
	var kept []runArtifact
	for page := 1; ; page++ {
		listing, err := r.get(r.base.JoinPath("repos", r.repo, "actions", "runs", strconv.FormatInt(run, 10), "artifacts").String() + "?per_page=100&page=" + strconv.Itoa(page))
		if err != nil {
			return nil, err
		}
		var list struct {
			Artifacts []runArtifact `json:"artifacts"`
		}
		if err := json.Unmarshal(listing, &list); err != nil {
			return nil, fail.Wrap(err, codeFetch, "read the list of artifacts")
		}
		for _, a := range list.Artifacts {
			if strings.HasPrefix(a.Name, r.artifact) {
				if a.Expired {
					return nil, fail.Newf(codeFetch, "the artifact %s of the run %d has expired", a.Name, run)
				}
				kept = append(kept, a)
			}
		}
		if len(list.Artifacts) < 100 {
			break
		}
	}
	// created_at is RFC 3339 in UTC: the later text is the later time.
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].CreatedAt < kept[j].CreatedAt })
	return kept, nil
}

// archive reads the plans one artifact of a run holds into selections, by
// module, each with the verdict beside it.
func (r *gateReader) archive(run int64, a runArtifact, selections map[string]gateSelection) error {
	archive, err := r.get(r.base.JoinPath("repos", r.repo, "actions", "artifacts", strconv.FormatInt(a.ID, 10), "zip").String())
	if err != nil {
		return err
	}
	unzipped, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return fail.Newf(codeFetch, "the artifact %s of the run %d is no zip archive", a.Name, run)
	}
	// A verdict is of the plan of its module and map commit beside it in
	// the same artifact, in whichever order the archive holds them; an
	// artifact without one reads as before. A verdict that does not read,
	// or is of another format, is passed over: it costs no plan.
	type pass struct{ module, variant string }
	planned, verdicts := map[pass]bool{}, map[pass]verdictFile{}
	for _, file := range unzipped.File {
		isVerdict := strings.HasSuffix(file.Name, ".verdict.json")
		if !isVerdict && !strings.HasSuffix(file.Name, ".plan.json") {
			continue
		}
		body, err := file.Open()
		if err != nil {
			return fail.Newf(codeFetch, "open %s of the artifact %s", file.Name, a.Name)
		}
		data, err := io.ReadAll(io.LimitReader(body, 256<<20))
		_ = body.Close()
		if err != nil {
			return fail.Newf(codeFetch, "read %s of the artifact %s", file.Name, a.Name)
		}
		if isVerdict {
			var v verdictFile
			if err := json.Unmarshal(data, &v); err == nil && v.Format == verdictFormat && v.Module != "" {
				verdicts[pass{v.Module, v.Variant}] = v
			}
			continue
		}
		var p testimpact.Plan
		if err := json.Unmarshal(data, &p); err != nil || p.Module == "" {
			return fail.Newf(codeFetch, "%s of the artifact %s is no plan", file.Name, a.Name)
		}
		keepSelection(selections, p.Module, selectionOf(run, p))
		planned[pass{p.Module, p.Variant}] = true
	}
	for at, v := range verdicts {
		if _, any := selections[at.module]; !any {
			continue
		}
		s := selections[at.module]
		if of, kept := s.Variants[at.variant]; kept && planned[at] && v.MapCommit == of.MapCommit {
			of.Verdict = &v
			s.Variants[at.variant] = of
		}
		if s.Variant == at.variant && planned[at] && v.MapCommit == s.MapCommit {
			s.Verdict = &v
		}
		selections[at.module] = s
	}
	return nil
}

// unreachedKept is how many of a plan's unreached files are kept.
const unreachedKept = 5

func selectionOf(run int64, p testimpact.Plan) gateSelection {
	s := gateSelection{Run: run, Mode: p.Mode, MapCommit: p.MapCommit, Changed: p.Changed, Tests: p.Tests, SeedStandIns: p.SeedStandIns, Variant: p.Variant, MetBy: p.MetBy, Related: p.Related}
	for _, pick := range p.Picks {
		s.Picks = append(s.Picks, pick.Package+" "+pick.Name)
	}
	sort.Strings(s.Picks)
	if l := p.Levels; l != nil {
		s.Levels = &gateLevels{Effective: l.Effective, Dropped: l.Dropped, CombinedBy: l.CombinedBy, Next: l.Next}
	}
	s.Unreached = p.Unreached
	if len(s.Unreached) > unreachedKept {
		s.Unreached, s.UnreachedMore = s.Unreached[:unreachedKept], len(s.Unreached)-unreachedKept
	}
	return s
}

// ---- holding a recording against the selections

// The classes of a failed test of the run after a merge.
const (
	// classMiss: the newest landings' runs of the gate left it out.
	classMiss = "miss"
	// classSelected: the newest landing's run selected it, or nothing
	// landed since it last ran: a flake, or a fault of the queue.
	classSelected = "selected"
	// classUnjudged: what the newest landing's run selected is not known.
	// It is a class of verdict's too (verdict.go).
	classUnjudged = "unjudged"
	// classRecordedOnly: the newest landings' runs left it out, and it
	// failed only when recorded: it passed under go test -run and failed
	// again under the recorder (recordedonly.go). No MISS, and no pass.
	classRecordedOnly = "recorded-only"
)

// leftOut is one landing whose run of the gate did not select a test, and
// the rule that left it out, in words.
type leftOut struct {
	landing landing
	rule    string
}

// verdict is what is said of one failed test.
type verdict struct {
	test  string
	class string
	// left are the landings that left the test out, newest first: any of
	// them may have broken it.
	left []leftOut
	// why says, for a test that is no miss, what makes it none; for a
	// miss, what the plan of every file since the map's commit says of it.
	why string
	// only is, for a test that failed only when recorded, how it ran
	// again.
	only recordedOnly
}

// heldAgainst is a module's recording after a merge held against what the
// gate selected before it.
type heldAgainst struct {
	module, since string
	// gate is how outputs name the CI check (names.gate).
	gate string
	// landings are those since the module's recording before, oldest
	// first; cut is set when there are more than were read.
	landings []landing
	cut      bool
	verdicts []verdict
	// ran says of a run whose rest ran plainly what of it was recorded and
	// what ran (plan -rest); "" for a recording of every test.
	ran string
	// seeds are how the recording's failed tests failed in Seed
	// (recordedTests.SeedFailures).
	seeds map[string]string
	// passes returns the variants in whose passes alone a test failed
	// (recordedTests.passesOf).
	passes func(id string) []string
	// classes are what attribute said of the failed tests, printed beside
	// each verdict (backstop -attribution); nil without it. They change no
	// verdict.
	classes map[string]testimpact.FailureClass
}

// holdAgainst judges the failed tests of a module's recording by the
// selections read; without a readable file it returns why.
func holdAgainst(file string, whole *recordingPlan, done recordedTests, gate string) (*heldAgainst, string) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, "no file " + filepath.Base(file)
	}
	var read selectionsRead
	if err := json.Unmarshal(data, &read); err != nil {
		return nil, filepath.Base(file) + " is no list of selections"
	}
	if read.Head != done.Commit {
		return nil, "the selections are of " + short(read.Head) + ", the recording of " + short(done.Commit)
	}
	held := &heldAgainst{module: whole.Module, since: whole.Since, gate: gate, cut: contains(read.Cut, whole.Module), seeds: done.SeedFailures, passes: done.passesOf}
	if done.Rest != nil {
		held.ran = done.Rest.ranText(len(done.Recorded))
	}
	after, known := read.After[whole.Module]
	if known && after <= len(read.Landings) {
		held.landings = read.Landings[len(read.Landings)-after:]
	}
	failed := slices.Clone(done.Failed)
	sort.Strings(failed)
	for _, id := range failed {
		v := verdict{test: id}
		switch {
		case !known:
			v.class, v.why = classUnjudged, "the module had no map before this recording: nothing says since when its tests had not all run"
		case len(held.landings) == 0:
			v.class, v.why = classSelected, "nothing landed since every test of the module was last recorded: a flake, or a test that was red before"
		default:
			held.judge(&v, whole)
		}
		if done.Rest != nil {
			if how, plainly := done.Rest.Failed[id]; plainly {
				v.why = strings.TrimSpace(v.why + " " + how.text(id))
			}
		}
		held.verdicts = append(held.verdicts, v)
	}
	return held, ""
}

// judge walks the landings from the newest: the test passed where a run of
// the gate selected it and that pull request landed, so only the landings
// after the newest such run can have broken it unseen. None after it: the
// test ran green on the very tree that landed last, and its failure now is
// a flake or a fault of the queue. One or more: each left it out, and that
// is a miss of those pull requests.
func (h *heldAgainst) judge(v *verdict, whole *recordingPlan) {
	for i := len(h.landings) - 1; i >= 0; i-- {
		l := h.landings[i]
		selection, planned := l.Selections[h.module]
		if h.passes != nil {
			selection = selection.of(v.test, h.passes(v.test))
		}
		switch {
		case l.Problem != "":
			if len(v.left) == 0 {
				v.class, v.why = classUnjudged, "what the "+h.gate+" selected for "+l.name()+" is not known: "+l.Problem
				return
			}
		case planned && selection.selects(v.test):
			if len(v.left) == 0 {
				v.class, v.why = classSelected, fmt.Sprintf("the %s's merge-queue run %d of %s selected it: a flake, or a fault of the queue", h.gate, selection.Run, l.name())
				return
			}
		default:
			v.left = append(v.left, leftOut{landing: l, rule: ruleOf(h.module, v.test, l, selection, planned)})
			continue
		}
		break
	}
	v.class = classMiss
	switch reason, picked := whole.reasonOf(v.test); {
	case picked:
		v.why = fmt.Sprintf("The plan of every file since the map's commit %s picks it (%s): the plan from the change's base is what left it out.", short(whole.MapCommit), reason)
	case whole.Instead != nil && contains(whole.Instead.Picks, v.test):
		v.why = fmt.Sprintf("The plan of every file since the map's commit %s picks it: the plan from the change's base is what left it out.", short(whole.MapCommit))
	case whole.Instead != nil, whole.Rest != nil && whole.Mode != testimpact.ModeFull:
		v.why = fmt.Sprintf("The plan of every file since the map's commit %s does not pick it either: no rule of the selection links those changes to this test.", short(whole.MapCommit))
	}
	// A stand-in for Seed answers for a test only in the run it ran in: the
	// gate's run that left this test out passed, the stand-in with it. One
	// that failed alike here is named, and the test stays a miss.
	if seed := h.seeds[v.test]; seed != "" {
		for _, left := range v.left {
			for _, standIn := range left.landing.Selections[h.module].SeedStandIns {
				if standIn != v.test && h.seeds[standIn] == seed {
					v.why = strings.TrimSpace(v.why + fmt.Sprintf(" The stand-in %s failed alike in the recording but passed in the %s (%s): %s.", standIn, h.gate, left.landing.name(), seed))
					return
				}
			}
		}
	}
}

// ruleOf says in words why a landing's run of the gate did not run a test: of one
// that failed in a variant's pass alone, by the plan of that pass.
func ruleOf(module, id string, l landing, selection gateSelection, planned bool) string {
	if !planned {
		ended := ""
		if l.Conclusion != "" && l.Conclusion != "success" {
			ended = ", which ended as " + l.Conclusion + ","
		}
		return fmt.Sprintf("run %s%s kept no plan of %s: no job planned the module's tests for the change", runNames(l.Runs), ended, module)
	}
	if said := selection.leftByMetBy(id); said != "" {
		return fmt.Sprintf("run %d: %s, and no level of a rule did", selection.Run, said)
	}
	if selection.Related.Holds(id) {
		return fmt.Sprintf("run %d picked it, and left it to a later run, for its plan was narrowed to the tests related to the change (plan -related)", selection.Run)
	}
	rule := fmt.Sprintf("run %d picked %d of %d tests of %s for %d changed files, and not this one", selection.Run, len(selection.Picks), selection.Tests, module, selection.Changed)
	if selection.Mode == testimpact.ModeEmpty {
		rule = fmt.Sprintf("run %d: the plan reached none of the %d tests of %s for %d changed files", selection.Run, selection.Tests, module, selection.Changed)
	}
	if len(selection.Unreached) > 0 {
		rule += " (changed files that reached no test: " + strings.Join(selection.Unreached, ", ")
		if selection.UnreachedMore > 0 {
			rule += fmt.Sprintf(" and %d more", selection.UnreachedMore)
		}
		rule += ")"
	}
	return rule
}

// missed are the tests that failed and that the selection had left out.
func (h *heldAgainst) missed() []string {
	var missed []string
	for _, v := range h.verdicts {
		if v.class == classMiss {
			missed = append(missed, v.test)
		}
	}
	return missed
}

// recordedOnly makes each miss that failed only when recorded (only, by
// "<package> <name>") no miss.
func (h *heldAgainst) recordedOnly(only map[string]recordedOnly) {
	for i, v := range h.verdicts {
		if o, ok := only[v.test]; ok && v.class == classMiss {
			h.verdicts[i].class, h.verdicts[i].only = classRecordedOnly, o
		}
	}
}

// rulesNamed is how many landings a miss names with their rule; the others
// are named alone.
const rulesNamed = 5

// print writes the comparison: to text, one "::error title=Missed by the
// selection::" line a missed test, which GitHub shows on the run, and one
// line for each other failed test; to mark, the same for the job's summary.
func (h *heldAgainst) print(text, mark *strings.Builder) {
	names := make([]string, len(h.landings))
	for i, l := range h.landings {
		names[i] = l.name()
	}
	landed := "nothing landed since"
	if len(names) > 0 {
		landed = fmt.Sprintf("%d landed since: %s", len(names), strings.Join(names, ", "))
		if h.cut {
			landed += ", and more that were not read"
		}
	}
	count := map[string]int{}
	for _, v := range h.verdicts {
		count[v.class]++
	}
	ran, last := "every test was recorded after the merge", "every test was last recorded together"
	if h.ran != "" {
		ran, last = h.ran, "every test last ran together"
	}
	_, _ = fmt.Fprintf(text, "testimpact: %s: backstop: %s; %s at %s, %s; held against what the %s's merge-queue runs selected: %d MISS, %d failed though selected, %d not judged%s\n",
		h.module, ran, last, orNone(short(h.since)), landed, h.gate, count[classMiss], count[classSelected], count[classUnjudged], onlyCount(count[classRecordedOnly]))
	_, _ = fmt.Fprintf(mark, "%s. %s at `%s`; %s. Held against what the %s's merge-queue runs selected before the merge: **MISS: %d** (a test that failed and that the newest pull requests' runs had left out), failed though selected: %d, not judged: %d%s.\n\n",
		upperFirst(ran), upperFirst(last), orNone(short(h.since)), landed, h.gate, count[classMiss], count[classSelected], count[classUnjudged], onlyCount(count[classRecordedOnly]))
	for _, v := range h.verdicts {
		class := classTag(h.classes, v.test)
		switch v.class {
		case classMiss:
			said := h.missText(v)
			_, _ = fmt.Fprintf(text, "::error title=Missed by the selection::%s\n", commandData(said))
			_, _ = fmt.Fprintf(mark, "- MISS%s `%s`: %s\n", class, v.test, strings.TrimPrefix(said, "MISS"+class+" "+h.module+": "+v.test+" "))
		case classRecordedOnly:
			var requests []string
			for _, left := range v.left {
				requests = append(requests, left.landing.name())
			}
			printRecordedOnly(text, mark, h.module, v.test, class, "the "+h.gate+" selected it for none of the pull requests of the push: "+strings.Join(requests, ", "), v.only)
		case classSelected:
			_, _ = fmt.Fprintf(text, "testimpact: %s: failed though selected, not a miss%s: %s: %s\n", h.module, class, v.test, v.why)
			_, _ = fmt.Fprintf(mark, "- failed though selected, not a miss%s: `%s`: %s\n", class, v.test, v.why)
		default:
			_, _ = fmt.Fprintf(text, "testimpact: %s: failed, not judged%s: %s: %s\n", h.module, class, v.test, v.why)
			_, _ = fmt.Fprintf(mark, "- failed, not judged%s: `%s`: %s\n", class, v.test, v.why)
		}
	}
}

// missText is the one line of a missed test: the test, the pull requests
// whose runs left it out, and the rule of each.
func (h *heldAgainst) missText(v verdict) string {
	var requests, rules []string
	for i, left := range v.left {
		requests = append(requests, left.landing.name())
		if i < rulesNamed {
			rules = append(rules, left.landing.name()+": "+left.rule)
		}
	}
	said := fmt.Sprintf("MISS%s %s: %s failed after the merge, and the %s selected it for none of the pull requests of the push: %s. The rule that left it out: %s.", classTag(h.classes, v.test), h.module, v.test, h.gate, strings.Join(requests, ", "), strings.Join(rules, "; "))
	if len(v.left) > rulesNamed {
		said += fmt.Sprintf(" (the rules of the %d older ones are not printed.)", len(v.left)-rulesNamed)
	}
	if v.why != "" {
		said += " " + v.why
	}
	return said
}

// classTag is what is printed beside the verdict of a failed test: its
// class by attribute, " (<class>)"; "" without one.
func classTag(classes map[string]testimpact.FailureClass, id string) string {
	if class, ok := classes[id]; ok {
		return " (" + string(class) + ")"
	}
	return ""
}

func orNone(text string) string {
	if text == "" {
		return "no commit the map names"
	}
	return text
}

// commandData escapes text for the data of a workflow command, as GitHub's
// runner reads it.
func commandData(text string) string {
	return strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A").Replace(text)
}
