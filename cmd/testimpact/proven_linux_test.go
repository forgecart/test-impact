// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

// The files of the workspace of these tests that a rule of every test takes.
// The rules of the first three are marked once.
const (
	provenWorkflow = ".github/workflows/ci.yml"
	provenScript   = "tools/gate/gate.sh"
	provenPin      = "tools/pins/lint/go.mod"
	provenGen      = "tools/gen.sh"
	provenConfig   = testimpact.DefaultConfigFile
)

// provenRules is the workspace's config; its otherFiles is full, the
// default.
const provenRules = `version: 1
fullRun:
  - {path: .github/workflows/, why: "the workflows run the tests", once: true}
  - {path: .github/workflows/images.yml, why: "it builds what the tests run on"}
  - {path: tools/gate/, why: "the gate's own code", once: true}
  - {path: tools/pins/, why: "a pinned tool's version", once: true}
  - {path: tools/gen.sh, why: "it generates code"}
nx: {projectFile: project.json}
`

// provenFiles are the files of the trunk's first commit, the map's: the
// module libs with two tests, one of which executes libs/a/a.go, and the
// module apps/p without tests.
var provenFiles = map[string]string{
	"go.work":            "go 1.27\n\nuse (\n\t./apps/p\n\t./libs\n)\n",
	"libs/go.mod":        "module " + fixturePrefix + "libs\n\ngo 1.27\n",
	"libs/a/a.go":        "package a\n\nfunc A() int { return 1 }\n",
	"libs/a/a_test.go":   "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { A() }\n\nfunc TestB(t *testing.T) {}\n",
	"apps/p/go.mod":      "module " + fixturePrefix + "apps/p\n\ngo 1.27\n",
	"apps/p/p.go":        "package p\n",
	provenConfig:         provenRules,
	provenWorkflow:       "jobs: one\n",
	provenScript:         "echo one\n",
	"tools/gate/gate.go": "package gate\n\n// Run runs the gate.\nfunc Run() int { return 1 }\n",
	provenPin:            "module example.com/pins/lint\n\ngo 1.27\n\nrequire example.com/lint v1.0.0\n",
	provenGen:            "echo one\n",
}

// step is what a commit does: it writes the files, or removes those whose
// text is "", and makes those of exec executable.
type step struct {
	files map[string]string
	exec  []string
}

// commitStep commits a step on what is checked out. The message tells it from
// a commit of the same files.
func (w *realWorkspace) commitStep(message string, s step) string {
	w.t.Helper()
	for name, text := range s.files {
		file := filepath.Join(w.root, filepath.FromSlash(name))
		if text == "" {
			if err := os.Remove(file); err != nil {
				w.t.Fatalf("remove %s: %v", name, err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			w.t.Fatalf("write %s: %v", name, err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			w.t.Fatalf("write %s: %v", name, err)
		}
	}
	for _, name := range s.exec {
		if err := os.Chmod(filepath.Join(w.root, filepath.FromSlash(name)), 0o700); err != nil {
			w.t.Fatalf("make %s executable: %v", name, err)
		}
	}
	w.git("add", "-A")
	w.git("commit", "-q", "--allow-empty", "-m", message)
	return w.git("rev-parse", "HEAD")
}

// provenHistory is a change to the workspace whose trunk moved on.
type provenHistory struct {
	*realWorkspace
	// fork is the trunk's commit the change was made on, earlier the
	// change's earlier head, base the trunk's tip, the branch trunk, and
	// head the change on it in one commit, as a merge queue squashes it.
	// head is checked out.
	fork, earlier, base, head string
}

// newProvenHistory makes the history: the trunk's first commit holds
// provenFiles and first, own is what the change did up to its earlier head,
// landed what came onto the trunk after, and head what the change does to the
// trunk's tip, own where it is nil.
func newProvenHistory(t *testing.T, first map[string]string, own, landed step, head *step) *provenHistory {
	t.Helper()
	files := maps.Clone(provenFiles)
	for name, text := range first {
		files[name] = text
		if text == "" {
			delete(files, name)
		}
	}
	h := &provenHistory{realWorkspace: newRealWorkspace(t, files)}
	h.git("checkout", "-q", "-B", "trunk")
	h.fork = h.git("rev-parse", "HEAD")
	h.git("checkout", "-q", "--detach")
	h.earlier = h.commitStep("the change", own)
	h.git("checkout", "-q", "trunk")
	h.base = h.fork
	if len(landed.files) > 0 {
		h.base = h.commitStep("a landing", landed)
	}
	h.git("checkout", "-q", "--detach")
	if head == nil {
		head = &own
	}
	h.head = h.commitStep("the change, squashed", *head)
	return h
}

// args are the arguments of a gate for the change.
func (h *provenHistory) args() []string {
	return []string{"-root", h.root, "-base", h.base, "-head", h.head, "-trunk", "trunk", "-proven", h.earlier}
}

// writeProvenMap writes the map of the module libs, recorded at the fork.
func (h *provenHistory) writeProvenMap(dir string) string {
	h.t.Helper()
	m := testimpact.Build(h.fork, "libs", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "libs/a", Name: "TestA", Passed: true}, Funcs: []string{"libs/a/a.go#A"}},
		{Test: testimpact.Test{Package: "libs/a", Name: "TestB", Passed: true}},
	}, map[string]testimpact.Package{"libs/a": {}})
	var data bytes.Buffer
	if err := m.Write(&data); err != nil {
		h.t.Fatalf("write the map: %v", err)
	}
	file := filepath.Join(dir, "libs.json.gz")
	if err := os.WriteFile(file, data.Bytes(), 0o600); err != nil {
		h.t.Fatalf("write the map: %v", err)
	}
	return file
}

