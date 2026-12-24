// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// workspaceText is nx.json at the change's base: sets of inputs that take
// files, a command and a variable, one that only leaves files out and one
// that takes nothing, and two defaults that name some of them.
const workspaceText = `{
  "$schema": "./node_modules/nx/schemas/nx-schema.json",
  "//": "How the tasks of the workspace run.",
  "defaultBase": "main",
  "parallel": 4,
  "plugins": [{"plugin": "@nx/go", "options": {"testTargetName": "test"}}],
  "release": {"projects": ["orders"]},
  "namedInputs": {
    "code": ["{projectRoot}/**/*.go", "!{projectRoot}/**/*_gen.go"],
    "versions": ["{workspaceRoot}/go.work", {"runtime": "go version"}, {"env": "GOFLAGS"}],
    "checks": ["{workspaceRoot}/go.work", "{workspaceRoot}/tools/check.sh"],
    "quiet": ["!{projectRoot}/docs/**/*"],
    "none": []
  },
  "targetDefaults": {
    "test": {"cache": true, "inputs": ["code", "^code", "versions"], "options": {"args": ["-short"]}},
    "codegen": {"dependsOn": ["build"], "inputs": ["checks", {"externalDependencies": ["buf"]}], "outputs": ["{projectRoot}/gen"]}
  }
}
`

// protoText is the project file of proto, whose target codegen every target
// runs first. Its lint takes every file of the project but those quiet
// leaves out, for none takes nothing.
const protoText = `{
  "name": "proto",
  "//": "The contracts.",
  "targets": {
    "codegen": {
      "executor": "nx:run-commands",
      "options": {"command": "tools/codegen.sh"},
      "inputs": ["checks", "{projectRoot}/**/*.proto"],
      "outputs": ["{workspaceRoot}/libs/gen"]
    },
    "lint": {"inputs": ["quiet", "none"]}
  }
}
`

// taskTree is the workspace: its files of the task runner, some with another
// text (file, text, file, text), and one for each pattern that a case gives a
// list of inputs, for the pattern has to take a file.
func taskTree(with ...string) map[string]string {
	tree := map[string]string{"nx.json": workspaceText, "proto/project.json": protoText}
	for _, file := range []string{
		"buf.yaml", "conf/stock.txt", "conf/stock/eu.txt", "e2e/conf/stock.txt", "go.sum", "go.work", "libs/shop/shop.go", "libs/shop/shop_gen.go",
		"proto/go.mod", "proto/orders.proto", "proto/stock.txt", "tools/check.sh", "tools/lib.sh", "tools/run.sh",
	} {
		tree[file] = "package shop\n"
	}
	for i := 0; i+1 < len(with); i += 2 {
		tree[with[i]] = with[i+1]
	}
	return tree
}

// checkTaskPlan selects for a change of file, and wants the test that opened
// it alone where its inputs grew, and else every test, for the rule that names
// the file.
func checkTaskPlan(t *testing.T, cfg *testimpact.Config, file string, src testimpact.Source, grew bool, since ...testimpact.Change) {
	t.Helper()
	plan := projectPlan(t, cfg, file, "e2e", src, 'M', since...)
	if !grew {
		if rule, _ := cfg.FullRule(file); plan.Mode != testimpact.ModeFull || !slices.Equal(plan.Full, []string{file + " changed: " + rule.Why}) {
			t.Errorf("mode %q (%q), picked %+v: want every test for the rule of %s", plan.Mode, plan.Full, plan.Picks, file)
		}
		return
	}
	if plan.Mode != testimpact.ModePicked || len(plan.Picks) != 1 || plan.Picks[0].Name != "TestReads" || plan.Picks[0].Reason != "opened "+file+", which changed" || plan.Picks[0].More != 0 {
		t.Errorf("mode %q (%q), picked %+v: want TestReads alone, as the reader of %s", plan.Mode, plan.Full, plan.Picks, file)
	}
	if want := file + " changed, but not how its targets run"; !slices.ContainsFunc(plan.Notes, func(note string) bool { return strings.HasPrefix(note, want) }) {
		t.Errorf("notes %q, want one that starts with %q", plan.Notes, want)
	}
}

// A change of nx.json that only makes lists of inputs larger, a set's or a
// default's, decides nothing of how a task runs. The change back does: each
// list then takes less.
func TestInputsOfTheWorkspaceThatOnlyGrewRunNoTestByThemselves(t *testing.T) {
	t.Parallel()
	const checks = `"checks": ["{workspaceRoot}/go.work", "{workspaceRoot}/tools/check.sh"]`
	for _, c := range []struct {
		name  string
		edits []string
		// same is set where the lists take the same as before.
		same bool
	}{
		{"a file more", []string{`tools/check.sh"]`, `tools/check.sh", "{workspaceRoot}/tools/lib.sh"]`}, false},
		{"a set in the place of what it takes", []string{checks, `"checks": ["versions", "{workspaceRoot}/tools/check.sh"]`}, false},
		{"what a set takes in its place", []string{`"^code", "versions"]`, `"^code", "{workspaceRoot}/go.work", {"env": "GOFLAGS"}, {"runtime": "go version"}]`}, true},
		{"a set more of a default", []string{`"^code", "versions"]`, `"^code", "versions", "checks"]`}, false},
		{"an empty set more", []string{`tools/check.sh"]`, `tools/check.sh", "none"]`}, true},
		{"a variable more", []string{`{"env": "GOFLAGS"}`, `{"env": "GOFLAGS"}, {"env": "CC"}`}, false},
		{"the Go version", []string{`tools/check.sh"]`, `tools/check.sh", {"runtime": "go version"}]`}, false},
		{"fewer files left out", []string{`, "!{projectRoot}/**/*_gen.go"`, ``}, false},
		{"the first file of an empty set", []string{`"none": []`, `"none": ["{workspaceRoot}/go.sum"]`}, false},
		{"the first file of the project", []string{`{"env": "GOFLAGS"}`, `{"env": "GOFLAGS"}, "{projectRoot}/go.mod"`}, false},
		{"a file named twice", []string{`tools/check.sh"]`, `tools/check.sh", "{workspaceRoot}/go.work"]`}, true},
		{"a comment", []string{`How the tasks of the workspace run.`, `How the tasks run, and why.`}, true},
		{"a comment that came", []string{`"parallel"`, `"// parallel": "One for each processor.", "parallel"`}, true},
		{"a comment of a default", []string{`"test": {`, `"test": {"//": "The tests.", `}, true},
		{"the order of the keys", []string{`"parallel": 4,`, ``, `"release"`, `"parallel": 4, "release"`, `"cache": true, `, ``, `"options": {"args": ["-short"]}`, `"options": {"args": ["-short"]}, "cache": true`}, true},
		{"the order of the sets and the inputs", []string{checks + `,`, ``, `"none": []`, `"none": [], ` + checks, `["code", "^code", "versions"]`, `["versions", "^code", "code"]`}, true},
		{"the layout", []string{`{"projects": ["orders"]}`, "{\n    \"projects\": [\n      \"orders\"\n    ]\n  }", `["code", "^code", "versions"]`, "[\n\t\"code\",\n\t\"^code\",\n\t\"versions\"\n]"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			grown := taskTree("nx.json", edit(t, workspaceText, c.edits...))
			checkTaskPlan(t, exampleConfig(t), "nx.json", source{old: taskTree(), updated: grown}, true)
			checkTaskPlan(t, exampleConfig(t), "nx.json", source{old: grown, updated: taskTree()}, c.same)
		})
	}
}

// Every other change of nx.json may change how a task runs, or lets the
// runner take an old result for changed code.
func TestAnyOtherChangeOfTheWorkspacesFileRunsEveryTest(t *testing.T) {
	t.Parallel()
	const (
		defaults = `"inputs": ["code", "^code", "versions"]`
		grown    = `tools/check.sh", "{workspaceRoot}/tools/lib.sh"]`
	)
	for _, c := range []struct {
		name string
		// base is what both versions have in the place of workspaceText's.
		base, edits []string
	}{
		{"a file fewer", nil, []string{`"checks": ["{workspaceRoot}/go.work", `, `"checks": [`}},
		{"another file in the place of one", nil, []string{`tools/check.sh"]`, `tools/lib.sh"]`}},
		{"a narrower pattern", nil, []string{`{projectRoot}/**/*.go"`, `{projectRoot}/*.go"`}},
		{"a smaller set in the place of one", nil, []string{`"^code", "versions"]`, `"^code", "checks"]`}},
		{"a set fewer of a default", nil, []string{`"^code", "versions"]`, `"^code"]`}},
		{"files left out", nil, []string{`tools/check.sh"]`, `tools/check.sh", "!{workspaceRoot}/go.work"]`}},
		{"files left out by a set", nil, []string{`"inputs": ["checks",`, `"inputs": ["checks", "quiet",`}},
		{"other files left out", nil, []string{`!{projectRoot}/**/*_gen.go`, `!{projectRoot}/**/*_test.go`}},
		{"the first pattern beside files left out", nil, []string{`["!{projectRoot}/docs/**/*"]`, `["!{projectRoot}/docs/**/*", "{projectRoot}/**/*.go"]`}},
		{"the first pattern beside files an object leaves out", []string{`"none": []`, `"none": [], "docs": [{"fileset": "!{projectRoot}/docs/**/*"}]`}, []string{`"docs": [`, `"docs": ["{projectRoot}/**/*.go", `}},
		{"the first pattern beside a set an object names", []string{`"none": []`, `"none": [], "docs": [{"input": "quiet"}]`}, []string{`"docs": [`, `"docs": ["{projectRoot}/**/*.go", `}},
		{"no files left out any more, and none taken", nil, []string{`["!{projectRoot}/docs/**/*"]`, `[]`}},
		{"another command", nil, []string{`go version`, `go env`}},
		{"a command more", nil, []string{`{"env": "GOFLAGS"}`, `{"env": "GOFLAGS"}, {"runtime": "git status"}`}},
		{"a command more that another list ran", []string{`"none": []`, `"none": [{"runtime": "git status"}]`}, []string{`tools/check.sh"]`, `tools/check.sh", {"runtime": "git status"}]`}},
		{"a command fewer", nil, []string{`{"runtime": "go version"}, `, ``}},
		{"another variable", nil, []string{`GOFLAGS`, `CC`}},
		{"a variable fewer", nil, []string{`, {"env": "GOFLAGS"}`, ``}},
		{"a set of the dependencies more", nil, []string{`"^code", "versions"]`, `"^code", "^versions", "versions"]`}},
		{"a set of the dependencies fewer", nil, []string{`"^code", "versions"]`, `"versions"]`}},
		{"the first package of a list", nil, []string{`"^code", "versions"]`, `"^code", "versions", {"externalDependencies": ["buf"]}]`}},
		{"no package any more", nil, []string{`, {"externalDependencies": ["buf"]}`, ``}},
		{"a name no set has", nil, []string{`"^code", "versions"]`, `"^code", "versions", "docs"]`}},
		{"an input of a kind the rule does not know", nil, []string{`{"env": "GOFLAGS"}`, `{"env": "GOFLAGS"}, {"env": "CC", "of": "the job"}`}},
		{"a file more and an option", nil, []string{`tools/check.sh"]`, grown, `"-short"`, `"-v"`}},
		{"a file more and a target it runs first", nil, []string{`tools/check.sh"]`, grown, `"dependsOn": ["build"]`, `"dependsOn": ["build", "lint"]`}},
		{"an option", nil, []string{`"-short"`, `"-v"`}},
		{"the outputs", nil, []string{`"outputs": ["{projectRoot}/gen"]`, `"outputs": ["{projectRoot}/gen", "{projectRoot}/api"]`}},
		{"whether a result is kept", nil, []string{`"cache": true`, `"cache": false`}},
		{"how many run at a time", nil, []string{`"parallel": 4`, `"parallel": 1`}},
		{"a plugin's option", nil, []string{`"testTargetName": "test"`, `"testTargetName": "e2e"`}},
		{"what is released", nil, []string{`"projects": ["orders"]`, `"projects": ["orders", "proto"]`}},
		{"the base", nil, []string{`"defaultBase": "main"`, `"defaultBase": "next"`}},
		{"the schema", nil, []string{`nx-schema.json`, `other.json`}},
		{"a key the rule does not know", nil, []string{`"parallel"`, `"tui": {"enabled": false}, "parallel"`}},
		{"more of a key named as a target's inputs are", []string{`"parallel"`, `"inputs": ["code"], "parallel"`}, []string{`"inputs": ["code"], "parallel"`, `"inputs": ["code", "versions"], "parallel"`}},
		{"a default that came", nil, []string{`"codegen": {`, `"lint": {}, "codegen": {`}},
		{"a default that went", []string{`"codegen": {`, `"lint": {}, "codegen": {`}, []string{`"lint": {}, `, ``}},
		{"the first inputs of a default", []string{defaults + `, `, ``}, []string{`"test": {`, `"test": {` + defaults + `, `}},
		{"no inputs of a default any more", nil, []string{defaults + `, `, ``}},
		{"inputs that are null", nil, []string{defaults, `"inputs": null`}},
		{"inputs that were null", []string{defaults, `"inputs": null`}, []string{`"inputs": null`, `"inputs": ["versions"]`}},
		{"inputs that are no list", []string{defaults, `"inputs": "code"`}, []string{`tools/check.sh"]`, grown}},
		{"a set that came", nil, []string{`"none": []`, `"none": [], "production": []`}},
		{"a set that went", []string{`"none": []`, `"none": [], "production": []`}, []string{`, "production": []`, ``}},
		{"a set of another name, with its uses", nil, []string{`"code": [`, `"source": [`, `["code", "^code", "versions"]`, `["source", "^source", "versions"]`}},
		{"sets that are null", nil, []string{`"namedInputs": {`, `"namedInputs": null, "// was": {`}},
		{"sets that are no object", nil, []string{`"namedInputs": {`, `"namedInputs": [], "// was": {`}},
		{"sets that were null", []string{`"namedInputs": {`, `"namedInputs": null, "// was": {`}, []string{`"//": "How`, `"//": "Why`}},
		{"a set that is no list", []string{`"none": []`, `"none": "code"`}, []string{`tools/check.sh"]`, grown}},
		{"a set that names itself", []string{`"none": []`, `"none": ["none"]`}, []string{`tools/check.sh"]`, grown}},
		{"two sets that name each other", []string{`"none": []`, `"none": ["checks"]`, `"checks": [`, `"checks": ["none", `}, []string{`tools/check.sh"]`, grown}},
		{"a list from elsewhere", []string{defaults, `"inputs": ["...", "code"]`}, []string{`tools/check.sh"]`, grown}},
		{"keys that count by their order", []string{`"test": {"cache": true, `, `"test": {"cache": true, "...": true, `}, []string{`"cache": true, "...": true`, `"...": true, "cache": true`}},
		{"a default for each of some projects", []string{`"test": {`, `"test": [{`, `"options": {"args": ["-short"]}}`, `"options": {"args": ["-short"]}}]`}, []string{`tools/check.sh"]`, grown}},
		{"defaults that are null", []string{`"targetDefaults": {`, `"targetDefaults": null, "// was": {`}, []string{`tools/check.sh"]`, grown}},
		{"a key given twice", []string{`"parallel": 4`, `"parallel": 4, "parallel": 1`}, []string{`tools/check.sh"]`, grown}},
		{"a default given twice", []string{`"codegen": {`, `"test": {}, "codegen": {`}, []string{`tools/check.sh"]`, grown}},
		{"a file that takes the rest from another", []string{`"parallel"`, `"extends": "./tools/nx.json", "parallel"`}, []string{`tools/check.sh"]`, grown}},
		{"a text that does not parse", nil, []string{`"none": []`, `"none": [],`}},
		{"a text that did not parse", []string{`"none": []`, `"none": [],`}, []string{`"none": [],`, `"none": []`}},
		{"a comment of a language that has them", nil, []string{`"parallel"`, "// why\n  \"parallel\""}},
		{"a text with more behind it", nil, []string{"\n  }\n}\n", "\n  }\n}\n}\n"}},
		{"an empty text", nil, []string{workspaceText, ``}},
		{"no object", nil, []string{workspaceText, `[]`}},
		{"no object before either", []string{workspaceText, `[]`}, []string{`[]`, `[1]`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			base := edit(t, workspaceText, c.base...)
			updated := edit(t, base, c.edits...)
			if updated == base {
				t.Fatal("the case changes nothing")
			}
			checkTaskPlan(t, exampleConfig(t), "nx.json", source{old: taskTree("nx.json", base), updated: taskTree("nx.json", updated)}, false)
		})
	}
}

