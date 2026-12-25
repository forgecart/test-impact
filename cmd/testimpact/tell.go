// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

// The alarm of the run after a merge. A test that fails there fails after its
// change has landed: no pull request is red for it, and nobody has to look at
// the run. tell files an issue of the repository for it, one a test, and says
// in it what the run itself found out: whether it fails again or passed when
// it ran again (attribute.go), the landing that broke it, what it printed.
//
// It is for a run that ended red: one that names no failed test it takes for one
// that gave no verdict.
//
// How urgent an issue is follows from the class alone (urgencyOf). A test
// that a landing broke is the most urgent: every later plan of its module
// picks it, and every one of those gates is red. A test that passed when it
// ran again is not, but each further time it is seen while its issue is open
// raises it by one.
//
// One issue a test: its body names the test in a comment that no reader sees
// (tellMark). While it is open, a further failure is a comment on it, at most
// mostComments of them, and a run that is told twice says nothing the second
// time (again). Two runs that file an issue of the same at the same moment
// keep the older one (alone).
//
// Once it is closed, a failure of a commit that landed before the close says
// nothing, since that run did not hold the cure yet (landedAt); one of a later
// commit opens a new issue that names the one before. The closed one is never
// opened again: a reader that made a task of it may hold it for done.
//
// What a test printed, what it is called and why it has its class may hold
// anything. An issue shows them as code (code, fenced), so that nothing in
// them ends the block, names a person or hides the rest of the text.

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
	"github.com/forgecart/test-impact/internal/secret"
)

const (
	// mostComments is how many comments tell writes on one issue: a sighting
	// more says nothing new, and an issue that grows by one a day is read by
	// nobody.
	mostComments = 5
	// closedPages is how many pages of 100 closed issues of the creator are
	// read, those that changed last first. The open ones are all read: one
	// that is missed is filed twice.
	closedPages = 5
	// namedTests is how many tests the one issue of a run names.
	namedTests = 40
	// mostTitle is how many characters GitHub takes as a title, and mostWhy
	// how many an issue shows of why a test has its class: that may hold what
	// a program said.
	mostTitle = 256
	mostWhy   = 500
	// closing is how long GitHub may take, once a change has landed, to close
	// the issue that it cures.
	closing = time.Minute
	// eventFile is the variable that names the file of the event a workflow's
	// run was started by.
	eventFile = "GITHUB_EVENT_PATH"
	// seenIn is how the sentence starts that says which run saw a failure,
	// and with it every comment of tell.
	seenIn = "Seen in "
	// rightNeeded names the right that a token without it is refused for.
	rightNeeded = "the token needs the right to write issues (in a workflow, \"issues: write\" among the permissions of the job)"
	// noCure and stuck end what an issue says is to do: what cures no test
	// that is broken, and what whoever finds no cause does.
	noCure = " A skip, a repeat, a longer time limit or a weaker check is no cure."
	stuck  = " If you do not find the cause, write down what you ruled out and say that you are stuck; do not close this.\n"
)

// The keys of the issues that are of no single test.
const (
	// keyMany: more tests failed in a run than it files an issue each for.
	keyMany = "many"
	// keyNoVerdict: the run failed and names no failed test.
	keyNoVerdict = "no verdict"
)

// tellMark is the line of an issue's body that says what it is of. A browser
// ends the lines of a text that was edited there in "\r\n".
var tellMark = regexp.MustCompile(`(?m)^<!-- testimpact tell: (.+) -->\r?$`)

// keyOf is what an issue of tell is of, "" for one that is not tell's. The
// mark is the last line of the text: one that a test printed stands above it.
func keyOf(body string) string {
	marks := tellMark.FindAllStringSubmatch(body, -1)
	if len(marks) == 0 {
		return ""
	}
	return marks[len(marks)-1][1]
}

// oneLine is text in one line of at most most characters.
func oneLine(text string, most int) string {
	line := []rune(strings.Join(strings.Fields(text), " "))
	if len(line) > most {
		line = append(line[:most-1], '…')
	}
	return string(line)
}

