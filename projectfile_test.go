// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// projectText is a project file at the change's base: a target that runs
// the tests, one that generates code before it, one that builds and names no
// outputs, and one that lints.
const projectText = `{
  "$schema": "../node_modules/nx/schemas/project-schema.json",
  "name": "orders",
  "//": "The orders service.",
  "tags": ["go"],
  "implicitDependencies": ["rules"],
  "namedInputs": {"source": ["{projectRoot}/**/*.go"]},
  "targets": {
    "build": {"inputs": ["^source"]},
    "codegen": {
      "executor": "nx:run-commands",
      "options": {"command": "go run ./gen", "cwd": "orders"},
      "inputs": ["{projectRoot}/schema/**/*"],
      "outputs": ["{projectRoot}/gen"]
    },
    "test": {
      "executor": "nx:run-commands",
      "dependsOn": ["codegen"],
      "cache": true,
      "inputs": ["source", "{workspaceRoot}/schemas/a.json"],
      "options": {"command": "go test ./...", "args": ["-short"]},
      "configurations": {"race": {"args": ["-race"]}}
    },
    "lint": {}
  }
}
`

// A change of a project file decides nothing of the project's tests where
// its targets run as before.
func TestAProjectFileThatChangedItsInputsSaysTheSameOfItsRuns(t *testing.T) {
	t.Parallel()
	const testInputs = `"inputs": ["source", "{workspaceRoot}/schemas/a.json"],`
	cases := []struct {
		name  string
		edits []string
	}{
		{"a new input", []string{testInputs, `"inputs": ["source", "{workspaceRoot}/schemas/a.json", "{workspaceRoot}/schemas/b.json"],`}},
		{"an input fewer", []string{testInputs, `"inputs": ["source"],`}},
		{"the first inputs of a target", []string{`"lint": {}`, `"lint": {"inputs": ["source"]}`}},
		{"no inputs any more", []string{testInputs, ``}},
		{"inputs of every kind", []string{testInputs, `"inputs": [{"runtime": "go version"}, {"env": "CI"}, {"dependentTasksOutputFiles": "**/*.go", "transitive": true}, "^source"],`}},
		{"inputs that stand last in the target", []string{testInputs, ``, `"configurations": {"race": {"args": ["-race"]}}`, `"configurations": {"race": {"args": ["-race"]}}, "inputs": ["source"]`}},
		{"inputs that moved to another target", []string{testInputs, ``, `"lint": {}`, `"lint": {"inputs": ["source", "{workspaceRoot}/schemas/a.json"]}`}},
		{"the project's comment", []string{`"//": "The orders service."`, `"//": "The service of the orders, and of their returns."`}},
		{"a comment of a target", []string{`"lint": {}`, `"lint": {"//": "Nothing to lint yet.", "// inputs": ["none"]}`}},
		{"a comment of a target with outputs", []string{`"outputs": ["{projectRoot}/gen"]`, `"// outputs": "The typed queries.", "outputs": ["{projectRoot}/gen"]`}},
		{"the layout of the text", []string{`{"command": "go run ./gen", "cwd": "orders"}`, "{\n        \"command\": \"go run ./gen\",\n        \"cwd\":     \"orders\"\n      }"}},
		{"the order of a target's keys", []string{`"dependsOn": ["codegen"],`, ``, `"options": {"command": "go test ./...", "args": ["-short"]},`, `"options": {"command": "go test ./...", "args": ["-short"]}, "dependsOn": ["codegen"],`}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			updated := edit(t, projectText, c.edits...)
			if updated == projectText {
				t.Fatal("the case changes nothing")
			}
			if !testimpact.SameRuns([]byte(projectText), []byte(updated), nil) || !testimpact.SameRuns([]byte(updated), []byte(projectText), nil) {
				t.Error("the change counts, want it to leave how the targets run as it was")
			}
		})
	}
}