// checkBeside changes a file of the task runner from its text in tree, and
// other files beside it. It wants every test for the rule that names the file
// where its inputs did not only grow, and none for it where they did, and the
// same of an earlier run of the change (EveryTest).
func checkBeside(t *testing.T, tree map[string]string, file, text string, beside map[string]beforeAfter, grew bool) {
	t.Helper()
	cfg := exampleConfig(t)
	edits := map[string]beforeAfter{file: {tree[file], text}}
	maps.Copy(edits, beside)
	changes, src := changedFrom(tree, edits)
	m, tests := oneTestMap()
	plan := selectPlan(t, testimpact.Input{Config: cfg, Map: m, Tests: tests, Source: src, Changes: changes})
	rule, _ := cfg.FullRule(file)
	if every := slices.Contains(plan.Full, file+" changed: "+rule.Why); every == grew {
		t.Errorf("mode %q (%q): every test for the rule of %s = %t, want %t", plan.Mode, plan.Full, file, every, !grew)
	}
	if every := cfg.EveryTest(changes, src)[file]; every == grew {
		t.Errorf("EveryTest has %s = %t, want %t as the plan", file, every, !grew)
	}
}

// A generator may read a file that no list names, as one that reads each file
// of a folder does. A change that names the file and brings it, or edits it,
// changes what the generator leaves too, and no record of a test shows that.
// So a list has grown only where the change touches nothing of what came to
// it: no file of a pattern, none that a pattern with "!" left out, and none
// that names a variable, for that one may set it.
func TestInputsThatCameWithWhatTheyNameRunEveryTest(t *testing.T) {
	t.Parallel()
	const last = `"{workspaceRoot}/tools/check.sh"]`
	came, changed, went := beforeAfter{"", "a\n"}, beforeAfter{"a\n", "b\n"}, beforeAfter{"a\n", ""}
	for _, c := range []struct {
		name, input, beside string
		text                beforeAfter
		grew                bool
	}{
		{"a file that came", `"{workspaceRoot}/conf/stock.txt"`, "conf/stock.txt", came, false},
		{"a file that changed", `"{workspaceRoot}/conf/stock.txt"`, "conf/stock.txt", changed, false},
		{"a file that went", `"{workspaceRoot}/conf/stock.txt"`, "conf/stock.txt", went, false},
		{"a file of the module", `"{workspaceRoot}/e2e/conf/stock.txt"`, "e2e/conf/stock.txt", came, false},
		{"another file", `"{workspaceRoot}/conf/stock.txt"`, "conf/notes.txt", came, true},
		{"a file whose name starts so", `"{workspaceRoot}/conf/stock"`, "conf/stock.txt", came, true},
		{"a file that a list took before", `"{workspaceRoot}/conf/stock.txt"`, "tools/check.sh", changed, true},
		{"a file of a folder", `"{workspaceRoot}/conf"`, "conf/eu/stock.txt", came, false},
		{"a file of a folder with its slash", `"{workspaceRoot}/conf/"`, "conf/eu/stock.txt", came, false},
		{"a file of a pattern", `"{workspaceRoot}/conf/**/*.txt"`, "conf/stock.txt", came, false},
		{"a file of a pattern, further down", `"{workspaceRoot}/conf/**/*.txt"`, "conf/eu/de/stock.txt", went, false},
		{"a file beside a pattern", `"{workspaceRoot}/conf/**/*.txt"`, "conf/eu/stock.md", came, true},
		{"a file below a pattern", `"{workspaceRoot}/conf/*"`, "conf/eu/stock.txt", came, true},
		{"a file of a pattern with other signs", `"{workspaceRoot}/conf/{orders,stock}.txt"`, "conf/stock.txt", came, false},
		{"a file of another folder than such a pattern", `"{workspaceRoot}/conf/{orders,stock}.txt"`, "tools/stock.txt", came, true},
		{"a file that a path leads up to", `"{projectRoot}/../conf/stock.txt"`, "conf/stock.txt", came, false},
		{"a file that a path leads up to from another folder", `"{workspaceRoot}/tools/../conf/stock.txt"`, "conf/stock.txt", came, false},
		{"a file that a path may lead up to", `"{workspaceRoot}/tools/{..,eu}/conf/stock.txt"`, "conf/stock.txt", came, false},
		{"a file of a project", `"{projectRoot}/stock.txt"`, "proto/stock.txt", came, false},
		{"a file of a project that has no file", `"{projectRoot}/stock.txt"`, "apps/shop/stock.txt", came, false},
		{"a file of a project at the root", `"{projectRoot}/stock.txt"`, "stock.txt", came, false},
		{"another file of a project", `"{projectRoot}/stock.txt"`, "apps/shop/notes.txt", came, true},
		{"the file of a project", `"{projectRoot}/project.json"`, "proto/project.json", beforeAfter{protoText, edit(t, protoText, `The contracts.`, `Contracts.`)}, false},
		{"the Go version", `{"runtime": "go version"}`, "conf/stock.txt", came, true},
		{"a variable that a file sets", `{"env": "STOCK"}`, ".env", beforeAfter{"", "STOCK=eu\n"}, false},
		{"a variable that a file sets otherwise", `{"env": "STOCK"}`, "tools/env.sh", beforeAfter{"export STOCK=eu\n", "export STOCK=us\n"}, false},
		{"a variable that a file set", `{"env": "STOCK"}`, "tools/env.sh", beforeAfter{"export STOCK=eu\n", "export AREA=eu\n"}, false},
		{"a variable that a file which went set", `{"env": "STOCK"}`, ".env", beforeAfter{"STOCK=eu\n", ""}, false},
		{"a variable whose name another holds", `{"env": "STOCK"}`, ".env", beforeAfter{"", "STOCKS=1\nOUT_OF_STOCK=1\n"}, true},
		{"a variable that a test file names", `{"env": "STOCK"}`, "libs/shop/env_test.go", beforeAfter{"", "package shop\n\nconst name = \"STOCK\"\n"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			beside := map[string]beforeAfter{c.beside: c.text}
			grown := edit(t, workspaceText, last, strings.TrimSuffix(last, `]`)+`, `+c.input+`]`)
			checkBeside(t, taskTree(), "nx.json", grown, beside, c.grew)
			checkBeside(t, taskTree(), "nx.json", grown, nil, true)
		})
	}

	// The lists of a project file are of its own directory, but where it names
	// another one as the project's.
	const proto = "proto/project.json"
	elsewhere := edit(t, protoText, `"name": "proto",`, `"name": "proto", "root": "conf",`)
	for _, c := range []struct {
		name, text, input, beside string
		grew                      bool
	}{
		{"a file of the workspace", protoText, `"{workspaceRoot}/conf/stock.txt"`, "conf/stock.txt", false},
		{"a file of the project", protoText, `"{projectRoot}/stock.txt"`, "proto/stock.txt", false},
		{"a file of the project's folder", protoText, `"{projectRoot}/"`, "proto/conf/stock.txt", false},
		{"a file of another project", protoText, `"{projectRoot}/stock.txt"`, "apps/shop/stock.txt", true},
		{"a file that a path leads up to", protoText, `"{projectRoot}/../conf/stock.txt"`, "conf/stock.txt", false},
		{"a file of a project that lies elsewhere", elsewhere, `"{projectRoot}/stock.txt"`, "conf/stock.txt", false},
		{"another file than one of such a project", elsewhere, `"{projectRoot}/stock.txt"`, "conf/notes.txt", true},
		{"a variable that nx.json names too", protoText, `{"env": "GOFLAGS"}`, "nx.json", true},
	} {
		t.Run(c.name+", of a project", func(t *testing.T) {
			t.Parallel()
			text := came
			if c.beside == "nx.json" {
				text = beforeAfter{workspaceText, edit(t, workspaceText, `How the tasks`, `Why the tasks`)}
			}
			checkBeside(t, taskTree(proto, c.text), proto, edit(t, c.text, `["checks", `, `["checks", `+c.input+`, `), map[string]beforeAfter{c.beside: text}, c.grew)
		})
	}

	// What a set takes comes to a list with its name.
	checkBeside(t, taskTree(), "nx.json", edit(t, workspaceText, `"^code", "versions"]`, `"^code", "versions", "checks"]`), map[string]beforeAfter{"tools/check.sh": changed}, false)
	// A pattern with "!" that goes gives a list what it left out.
	const code = "package shop\n\nconst "
	for beside, grew := range map[string]bool{"libs/shop/api_gen.go": false, "libs/shop/api.go": true} {
		checkBeside(t, taskTree(), "nx.json", edit(t, workspaceText, `, "!{projectRoot}/**/*_gen.go"`, ``), map[string]beforeAfter{beside: {code + "a = 1\n", code + "a = 2\n"}}, grew)
	}
	// So does a set of the project's own that goes over the one of nx.json.
	own := edit(t, protoText, `"targets"`, `"namedInputs": {"checks": ["versions", "{workspaceRoot}/tools/check.sh", "{projectRoot}/stock.txt"]}, "targets"`)
	for beside, grew := range map[string]bool{"proto/stock.txt": false, "conf/stock.txt": true} {
		checkBeside(t, taskTree(), proto, own, map[string]beforeAfter{beside: came}, grew)
	}
}

