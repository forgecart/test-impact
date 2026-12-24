// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/clock"
	"github.com/forgecart/test-impact/internal/fail"
)

const (
	tellCommit = "3333333333333333333333333333333333333333"
	tellRun    = "https://github.com/o/r/actions/runs/7"
	// tellX is the test most of these runs fail for.
	tellX = "libs/app/pg TestX"
	// Actions is who the issues of a workflow's own token are of.
	actions = "github-actions[bot]"
)

// The run's commit was made at 9:00 UTC, and landed at 10:00 where the push that
// started the run is known.
var tellMade, tellLanded = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC), time.Date(2026, 3, 2, 10, 0, 0, 0, time.UTC)

// toldIssue is one issue of a tellGitHub.
type toldIssue struct {
	Number    int                 `json:"number"`
	State     string              `json:"state"`
	Title     string              `json:"title"`
	Body      string              `json:"body"`
	Comments  int                 `json:"comments"`
	ClosedAt  *time.Time          `json:"closed_at"`
	Labels    []map[string]string `json:"labels"`
	User      map[string]string   `json:"user"`
	Pull      *struct{}           `json:"pull_request,omitempty"`
	said      []string
	updatedAt time.Time
}

// told is an issue of key that tell filed.
func told(number int, key string, labels ...string) *toldIssue {
	i := &toldIssue{Number: number, State: "open", Body: "text\n<!-- testimpact tell: " + key + " -->\n", User: map[string]string{"login": actions}}
	for _, l := range labels {
		i.Labels = append(i.Labels, map[string]string{"name": l})
	}
	return i
}

func (i *toldIssue) closed(at time.Time) *toldIssue {
	i.State, i.ClosedAt, i.updatedAt = "closed", &at, at
	return i
}

func (i *toldIssue) saying(comments ...string) *toldIssue {
	i.said = append(i.said, comments...)
	i.Comments = len(i.said)
	return i
}

// tellGitHub stands in for the issues of the repository o/r: it keeps what is
// written, and lists it as GitHub does.
type tellGitHub struct {
	t      *testing.T
	issues []*toldIssue
	wrote  []string
	// refuse says how a request is refused; 0 for one that is not.
	refuse func(r *http.Request, body string) (status int, words string)
	// meanwhile runs once, before the first issue is filed.
	meanwhile func()
	// event is the file of the event that started the run, "" where the
	// command is told of none, and noGit is set for a run without a clone.
	event string
	noGit bool
	// user is who the token is of; "" for the workflow's own.
	user string
}

func (g *tellGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer token-of-the-test" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	data, _ := io.ReadAll(r.Body)
	where := strings.TrimPrefix(r.URL.Path, "/repos/o/r")
	if r.Method != http.MethodGet {
		if where == "/issues" && g.meanwhile != nil {
			g.meanwhile()
			g.meanwhile = nil
		}
		g.wrote = append(g.wrote, r.Method+" "+where+" "+string(data))
	}
	if g.refuse != nil {
		if status, words := g.refuse(r, string(data)); status != 0 {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"message": words})
			return
		}
	}
	if where == "/issues" && r.Method == http.MethodGet {
		g.list(w, r)
		return
	}
	var change struct {
		Title, Body, State string
		Labels             []string
	}
	if len(data) > 0 && json.Unmarshal(data, &change) != nil {
		g.t.Errorf("%s %s sends what is no JSON: %s", r.Method, where, data)
	}
	if where == "/issues" {
		filed := &toldIssue{Number: len(g.issues) + 100, State: "open", Title: change.Title, Body: change.Body, User: map[string]string{"login": cmp.Or(g.user, actions)}}
		for _, l := range change.Labels {
			filed.Labels = append(filed.Labels, map[string]string{"name": l})
		}
		g.issues = append(g.issues, filed)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(filed)
		return
	}
	part := strings.Split(strings.TrimPrefix(where, "/issues/"), "/")
	at := slices.IndexFunc(g.issues, func(i *toldIssue) bool { return strconv.Itoa(i.Number) == part[0] })
	if at < 0 {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	i := g.issues[at]
	switch {
	case r.Method == http.MethodPatch:
		i.State, i.Body = cmp.Or(change.State, i.State), cmp.Or(change.Body, i.Body)
	case r.Method == http.MethodPost && part[1] == "labels":
		for _, l := range change.Labels {
			i.Labels = append(i.Labels, map[string]string{"name": l})
		}
	case r.Method == http.MethodPost:
		i.saying(change.Body)
		w.WriteHeader(http.StatusCreated)
	default:
		type user struct {
			Login string `json:"login"`
		}
		type comment struct {
			Body string `json:"body"`
			User user   `json:"user"`
		}
		var said []comment
		for _, text := range i.said {
			by, words, ok := strings.Cut(text, "|")
			if !ok {
				by, words = actions, text
			}
			said = append(said, comment{Body: words, User: user{Login: by}})
		}
		_ = json.NewEncoder(w).Encode(said)
		return
	}
	_, _ = io.WriteString(w, "{}")
}