// A project file need not name a target: the workspace may give it some.
func TestProjectFilesWithoutTargetsAreComparedToo(t *testing.T) {
	t.Parallel()
	const file = `{"name": "orders", "implicitDependencies": ["rules"]}`
	for updated, want := range map[string]bool{
		`{"name": "orders", "implicitDependencies": ["rules"], "//": "No target of its own."}`:                     true,
		`{"name": "orders", "implicitDependencies": ["rules"], "namedInputs": {"source": ["{projectRoot}/**/*"]}}`: false,
		`{"name": "orders", "implicitDependencies": ["rules"], "targets": {}}`:                                     true,
		`{"name": "orders", "implicitDependencies": []}`:                                                           false,
		`{"name": "orders", "implicitDependencies": ["rules"], "targets": {"test": {"inputs": ["source"]}}}`:       false,
	} {
		if got := testimpact.SameRuns([]byte(file), []byte(updated), nil); got != want {
			t.Errorf("%s: %v, want %v", updated, got, want)
		}
	}
}

// A target may leave files though the project file names no outputs of it,
// and its inputs count then. Only test and lint are taken to leave none, but
// where a default of nx.json names outputs for them, or another target runs
// them first.
func TestTheInputsOfATargetThatMayLeaveFilesCount(t *testing.T) {
	t.Parallel()
	const byExecutor = `{"targetDefaults": {"nx:run-commands": {"outputs": ["{projectRoot}/gen"]}}}`
	for _, c := range []struct {
		name string
		// target is the one whose inputs change, and keys are its other keys;
		// beside are the keys of another target, and nx is nx.json, "" for
		// none.
		target, keys, beside, nx string
		// same is true where the inputs do not count.
		same bool
	}{
		{"a test", "test", ``, ``, ``, true},
		{"a lint", "lint", ``, ``, ``, true},
		{"a build, whose outputs a plugin gives or Nx itself", "build", ``, ``, ``, false},
		{"a prepare, whose outputs Nx itself gives", "prepare", ``, ``, ``, false},
		{"a cached generator without outputs", "go-generate", `"cache": true`, ``, ``, false},
		{"a target whose option outputPath names its outputs", "codegen", `"options": {"outputPath": "orders/gen"}`, ``, ``, false},
		{"a target whose name only starts as test does", "test:data", ``, ``, ``, false},
		{"an nx.json without defaults", "lint", ``, ``, `{"namedInputs": {"default": ["{projectRoot}/**/*"]}}`, true},
		{"a default without outputs", "lint", ``, ``, `{"targetDefaults": {"lint": {"cache": true, "inputs": ["default"]}, "test": {"dependsOn": ["^build"]}}}`, true},
		{"outputs of its name's default", "lint", ``, ``, `{"targetDefaults": {"lint": {"outputs": ["{projectRoot}/gen"]}}}`, false},
		{"outputs of another name's default", "lint", ``, ``, `{"targetDefaults": {"relint": {"outputs": ["{projectRoot}/gen"]}}}`, true},
		{"outputs of its executor's default", "lint", `"executor": "nx:run-commands"`, ``, byExecutor, false},
		{"outputs of another executor's default", "lint", `"executor": "nx:run-script"`, ``, byExecutor, true},
		{"outputs of a default for an executor, and it names none", "lint", ``, ``, byExecutor, false},
		{"outputs of a pattern's default", "lint", ``, ``, `{"targetDefaults": {"l*": {"outputs": ["{projectRoot}/gen"]}}}`, false},
		{"outputs of a default for some projects", "lint", ``, ``, `{"targetDefaults": {"lint": [{"cache": true}, {"projects": ["orders"], "outputs": ["{projectRoot}/gen"]}]}}`, false},
		{"a target that runs it first", "lint", ``, `"dependsOn": ["build", "lint"]`, ``, false},
		{"a target that runs it first in the projects it depends on", "lint", ``, `"dependsOn": ["^lint"]`, ``, false},
		{"a target that runs a project's first", "lint", ``, `"dependsOn": ["orders:lint"]`, ``, false},
		{"a target that runs it first, written as an object", "lint", ``, `"dependsOn": [{"target": "lint", "projects": ["orders"]}]`, ``, false},
		{"a target that runs first what a pattern names", "lint", ``, `"dependsOn": ["l*"]`, ``, false},
		{"a target that runs first what cannot be read", "lint", ``, `"dependsOn": [["build"]]`, ``, false},
		{"a target that runs others first", "lint", ``, `"dependsOn": ["build", "^relint", "lint:build", {"target": "build", "projects": ["lint"]}]`, ``, true},
		{"a default that runs it first", "lint", ``, ``, `{"targetDefaults": {"test": {"dependsOn": ["lint"]}}}`, false},
		{"a default for some projects that runs it first", "lint", ``, ``, `{"targetDefaults": {"test": [{"dependsOn": ["build"]}, {"projects": ["orders"], "dependsOn": ["lint"]}]}}`, false},
		{"a dependsOn that is no list", "lint", ``, `"dependsOn": "build"`, ``, false},
		{"an nx.json that does not parse", "lint", ``, ``, `{"targetDefaults": {}`, false},
		{"defaults that are no object", "lint", ``, ``, `{"targetDefaults": ["lint"]}`, false},
		{"a default that is no object", "lint", ``, ``, `{"targetDefaults": {"build": "lint"}}`, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			file := func(inputs string) []byte {
				keys := `"inputs": [` + inputs + `]`
				if c.keys != "" {
					keys += ", " + c.keys
				}
				return []byte(`{"name": "orders", "targets": {"` + c.target + `": {` + keys + `}, "e2e": {` + c.beside + `}}}`)
			}
			var nx []byte
			if c.nx != "" {
				nx = []byte(c.nx)
			}
			if got := testimpact.SameRuns(file(`"default"`), file(`"default", "schema"`), nx); got != c.same {
				t.Errorf("the inputs left out: %v, want %v", got, c.same)
			}
			if !c.same {
				return
			}
			// What may leave files counts however little of it is there.
			for _, more := range []string{`"outputs": []`, `"outputs": null`} {
				c.keys = more
				if testimpact.SameRuns(file(`"default"`), file(`"default", "schema"`), nx) {
					t.Errorf("with %s the inputs are left out", more)
				}
			}
		})
	}
}

