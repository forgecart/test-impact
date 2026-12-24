// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
)

// leftLater is the note of a file whose run of every test -full-later leaves
// to a later run of the change.
func leftLater(file string) string {
	return "-full-later: " + file + " changed: a later run of this change runs every test for it before it lands (once), so it is judged as any other file here"
}

// laterArgs are the arguments that turn those of a history (args) into the
// ones of a run that leaves every test for the files marked once to a later
// one.
func laterArgs(more ...string) []string {
	return append([]string{"-proven", "", "-full-later"}, more...)
}

// pushed plans the change as a push to its pull request does, its earlier
// head from the commit it was made on, and leaves the run of every test to a
// later run.
func (h *provenHistory) pushed(more ...string) (testimpact.Plan, string) {
	h.t.Helper()
	h.git("checkout", "-q", h.earlier)
	defer h.git("checkout", "-q", h.head)
	return h.plan(append(laterArgs("-base", h.fork, "-head", h.earlier), more...)...)
}

// queued plans the change as a merge queue does after the pushes, on the
// trunk's tip: the later run, without the flag.
func (h *provenHistory) queued(more ...string) testimpact.Plan {
	h.t.Helper()
	plan, _ := h.plan(append([]string{"-proven", ""}, more...)...)
	return plan
}

// The push leaves every test for a file whose rules are all marked once to the
// merge queue's run, whatever the file holds, and that run is of every test
// for each such file: also for one that is marked by the change itself, and
// for the config.
func TestAFileLeftToALaterRunIsTestedInFullThere(t *testing.T) {
	t.Parallel()
	const (
		code    = "package a\n\nfunc A() int { return 2 }\n"
		gate    = "tools/gate/gate.go"
		renamed = ".github/workflows/gate.yml"
		moved   = "more than its requirements: the go or toolchain line, a replace of anything but a module of the workspace by its own directory, an exclude, a retract, a godebug line, a comment"
		decides = "the selector's config decides every rule"
	)
	on := func(pairs ...string) step {
		files := map[string]string{}
		for i := 0; i+1 < len(pairs); i += 2 {
			files[pairs[i]] = pairs[i+1]
		}
		return step{files: files}
	}
	const gateRule = "  - {path: tools/gate/, why: \"the gate's own code\", once: true}\n"
	marked := marksToo(provenRules, provenConfig)
	unmarked := strings.Replace(provenRules, "own code\", once: true", "own code\"", 1)
	unruled := strings.Replace(provenRules, gateRule, "", 1)
	pin := strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.1.0", 1)
	cases := []struct {
		name  string
		first map[string]string
		// own is what the change does, landed what lands between the push and
		// the later run.
		own, landed step
		// config is the workspace's config file, by default provenConfig.
		config string
		// noted are the files the push leaves to the later run, and full its
		// reasons to run every test all the same; else it picks TestA alone
		// where picked is set, and no test where it is not.
		noted, full []string
		picked      bool
	}{
		{name: "a workflow", own: on(provenWorkflow, "jobs: two\n"), noted: []string{provenWorkflow}},
		{name: "a workflow and code, and a landing", own: on(provenWorkflow, "jobs: two\n", "libs/a/a.go", code), landed: on("libs/b/b.go", "package b\n"), noted: []string{provenWorkflow}, picked: true},
		{name: "a Go file of the gate", own: on(gate, strings.Replace(provenFiles[gate], "return 1", "return 2", 1)), noted: []string{gate}},
		{name: "a new file", own: on(renamed, "jobs: one\n"), noted: []string{renamed}},
		{name: "a deleted file", own: on(provenScript, ""), noted: []string{provenScript}},
		{name: "a renamed file", own: on(provenWorkflow, "", renamed, "jobs: one\n"), noted: []string{provenWorkflow, renamed}},
		{name: "an executable bit", own: step{exec: []string{provenScript}}, noted: []string{provenScript}},
		{
			name: "a second file whose rule is not marked once", own: on(provenWorkflow, "jobs: two\n", provenGen, "echo two\n"),
			noted: []string{provenWorkflow}, full: []string{runsEvery(provenGen, "it generates code")},
		},
		{
			name: "a second rule, not marked once", own: on(".github/workflows/images.yml", "jobs: one\n"),
			full: []string{runsEvery(".github/workflows/images.yml", "it builds what the tests run on")},
		},
		{
			name: "the workspace file", own: on("go.work", "go 1.27\n\nuse (\n\t./libs\n\t./apps/p\n)\n"),
			full: []string{runsEvery("go.work", "the workspace decides which modules every test binary is built from")},
		},
		{name: "a pinned tool", own: on(provenPin, pin), noted: []string{provenPin}},
		{name: "a new pinned tool", own: on("tools/pins/fmt/go.mod", "module example.com/pins/fmt\n"), noted: []string{"tools/pins/fmt/go.mod"}},
		{name: "a pinned tool that is gone", own: on(provenPin, ""), noted: []string{provenPin}},
		{
			// The workspace is built from what its go.mod requires.
			name: "a module that one of the workspace takes in by its directory", first: map[string]string{"libs/go.mod": provenFiles["libs/go.mod"] + "\nrequire example.com/pins/lint v0.0.0\n\nreplace example.com/pins/lint => ../tools/pins/lint\n"},
			own: on(provenPin, pin), noted: []string{provenPin}, full: []string{runsEvery(provenPin, "tools/pins/lint is no module of the workspace file: it is built with versions of its own")},
		},
		{
			// The versions of the workspace answer for it as ever.
			name: "a module of the workspace under a rule marked once", first: map[string]string{provenConfig: strings.Replace(provenRules, "tools/pins/", "apps/", 1)},
			own: on("apps/p/go.mod", "module "+fixturePrefix+"apps/p\n\ngo 1.26\n"), noted: []string{"apps/p/go.mod"}, full: []string{runsEvery("apps/p/go.mod", moved)},
		},
		{name: "the config, which nothing marks", own: on(provenConfig, provenRules+"quiet: [docs/]\n"), full: []string{runsEvery(provenConfig, decides)}},
		{name: "the config, marked by itself", first: map[string]string{provenConfig: marked}, own: on(provenConfig, marked+"quiet: [docs/]\n"), noted: []string{provenConfig}},
		{
			name: "a config of another name, marked by itself", first: map[string]string{"ci/selector.yaml": marksToo(provenRules, "ci/selector.yaml")}, own: on("ci/selector.yaml", marksToo(provenRules, "ci/selector.yaml")+"quiet: [docs/]\n"),
			config: "ci/selector.yaml", noted: []string{"ci/selector.yaml"},
		},
		{
			// The push goes by the changed config already: what that leaves out
			// is seen in the later run alone.
			name: "the config, and a file that ran every test by the one before", first: map[string]string{provenConfig: marked},
			own: on(provenConfig, strings.Replace(marked, "  - {path: tools/gen.sh, why: \"it generates code\"}\n", "", 1)+"quiet: [tools/gen.sh]\n", provenGen, "echo two\n"), noted: []string{provenConfig},
		},
		{
			name: "a rule that the change marks once", first: map[string]string{provenConfig: unmarked}, own: on(provenConfig, provenRules, provenScript, "echo two\n"),
			noted: []string{provenScript}, full: []string{runsEvery(provenConfig, decides)},
		},
		{
			name: "a rule that the change marks once, and the config with it", first: map[string]string{provenConfig: unmarked}, own: on(provenConfig, marked, provenScript, "echo two\n"),
			noted: []string{provenConfig, provenScript},
		},
		{
			name: "a rule that comes with the change", first: map[string]string{provenConfig: marksToo(unruled, provenConfig)}, own: on(provenConfig, marked, provenScript, "echo two\n"),
			noted: []string{provenConfig, provenScript},
		},
		{
			name: "a rule that a landing takes the mark from", own: on(provenScript, "echo two\n"), landed: on(provenConfig, unmarked),
			noted: []string{provenScript},
		},
		{
			// The config of the pushed tree says which rules are marked.
			name: "a rule that a landing marks once", first: map[string]string{provenConfig: unmarked}, own: on(provenScript, "echo two\n"), landed: on(provenConfig, provenRules),
			full: []string{runsEvery(provenScript, "the gate's own code")},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newProvenHistory(t, c.first, c.own, c.landed, nil)
			var more []string
			if c.config != "" {
				more = []string{"-config", filepath.Join(h.root, filepath.FromSlash(c.config))}
			}
			plan, printed := h.pushed(more...)
			var want []string
			for _, file := range slices.Sorted(slices.Values(c.noted)) {
				want = append(want, leftLater(file))
			}
			if !slices.Equal(plan.Notes, want) || !slices.Equal(plan.Full, c.full) {
				t.Errorf("notes %q, every test for %q; want %q, %q", plan.Notes, plan.Full, want, c.full)
			}
			for _, note := range want {
				if strings.Count(printed, "testimpact: "+note+"\n") != 1 {
					t.Errorf("the log does not hold the note %q once:\n%s", note, printed)
				}
			}
			mode := testimpact.ModeEmpty
			switch {
			case len(c.full) > 0:
				mode = testimpact.ModeFull
			case c.picked:
				mode = testimpact.ModePicked
			}
			if plan.Mode != mode || c.picked && (len(plan.Picks) != 1 || plan.Picks[0].Name != "TestA") {
				t.Errorf("mode %s, picks %+v; want %s, TestA picked: %t", plan.Mode, plan.Picks, mode, c.picked)
			}
			queued := h.queued(more...)
			if queued.Mode != testimpact.ModeFull || len(queued.Notes) > 0 {
				t.Errorf("the later run: %s, notes %q; want every test and no note", queued.Mode, queued.Notes)
			}
			for _, file := range c.noted {
				if !slices.ContainsFunc(queued.Full, func(why string) bool { return strings.HasPrefix(why, file+" changed: ") }) {
					t.Errorf("the push leaves %s to the later run, which runs every test for %q", file, queued.Full)
				}
			}
		})
	}
}

