// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// A workspace whose config runs every test for nx.json and for the project
// file of a generator. Inputs that only grew may break a test that reads the
// file, also one that a landing has read it since the recording, and pick
// these alone. A list that takes less, also one that takes back what a landing
// gave it, runs every test.
func TestInputsThatGrewPickTheTestsThatReadThem(t *testing.T) {
	t.Parallel()
	const (
		workspace = `{
  "namedInputs": {
    "versions": ["{workspaceRoot}/go.work", "{workspaceRoot}/libs/go.mod"],
    "checks": ["{workspaceRoot}/go.work", "{workspaceRoot}/libs/reg/reg.go"]
  },
  "targetDefaults": {"test": {"inputs": ["checks"]}}
}
`
		generator = `{"name": "proto", "targets": {"codegen": {"inputs": ["{workspaceRoot}/go.work"], "outputs": ["{projectRoot}/gen"]}}}
`
		// code is a package that tells which inputs of a file of the task
		// runner, each the last of its line or of its list, are not there.
		code = `package NAME

import (
	"os"
	"regexp"
)

func Missing(file string) (missing []string) {
	text, err := os.ReadFile("../../" + file)
	if err != nil {
		return []string{err.Error()}
	}
	for _, input := range regexp.MustCompile("{workspaceRoot}/([a-z./]+)\"").FindAllStringSubmatch(string(text), -1) {
		if _, err := os.Stat("../../" + input[1]); err != nil {
			missing = append(missing, input[1])
		}
	}
	return missing
}
`
		tests = `package NAME

import "testing"

func TestInputs(t *testing.T) {
	if missing := Missing("FILE"); missing != nil {
		t.Fatal(missing)
	}
}

func TestApart(t *testing.T) {}
`
	)
	of := func(text, name, file string) string {
		return strings.NewReplacer("NAME", name, "FILE", file).Replace(text)
	}
	files := reachedModule("fullRun:\n  - {path: nx.json, why: how every task runs}\n  - {path: proto/project.json, why: its generator runs first}\nnx: {projectFile: project.json}\n")
	maps.Copy(files, map[string]string{
		"nx.json": workspace, "proto/project.json": generator,
		"libs/tasks/tasks.go": of(code, "tasks", ""), "libs/tasks/tasks_test.go": of(tests, "tasks", "nx.json"),
		"libs/maker/maker.go": of(code, "maker", ""), "libs/maker/maker_test.go": of(tests, "maker", "proto/project.json"),
		"libs/later/later.go": "package later\n\nfunc Missing(string) []string { return nil }\n", "libs/later/later_test.go": of(tests, "later", "nx.json"),
	})
	more := func(text, before, input string) string {
		t.Helper()
		if !strings.Contains(text, before) {
			t.Fatalf("the text holds no %q", before)
		}
		return strings.Replace(text, before, `"{workspaceRoot}/`+input+`", `+before, 1)
	}
	const last = `"{workspaceRoot}/libs/reg/reg.go"]`
	w := newRealWorkspace(t, files)
	base := w.git("rev-parse", "HEAD")
	recorded := w.record()
	before := w.results()
	reads := []string{"libs/maker TestInputs", "libs/tasks TestInputs"}
	w.holds("inputs that are not there", map[string]string{
		"nx.json":            more(strings.Replace(workspace, `"checks": ["{workspaceRoot}/go.work"`, `"checks": ["versions"`, 1), last, "libs/gone.go"),
		"proto/project.json": more(generator, `"{workspaceRoot}/go.work"]`, "buf.yaml"),
	}, before, recorded, base, reads, reads)
	full := func(name, text, recorded, base string) {
		t.Helper()
		w.commit(map[string]string{"nx.json": text})
		if plan := w.plan(recorded, base); plan.Mode != testimpact.ModeFull {
			t.Errorf("%s: the plan is %q, want every test", name, plan.Mode)
		}
		w.git("reset", "-q", "--hard", base)
	}
	full("an input fewer", strings.Replace(workspace, `"checks": ["{workspaceRoot}/go.work", `, `"checks": [`, 1), recorded, base)

	// A landing gives the list an input, and has one more test read the file.
	// The next change is judged with the map of the landing, and with the one
	// before it.
	grown := more(workspace, last, "libs/go.mod")
	next, picks := w.land(map[string]string{"nx.json": grown, "libs/later/later.go": of(code, "later", "")}, recorded)
	reads = []string{"libs/later TestInputs", "libs/tasks TestInputs"}
	if !slices.Equal(picks, reads) {
		t.Errorf("the plan of the landing picks %q, want %q", picks, reads)
	}
	landed := w.git("rev-parse", "HEAD")
	for name, recorded := range map[string]string{"the landing's map": next, "the map before it": recorded} {
		w.holds("an input that is not there, with "+name, map[string]string{"nx.json": more(grown, last, "libs/gone.go")}, before, recorded, landed, reads, reads)
		full("what the landing gave goes, with "+name, workspace, recorded, landed)
	}
}
