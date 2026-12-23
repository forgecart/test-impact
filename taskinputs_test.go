// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/rand/v2"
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

// taskTree is the workspace's files of the task runner, some with another
// text: file, text, file, text.
func taskTree(with ...string) map[string]string {
	tree := map[string]string{"nx.json": workspaceText, "proto/project.json": protoText}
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
	if plan.Mode != testimpact.ModePicked || len(plan.Picks) != 1 || plan.Picks[0].Name != "TestReads" || plan.Picks[0].Reason != "opened "+file+", which changed" {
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
		{"a command another list ran", []string{`tools/check.sh"]`, `tools/check.sh", {"runtime": "go version"}]`}, false},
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
		{"the first pattern beside files an object may leave out", []string{`"none": []`, `"none": [{"fileset": "!{projectRoot}/docs/**/*"}]`}, []string{`"none": [`, `"none": ["{projectRoot}/**/*.go", `}},
		{"the first pattern beside a set an object names", []string{`"none": []`, `"none": [{"input": "quiet"}]`}, []string{`"none": [`, `"none": ["{projectRoot}/**/*.go", `}},
		{"no files left out any more, and none taken", nil, []string{`["!{projectRoot}/docs/**/*"]`, `[]`}},
		{"another command", nil, []string{`go version`, `go env`}},
		{"a command more", nil, []string{`{"env": "GOFLAGS"}`, `{"env": "GOFLAGS"}, {"runtime": "git status"}`}},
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
	// What a package.json gives the project is not read. That of another
	// project says nothing of this one.
	const lists = `{"nx": {"namedInputs": {"checks": []}}}`
	more := edit(t, protoText, `["checks", `, `["checks", "versions", `)
	for at, grew := range map[string]bool{"proto/package.json": false, "libs/orders/package.json": true} {
		checkTaskPlan(t, exampleConfig(t), file, source{old: taskTree(at, lists), updated: taskTree(at, lists, file, more)}, grew)
	}
	for name, updated := range map[string]string{
		"a file more of the generator, and another command":      edit(t, protoText, `"{projectRoot}/**/*.proto"`, `"{projectRoot}/**/*.proto", "{workspaceRoot}/buf.yaml"`, `tools/codegen.sh`, `tools/gen.sh`),
		"a set of its own that came":                             edit(t, protoText, `"targets"`, `"namedInputs": {"contracts": []}, "targets"`),
		"a set of its own that takes less, over the workspace's": edit(t, protoText, `"targets"`, `"namedInputs": {"checks": ["{workspaceRoot}/tools/check.sh"]}, "targets"`),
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
		without := taskTree()
		delete(without, file)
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

// A change may touch nx.json and a project file at once: each list is held
// against what it took with both as they were.
func TestInputsThatMoveBetweenTheFilesOfOneChange(t *testing.T) {
	t.Parallel()
	const project = "proto/project.json"
	for _, c := range []struct {
		name             string
		workspace, proto []string
		mode             string
	}{
		{"a file that moves into a set", []string{`tools/check.sh"]`, `tools/check.sh", "{projectRoot}/**/*.proto"]`}, []string{`["checks", "{projectRoot}/**/*.proto"]`, `["checks"]`}, testimpact.ModeEmpty},
		{"a file that moves out of a set", []string{`"{workspaceRoot}/go.work", "{workspaceRoot}/tools/check.sh"]`, `"{workspaceRoot}/go.work"]`}, []string{`["checks", `, `["checks", "{workspaceRoot}/tools/check.sh", `}, testimpact.ModeFull},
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
				reason := "its record is older than the code it runs (executed libs/p/p.go F, which changed, since the map's commit), and the change touches " + file + ", which reaches a test by what its record says it opened"
				want := map[string][]string{"e2e/a TestOld": {reason}, "e2e/a TestStale": {reason}, "e2e/b TestApart": {"opened " + file + ", which changed"}}
				if plan := selectPlan(t, in); plan.Mode != testimpact.ModePicked || !reflect.DeepEqual(reasonsByTest(plan), want) || len(plan.Unreached) != 0 {
					t.Errorf("mode %q (%q), picked %q, unreached %q: want %q", plan.Mode, plan.Full, reasonsByTest(plan), plan.Unreached, want)
				}
			})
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
// out; and without a list of packages every package counts. It returns false
// for a list Nx refuses, whose sets lead back to one another.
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
// of them, as every project has it, with all that counted for Nx before.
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
			if set, ok := more.(string); ok && random.IntN(2) == 0 {
				// A set in the place of what it takes.
				list = slices.DeleteFunc(list, func(entry any) bool {
					return slices.ContainsFunc(old[nx].sets[set], func(its any) bool { return reflect.DeepEqual(its, entry) })
				})
			}
			if at := random.IntN(len(list) + 1); at < len(list) && random.IntN(4) == 0 {
				list = slices.Delete(list, at, at+1)
			} else {
				list = slices.Insert(list, at, more)
			}
			of[name] = list
		}
		updated := maps.Clone(old)
		updated[file] = changed
		texts := func(tree map[string]nxFile) map[string]string {
			return map[string]string{nx: tree[nx].text(t, "targetDefaults"), orders: tree[orders].text(t, "targets"), stock: tree[stock].text(t, "targets")}
		}
		if !testimpact.OnlyGrew(testimpact.Input{Config: cfg, Source: source{old: texts(old), updated: texts(updated)}}, testimpact.Change{Path: file, Status: 'M'}) {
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
					for entry := range took {
						if ok && reads && !takes[entry] {
							t.Fatalf("%s %s of %s took %s and takes it no more, and the change of %s passed:\n%v\n%v", kind, name, project, entry, file, old, updated)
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