// Two pull requests leave the run of every test to the merge queue, the second
// one stacked on the first. The first one's workflow fails a test there, and it
// leaves. The second one holds that workflow too, and lands only after a run of
// every test for it: whether the gate judges an entry from the trunk or from
// the entry ahead of it (merge_group.base_sha), an earlier green run of the
// queue is no word on the workflow.
func TestAStackedChangeIsTestedInFullBeforeItLands(t *testing.T) {
	t.Parallel()
	first := step{files: map[string]string{provenWorkflow: "jobs: two\n"}}
	second := step{files: map[string]string{"libs/a/a.go": "package a\n\nfunc A() int { return 2 }\n"}}
	every := []string{runsEvery(provenWorkflow, "the workflows run the tests")}
	for _, c := range []struct {
		name string
		// ahead says that the gate judges an entry from the one ahead, and
		// mode what the plan of the second one's entry behind the first is
		// then: judged from the trunk it is of every test, and as red.
		ahead bool
		mode  string
	}{
		{"judged from the trunk", false, testimpact.ModeFull},
		{"judged from the entry ahead", true, testimpact.ModePicked},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := &provenHistory{realWorkspace: newRealWorkspace(t, provenFiles)}
			h.fork = h.git("rev-parse", "HEAD")
			h.git("branch", "-f", "trunk")
			// runs plans the commit from a base.
			runs := func(what, base, head, mode string, notes []string, more ...string) {
				h.base, h.head = base, head
				if plan, _ := h.plan(more...); plan.Mode != mode || !slices.Equal(plan.Notes, notes) || mode == testimpact.ModeFull && !slices.Equal(plan.Full, every) {
					t.Errorf("%s: %s for %q, notes %q; want %s for %q and %q", what, plan.Mode, plan.Full, plan.Notes, mode, every, notes)
				}
			}
			pushed := h.stack("the first one, pushed", h.fork, first)
			left := []string{leftLater(provenWorkflow)}
			runs("the push of the first", h.fork, pushed, testimpact.ModeEmpty, left, laterArgs()...)
			runs("the push of the second", h.fork, h.stack("the second one, pushed", pushed, second), testimpact.ModePicked, left, laterArgs()...)

			ahead := h.stack("the first one's entry", h.fork, first)
			runs("the entry of the first", h.fork, ahead, testimpact.ModeFull, nil, "-proven", "")
			behind, base := h.stack("the second one's entry", ahead, second), h.fork
			if c.ahead {
				base = ahead
			}
			runs("the entry of the second, behind the first", base, behind, c.mode, nil, "-proven", "")
			alone := h.stack("the second one's entry, alone", h.fork, step{files: map[string]string{provenWorkflow: first.files[provenWorkflow], "libs/a/a.go": second.files["libs/a/a.go"]}})
			h.earlier = behind
			runs("the entry of the second, alone", h.fork, alone, testimpact.ModeFull, []string{"-proven " + behind + " is not used: no changed file is one that it is sure to have run every test for and whose rules are all marked once"})
		})
	}
}