// projectChanges are changes of projectText that may change how a target
// runs, or what the ones it runs first leave behind.
func projectChanges(t *testing.T) map[string]string {
	t.Helper()
	with := func(edits ...string) string { return edit(t, projectText, edits...) }
	const newInput = `"{workspaceRoot}/schemas/b.json"`
	return map[string]string{
		"an option":                               with(`"go test ./..."`, `"go test -count=1 ./..."`),
		"the order of an option's values":         with(`{"command": "go test ./...", "args": ["-short"]}`, `{"args": ["-short"], "command": "go test ./..."}`),
		"the executor":                            with(`"executor": "nx:run-commands"`, `"executor": "nx:run-script"`),
		"a target it runs first":                  with(`"dependsOn": ["codegen"]`, `"dependsOn": ["codegen", "lint"]`),
		"no target it runs first":                 with(`"dependsOn": ["codegen"],`, ``),
		"a configuration":                         with(`["-race"]`, `["-race", "-count=2"]`),
		"the configuration it runs by default":    with(`"dependsOn"`, `"defaultConfiguration": "race", "dependsOn"`),
		"whether it runs beside others":           with(`"dependsOn"`, `"parallelism": false, "dependsOn"`),
		"the outputs of a target that runs first": with(`"outputs": ["{projectRoot}/gen"]`, `"outputs": ["{projectRoot}/gen/api"]`),
		"whether a target's result is kept":       with(`"cache": true`, `"cache": false`),
		"an input more of a target with outputs":  with(`"inputs": ["{projectRoot}/schema/**/*"]`, `"inputs": ["{projectRoot}/schema/**/*", "source"]`),
		"an input fewer of a target with outputs": with(`"inputs": ["{projectRoot}/schema/**/*"]`, `"inputs": []`),
		"no inputs of a target with outputs":      with(`"inputs": ["{projectRoot}/schema/**/*"],`, ``),
		"an input more of the build":              with(`["^source"]`, `["^source", "source"]`),
		"inputs that move to one with outputs":    with(`"inputs": ["source", "{workspaceRoot}/schemas/a.json"],`, ``, `"inputs": ["{projectRoot}/schema/**/*"]`, `"inputs": ["source", "{workspaceRoot}/schemas/a.json"]`),
		"the named inputs":                        with(`"namedInputs": {"source": ["{projectRoot}/**/*.go"]}`, `"namedInputs": {"source": ["{projectRoot}/**/*"]}`),
		"no named inputs any more":                with(`"namedInputs": {"source": ["{projectRoot}/**/*.go"]},`, ``),
		"a target that came":                      with(`"lint": {}`, `"lint": {}, "e2e": {}`),
		"a target that came with inputs alone":    with(`"lint": {}`, `"lint": {}, "e2e": {"inputs": ["source"]}`),
		"a target that went":                      with("},\n    \"lint\": {}", "}"),
		"a target of another name":                with(`"lint"`, `"vet"`),
		"a target named as inputs are":            with(`"lint": {}`, `"lint": {}, "inputs": {"executor": "nx:noop"}`),
		"a target named as a comment is":          with(`"lint": {}`, `"lint": {}, "//": {"executor": "nx:noop"}`),
		"an option named inputs":                  with(`"args": ["-short"]`, `"args": ["-short"], "inputs": ["a"]`),
		"an option named as a comment is":         with(`"args": ["-short"]`, `"args": ["-short"], "//": "x"`),
		"a configuration's option named inputs":   with(`{"args": ["-race"]}`, `{"args": ["-race"], "inputs": ["a"]}`),
		"inputs and an option":                    with(`"{workspaceRoot}/schemas/a.json"`, newInput, `"-short"`, `"-short", "-v"`),
		"options that moved to another target":    with(`"options": {"command": "go test ./...", "args": ["-short"]},`, ``, `"lint": {}`, `"lint": {"options": {"command": "go test ./...", "args": ["-short"]}}`),
		"a key of the project named inputs":       with(`"tags"`, `"inputs": ["source"], "tags"`),
		"the projects it depends on":              with(`["rules"]`, `["rules", "taxes"]`),
		"its tags":                                with(`["go"]`, `["go", "slow"]`),
		"its name":                                with(`"name": "orders"`, `"name": "order"`),
		"its schema":                              with(`schemas/project-schema.json`, `schemas/other.json`),
		"a key the rule does not know":            with(`"tags"`, `"generators": {}, "tags"`),
		"a key that starts with one slash":        with(`"tags"`, `"/": "x", "tags"`),
		"targets that are no object":              with(`"targets": {`, `"targets": [], "was": {`),
		"targets that are null":                   with(`"targets": {`, `"targets": null, "was": {`),
		"a target that is no object":              with(`"lint": {}`, `"lint": []`),
		"a target given twice":                    with(`"lint": {}`, `"lint": {}, "test": {"inputs": ["source"]}`),
		"a target's key given twice":              with(`"cache": true`, `"cache": true, "inputs": [], "inputs": ["source"]`),
		"a text that does not parse":              with(`"lint": {}`, `"lint": {},`),
		"a comment of a language that has them":   with(`"tags"`, "// why\n  \"tags\""),
		"a text with more behind it":              projectText + "}\n",
		"a second value behind it":                projectText + "{}\n",
		"an empty text":                           "",
		"no object":                               "[]\n",
	}
}