// fence is a run of backticks that text holds no equal of, at least least.
func fence(text string, least int) string {
	run := 0
	for _, r := range text {
		if r != '`' {
			run = 0
			continue
		}
		run++
		least = max(least, run+1)
	}
	return strings.Repeat("`", least)
}

// code is one line of text as code within a sentence.
func code(text string) string {
	marks := fence(text, 1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		text = " " + text + " "
	}
	return marks + text + marks
}

// fenced is text as a block of code.
func fenced(text string) string {
	marks := fence(text, 3)
	return marks + "text\n" + text + "\n" + marks
}

// priorityLabel is an urgency's label, 0 the most urgent.
func priorityLabel(urgency int) string { return "priority:p" + strconv.Itoa(urgency) }

// urgencyOf is how urgent a failed test of the class is when it is first
// seen, and the most urgent it becomes by being seen again.
func urgencyOf(class testimpact.FailureClass) (first, most int) {
	switch class {
	case testimpact.ClassLandedRed, testimpact.ClassMetBy, testimpact.ClassNarrowingMiss, testimpact.ClassRuleGap:
		return 0, 0
	case testimpact.ClassFlake, testimpact.ClassRecorderOnly:
		return 2, 1
	default:
		// Red before, not judged, or of no landing that is certain: it failed
		// and nothing says that it passes.
		return 1, 0
	}
}

// redTest is one failed test of the run.
type redTest struct {
	attributed
	module string
	// plain says of a test that failed in a plain run how it ran there, and
	// output is what is kept of what it printed (kept).
	plain, output string
}

// finding is one thing the run has to tell: a failed test, many of them, or
// that it gave no verdict.
type finding struct {
	key         string
	title, body string
	again       string
	first, most int
}

// issue is one issue of the repository.
type issue struct {
	Number   int                     `json:"number"`
	State    string                  `json:"state"`
	Body     string                  `json:"body"`
	Comments int                     `json:"comments"`
	ClosedAt time.Time               `json:"closed_at"`
	Labels   []struct{ Name string } `json:"labels"`
	User     struct{ Login string }  `json:"user"`
	Pull     *struct{}               `json:"pull_request"`
	// key is what tell wrote it of (keyOf).
	key string
}

// urgency is the most urgent priority label the issue carries, 3 for none.
func (i issue) urgency() int {
	out := 3
	for _, l := range i.Labels {
		for n := range 3 {
			if l.Name == priorityLabel(n) {
				out = min(out, n)
			}
		}
	}
	return out
}

func tell(ctx context.Context, args []string, w world, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("testimpact tell", flag.ContinueOnError)
	flags.SetOutput(stderr)
	root := flags.String("root", ".", "workspace root: a clone that holds the run's commit, and says when it was made where no push event says when it landed (GITHUB_EVENT_PATH)")
	dir := flags.String("dir", "", "the directory of the run's judged files: <slug>.recorded.json (merge -recorded) and beside it <slug>.attribution.json (attribute -out); a run without one names no failed test")
	plans := flags.String("plans", "", "the directory of the run's plans, <slug>/plan.json each: a module planned there without a judged file in -dir gave no verdict")
	repo := flags.String("repo", "", "the repository, owner/name")
	api := flags.String("api", "https://api.github.com", "the base of GitHub's REST API")
	run := flags.String("run", "", "the page of the run on GitHub: what a run has told, it does not tell again")
	commit := flags.String("commit", "", "the commit the run is of")
	creator := flags.String("creator", "github-actions[bot]", "who the token's issues are of: the issues tell knows are those of this user")
	most := flags.Int("most", 5, "file an issue each for at most this many failed tests; more are one issue of the run")
	dry := flags.Bool("dry-run", false, "read as always, and print what would be written")
	if err := flags.Parse(args); err != nil {
		return fail.Wrap(err, entry.CodeUsage, "parse flags")
	}
	base, err := url.Parse(*api)
	if err != nil || base.Host == "" || *dir == "" || *repo == "" || *run == "" || *commit == "" || *most < 1 {
		return fail.New(entry.CodeUsage, "tell takes -dir <judged files>, -repo owner/name, -run <page>, -commit <sha>, an -api URL and -most of at least 1")
	}
	token := secret.FromString(w.getenv(tokenVariable))
	defer token.Wipe()
	if token.IsEmpty() {
		return fail.New(entry.CodeUsage, "set "+tokenVariable+" to a token that may read and write the repository's issues; a token is never a flag")
	}
	red, lost, err := redTests(*dir, *commit)
	if err != nil {
		return err
	}
	absent, err := unjudgedModules(*plans, *dir)
	if err != nil {
		return err
	}
	t := &teller{
		ctx: ctx, w: w, client: &http.Client{Transport: w.transport, Timeout: requestTimeout}, token: token,
		at: base.JoinPath("repos", *repo).String(), creator: *creator, dry: *dry, out: stdout,
		seen: seenIn + *run + ", the run of every test after a merge, at " + *commit + ".",
	}
	if t.landed, err = landedAt(w.getenv, &git{ctx: ctx, root: *root, programs: w.programs}, *commit); err != nil {
		// Better told once too often than not at all.
		t.say("%v: the run is taken for one that held the cure of each closed issue", err)
		t.landed = w.clock.Now()
	}
	open, err := t.issues("state=open", 0)
	if err != nil {
		return err
	}
	closed, err := t.issues("state=closed&sort=updated", closedPages)
	if err != nil {
		return err
	}
	t.known = append(open, closed...)
	// What GitHub refuses of one finding keeps none of the others untold.
	var refused []error
	for _, f := range findings(red, append(lost, absent...), t.seen, *most) {
		refused = append(refused, t.tell(f))
	}
	return errors.Join(refused...)
}