// list answers a page of the issues a query asks for: of one state and one
// creator, by when they were filed or changed, the newest first, and with the
// address of the next page.
func (g *tellGitHub) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("creator") != actions || q.Get("per_page") != "100" {
		g.t.Errorf("the issues are asked for with %s; want 100 a page of the token's own", r.URL.RawQuery)
	}
	var asked []*toldIssue
	for _, i := range g.issues {
		if i.State == q.Get("state") && i.User["login"] == actions {
			asked = append(asked, i)
		}
	}
	slices.SortFunc(asked, func(a, b *toldIssue) int {
		if q.Get("sort") == "updated" {
			return b.updatedAt.Compare(a.updatedAt)
		}
		return cmp.Compare(b.Number, a.Number)
	})
	page, _ := strconv.Atoi(cmp.Or(q.Get("page"), "1"))
	from, to := min((page-1)*100, len(asked)), min(page*100, len(asked))
	if to < len(asked) {
		q.Set("page", strconv.Itoa(page+1))
		w.Header().Set("Link", "<http://"+r.Host+r.URL.Path+"?"+q.Encode()+`>; rel="next"`)
	}
	_ = json.NewEncoder(w).Encode(asked[from:to])
}

// writes are what was written, without what it says.
func (g *tellGitHub) writes() []string {
	var out []string
	for _, w := range g.wrote {
		out = append(out, strings.Join(strings.Fields(w)[:2], " "))
	}
	return out
}

// tellGit answers when the run's commit was made.
type tellGit struct {
	programs
	refuses bool
}

func (g tellGit) output(_ context.Context, _ string, _ bool, name string, args ...string) ([]byte, error) {
	if !g.refuses && name == "git" && slices.Equal(args, []string{"show", "-s", "--format=%cI", tellCommit}) {
		return []byte(tellMade.In(time.FixedZone("", 3600)).Format(time.RFC3339) + "\n"), nil
	}
	return nil, fail.New(codeProgram, "refused: "+name)
}

func writeJSON(t *testing.T, file string, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// judged writes the judged files of a run: libs/app, with the failed
// tests given, and db, which is green.
func judged(t *testing.T, tests ...attributed) string {
	t.Helper()
	dir := t.TempDir()
	done := recordedTests{Commit: tellCommit, Outputs: map[string]string{}}
	for _, a := range tests {
		done.Failed = append(done.Failed, a.ID)
		done.Outputs[a.ID] = "    x_test.go:12: got 3, want 4\n--- FAIL"
	}
	writeJSON(t, filepath.Join(dir, "libs-app.recorded.json"), done)
	writeJSON(t, filepath.Join(dir, "db.recorded.json"), recordedTests{Commit: tellCommit})
	if len(tests) > 0 && tests[0].Class != "" {
		writeJSON(t, filepath.Join(dir, "libs-app.attribution.json"), attributionFile{Format: attributionFormat, Module: "libs/app", Commit: tellCommit, Tests: tests})
	}
	return dir
}

func tellOnce(t *testing.T, g *tellGitHub, dir string, more ...string) (string, error) {
	t.Helper()
	g.t = t
	server := httptest.NewServer(g)
	defer server.Close()
	var out strings.Builder
	err := command(t.Context(), append([]string{"tell", "-dir", dir, "-repo", "o/r", "-api", server.URL, "-run", tellRun, "-commit", tellCommit}, more...), world{
		getenv: func(name string) string {
			return map[string]string{tokenVariable: "token-of-the-test", eventFile: g.event}[name]
		},
		transport: http.DefaultTransport, programs: tellGit{refuses: g.noGit}, clock: clock.System(),
	}, &out, io.Discard)
	return out.String(), err
}

func flaky(name string) attributed {
	return attributed{ID: "libs/app/pg " + name, Class: testimpact.ClassFlake, Why: "it passed under the recorder at 333333333333 on run 1 of 1 again"}
}

// brokenBy is a test that the landing 0123456789ab broke.
func brokenBy(class testimpact.FailureClass) attributed {
	return attributed{ID: tellX, Class: class, Why: "why it is so", Landing: "0123456789ab", PullRequest: 1234}
}

func TestTellFilesOneIssueATestAsUrgentAsItsClass(t *testing.T) {
	t.Parallel()
	of := func(class testimpact.FailureClass) attributed {
		return attributed{ID: tellX, Class: class, Why: "why it is so"}
	}
	for _, row := range []struct {
		name string
		test attributed
		want string
	}{
		{"flake", of(testimpact.ClassFlake), "priority:p2"},
		{"recorder-only", of(testimpact.ClassRecorderOnly), "priority:p2"},
		{"inherited", of(testimpact.ClassInherited), "priority:p1"},
		{"unknown", of(testimpact.ClassUnknown), "priority:p1"},
		{"no class", of(""), "priority:p1"},
		{"landed-red", brokenBy(testimpact.ClassLandedRed), "priority:p0"},
		{"narrowing-miss", brokenBy(testimpact.ClassNarrowingMiss), "priority:p0"},
		{"rule-gap", brokenBy(testimpact.ClassRuleGap), "priority:p0"},
		// Its gate passed the test, or what that ran cannot be read.
		{"unknown, of a landing", brokenBy(testimpact.ClassUnknown), "priority:p1"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			g := &tellGitHub{}
			if _, err := tellOnce(t, g, judged(t, row.test)); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(g.writes(), []string{"POST /issues"}) {
				t.Fatalf("wrote %q; want one new issue", g.wrote)
			}
			filed := g.issues[0]
			if len(filed.Labels) != 1 || filed.Labels[0]["name"] != row.want {
				t.Errorf("the issue carries %v; want %s alone", filed.Labels, row.want)
			}
			for _, want := range []string{"`TestX` of `libs/app/pg`", "got 3, want 4", tellRun, tellCommit, "\n<!-- testimpact tell: " + tellX + " -->\n"} {
				if !strings.Contains(filed.Body, want) {
					t.Errorf("the issue does not hold %q: %s", want, filed.Body)
				}
			}
			if !strings.Contains(filed.Title, "TestX") {
				t.Errorf("the title %q does not name the test", filed.Title)
			}
			says := map[bool]string{true: "The change that broke it: ", false: "The change that may have broken it: "}[row.want == "priority:p0"]
			if named := strings.Contains(filed.Body, says+"0123456789ab (#1234)."); named != (row.test.Landing != "") || named && strings.Contains(filed.Body, "was not found") {
				t.Errorf("the issue does not name the change that broke it, or says that there is none: %s", filed.Body)
			}
		})
	}
}