func TestAProjectFileThatMayChangeARunSaysAnotherThing(t *testing.T) {
	t.Parallel()
	for name, updated := range projectChanges(t) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if testimpact.SameRuns([]byte(projectText), []byte(updated), nil) || testimpact.SameRuns([]byte(updated), []byte(projectText), nil) {
				t.Error("the change does not count, want it to")
			}
		})
	}
	for name, src := range map[string]string{
		"no file": "", "a file that does not parse": "{", "a file that is no object": "1", "a file with more behind it": "{}}",
		"targets that are no object": `{"targets": []}`, "a target that is no object": `{"targets": {"test": 1}}`,
		"a target whose keys count by their order": `{"targets": {"lint": {"inputs": [], "...": true}}}`,
	} {
		if testimpact.SameRuns([]byte(src), []byte(src), nil) {
			t.Errorf("%s on both sides: the two cannot be compared, and are the same", name)
		}
	}
	if testimpact.SameRuns([]byte("{"), []byte("{}"), nil) || testimpact.SameRuns([]byte("{}"), []byte("{"), nil) {
		t.Error("a file that cannot be compared says the same as one that says nothing")
	}
	if testimpact.SameRuns(nil, []byte(projectText), nil) || testimpact.SameRuns([]byte(projectText), nil, nil) || testimpact.SameRuns(nil, nil, nil) {
		t.Error("a file that is not there says the same as one that is")
	}
}