// What a landing since the map's commit set, and the change takes back, stands
// in neither of the two trees: the text that the change's base has is asked too.
func TestAVariableThatTheChangeTakesBackRunsEveryTest(t *testing.T) {
	t.Parallel()
	const env = "tools/env.sh"
	before := map[string]map[string]string{"changed": taskTree(env, "export AREA=eu\n"), "brought": taskTree()}
	for landed, grew := range map[string]bool{"export STOCK=eu\n": false, "export AREA=us\n": true} {
		for how, was := range before {
			base, updated := maps.Clone(was), maps.Clone(was)
			base[env] = landed
			updated["nx.json"] = edit(t, workspaceText, `{"env": "GOFLAGS"}`, `{"env": "GOFLAGS"}, {"env": "STOCK"}`)
			m, tests := oneTestMap()
			plan := selectPlan(t, testimpact.Input{
				Config: exampleConfig(t), Map: m, Tests: tests, Source: baseSource{source: source{old: was, updated: updated}, base: base},
				Changes: []testimpact.Change{{Path: "nx.json", Status: 'M'}, {Path: env, Status: 'M'}}, Since: []testimpact.Change{{Path: env, Status: 'M'}},
			})
			if every := plan.Mode == testimpact.ModeFull; every == grew {
				t.Errorf("a landing %s the file with %q, and the change takes it back: mode %q (%q), want every test: %t", how, landed, plan.Mode, plan.Full, !grew)
			}
		}
	}
}

// git lists a submodule as one path, of which no tree has a text, and a link as
// one whose text is the path it leads to. Either may hold a file of a pattern
// that came, and may set a variable that did.
func TestAFolderThatGitListsAsOneFileMayHoldWhatCame(t *testing.T) {
	t.Parallel()
	const submodule = "\x00"
	list := func(input string) string {
		return edit(t, workspaceText, `tools/check.sh"]`, `tools/check.sh", `+input+`]`)
	}
	for _, c := range []struct {
		name, path string
		text       beforeAfter
		// holds is set where the path may hold a file stock.txt of a folder conf.
		holds, sets bool
	}{
		{"a submodule that came", "apps/shop/conf", beforeAfter{"", submodule}, true, true},
		{"a submodule that moved", "apps/shop/conf", beforeAfter{submodule, submodule}, true, true},
		{"a submodule that went", "apps/shop/conf", beforeAfter{submodule, ""}, true, true},
		{"a submodule in the place of a file", "apps/shop/conf", beforeAfter{"a\n", submodule}, true, true},
		{"a file in the place of a submodule", "apps/shop/conf", beforeAfter{submodule, "a\n"}, true, true},
		{"a submodule that holds the folder", "apps/shop", beforeAfter{submodule, submodule}, true, true},
		{"a submodule of another folder", "conf/eu", beforeAfter{submodule, submodule}, true, true},
		{"a link that came", "apps/shop/conf", beforeAfter{"", "../../conf"}, true, true},
		{"a link that leads elsewhere now", "apps/shop/conf", beforeAfter{"../../conf", "../bill/conf"}, true, true},
		{"a link in the place of a file", "apps/shop/conf", beforeAfter{"a\n", "../../conf"}, true, true},
		{"a file", "apps/shop/conf", beforeAfter{"a\n", "b\n"}, false, false},
		{"a file that came", "apps/shop/conf", beforeAfter{"", "a\n"}, false, false},
		{"a file that went", "apps/shop/conf", beforeAfter{"a\n", ""}, false, false},
		{"an empty file", "apps/shop/conf", beforeAfter{"a\n", "\x01"}, false, false},
	} {
		tree := taskTree()
		delete(tree, "e2e/conf/stock.txt")
		for input, grew := range map[string]bool{`"{projectRoot}/conf/stock.txt"`: !c.holds, `{"env": "STOCK"}`: !c.sets, `"{workspaceRoot}/buf.yaml"`: true} {
			changes, src := changedFrom(tree, map[string]beforeAfter{"nx.json": {workspaceText, list(input)}, c.path: c.text})
			for _, at := range []map[string]string{src.old, src.updated} {
				switch at[c.path] {
				case submodule:
					delete(at, c.path)
				case "\x01":
					at[c.path] = ""
				}
			}
			if got := testimpact.OnlyGrew(testimpact.Input{Config: exampleConfig(t), Source: src, Changes: changes}, testimpact.Change{Path: "nx.json", Status: 'M'}); got != grew {
				t.Errorf("%s, and the input %s: only grew = %t, want %t", c.name, input, got, grew)
			}
		}
	}
	// In a working tree git lists a repository that nobody added with a "/"
	// behind its folder.
	changes, src := changedFrom(taskTree(), map[string]beforeAfter{"nx.json": {workspaceText, list(`"{workspaceRoot}/conf/*/eu.txt"`)}, "conf/us/": {"", submodule}})
	delete(src.updated, "conf/us/")
	nx := func(c testimpact.Change) bool { return c.Path == "nx.json" }
	if testimpact.OnlyGrew(testimpact.Input{Config: exampleConfig(t), Source: src, Changes: changes}, changes[slices.IndexFunc(changes, nx)]) {
		t.Error("a repository that nobody added may hold what came, and the inputs only grew")
	}
	// A pattern of all that lies in folders takes what a link among them leads to,
	// though it takes a plain file of another folder too.
	changes, src = changedFrom(taskTree(), map[string]beforeAfter{"nx.json": {workspaceText, list(`"{workspaceRoot}/conf/*/**"`)}, "conf/linked": {"../shared", "../tools"}})
	if testimpact.OnlyGrew(testimpact.Input{Config: exampleConfig(t), Source: src, Changes: changes}, changes[slices.IndexFunc(changes, nx)]) {
		t.Error("a link that leads elsewhere now may hold what came, and the inputs only grew")
	}
}

// A pattern that came to a list has to take a file that git knows: what it
// names otherwise may lie behind a link, in a submodule or where git ignores it,
// and may have changed with the change, which names it by another path.
func TestAPatternThatTakesNoFileOfTheTreeRunsEveryTest(t *testing.T) {
	t.Parallel()
	// beside stands in a folder that holds plain files too.
	const link, beside, file = "shared/linked", "conf/linked", `"{workspaceRoot}/shared/linked`
	for _, c := range []struct {
		name, input string
		// with is the tree's file, and what it holds.
		with, text string
		grew       bool
	}{
		{"a file", file + `"`, link, "a\n", true},
		{"an empty file", file + `"`, link, "", true},
		{"a file that is not there", file + `"`, "shared/notes", "a\n", false},
		{"a link", file + `"`, link, "../conf", false},
		{"a file behind a link", file + `/stock.txt"`, link, "../conf", false},
		{"a pattern of files behind a link", file + `/**/*.txt"`, link, "../conf", false},
		{"a pattern that takes a file elsewhere too", `"{workspaceRoot}/**/stock.txt"`, link, "../conf", true},
		{"one of several files behind a link", `"{workspaceRoot}/conf/{eu,linked}/stock.txt"`, beside, "../shared", false},
		{"a list of texts that takes a file", `"{workspaceRoot}/conf/{notes,linked}"`, beside, "a\n", true},
		{"a list of texts that takes a link alone", `"{workspaceRoot}/conf/{notes,linked}"`, beside, "../shared", false},
		{"a set of signs that takes a file", `"{workspaceRoot}/conf/[a-l]inked"`, beside, "a\n", true},
		{"a set of signs that takes a link alone", `"{workspaceRoot}/conf/[a-l]inked"`, beside, "../shared", false},
		{"a group, which is not read", `"{workspaceRoot}/conf/@(linked|notes)"`, beside, "a\n", false},
		{"a list in another, which is not read", `"{workspaceRoot}/conf/{{eu,notes},linked}"`, beside, "a\n", false},
		{"a list without an end", `"{workspaceRoot}/conf/{linked"`, beside, "a\n", false},
	} {
		grown := edit(t, workspaceText, `"none": []`, `"none": [`+c.input+`]`)
		checkBeside(t, taskTree(c.with, c.text), "nx.json", grown, map[string]beforeAfter{"docs/notes.md": {"a\n", "b\n"}}, c.grew)
	}
	// Beside a link and a plain file, a pattern has to take the plain one, as Nx
	// does: by a last "**" what lies in a folder, and no file of its name. And a
	// path under the root of each project is another input than the same one under
	// the workspace's.
	tree := taskTree(link, "../conf", "shared/notes.md", "a\n", "libs/shop/"+link+"/stock.txt", "a\n")
	for inputs, grew := range map[string]bool{
		`"{workspaceRoot}/shared/**"`: true, `"{workspaceRoot}/shared/"`: true,
		`"{workspaceRoot}/shared/*/**"`: false, `"{workspaceRoot}/shared/*/"`: false, `"{workspaceRoot}/shared/{*/**,linked}"`: false,
		`"{projectRoot}/shared/linked/stock.txt"`: true, `"{projectRoot}/shared/linked/stock.txt", ` + file + `/stock.txt"`: false,
	} {
		t.Run(inputs, func(t *testing.T) {
			grown := edit(t, workspaceText, `tools/check.sh"]`, `tools/check.sh", `+inputs+`]`)
			checkBeside(t, tree, "nx.json", grown, map[string]beforeAfter{"docs/notes.md": {"a\n", "b\n"}}, grew)
		})
	}
	// A file of another project is none of this one's.
	for file, grew := range map[string]bool{"proto/gen.yaml": true, "apps/shop/gen.yaml": false} {
		checkBeside(t, taskTree(file, "a\n"), "proto/project.json", edit(t, protoText, `["checks", `, `["checks", "{projectRoot}/gen.yaml", `), nil, grew)
	}
	// A working tree has what the link leads to in the place of its text.
	workspace := beforeAfter{workspaceText, edit(t, workspaceText, `"none": []`, `"none": [`+file+`"]`)}
	changes, src := changedFrom(taskTree(link, "../conf/stock.txt"), map[string]beforeAfter{"nx.json": workspace})
	src.updated[link] = "a\n"
	if testimpact.OnlyGrew(testimpact.Input{Config: exampleConfig(t), Source: src, Changes: changes}, changes[0]) {
		t.Error("a link of which the working tree has another text is taken for a file")
	}
	// The same of files that a list left out, and takes now.
	left := edit(t, workspaceText, `"!{projectRoot}/**/*_gen.go"`, `"!{projectRoot}/vendor/**/*"`)
	for file, grew := range map[string]bool{"libs/shop/vendor/a.go": true, "libs/shop/a.go": false} {
		checkBeside(t, taskTree("nx.json", left, file, "package a\n"), "nx.json", edit(t, left, `, "!{projectRoot}/vendor/**/*"`, ``), nil, grew)
	}
}