// landedAt is when the commit landed: when it was pushed, as the push that
// started the run says. The commit itself only says when it was made. A merge
// queue makes it, runs the gate on it, and pushes it then, and GitHub closes
// the issue that it cures after that. Judged by when its commit was made, the
// cure's own run would be one without the cure. Where no such push started the
// run, that is all there is.
func landedAt(getenv func(string) string, g *git, commit string) (time.Time, error) {
	var push struct {
		After      string `json:"after"`
		Repository struct {
			// In seconds since 1970, in the event of a push.
			PushedAt int64 `json:"pushed_at"`
		} `json:"repository"`
	}
	if data, err := os.ReadFile(getenv(eventFile)); err == nil && json.Unmarshal(data, &push) == nil && push.After == commit && push.Repository.PushedAt > 0 {
		return time.Unix(push.Repository.PushedAt, 0), nil
	}
	said, err := g.output("show", "-s", "--format=%cI", commit)
	if err != nil {
		return time.Time{}, fail.Wrap(err, codeGit, "read when "+short(commit)+" was made")
	}
	made, err := time.Parse(time.RFC3339, strings.TrimSpace(string(said)))
	if err != nil {
		return time.Time{}, fail.Wrap(err, codeGit, "read when "+short(commit)+" was made")
	}
	return made, nil
}

// redTests reads the judged files: the failed tests of every module, the most
// urgent first, and the modules whose file does not judge each of their tests.
func redTests(dir, commit string) (red []redTest, lost []string, err error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.recorded.json"))
	if err != nil {
		return nil, nil, fail.Wrap(err, entry.CodeUsage, "read "+dir)
	}
	for _, file := range files {
		slug := strings.TrimSuffix(filepath.Base(file), ".recorded.json")
		without := func(why string) { lost = append(lost, slug+" ("+why+")") }
		var done recordedTests
		if data, err := os.ReadFile(file); err != nil || json.Unmarshal(data, &done) != nil {
			without("its file cannot be read")
			continue
		}
		if done.Commit != commit {
			without("its file is of the commit " + short(done.Commit))
			continue
		}
		var plainly map[string]plainFailure
		if done.Rest != nil {
			plainly = done.Rest.Failed
			if why := done.Rest.missing(); why != "" {
				without(why)
			}
		}
		var a attributionFile
		if data, err := os.ReadFile(filepath.Join(dir, slug+".attribution.json")); err == nil {
			// One that does not read leaves its tests without a class.
			_ = json.Unmarshal(data, &a)
		}
		classed := map[string]attributed{}
		for _, t := range a.Tests {
			classed[t.ID] = t
		}
		for _, id := range done.Failed {
			t, ok := classed[id]
			if !ok {
				t = attributed{ID: id, Why: "nothing, for attribute gave it no class"}
			}
			r := redTest{attributed: t, module: cmp.Or(a.Module, slug), output: done.Outputs[id]}
			if how, ok := plainly[id]; ok {
				r.plain, r.output = how.text(id), cmp.Or(r.output, how.Output)
			}
			red = append(red, r)
		}
	}
	slices.SortFunc(red, func(a, b redTest) int {
		x, _ := urgencyOf(a.Class)
		y, _ := urgencyOf(b.Class)
		return cmp.Or(cmp.Compare(x, y), cmp.Compare(a.ID, b.ID))
	})
	return red, lost, nil
}