// projectPlan selects for a change of file from old to updated, in the
// module e2e of the fixture, whose test TestReads opened the file.
func projectPlan(t *testing.T, cfg *testimpact.Config, file, module string, src testimpact.Source, status byte, since ...testimpact.Change) testimpact.Plan {
	t.Helper()
	m := testimpact.Build("c0", module, nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestReads", Passed: true, Read: []string{file}}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestRuns", Passed: true}},
	}, nil)
	return selectPlan(t, testimpact.Input{
		Config: cfg, Map: m, Tests: map[string][]string{"e2e/a": {"TestReads", "TestRuns"}}, Source: src,
		Changes: []testimpact.Change{{Path: file, Status: status}}, Since: since,
	})
}

// A changed project file that ran every test runs the ones that read it
// alone, where its targets run as before.
func TestAProjectFileThatChangedItsInputsRunsTheTestsThatReadIt(t *testing.T) {
	t.Parallel()
	newInput := edit(t, projectText, `"{workspaceRoot}/schemas/a.json"`, `"{workspaceRoot}/schemas/b.json"`)
	newOption := edit(t, projectText, `"-short"`, `"-v"`)
	for _, c := range []struct{ file, module string }{
		{"e2e/project.json", "e2e"}, {"e2e/host/project.json", "e2e"}, {"project.json", "e2e"}, {"e2e/project.json", "e2e/a"},
	} {
		file, module := c.file, c.module
		t.Run(file+", module "+module, func(t *testing.T) {
			t.Parallel()
			plan := projectPlan(t, exampleConfig(t), file, module, source{old: map[string]string{file: projectText}, updated: map[string]string{file: newInput}}, 'M')
			if plan.Mode != testimpact.ModePicked || len(plan.Picks) != 1 || plan.Picks[0].Name != "TestReads" || plan.Picks[0].Reason != "opened "+file+", which changed" {
				t.Errorf("mode %q (%q), picked %+v: want TestReads alone, as the reader of the file", plan.Mode, plan.Full, plan.Picks)
			}
			if want := file + " changed, but not how its targets run"; !slices.ContainsFunc(plan.Notes, func(note string) bool { return strings.HasPrefix(note, want) }) {
				t.Errorf("notes %q, want one that starts with %q", plan.Notes, want)
			}
			plan = projectPlan(t, exampleConfig(t), file, module, source{old: map[string]string{file: projectText}, updated: map[string]string{file: newOption}}, 'M')
			if plan.Mode != testimpact.ModeFull {
				t.Errorf("an option changed: mode %q, want every test", plan.Mode)
			}
		})
	}
}

// Where no recorded test opened it, such a file runs none, also in a
// package with tests or under one. Any other file there runs the package's
// tests, for it may be test data with a reader that no record names, and so
// does a project file in a testdata directory.
func TestAProjectFileThatNoTestOpenedRunsNone(t *testing.T) {
	t.Parallel()
	newInput := edit(t, projectText, `"{workspaceRoot}/schemas/a.json"`, `"{workspaceRoot}/schemas/b.json"`)
	m := testimpact.Build("c0", "e2e/a", nil, []testimpact.Recorded{passedTest("e2e/a", "TestRuns", 10, nil)}, nil)
	for file, mode := range map[string]string{
		"e2e/a/project.json":               testimpact.ModeEmpty,
		"e2e/a/web/project.json":           testimpact.ModeEmpty,
		"e2e/a/shop.json":                  testimpact.ModePicked,
		"e2e/a/testdata/shop/project.json": testimpact.ModePicked,
	} {
		plan := selectPlan(t, testimpact.Input{
			Config: exampleConfig(t), Map: m, Tests: map[string][]string{"e2e/a": {"TestRuns"}},
			Source:  source{old: map[string]string{file: projectText}, updated: map[string]string{file: newInput}},
			Changes: []testimpact.Change{{Path: file, Status: 'M'}},
		})
		if plan.Mode != mode || (mode == testimpact.ModeEmpty) != slices.Equal(plan.Unreached, []string{file}) {
			t.Errorf("%s: mode %q (%q), picked %+v, unreached %q, want mode %q", file, plan.Mode, plan.Full, plan.Picks, plan.Unreached, mode)
		}
	}
}