// A generator may write into its code what a file of the task runner says, its
// comments and its inputs too. Where a target that leaves files (outputs) has
// the changed file by its own name among its inputs, every test runs.
func TestATaskFileThatAGeneratorNamesRunsEveryTest(t *testing.T) {
	t.Parallel()
	const nx, proto, tools = "nx.json", "proto/project.json", "tools/project.json"
	// gen is a project file with one target, which has the inputs given and
	// leaves files.
	gen := func(inputs string) string {
		return `{"targets": {"gen": {"inputs": [` + inputs + `], "outputs": ["{projectRoot}/gen"]}}}`
	}
	for _, c := range []struct {
		// name says how the file of the project tools, with the text given,
		// or an edit of the changed file names the changed file.
		name, file, text string
		edits            []string
		grew             bool
	}{
		{"by its path", nx, gen(`"{workspaceRoot}/nx.json"`), nil, false},
		{"by its path among others", nx, gen(`"checks", "{projectRoot}/**/*", "{workspaceRoot}/nx.json", {"env": "CC"}`), nil, false},
		{"in any folder", nx, gen(`"{workspaceRoot}/**/nx.json"`), nil, false},
		{"by a path that leads up", nx, gen(`"{projectRoot}/../nx.json"`), nil, false},
		{"by a list of names", nx, gen(`"{workspaceRoot}/{nx,package}.json"`), nil, false},
		{"by some of its keys", nx, gen(`{"json": "{workspaceRoot}/nx.json", "fields": ["namedInputs"]}`), nil, false},
		{"by a set of its own", nx, `{"namedInputs": {"runner": ["{workspaceRoot}/nx.json"]}, ` + strings.TrimPrefix(gen(`"runner"`), "{"), nil, false},
		{"by a set of the workspace", nx, gen(`"none"`), []string{`"none": []`, `"none": ["{workspaceRoot}/nx.json"]`}, false},
		{"by a set of the dependencies", nx, gen(`"^none"`), []string{`"none": []`, `"none": ["{workspaceRoot}/nx.json"]`}, false},
		{"by a set that it does not take", nx, gen(`"code"`), []string{`"none": []`, `"none": ["{workspaceRoot}/nx.json"]`}, true},
		{"by a default with outputs", nx, `{}`, []string{`"inputs": ["checks", `, `"inputs": ["{workspaceRoot}/nx.json", "checks", `}, false},
		{"by no input of a default with outputs", nx, `{"targets": {"codegen": {}}}`, nil, true},
		{"by a default without outputs", nx, `{}`, []string{`"^code", "versions"]`, `"^code", "versions", "{workspaceRoot}/nx.json"]`}, true},
		{"by a default, with outputs of its own", nx, `{"targets": {"test": {"outputs": ["{projectRoot}/cover"]}}}`, []string{`"^code", "versions"]`, `"^code", "versions", "{workspaceRoot}/nx.json"]`}, false},
		{"by the default of an executor without outputs, beside one with them", nx, `{}`, []string{`"test": {`, `"nx:run-commands": {`, `"^code", "versions"]`, `"^code", "versions", "{workspaceRoot}/nx.json"]`}, true},
		{"by the default of an executor that leaves none, beside one with outputs, in a project without a target", nx, `{"name": "tools"}`, []string{`"test": {`, `"nx:noop": {"outputs": [], `, `"codegen": {`, `"nx:run-commands": {`, `"^code", "versions"]`, `"^code", "versions", "{workspaceRoot}/nx.json"]`}, true},
		{"by a default that is not its", nx, `{"targets": {"gen": {"outputs": ["{projectRoot}/gen"]}}}`, []string{`"^code", "versions"]`, `"^code", "versions", "{workspaceRoot}/nx.json"]`}, true},
		{"with the outputs of a default", nx, `{"targets": {"codegen": {"inputs": ["{workspaceRoot}/nx.json"]}}}`, nil, false},
		{"with the outputs of its executor's default", nx, `{"targets": {"gen": {"executor": "nx:run-commands", "inputs": ["{workspaceRoot}/nx.json"]}}}`, []string{`"codegen": {`, `"nx:run-commands": {`}, false},
		{"with outputs of another executor's default", nx, `{"targets": {"gen": {"executor": "nx:noop", "inputs": ["{workspaceRoot}/nx.json"]}}}`, []string{`"codegen": {`, `"nx:run-commands": {`}, true},
		{"by a target without outputs", nx, `{"targets": {"gen": {"inputs": ["{workspaceRoot}/nx.json"]}}}`, nil, true},
		{"by a target that says it leaves none", nx, `{"targets": {"codegen": {"inputs": ["{workspaceRoot}/nx.json"], "outputs": [ ]}}}`, nil, true},
		{"beside a target that leaves files", nx, `{"targets": {"test": {"inputs": ["{workspaceRoot}/nx.json"]}, "gen": {"outputs": ["{projectRoot}/gen"]}}}`, nil, true},
		{"beside such a target whose name holds a colon", nx, `{"targets": {"gen": {"inputs": ["{workspaceRoot}/nx.json"]}, "gen:js": {"outputs": ["{projectRoot}/gen"]}}}`, nil, true},
		{"as one that it leaves out", nx, gen(`"{workspaceRoot}/*", "!{workspaceRoot}/nx.json"`), nil, true},
		{"by a pattern of its folder", nx, gen(`"{workspaceRoot}/*"`), nil, true},
		{"by the path of another", nx, gen(`"{projectRoot}/nx.json"`), nil, true},
		{"by its path", proto, gen(`"{workspaceRoot}/proto/project.json"`), nil, false},
		{"with each project's", proto, gen(`"{workspaceRoot}/**/project.json"`), nil, false},
		{"with those of another folder", proto, gen(`"{workspaceRoot}/apps/*/project.json"`), nil, true},
		{"by a set of its own, for its own file", proto, `{"namedInputs": {"own": ["{projectRoot}/project.json"]}, ` + strings.TrimPrefix(gen(`"own"`), "{"), nil, true},
		{"by a set of the dependencies, which it has too", proto, `{"namedInputs": {"own": ["{projectRoot}/project.json"]}, ` + strings.TrimPrefix(gen(`"^own"`), "{"), nil, true},
		{"by a set that a dependency alone has", proto, gen(`"^own"`), []string{`"targets"`, `"namedInputs": {"own": ["{projectRoot}/project.json"]}, "targets"`}, false},
		{"by a set that a dependency has over that of the workspace", proto, gen(`"^none"`), []string{`"targets"`, `"namedInputs": {"none": ["{projectRoot}/project.json"]}, "targets"`}, false},
		{"by the files of its dependencies", proto, gen(`"^{projectRoot}/project.json"`), nil, false},
		{"by a file of the workspace, for its dependencies", nx, gen(`"^{workspaceRoot}/nx.json"`), nil, false},
		{"by another file of its dependencies", proto, gen(`"^{projectRoot}/package.json"`), nil, true},
		{"by the path of its own", proto, gen(`"{projectRoot}/project.json"`), nil, true},
		{"by the path of its own, which it says lies elsewhere", proto, `{"root": "proto", ` + strings.TrimPrefix(gen(`"{projectRoot}/project.json"`), "{"), nil, false},
		{"with the project's own generator", proto, `{}`, []string{`["checks", `, `["checks", "{projectRoot}/project.json", `}, false},
		{"with the project's own lint", proto, `{}`, []string{`["quiet", `, `["quiet", "{workspaceRoot}/proto/project.json", `}, true},
		{"by a list that is not read", proto, gen(`{"input": "none"}`), nil, false},
	} {
		t.Run(c.file+" "+c.name, func(t *testing.T) {
			t.Parallel()
			tree := taskTree(tools, c.text)
			tree[c.file] = edit(t, tree[c.file], c.edits...)
			comment := map[string][]string{nx: {`How the tasks`, `Why the tasks`}, proto: {`The contracts.`, `Contracts.`}}[c.file]
			checkBeside(t, tree, c.file, edit(t, tree[c.file], comment...), nil, c.grew)
			// Nor is it asked of a project in test data.
			tree["tools/testdata/project.json"] = tree[tools]
			delete(tree, tools)
			if c.edits == nil {
				checkBeside(t, tree, c.file, edit(t, tree[c.file], comment...), nil, true)
			}
		})
	}
	// So does a default that no project file has a target for: a project may be
	// without a file.
	byDefault := edit(t, workspaceText, `"inputs": ["checks", `, `"inputs": ["{workspaceRoot}/proto/project.json", "checks", `)
	checkBeside(t, taskTree(nx, byDefault), proto, edit(t, protoText, `The contracts.`, `Contracts.`), nil, false)
	// A change that takes the name out of the list, or the project away, leaves
	// what the generator reads as it is.
	named, comment := gen(`"checks", "{workspaceRoot}/nx.json"`), edit(t, workspaceText, `How the tasks`, `Why the tasks`)
	for _, text := range []string{gen(`"checks"`), `{"name": "tools"}`, ""} {
		checkBeside(t, taskTree(tools, named), nx, comment, map[string]beforeAfter{tools: {named, text}}, false)
	}
	// So does one after which a text can be read: what it said before is not known.
	for at, grew := range map[string]bool{"tools/package.json": false, "tools/testdata/package.json": true} {
		checkBeside(t, taskTree(), nx, comment, map[string]beforeAfter{at: {`{"nx": ` + named + `}`, `{"name": "tools"}`}}, grew)
	}
	checkBeside(t, taskTree(tools, "// Tools.\n"+named), nx, comment, map[string]beforeAfter{tools: {"// Tools.\n" + named, gen(`"checks"`)}}, false)
	checkBeside(t, taskTree(), nx, comment, map[string]beforeAfter{tools: {"", gen(`"checks"`)}}, true)
	// And one that takes back the name which a landing gave the list: the text that
	// the change's base has is asked too.
	took := []testimpact.Change{{Path: nx, Status: 'M'}, {Path: tools, Status: 'M'}}
	for landed, grew := range map[string]bool{named: false, gen(`"checks", "code"`): true} {
		src := baseSource{source: source{old: taskTree(tools, gen(`"checks"`)), updated: taskTree(tools, gen(`"checks"`), nx, comment)}, base: taskTree(tools, landed)}
		if got := testimpact.OnlyGrew(testimpact.Input{Config: exampleConfig(t), Source: src, Changes: took, Since: took[1:]}, took[0]); got != grew {
			t.Errorf("a landing gave the generator %s, and the change takes it back: only grew = %t, want %t", landed, got, grew)
		}
	}
	// An input that comes with the change counts as well.
	checkBeside(t, taskTree(), nx, edit(t, workspaceText, `tools/check.sh"]`, `tools/check.sh", "{workspaceRoot}/nx.json"]`), nil, false)
	checkBeside(t, taskTree(), proto, edit(t, protoText, `["checks", `, `["checks", "{projectRoot}/project.json", `), nil, false)
}