// Whoever takes the issue is told what is a cure of it and what is none, and
// the command that shows the failure.
func TestAnIssueSaysWhatIsACure(t *testing.T) {
	t.Parallel()
	const stuck = "If you do not find the cause, write down what you ruled out and say that you are stuck; do not close this."
	random := []string{"make that cause come every time", "the old form fails in each run and the new one in none", "A longer time limit, a skip, a repeat or a weaker check without that proof is no cure. " + stuck}
	for class, want := range map[testimpact.FailureClass][]string{
		testimpact.ClassFlake:        append([]string{"`go test -race -count=50 -run '^TestX$' ./libs/app/pg`"}, random...),
		testimpact.ClassRecorderOnly: append([]string{"`testimpact record -module libs/app -packages libs/app/pg -out shard.json.gz`"}, random...),
		testimpact.ClassInherited:    {"`go test -race -count=1 -run '^TestX$' ./libs/app/pg`", "mend it, or take the change back. A skip, a repeat, a longer time limit or a weaker check is no cure. " + stuck},
	} {
		test := redTest{attributed: attributed{ID: tellX, Class: class, Why: "why"}, module: "libs/app"}
		body := test.finding("seen").body
		for _, words := range want {
			if !strings.Contains(body, words) {
				t.Errorf("the issue of a test that is %s does not say %q: %s", class, words, body)
			}
		}
		if many := findings([]redTest{test, test}, nil, "seen", 1)[0].body; !strings.Contains(many, "is no cure. "+stuck) {
			t.Errorf("the issue of many tests does not say what is no cure: %s", many)
		}
	}
}

