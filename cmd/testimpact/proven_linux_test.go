// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

// marksToo adds a rule to a config that marks a path once: its own file, for
// one that marks itself.
func marksToo(rules, path string) string {
	return strings.Replace(rules, "fullRun:\n", "fullRun:\n  - {path: "+path+", why: \"the selector's config\", once: true}\n", 1)
}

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

// commitTree commits the tree of a commit on the parents.
func (h *provenHistory) commitTree(tree string, parents ...string) string {
	h.t.Helper()
	args := []string{"commit-tree", "-m", "the same files"}
	for _, parent := range parents {
		args = append(args, "-p", parent)
	}
	return h.git(append(args, tree+"^{tree}")...)
}

// stack commits the steps on a commit, one on another, and checks the last one
// out.
func (h *provenHistory) stack(name, from string, steps ...step) string {
	h.t.Helper()
	h.git("checkout", "-q", "--detach", from)
	for i, s := range steps {
		h.commitStep(fmt.Sprintf("%s, %d", name, i), s)
	}
	return h.git("rev-parse", "HEAD")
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
// test ran green for it at an earlier head of the change and all that this head
// changed is still as it was there, and every test where one of the two does
// not hold.
func TestAProvenFileRunsEveryTestOnce(t *testing.T) {
	t.Parallel()
	const (
		workflows = "the workflows run the tests"
		gate      = "the gate's own code"
		generates = "it generates code"
		code      = "package a\n\nfunc A() int { return 2 }\n"
		run       = "package gate\n\n// Run runs the gate.\nfunc Run() int { return 1 }\n"
		// two has two functions, and tests one test for each of them.
		two   = "package a\n\nfunc A() int { return 1 }\n\nfunc B() int { return 1 }\n"
		tests = "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { A() }\n\nfunc TestB(t *testing.T) { B() }\n"
		// decides and ofItsOwn are why the config and a go.mod run every test.
		decides  = "the selector's config decides every rule"
		ofItsOwn = "tools/pins/lint is no module of the workspace file: it is built with versions of its own"
		// none is why a commit is not used that answers for no changed file.
		none = "no changed file is one that it is sure to have run every test for and whose rules are all marked once"
	)
	// gone is why a commit is not used that was tested with another version
	// of a file.
	gone := func(file string) string { return file + ", which its own change touched, is no longer as it was there" }
	files := func(pairs ...string) map[string]string {
		out := map[string]string{}
		for i := 0; i+1 < len(pairs); i += 2 {
			out[pairs[i]] = pairs[i+1]
		}
		return out
	}
	on := func(pairs ...string) step { return step{files: files(pairs...)} }
	head := func(pairs ...string) *step { return &step{files: files(pairs...)} }
	marked := marksToo(provenRules, provenConfig)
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
		// noted are the files the plan notes, or unused why the commit is
		// not used; full the reasons of a plan of every test, else TestA
		// alone is picked where picked is set.
		noted  []string
		unused string
		full   []string
		picked bool
	}{
		{name: "a workflow and code, on a later trunk", own: on(provenWorkflow, "jobs: two\n", "libs/a/a.go", code), landed: on("libs/b/b.go", "package b\n"), noted: []string{provenWorkflow}, picked: true},
		{name: "the merge base is the trunk's tip", own: on(provenWorkflow, "jobs: two\n"), noted: []string{provenWorkflow}},
		{name: "the earlier head is the head", own: on(provenWorkflow, "jobs: two\n"), proven: func(h *provenHistory) string { return h.head }, noted: []string{provenWorkflow}},
		{name: "code that changed since", own: on(provenWorkflow, "jobs: two\n"), head: head(provenWorkflow, "jobs: two\n", "libs/a/a.go", code), noted: []string{provenWorkflow}, picked: true},
		{
			// A later push took it back, or an entry ahead left the queue:
			// no test ran with the workflow and without it.
			name: "code that is gone since", own: on(provenWorkflow, "jobs: two\n", "libs/a/a.go", code), head: head(provenWorkflow, "jobs: two\n"),
			unused: gone("libs/a/a.go"), full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{
			// The file is still in the change, and picks TestB alone.
			name: "one function that is as before the change, beside another", first: files("libs/a/a.go", two, "libs/a/a_test.go", tests),
			own:    on(provenWorkflow, "jobs: two\n", "libs/a/a.go", strings.ReplaceAll(two, "return 1", "return 2")),
			head:   head(provenWorkflow, "jobs: two\n", "libs/a/a.go", strings.Replace(two, "B() int { return 1", "B() int { return 2", 1)),
			unused: gone("libs/a/a.go"), full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{
			name: "one test that is as before the change, beside another", first: files("libs/a/a.go", two, "libs/a/a_test.go", tests),
			own:    on(provenWorkflow, "jobs: two\n", "libs/a/a_test.go", strings.NewReplacer("{ A() }", "{ t.Skip() }", "{ B() }", "{ B(); B() }").Replace(tests)),
			head:   head(provenWorkflow, "jobs: two\n", "libs/a/a_test.go", strings.Replace(tests, "{ B() }", "{ B(); B() }", 1)),
			unused: gone("libs/a/a_test.go"), full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{
			name: "a file of a rule not marked once that is gone", own: on(provenWorkflow, "jobs: two\n", provenGen, "echo two\n"), head: head(provenWorkflow, "jobs: two\n"),
			unused: gone(provenGen), full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{
			name: "a new file that is gone", own: on(provenWorkflow, "jobs: two\n", "libs/b/b.go", "package b\n"), head: head(provenWorkflow, "jobs: two\n"),
			unused: gone("libs/b/b.go"), full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{
			name: "a deleted file that is back", own: on(provenWorkflow, "jobs: two\n", "apps/p/p.go", ""), head: head(provenWorkflow, "jobs: two\n"),
			unused: gone("apps/p/p.go"), full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{
			// Wider than it need be: nothing of the change is gone.
			name: "a landing changed another file of the change too", first: files("libs/a/notes.txt", "one\n\ntwo\n"),
			own: on(provenWorkflow, "jobs: two\n", "libs/a/notes.txt", "one\n\n2\n"), landed: on("libs/a/notes.txt", "1\n\ntwo\n"),
			head: head(provenWorkflow, "jobs: two\n", "libs/a/notes.txt", "1\n\n2\n"), unused: gone("libs/a/notes.txt"), full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{
			name: "code that landed as it was there", own: on(provenWorkflow, "jobs: two\n", "libs/a/a.go", code), landed: on("libs/a/a.go", code),
			head: head(provenWorkflow, "jobs: two\n"), noted: []string{provenWorkflow},
		},
		{
			// It answers for the workflow, which is no file of the change now.
			name: "the file landed as it was there", own: on(provenWorkflow, "jobs: two\n", "libs/a/a.go", code), landed: on(provenWorkflow, "jobs: two\n"),
			head: head("libs/a/a.go", code), unused: none, picked: true,
		},
		{
			// A gate that judges a commit from its parent ran no test for the
			// workflow there.
			name: "an earlier head whose last commit left the file alone", own: on(provenWorkflow, "jobs: two\n"),
			proven: func(h *provenHistory) string { return h.commitTree(h.earlier, h.earlier) },
			unused: none, full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{
			// What the event pull_request checks out.
			name: "the merge of such a head into the trunk", own: on(provenWorkflow, "jobs: two\n"),
			proven: func(h *provenHistory) string {
				return h.commitTree(h.earlier, h.fork, h.commitTree(h.earlier, h.earlier))
			},
			noted: []string{provenWorkflow},
		},
		{
			name: "a commit of the trunk", own: on(provenWorkflow, "jobs: two\n"), proven: func(h *provenHistory) string { return h.fork },
			unused: "it has no change of its own since its merge base with trunk (a commit that landed has none)", full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{
			name: "a landing changed the file too", own: on(provenWorkflow, "jobs: one\non: push\n"), landed: on(provenWorkflow, "name: ci\njobs: one\n"),
			head: head(provenWorkflow, "name: ci\njobs: one\non: push\n"), unused: gone(provenWorkflow), full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{name: "a landing changed another file of a rule", own: on(provenWorkflow, "jobs: two\n"), landed: on(provenGen, "echo two\n", provenScript, "echo two\n"), noted: []string{provenWorkflow}},
		{
			name: "the change changed the file again", own: on(provenWorkflow, "jobs: two\n"), head: head(provenWorkflow, "jobs: three\n"),
			unused: gone(provenWorkflow), full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{name: "a renamed file", own: on(provenWorkflow, "", ".github/workflows/gate.yml", "jobs: one\n"), noted: []string{provenWorkflow, ".github/workflows/gate.yml"}},
		{
			name: "a renamed file that is back under its old name", own: on(provenWorkflow, "", ".github/workflows/gate.yml", "jobs: one\n"),
			head: head(provenWorkflow, "jobs: two\n", ".github/workflows/gate.yml", "jobs: one\n"), unused: gone(provenWorkflow),
			full: []string{runsEvery(provenWorkflow, workflows), runsEvery(".github/workflows/gate.yml", workflows)},
		},
		{name: "a deleted file", own: on(provenScript, ""), landed: on("libs/b/b.go", "package b\n"), noted: []string{provenScript}},
		{
			name: "a file deleted since", own: on(provenScript, "echo two\n"), head: head(provenScript, ""),
			unused: gone(provenScript), full: []string{runsEvery(provenScript, gate)},
		},
		{name: "an executable bit", own: step{exec: []string{provenScript}}, noted: []string{provenScript}},
		{
			name: "an executable bit that is gone since", own: step{files: files(provenScript, "echo two\n"), exec: []string{provenScript}}, head: head(provenScript, "echo two\n"),
			unused: gone(provenScript), full: []string{runsEvery(provenScript, gate)},
		},
		{
			name: "a second file that changed since", own: on(provenWorkflow, "jobs: two\n", provenScript, "echo two\n"), head: head(provenWorkflow, "jobs: two\n", provenScript, "echo three\n"),
			unused: gone(provenScript), full: []string{runsEvery(provenWorkflow, workflows), runsEvery(provenScript, gate)},
		},
		{
			name: "a second file whose rule is not marked once", own: on(provenWorkflow, "jobs: two\n", provenGen, "echo two\n"),
			noted: []string{provenWorkflow}, full: []string{runsEvery(provenGen, generates)},
		},
		{
			name: "the config, which nothing marks", own: on(provenConfig, provenRules+"quiet: [docs/]\n"),
			unused: none, full: []string{runsEvery(provenConfig, decides)},
		},
		{name: "the config, marked by itself", first: files(provenConfig, marked), own: on(provenConfig, marked+"quiet: [docs/]\n"), noted: []string{provenConfig}},
		{
			name: "the config, changed again since", first: files(provenConfig, marked), own: on(provenConfig, marked+"quiet: [docs/]\n"), head: head(provenConfig, marked+"quiet: [doc/]\n"),
			unused: gone(provenConfig), full: []string{runsEvery(provenConfig, decides)},
		},
		{
			name: "a config of another name, marked by itself", first: files("ci/selector.yaml", marksToo(provenRules, "ci/selector.yaml")), own: on("ci/selector.yaml", marksToo(provenRules, "ci/selector.yaml")+"quiet: [docs/]\n"),
			config: "ci/selector.yaml", noted: []string{"ci/selector.yaml"},
		},
		{
			// The directory is no word on the config's own file.
			name: "a config of another name, in a directory marked once", first: files("ci/selector.yaml", marksToo(provenRules, "ci/")), own: on("ci/selector.yaml", marksToo(provenRules, "ci/")+"quiet: [docs/]\n"),
			config: "ci/selector.yaml", unused: none, full: []string{runsEvery("ci/selector.yaml", decides)},
		},
		{
			name: "a second rule, not marked once", own: on(".github/workflows/images.yml", "jobs: one\n"),
			unused: none, full: []string{runsEvery(".github/workflows/images.yml", workflows)},
		},
		{
			name: "a rule the change marked once", first: files(provenConfig, unmarked), own: on(provenConfig, provenRules, provenScript, "echo two\n"),
			noted: []string{provenScript}, full: []string{runsEvery(provenConfig, decides)},
		},
		{
			name: "a rule the change marked once, and the config with it", first: files(provenConfig, unmarked), own: on(provenConfig, marked, provenScript, "echo two\n"),
			noted: []string{provenConfig, provenScript},
		},
		{
			name: "a rule a landing marked once", first: files(provenConfig, unmarked), own: on(provenScript, "echo two\n"), landed: on(provenConfig, provenRules),
			noted: []string{provenScript},
		},
		{
			// The config of the head decides.
			name: "a rule a landing took the mark from", own: on(provenScript, "echo two\n"), landed: on(provenConfig, unmarked),
			unused: none, full: []string{runsEvery(provenScript, gate)},
		},
		{
			name: "a rule a landing brought", first: files(provenConfig, unruled), own: on(provenScript, "echo two\n"), landed: on(provenConfig, provenRules),
			unused: none, full: []string{runsEvery(provenScript, gate)},
		},
		{
			// The earlier head has the text of the fork, and ran no test for
			// it.
			name: "a landing the change takes back", own: on("libs/a/a.go", code), landed: on(provenWorkflow, "jobs: two\n"), head: head("libs/a/a.go", code, provenWorkflow, "jobs: one\n"),
			unused: none, full: []string{runsEvery(provenWorkflow, workflows)},
		},
		{
			// No rule took the earlier head's edit of a comment.
			name: "code a landing changed and the change takes back with a comment", own: on("tools/gate/gate.go", strings.Replace(run, "the gate", "it", 1)),
			landed: on("tools/gate/gate.go", strings.Replace(run, "return 1", "return 2", 1)), unused: none, full: []string{runsEvery("tools/gate/gate.go", gate)},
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
			// The workspace is built from what this go.mod requires.
			name: "a module that one of the workspace takes in by its directory", first: files("libs/go.mod", provenFiles["libs/go.mod"]+"\nrequire example.com/pins/lint v0.0.0\n\nreplace example.com/pins/lint => ../tools/pins/lint\n"),
			own: on(provenPin, strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.1.0", 1)), noted: []string{provenPin}, full: []string{runsEvery(provenPin, ofItsOwn)},
		},
		{
			name: "a module that the workspace file takes in by its directory", first: files("go.work", provenFiles["go.work"]+"\nreplace example.com/pins/lint v1.0.0 => ./tools/pins/lint\n"),
			own: on(provenPin, strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.1.0", 1)), noted: []string{provenPin}, full: []string{runsEvery(provenPin, ofItsOwn)},
		},
		{
			name: "a pinned tool, beside a replace by another directory", first: files("tools/pins/fmt/go.mod", "module example.com/pins/fmt\n", "libs/go.mod", provenFiles["libs/go.mod"]+"\nreplace example.com/pins/lint => ../tools/pins/fmt\n"),
			own: on(provenPin, strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.1.0", 1)), noted: []string{provenPin},
		},
		{
			// What it replaces is not known.
			name: "a pinned tool, beside a go.mod that does not parse", first: files("apps/p/go.mod", "module "+fixturePrefix+"apps/p\n\ngo 1.27\n\nreplace\n"),
			own: on(provenPin, strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.1.0", 1)), noted: []string{provenPin}, full: []string{runsEvery(provenPin, ofItsOwn)},
		},
		{
			name: "a pinned tool that changed since", own: on(provenPin, strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.1.0", 1)),
			head: head(provenPin, strings.Replace(provenFiles[provenPin], "v1.0.0", "v1.2.0", 1)), unused: gone(provenPin), full: []string{runsEvery(provenPin, "a pinned tool's version")},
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
			if c.unused != "" {
				want = append(want, "-proven "+h.earlier+" is not used: "+c.unused)
			}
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
			// Without the earlier run each file of a rule runs every test, and a
			// commit that is not used changes no plan.
			without, _ := h.plan(append(more, "-proven", "")...)
			if len(without.Notes) > 0 || c.unused == "" && without.Mode != testimpact.ModeFull {
				t.Errorf("without -proven: %s, notes %q; want every test and no note", without.Mode, without.Notes)
			}
			if c.unused != "" && (without.Mode != plan.Mode || !slices.Equal(without.Full, plan.Full)) {
				t.Errorf("a commit that is not used: %s for %q; want %s for %q, as without it", plan.Mode, plan.Full, without.Mode, without.Full)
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
	absent := strings.Repeat("0", 40)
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
			name: "git does not say what the commit did to its parent", change: func(h *provenHistory) string { return h.earlier + "^1 " + h.earlier },
			why: "git gave no answer about the commit: testimpact.git: git diff --name-status --no-renames -z {earlier}^1 {earlier}: testimpact.git: git gave no answer",
		},
		{
			name: "git does not say what changed since", change: func(h *provenHistory) string { return h.earlier + " " + h.head },
			why: "git gave no answer about the commit: testimpact.git: git diff --name-status --no-renames -z {earlier} {head}: testimpact.git: git gave no answer",
		},
		{
			// Without a map the plan does not ask that itself.
			name: "git does not say what the change is", change: func(h *provenHistory) string { return h.base + " " + h.head },
			more: func(*provenHistory) []string { return []string{"-map", ""} },
			why:  "git gave no answer about the commit: testimpact.git: git diff --name-status --no-renames -z {fork} {head}: testimpact.git: git gave no answer",
		},
		{
			name: "a base the clone does not hold", change: func(*provenHistory) string { return absent + " {head}" },
			more: func(*provenHistory) []string { return []string{"-base", absent} },
			why:  "git gave no answer about the commit: testimpact.git: git diff --name-status --no-renames -z " + absent + " {head}: testimpact.git: git gave no answer",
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
				if deaf := strings.ReplaceAll(c.change(h), "{head}", h.head); deaf != "" {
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

// A merge queue builds its entries on one another, and its gate judges each
// from the trunk: the commit of an entry's earlier group holds the entries
// ahead of it too. It answers for the entry where each of them is still there
// as it was, in the group or landed.
func TestAnEarlierGroupAnswersWhereTheEntriesAheadAreStillThere(t *testing.T) {
	t.Parallel()
	const p = "apps/p/p.go"
	on := func(pairs ...string) step {
		files := map[string]string{}
		for i := 0; i+1 < len(pairs); i += 2 {
			files[pairs[i]] = pairs[i+1]
		}
		return step{files: files}
	}
	// funcs is libs/a/a.go, of which TestA executes A.
	funcs := func(a, b string) string {
		return "package a\n\nfunc A() int { return " + a + " }\n\nfunc B() int { return " + b + " }\n"
	}
	ahead, entry := on(p, "package p\n\nconst P = 1\n"), on(provenWorkflow, "jobs: two\n", "docs/a.md", "a\n")
	for _, c := range []struct {
		name string
		// earlier are the commits of the entry's green group, on the trunk
		// of the time. The first of them landed where kept is set, and then
		// landed. again are the commits of its group now, on the trunk's
		// tip, by default the entry alone.
		earlier, landed, again []step
		kept                   bool
		// gone is the file for which the earlier group's commit is not used.
		gone   string
		picked bool
	}{
		{name: "the entry ahead left the queue", earlier: []step{ahead, entry}, gone: p},
		{
			name: "the entry ahead left the queue, and had changed a file of this one", earlier: []step{on("libs/a/a.go", funcs("2", "1")), on(provenWorkflow, "jobs: two\n", "libs/a/a.go", funcs("2", "2"))},
			again: []step{on(provenWorkflow, "jobs: two\n", "libs/a/a.go", funcs("1", "2"))}, gone: "libs/a/a.go",
		},
		{name: "the entry ahead is as another push has it", earlier: []step{ahead, entry}, again: []step{on(p, "package p\n\nconst P = 2\n"), entry}, gone: p},
		{name: "the entry ahead landed", earlier: []step{ahead, entry}, kept: true},
		{name: "the entry ahead landed in a commit of its own", earlier: []step{ahead, entry}, landed: []step{ahead}},
		{name: "the entry ahead landed, and its landing was taken back", earlier: []step{ahead, entry}, landed: []step{ahead, on(p, provenFiles[p])}, gone: p},
		{name: "the same group again", earlier: []step{ahead, entry}, again: []step{ahead, entry}},
		{name: "another entry goes ahead of both", earlier: []step{ahead, entry}, again: []step{on("libs/a/a.go", funcs("2", "1")), ahead, entry}, picked: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			files := maps.Clone(provenFiles)
			files["libs/a/a.go"] = funcs("1", "1")
			// The entry's own document reaches no test.
			files[provenConfig] = provenRules + "quiet: [docs/]\n"
			h := &provenHistory{realWorkspace: newRealWorkspace(t, files)}
			h.fork = h.git("rev-parse", "HEAD")
			h.earlier = h.stack("the green group", h.fork, c.earlier...)
			h.base = h.fork
			if c.kept {
				h.base = h.git("rev-parse", h.earlier+"~1")
			}
			h.base = h.stack("landed", h.base, c.landed...)
			h.git("branch", "-f", "trunk", h.base)
			if c.again == nil {
				c.again = []step{entry}
			}
			h.head = h.stack("the group now", h.base, c.again...)
			plan, printed := h.plan()
			mode, note := testimpact.ModeEmpty, ": "+provenWorkflow+" changed, but every test ran and passed at that commit with the file as it is now, which is enough for it (once): it is judged as any other file"
			switch {
			case c.gone != "":
				mode, note = testimpact.ModeFull, " is not used: "+c.gone+", which its own change touched, is no longer as it was there"
			case c.picked:
				mode = testimpact.ModePicked
			}
			if want := "-proven " + h.earlier + note; plan.Mode != mode || !slices.Equal(plan.Notes, []string{want}) {
				t.Errorf("%s for %q, notes %q; want %s and %q\n%s", plan.Mode, plan.Full, plan.Notes, mode, want, printed)
			}
			if c.picked && (len(plan.Picks) != 1 || plan.Picks[0].Name != "TestA") {
				t.Errorf("picks %+v, want TestA", plan.Picks)
			}
		})
	}
}

// A pull request that is stacked on another brings the other's files into its
// own entry of the merge queue. A gate that judges each entry from the one
// ahead (merge_group.base_sha) runs no test for these there, and it may be
// green though the entry ahead is red and leaves the queue. So its commit does
// not answer for them, whichever way the gate judges.
func TestAGroupDoesNotAnswerForAFileOfTheEntryAhead(t *testing.T) {
	t.Parallel()
	const (
		gate = "tools/gate/gate.go"
		code = "package a\n\nfunc A() int { return 2 }\n"
		was  = "package gate\n\n// Run runs the gate.\nfunc Run() int { return 1 }\n"
	)
	for _, c := range []struct {
		name string
		// landed is what came onto the trunk since the map's commit, ahead
		// what the entry ahead changes, and entry what the pull request
		// stacked on it does besides.
		landed, ahead, entry map[string]string
		file, why            string
		// mode is that of the entry's plan, judged from the entry ahead.
		mode string
	}{
		{
			name: "a workflow", ahead: map[string]string{provenWorkflow: "jobs: two\n"}, entry: map[string]string{"libs/a/a.go": code},
			file: provenWorkflow, why: "the workflows run the tests", mode: testimpact.ModePicked,
		},
		{
			// The entry ahead takes back what landed. Judged from it, the
			// entry changes a comment alone.
			name: "a Go file of the gate, of which it changes a comment itself", landed: map[string]string{gate: strings.Replace(was, "return 1", "return 2", 1)},
			ahead: map[string]string{gate: was}, entry: map[string]string{gate: strings.Replace(was, "the gate", "it", 1)},
			file: gate, why: "the gate's own code", mode: testimpact.ModeEmpty,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := &provenHistory{realWorkspace: newRealWorkspace(t, provenFiles)}
			h.fork = h.git("rev-parse", "HEAD")
			trunk := h.stack("landed", h.fork, step{files: c.landed})
			h.git("branch", "-f", "trunk", trunk)
			every := []string{runsEvery(c.file, c.why)}
			first := h.stack("the entry ahead", trunk, step{files: c.ahead})
			group := h.stack("the entry", first, step{files: c.entry})
			// The gate's plan of the entry, judged either way.
			h.base, h.head = first, group
			if plan, _ := h.plan("-proven", ""); plan.Mode != c.mode {
				t.Errorf("judged from the entry ahead: %s for %q, want %s", plan.Mode, plan.Full, c.mode)
			}
			h.base = trunk
			if plan, _ := h.plan("-proven", ""); plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Full, every) {
				t.Errorf("judged from the trunk: %s for %q, want every test for %q", plan.Mode, plan.Full, every)
			}
			// The entry ahead left: the pull request holds all of the two.
			both := maps.Clone(c.ahead)
			maps.Copy(both, c.entry)
			h.earlier, h.head = group, h.stack("the entry alone", trunk, step{files: both})
			want := []string{"-proven " + group + " is not used: no changed file is one that it is sure to have run every test for and whose rules are all marked once"}
			if plan, _ := h.plan(); plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Full, every) || !slices.Equal(plan.Notes, want) {
				t.Errorf("built again: %s for %q, notes %q; want every test for %q and %q", plan.Mode, plan.Full, plan.Notes, every, want)
			}
		})
	}
}

// What an earlier head changed itself is told from its merge base with the
// trunk, or with the change's base where no trunk is named. A change that lies
// on an older trunk than the earlier head lacks what landed in between, and
// the head does not answer for it.
func TestAnEarlierHeadsOwnChangeIsToldFromTheTrunk(t *testing.T) {
	t.Parallel()
	// The change was made on a landing, and lies on the commit before it now,
	// with what landed taken over.
	h := &provenHistory{realWorkspace: newRealWorkspace(t, provenFiles)}
	h.fork = h.git("rev-parse", "HEAD")
	workflow, landed := step{files: map[string]string{provenWorkflow: "jobs: two\n"}}, step{files: map[string]string{"libs/b/b.go": "package b\n"}}
	h.earlier = h.stack("the change on a landing", h.fork, landed, workflow)
	h.git("branch", "-f", "trunk", h.earlier+"~1")
	h.base, h.head = h.fork, h.stack("the change before it", h.fork, landed, workflow)
	want := []string{"-proven " + h.earlier + " is not used: it lies on a later trunk than the change, whose base does not hold its merge base with trunk"}
	if plan, _ := h.plan(); plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Notes, want) {
		t.Errorf("on an older trunk: %s, notes %q; want every test and %q", plan.Mode, plan.Notes, want)
	}
	if plan, _ := h.plan("-trunk", ""); plan.Mode != testimpact.ModeEmpty || len(plan.Notes) != 1 {
		t.Errorf("no trunk named: %s for %q, notes %q; want no test and a note", plan.Mode, plan.Full, plan.Notes)
	}
	if left, printed := h.prune(); len(left) > 0 {
		t.Errorf("prune left out %q, want no job\n%s", left, printed)
	}
	if left, printed := h.prune("-trunk", ""); !slices.Equal(left, []string{"p"}) {
		t.Errorf("prune without -trunk left out %q, want the job p\n%s", left, printed)
	}
}

// A branch behind its base is judged from their merge base, and an earlier head
// is asked of that change: one that lies on what landed since does not answer
// for a tree that lacks it.
func TestPruneAsksNoEarlierHeadOnALaterTrunkThanABranchBehindItsBase(t *testing.T) {
	t.Parallel()
	h := &provenHistory{realWorkspace: newRealWorkspace(t, provenFiles)}
	h.fork = h.git("rev-parse", "HEAD")
	workflow, landed := step{files: map[string]string{provenWorkflow: "jobs: two\n"}}, step{files: map[string]string{"libs/b/b.go": "package b\n"}}
	h.earlier = h.stack("the change on a landing", h.fork, landed, workflow)
	h.git("branch", "-f", "trunk", h.earlier+"~1")
	h.base, h.head = h.earlier+"~1", h.stack("the change before it", h.fork, workflow)
	want := "testimpact: -proven " + h.earlier + " is not used: it lies on a later trunk than the change, whose base does not hold its merge base with trunk\n"
	if left, printed := h.prune(); len(left) > 0 || !strings.Contains(printed, want) {
		t.Errorf("left out %q, want no job and %q\n%s", left, want, printed)
	}
	// On the same trunk as the earlier head it answers, as before.
	h.head = h.stack("the change on the landing again", h.base, workflow)
	if left, printed := h.prune(); !slices.Equal(left, []string{"p", "libs"}) {
		t.Errorf("a head that holds its base: left out %q, want both jobs\n%s", left, printed)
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
	want := []string{"-proven " + h.earlier + " is not used: " + provenWorkflow + ", which its own change touched, is no longer as it was there"}
	if plan, _ := h.plan("-head", ""); plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Notes, want) {
		t.Errorf("a change that is not committed: %s, notes %q; want every test and %q", plan.Mode, plan.Notes, want)
	}
	// With -head it is the commit, whatever the working tree holds.
	if plan, _ := h.plan(); plan.Mode != testimpact.ModeEmpty || len(plan.Notes) != 1 {
		t.Errorf("the head, beside a change that is not committed: %s for %q, notes %q; want no test and a note", plan.Mode, plan.Full, plan.Notes)
	}
	if left, printed := h.prune(); !slices.Equal(left, []string{"p", "libs"}) {
		t.Errorf("prune, beside a change that is not committed, left out %q; want both jobs\n%s", left, printed)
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
	marked := marksToo(provenRules, provenConfig)
	inputs := map[string]string{provenConfig: strings.Replace(provenRules, "project.json}", "project.json, jobInputs: [{path: tools/pins/, why: \"the lint runs it\"}, {path: .github/workflows/, why: \"the lint reads it\"}]}", 1)}
	for _, c := range []struct {
		name  string
		first map[string]string
		own   map[string]string
		head  map[string]string
		left  []string
		// noted are the files the log notes, or unused why the commit is not
		// used.
		noted  []string
		unused string
		stays  string
	}{
		{name: "a workflow", own: map[string]string{provenWorkflow: "jobs: two\n"}, left: both, noted: []string{provenWorkflow}},
		{
			name: "a pinned tool and the config, marked by itself", first: map[string]string{provenConfig: marked}, own: map[string]string{provenPin: pin, provenConfig: marked + "quiet: [docs/]\n"},
			left: both, noted: []string{provenConfig, provenPin},
		},
		{
			name: "the config, which nothing marks", own: map[string]string{provenConfig: provenRules + "quiet: [docs/]\n"},
			unused: "no changed file is one that it is sure to have run every test for and whose rules are all marked once", stays: runsEvery(provenConfig, "the selector's config decides every rule"),
		},
		{
			name: "a workflow that changed since", own: map[string]string{provenWorkflow: "jobs: two\n"}, head: map[string]string{provenWorkflow: "jobs: three\n"},
			unused: provenWorkflow + ", which its own change touched, is no longer as it was there", stays: runsEvery(provenWorkflow, "the workflows run the tests"),
		},
		{
			name: "a workflow, and code that is gone since", own: map[string]string{provenWorkflow: "jobs: two\n", "libs/a/a.go": "package a\n\nfunc A() int { return 2 }\n"}, head: map[string]string{provenWorkflow: "jobs: two\n"},
			unused: "libs/a/a.go, which its own change touched, is no longer as it was there", stays: runsEvery(provenWorkflow, "the workflows run the tests"),
		},
		{
			name: "a second file whose rule is not marked once", own: map[string]string{provenWorkflow: "jobs: two\n", provenGen: "echo two\n"},
			noted: []string{provenWorkflow}, stays: runsEvery(provenGen, "it generates code"),
		},
		{
			name: "a second rule, not marked once", own: map[string]string{".github/workflows/images.yml": "jobs: one\n"},
			unused: "no changed file is one that it is sure to have run every test for and whose rules are all marked once", stays: runsEvery(".github/workflows/images.yml", "the workflows run the tests"),
		},
		{
			name: "code of one module", own: map[string]string{provenWorkflow: "jobs: two\n", "apps/p/p.go": "package p\n\nconst P = 1\n"},
			left: []string{"libs"}, noted: []string{provenWorkflow}, stays: "apps/p/p.go changed, a file of the module",
		},
		{
			name: "a pinned tool that changed since", own: map[string]string{provenPin: pin}, head: map[string]string{provenPin: strings.Replace(pin, "v1.1.0", "v1.2.0", 1)},
			unused: provenPin + ", which its own change touched, is no longer as it was there", stays: "a go.mod or go.sum changed: tools/pins/lint is no module of the workspace file: it is built with versions of its own",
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
			notes, want := 0, len(c.noted)
			for _, file := range c.noted {
				notes += strings.Count(printed, note(h, file))
			}
			if c.unused != "" {
				want++
				notes += strings.Count(printed, "testimpact: -proven "+h.earlier+" is not used: "+c.unused+"\n")
			}
			if notes != want || strings.Count(printed, "-proven") != notes {
				t.Errorf("the log does not note each of %q once, or %q, and nothing else of -proven:\n%s", c.noted, c.unused, printed)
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