// unjudgedModules are the slugs of the modules that had a test to run, by
// their plans, and have no judged file in dir: a job that was to record or to
// fold them was lost.
func unjudgedModules(plans, dir string) ([]string, error) {
	if plans == "" {
		return nil, nil
	}
	files, err := filepath.Glob(filepath.Join(plans, "*", "plan.json"))
	if err != nil {
		return nil, fail.Wrap(err, entry.CodeUsage, "read "+plans)
	}
	var lost []string
	for _, file := range files {
		slug := filepath.Base(filepath.Dir(file))
		p, _, err := readRecordingPlan(file)
		if err == nil && (p.Tests == 0 || p.Mode == testimpact.ModeEmpty && (p.Rest == nil || p.Rest.Tests == 0)) {
			continue
		}
		if !isFile(filepath.Join(dir, slug+".recorded.json")) {
			lost = append(lost, slug)
		}
	}
	return lost, nil
}

// findings are what the run has to tell: of its failed tests, and of the
// modules it did not judge.
func findings(red []redTest, lost []string, seen string, most int) []finding {
	var out []finding
	if len(red) == 0 || len(lost) > 0 {
		of := "It names no failed test"
		if len(lost) > 0 {
			for i, module := range lost {
				lost[i] = code(oneLine(module, mostWhy))
			}
			of = "It did not judge " + strings.Join(lost, ", ")
		}
		out = append(out, finding{
			key: keyNoVerdict, title: "ci(testimpact): cure a run after a merge that gave no verdict", first: 2, most: 0,
			body: seen + "\n\nThe run failed or was cut. " + of + ": a job was lost, ran out of its time or could not start. Until a later run ends green, nothing has shown that what landed is whole.\n\n" +
				"**What to do.** When a later run of the workflow is green, close this: it ran every test. When it comes again, the net under the choice of tests is down: cure what the job's log names. When jobs run out of their time, the run has outgrown its shape: larger groups in the merge queue first, then `testimpact plan -rest` (docs/after-merge.md), by which every test still runs. Never leave a test or a module out.\n",
			again: seen + " " + of + ".",
		})
	}
	if len(red) > most {
		var list strings.Builder
		first := 2
		for i, t := range red {
			at, _ := urgencyOf(t.Class)
			first = min(first, at)
			if i < namedTests {
				_, _ = fmt.Fprintf(&list, "- %s failed %s (%s)\n", code(oneLine(t.ID, mostWhy)), t.words(), code(oneLine(t.Why, mostWhy)))
			}
		}
		if len(red) > namedTests {
			_, _ = fmt.Fprintf(&list, "- and %d more\n", len(red)-namedTests)
		}
		return append(out, finding{
			key: keyMany, title: fmt.Sprintf("fix: cure %d tests that failed after a merge", len(red)), first: first, most: 0,
			body:  seen + "\n\n" + list.String() + "\n**What to do.** So many at once have one cause most often: a landing, the tests' database, the machine. Look for it before you look at a test." + noCure + stuck,
			again: seen + "\n\n" + list.String(),
		})
	}
	for _, t := range red {
		out = append(out, t.finding(seen))
	}
	return out
}