func TestTellSaysAFurtherSightingOnTheOpenIssueAndRaisesItByOne(t *testing.T) {
	t.Parallel()
	five := []string{"Seen in a", "Seen in b", "Seen in c", "Seen in d", "Seen in e"}
	for _, row := range []struct {
		name  string
		issue *toldIssue
		class testimpact.FailureClass
		want  []string
		label string
	}{
		{"a flake seen again", told(5, tellX, "priority:p2"), testimpact.ClassFlake, []string{"POST /issues/5/labels", "POST /issues/5/comments"}, "priority:p1"},
		{"a flake at its most", told(5, tellX, "priority:p2", "priority:p1"), testimpact.ClassFlake, []string{"POST /issues/5/comments"}, "priority:p1"},
		{"one of no landing that was found", told(5, tellX, "priority:p1"), testimpact.ClassUnknown, []string{"POST /issues/5/labels", "POST /issues/5/comments"}, "priority:p0"},
		{"a flake that a change broke for good", told(5, tellX, "priority:p2"), testimpact.ClassRuleGap, []string{"POST /issues/5/labels", "POST /issues/5/comments"}, "priority:p0"},
		{"the most urgent", told(5, tellX, "priority:p0"), testimpact.ClassRuleGap, []string{"POST /issues/5/comments"}, "priority:p0"},
		{"an issue without a label", told(5, tellX), testimpact.ClassFlake, []string{"POST /issues/5/labels", "POST /issues/5/comments"}, "priority:p2"},
		{"four comments", told(5, tellX, "priority:p1").saying(five[:4]...), testimpact.ClassFlake, []string{"POST /issues/5/comments"}, "priority:p1"},
		{"enough said", told(5, tellX, "priority:p1").saying(five...), testimpact.ClassFlake, nil, "priority:p1"},
		{"what others say there", told(5, tellX, "priority:p1").saying("a", "b", "c", "d", "e", "f"), testimpact.ClassFlake, []string{"POST /issues/5/comments"}, "priority:p1"},
		// Anyone may write in the issues of a public repository, and knows the page
		// of a run before it ends.
		{"what a stranger says in the words of this run", told(5, tellX, "priority:p2").saying("stranger|Seen in " + tellRun + ", the run of every test after a merge, at " + tellCommit + "."), testimpact.ClassFlake, []string{"POST /issues/5/labels", "POST /issues/5/comments"}, "priority:p1"},
		{"five that a stranger says", told(5, tellX, "priority:p1").saying("stranger|Seen in a", "stranger|Seen in b", "stranger|Seen in c", "stranger|Seen in d", "stranger|Seen in e"), testimpact.ClassFlake, []string{"POST /issues/5/comments"}, "priority:p1"},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			g := &tellGitHub{issues: []*toldIssue{told(9, "libs/app/pg TestY"), row.issue}}
			test := flaky("TestX")
			test.Class = row.class
			said := len(row.issue.said)
			if _, err := tellOnce(t, g, judged(t, test)); err != nil {
				t.Fatal(err)
			}
			if got := g.writes(); !slices.Equal(got, row.want) {
				t.Errorf("wrote %q; want %q", got, row.want)
			}
			if got := row.issue.Labels[len(row.issue.Labels)-1]["name"]; got != row.label {
				t.Errorf("the issue is %s now; want %s", got, row.label)
			}
			for _, comment := range row.issue.said[said:] {
				if !strings.HasPrefix(comment, "Seen in "+tellRun+",") || !strings.Contains(comment, "got 3, want 4") {
					t.Errorf("the comment does not say where it was seen and what was printed: %s", comment)
				}
			}
		})
	}
}

// A run says a failure once, however often it is told: a person starts a job
// again whose write GitHub refused.
func TestARunThatIsToldTwiceSaysNothingTheSecondTime(t *testing.T) {
	t.Parallel()
	down := true
	g := &tellGitHub{issues: []*toldIssue{told(5, tellX, "priority:p2")}, refuse: func(r *http.Request, body string) (int, string) {
		if down && strings.Contains(body, "TestZ") {
			return http.StatusBadGateway, "down"
		}
		return 0, ""
	}}
	dir := judged(t, flaky("TestX"), flaky("TestY"), flaky("TestZ"))
	if _, err := tellOnce(t, g, dir); err == nil {
		t.Fatal("the write that was refused does not fail the command")
	}
	down, g.wrote = false, nil
	if _, err := tellOnce(t, g, dir); err != nil {
		t.Fatal(err)
	}
	if len(g.wrote) != 1 || !strings.Contains(g.wrote[0], "cure TestZ") {
		t.Errorf("the second time wrote %q; want only what was refused the first time", g.wrote)
	}
	g.wrote = nil
	if _, err := tellOnce(t, g, dir, "-run", tellRun+"7"); err != nil {
		t.Fatal(err)
	}
	if want := []string{"POST /issues/5/comments", "POST /issues/101/labels", "POST /issues/101/comments", "POST /issues/102/labels", "POST /issues/102/comments"}; !slices.Equal(g.writes(), want) {
		t.Errorf("another run wrote %q; want %q", g.writes(), want)
	}
}

// pushed writes the event of a push that landed a commit.
func pushed(t *testing.T, commit string) string {
	return writeJSON(t, filepath.Join(t.TempDir(), "event.json"), map[string]any{"after": commit, "repository": map[string]any{"pushed_at": tellLanded.Unix()}})
}

// Once an issue is closed, a run that did not hold its cure says nothing. The
// run of the cure itself did hold it, though its commit was made long before
// the issue was closed: a merge queue makes the commit and then runs the gate.
func TestTellAfterACure(t *testing.T) {
	t.Parallel()
	for _, row := range []struct {
		name   string
		closed time.Time
		event  func(t *testing.T) string
		noGit  bool
		files  bool
	}{
		{"the cure landed later", tellLanded.Add(10 * time.Minute), func(t *testing.T) string { return pushed(t, tellCommit) }, false, false},
		{"the run is the cure's own", tellLanded.Add(20 * time.Second), func(t *testing.T) string { return pushed(t, tellCommit) }, false, true},
		{"the cure landed before", tellLanded.Add(-time.Hour), func(t *testing.T) string { return pushed(t, tellCommit) }, false, true},
		{"no event, closed after the commit was made", tellMade.Add(10 * time.Minute), nil, false, false},
		{"no event, closed before the commit was made", tellMade.Add(-10 * time.Minute), nil, false, true},
		{"the push of another commit", tellMade.Add(10 * time.Minute), func(t *testing.T) string { return pushed(t, firstCommit) }, false, false},
		{"nothing says when it landed", tellLanded.Add(-time.Hour), nil, true, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			g := &tellGitHub{issues: []*toldIssue{told(5, tellX).closed(row.closed), told(3, tellX).closed(tellMade.Add(-48 * time.Hour))}, noGit: row.noGit}
			if row.event != nil {
				g.event = row.event(t)
			}
			out, err := tellOnce(t, g, judged(t, flaky("TestX")))
			if err != nil {
				t.Fatal(err)
			}
			if !row.files {
				if len(g.wrote) != 0 || !strings.Contains(out, "#5 was closed after this run's commit landed") {
					t.Errorf("a run without the cure wrote %q and said %q; want nothing written, and why", g.wrote, out)
				}
				return
			}
			// The closed one stays closed, and the last one closed is named.
			if !slices.Equal(g.writes(), []string{"POST /issues"}) || !strings.Contains(g.wrote[0], "closed before: #5.") {
				t.Errorf("a run with the cure wrote %q; want a new issue that names #5, and nothing else", g.wrote)
			}
		})
	}
}