// plan plans the change's tests of libs. The arguments end with more.
func (h *provenHistory) plan(more ...string) (testimpact.Plan, string) {
	h.t.Helper()
	dir := h.t.TempDir()
	out := filepath.Join(dir, "libs.plan.json")
	args := append([]string{"plan", "-module", "libs", "-map", h.writeProvenMap(dir), "-out", out}, h.args()...)
	var stdout, stderr bytes.Buffer
	if err := command(h.t.Context(), append(args, more...), h.world, &stdout, &stderr); err != nil {
		h.t.Fatalf("plan: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		h.t.Fatalf("read the plan: %v", err)
	}
	var plan testimpact.Plan
	if err := json.Unmarshal(data, &plan); err != nil {
		h.t.Fatalf("read the plan: %v", err)
	}
	return plan, stdout.String()
}

// runsEvery is a reason of a plan of every test.
func runsEvery(file, why string) string { return file + " changed: " + why }

// A file whose rule is marked once runs no test for the rule where every
// test ran green at an earlier head of the change for it and the file is
// still as it was there, and every test where one of the two does not hold.
func TestAProvenFileRunsEveryTestOnce(t *testing.T) {
	t.Parallel()
	const (
		workflows = "the workflows run the tests"
		gate      = "the gate's own code"
		generates = "it generates code"
		code      = "package a\n\nfunc A() int { return 2 }\n"
		run       = "package gate\n\n// Run runs the gate.\nfunc Run() int { return 1 }\n"
	)
	files := func(pairs ...string) map[string]string {
		out := map[string]string{}
		for i := 0; i+1 < len(pairs); i += 2 {
			out[pairs[i]] = pairs[i+1]
		}
		return out
	}
	on := func(pairs ...string) step { return step{files: files(pairs...)} }
	head := func(pairs ...string) *step { return &step{files: files(pairs...)} }
	unmarked := strings.Replace(provenRules, "own code\", once: true", "own code\"", 1)
	unruled := strings.Replace(provenRules, "  - {path: tools/gate/, why: \"the gate's own code\", once: true}\n", "", 1)
	cases := []struct {
		name  string
		first map[string]string
		// own, landed and head are newProvenHistory's.
		own, landed step
		head        *step
		// proven is the commit handed over, the earlier head by default.
		proven func(h *provenHistory) string
		// config is the workspace's config file, by default provenConfig.
		config string
		// noted are the files the plan notes; full the reasons of a plan of
		// every test, else TestA alone is picked where picked is set.
		noted, full []string
		picked      bool
	}{
		{name: "a workflow and code, on a later trunk", own: on(provenWorkflow, "jobs: two\n", "libs/a/a.go", code), landed: on("libs/b/b.go", "package b\n"), noted: []string{provenWorkflow}, picked: true},
		{name: "the merge base is the trunk's tip", own: on(provenWorkflow, "jobs: two\n"), noted: []string{provenWorkflow}},
		{name: "the earlier head is the head", own: on(provenWorkflow, "jobs: two\n"), proven: func(h *provenHistory) string { return h.head }, noted: []string{provenWorkflow}},
		{name: "code that changed since", own: on(provenWorkflow, "jobs: two\n"), head: head(provenWorkflow, "jobs: two\n", "libs/a/a.go", code), noted: []string{provenWorkflow}, picked: true},
		{
			name: "a landing changed the file too", own: on(provenWorkflow, "jobs: one\non: push\n"), landed: on(provenWorkflow, "name: ci\njobs: one\n"),
			head: head(provenWorkflow, "name: ci\njobs: one\non: push\n"), full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{name: "a landing changed another file of a rule", own: on(provenWorkflow, "jobs: two\n"), landed: on(provenGen, "echo two\n", provenScript, "echo two\n"), noted: []string{provenWorkflow}},
		{
			name: "the change changed the file again", own: on(provenWorkflow, "jobs: two\n"), head: head(provenWorkflow, "jobs: three\n"),
			full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{name: "a renamed file", own: on(provenWorkflow, "", ".github/workflows/gate.yml", "jobs: one\n"), noted: []string{provenWorkflow, ".github/workflows/gate.yml"}},
		{
			name: "a renamed file that is back under its old name", own: on(provenWorkflow, "", ".github/workflows/gate.yml", "jobs: one\n"),
			head: head(provenWorkflow, "jobs: two\n", ".github/workflows/gate.yml", "jobs: one\n"),
			full: []string{runsEvery(provenWorkflow, workflows)}, noted: []string{".github/workflows/gate.yml"},
		},
		{name: "a deleted file", own: on(provenScript, ""), landed: on("libs/b/b.go", "package b\n"), noted: []string{provenScript}},
		{
			name: "a file deleted since", own: on(provenScript, "echo two\n"), head: head(provenScript, ""),
			full: []string{runsEvery(provenScript, gate)},
		},
		{name: "an executable bit", own: step{exec: []string{provenScript}}, noted: []string{provenScript}},
		{
			name: "an executable bit that is gone since", own: step{files: files(provenScript, "echo two\n"), exec: []string{provenScript}}, head: head(provenScript, "echo two\n"),
			full: []string{runsEvery(provenScript, gate)},
		},
		{
			name: "a second file that changed since", own: on(provenWorkflow, "jobs: two\n", provenScript, "echo two\n"), head: head(provenWorkflow, "jobs: two\n", provenScript, "echo three\n"),
			noted: []string{provenWorkflow}, full: []string{runsEvery(provenScript, gate)},
		},
		{
			name: "a second file whose rule is not marked once", own: on(provenWorkflow, "jobs: two\n", provenGen, "echo two\n"),
			noted: []string{provenWorkflow}, full: []string{runsEvery(provenGen, generates)},
		},
		{name: "the config", own: on(provenConfig, provenRules+"quiet: [docs/]\n"), noted: []string{provenConfig}},
		{
			name: "the config, changed again since", own: on(provenConfig, provenRules+"quiet: [docs/]\n"), head: head(provenConfig, provenRules+"quiet: [doc/]\n"),
			full: []string{runsEvery(provenConfig, "the selector's config decides every rule")},
		},
		{
			name: "a config of another name", first: files("ci/selector.yaml", provenRules), own: on("ci/selector.yaml", provenRules+"quiet: [docs/]\n"),
			config: "ci/selector.yaml", noted: []string{"ci/selector.yaml"},
		},
		{
			name: "a second rule, not marked once", own: on(".github/workflows/images.yml", "jobs: one\n"),
			full: []string{runsEvery(".github/workflows/images.yml", "it builds what the tests run on")},
		},
		{
			name: "a rule the change marked once", first: files(provenConfig, unmarked), own: on(provenConfig, provenRules, provenScript, "echo two\n"),
			noted: []string{provenConfig, provenScript},
		},
		{
			name: "a rule a landing marked once", first: files(provenConfig, unmarked), own: on(provenScript, "echo two\n"), landed: on(provenConfig, provenRules),
			noted: []string{provenScript},
		},
		{
			// The config of the head decides.
			name: "a rule a landing took the mark from", own: on(provenScript, "echo two\n"), landed: on(provenConfig, unmarked),
			full: []string{runsEvery(provenScript, gate)},
		},
		{
			name: "a rule a landing brought", first: files(provenConfig, unruled), own: on(provenScript, "echo two\n"), landed: on(provenConfig, provenRules),
			full: []string{runsEvery(provenScript, gate)},
		},
		{
			// The earlier head has the text of the fork, and ran no test for
			// it.
			name: "a landing the change takes back", own: on("libs/a/a.go", code), landed: on(provenWorkflow, "jobs: two\n"), head: head("libs/a/a.go", code, provenWorkflow, "jobs: one\n"),
			full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{
			// No rule took the earlier head's edit of a comment.
			name: "code a landing changed and the change takes back with a comment", own: on("tools/gate/gate.go", strings.Replace(run, "the gate", "it", 1)),
			landed: on("tools/gate/gate.go", strings.Replace(run, "return 1", "return 2", 1)), full: []string{runsEvery("tools/gate/gate.go", gate)},
		},
		{name: "a pinned tool", own: on(provenPin, strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.1.0", 1)), noted: []string{provenPin}},
		{
			// Its versions are not compared: the others alone would fail to
			// resolve.
			name: "a pinned tool, beside a module of versions that are not at hand", first: files("libs/go.mod", provenFiles["libs/go.mod"]+"\nrequire example.com/absent v1.0.0\n"),
			own: on(provenPin, strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.1.0", 1)), noted: []string{provenPin},
		},
		{
			// The versions of the workspace answer for it, whatever ran.
			name: "a module of the workspace under a rule marked once", first: files(provenConfig, strings.Replace(provenRules, "tools/pins/", "apps/", 1)),
			own: on("apps/p/go.mod", "module "+fixturePrefix+"apps/p\n\ngo 1.26\n"), noted: []string{"apps/p/go.mod"},
			full: []string{runsEvery("apps/p/go.mod", "more than its requirements: the go or toolchain line, a replace of anything but a module of the workspace by its own directory, an exclude, a retract, a godebug line, a comment")},
		},
		{name: "a new pinned tool", own: on("tools/pins/fmt/go.mod", "module example.com/pins/fmt\n"), noted: []string{"tools/pins/fmt/go.mod"}},
		{
			name: "a pinned tool that changed since", own: on(provenPin, strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.1.0", 1)),
			head: head(provenPin, strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.2.0", 1)), full: []string{runsEvery(provenPin, "a pinned tool's version")},
		},
		{
			name: "a pinned tool, and a module of the workspace", own: on(provenPin, strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.1.0", 1), "apps/p/go.mod", "module "+fixturePrefix+"apps/p\n\ngo 1.26\n"),
			noted: []string{provenPin}, full: []string{
				runsEvery("apps/p/go.mod", "more than its requirements: the go or toolchain line, a replace of anything but a module of the workspace by its own directory, an exclude, a retract, a godebug line, a comment"),
				runsEvery(provenPin, "more than its requirements: the go or toolchain line, a replace of anything but a module of the workspace by its own directory, an exclude, a retract, a godebug line, a comment"),
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newProvenHistory(t, c.first, c.own, c.landed, c.head)
			if c.proven != nil {
				h.earlier = c.proven(h)
			}
			var more []string
			if c.config != "" {
				more = []string{"-config", filepath.Join(h.root, filepath.FromSlash(c.config))}
			}
			plan, printed := h.plan(more...)
			var want []string
			for _, file := range slices.Sorted(slices.Values(c.noted)) {
				want = append(want, "-proven "+h.earlier+": "+file+" changed, but every test ran and passed at that commit with the file as it is now, which is enough for it (once): it is judged as any other file")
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
			// Without the earlier run each file of a rule runs every test.
			if without, _ := h.plan(append(more, "-proven", "")...); without.Mode != testimpact.ModeFull || len(without.Notes) > 0 {
				t.Errorf("without -proven: %s, notes %q; want every test and no note", without.Mode, without.Notes)
			}
		})
	}
}

// deafPrograms are programs of which git gives no answer to one question: a
// file of a commit, "<commit>:<file>", or the command line that holds deaf.
type deafPrograms struct {
	programs
	deaf string
}

func (p deafPrograms) output(ctx context.Context, dir string, both bool, name string, args ...string) ([]byte, error) {
	if strings.Contains(name+" "+strings.Join(args, " "), p.deaf) {
		return nil, fail.New(codeGit, "git gave no answer")
	}
	return p.programs.output(ctx, dir, both, name, args...)
}

func (p deafPrograms) blob(ctx context.Context, root, rev, file string) ([]byte, error) {
	if rev+":"+file == p.deaf {
		return nil, fail.New(codeGit, "git gave no answer")
	}
	return p.programs.blob(ctx, root, rev, file)
}

// A commit whose own change or config cannot be read is not used, and says
// so in the notes and in the log: the plan is as without it, and no failure.
func TestACommitThatCannotBeReadIsNotUsed(t *testing.T) {
	t.Parallel()
	const gate = "tools/gate/gate.go"
	own := map[string]string{provenWorkflow: "jobs: two\n", gate: "package gate\n\nfunc Run() int { return 2 }\n"}
	with := func(file, text string) step {
		files := maps.Clone(own)
		files[file] = text
		return step{files: files}
	}
	cases := []struct {
		name  string
		first map[string]string
		own   step
		head  *step
		// change changes the history, and returns what git answers no
		// question about; more are the last arguments.
		change func(h *provenHistory) string
		more   func(h *provenHistory) []string
		why    string
	}{
		{
			name: "a commit the clone does not hold", change: func(h *provenHistory) string { h.earlier = strings.Repeat("0", 40); return "" },
			why: "the commit is not in this clone",
		},
		{
			name: "a config with a key this version does not know", own: with(provenConfig, provenRules+"onlyLater: true\n"), head: &step{files: own},
			why: "the commit's config is not one this version reads: entry.usage: the config .testimpact.yaml is refused: onlyLater, line 9: field onlyLater not found in type config.fileKeys",
		},
		{
			name: "no config yet", first: map[string]string{provenConfig: ""}, head: func() *step { s := with(provenConfig, provenRules); return &s }(),
			why: "the commit's .testimpact.yaml cannot be read, or there is none",
		},
		{
			name: "a config outside the workspace", more: func(h *provenHistory) []string {
				file := filepath.Join(h.dir, "elsewhere.yaml")
				if err := os.WriteFile(file, []byte(provenRules), 0o600); err != nil {
					h.t.Fatalf("write the config: %v", err)
				}
				return []string{"-config", file}
			},
			why: "the config is no file of the workspace, so the commit's own is not known",
		},
		{
			name: "a commit of another history", change: func(h *provenHistory) string {
				h.earlier = h.git("commit-tree", "-m", "of its own", h.earlier+"^{tree}")
				return ""
			},
			why: "the commit has no single merge base with trunk in this clone, so its own change is not known",
		},
		{
			// The trunk took the change's first commit, and the change the
			// trunk's: each of the two is a merge base.
			name: "two merge bases", change: func(h *provenHistory) string {
				first, landed := h.earlier, h.git("commit-tree", "-m", "landed", "-p", h.fork, h.fork+"^{tree}")
				h.git("branch", "-f", "trunk", h.git("commit-tree", "-m", "merged", "-p", landed, "-p", first, first+"^{tree}"))
				h.earlier = h.git("commit-tree", "-m", "merged", "-p", first, "-p", landed, first+"^{tree}")
				return ""
			},
			why: "the commit has no single merge base with trunk in this clone, so its own change is not known",
		},
		{
			name: "a trunk the clone does not hold", more: func(*provenHistory) []string { return []string{"-trunk", "origin/none"} },
			why: "the commit has no single merge base with origin/none in this clone, so its own change is not known",
		},
		{
			name: "git does not say what the commit changed", change: func(h *provenHistory) string { return h.fork + " " + h.earlier },
			why: "git gave no answer about the commit: testimpact.git: git diff --name-status --no-renames -z {fork} {earlier}: testimpact.git: git gave no answer",
		},
		{
			name: "git does not say what changed since", change: func(h *provenHistory) string { return h.earlier + " " + h.head },
			why: "git gave no answer about the commit: testimpact.git: git diff --name-status --no-renames -z {earlier} {head}: testimpact.git: git gave no answer",
		},
		{
			name: "git gives no answer about a file of the commit", change: func(h *provenHistory) string { return h.earlier + ":" + gate },
			why: "git gave no answer about the commit: testimpact.git: read tools/gate/gate.go of {earlier}: testimpact.git: git gave no answer",
		},
		{
			name: "git gives no answer about its config", change: func(h *provenHistory) string { return h.earlier + ":" + provenConfig },
			why: "the commit's .testimpact.yaml cannot be read, or there is none",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if c.own.files == nil {
				c.own = step{files: own}
			}
			h := newProvenHistory(t, c.first, c.own, step{}, c.head)
			if c.change != nil {
				if deaf := c.change(h); deaf != "" {
					h.world.programs = deafPrograms{programs: h.world.programs, deaf: deaf}
				}
			}
			var more []string
			if c.more != nil {
				more = c.more(h)
			}
			plan, printed := h.plan(more...)
			why := strings.NewReplacer("{fork}", h.fork, "{earlier}", h.earlier, "{head}", h.head).Replace(c.why)
			want := "-proven " + h.earlier + " is not used: " + why
			if !slices.Equal(plan.Notes, []string{want}) || strings.Count(printed, "testimpact: "+want+"\n") != 1 {
				t.Errorf("notes %q, want %q, also in the log:\n%s", plan.Notes, want, printed)
			}
			if without, _ := h.plan(append(more, "-proven", "")...); plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Full, without.Full) {
				t.Errorf("%s for %q; want every test for %q, as without the commit", plan.Mode, plan.Full, without.Full)
			}
		})
	}
	// A recording is planned without a base, and rests on no earlier run.
	t.Run("a plan without a base", func(t *testing.T) {
		t.Parallel()
		h := newProvenHistory(t, nil, step{files: own}, step{}, nil)
		plan, _ := h.plan("-base", "")
		if want := []string{"-proven " + h.earlier + " is not used: it is read with -base alone, for the plan of a change"}; plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Notes, want) {
			t.Errorf("%s, notes %q; want every test and %q", plan.Mode, plan.Notes, want)
		}
	})
}

// What an earlier head changed itself is told from its merge base with the
// trunk, or with the change's base where no trunk is named.
func TestAnEarlierHeadsOwnChangeIsToldFromTheTrunk(t *testing.T) {
	t.Parallel()
	// The change was made on the landing that changed the workflow, and lies
	// on the commit before it now, with what landed taken over.
	h := newProvenHistory(t, nil, step{files: map[string]string{provenWorkflow: "jobs: two\n"}}, step{}, nil)
	h.git("branch", "-f", "trunk", h.earlier)
	h.earlier = h.git("commit-tree", "-m", "the change", "-p", h.earlier, h.earlier+"^{tree}")
	if plan, _ := h.plan(); plan.Mode != testimpact.ModeFull || len(plan.Notes) > 0 {
		t.Errorf("a file the trunk changed: %s, notes %q; want every test and no note", plan.Mode, plan.Notes)
	}
	if plan, _ := h.plan("-trunk", ""); plan.Mode != testimpact.ModeEmpty || len(plan.Notes) != 1 {
		t.Errorf("a file that differs from the base's, and no trunk named: %s for %q, notes %q; want no test and a note", plan.Mode, plan.Full, plan.Notes)
	}
	if left, printed := h.prune(); len(left) > 0 {
		t.Errorf("prune left out %q, want no job\n%s", left, printed)
	}
	if left, printed := h.prune("-trunk", ""); !slices.Equal(left, []string{"p", "libs"}) {
		t.Errorf("prune without -trunk left out %q, want both jobs\n%s", left, printed)
	}
}

// Without -head the tree under test is the working tree: a file that is as it
// was at the earlier head in the commit alone runs every test.
func TestAProvenFileIsComparedWithTheWorkingTree(t *testing.T) {
	t.Parallel()
	h := newProvenHistory(t, nil, step{files: map[string]string{provenWorkflow: "jobs: two\n"}}, step{}, nil)
	if plan, _ := h.plan("-head", ""); plan.Mode != testimpact.ModeEmpty || len(plan.Notes) != 1 {
		t.Errorf("nothing changed since: %s for %q, notes %q; want no test and a note", plan.Mode, plan.Full, plan.Notes)
	}
	if err := os.WriteFile(filepath.Join(h.root, filepath.FromSlash(provenWorkflow)), []byte("jobs: three\n"), 0o600); err != nil {
		t.Fatalf("change the workflow: %v", err)
	}
	if plan, _ := h.plan("-head", ""); plan.Mode != testimpact.ModeFull || len(plan.Notes) > 0 {
		t.Errorf("a change that is not committed: %s, notes %q; want every test and no note", plan.Mode, plan.Notes)
	}
}

// prune runs prune for the jobs of the workspace's two modules, with the plan
// of libs that a gate makes with the same arguments, and returns the projects
// left out and what it printed.
func (h *provenHistory) prune(more ...string) (left []string, printed string) {
	h.t.Helper()
	dir := h.t.TempDir()
	plan, _ := h.plan(more...)
	h.writeProvenMap(dir)
	write := func(name string, value any) string {
		data, err := json.Marshal(value)
		if err != nil {
			h.t.Fatalf("write %s: %v", name, err)
		}
		file := filepath.Join(dir, name)
		if err := os.WriteFile(file, data, 0o600); err != nil {
			h.t.Fatalf("write %s: %v", name, err)
		}
		return file
	}
	write("libs.plan.json", plan)
	write("apps-p.plan.json", testimpact.Plan{Module: "apps/p", Mode: testimpact.ModeFull, Full: []string{"no map"}})
	matrix := write("matrix.json", []map[string]string{{"project": "p", "dir": "apps/p"}, {"project": "libs", "dir": "libs"}})
	out := filepath.Join(dir, "outputs")
	args := append([]string{"prune", "-matrix", matrix, "-plans", dir, "-maps", dir, "-mode", "on", "-out", out}, h.args()...)
	var stdout, stderr bytes.Buffer
	if err := command(h.t.Context(), append(args, more...), h.world, &stdout, &stderr); err != nil {
		h.t.Fatalf("prune: %v\n%s\n%s", err, stdout.String(), stderr.String())
	}
	data, err := os.ReadFile(out)
	if err != nil {
		h.t.Fatalf("read the outputs: %v", err)
	}
	for _, project := range []string{"p", "libs"} {
		if !strings.Contains(string(data), `"project":"`+project+`"`) {
			left = append(left, project)
		}
	}
	return left, stdout.String()
}

// A job that nothing but files an earlier run answers for reaches is left
// out of the matrix as any job with nothing to run is, and the log says of
// each file why.
func TestPruneLeavesOutAJobThatOnlyProvenFilesReach(t *testing.T) {
	t.Parallel()
	note := func(h *provenHistory, file string) string {
		return "testimpact: -proven " + h.earlier + ": " + file + " changed, but every test ran and passed at that commit with the file as it is now, which is enough for it (once): it is judged as any other file\n"
	}
	both := []string{"p", "libs"}
	pin := strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.1.0", 1)
	inputs := map[string]string{provenConfig: strings.Replace(provenRules, "project.json}", "project.json, jobInputs: [{path: tools/pins/, why: \"the lint runs it\"}, {path: .github/workflows/, why: \"the lint reads it\"}]}", 1)}
	for _, c := range []struct {
		name  string
		first map[string]string
		own   map[string]string
		head  map[string]string
		left  []string
		noted []string
		stays string
	}{
		{name: "a workflow", own: map[string]string{provenWorkflow: "jobs: two\n"}, left: both, noted: []string{provenWorkflow}},
		{name: "a pinned tool and the config", own: map[string]string{provenPin: pin, provenConfig: provenRules + "quiet: [docs/]\n"}, left: both, noted: []string{provenConfig, provenPin}},
		{
			name: "a workflow that changed since", own: map[string]string{provenWorkflow: "jobs: two\n"}, head: map[string]string{provenWorkflow: "jobs: three\n"},
			stays: runsEvery(provenWorkflow, "the workflows run the tests"),
		},
		{
			name: "a second file whose rule is not marked once", own: map[string]string{provenWorkflow: "jobs: two\n", provenGen: "echo two\n"},
			noted: []string{provenWorkflow}, stays: runsEvery(provenGen, "it generates code"),
		},
		{
			name: "a second rule, not marked once", own: map[string]string{".github/workflows/images.yml": "jobs: one\n"},
			stays: runsEvery(".github/workflows/images.yml", "the workflows run the tests"),
		},
		{
			name: "code of one module", own: map[string]string{provenWorkflow: "jobs: two\n", "apps/p/p.go": "package p\n\nconst P = 1\n"},
			left: []string{"libs"}, noted: []string{provenWorkflow}, stays: "apps/p/p.go changed, a file of the module",
		},
		{
			name: "a pinned tool that changed since", own: map[string]string{provenPin: pin}, head: map[string]string{provenPin: strings.Replace(pin, "v1.1.0", "v1.2.0", 1)},
			stays: "a go.mod or go.sum changed: tools/pins/lint is no module of the workspace file: it is built with versions of its own",
		},
		{
			// The jobs lint and build beside their tests.
			name: "a workflow that every job reads", first: inputs, own: map[string]string{provenWorkflow: "jobs: two\n"},
			noted: []string{provenWorkflow}, stays: runsEvery(provenWorkflow, "the lint reads it"),
		},
		{
			name: "a pinned tool that every job reads", first: inputs, own: map[string]string{provenPin: pin},
			noted: []string{provenPin}, stays: runsEvery(provenPin, "the lint runs it"),
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var head *step
			if c.head != nil {
				head = &step{files: c.head}
			}
			h := newProvenHistory(t, c.first, step{files: c.own}, step{files: map[string]string{"README.md": "a landing\n"}}, head)
			left, printed := h.prune()
			if !slices.Equal(left, c.left) {
				t.Errorf("left out %q, want %q\n%s", left, c.left, printed)
			}
			if c.stays != "" && !strings.Contains(printed, "testimpact: stays in the matrix: p: "+c.stays+"\n") {
				t.Errorf("the job p does not stay for %q:\n%s", c.stays, printed)
			}
			notes := 0
			for _, file := range c.noted {
				notes += strings.Count(printed, note(h, file))
			}
			if notes != len(c.noted) || strings.Count(printed, "-proven") != notes {
				t.Errorf("the log does not note each of %q once, and nothing else of -proven:\n%s", c.noted, printed)
			}
			if left, printed := h.prune("-proven", ""); len(left) > 0 || strings.Contains(printed, "-proven") {
				t.Errorf("without -proven: left out %q, want no job and no note\n%s", left, printed)
			}
		})
	}
	t.Run("the candidates", func(t *testing.T) {
		t.Parallel()
		h := newProvenHistory(t, nil, step{files: map[string]string{provenWorkflow: "jobs: two\n"}}, step{}, nil)
		matrix := filepath.Join(h.dir, "matrix.json")
		if err := os.WriteFile(matrix, []byte(`[{"project":"p","dir":"apps/p"},{"project":"libs","dir":"libs"}]`), 0o600); err != nil {
			t.Fatalf("write the matrix: %v", err)
		}
		candidates := func(more ...string) (stdout, stderr string) {
			var out, log bytes.Buffer
			args := append([]string{"prune", "-candidates", "-matrix", matrix, "-mode", "on"}, h.args()...)
			if err := command(t.Context(), append(args, more...), h.world, &out, &log); err != nil {
				t.Fatalf("prune -candidates: %v\n%s", err, log.String())
			}
			return out.String(), log.String()
		}
		// The directories stand alone on the standard output.
		if stdout, stderr := candidates(); stdout != "apps/p\nlibs\n" || stderr != note(h, provenWorkflow) {
			t.Errorf("printed %q and %q, want both modules and the note", stdout, stderr)
		}
		if stdout, stderr := candidates("-proven", ""); stdout != "" || stderr != "" {
			t.Errorf("without -proven: printed %q and %q, want nothing", stdout, stderr)
		}
		// Without a base, and in shadow, the change judges no job.
		for _, more := range [][]string{{"-base", ""}, {"-mode", "shadow"}} {
			want := "testimpact: -proven " + h.earlier + " is not used: no job here is judged by the change (-base, -head and -mode on)\n"
			if stdout, stderr := candidates(more...); stdout != "" || stderr != want {
				t.Errorf("%q: printed %q and %q, want nothing and %q", more, stdout, stderr, want)
			}
			if stdout, stderr := candidates(append(more, "-proven", "")...); stdout != "" || stderr != "" {
				t.Errorf("%q, without -proven: printed %q and %q, want nothing", more, stdout, stderr)
			}
		}
		h.earlier = strings.Repeat("0", 40)
		if stdout, stderr := candidates(); stdout != "" || stderr != "testimpact: -proven "+h.earlier+" is not used: the commit is not in this clone\n" {
			t.Errorf("with a commit the clone does not hold: printed %q and %q, want no module and why", stdout, stderr)
		}
	})
}