// Without -head the tree under test is the working tree. What is not
// committed does not land either: once it is, the later run sees it.
func TestAFileLeftToALaterRunNeedNotBeCommitted(t *testing.T) {
	t.Parallel()
	const untracked = ".github/workflows/new.yml"
	h := newProvenHistory(t, nil, step{files: map[string]string{"README.md": "the change\n"}}, step{}, nil)
	h.git("reset", "-q", "--hard", h.fork)
	for file, text := range map[string]string{provenWorkflow: "jobs: two\n", untracked: "jobs: one\n"} {
		if err := os.WriteFile(filepath.Join(h.root, filepath.FromSlash(file)), []byte(text), 0o600); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
	}
	if err := os.Remove(filepath.Join(h.root, filepath.FromSlash(provenScript))); err != nil {
		t.Fatalf("remove %s: %v", provenScript, err)
	}
	files := []string{provenWorkflow, untracked, provenScript}
	plan, _ := h.plan(laterArgs("-head", "")...)
	if want := []string{leftLater(files[0]), leftLater(files[1]), leftLater(files[2])}; plan.Mode != testimpact.ModeEmpty || !slices.Equal(plan.Notes, want) {
		t.Errorf("%s for %q, notes %q; want no test and %q", plan.Mode, plan.Full, plan.Notes, want)
	}
	if without := h.queued("-head", ""); without.Mode != testimpact.ModeFull || len(without.Full) != len(files) {
		t.Errorf("without the flag: %s for %q, want every test for each of %q", without.Mode, without.Full, files)
	}
}