// Every change that may change a run runs every test, as one that adds the
// file or takes it away does, and any change of a file under fullRun.
func TestAProjectFileThatMayChangeARunRunsEveryTest(t *testing.T) {
	t.Parallel()
	const file = "e2e/project.json"
	for name, updated := range projectChanges(t) {
		plan := projectPlan(t, exampleConfig(t), file, "e2e", source{old: map[string]string{file: projectText}, updated: map[string]string{file: updated}}, 'M')
		if plan.Mode != testimpact.ModeFull {
			t.Errorf("%s: mode %q, want every test", name, plan.Mode)
		}
	}
	for status, src := range map[byte]source{
		'A': {updated: map[string]string{file: projectText}},
		'D': {old: map[string]string{file: projectText}},
	} {
		if plan := projectPlan(t, exampleConfig(t), file, "e2e", src, status); plan.Mode != testimpact.ModeFull {
			t.Errorf("status %c: mode %q, want every test", status, plan.Mode)
		}
	}
	// One of another status is no change of two versions, whatever the
	// source holds.
	both := source{old: map[string]string{file: projectText}, updated: map[string]string{file: projectText}}
	if plan := projectPlan(t, exampleConfig(t), file, "e2e", both, 'A'); plan.Mode != testimpact.ModeFull {
		t.Errorf("a file that came, in a source that holds an older one: mode %q, want every test", plan.Mode)
	}
	newInput := edit(t, projectText, `"{workspaceRoot}/schemas/a.json"`, `"{workspaceRoot}/schemas/b.json"`)
	leaves := source{old: map[string]string{file: projectText}, updated: map[string]string{file: newInput, "nx.json": `{"targetDefaults": {"test": {"outputs": ["{projectRoot}/gen"]}}}`}}
	if plan := projectPlan(t, exampleConfig(t), file, "e2e", leaves, 'M'); plan.Mode != testimpact.ModeFull {
		t.Errorf("an input of a target that leaves files by nx.json: mode %q, want every test", plan.Mode)
	}
	const listed = "db/project.json"
	plan := projectPlan(t, exampleConfig(t), listed, "e2e", source{old: map[string]string{listed: projectText}, updated: map[string]string{listed: newInput}}, 'M')
	if plan.Mode != testimpact.ModeFull {
		t.Errorf("a project file under fullRun: mode %q, want every test", plan.Mode)
	}
}

// Where a landing changed the file too, the change is judged from its base
// and from the map's commit: neither the change nor the landing may have
// touched how the targets run.
func TestAProjectFileALandingChangedTooIsComparedWithBoth(t *testing.T) {
	t.Parallel()
	const file = "e2e/project.json"
	newInput := func(text string) string {
		return edit(t, text, `"{workspaceRoot}/schemas/a.json"`, `"{workspaceRoot}/schemas/b.json"`)
	}
	newOption := edit(t, projectText, `"-short"`, `"-v"`)
	landed := testimpact.Change{Path: file, Status: 'M'}
	trees := func(old, base, updated string) baseSource {
		return baseSource{source: source{old: map[string]string{file: old}, updated: map[string]string{file: updated}}, base: map[string]string{file: base}}
	}
	cases := []struct {
		name string
		src  testimpact.Source
		want string
	}{
		{"an input landed, and the change adds a comment", trees(projectText, newInput(projectText), edit(t, newInput(projectText), `"lint": {}`, `"lint": {"//": "None yet."}`)), testimpact.ModePicked},
		{"an input landed, and the change takes it back", trees(projectText, newInput(projectText), projectText), testimpact.ModePicked},
		{"an option landed, and the change adds an input", trees(projectText, newOption, newInput(newOption)), testimpact.ModeFull},
		{"an option landed, and the change takes it back", trees(projectText, newOption, projectText), testimpact.ModeFull},
		{"an option landed, and the change takes it back with a new input", trees(projectText, newOption, newInput(projectText)), testimpact.ModeFull},
		{"an input landed, and the change has an option", trees(projectText, newInput(projectText), newInput(newOption)), testimpact.ModeFull},
		{"the base has no such file", baseSource{source: source{old: map[string]string{file: projectText}, updated: map[string]string{file: newInput(projectText)}}}, testimpact.ModeFull},
		{"the source does not read the base", trees(projectText, projectText, newInput(projectText)).source, testimpact.ModeFull},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if plan := projectPlan(t, exampleConfig(t), file, "e2e", c.src, 'M', landed); plan.Mode != c.want {
				t.Errorf("mode %q (%q), want %q", plan.Mode, plan.Full, c.want)
			}
		})
	}
	// A landing of another file leaves the map's commit to compare with.
	other := testimpact.Change{Path: "libs/host/gate/decider.go", Status: 'M'}
	if plan := projectPlan(t, exampleConfig(t), file, "e2e", trees(projectText, projectText, newInput(projectText)).source, 'M', other); plan.Mode != testimpact.ModePicked {
		t.Errorf("another file landed, in a source without the base: mode %q (%q), want %q", plan.Mode, plan.Full, testimpact.ModePicked)
	}
}