// words says the class in words, after "failed after a merge".
func (t attributed) words() string {
	switch t.Class {
	case testimpact.ClassFlake:
		return "and passed when it ran again at the same commit: it fails at random"
	case testimpact.ClassRecorderOnly:
		return "under the recorder alone: it passes with go test"
	case testimpact.ClassInherited:
		return "as it had in the run before"
	case testimpact.ClassLandedRed:
		return "as it had in the gate of the change that broke it, which landed all the same"
	case testimpact.ClassMetBy:
		return "since a change broke it whose gate left it out of the pass of the variant " + t.Variant + " by metBy"
	case testimpact.ClassNarrowingMiss:
		return "since a change broke it whose gate left it out by its impact levels"
	case testimpact.ClassRuleGap:
		return "since a change broke it that no rule of the choice picks it for"
	}
	if t.Landing != "" {
		return "and which change broke it is not certain"
	}
	return "and the change that broke it was not found"
}

func (t redTest) finding(seen string) finding {
	key := strings.Join(strings.Fields(t.ID), " ")
	pkg, name, _ := strings.Cut(key, " ")
	first, most := urgencyOf(t.Class)
	random := t.Class == testimpact.ClassFlake || t.Class == testimpact.ClassRecorderOnly
	kind, state, count := "fix", ", red on the trunk", "1"
	if random {
		kind, state, count = "test", ", which fails at random", "50"
	}
	see := []string{"go", "test", "-race", "-count=" + count, "-run", "^" + regexp.QuoteMeta(name) + "$", "./" + pkg}
	if t.Class == testimpact.ClassRecorderOnly {
		see = []string{"testimpact", "record", "-module", t.module, "-packages", pkg, "-out", "shard.json.gz"}
		if t.Variant != "" {
			see = append(see, "-variant", t.Variant)
		}
	}
	why := code(oneLine(t.Why, mostWhy))
	var body strings.Builder
	_, _ = fmt.Fprintf(&body, "%s of %s failed after a merge, %s.\n\n%s What the run found out: %s.\n", code(name), code(pkg), t.words(), seen, why)
	if t.Landing != "" {
		certain := "The change that broke it"
		if t.Class == testimpact.ClassUnknown {
			// Its gate passed the test, or what that ran cannot be read.
			certain = "The change that may have broken it"
		}
		_, _ = fmt.Fprintf(&body, "\n%s: %s%s.\n", certain, t.Landing, pullText(t.PullRequest))
	}
	if len(t.Suspects) > 0 {
		_, _ = fmt.Fprintf(&body, "\nOne of these changes may have broken it: %s.\n", strings.Join(t.Suspects, ", "))
	}
	if len(t.Rules) > 0 {
		_, _ = fmt.Fprintf(&body, "\nThe rules that left it out: %v. Say so in an issue of forgecart/test-impact too, for the choice missed it. That repository is public: name nothing of this one there.\n", t.Rules)
	}
	if t.Class == testimpact.ClassMetBy {
		body.WriteString("\nThe variant's metBy (.testimpact.yaml) names the functions by which a test meets what the variant changes. This one came to none of them before, and met it all the same: look whether a function is missing there, or whether the change led the test to one for the first time.\n")
	}
	if t.plain != "" {
		_, _ = fmt.Fprintf(&body, "\nHow it ran: %s\n", code(t.plain))
	}
	printed := ""
	if t.output != "" {
		printed = "\nWhat it printed:\n\n" + fenced(t.output) + "\n"
	}
	body.WriteString(printed)
	pass := ""
	if t.Variant != "" {
		pass = ", in the pass of the variant " + code(t.Variant) + ": with its build tags, and its variables set"
	}
	_, _ = fmt.Fprintf(&body, "\nTo see it: %s%s\n", code(shellLine(see)), pass)
	if random {
		body.WriteString("\n**What to do.** Find why it can fail, then make that cause come every time: under it the old form fails in each run and the new one in none, and the pull request shows both. The cause can lie in the code and not in the test; say which. A longer time limit, a skip, a repeat or a weaker check without that proof is no cure." + stuck)
	} else {
		body.WriteString("\n**What to do.** The trunk is broken, and every change that this test is picked for is red until it is cured: mend it, or take the change back." + noCure + stuck)
	}
	return finding{
		key: key, title: oneLine(kind+"("+path.Base(t.module)+"): cure "+name+state, mostTitle), body: body.String(), first: first, most: most,
		again: seen + " It failed " + t.words() + " (" + why + ").\n" + printed,
	}
}