// Two runs that tell at the same moment both find no issue of a test, and both
// file one. The older stays, and holds what both saw.
func TestTwoRunsThatTellAtTheSameMomentKeepOneIssue(t *testing.T) {
	t.Parallel()
	g := &tellGitHub{}
	g.meanwhile = func() { g.issues = append(g.issues, told(50, tellX, "priority:p2")) }
	if _, err := tellOnce(t, g, judged(t, flaky("TestX"))); err != nil {
		t.Fatal(err)
	}
	if want := []string{"POST /issues", "PATCH /issues/101", "POST /issues/50/labels", "POST /issues/50/comments"}; !slices.Equal(g.writes(), want) {
		t.Errorf("wrote %q; want %q", g.writes(), want)
	}
	first, second := g.issues[0], g.issues[1]
	if first.State != "open" || second.State != "closed" || !strings.Contains(second.Body, "#50") || keyOf(second.Body) != "" {
		t.Errorf("the older is %s, the newer %s and says %q; want the newer closed, and no issue of tell any more", first.State, second.State, second.Body)
	}
	// The run that filed the older one finds the newer, and leaves it.
	g = &tellGitHub{}
	g.meanwhile = func() { g.issues = append(g.issues, told(500, tellX, "priority:p2")) }
	if _, err := tellOnce(t, g, judged(t, flaky("TestX"))); err != nil || !slices.Equal(g.writes(), []string{"POST /issues"}) {
		t.Errorf("the run of the older issue wrote %q (%v); want its issue alone", g.writes(), err)
	}
	// Two that were left open: the older is gone on with.
	g = &tellGitHub{issues: []*toldIssue{told(9, tellX, "priority:p1"), told(4, tellX, "priority:p1"), told(6, tellX, "priority:p1")}}
	if _, err := tellOnce(t, g, judged(t, flaky("TestX"))); err != nil || !slices.Equal(g.writes(), []string{"POST /issues/4/comments"}) {
		t.Errorf("of three open issues wrote %q (%v); want a comment on the oldest", g.writes(), err)
	}
}

// Every open issue is read, however many the creator has, his pull requests
// among them. Of the closed ones the pages with those that changed last are.
func TestTellFindsItsIssueAmongMany(t *testing.T) {
	t.Parallel()
	many := func() []*toldIssue {
		issues := []*toldIssue{told(1, tellX, "priority:p1"), told(2, "libs/app/pg TestY").closed(tellMade.Add(-time.Hour)), told(3, "libs/app/pg TestZ").closed(tellMade.Add(time.Hour))}
		for n := range 700 {
			other := told(n+10, "")
			other.Body = "an issue of another workflow"
			if n%2 == 0 {
				other.Pull = &struct{}{}
			}
			issues = append(issues, other)
			if n < 600 {
				issues = append(issues, told(n+1000, "of something else").closed(tellMade.Add(time.Duration(n)*time.Second)))
			}
		}
		return issues
	}
	g := &tellGitHub{issues: many()}
	if _, err := tellOnce(t, g, judged(t, flaky("TestX"))); err != nil || !slices.Equal(g.writes(), []string{"POST /issues/1/comments"}) {
		t.Errorf("wrote %q (%v); want a comment on the open issue, the oldest of 701", g.writes(), err)
	}
	g = &tellGitHub{issues: many()}
	if _, err := tellOnce(t, g, judged(t, flaky("TestY"))); err != nil || len(g.wrote) != 1 || !strings.Contains(g.wrote[0], "cure TestY") || strings.Contains(g.wrote[0], "closed before") {
		t.Errorf("wrote %q (%v); want a new issue that does not name the one closed 600 before", g.wrote, err)
	}
	g = &tellGitHub{issues: many()}
	if out, err := tellOnce(t, g, judged(t, flaky("TestZ"))); err != nil || len(g.wrote) != 0 || !strings.Contains(out, "#3 was closed after") {
		t.Errorf("wrote %q and said %q (%v); want nothing, for the old issue was closed a moment ago", g.wrote, out, err)
	}
	// A pull request that shows an issue's text is none.
	pull := told(7, tellX, "priority:p1")
	pull.Pull = &struct{}{}
	g = &tellGitHub{issues: []*toldIssue{pull}}
	if _, err := tellOnce(t, g, judged(t, flaky("TestX"))); err != nil || !slices.Equal(g.writes(), []string{"POST /issues"}) {
		t.Errorf("wrote %q (%v); want a new issue", g.writes(), err)
	}
}