// Nx asks the patterns of a list that are under one root as one set of globs.
// A "!" further in than the first character leaves files out for the others of
// the list too. One before a group at the workspace's root, or at that of a
// project there, is the group's: a list with "!{workspaceRoot}/(a|b)/**" takes
// every other folder. And Nx before 24 drops a pattern with a group whose first
// part ends in "?", "+" or "@": a list of that one alone takes every file. So no
// list with such a pattern is compared, whether it came, went or stayed.
//
// Each row was asked of Nx's own planner (HashPlanInspector), of 24.0.6 and,
// for the last three, of 22.7.1. Where Nx 24.0.6 then ran the target again, it
// took its old result for a change of a file that had been left out.
func TestAPatternThatDoesOtherwiseThanItsFirstCharacterSaysRunsEveryTest(t *testing.T) {
	t.Parallel()
	const quiet = `"quiet": ["!{projectRoot}/docs/**/*"]`
	list := func(entries ...string) string {
		return edit(t, workspaceText, quiet, `"quiet": ["`+strings.Join(entries, `", "`)+`"]`)
	}
	for _, c := range []struct {
		name string
		// The list was took before the change, and is after it: it takes less.
		was, is []string
	}{
		{"a folder left out further in", []string{"{projectRoot}/src/**/*"}, []string{"{projectRoot}/src/**/*", "{projectRoot}/src/!(vendor)/**/*"}},
		{"a file name left out further in", []string{"{projectRoot}/**/*"}, []string{"{projectRoot}/**/*", "{projectRoot}/**/!(README).md"}},
		{"names that start so left out", []string{"{projectRoot}/**/*"}, []string{"{projectRoot}/**/*", "{projectRoot}/!(vendor)*/**"}},
		{"a file left out behind a line end", []string{"{projectRoot}/**/*"}, []string{"{projectRoot}/**/*", `{projectRoot}/a\n/!(b)`}},
		{"all but one left out", []string{"{projectRoot}/*"}, []string{"{projectRoot}/*", "!{projectRoot}/!(a)"}},
		{"a folder of the workspace left out", []string{"{workspaceRoot}/**/*"}, []string{"{workspaceRoot}/**/*", "{workspaceRoot}/!(vendor)/**/*"}},
		{"a file left out behind the root", []string{"{workspaceRoot}/*"}, []string{"{workspaceRoot}/*", "{workspaceRoot}/!a"}},
		{"one of several left out", []string{"{workspaceRoot}/*"}, []string{"{workspaceRoot}/*", "{workspaceRoot}/{b,!a}"}},
		{"the first pattern beside such a file", []string{"{workspaceRoot}/!a"}, []string{"{workspaceRoot}/!a", "{workspaceRoot}/b"}},
		{"a group that takes every other folder goes", []string{"{workspaceRoot}/b", "!{workspaceRoot}/(a|b)/**"}, []string{"{workspaceRoot}/b"}},
		{"the same of a project at the root", []string{"{projectRoot}/b", "!{projectRoot}/(a|b)/**"}, []string{"{projectRoot}/b"}},
		{"the same with both roots", []string{"{workspaceRoot}/b", "!{workspaceRoot}/{projectRoot}/(a|b)/**"}, []string{"{workspaceRoot}/b"}},
		{"the first pattern beside one that is dropped", []string{"{workspaceRoot}/c+/(a|b)"}, []string{"{workspaceRoot}/c+/(a|b)", "{workspaceRoot}/b"}},
		{"the same with another sign", []string{"{workspaceRoot}/c@/(a|b)"}, []string{"{workspaceRoot}/c@/(a|b)", "{workspaceRoot}/b"}},
		{"the same with one of a single part", []string{"{workspaceRoot}/(a|b)?"}, []string{"{workspaceRoot}/(a|b)?", "{workspaceRoot}/c"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			checkTaskPlan(t, exampleConfig(t), "nx.json", source{old: taskTree("nx.json", list(c.was...)), updated: taskTree("nx.json", list(c.is...))}, false)
			// Beside such a pattern another list does not pass either.
			grown := func(text string) string {
				return edit(t, text, `"none": []`, `"none": ["{workspaceRoot}/go.sum"]`)
			}
			for _, both := range [][]string{c.was, c.is} {
				if strings.ContainsAny(strings.Join(both, ""), "!+?@") {
					checkTaskPlan(t, exampleConfig(t), "nx.json", source{old: taskTree("nx.json", list(both...)), updated: taskTree("nx.json", grown(list(both...)))}, false)
				}
			}
		})
	}
	// What Nx leaves out of a build by itself is read as it looks, and so are
	// the other signs.
	const config = "libs/shop/jest.config.js"
	build := []string{"{projectRoot}/**/*", "!{projectRoot}/**/?(*.)+(spec|test).[jt]s?(x)?(.snap)", "!{projectRoot}/{jest,test}.config.[jt]s"}
	checkTaskPlan(t, exampleConfig(t), "nx.json", source{old: taskTree("nx.json", list(build...)), updated: taskTree("nx.json", list(append(build, "{workspaceRoot}/tools/*.{[jt]s,sh}")...))}, true)
	checkTaskPlan(t, exampleConfig(t), "nx.json", source{old: taskTree("nx.json", list(build...), config, ""), updated: taskTree("nx.json", list(build[:2]...), config, "")}, true)
}

// What Nx 24.0.6 takes of nxFiles by a pattern under the workspace's root, or
// under a project's, as its own planner says (HashPlanInspector). By those of
// takenAlike the rule finds the same. Those of takenOrMore have other signs
// than "*" and "?", or are not written as a path is: the rule finds at least
// what Nx takes.
var (
	nxFiles    = []string{"a.txt", "conf/a.txt", "conf/b.md", "conf/.env.txt", "conf/eu/a.txt", "conf/eu/de/a.txt", "config/a.txt"}
	takenAlike = map[string]string{
		"conf/a.txt":     "conf/a.txt",
		"conf":           "conf/a.txt conf/b.md conf/.env.txt conf/eu/a.txt conf/eu/de/a.txt",
		"conf/":          "conf/a.txt conf/b.md conf/.env.txt conf/eu/a.txt conf/eu/de/a.txt",
		"conf/*":         "conf/a.txt conf/b.md conf/.env.txt",
		"conf/*.txt":     "conf/a.txt conf/.env.txt",
		"conf/?.txt":     "conf/a.txt",
		"conf/**":        "conf/a.txt conf/b.md conf/.env.txt conf/eu/a.txt conf/eu/de/a.txt",
		"conf/**/*":      "conf/a.txt conf/b.md conf/.env.txt conf/eu/a.txt conf/eu/de/a.txt",
		"conf/**/*.txt":  "conf/a.txt conf/.env.txt conf/eu/a.txt conf/eu/de/a.txt",
		"conf/**.txt":    "conf/a.txt conf/.env.txt",
		"conf**/a.txt":   "conf/a.txt config/a.txt",
		"**":             "a.txt conf/a.txt conf/b.md conf/.env.txt conf/eu/a.txt conf/eu/de/a.txt config/a.txt",
		"**/a.txt":       "a.txt conf/a.txt conf/eu/a.txt conf/eu/de/a.txt config/a.txt",
		"**/conf/**":     "conf/a.txt conf/b.md conf/.env.txt conf/eu/a.txt conf/eu/de/a.txt",
		"**/**/a.txt":    "a.txt conf/a.txt conf/eu/a.txt conf/eu/de/a.txt config/a.txt",
		"**/eu/**/a.txt": "conf/eu/a.txt conf/eu/de/a.txt",
		"*":              "a.txt",
		"*/a.txt":        "conf/a.txt config/a.txt",
		"*/*/a.txt":      "conf/eu/a.txt",
		"***/a.txt":      "conf/a.txt config/a.txt",
	}
	takenOrMore = map[string]string{
		"con?/a.txt":             "conf/a.txt",
		"conf/*/":                "conf/eu/a.txt conf/eu/de/a.txt",
		"conf/*/**":              "conf/eu/a.txt conf/eu/de/a.txt",
		"conf/a.txt/":            "",
		"conf/./a.txt":           "",
		"conf//a.txt":            "",
		"./a.txt":                "",
		"conf/../a.txt":          "",
		"conf/eu/../a.txt":       "",
		"":                       "",
		"conf/{a,b}.txt":         "conf/a.txt",
		"{conf,config}/a.txt":    "conf/a.txt config/a.txt",
		"{conf/eu,config}/a.txt": "conf/eu/a.txt config/a.txt",
		"{a.txt,conf/b.md}":      "a.txt conf/b.md",
		"conf/[ab].txt":          "conf/a.txt",
		"conf/[^a].md":           "conf/b.md",
		"conf/[]a].txt":          "conf/a.txt",
		"conf/[a-].txt":          "conf/a.txt",
		"[bc]onf/a.txt":          "conf/a.txt",
		"conf/@(a|b).txt":        "conf/a.txt",
		"conf/?(a|b).txt":        "conf/a.txt",
		"conf/+(a|b).txt":        "conf/a.txt",
		"conf/*(a|b).txt":        "conf/a.txt",
		"conf/a?(b).txt":         "conf/a.txt",
		"conf/a*(b).txt":         "",
		"conf/a+(.txt)":          "conf/a.txt",
		"conf/*.(txt|md)":        "conf/a.txt conf/b.md conf/.env.txt",
		"conf/(a).txt":           "conf/a.txt",
		"conf/a.(txt)":           "conf/a.txt",
		"@(conf|config)/a.txt":   "conf/a.txt config/a.txt",
		"+(conf)/a.txt":          "conf/a.txt",
		"(conf)/**":              "conf/a.txt conf/b.md conf/.env.txt conf/eu/a.txt conf/eu/de/a.txt",
		`conf/\a.txt`:            "conf/a.txt",
		`con\f/a.txt`:            "conf/a.txt",
	}
)

// No file of the change that Nx takes by a pattern which came to a list is
// missed.
func TestAFileOfAPatternThatCameIsFoundWhereNxTakesIt(t *testing.T) {
	t.Parallel()
	for more, patterns := range map[bool]map[string]string{false: takenAlike, true: takenOrMore} {
		for pattern, taken := range patterns {
			for _, file := range nxFiles {
				takes := slices.Contains(strings.Fields(taken), file)
				for _, c := range []struct{ input, project, file string }{
					{"{workspaceRoot}/" + pattern, "nx.json", file},
					{"{projectRoot}/" + pattern, "nx.json", "proto/" + file},
					{"{projectRoot}/" + pattern, "proto/project.json", "proto/" + file},
				} {
					// A project of nx.json lies in any folder, also in one below.
					below := c.project == "nx.json" && c.input[1] == 'p'
					if finds := testimpact.Covers(c.input, c.project, c.file); takes && !finds || finds && !takes && !more && !below {
						t.Errorf("%s of %s takes %s: %t, and the rule finds it: %t", c.input, c.project, c.file, takes, finds)
					}
				}
			}
		}
	}
}

// What a list of nx.json takes is asked for every project of the tree: its
// own set stands over the one of the same name, and its lists may name sets
// that only together take less.
func TestInputsOfTheWorkspaceAreReadAsEachProjectHasThem(t *testing.T) {
	t.Parallel()
	const (
		file     = "libs/orders/project.json"
		pkg      = "libs/orders/package.json"
		checks   = `"checks": ["{workspaceRoot}/go.work", `
		ownSet   = `{"name": "orders", "namedInputs": {"versions": ["{projectRoot}/go.mod"]}}`
		anOption = `{"name": "orders", "targets": {"build": {"options": {"race": true}}}}`
	)
	named := edit(t, workspaceText, checks, `"checks": ["versions", `)
	first := edit(t, workspaceText, `"none": []`, `"none": ["{projectRoot}/go.mod"]`)
	listed := func(old, updated map[string]string) testimpact.Source { return source{old: old, updated: updated} }
	for _, c := range []struct {
		name    string
		src     testimpact.Source
		updated bool
	}{
		{"no set of its own", listed(taskTree(), taskTree("nx.json", named, file, `{"name": "orders"}`)), true},
		{"a set of its own that takes less", listed(taskTree(), taskTree("nx.json", named, file, ownSet)), false},
		{"a set of its own that takes as much", listed(taskTree(), taskTree("nx.json", named, file, edit(t, ownSet, `{projectRoot}/go.mod`, `{workspaceRoot}/go.work`))), true},
		{"such a set in test data", listed(taskTree(), taskTree("nx.json", named, "libs/orders/testdata/project.json", ownSet)), true},
		{"such a set of a package.json", listed(taskTree(), taskTree("nx.json", named, pkg, `{"nx": `+ownSet+`}`)), false},
		{"targets of a package.json", listed(taskTree(), taskTree("nx.json", named, pkg, `{"nx": {"targets": {"test": {}}}}`)), false},
		{"a package.json that does not parse", listed(taskTree(), taskTree("nx.json", named, pkg, `{"nx": {},}`)), false},
		{"a package.json without either", listed(taskTree(), taskTree("nx.json", named, pkg, `{"namedInputs": {"versions": []}, "nx": {"tags": ["a"]}}`)), true},
		{"such a package.json in test data", listed(taskTree(), taskTree("nx.json", named, "libs/orders/testdata/package.json", `{"nx": `+ownSet+`}`)), true},
		{"a list that only leaves files out", listed(taskTree(), taskTree("nx.json", first)), false},
		{"no list that only leaves files out", listed(taskTree(), taskTree("nx.json", first, "proto/project.json", edit(t, protoText, `"quiet", `, ``))), true},
		{"an option it changed too", listed(taskTree(file, edit(t, anOption, `true`, `false`)), taskTree("nx.json", named, file, anOption)), true},
		{"a file that does not parse", listed(taskTree(), taskTree("nx.json", named, file, `{"name": "orders",}`)), false},
		{"sets that are null", listed(taskTree(), taskTree("nx.json", named, file, `{"name": "orders", "namedInputs": null}`)), false},
		{"a tree that cannot be listed", unlistedSource{source{old: taskTree(), updated: taskTree("nx.json", named)}}, false},
		{"a source that lists no files", struct{ testimpact.Source }{listed(taskTree(), taskTree("nx.json", named))}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			checkTaskPlan(t, exampleConfig(t), "nx.json", c.src, c.updated)
		})
	}
}

