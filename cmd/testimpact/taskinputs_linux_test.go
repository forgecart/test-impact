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
		// runner are shell scripts.
		code = `package NAME

import (
	"os"
	"regexp"
)

func Scripts(file string) []string {
	text, err := os.ReadFile("../../" + file)
	if err != nil {
		return []string{err.Error()}
	}
	return regexp.MustCompile("{workspaceRoot}/[a-z./]+[.]sh").FindAllString(string(text), -1)
}
`
		tests = `package NAME

import "testing"

func TestInputs(t *testing.T) {
	if scripts := Scripts("FILE"); scripts != nil {
		t.Fatal(scripts)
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
		"nx.json": workspace, "proto/project.json": generator, "tools/gen.sh": "exit 0\n", "tools/run.sh": "exit 0\n",
		"libs/tasks/tasks.go": of(code, "tasks", ""), "libs/tasks/tasks_test.go": of(tests, "tasks", "nx.json"),
		"libs/maker/maker.go": of(code, "maker", ""), "libs/maker/maker_test.go": of(tests, "maker", "proto/project.json"),
		"libs/later/later.go": "package later\n\nfunc Scripts(string) []string { return nil }\n", "libs/later/later_test.go": of(tests, "later", "nx.json"),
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
	w.holds("scripts among the inputs", map[string]string{
		"nx.json":            more(strings.Replace(workspace, `"checks": ["{workspaceRoot}/go.work"`, `"checks": ["versions"`, 1), last, "tools/run.sh"),
		"proto/project.json": more(generator, `"{workspaceRoot}/go.work"]`, "tools/gen.sh"),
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
		w.holds("a script among the inputs, with "+name, map[string]string{"nx.json": more(grown, last, "tools/run.sh")}, before, recorded, landed, reads, reads)
		full("what the landing gave goes, with "+name, workspace, recorded, landed)
	}
}

// A generator reads every file of a folder, also what lies in a submodule there
// and behind a link, a file that sets a variable, and the inputs that nx.json
// lists. git holds none of the code it leaves. A change that gives a list of
// inputs more, and touches what came to it, breaks a test of that code, which no
// record tells. Such a plan is of every test, however the input names what the
// change touches.
func TestAnInputThatCameWithItsFileRunsEveryTest(t *testing.T) {
	t.Parallel()
	const (
		nx, proto, apart, env, shop = "nx.json", "proto/project.json", "apart/project.json", "tools/env.sh", "libs/shop/shop_test.go"

		// orders and codegen end where a list may go on.
		orders, codegen, rooted = `"{workspaceRoot}/conf/orders.txt"`, `"inputs": ["conf"`, `"{projectRoot}/orders.txt"`

		outputs   = `], "outputs": ["{workspaceRoot}/libs/gen"]}}}` + "\n"
		workspace = `{"namedInputs": {"conf": [` + orders + `], "docs": ["{workspaceRoot}/go.work"]}}` + "\n"
		generator = `{"name": "proto", "targets": {"codegen": {` + codegen + outputs
		// elsewhere is the file of a project that lies in another folder.
		elsewhere = `{"name": "apart", "root": "conf", "targets": {"codegen": {"inputs": [` + rooted + outputs

		plain, stock = "# What the generator is run with.\n", "stock\n"
	)
	wants := func(code string) string {
		return "package shop\n\nimport (\n\t\"testing\"\n\n\t\"" + fixturePrefix + "libs/gen\"\n)\n\nfunc TestCode(t *testing.T) {\n\tif got := gen.Code(); got != \"" + code + "\" {\n\t\tt.Fatal(got)\n\t}\n}\n\nfunc TestApart(t *testing.T) {}\n"
	}
	files := reachedModule("fullRun:\n  - {path: nx.json, why: how every task runs}\n  - {path: proto/project.json, why: its generator runs first}\n  - {path: apart/project.json, why: its generator runs first}\n  - {path: conf/orders.txt, why: the generator reads it}\nnx: {projectFile: project.json}\n")
	maps.Copy(files, map[string]string{
		nx: workspace, proto: generator, apart: elsewhere, env: plain, shop: wants("orders, for , of 1"),
		"conf/orders.txt": "orders\n", "shared/README.md": "What conf/linked leads to.\n", ".gitignore": "/libs/gen/\n",
	})
	w := newRealWorkspace(t, files)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	at := func(file string) string { return filepath.Join(w.root, filepath.FromSlash(file)) }
	generate := func() {
		t.Helper()
		var topics []string
		for _, folder := range []string{"conf", "conf/*"} {
			inputs, err := filepath.Glob(at(folder + "/*.txt"))
			must(err)
			for _, input := range inputs {
				topics = append(topics, strings.TrimSuffix(filepath.Base(input), ".txt"))
			}
		}
		set, err := os.ReadFile(at(env))
		must(err)
		_, area, _ := strings.Cut(string(set), "STOCK=")
		listed, err := os.ReadFile(at(nx))
		must(err)
		code := fmt.Sprintf("%s, for %s, of %d", strings.Join(topics, " "), strings.TrimSpace(area), strings.Count(string(listed), "/conf/"))
		must(os.MkdirAll(at("libs/gen"), 0o700))
		must(os.WriteFile(at("libs/gen/gen.go"), fmt.Appendf(nil, "package gen\n\nfunc Code() string { return %q }\n", code), 0o600))
	}
	must(os.Symlink("../shared", at("conf/linked")))
	base := w.commit(nil)
	generate()
	recorded := w.record()
	// more is a file of the task runner with one more input behind another.
	more := func(text, behind, input string) string {
		t.Helper()
		if !strings.Contains(text, behind) {
			t.Fatalf("the text holds no %q", behind)
		}
		return strings.Replace(text, behind, behind+", "+input, 1)
	}
	for _, c := range []struct {
		name string
		// landed is what a landing did since the recording, and submodule a
		// folder that the change makes one, with a file stock.txt in it.
		landed, change map[string]string
		submodule      string
	}{
		{"in nx.json", nil, map[string]string{nx: more(workspace, orders, `"{workspaceRoot}/conf/stock.txt"`), "conf/stock.txt": stock}, ""},
		{"in the generator's file", nil, map[string]string{proto: more(generator, codegen, `"{workspaceRoot}/conf/stock.txt"`), "conf/stock.txt": stock}, ""},
		{"by a path that leads up from the project", nil, map[string]string{proto: more(generator, codegen, `"{projectRoot}/../conf/stock.txt"`), "conf/stock.txt": stock}, ""},
		{"by a path that leads up from another folder", nil, map[string]string{nx: more(workspace, orders, `"{workspaceRoot}/tools/../conf/stock.txt"`), "conf/stock.txt": stock}, ""},
		{"in the folder that the project's file names as its root", nil, map[string]string{apart: more(elsewhere, rooted, `"{projectRoot}/stock.txt"`), "conf/stock.txt": stock}, ""},
		{"through a link", nil, map[string]string{proto: more(generator, codegen, `"{workspaceRoot}/conf/linked/stock.txt"`), "shared/stock.txt": stock}, ""},
		{"through a link, by a pattern of folders beside a file", nil, map[string]string{proto: more(generator, codegen, `"{workspaceRoot}/conf/*/**"`), "shared/stock.txt": stock}, ""},
		{"through a link, by one of two names", nil, map[string]string{proto: more(generator, codegen, `"{workspaceRoot}/conf/{linked,eu}/stock.txt"`), "shared/stock.txt": stock}, ""},
		{"in a submodule, beside a variable", nil, map[string]string{proto: more(generator, codegen, `"{workspaceRoot}/conf/eu/stock.txt", {"env": "STOCK"}`)}, "conf/eu"},
		{"by a variable that a landing set and the change takes back", map[string]string{env: "STOCK=eu\n", shop: wants("orders, for eu, of 1")}, map[string]string{proto: more(generator, codegen, `{"env": "STOCK"}`), env: plain}, ""},
		{"in nx.json, which the generator has among its inputs", map[string]string{proto: more(generator, codegen, `"{workspaceRoot}/nx.json"`)}, map[string]string{nx: more(workspace, orders, orders)}, ""},
	} {
		from := base
		if c.landed != nil {
			from = w.commit(c.landed)
		}
		if c.submodule != "" {
			must(os.MkdirAll(at(c.submodule), 0o700))
			must(os.WriteFile(at(c.submodule+"/stock.txt"), []byte(stock), 0o600))
			for _, args := range [][]string{{"init", "-q"}, {"add", "stock.txt"}, {"commit", "-q", "-m", "files"}} {
				w.git(append([]string{"-C", at(c.submodule)}, args...)...)
			}
		}
		w.commit(c.change)
		generate()
		if ended := w.results()["libs/shop TestCode"]; ended != "fail" {
			t.Errorf("an input %s: the test ends with %q, want it to fail", c.name, ended)
		}
		if plan := w.plan(recorded, from); plan.Mode != testimpact.ModeFull {
			t.Errorf("an input %s: the plan is %q and leaves out a test that fails", c.name, plan.Mode)
		}
		w.git("reset", "-q", "--hard", base)
		if c.submodule != "" {
			must(os.RemoveAll(at(c.submodule)))
		}
	}
	// An input that names a file which the change leaves as it is breaks none,
	// whatever the name of another file that it brings.
	w.commit(map[string]string{nx: more(workspace, `"{workspaceRoot}/go.work"`, `"{workspaceRoot}/libs/go.mod"`), "docs/two\nlines.md": "a\n"})
	generate()
	if ended := w.results()["libs/shop TestCode"]; ended != "pass" {
		t.Errorf("an input whose file did not change: the test ends with %q, want it to pass", ended)
	}
	if plan := w.plan(recorded, base); plan.Mode != testimpact.ModeEmpty {
		t.Errorf("an input whose file did not change: the plan is %q (%q), want none", plan.Mode, plan.Full)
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