func TestTellOfManyIsOneIssueAndOfNoneSaysThatThereWasNoVerdict(t *testing.T) {
	t.Parallel()
	var many []attributed
	for i := range 60 {
		many = append(many, flaky(fmt.Sprintf("Test%02d", i)))
		many[i].Why = strings.Repeat("a long reason ", 1000)
	}
	many[59].Class = testimpact.ClassUnknown
	g := &tellGitHub{}
	if _, err := tellOnce(t, g, judged(t, many[:5]...)); err != nil || len(g.wrote) != 5 {
		t.Errorf("wrote %d issues of five tests (%v); want one each", len(g.wrote), err)
	}
	g = &tellGitHub{}
	if _, err := tellOnce(t, g, judged(t, many...)); err != nil {
		t.Fatal(err)
	}
	if len(g.wrote) != 1 || !strings.Contains(g.wrote[0], "cure 60 tests") || !strings.Contains(g.wrote[0], "and 20 more") || !strings.Contains(g.wrote[0], "priority:p1") {
		t.Errorf("wrote %.2000q; want one issue of 60 tests, as urgent as the most urgent", g.wrote)
	}
	// GitHub takes a text of 65,536 characters at most.
	if n := len(g.issues[0].Body); n > 60_000 {
		t.Errorf("the issue of many tests holds %d bytes", n)
	}
	g = &tellGitHub{}
	if _, err := tellOnce(t, g, filepath.Join(t.TempDir(), "none")); err != nil {
		t.Fatal(err)
	}
	if len(g.wrote) != 1 || !strings.Contains(g.wrote[0], "gave no verdict") || !strings.Contains(g.wrote[0], "It names no failed test:") || !strings.Contains(g.wrote[0], "priority:p2") {
		t.Errorf("wrote %q; want one issue without a verdict", g.wrote)
	}
}

// A failed test of one module, and other modules that were not judged, or not
// whole. What is wrong with one file keeps nothing else untold.
func TestTellNamesTheModulesThatWereNotJudged(t *testing.T) {
	t.Parallel()
	full := testimpact.Plan{Mode: testimpact.ModeFull, Tests: 3}
	plans := t.TempDir()
	for slug, plan := range map[string]recordingPlan{
		"libs-app": {Plan: full},
		"e2e":      {Plan: full},
		"left":     {Plan: testimpact.Plan{Mode: testimpact.ModeEmpty, Tests: 3}, Rest: &restPlan{Tests: 3}},
		// Neither had a test to run.
		"docs":  {Plan: testimpact.Plan{Mode: testimpact.ModeFull}},
		"quiet": {Plan: testimpact.Plan{Mode: testimpact.ModeEmpty, Tests: 3}},
	} {
		writeJSON(t, filepath.Join(plans, slug, "plan.json"), plan)
	}
	writeJSON(t, filepath.Join(plans, "torn", "plan.json"), "no plan")
	dir := judged(t, flaky("TestX"))
	writeJSON(t, filepath.Join(dir, "part.recorded.json"), recordedTests{Commit: tellCommit, Rest: &restDone{Unjudged: map[string][]string{"its job died": {"part TestA", "part TestB"}}}})
	writeJSON(t, filepath.Join(dir, "other.recorded.json"), recordedTests{Commit: firstCommit, Failed: []string{"other TestOther"}})
	writeJSON(t, filepath.Join(dir, "torn.recorded.json"), "cut off")
	g := &tellGitHub{}
	if _, err := tellOnce(t, g, dir, "-plans", plans); err != nil {
		t.Fatal(err)
	}
	if len(g.issues) != 2 || !strings.Contains(g.issues[1].Title, "TestX") {
		t.Fatalf("wrote %q; want one issue of the modules that were not judged and one of the failed test", g.wrote)
	}
	const want = "It did not judge `other (its file is of the commit 111111111111)`, `part (2 tests of the rest have no result)`, `torn (its file cannot be read)`, `e2e`, `left`:"
	if !strings.Contains(g.issues[0].Body, want) {
		t.Errorf("the issue does not say %q: %s", want, g.issues[0].Body)
	}
	// Without the plans nothing says which modules are missing.
	g = &tellGitHub{}
	if _, err := tellOnce(t, g, judged(t, flaky("TestX"))); err != nil || len(g.issues) != 1 {
		t.Errorf("wrote %q (%v); want the issue of the failed test alone", g.wrote, err)
	}
}