func pullText(number int) string {
	if number == 0 {
		return ""
	}
	return " (#" + strconv.Itoa(number) + ")"
}

// teller writes the issues of one run.
type teller struct {
	ctx    context.Context
	w      world
	client *http.Client
	token  secret.Value
	// at is the repository's path in GitHub's API, creator who the token's
	// issues are of, and known the issues of it that tell wrote.
	at, creator string
	known       []issue
	dry         bool
	// seen is the sentence that says which run it is, and landed when the
	// run's commit landed (landedAt).
	seen   string
	landed time.Time
	out    io.Writer
}

// say prints one line of what tell did, or why it did nothing.
func (t *teller) say(format string, args ...any) {
	_, _ = fmt.Fprintf(t.out, "testimpact: tell: "+format+"\n", args...)
}

// list reads a list of GitHub's: at most pages of it, every one for 0.
func list[T any](t *teller, query string, pages int) ([]T, error) {
	var all []T
	next := t.at + query
	for page := 1; next != "" && (pages == 0 || page <= pages); page++ {
		body, after, err := askGitHubAgain(t.ctx, t.w.clock, t.client, t.token, next)
		if err != nil {
			what := "read the repository's issues"
			if said := err.Error(); strings.Contains(said, "answered 403") || strings.Contains(said, "answered 404") {
				what += "; " + rightNeeded
			}
			return nil, fail.Wrap(err, codeFetch, what)
		}
		var read []T
		if err := json.Unmarshal(body, &read); err != nil {
			return nil, fail.Wrap(err, codeFetch, "read the repository's issues")
		}
		all = append(all, read...)
		next = after
	}
	return all, nil
}

// issues are the issues that tell wrote, of those the query asks for.
func (t *teller) issues(query string, pages int) ([]issue, error) {
	all, err := list[issue](t, "/issues?per_page=100&creator="+url.QueryEscape(t.creator)+"&"+query, pages)
	var known []issue
	for _, i := range all {
		if i.key = keyOf(i.Body); i.key != "" && i.Pull == nil {
			known = append(known, i)
		}
	}
	return known, err
}

// tell files f, says it on its open issue, or says nothing.
func (t *teller) tell(f finding) error {
	var open, closed *issue
	for i := range t.known {
		known := &t.known[i]
		switch {
		case known.key != f.key:
		case known.State == "open":
			if open == nil || known.Number < open.Number {
				open = known
			}
		case closed == nil || known.ClosedAt.After(closed.ClosedAt):
			closed = known
		}
	}
	switch {
	case open != nil:
		return t.again(f, *open)
	case closed != nil && closed.ClosedAt.After(t.landed.Add(closing)):
		t.say("%s: nothing: #%d was closed after this run's commit landed, so the run did not hold its cure yet", f.key, closed.Number)
		return nil
	}
	body := f.body
	if closed != nil {
		body += fmt.Sprintf("\nIt was told and closed before: #%d. Look there first: what was cured may not have been the whole cause.\n", closed.Number)
	}
	body += "\n<!-- testimpact tell: " + f.key + " -->\n"
	answer, err := t.write("an issue for "+f.key, http.MethodPost, "/issues", map[string]any{
		"title": f.title, "body": body, "labels": []string{priorityLabel(f.first)},
	})
	if err != nil || t.dry {
		return err
	}
	var filed issue
	if err := json.Unmarshal(answer, &filed); err != nil || filed.Number == 0 {
		return fail.New(codeFetch, "GitHub's answer does not name the issue it filed for "+f.key)
	}
	if !strings.EqualFold(filed.User.Login, t.creator) {
		return fail.Newf(entry.CodeUsage, "#%d is an issue of %s, and tell looks for its issues among those of %s: the next run would file it again; name the token's user by -creator", filed.Number, filed.User.Login, t.creator)
	}
	t.say("it is #%d", filed.Number)
	return t.alone(f, filed.Number)
}

