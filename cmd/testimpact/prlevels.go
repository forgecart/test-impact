// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// A pull request's own level. Before the gate plans a pull request's
// change, prlevels works out the pull request's own level of each rule from
// that pull request's earlier gate runs, and from them alone: its pull
// request runs of its head branch, and its merge-queue runs. A run whose
// verdict (verdict.go) holds the pull request's own red in the module
// widens the level by trust.pr.onRed, once trust.pr.reds of them stand since
// the last green one; a run that ended in success brings it back by
// trust.pr.onGreen, unless its verdict leaves a picked test unjudged;
// nothing else moves it, and it is never narrower than the shared level
// (testimpact.Trust.ReplayOwn). plan -own then judges the change at the
// wider of the two, rule by rule. No run of another pull request is read,
// and nothing here moves the shared level.
//
// Each attempt of a run is read on its own: the selection artifact of a
// job is named <github.selectionArtifact><job>-<attempt>, so an earlier
// attempt's own red is not lost to a later attempt's green, as it is in
// selections' view of a landing.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
	"github.com/forgecart/test-impact/internal/secret"
)

// ownFormat is the version of the own level file's layout.
const ownFormat = 1

// ownFile is what prlevels writes and plan -own reads: a pull request's own
// level of one module, worked out from one shared level file.
type ownFile struct {
	Format int `json:"format"`
	// PR is the pull request's number.
	PR int `json:"pr"`
	// Module and MapCommit are the shared level file's.
	Module    string `json:"module"`
	MapCommit string `json:"mapCommit"`
	// Levels are the own level of each rule by the scope's key (the
	// module's directory, or "" for scope repo) and rule; each names every
	// rule.
	Levels map[string]map[testimpact.RuleID]string `json:"levels"`
	// Fallback says why Levels are the shared level without a replay of
	// the pull request's runs: an artifact that has expired, no run that
	// can be read, or the limit of requests reached.
	Fallback string `json:"fallback,omitempty"`
	// Events are the module's gate runs read, one for each attempt of a
	// run in the order they ran, to audit the levels by; with a fallback,
	// those read before it.
	Events []ownEvent `json:"events,omitempty"`
}

// ownEvent is one attempt of a gate run of the pull request, and what it
// did to the pull request's own level of the module.
type ownEvent struct {
	Run     int64 `json:"run"`
	Attempt int   `json:"attempt"`
	// Event is the run's: pull_request or merge_group.
	Event  string `json:"event"`
	Module string `json:"module"`
	// Class is what the attempt was to the own level: own (its red,
	// trust.pr.onRed from trust.pr.reds of them on), green
	// (trust.pr.onGreen), or one that moves nothing:
	// unjudged (a failed test without an answer, which may be its red),
	// flake, inherited, nontest, unpicked (only tests the plan did not pick
	// failed as the pull request's own), cancelled, or none (no plan of
	// the module, no verdict, or a verdict of no failure).
	Class string `json:"class"`
	Why   string `json:"why"`
	// Reds is how many of the module's attempts with a red of the pull
	// request's own stood after this one, since its last green one: below
	// trust.pr.reds, a red moved nothing.
	Reds int `json:"reds"`
	// Levels are the own level after the attempt, as plan prints them;
	// empty for the attempts read before a fallback, which moved nothing.
	Levels string `json:"levels,omitempty"`
}

// The classes of an own event beside verdict's.
const (
	classGreen     = "green"
	classCancelled = "cancelled"
	classUnpicked  = "unpicked"
	classNone      = "none"
)