// Where package.json is the project's file (nx.projectFile), its own sets and
// targets, which it holds under "nx", are read no more than beside another one.
func TestAPackageJSONThatIsTheProjectFileMayHoldSetsOfItsOwn(t *testing.T) {
	t.Parallel()
	const file = "libs/orders/package.json"
	named := edit(t, workspaceText, `"checks": ["{workspaceRoot}/go.work", `, `"checks": ["versions", `)
	for text, grew := range map[string]bool{
		`{"name": "orders"}`:                                              true,
		`{"name": "orders", "nx": {"tags": ["go"]}}`:                      true,
		`{"name": "orders", "nx": {"targets": {}}}`:                       false,
		`{"nx": {"namedInputs": {"versions": ["{projectRoot}/go.mod"]}}}`: false,
	} {
		cfg := exampleConfig(t)
		cfg.Nx.ProjectFile = "package.json"
		checkTaskPlan(t, cfg, "nx.json", source{old: taskTree(file, text), updated: taskTree(file, text, "nx.json", named)}, grew)
	}
}

// A workspace whose plugin finds the projects by themselves, as the one of
// docs/nx.md, holds no project file: the lists are those of nx.json alone, and
// any folder may be a project's.
func TestAWorkspaceWithoutAProjectFileIsReadByItsNxJSON(t *testing.T) {
	t.Parallel()
	guide, err := os.ReadFile("docs/nx.md")
	if err != nil {
		t.Fatal(err)
	}
	_, after, _ := strings.Cut(string(guide), "And this `nx.json`:\n\n```json\n")
	text, _, found := strings.Cut(after, "```\n")
	if !found {
		t.Fatal("docs/nx.md shows no nx.json")
	}
	const (
		sum    = `"{workspaceRoot}/go.work.sum", `
		noDocs = `, "!{projectRoot}/**/*.md"`
		readme = "libs/payments/README.md"
	)
	more := edit(t, text, sum, sum+`"{workspaceRoot}/tools/go.mod", `)
	for _, c := range []struct {
		name, is, beside string
		grew             bool
	}{
		{"a file more", more, readme, true},
		{"a file more, which the change brings", edit(t, more, `tools/go.mod`, `tools/notes.txt`), "tools/notes.txt", false},
		{"the documents of each project", edit(t, text, noDocs, ``), "db/migrations/1.sql", true},
		{"the documents of each project, and one of them", edit(t, text, noDocs, ``), readme, false},
		{"a file fewer", edit(t, text, sum, ``), readme, false},
	} {
		tree := map[string]string{
			"go.work": "go 1.27\n", "package.json": "{}\n", "libs/payments/go.mod": "module example.com/shop/libs/payments\n",
			"tools/go.mod": "module example.com/shop/tools\n", "db/README.md": "The schema.\n",
		}
		changes, src := changedFrom(tree, map[string]beforeAfter{"nx.json": {text, c.is}, c.beside: {"", "a\n"}})
		m, tests := oneTestMap()
		plan := selectPlan(t, testimpact.Input{Config: exampleConfig(t), Map: m, Tests: tests, Source: src, Changes: changes})
		if every := plan.Mode == testimpact.ModeFull; every == c.grew {
			t.Errorf("%s: mode %q (%q), want every test: %t", c.name, plan.Mode, plan.Full, !c.grew)
		}
	}
}

// A rule of every test names a project file for a target that every other one
// runs first, as a generator. Only comments and inputs that grew pass it: the
// inputs of its test and its lint count too.
func TestAProjectFileUnderFullRunPassesWithInputsThatOnlyGrew(t *testing.T) {
	t.Parallel()
	const file = "proto/project.json"
	for _, c := range []struct {
		name  string
		edits []string
		// same is set where the lists take the same as before.
		same bool
	}{
		{"a comment", []string{`The contracts.`, `The contracts of every service.`}, true},
		{"a comment of a target", []string{`"options"`, `"//": "Run by hand too.", "options"`}, true},
		{"a file more of the generator", []string{`"{projectRoot}/**/*.proto"`, `"{projectRoot}/**/*.proto", "{workspaceRoot}/buf.yaml"`}, false},
		{"a set more", []string{`["checks", `, `["checks", "versions", `}, false},
		{"a set in the place of a smaller one", []string{`["checks", `, `["versions", "{workspaceRoot}/tools/check.sh", `}, false},
		{"what a set takes in its place", []string{`["checks", `, `["{workspaceRoot}/go.work", "{workspaceRoot}/tools/check.sh", `}, true},
		{"a set of its own that takes more", []string{`"targets"`, `"namedInputs": {"checks": ["versions", "{workspaceRoot}/tools/check.sh"]}, "targets"`}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			grown := taskTree(file, edit(t, protoText, c.edits...))
			checkTaskPlan(t, exampleConfig(t), file, source{old: taskTree(), updated: grown}, true)
			checkTaskPlan(t, exampleConfig(t), file, source{old: grown, updated: taskTree()}, c.same)
		})
	}
	others := projectChanges(t)
	// These two only grew.
	delete(others, "an input more of a target with outputs")
	delete(others, "an input more of the build")
	others["an input fewer of the tests"] = edit(t, projectText, `["source", "{workspaceRoot}/schemas/a.json"]`, `["source"]`)
	others["the first inputs of the lint"] = edit(t, projectText, `"lint": {}`, `"lint": {"inputs": ["source"]}`)
	for name, updated := range others {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkTaskPlan(t, exampleConfig(t), file, source{old: taskTree(file, projectText), updated: taskTree(file, updated)}, false)
		})
	}
	// What a package.json gives a project is not read, and it may give the
	// project of another one a target that has this file among its inputs.
	const lists = `{"nx": {"targets": {"gen": {"inputs": ["{workspaceRoot}/proto/project.json"]}}}}`
	more := edit(t, protoText, `["checks", `, `["checks", "versions", `)
	for at, grew := range map[string]bool{"proto/package.json": false, "libs/orders/package.json": false, "libs/orders/testdata/package.json": true} {
		checkTaskPlan(t, exampleConfig(t), file, source{old: taskTree(at, lists), updated: taskTree(at, lists, file, more)}, grew)
	}
	unlisted := unlistedSource{source{old: taskTree(), updated: taskTree(file, more)}}
	checkTaskPlan(t, exampleConfig(t), file, unlisted, false)
	checkTaskPlan(t, exampleConfig(t), file, struct{ testimpact.Source }{unlisted.source}, false)
	// Where a set of its own goes, the workspace's of that name counts again.
	less := edit(t, protoText, `"targets"`, `"namedInputs": {"checks": ["{workspaceRoot}/tools/check.sh"]}, "targets"`)
	checkTaskPlan(t, exampleConfig(t), file, source{old: taskTree(file, less), updated: taskTree()}, true)
	for name, updated := range map[string]string{
		"a file more of the generator, and another command":      edit(t, protoText, `"{projectRoot}/**/*.proto"`, `"{projectRoot}/**/*.proto", "{workspaceRoot}/buf.yaml"`, `tools/codegen.sh`, `tools/gen.sh`),
		"a set of its own that came":                             edit(t, protoText, `"targets"`, `"namedInputs": {"contracts": []}, "targets"`),
		"a set of its own that takes less, over the workspace's": less,
		"the first pattern beside files a set leaves out":        edit(t, protoText, `["quiet", "none"]`, `["quiet", "none", "{projectRoot}/go.mod"]`),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkTaskPlan(t, exampleConfig(t), file, source{old: taskTree(), updated: taskTree(file, updated)}, false)
		})
	}
}

// A file that came or went has no other version to say that its inputs only
// grew, and without a task runner in the config nx.json is a file as any.
func TestATaskFileThatCannotBeComparedRunsEveryTest(t *testing.T) {
	t.Parallel()
	for _, file := range []string{"nx.json", "proto/project.json"} {
		without, nothing := taskTree(), map[string]string{"nx.json": "{}"}
		delete(without, file)
		delete(nothing, file)
		commented := taskTree(file, edit(t, taskTree()[file], `"//": "`, `"//": "Still. `))
		for _, c := range []struct {
			name   string
			status byte
			src    testimpact.Source
		}{
			{"came", 'A', source{old: without, updated: taskTree()}},
			{"went", 'D', source{old: taskTree(), updated: without}},
			{"came, in a source that holds an older one", 'A', source{old: taskTree(), updated: commented}},
			{"is not in the older tree", 'M', source{old: without, updated: taskTree()}},
			{"is not in the tree", 'M', source{old: taskTree(), updated: without}},
			{"is not in the tree, and said nothing", 'M', source{old: map[string]string{"nx.json": "{}", file: "{}"}, updated: nothing}},
		} {
			if plan := projectPlan(t, exampleConfig(t), file, "e2e", c.src, c.status); plan.Mode != testimpact.ModeFull {
				t.Errorf("%s %s: mode %q, want every test", file, c.name, plan.Mode)
			}
		}
		src := source{old: taskTree(), updated: commented}
		if plan := projectPlan(t, exampleConfig(t), file, "e2e", src, 'M'); plan.Mode != testimpact.ModePicked {
			t.Errorf("%s with another comment: mode %q (%q), want %q", file, plan.Mode, plan.Full, testimpact.ModePicked)
		}
		cfg := exampleConfig(t)
		cfg.Nx = nil
		if plan := projectPlan(t, cfg, file, "e2e", src, 'M'); plan.Mode != testimpact.ModeFull {
			t.Errorf("%s with another comment, and no task runner in the config: mode %q, want every test", file, plan.Mode)
		}
	}
	// A project file in test data is none of the workspace's, and package.json
	// is no file of the task runner.
	const data = "proto/testdata/project.json"
	cfg := exampleConfig(t)
	cfg.FullRun = append(cfg.FullRun, testimpact.Rule{Pattern: data, Why: "every test reads it"})
	for _, file := range []string{data, "package.json"} {
		checkTaskPlan(t, cfg, file, source{old: taskTree(file, protoText), updated: taskTree(file, edit(t, protoText, `The contracts.`, `Contracts.`))}, false)
	}
}

// Where a landing changed the file too, or nx.json beside a project file, the
// change is judged from its base as well as from the map's commit: what a
// landing gave a list, no change takes back unseen.
func TestInputsALandingChangedTooAreComparedWithBoth(t *testing.T) {
	t.Parallel()
	const nx, proto = "nx.json", "proto/project.json"
	// trees are the two files at one commit.
	type trees struct{ nx, proto string }
	was := trees{workspaceText, protoText}
	workspace := func(edits ...string) trees { return trees{edit(t, workspaceText, edits...), protoText} }
	project := func(nx trees, edits ...string) trees { return trees{nx.nx, edit(t, protoText, edits...)} }
	const last, comment = `"{workspaceRoot}/tools/check.sh"]`, `How the tasks`
	more := []string{last, `"{workspaceRoot}/tools/lib.sh", ` + last}
	option := []string{`"-short"`, `"-v"`}
	generator := []string{`tools/codegen.sh`, `tools/gen.sh`}
	and := func(edits []string, more ...string) []string { return append(slices.Clone(edits), more...) }
	for _, c := range []struct {
		name string
		// file is the one the change touches, landed the one a landing did.
		file, landed       string
		old, base, updated trees
		grew               bool
	}{
		{"a file more landed, and the change adds another", nx, nx, was, workspace(more...), workspace(and(more, last, `"{workspaceRoot}/tools/run.sh", `+last)...), true},
		{"a file more landed, and the change adds a comment", nx, nx, was, workspace(more...), workspace(and(more, comment, `Why the tasks`)...), true},
		{"a file more landed, and the change takes it back", nx, nx, was, workspace(more...), workspace(comment, `Why the tasks`), false},
		{"a file fewer landed, and the change adds it again", nx, nx, workspace(more...), was, workspace(and(more, comment, `Why the tasks`)...), true},
		{"a file fewer landed, and the change adds a comment", nx, nx, workspace(more...), was, workspace(comment, `Why the tasks`), false},
		{"an option landed, and the change adds a file", nx, nx, was, workspace(option...), workspace(and(more, option...)...), false},
		{"an option landed, and the change takes it back", nx, nx, was, workspace(option...), workspace(more...), false},
		{"a project's option landed", nx, proto, was, project(was, generator...), project(workspace(more...), generator...), true},
		{"a set gained a file, and the project names what it took before", proto, nx, was, workspace(more...), project(workspace(more...), `["checks", `, `["{workspaceRoot}/go.work", "{workspaceRoot}/tools/check.sh", `), false},
		{"a set gained a file, and the project another", proto, nx, was, workspace(more...), project(workspace(more...), `["checks", `, `["checks", "{workspaceRoot}/buf.yaml", `), true},
		{"the project's option landed, and the change takes it back", proto, proto, was, project(was, generator...), project(was, `The contracts.`, `Contracts.`), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tree := func(at trees) map[string]string { return taskTree(nx, at.nx, proto, at.proto) }
			src := baseSource{source: source{old: tree(c.old), updated: tree(c.updated)}, base: tree(c.base)}
			landed := testimpact.Change{Path: c.landed, Status: 'M'}
			checkTaskPlan(t, exampleConfig(t), c.file, src, c.grew, landed)
			// A source that does not read the base cannot tell, but where the
			// landing touched another project's file alone.
			checkTaskPlan(t, exampleConfig(t), c.file, src.source, c.file == nx && c.landed == proto, landed)
		})
	}
}