func TestTellTriesAWriteOnceAndFailsWhenGitHubRefusesIt(t *testing.T) {
	t.Parallel()
	const right = `"issues: write" among the permissions of the job`
	for _, row := range []struct {
		name, method, words string
		status              int
		wrote               int
		says, not           string
	}{
		{"no right to write", http.MethodPost, "Resource not accessible by integration", http.StatusForbidden, 2, right, "\x00"},
		{"no right to read", http.MethodGet, "Resource not accessible by integration", http.StatusForbidden, 0, right, "\x00"},
		{"no issues that the token sees", http.MethodGet, "Not Found", http.StatusNotFound, 0, right, "\x00"},
		{"too much at once", http.MethodPost, "You have exceeded a secondary rate limit", http.StatusForbidden, 2, "secondary rate limit", right},
		{"a text GitHub does not take", http.MethodPost, "body is too long", http.StatusUnprocessableEntity, 2, "body is too long", right},
	} {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel()
			g := &tellGitHub{refuse: func(r *http.Request, _ string) (int, string) {
				if r.Method == row.method {
					return row.status, row.words
				}
				return 0, ""
			}}
			_, err := tellOnce(t, g, judged(t, flaky("TestX"), flaky("TestY")))
			if err == nil || !strings.Contains(err.Error(), row.says) || strings.Contains(err.Error(), row.not) {
				t.Errorf("the answer is %v; want that it says %q, and not %q", err, row.says, row.not)
			}
			if len(g.wrote) != row.wrote || row.wrote == 2 && (!strings.Contains(g.wrote[0], "TestX") || !strings.Contains(g.wrote[1], "TestY")) {
				t.Errorf("wrote %q; want one try for each of the two tests, and none where the issues were not read", g.wrote)
			}
		})
	}
	g := &tellGitHub{}
	if out, err := tellOnce(t, g, judged(t, flaky("TestX")), "-dry-run"); err != nil || len(g.wrote) != 0 || !strings.Contains(out, "would write an issue") {
		t.Errorf("a dry run: wrote %q, said %q, %v", g.wrote, out, err)
	}
	// The issues are looked for among those of -creator: a token of another
	// user would file each of them again and again.
	g = &tellGitHub{user: "somebody"}
	if _, err := tellOnce(t, g, judged(t, flaky("TestX"))); err == nil || !strings.Contains(err.Error(), "#100 is an issue of somebody") || !strings.Contains(err.Error(), "-creator") {
		t.Errorf("a token of another user: %v; want that -creator is to name it", err)
	}
}

// What a test printed, its name and why it has its class may hold anything. In
// an issue nothing of it is markup: it ends no block, begins no comment, and
// names no person and no other issue.
func TestNothingThatATestSaysIsMarkupInItsIssue(t *testing.T) {
	t.Parallel()
	const evil = "` @somebody #12 <!-- ``` ````` [x](y)"
	output := "```\n" + evil + "\n~~~\n``````\n    " + evil + "\n-->"
	test := redTest{
		attributed: attributed{ID: "web/e2e shows `a`\n\n" + evil, Class: testimpact.ClassUnknown, Why: "git: fatal\n\n" + evil},
		module:     "web/e2e", plain: "it ran `so`", output: output,
	}
	alone := test.finding("Seen in x, at y.")
	all := findings([]redTest{test, test}, []string{"web-e2e (" + evil + ")"}, "Seen in x, at y.", 1)
	for name, text := range map[string]string{"issue": alone.body, "comment": alone.again, "no verdict": all[0].body, "many": all[1].body} {
		if shown := proseOf(t, text); strings.ContainsAny(shown, "@#<`") || strings.Contains(shown, "](") {
			t.Errorf("the %s holds this outside of code: %q", name, shown)
		}
	}
	if !strings.Contains(alone.body, output) {
		t.Errorf("the issue does not show what the test printed as it is: %s", alone.body)
	}
	if n := len([]rune(alone.title)); n > 256 || strings.Contains(alone.title, "\n") {
		t.Errorf("the title %q is not one line of 256 characters at most", alone.title)
	}
	long := attributed{ID: "libs/app/pg Test" + strings.Repeat("ä", 400), Class: testimpact.ClassFlake}
	if n := len([]rune(redTest{attributed: long, module: "libs/app"}.finding("").title)); n != 256 {
		t.Errorf("the title of a test with a long name has %d characters; GitHub takes 256", n)
	}
}