func prLevels(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact prlevels", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root")
	configFile := configFlag(flags)
	repo := flags.String("repo", "", "the repository, owner/name")
	api := flags.String("api", "https://api.github.com", "the base of GitHub's REST API")
	pr := flags.Int("pr", 0, "the pull request's number")
	headRef := flags.String("head-ref", "", "the pull request's head branch")
	sharedFile := flags.String("shared", "", "the shared level file (fetch -levels-out) the own level starts at and is never narrower than")
	workflow := flags.String("workflow", "", "the gate's workflow file (default: the config's github.gateWorkflow)")
	requests := flags.Int("requests", 60, "the most requests to GitHub; where they run out, the own level is the shared level, and the file says so")
	out := flags.String("out", "", "write the own level file to this file as JSON, for plan -own")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	base, err := url.Parse(*api)
	if err != nil || base.Host == "" || *repo == "" || *pr < 1 || *headRef == "" || *sharedFile == "" || *out == "" || *requests < 1 {
		return fail.New(entry.CodeUsage, "prlevels takes -repo owner/name, -pr <number>, -head-ref <branch>, -shared <level file>, -out <own level file>, an -api URL and -requests of at least 1")
	}
	cfg, err := readConfig(*configFile, *root)
	if err != nil {
		return err
	}
	trust := cfg.Trust
	if trust.Mode == "" || trust.Mode == testimpact.TrustOff {
		_, _ = fmt.Fprintf(stdout, "testimpact: prlevels: #%d: trust.mode is off: no own level file is written\n", *pr)
		return removeOwn(*out)
	}
	if *workflow == "" {
		*workflow = cfg.GitHub.GateWorkflow
	}
	if *workflow == "" || cfg.GitHub.Trunk == "" {
		return fail.New(entry.CodeUsage, "prlevels takes -workflow <file>, or the config's github.gateWorkflow, and the config's github.trunk: the gate's runs of the pull request and of the merge queue")
	}
	token := secret.FromString(w.getenv(tokenVariable))
	defer token.Wipe()
	if token.IsEmpty() {
		return fail.New(entry.CodeUsage, "set "+tokenVariable+" to a token that may read the repository's runs and artifacts; a token is never a flag")
	}
	shared, why := readSharedForOwn(*sharedFile)
	if shared == nil {
		// No shared level to start at: plan -own then finds no own file, and
		// takes the shared level, as plan -levels finds it.
		_, _ = fmt.Fprintf(stdout, "testimpact: prlevels: #%d: %s: no own level file is written\n", *pr, why)
		return removeOwn(*out)
	}
	module := shared.Module
	line := func(format string, args ...any) {
		_, _ = fmt.Fprintf(stdout, "testimpact: %s: prlevels: #%d: "+format+"\n", append([]any{module, *pr}, args...)...)
	}
	start, problem := shared.Shared(module, shared.MapCommit, trust.Scope)
	if problem != "" {
		line("the shared level is every rule at its widest: %s", problem)
	}
	start = trust.Clamp(start)
	own := ownFile{Format: ownFormat, PR: *pr, Module: module, MapCommit: shared.MapCommit}
	key := trust.ScopeKey(module)
	at := func(l testimpact.Levels) {
		own.Levels = map[string]map[testimpact.RuleID]string{key: byRule(trust, l)}
	}
	write := func() error {
		data, err := json.MarshalIndent(own, "", " ")
		if err != nil {
			return fail.Wrap(err, codeRead, "write the own level file")
		}
		return writeFile(*out, data)
	}
	if start == (testimpact.Levels{}) {
		// No run can widen a level at its widest, and none narrows it past
		// the shared level: GitHub is not asked.
		at(start)
		line("the shared level is the widest of every rule, and so is the own level: no run is read")
		return write()
	}
	reader := &gateReader{
		ctx: ctx, client: &http.Client{Transport: w.transport, Timeout: requestTimeout}, token: token, base: base, repo: *repo, workflow: *workflow, left: *requests,
		gate: cfg.GateName(), artifact: cfg.GitHub.SelectionArtifact,
	}
	events, outcomes, fallback := reader.ownEvents(*pr, *headRef, cfg.GitHub.Trunk, module, trust.PR.Counts)
	if fallback == "" && len(events) == 0 {
		fallback = "no gate run of the pull request can be read: none of the " + cfg.GateName() + "'s runs of its head branch or of the merge queue is its"
	}
	for i, reds := range testimpact.OwnReds(outcomes) {
		events[i].Reds = reds
	}
	used := *requests - reader.left
	if fallback != "" {
		if reader.capped {
			fallback = fmt.Sprintf("the limit of %d requests to GitHub was reached before every gate run of the pull request was read", *requests)
		}
		// The events read before are kept to audit by; they move nothing.
		at(start)
		own.Fallback, own.Events = fallback, events
		line("the own level is the shared level, %s: %s (%d requests to GitHub, %d attempts read before)", levelText(start), fallback, used, len(events))
		return write()
	}
	last, after := trust.ReplayOwn(start, outcomes)
	for i := range events {
		events[i].Levels = levelText(after[i])
		e := events[i]
		line("run %d attempt %d (%s): %s: %s: reds of its own since its last green run: %d, trust.pr.reds is %d: the own level is %s", e.Run, e.Attempt, e.Event, e.Class, e.Why, e.Reds, trust.PR.Reds, e.Levels)
	}
	own.Events = events
	at(last)
	line("the own level is %s, the shared level %s, from %d attempts of the %s's runs (%d requests to GitHub)", levelText(last), levelText(start), len(events), cfg.GateName(), used)
	return write()
}