// alone looks whether another run has filed an issue of the same at the same
// moment. The older of the two stays: the run of the other closes its own, and
// says on the older what it saw.
func (t *teller) alone(f finding, filed int) error {
	open, err := t.issues("state=open", 1)
	if err != nil {
		return err
	}
	first := issue{Number: filed}
	for _, i := range open {
		if i.key == f.key && i.Number < first.Number {
			first = i
		}
	}
	if first.Number == filed {
		return nil
	}
	// Without its mark it is no issue of tell any more.
	if _, err := t.write(fmt.Sprintf("the close of #%d, for #%d was filed at the same moment", filed, first.Number), http.MethodPatch, fmt.Sprintf("/issues/%d", filed), map[string]any{
		"state": "closed", "state_reason": "not_planned", "body": fmt.Sprintf("Another run filed #%d at the same moment. What this run saw is said there.\n", first.Number),
	}); err != nil {
		return err
	}
	return t.again(f, first)
}

// again says f on its open issue, unless this run has said it already. A
// sighting more raises the issue by one, up to the most urgent its class
// becomes, and at once to what the class is where that is more urgent. The
// label is added beside the old one: whoever ranks by them takes the most
// urgent of several.
func (t *teller) again(f finding, open issue) error {
	said := []string{open.Body}
	if open.Comments > 0 {
		comments, err := list[struct {
			Body string
			User struct{ Login string }
		}](t, fmt.Sprintf("/issues/%d/comments?per_page=100", open.Number), 0)
		if err != nil {
			return err
		}
		for _, c := range comments {
			// What others write there says nothing of a sighting: in a public
			// repository anyone may, and the page of a run is known before it
			// ends.
			if strings.EqualFold(c.User.Login, t.creator) && strings.HasPrefix(c.Body, seenIn) {
				said = append(said, c.Body)
			}
		}
	}
	if slices.ContainsFunc(said, func(text string) bool { return strings.Contains(text, t.seen) }) {
		t.say("%s: nothing: #%d says already what this run saw", f.key, open.Number)
		return nil
	}
	now := open.urgency()
	if raised := min(max(f.most, now-1), f.first); raised < now {
		if _, err := t.write(fmt.Sprintf("p%d on #%d", raised, open.Number), http.MethodPost, fmt.Sprintf("/issues/%d/labels", open.Number),
			map[string]any{"labels": []string{priorityLabel(raised)}}); err != nil {
			return err
		}
	}
	if len(said) > mostComments {
		t.say("%s: #%d is open and holds %d comments of this command: nothing more is said there", f.key, open.Number, len(said)-1)
		return nil
	}
	_, err := t.write(fmt.Sprintf("a comment on #%d for %s", open.Number, f.key), http.MethodPost, fmt.Sprintf("/issues/%d/comments", open.Number), map[string]any{"body": f.again})
	return err
}

// write sends one change, once, and returns GitHub's answer: a second try
// could tell one failure twice.
func (t *teller) write(what, method, where string, change map[string]any) ([]byte, error) {
	data, err := json.Marshal(change)
	if err != nil {
		return nil, fail.Wrap(err, codeFetch, "write "+what)
	}
	if t.dry {
		t.say("would write %s: %s", what, data)
		return nil, nil
	}
	req, err := http.NewRequestWithContext(t.ctx, method, t.at+where, bytes.NewReader(data))
	if err != nil {
		return nil, fail.Wrap(err, codeFetch, "build the request")
	}
	req.Header.Set("Authorization", "Bearer "+string(t.token.Reveal()))
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, fail.Wrap(err, codeFetch, "GitHub did not answer: "+what+" may not be written")
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fail.Wrap(err, codeFetch, "GitHub's answer broke off: "+what+" may not be written")
	}
	if resp.StatusCode/100 != 2 {
		return nil, fail.New(codeFetch, what+" is not written: "+refusal(resp.StatusCode, answer))
	}
	t.say("wrote %s", what)
	return answer, nil
}

// refusal says why GitHub did not take a change: in its own words, and by the
// right that is missing where the token may not write issues. GitHub refuses
// with the same status whoever writes too much at once.
func refusal(status int, answer []byte) string {
	said := oneLine(string(answer), mostWhy)
	if (status == http.StatusForbidden || status == http.StatusNotFound) && !strings.Contains(said, "rate limit") {
		said += "; " + rightNeeded
	}
	return fmt.Sprintf("GitHub answered %d %s", status, said)
}