// A recording is planned without a base, and leaves nothing to a later run. A
// plan without a map runs every test, and has no file to note.
func TestALaterRunIsForThePlanOfAChange(t *testing.T) {
	t.Parallel()
	h := newProvenHistory(t, nil, step{files: map[string]string{provenWorkflow: "jobs: two\n"}}, step{}, nil)
	const unused = "-full-later is not used: it is read with -base alone, for the plan of a change"
	plan, printed := h.plan(laterArgs("-base", "")...)
	if want := []string{runsEvery(provenWorkflow, "the workflows run the tests")}; plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Full, want) || !slices.Equal(plan.Notes, []string{unused}) {
		t.Errorf("%s for %q, notes %q; want every test for %q and %q", plan.Mode, plan.Full, plan.Notes, want, unused)
	}
	if strings.Count(printed, "testimpact: "+unused+"\n") != 1 {
		t.Errorf("the log does not hold %q once:\n%s", unused, printed)
	}
	if plan, _ := h.plan(laterArgs("-map", "")...); plan.Mode != testimpact.ModeFull || len(plan.Notes) > 0 {
		t.Errorf("without a map: %s, notes %q; want every test and no note", plan.Mode, plan.Notes)
	}
}

// -full-later beside -proven is a wrong command line, for each command that
// takes them, and so is an argument that is no flag: "-full-later false" would
// set the flag. In a run of the merge queue no later run is left. An empty
// -proven names no commit, -full-later=false leaves nothing to a later run,
// and without the flag no argument is refused that was not before.
func TestACommandLineThatCannotMeanItsLaterRunIsRefused(t *testing.T) {
	t.Parallel()
	h := newProvenHistory(t, nil, step{files: map[string]string{provenWorkflow: "jobs: two\n"}}, step{}, nil)
	matrix := filepath.Join(h.dir, "matrix.json")
	if err := os.WriteFile(matrix, []byte(`[{"project":"libs","dir":"libs"}]`), 0o600); err != nil {
		t.Fatalf("write the matrix: %v", err)
	}
	for _, args := range [][]string{
		{"plan", "-module", "libs"},
		{"prune", "-mode", "on", "-matrix", matrix, "-out", filepath.Join(h.dir, "outputs")},
		{"prune", "-mode", "on", "-matrix", matrix, "-candidates"},
	} {
		ran := func(event string, more ...string) (code int, stderr string) {
			var log bytes.Buffer
			w := h.world
			w.getenv = func(name string) string {
				if name == "GITHUB_EVENT_NAME" {
					return event
				}
				return h.world.getenv(name)
			}
			body := func(ctx context.Context, args []string, stdout, stderr io.Writer) error {
				return command(ctx, args, w, stdout, stderr)
			}
			code = entry.Run(t.Context(), "testimpact", body, slices.Concat(args, h.args(), more), io.Discard, &log)
			return code, log.String()
		}
		const noFlag = " is no flag, and no flag after it was read; a value needs an equals sign, as in -full-later=false"
		for _, wrong := range []struct {
			event string
			more  []string
			why   string
		}{
			{"pull_request", []string{"-full-later"}, " takes -proven <commit> or -full-later, not both: either an earlier run of every test is enough for the files of a rule marked once, or a later one is to come"},
			{"pull_request", []string{"-proven", "", "-full-later", "false", "-mode", "on"}, " -full-later: \"false\"" + noFlag},
			// As the last words, and with another value.
			{"pull_request", []string{"-proven", "", "-full-later", "false"}, " -full-later: \"false\"" + noFlag},
			{"pull_request", []string{"-proven", "", "-full-later", "0"}, " -full-later: \"0\"" + noFlag},
			{"pull_request", []string{"-proven", "", "-full-later", ""}, " -full-later: \"\"" + noFlag},
			{"merge_group", []string{"-proven", "", "-full-later"}, " -full-later in a run of the merge queue (GITHUB_EVENT_NAME is merge_group): the change lands after it, and no later run is left for every test"},
		} {
			want := "testimpact: entry.usage: " + args[0] + wrong.why + "\n"
			if code, stderr := ran(wrong.event, wrong.more...); code != entry.ExitUsage || stderr != want {
				t.Errorf("%s with %q, on %s: exit %d and %q, want %d and %q", args[0], wrong.more, wrong.event, code, stderr, entry.ExitUsage, want)
			}
		}
		for _, right := range []struct {
			event string
			more  []string
		}{
			{"pull_request", []string{"-full-later=false"}},
			{"pull_request", []string{"-full-later", "-proven", ""}},
			{"", []string{"-full-later", "-proven", ""}},
			{"pull_request", []string{"false"}},
			{"merge_group", nil},
			{"merge_group", []string{"-full-later=false"}},
		} {
			if code, stderr := ran(right.event, right.more...); code != entry.ExitOK {
				t.Errorf("%s with %q, on %q: exit %d, %s", args[0], right.more, right.event, code, stderr)
			}
		}
	}
	if with, without := h.queued("-full-later=false"), h.queued(); with.Mode != testimpact.ModeFull || !slices.Equal(with.Full, without.Full) || len(with.Notes) > 0 {
		t.Errorf("-full-later=false: %s for %q, notes %q; want every test for %q as without the flag", with.Mode, with.Full, with.Notes, without.Full)
	}
}