// proseOf is what of a text of an issue is no code: it reads blocks between
// two fences and spans between two equal runs of backticks, as Markdown does.
func proseOf(t *testing.T, text string) string {
	t.Helper()
	var prose strings.Builder
	block := 0
	for line := range strings.Lines(text) {
		run := len(line) - len(strings.TrimLeft(line, "`"))
		switch {
		case block > 0 && run >= block && strings.TrimSpace(line[run:]) == "":
			block = 0
			continue
		case block > 0:
			continue
		case run >= 3 && !strings.Contains(line[run:], "`"):
			block = run
			continue
		}
		for rest := line; rest != ""; {
			at := strings.IndexByte(rest, '`')
			if at < 0 {
				prose.WriteString(rest)
				break
			}
			prose.WriteString(rest[:at])
			rest = rest[at:]
			open := len(rest) - len(strings.TrimLeft(rest, "`"))
			end := -1
			for i := open; i < len(rest); {
				if rest[i] != '`' {
					i++
					continue
				}
				n := len(rest[i:]) - len(strings.TrimLeft(rest[i:], "`"))
				if n == open {
					end = i + n
					break
				}
				i += n
			}
			if end < 0 {
				prose.WriteString(rest)
				break
			}
			rest = rest[end:]
		}
	}
	if block > 0 {
		t.Errorf("a block of code is not closed: %s", text)
	}
	return prose.String()
}

// What a test printed may look like the mark of another issue, and a person
// may edit an issue in a browser, which ends its lines in "\r\n".
func TestAnIssueIsKnownByItsLastMark(t *testing.T) {
	t.Parallel()
	const another, own = "<!-- testimpact tell: libs/app/pg TestY -->", "<!-- testimpact tell: " + tellX + " -->"
	for body, want := range map[string]string{
		"```text\n" + another + "\n```\n\n" + own + "\n":           tellX,
		"edited\r\n" + another + "\r\n" + own + "\r\nand more\r\n": tellX,
		own:                                tellX,
		"an issue of somebody else":        "",
		"a text that quotes `" + own + "`": "",
	} {
		if got := keyOf(body); got != want {
			t.Errorf("the issue %q is of %q; want %q", body, got, want)
		}
	}
}

// What a failed test printed last goes from its shard to the recorded tests,
// where tell reads it, and into no map.
func TestMergeHandsWhatAFailedTestPrintedToTellAndKeepsItInNoMap(t *testing.T) {
	t.Parallel()
	r, _ := twoTests(t)
	dir := t.TempDir()
	out, recorded := filepath.Join(dir, "map.json.gz"), filepath.Join(dir, "recorded.json")
	plan := writeJSON(t, filepath.Join(dir, "plan.json"), testimpact.Plan{Module: "e2e", Mode: testimpact.ModeFull})
	const printed = "    a_test.go:9: got 3, want 4\n--- FAIL: TestF (0.01s)"
	pass := func(variant string, f testimpact.Test) string {
		f.Package, f.Name = "e2e/a", "TestF"
		m := testimpact.Build(secondCommit, "e2e", nil, []testimpact.Recorded{
			{Test: f, Funcs: []string{"libs/p/p.go#F"}},
			{Test: testimpact.Test{Package: "e2e/a", Name: "TestG", Passed: true}, Funcs: []string{"libs/p/p.go#G"}},
		}, nil)
		m.Variant = variant
		return r.writeMap("shard"+variant, m)
	}
	// It failed in the pass of a variant alone.
	if err := r.do(io.Discard, "merge", "-root", r.root, "-plan", plan, "-recorded", recorded, "-out", out,
		pass("", testimpact.Test{Passed: true}), pass("proxy", testimpact.Test{Output: printed, Partial: true})); err != nil {
		t.Fatalf("merge: %v", err)
	}
	var done recordedTests
	if err := json.Unmarshal(mustRead(t, recorded), &done); err != nil || len(done.Outputs) != 1 || done.Outputs["e2e/a TestF"] != printed {
		t.Errorf("the recorded tests hold %q (%v); want what TestF printed and nothing of TestG", done.Outputs, err)
	}
	// Nor does the map keep that the record is of the test's second run alone.
	if m, _ := readMap(out); m == nil || len(m.Tests) != 2 || m.Tests[0].Output != "" || m.Tests[1].Output != "" || m.Tests[0].Partial {
		t.Errorf("the map merge wrote: %+v; want its tests without what they printed", m)
	}
}

// A test that failed when it ran plainly is told as one that failed when it
// was recorded, with how its package ran.
func TestTellShowsWhatATestPrintedThatFailedPlainly(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeJSON(t, filepath.Join(dir, "libs-app.recorded.json"), recordedTests{Commit: tellCommit, Failed: []string{tellX}, Rest: &restDone{
		Failed: map[string]plainFailure{tellX: {Variant: "proxy", Skip: []string{"TestPicked"}, Output: "got 5, want 6"}},
	}})
	g := &tellGitHub{}
	if _, err := tellOnce(t, g, dir); err != nil || len(g.issues) != 1 {
		t.Fatalf("wrote %q (%v); want one issue", g.wrote, err)
	}
	for _, want := range []string{"got 5, want 6", "It failed in a plain run of the variant proxy (go test -count=1 -skip '^(TestPicked)$' . in libs/app/pg)"} {
		if !strings.Contains(g.issues[0].Body, want) {
			t.Errorf("the issue does not say %q: %s", want, g.issues[0].Body)
		}
	}
}