// removeOwn removes an own level file left from before, so that plan -own
// never reads a stale one.
func removeOwn(file string) error {
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail.Wrap(err, codeRead, "remove "+file)
	}
	return nil
}

// readSharedForOwn reads the shared level file the own level starts at.
// Where there is none, one that cannot be read, one set aside, or one of
// another format, it returns none and why. A file that is not JSON, or
// that names a rule or a level this version does not know, is set aside as
// fetch -levels-out and plan -levels set it aside (readLevels).
func readSharedForOwn(file string) (*testimpact.LevelFile, string) {
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "the shared level file " + file + " is not there (none published yet, or none fetched)"
	}
	if err != nil {
		return nil, "the shared level file " + file + " cannot be read: " + err.Error()
	}
	f, err := testimpact.ReadLevelFile(data, file)
	if err != nil {
		return nil, "the shared level file " + file + " is set aside: " + err.Error()
	}
	if f.Format != testimpact.LevelFormat {
		return nil, fmt.Sprintf("the shared level file %s is of format %d, and this version reads format %d", file, f.Format, testimpact.LevelFormat)
	}
	return f, ""
}

// prRun is one run of a workflow, as GitHub lists it.
type prRun struct {
	ID         int64  `json:"id"`
	Path       string `json:"path"`
	Event      string `json:"event"`
	HeadBranch string `json:"head_branch"`
	Conclusion string `json:"conclusion"`
	Attempt    int    `json:"run_attempt"`
	CreatedAt  string `json:"created_at"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	PullRequests []runPullRequest `json:"pull_requests"`
}

// runPullRequest is a pull request GitHub ties a run to.
type runPullRequest struct {
	Number int `json:"number"`
}

// queueBranch is what the head branch of a merge-queue run of the pull
// request number starts with, on the trunk.
func queueBranch(trunk string, number int) string {
	return "gh-readonly-queue/" + trunk + "/pr-" + strconv.Itoa(number) + "-"
}

// ofPullRequest reports whether a run is the pull request's own gate run:
// of this repository and the gate's workflow file, and either a pull
// request run of its head branch that GitHub ties to it, or a merge-queue
// run of it.
func (run prRun) ofPullRequest(repo, workflow string, number int, headRef, trunk string) bool {
	// A run's path may carry the ref it was read at: "<file>@<ref>".
	file, _, _ := strings.Cut(run.Path, "@")
	if file != workflow || run.Repository.FullName != repo {
		return false
	}
	switch run.Event {
	case "pull_request":
		return run.HeadBranch == headRef && slices.ContainsFunc(run.PullRequests, func(p runPullRequest) bool { return p.Number == number })
	case "merge_group":
		return strings.HasPrefix(run.HeadBranch, queueBranch(trunk, number))
	}
	return false
}

// prRuns lists the pull request's own gate runs, oldest first: its pull
// request runs of its head branch, and its merge-queue runs, which are no
// older than its oldest pull request run where it has one.
func (r *gateReader) prRuns(number int, headRef, trunk string) ([]prRun, error) {
	runs := r.base.JoinPath("repos", r.repo, "actions", "workflows", path.Base(r.workflow), "runs").String()
	byID := map[int64]prRun{}
	oldest := ""
	list := func(query string, past func(page []prRun) bool) error {
		for page := 1; ; page++ {
			listing, err := r.get(runs + "?" + query + "&per_page=100&page=" + strconv.Itoa(page))
			if err != nil {
				return err
			}
			var list struct {
				Runs []prRun `json:"workflow_runs"`
			}
			if err := json.Unmarshal(listing, &list); err != nil {
				return fail.Wrap(err, codeFetch, "read the list of runs")
			}
			for _, run := range list.Runs {
				if run.ofPullRequest(r.repo, r.workflow, number, headRef, trunk) {
					byID[run.ID] = run
					if run.Event == "pull_request" && (oldest == "" || run.CreatedAt < oldest) {
						oldest = run.CreatedAt
					}
				}
			}
			if len(list.Runs) < 100 || past(list.Runs) {
				return nil
			}
		}
	}
	if err := list("event=pull_request&branch="+url.QueryEscape(headRef), func([]prRun) bool { return false }); err != nil {
		return nil, err
	}
	// GitHub lists the newest first. The merge queue runs every pull
	// request's changes: a page whose oldest run is older than the pull
	// request's oldest run of its own is the last one asked for. Without a
	// pull request run of its own (a fork's, which GitHub ties to no pull
	// request), the first page alone is read: the newest queue runs.
	if err := list("event=merge_group", func(page []prRun) bool {
		// created_at is RFC 3339 in UTC: the earlier text is the earlier time.
		return oldest == "" || page[len(page)-1].CreatedAt < oldest
	}); err != nil {
		return nil, err
	}
	ids := slices.Sorted(maps.Keys(byID))
	out := make([]prRun, len(ids))
	for i, id := range ids {
		out[i] = byID[id]
	}
	return out, nil
}

// attemptOf reads the attempt an artifact of a run is of from its name,
// <github.selectionArtifact><job>-<attempt>; a name that ends in no number
// is of the run's latest attempt.
func attemptOf(name string, latest int) int {
	if at := strings.LastIndex(name, "-"); at >= 0 {
		if n, err := strconv.Atoi(name[at+1:]); err == nil && n > 0 {
			return n
		}
	}
	return latest
}

// ownAttempt is one attempt of a run of the pull request, as the replay
// takes it: ordered by when its first selection artifact was kept, the
// time its jobs' results were known.
type ownAttempt struct {
	run     prRun
	attempt int
	at      string
	kept    []runArtifact
}

// ownEvents reads the pull request's own gate runs, attempt by attempt, in
// the order they ran, and what each says of its own level of the module.
// Where they cannot all be read, it returns why as well, with the events
// read before: the own level is then the shared level.
func (r *gateReader) ownEvents(number int, headRef, trunk, module string, counts []string) ([]ownEvent, []testimpact.OwnOutcome, string) {
	runs, err := r.prRuns(number, headRef, trunk)
	if err != nil {
		return nil, nil, "the list of the " + r.gate + "'s runs cannot be read: " + err.Error()
	}
	var attempts []ownAttempt
	for _, run := range runs {
		kept, err := r.artifacts(run.ID)
		if err != nil {
			why := fmt.Sprintf("the run %d cannot be read: %s", run.ID, err)
			if strings.Contains(err.Error(), "has expired") {
				// artifacts says so of an artifact GitHub no longer keeps.
				why += " (a gate run older than GitHub keeps its artifacts)"
			}
			return nil, nil, why
		}
		latest := max(run.Attempt, 1)
		byAttempt := map[int][]runArtifact{}
		for _, a := range kept {
			n := attemptOf(strings.TrimPrefix(a.Name, r.artifact), latest)
			byAttempt[n] = append(byAttempt[n], a)
			latest = max(latest, n)
		}
		for attempt := 1; attempt <= latest; attempt++ {
			// An attempt that kept nothing moves nothing: it takes the run's
			// own time, before its attempts that kept something.
			at := run.CreatedAt
			if len(byAttempt[attempt]) > 0 {
				at = byAttempt[attempt][0].CreatedAt
			}
			attempts = append(attempts, ownAttempt{run: run, attempt: attempt, at: at, kept: byAttempt[attempt]})
		}
	}
	// created_at is RFC 3339 in UTC: the earlier text is the earlier time.
	// A run's attempt run again later comes after the runs between.
	sort.SliceStable(attempts, func(i, j int) bool { return attempts[i].at < attempts[j].at })
	var events []ownEvent
	var outcomes []testimpact.OwnOutcome
	for _, a := range attempts {
		// Each artifact on its own: two jobs of one attempt may each keep a
		// plan of the module, and one's verdict must not hide the other's.
		planned, narrowed := false, false
		var verdicts []verdictFile
		for _, artifact := range a.kept {
			selections := map[string]gateSelection{}
			if err := r.archive(a.run.ID, artifact, selections); err != nil {
				return events, outcomes, fmt.Sprintf("the run %d cannot be read: %s", a.run.ID, err)
			}
			if s, ok := selections[module]; ok {
				planned, narrowed = true, narrowed || s.narrowed()
				if s.Verdict != nil {
					verdicts = append(verdicts, *s.Verdict)
				}
			}
		}
		e := ownEvent{Run: a.run.ID, Attempt: a.attempt, Event: a.run.Event, Module: module}
		outcome, why := r.ownOutcome(a.run, a.attempt, planned, narrowed, verdicts, counts, &e)
		if why != "" {
			return events, outcomes, why
		}
		events, outcomes = append(events, e), append(outcomes, outcome)
	}
	return events, outcomes, ""
}

// ownOutcome classes one attempt of a run for the module into e, and
// returns what it does to the own level. An own red counts whatever the
// run ended as, a cancelled run's among them: it was found before. Green
// is a success that planned the module, whatever flakes its verdict holds,
// but not with a picked test that is not judged: that one may be the pull
// request's own red. Nor is one whose plan was narrowed to the tests related
// to the change (plan -related): it says nothing of those left out. It returns
// why where the attempt's conclusion cannot be read.
func (r *gateReader) ownOutcome(run prRun, attempt int, planned, narrowed bool, verdicts []verdictFile, counts []string, e *ownEvent) (testimpact.OwnOutcome, string) {
	if !planned {
		e.Class, e.Why = classNone, "no job of it kept a plan of the module"
		return testimpact.OwnNothing, ""
	}
	var tests []verdictTest
	for _, v := range verdicts {
		tests = append(tests, v.Tests...)
	}
	unjudged := false
	if slices.Contains(counts, testimpact.CountTest) {
		var red []string
		for _, t := range tests {
			if t.Class == classOwn && t.Picked {
				red = append(red, t.ID)
			}
			unjudged = unjudged || t.Class == classUnjudged && t.Picked
		}
		if len(red) > 0 {
			e.Class, e.Why = classOwn, fmt.Sprintf("its verdict holds %d failed tests of the pull request's own that the plan picked (%s); it ended as %s", len(red), red[0], orUnfinished(run.Conclusion))
			return testimpact.OwnRed, ""
		}
	}
	conclusion := run.Conclusion
	if attempt < max(run.Attempt, 1) {
		// An earlier attempt ended as GitHub says of that attempt.
		answer, err := r.get(r.base.JoinPath("repos", r.repo, "actions", "runs", strconv.FormatInt(run.ID, 10), "attempts", strconv.Itoa(attempt)).String())
		if err != nil {
			return testimpact.OwnNothing, fmt.Sprintf("the attempt %d of the run %d cannot be read: %s", attempt, run.ID, err)
		}
		var ended struct {
			Conclusion string `json:"conclusion"`
		}
		if err := json.Unmarshal(answer, &ended); err != nil {
			return testimpact.OwnNothing, fmt.Sprintf("the attempt %d of the run %d cannot be read: %s", attempt, run.ID, err)
		}
		conclusion = ended.Conclusion
	}
	switch {
	case conclusion == "success" && narrowed:
		e.Class, e.Why = classNone, "it ended in success, and its plan was narrowed to the tests related to the change (plan -related): it says nothing of those left out"
	case conclusion == "success" && !unjudged:
		e.Class, e.Why = classGreen, "it ended in success and planned the module"
		return testimpact.OwnGreen, ""
	case conclusion == "cancelled":
		e.Class, e.Why = classCancelled, "it was cancelled"
	case len(verdicts) == 0:
		e.Class, e.Why = classNone, "it kept no verdict of the module; it ended as "+orUnfinished(conclusion)
	default:
		classes := map[string]int{}
		for _, t := range tests {
			class := t.Class
			if class == classOwn {
				class = classUnpicked
			}
			classes[class]++
		}
		e.Class = classNone
		for _, class := range []string{classUnjudged, classUnpicked, classInherited, classFlake, classNontest} {
			if classes[class] > 0 {
				e.Class = class
				break
			}
		}
		e.Why = fmt.Sprintf("its verdict holds no failed test of the pull request's own that the plan picked (%d unpicked, %d inherited, %d flake, %d nontest%s); it ended as %s",
			classes[classUnpicked], classes[classInherited], classes[classFlake], classes[classNontest], unjudgedCount(classes[classUnjudged]), orUnfinished(conclusion))
	}
	return testimpact.OwnNothing, ""
}

// orUnfinished words a run's conclusion, which GitHub leaves empty while it
// runs.
func orUnfinished(conclusion string) string {
	if conclusion == "" {
		return "nothing yet"
	}
	return conclusion
}

// byRule returns the level of every rule that the config judges, by rule.
func byRule(trust testimpact.Trust, l testimpact.Levels) map[testimpact.RuleID]string {
	out := map[testimpact.RuleID]string{}
	for _, ladder := range trust.Rules() {
		out[ladder.Rule] = l.Of(ladder.Rule)
	}
	return out
}

// levelText writes levels as plan prints them: "widest" where every rule
// is at its widest.
func levelText(l testimpact.Levels) string {
	if text := l.String(); text != "" {
		return text
	}
	return "widest"
}

// readOwn reads the own level file (prlevels -out) for a plan of module:
// its levels by the scope's key. Where it gives none (no file, one that
// cannot be read, one set aside, one of another format or module, or one
// without the scope's key), the own level is shared, and From.Problem says
// why; a file that fell back to the shared level says so too. A file that
// is not JSON, or that names a rule or a level this version does not know,
// is set aside as the shared level file is (readLevels). A file of another
// map commit than the plan's is taken: the plan judges at the wider of it
// and the shared level. doubt says why the file cannot vouch for the pull
// request's own level: one the plan does not take, or one that fell back
// to the shared level, whatever the reason (a pull request no run of which
// was read cannot be told from a fork's, whose runs GitHub ties to no pull
// request); it is empty for a file that replayed the runs.
func readOwn(file, module string, trust testimpact.Trust, shared testimpact.Levels) (own *testimpact.OwnLevels, doubt string) {
	none := func(problem string) (*testimpact.OwnLevels, string) {
		return &testimpact.OwnLevels{Levels: shared, From: testimpact.OwnFrom{Problem: problem}}, problem
	}
	setAside := func(err error) (*testimpact.OwnLevels, string) {
		return none("the own level file " + file + " is set aside: " + err.Error())
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return none("the own level file " + file + " is not there")
	}
	if err != nil {
		return none("the own level file " + file + " cannot be read: " + err.Error())
	}
	var f ownFile
	if err := json.Unmarshal(data, &f); err != nil {
		return setAside(fail.Wrap(err, testimpact.CodeLevels, "read the own level file "+file))
	}
	sum := sha256.Sum256(data)
	from := testimpact.OwnFrom{PR: f.PR, MapCommit: f.MapCommit, SHA256: hex.EncodeToString(sum[:])[:12], Problem: f.Fallback}
	if f.Format != ownFormat {
		from.Problem = fmt.Sprintf("the own level file is of format %d, and this version reads format %d", f.Format, ownFormat)
		return &testimpact.OwnLevels{Levels: shared, From: from}, from.Problem
	}
	var levels testimpact.Levels
	for _, key := range slices.Sorted(maps.Keys(f.Levels)) {
		rules := f.Levels[key]
		var l testimpact.Levels
		for _, rule := range slices.Sorted(maps.Keys(rules)) {
			ladder, known := testimpact.LadderOf(rule)
			switch {
			case !known:
				return setAside(fail.Newf(testimpact.CodeLevels, "the own level file %s names the rule %q under %q", file, rule, key))
			case !slices.Contains(ladder, rules[rule]):
				return setAside(fail.Newf(testimpact.CodeLevels, "the own level file %s gives %s under %q the level %q: its levels are %s", file, rule, key, rules[rule], strings.Join(ladder, ", ")))
			}
			l = l.With(rule, rules[rule])
		}
		if key == trust.ScopeKey(module) {
			levels = l
		}
	}
	switch _, ok := f.Levels[trust.ScopeKey(module)]; {
	case f.Module != module:
		from.Problem = fmt.Sprintf("the own level file is of the module %q, not %s", f.Module, module)
		levels, doubt = shared, from.Problem
	case !ok:
		from.Problem = fmt.Sprintf("the own level file holds no levels for the scope key %q", trust.ScopeKey(module))
		levels, doubt = shared, from.Problem
	case f.Fallback != "":
		doubt = "the own level file fell back to the shared level: " + f.Fallback
	}
	return &testimpact.OwnLevels{Levels: levels, From: from}, doubt
}