// A plan at narrower levels, and one of a variant's pass, leave a file to a
// later run as any plan does, and still say so.
func TestAPlanAtALevelAndOfAVariantLeavesAFileToALaterRun(t *testing.T) {
	t.Parallel()
	const (
		file   = "libs/a/a.go"
		text   = "package a\n\nfunc A() int { return 1 }\n\nfunc B() int { return 1 }\n"
		rules  = provenRules + "variants: [{name: proxy, tags: [viaproxy], env: [PROXY_URL]}]\ngithub: {trunk: main, mapWorkflow: .github/workflows/record.yml, gateWorkflow: .github/workflows/ci.yml}\ntrust: {mode: on, ladders: {sometimes: [package, function]}}\n"
		levels = `{"format": 1, "module": "libs", "mapCommit": "COMMIT", "levels": {"libs": {"sometimes": {"level": "function"}}}}`
	)
	h := newProvenHistory(t, map[string]string{provenConfig: rules, file: text}, step{files: map[string]string{provenWorkflow: "jobs: two\n", file: strings.Replace(text, "return 1", "return 2", 1)}}, step{}, nil)
	// A test executes A only sometimes: at the widest level the change to it
	// reaches every test of the package, and at sometimes=function TestA.
	m := testimpact.Build(h.fork, "libs", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "libs/a", Name: "TestA", Passed: true}, Funcs: []string{file + "#A"}},
		{Test: testimpact.Test{Package: "libs/a", Name: "TestB", Passed: true}, Funcs: []string{file + "#B"}},
	}, map[string]testimpact.Package{"libs/a": {}})
	m.Variants, m.Sometimes = []string{"proxy"}, []int{slices.Index(m.Funcs, file+"#A")}
	var data bytes.Buffer
	if err := m.Write(&data); err != nil {
		t.Fatalf("write the map: %v", err)
	}
	recorded, narrow := filepath.Join(h.dir, "map.json.gz"), filepath.Join(h.dir, "levels.json")
	if err := os.WriteFile(recorded, data.Bytes(), 0o600); err != nil {
		t.Fatalf("write the map: %v", err)
	}
	if err := os.WriteFile(narrow, []byte(strings.Replace(levels, "COMMIT", h.fork, 1)), 0o600); err != nil {
		t.Fatalf("write the levels: %v", err)
	}
	args := []string{"-map", recorded, "-levels", narrow, "-variant", "proxy"}
	plan, printed := h.plan(laterArgs(args...)...)
	if plan.Mode != testimpact.ModePicked || len(plan.Picks) != 1 || plan.Picks[0].Name != "TestA" || plan.Variant != "proxy" || plan.Levels == nil || plan.Levels.Widest.Picks != 2 {
		t.Errorf("%s, picks %+v of the variant %q; want TestA alone of proxy, and two tests at the widest levels", plan.Mode, plan.Picks, plan.Variant)
	}
	if want := leftLater(provenWorkflow); !slices.Equal(plan.Notes, []string{want}) || strings.Count(printed, "testimpact: "+want+"\n") != 1 {
		t.Errorf("notes %q, want %q, also in the log:\n%s", plan.Notes, want, printed)
	}
	if without := h.queued(args...); without.Mode != testimpact.ModeFull || !slices.Equal(without.Full, []string{runsEvery(provenWorkflow, "the workflows run the tests")}) {
		t.Errorf("the later run: %s for %q, want every test for the workflow", without.Mode, without.Full)
	}
}

