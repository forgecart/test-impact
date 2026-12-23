// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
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

// A generator reads every file of a folder, and git holds none of the code it
// leaves. A change that brings a file of the folder and names it among the
// generator's inputs breaks a test of that code, which no record tells: such a
// plan is of every test, and so is the answer of an earlier run of the change.
func TestAnInputThatCameWithItsFileRunsEveryTest(t *testing.T) {
	t.Parallel()
	const (
		workspace = `{"namedInputs": {"conf": ["{workspaceRoot}/conf/orders.txt"]}}
`
		generator = `{"name": "proto", "targets": {"codegen": {"inputs": ["conf"], "outputs": ["{workspaceRoot}/libs/gen"]}}}
`
		orders, stock = `"{workspaceRoot}/conf/orders.txt"`, `"{workspaceRoot}/conf/stock.txt"`
	)
	files := reachedModule("fullRun:\n  - {path: nx.json, why: how every task runs}\n  - {path: proto/project.json, why: its generator runs first}\n  - {path: conf/orders.txt, why: the generator reads it}\nnx: {projectFile: project.json}\n")
	maps.Copy(files, map[string]string{
		"nx.json": workspace, "proto/project.json": generator, "conf/orders.txt": "orders\n", ".gitignore": "/libs/gen/\n",
		"libs/shop/shop_test.go": "package shop\n\nimport (\n\t\"testing\"\n\n\t\"" + fixturePrefix + "libs/gen\"\n)\n\nfunc TestTopics(t *testing.T) {\n\tif got := gen.Topics(); got != \"orders\" {\n\t\tt.Fatal(got)\n\t}\n}\n\nfunc TestApart(t *testing.T) {}\n",
	})
	w := newRealWorkspace(t, files)
	generate := func() {
		t.Helper()
		var topics []string
		inputs, err := filepath.Glob(filepath.Join(w.root, "conf", "*.txt"))
		if err != nil {
			t.Fatalf("find what the generator reads: %v", err)
		}
		for _, input := range inputs {
			topics = append(topics, strings.TrimSuffix(filepath.Base(input), ".txt"))
		}
		gen := filepath.Join(w.root, "libs", "gen")
		if err := os.MkdirAll(gen, 0o700); err != nil {
			t.Fatalf("generate the code: %v", err)
		}
		code := fmt.Sprintf("package gen\n\nfunc Topics() string { return %q }\n", strings.Join(topics, " "))
		if err := os.WriteFile(filepath.Join(gen, "gen.go"), []byte(code), 0o600); err != nil {
			t.Fatalf("generate the code: %v", err)
		}
	}
	generate()
	base := w.git("rev-parse", "HEAD")
	recorded := w.record()
	for name, change := range map[string]map[string]string{
		"in nx.json":              {"nx.json": strings.Replace(workspace, orders, orders+", "+stock, 1)},
		"in the generator's file": {"proto/project.json": strings.Replace(generator, `"conf"`, `"conf", `+stock, 1)},
	} {
		// With its input alone, which is not there yet, nothing changes.
		w.commit(change)
		if plan := w.plan(recorded, base); plan.Mode != testimpact.ModeEmpty {
			t.Errorf("an input %s: the plan is %q (%q), want none", name, plan.Mode, plan.Full)
		}
		w.git("reset", "-q", "--hard", base)

		change["conf/stock.txt"] = "stock\n"
		w.commit(change)
		generate()
		if ended := w.results()["libs/shop TestTopics"]; ended != "fail" {
			t.Errorf("an input that came with its file, %s: the test ends with %q, want it to fail", name, ended)
		}
		if plan := w.plan(recorded, base); plan.Mode != testimpact.ModeFull {
			t.Errorf("an input that came with its file, %s: the plan is %q and leaves out a test that fails", name, plan.Mode)
		}
		w.git("reset", "-q", "--hard", base)
		generate()
	}
}

// A test opens the file of each project that nx.json lists. A landing lists
// the project of the module too, and the next change gives its tests an input
// that is not there: the record, made before the landing, says nothing of that
// file, and the test fails.
func TestATestThatANewListLeadsToATaskFileIsPicked(t *testing.T) {
	t.Parallel()
	const (
		workspace = `{"release": {"projects": ["proto"]}}
`
		project = `{"targets": {"test": {"inputs": ["{workspaceRoot}/go.work"]}}}
`
		tests = `package tasks

import (
	"os"
	"regexp"
	"testing"
)

func TestInputs(t *testing.T) {
	list, _ := os.ReadFile("../../nx.json")
	for _, project := range regexp.MustCompile(` + "`\"(proto|libs)\"`" + `).FindAllStringSubmatch(string(list), -1) {
		text, err := os.ReadFile("../../" + project[1] + "/project.json")
		if err != nil {
			t.Fatal(err)
		}
		for _, input := range regexp.MustCompile(` + "`{workspaceRoot}/([a-z./]+)\"`" + `).FindAllStringSubmatch(string(text), -1) {
			if _, err := os.Stat("../../" + input[1]); err != nil {
				t.Error(err)
			}
		}
	}
}

func TestApart(t *testing.T) {}
`
	)
	files := reachedModule("fullRun:\n  - {path: nx.json, why: how every task runs}\nnx: {projectFile: project.json}\n")
	maps.Copy(files, map[string]string{"nx.json": workspace, "proto/project.json": project, "libs/project.json": project, "libs/tasks/tasks_test.go": tests})
	w := newRealWorkspace(t, files)
	recorded := w.record()
	landed := w.commit(map[string]string{"nx.json": strings.Replace(workspace, `"proto"`, `"proto", "libs"`, 1)})
	reads := []string{"libs/tasks TestInputs"}
	w.holds("an input that is not there, of a project a landing listed", map[string]string{
		"libs/project.json": strings.Replace(project, `go.work"`, `go.work", "{workspaceRoot}/buf.yaml"`, 1),
	}, w.results(), recorded, landed, reads, reads)
}