// A change may touch nx.json and a project file at once: each list of a
// project file under a rule of every test is held against what it took with
// both as they were. One of any other project file, which runs no test by
// itself, is read as it is now.
func TestInputsThatMoveBetweenTheFilesOfOneChange(t *testing.T) {
	t.Parallel()
	const project, orders = "proto/project.json", "libs/orders/project.json"
	for _, c := range []struct {
		name             string
		workspace, proto []string
		mode             string
	}{
		{"a file that moves into a set", []string{`tools/check.sh"]`, `tools/check.sh", "{projectRoot}/**/*.proto"]`}, []string{`["checks", "{projectRoot}/**/*.proto"]`, `["checks"]`}, testimpact.ModeEmpty},
		{"a file that moves out of a set", []string{`"{workspaceRoot}/go.work", "{workspaceRoot}/tools/check.sh"]`, `"{workspaceRoot}/go.work"]`}, []string{`["checks", `, `["checks", "{workspaceRoot}/tools/check.sh", `}, testimpact.ModeFull},
		{"a set that gains a file, and what it took before in its place", []string{`tools/check.sh"]`, `tools/check.sh", "{workspaceRoot}/tools/lib.sh"]`}, []string{`["checks", `, `["{workspaceRoot}/go.work", "{workspaceRoot}/tools/check.sh", `}, testimpact.ModeEmpty},
		{"a pattern in the place of files left out", []string{`"none": []`, `"none": ["{projectRoot}/go.mod"]`}, []string{`["quiet", "none"]`, `["none"]`}, testimpact.ModeFull},
	} {
		m, tests := oneTestMap()
		plan := selectPlan(t, testimpact.Input{
			Config: exampleConfig(t), Map: m, Tests: tests,
			Source:  source{old: taskTree(), updated: taskTree("nx.json", edit(t, workspaceText, c.workspace...), project, edit(t, protoText, c.proto...))},
			Changes: []testimpact.Change{{Path: "nx.json", Status: 'M'}, {Path: project, Status: 'M'}},
		})
		if plan.Mode != c.mode {
			t.Errorf("%s: mode %q (%q), want %q", c.name, plan.Mode, plan.Full, c.mode)
		}
	}
	lists := beforeAfter{`{"targets": {"lint": {"inputs": ["checks", "versions"]}}}`, `{"targets": {"lint": {"inputs": ["checks"]}}}`}
	workspace := beforeAfter{workspaceText, edit(t, workspaceText, `tools/check.sh"]`, `tools/check.sh", "{workspaceRoot}/tools/lib.sh"]`)}
	changes, src := changedFrom(taskTree(), map[string]beforeAfter{"nx.json": workspace, orders: lists})
	m, tests := oneTestMap()
	if plan := selectPlan(t, testimpact.Input{Config: exampleConfig(t), Map: m, Tests: tests, Source: src, Changes: changes}); plan.Mode != testimpact.ModeEmpty {
		t.Errorf("a list of a project file that no rule names takes less: mode %q (%q), want %q", plan.Mode, plan.Full, testimpact.ModeEmpty)
	}
	// Where a set of nx.json makes the list of another project take less, the rule
	// of nx.json says so, and that of a project file beside it does not.
	text := edit(t, protoText, `"quiet", `, ``)
	tree := taskTree(project, text, orders, `{"targets": {"lint": {"inputs": ["quiet", "none"]}}}`)
	first := map[string]beforeAfter{"nx.json": {workspaceText, edit(t, workspaceText, `"none": []`, `"none": ["{projectRoot}/go.mod"]`)}}
	checkBeside(t, tree, project, edit(t, text, `The contracts.`, `Contracts.`), first, true)
	checkBeside(t, tree, "nx.json", first["nx.json"].is, nil, false)
}

// A file of the task runner that runs no test by itself reaches the tests
// that opened it, and a record older than the code it runs does not say what
// its test opens now: in a module where a test opened the file, that test
// runs, at every level. Where none did, the record is trusted, as it is for
// any other file.
func TestATaskFileWhoseInputsGrewRunsTheTestsWhoseRecordIsOld(t *testing.T) {
	t.Parallel()
	for file, edits := range map[string][]string{
		"nx.json":            {`"none": []`, `"none": ["{workspaceRoot}/go.sum"]`},
		"proto/project.json": {`["checks", `, `["checks", "{workspaceRoot}/buf.yaml", `},
	} {
		for _, levels := range []testimpact.Levels{{}, {Stale: "came"}} {
			t.Run(file+" "+levels.String(), func(t *testing.T) {
				t.Parallel()
				in := staleFixture(t, nil, nil)
				trees := in.Source.(source)
				maps.Copy(trees.old, taskTree())
				maps.Copy(trees.updated, taskTree(file, edit(t, taskTree()[file], edits...)))
				in.Changes, in.Levels = []testimpact.Change{{Path: file, Status: 'M'}}, levels
				if plan := selectPlan(t, in); plan.Mode != testimpact.ModeEmpty || !slices.Equal(plan.Unreached, []string{file}) {
					t.Errorf("no test opened the file: mode %q (%q), picked %q, want none", plan.Mode, plan.Full, reasonsByTest(plan))
				}
				apart := slices.IndexFunc(in.Map.Tests, func(test testimpact.Test) bool { return test.Name == "TestApart" })
				in.Map.Tests[apart].Read = []string{file}
				may := readsNow(trees, path.Base(file))
				reason := "its record is older than the code it runs (executed libs/p/p.go F, which changed, since the map's commit), and the change touches " + file + ", which reaches a test by what its record says it opened" + may
				want := map[string][]string{"e2e/a TestOld": {reason}, "e2e/a TestStale": {reason}, "e2e/b TestApart": {"opened " + file + ", which changed"}}
				if plan := selectPlan(t, in); plan.Mode != testimpact.ModePicked || !reflect.DeepEqual(reasonsByTest(plan), want) || len(plan.Unreached) != 0 {
					t.Errorf("mode %q (%q), picked %q, unreached %q: want %q", plan.Mode, plan.Full, reasonsByTest(plan), plan.Unreached, want)
				}
			})
		}
	}
}

// What a file holds may say which others a test opens. So a test that opened
// one that a landing changed may open a file of the task runner since, its own
// code as it was, and its record does not name that one: it runs for a change
// of it that runs no test by itself, at every level.
func TestATestThatReadAFileALandingChangedMayReadATaskFileSince(t *testing.T) {
	t.Parallel()
	const (
		nx, proto, orders, module = "nx.json", "proto/project.json", "libs/orders/project.json", "e2e/project.json"

		docs, notes = "docs/projects.txt", "docs/notes.txt"

		own = `{"name": "e2e", "targets": {"test": {"inputs": ["code"]}}}`
	)
	was := taskTree(orders, `{"name": "orders"}`, module, own, docs, "orders\n", notes, "notes\n")
	for _, c := range []struct {
		// The landing gave landed a new text, the test opened read before it,
		// and the change touches file.
		name, landed, text, read, file string
		runs                           bool
	}{
		{"nx.json lists a project more", nx, edit(t, workspaceText, `"projects": ["orders"]`, `"projects": ["orders", "e2e"]`), nx, module, true},
		{"an input of nx.json names the file", nx, edit(t, workspaceText, `"none": []`, `"none": ["{workspaceRoot}/proto/project.json"]`), nx, proto, true},
		{"a project names another", orders, `{"name": "orders", "implicitDependencies": ["proto"]}`, orders, proto, true},
		{"a project names the module's", orders, `{"name": "orders", "implicitDependencies": ["e2e"]}`, orders, module, true},
		{"a file that is not of the task runner", docs, "orders\nproto\n", docs, proto, true},
		{"another file than the test opened", docs, "orders\nproto\n", orders, proto, false},
		{"a change of a file that is not of the task runner", docs, "orders\nnotes\n", docs, notes, false},
	} {
		for _, levels := range []testimpact.Levels{{}, {Stale: "came"}} {
			base := maps.Clone(was)
			base[c.landed] = c.text
			updated := maps.Clone(base)
			updated[c.file] = map[string]string{
				proto:  edit(t, protoText, `["checks", `, `["checks", "{workspaceRoot}/buf.yaml", `),
				module: edit(t, own, `["code"]`, `["code", "versions"]`),
				notes:  "more\n",
			}[c.file]
			plan := selectPlan(t, testimpact.Input{
				Config: exampleConfig(t), Levels: levels,
				Map:     testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{passedTest("e2e/a", "TestApart", 10, nil), passedTest("e2e/a", "TestReads", 10, nil, c.read)}, nil),
				Tests:   map[string][]string{"e2e/a": {"TestApart", "TestReads"}},
				Source:  baseSource{source: source{old: was, updated: updated}, base: base},
				Changes: []testimpact.Change{{Path: c.file, Status: 'M'}}, Since: []testimpact.Change{{Path: c.landed, Status: 'M'}},
			})
			want := map[string][]string{}
			if c.runs {
				want["e2e/a TestReads"] = []string{"opened " + c.read + ", which changed since the map's commit, and may open " + c.file + " by it now, which the change touches"}
			}
			if got := reasonsByTest(plan); plan.Mode == testimpact.ModeFull || !reflect.DeepEqual(got, want) || c.runs != (len(plan.Unreached) == 0) {
				t.Errorf("%s, %s: mode %q (%q), picked %q, unreached %q: want %q", c.name, levels, plan.Mode, plan.Full, got, plan.Unreached, want)
			}
		}
	}
}

// The rule of every test is the one that passes a file whose inputs grew. A
// config that runs every test for a file no rule names passes nx.json with it,
// and without it does not; and what the module's own project file says of a
// generator counts whatever lists the file.
func TestAnotherRuleMayStillTakeATaskFileWhoseInputsGrew(t *testing.T) {
	t.Parallel()
	grown := edit(t, workspaceText, `"none": []`, `"none": ["{workspaceRoot}/go.sum"]`)
	src := source{old: taskTree(), updated: taskTree("nx.json", grown)}
	cfg := exampleConfig(t)
	cfg.OtherFiles = testimpact.OtherFilesFull
	if plan := projectPlan(t, cfg, "nx.json", "e2e", src, 'M'); plan.Mode != testimpact.ModePicked {
		t.Errorf("otherFiles full, and a rule of every test names nx.json: mode %q (%q), want %q", plan.Mode, plan.Full, testimpact.ModePicked)
	}
	cfg.FullRun = slices.DeleteFunc(cfg.FullRun, func(rule testimpact.Rule) bool { return rule.Pattern == "nx.json" })
	if plan := projectPlan(t, cfg, "nx.json", "e2e", src, 'M'); plan.Mode != testimpact.ModeFull {
		t.Errorf("otherFiles full, and no rule names nx.json: mode %q, want every test", plan.Mode)
	}
	const file = "proto/project.json"
	for _, c := range []struct {
		name, module string
		edits        []string
		mode         string
	}{
		{"the generator's inputs", "e2e", []string{`["checks", `, `["checks", "versions", `}, testimpact.ModePicked},
		{"the generator's inputs", "proto", []string{`["checks", `, `["checks", "versions", `}, testimpact.ModeFull},
		{"the lint's inputs", "proto", []string{`["quiet", `, `["quiet", "versions", `}, testimpact.ModePicked},
		{"fewer inputs of the lint", "proto", []string{`["quiet", `, `[`}, testimpact.ModeFull},
	} {
		plan := projectPlan(t, exampleConfig(t), file, c.module, source{old: taskTree(), updated: taskTree(file, edit(t, protoText, c.edits...))}, 'M')
		if plan.Mode != c.mode {
			t.Errorf("%s, module %s: mode %q (%q), want %q", c.name, c.module, plan.Mode, plan.Full, c.mode)
		}
	}
}