// prune leaves out the jobs whose plan, made with the flag too, runs no test,
// and no other. The later run, without the flag, leaves out none for a file
// that the push left to it.
func TestPruneLeavesOutAJobWhoseFilesAreLeftToALaterRun(t *testing.T) {
	t.Parallel()
	const gate = "tools/gate/gate.go"
	both := []string{"p", "libs"}
	pin := strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.1.0", 1)
	marked := marksToo(provenRules, provenConfig)
	inputs := map[string]string{provenConfig: strings.Replace(provenRules, "project.json}", "project.json, jobInputs: [{path: .github/workflows/, why: \"the lint reads it\"}]}", 1)}
	tool := map[string]string{provenConfig: provenRules + "tooling: [{path: tools/gate/gate.sh, package: libs/a, why: \"it installs what the package runs\"}]\n"}
	for _, c := range []struct {
		name       string
		first, own map[string]string
		left       []string
		noted      []string
		// stays is why the job of p stays, and libs why that of libs does.
		stays, libs string
	}{
		{name: "a workflow", own: map[string]string{provenWorkflow: "jobs: two\n"}, left: both, noted: []string{provenWorkflow}},
		{name: "a new, a deleted and a renamed file", own: map[string]string{provenWorkflow: "", ".github/workflows/gate.yml": "jobs: one\n", provenScript: ""}, left: both, noted: []string{provenWorkflow, ".github/workflows/gate.yml", provenScript}},
		{
			name: "a pinned tool and the config, marked by itself", first: map[string]string{provenConfig: marked}, own: map[string]string{provenPin: pin, provenConfig: marked + "quiet: [docs/]\n"},
			left: both, noted: []string{provenConfig, provenPin},
		},
		{
			name: "the config, which nothing marks", own: map[string]string{provenConfig: provenRules + "quiet: [docs/]\n"},
			stays: runsEvery(provenConfig, "the selector's config decides every rule"), libs: runsEvery(provenConfig, "the selector's config decides every rule"),
		},
		{
			name: "a rule that the change marks once, and the config with it", first: map[string]string{provenConfig: strings.Replace(provenRules, "own code\", once: true", "own code\"", 1)},
			own: map[string]string{provenConfig: marked, provenScript: "echo two\n"}, left: both, noted: []string{provenConfig, provenScript},
		},
		{
			name: "a second file whose rule is not marked once", own: map[string]string{provenWorkflow: "jobs: two\n", provenGen: "echo two\n"},
			noted: []string{provenWorkflow}, stays: runsEvery(provenGen, "it generates code"), libs: runsEvery(provenGen, "it generates code"),
		},
		{
			name: "a second rule, not marked once", own: map[string]string{".github/workflows/images.yml": "jobs: one\n"},
			stays: runsEvery(".github/workflows/images.yml", "the workflows run the tests"), libs: runsEvery(".github/workflows/images.yml", "the workflows run the tests"),
		},
		{
			name: "code of one module", own: map[string]string{provenWorkflow: "jobs: two\n", "apps/p/p.go": "package p\n\nconst P = 1\n"},
			left: []string{"libs"}, noted: []string{provenWorkflow}, stays: "apps/p/p.go changed, a file of the module",
		},
		{
			name: "code of the module with tests", own: map[string]string{provenWorkflow: "jobs: two\n", "libs/a/a.go": "package a\n\nfunc A() int { return 2 }\n"},
			left: []string{"p"}, noted: []string{provenWorkflow}, libs: "libs/a/a.go changed, a file of the module",
		},
		{
			// The jobs lint and build beside their tests.
			name: "a workflow that every job reads", first: inputs, own: map[string]string{provenWorkflow: "jobs: two\n"},
			noted: []string{provenWorkflow}, stays: runsEvery(provenWorkflow, "the lint reads it"), libs: runsEvery(provenWorkflow, "the lint reads it"),
		},
		{
			// The plans say nothing of the two either: no rule runs every test
			// for a comment, nor for a file that a tool takes first.
			name: "the comments of a Go file of the gate", own: map[string]string{gate: strings.Replace(provenFiles[gate], "runs the gate", "runs it", 1)}, left: both,
		},
		{
			name: "a tool's file under a rule marked once", first: tool, own: map[string]string{provenScript: "echo two\n"},
			left: []string{"p"}, libs: "the plan of its tests is picked, 1 picked of 2",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newProvenHistory(t, c.first, step{files: c.own}, step{files: map[string]string{"README.md": "a landing\n"}}, nil)
			left, printed := h.prune(laterArgs()...)
			if !slices.Equal(left, c.left) {
				t.Errorf("left out %q, want %q\n%s", left, c.left, printed)
			}
			for job, why := range map[string]string{"p": c.stays, "libs": c.libs} {
				if why != "" && !strings.Contains(printed, "testimpact: stays in the matrix: "+job+": "+why+"\n") {
					t.Errorf("the job %s does not stay for %q:\n%s", job, why, printed)
				}
			}
			notes := 0
			for _, file := range c.noted {
				notes += strings.Count(printed, "testimpact: "+leftLater(file)+"\n")
			}
			if notes != len(c.noted) || strings.Count(printed, "-full-later") != notes {
				t.Errorf("the log does not note each of %q once, and nothing else of -full-later:\n%s", c.noted, printed)
			}
			// The plan with the flag runs no test of a module whose job is out,
			// and notes the same files.
			plan, _ := h.plan(laterArgs()...)
			if slices.Contains(left, "libs") && plan.Mode != testimpact.ModeEmpty {
				t.Errorf("the job libs is left out, and its plan is %s for %q", plan.Mode, plan.Full)
			}
			if len(plan.Notes) != len(c.noted) {
				t.Errorf("the plan notes %q, want each of %q", plan.Notes, c.noted)
			}
			if left, printed := h.prune("-proven", ""); len(left) > 0 || strings.Contains(printed, "-full-later") {
				t.Errorf("the later run left out %q, want no job and no note\n%s", left, printed)
			}
		})
	}
	t.Run("a file git gives no answer about", func(t *testing.T) {
		t.Parallel()
		h := newProvenHistory(t, nil, step{files: map[string]string{gate: strings.Replace(provenFiles[gate], "return 1", "return 2", 1)}}, step{}, nil)
		if left, _ := h.prune(laterArgs()...); !slices.Equal(left, both) {
			t.Errorf("left out %q, want %q", left, both)
		}
		matrix := filepath.Join(h.dir, "matrix.json")
		if err := os.WriteFile(matrix, []byte(`[{"project":"p","dir":"apps/p"},{"project":"libs","dir":"libs"}]`), 0o600); err != nil {
			t.Fatalf("write the matrix: %v", err)
		}
		h.world.programs = deafPrograms{programs: h.world.programs, deaf: h.head + ":" + gate}
		var stdout, stderr bytes.Buffer
		args := slices.Concat([]string{"prune", "-candidates", "-matrix", matrix, "-mode", "on"}, h.args(), laterArgs())
		if err := command(t.Context(), args, h.world, &stdout, &stderr); err == nil {
			t.Errorf("prune -candidates printed %q, want a failure: git gave no answer about %s", stdout.String(), gate)
		}
	})
	t.Run("the candidates", func(t *testing.T) {
		t.Parallel()
		h := newProvenHistory(t, nil, step{files: map[string]string{provenWorkflow: "jobs: two\n"}}, step{}, nil)
		matrix := filepath.Join(h.dir, "matrix.json")
		if err := os.WriteFile(matrix, []byte(`[{"project":"p","dir":"apps/p"},{"project":"libs","dir":"libs"}]`), 0o600); err != nil {
			t.Fatalf("write the matrix: %v", err)
		}
		candidates := func(more ...string) (stdout, stderr string) {
			var out, log bytes.Buffer
			args := slices.Concat([]string{"prune", "-candidates", "-matrix", matrix, "-mode", "on"}, h.args(), laterArgs(more...))
			if err := command(t.Context(), args, h.world, &out, &log); err != nil {
				t.Fatalf("prune -candidates: %v\n%s", err, log.String())
			}
			return out.String(), log.String()
		}
		// The directories stand alone on the standard output.
		if stdout, stderr := candidates(); stdout != "apps/p\nlibs\n" || stderr != "testimpact: "+leftLater(provenWorkflow)+"\n" {
			t.Errorf("printed %q and %q, want both modules and the note", stdout, stderr)
		}
		// Without a base, and in shadow, the change judges no job.
		for _, more := range [][]string{{"-base", ""}, {"-mode", "shadow"}} {
			want := "testimpact: -full-later is not used: no job here is judged by the change (-base, -head and -mode on)\n"
			if stdout, stderr := candidates(more...); stdout != "" || stderr != want {
				t.Errorf("%q: printed %q and %q, want nothing and %q", more, stdout, stderr, want)
			}
		}
		if stdout, stderr := candidates("-full-later=false"); stdout != "" || stderr != "" {
			t.Errorf("without the flag: printed %q and %q, want nothing", stdout, stderr)
		}
	})
}