// readsNow has F of staleFixture read a file named so in the tree under test,
// where TestOld and TestStale call it, as TestApart does itself, and returns why their code may open it.
func readsNow(trees source, name string) string {
	trees.updated["libs/p/p.go"] = "package p\n\nimport \"os\"\n\nfunc F() int { b, _ := os.ReadFile(\"../" + name + "\"); return len(b) }\n"
	for _, tree := range []map[string]string{trees.old, trees.updated} {
		tree["e2e/a/a_test.go"] = "package a\n\nimport \"example.com/repo/libs/p\"\n\nfunc TestOld(t *testing.T) { p.F() }\n\nfunc TestStale(t *testing.T) { p.F() }\n"
		tree["e2e/b/b_test.go"] = "package b\n\nimport \"os\"\n\nfunc TestApart(t *testing.T) { os.ReadFile(\"../../" + name + "\") }\n"
	}
	return ", and its code can come to libs/p/p.go F, which names " + name
}

// A record older than the code it runs does not say what its test opens
// now: the test runs for a project file of the module whose targets run as
// before where its code may open it, at every level. For another project's file, which runs no test by
// itself however it changed, its record is trusted as for any file.
func TestAProjectFileRunsTheTestsWhoseRecordIsOld(t *testing.T) {
	t.Parallel()
	newInput := edit(t, projectText, `"{workspaceRoot}/schemas/a.json"`, `"{workspaceRoot}/schemas/b.json"`)
	came := testimpact.Levels{Stale: "came"}
	for _, c := range []struct {
		file   string
		levels testimpact.Levels
		want   bool
	}{
		{"e2e/project.json", testimpact.Levels{}, true},
		{"e2e/host/project.json", testimpact.Levels{}, true},
		{"project.json", testimpact.Levels{}, true},
		{"libs/p/project.json", testimpact.Levels{}, false},
		{"e2e/project.json", came, true},
		{"libs/p/project.json", came, false},
	} {
		t.Run(c.file+" "+c.levels.String(), func(t *testing.T) {
			t.Parallel()
			in := staleFixture(t, nil, nil)
			trees := in.Source.(source)
			trees.old[c.file], trees.updated[c.file] = projectText, newInput
			may := readsNow(trees, "project.json")
			in.Changes, in.Levels = []testimpact.Change{{Path: c.file, Status: 'M'}}, c.levels
			plan := selectPlan(t, in)
			want := map[string][]string{}
			var unreached []string
			if c.want {
				reason := "its record is older than the code it runs (executed libs/p/p.go F, which changed, since the map's commit), and the change touches " + c.file + ", which reaches a test by what its record says it opened" + may
				want["e2e/a TestOld"], want["e2e/a TestStale"] = []string{reason}, []string{reason}
			} else {
				unreached = []string{c.file}
			}
			if got := reasonsByTest(plan); plan.Mode == testimpact.ModeFull || !reflect.DeepEqual(got, want) {
				t.Errorf("mode %q (%q), picked %q, want %q", plan.Mode, plan.Full, got, want)
			}
			if !slices.Equal(plan.Unreached, unreached) {
				t.Errorf("unreached %q, want %q", plan.Unreached, unreached)
			}
			// One that may change a run gives no test a reason of its own.
			trees.updated[c.file] = edit(t, projectText, `"-short"`, `"-v"`)
			if plan := selectPlan(t, in); len(plan.Picks) != 0 || plan.Instead != nil && len(plan.Instead.Picks) != 0 {
				t.Errorf("an option changed: picked %+v, and %+v beside %q, want none", plan.Picks, plan.Instead, plan.Full)
			}
		})
	}
}