// No run is of every test for a file whose inputs only grew. So where a rule
// marked once lists the file, a plan leaves none to a later run and says so of
// no file, and an earlier run answers for none (EveryTest).
func TestNoOtherRunAnswersForATaskFileWhoseInputsGrew(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		file  string
		edits []string
		grew  bool
	}{
		{"nx.json", []string{`"none": []`, `"none": ["{workspaceRoot}/go.sum"]`}, true},
		{"nx.json", []string{`"-short"`, `"-v"`}, false},
		{"proto/project.json", []string{`["checks", `, `["checks", "{workspaceRoot}/buf.yaml", `}, true},
		{"proto/project.json", []string{`tools/codegen.sh`, `tools/gen.sh`}, false},
	} {
		cfg := exampleConfig(t)
		for i := range cfg.FullRun {
			cfg.FullRun[i].Once = true
		}
		m, tests := oneTestMap()
		changes := []testimpact.Change{{Path: c.file, Status: 'M'}}
		src := source{old: taskTree(), updated: taskTree(c.file, edit(t, taskTree()[c.file], c.edits...))}
		plan := selectPlan(t, testimpact.Input{Config: cfg, Map: m, Tests: tests, Source: src, Changes: changes, Proven: &testimpact.Proven{Later: true}})
		if left := slices.Contains(plan.Notes, leftLater(c.file)); plan.Mode != testimpact.ModeEmpty || left == c.grew {
			t.Errorf("%s with %q for %q: mode %q (%q), left to a later run: %t (notes %q)", c.file, c.edits[1], c.edits[0], plan.Mode, plan.Full, left, plan.Notes)
		}
		if every := cfg.EveryTest(changes, src); every[c.file] == c.grew {
			t.Errorf("%s with %q for %q: EveryTest = %v", c.file, c.edits[1], c.edits[0], every)
		}
	}
}

// nxFile is a file of the task runner with nothing in it but its named sets
// and the inputs of its targets, or of its defaults.
type nxFile struct{ sets, inputs map[string][]any }

// text is the file, its targets under the key given.
func (f nxFile) text(t *testing.T, under string) string {
	targets := map[string]any{}
	for name, list := range f.inputs {
		targets[name] = map[string]any{"inputs": list}
	}
	body, err := json.Marshal(map[string]any{"namedInputs": f.sets, under: targets})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// nxTakes is what counts for Nx in a list of inputs, read as its hasher does:
// a name stands for its set; of the files under a root the patterns take
// some, or every one where no pattern takes any, and each "!" leaves some
// out, that of "!(a)" as well, which takes the others itself; and without a
// list of packages every package counts. It returns false for a list Nx
// refuses, whose sets lead back to one another.
func nxTakes(list []any, sets map[string][]any) (map[string]bool, bool) {
	var flat []any
	var expand func(list []any, depth int) bool
	expand = func(list []any, depth int) bool {
		for _, entry := range list {
			if object, ok := entry.(map[string]any); ok && object["input"] != nil {
				entry = object["input"]
			}
			name, _ := entry.(string)
			if set, named := sets[name]; !named {
				flat = append(flat, entry)
			} else if depth > len(sets) || !expand(set, depth+1) {
				return false
			}
		}
		return true
	}
	if !expand(list, 0) {
		return nil, false
	}
	takes, globs, packages := map[string]bool{}, map[string][]string{}, []string(nil)
	for _, entry := range flat {
		if object, ok := entry.(map[string]any); ok {
			if name, ok := object["externalDependencies"]; ok {
				packages = append(packages, fmt.Sprint(name))
			} else if object["fileset"] == nil {
				takes[fmt.Sprint(object)] = true
			}
			entry = object["fileset"]
		}
		text, _ := entry.(string)
		if text == "default" {
			text = "{projectRoot}/*"
		}
		if root, glob, ok := strings.Cut(text, "/"); ok {
			if name, others := strings.CutPrefix(glob, "!("); others {
				globs[root] = append(globs[root], "*")
				root, glob = "!"+strings.TrimPrefix(root, "!"), strings.TrimSuffix(name, ")")
			}
			globs[root] = append(globs[root], glob)
		} else if text != "" {
			takes[text] = true
		}
	}
	for _, name := range []string{"[buf]", "[protoc]"} {
		if packages == nil || slices.Contains(packages, name) {
			takes["the package "+name] = true
		}
	}
	for _, root := range []string{"{projectRoot}", "{workspaceRoot}"} {
		in, out := globs[root], globs["!"+root]
		for _, file := range []string{"a", "b", "c"} {
			matches := func(glob string) bool { return glob == "*" || glob == file }
			if len(in)+len(out) > 0 && (len(in) == 0 || slices.ContainsFunc(in, matches)) && !slices.ContainsFunc(out, matches) {
				takes[root+"/"+file] = true
			}
		}
	}
	return takes, true
}

// Whatever a change does to the lists of a file, one that passes leaves each
// of them, as every project has it, with all that counted for Nx before, and
// of what counts since the rest of the change touches nothing.
func TestNoListOfInputsThatPassesTakesLessForNx(t *testing.T) {
	t.Parallel()
	const (
		nx, orders, stock = "nx.json", "libs/orders/project.json", "libs/stock/project.json"
		cases             = 4000
	)
	random := rand.New(rand.NewPCG(1, 1))
	object := func(key string, value any) any { return map[string]any{key: value} }
	plain := []any{
		"s0", "s1", "s2", "{projectRoot}/a", "{projectRoot}/b", "{projectRoot}/*", "!{projectRoot}/a", "!{projectRoot}/b", "{workspaceRoot}/a", "{workspaceRoot}/b", "!{workspaceRoot}/a",
		object("env", "CC"), object("runtime", "go version"),
	}
	others := []any{
		"default", object("runtime", "cc -v"), object("externalDependencies", []any{"buf"}), object("externalDependencies", []any{"protoc"}),
		object("fileset", "!{projectRoot}/a"), object("fileset", "{workspaceRoot}/b"), object("input", "s1"),
	}
	// entry is an input of a list: one of a target may be a set of the
	// dependencies, which no named set may hold.
	entry := func(ofTarget bool) any {
		switch at := random.IntN(40); {
		case at == 0:
			return others[random.IntN(len(others))]
		case at < 4 && ofTarget:
			return []any{"^s0", "^s1"}[random.IntN(2)]
		}
		return plain[random.IntN(len(plain))]
	}
	lists := func(ofTarget bool, names ...string) map[string][]any {
		made := map[string][]any{}
		for _, name := range names {
			made[name] = []any{}
			for range random.IntN(4) {
				made[name] = append(made[name], entry(ofTarget))
			}
		}
		return made
	}
	cfg := exampleConfig(t)
	passed := 0
	for range cases {
		old := map[string]nxFile{
			nx:     {lists(false, "s0", "s1", "s2"), lists(true, "test")},
			orders: {map[string][]any{}, lists(true, "lint")},
			stock:  {lists(false, "s2"), lists(true, "lint")},
		}
		file := []string{nx, nx, orders, stock}[random.IntN(4)]
		changed := nxFile{maps.Clone(old[file].sets), maps.Clone(old[file].inputs)}
		for range 1 + random.IntN(3) {
			ofTarget := len(changed.sets) == 0 || random.IntN(3) == 0
			of := changed.sets
			if ofTarget {
				of = changed.inputs
			}
			names := slices.Sorted(maps.Keys(of))
			name := names[random.IntN(len(names))]
			list, more := slices.Clone(of[name]), entry(ofTarget)
			if random.IntN(8) == 0 {
				// A pattern that leaves files out by a "!" further in.
				more = []any{"{projectRoot}/!(a)", "!{projectRoot}/!(b)"}[random.IntN(2)]
			}
			if set, ok := more.(string); ok && random.IntN(2) == 0 {
				// A set in the place of what it takes.
				list = slices.DeleteFunc(list, func(entry any) bool {
					return slices.ContainsFunc(old[nx].sets[set], func(its any) bool { return reflect.DeepEqual(its, entry) })
				})
			}
			left := slices.IndexFunc(list, func(entry any) bool { return strings.HasPrefix(fmt.Sprint(entry), "!") })
			switch at := random.IntN(len(list) + 1); {
			case left >= 0 && random.IntN(3) == 0:
				// Files that the list left out are none of these any more.
				list = slices.Delete(list, left, left+1)
			case at < len(list) && random.IntN(4) == 0:
				list = slices.Delete(list, at, at+1)
			default:
				list = slices.Insert(list, at, more)
			}
			of[name] = list
		}
		updated := maps.Clone(old)
		updated[file] = changed
		texts := func(tree map[string]nxFile) map[string]string {
			return map[string]string{nx: tree[nx].text(t, "targetDefaults"), orders: tree[orders].text(t, "targets"), stock: tree[stock].text(t, "targets")}
		}
		// The change brings some other files too, and one may set CC.
		src := source{old: texts(old), updated: texts(updated)}
		changes := []testimpact.Change{{Path: file, Status: 'M'}}
		beside := map[string]string{}
		for _, other := range []string{"a", "b", "c", "libs/orders/a", "libs/orders/b", "libs/orders/c", "libs/stock/a", "libs/stock/b", "libs/stock/c"} {
			if random.IntN(4) == 0 {
				beside[other] = []string{"", "", "", "CC=clang\n"}[random.IntN(4)]
				changes = append(changes, testimpact.Change{Path: other, Status: 'A'})
			} else {
				src.old[other], src.updated[other] = "a\n", "a\n"
			}
		}
		maps.Copy(src.updated, beside)
		if !testimpact.OnlyGrew(testimpact.Input{Config: cfg, Source: src, Changes: changes}, changes[0]) {
			continue
		}
		passed++
		for _, project := range []string{orders, stock} {
			before, after := maps.Clone(old[nx].sets), maps.Clone(updated[nx].sets)
			maps.Copy(before, old[project].sets)
			maps.Copy(after, updated[project].sets)
			check := func(kind string, was, is map[string][]any) {
				for name, list := range was {
					took, ok := nxTakes(list, before)
					takes, reads := nxTakes(is[name], after)
					if !ok || !reads {
						continue
					}
					for entry := range took {
						if !takes[entry] {
							t.Fatalf("%s %s of %s took %s and takes it no more, and the change of %s passed:\n%v\n%v", kind, name, project, entry, file, old, updated)
						}
					}
					for entry := range takes {
						_, came := beside[strings.NewReplacer("{projectRoot}", path.Dir(project), "{workspaceRoot}/", "").Replace(entry)]
						set := strings.HasPrefix(entry, "map[env:") && slices.Contains(slices.Collect(maps.Values(beside)), "CC=clang\n")
						if !took[entry] && (came || set) {
							t.Fatalf("%s %s of %s takes %s now, which the change touches, and the change of %s passed with %q:\n%v\n%v", kind, name, project, entry, file, beside, old, updated)
						}
					}
				}
			}
			check("the set", before, after)
			check("the default", old[nx].inputs, updated[nx].inputs)
			check("the target", old[project].inputs, updated[project].inputs)
		}
	}
	if passed < cases/10 {
		t.Errorf("%d of %d changes passed, too few to say something", passed, cases)
	}
}
