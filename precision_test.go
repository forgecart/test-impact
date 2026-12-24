// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// A project file decides how the tests of its own project run. It runs
// every test of the module it is the project of, lies above or lies inside,
// and of no other module; the two projects whose codegen target every Go
// target runs first run every test everywhere.
func TestAProjectFileRunsEveryTestOfItsOwnModuleAlone(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	cases := []struct {
		name, module, file string
		wantMode           string
		wantUnreached      []string
	}{
		{"the module's own project file", "e2e", "e2e/project.json", testimpact.ModeFull, nil},
		{"a project file inside the module", "e2e", "e2e/host/project.json", testimpact.ModeFull, nil},
		{"the project file of a directory the module lies under", "e2e/host", "e2e/project.json", testimpact.ModeFull, nil},
		{"the project file of the workspace's root", "e2e", "project.json", testimpact.ModeFull, nil},
		{"the project file of the typed queries' code generation", "e2e", "db/project.json", testimpact.ModeFull, nil},
		{"the project file of the proto code generation", "e2e", "proto/project.json", testimpact.ModeFull, nil},
		{"the project file of another module", "e2e", "libs/host/project.json", testimpact.ModeEmpty, []string{"libs/host/project.json"}},
		{"the project file of a module whose name the module's starts with", "e2e", "e2/project.json", testimpact.ModeEmpty, []string{"e2/project.json"}},
		{"the project file of a command the tests start", "e2e", "apps/boot/project.json", testimpact.ModeEmpty, []string{"apps/boot/project.json"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := fixture()
			m.Module = c.module
			plan := selectPlan(t, testimpact.Input{Config: cfg,
				Map: m, Tests: tests, Source: source{old: tree, updated: tree}, Changes: []testimpact.Change{{Path: c.file, Status: 'M'}},
			})
			if plan.Mode != c.wantMode {
				t.Fatalf("%s changed, module %s: mode %q (%v), want %q", c.file, c.module, plan.Mode, plan.Full, c.wantMode)
			}
			if !slices.Equal(plan.Unreached, c.wantUnreached) {
				t.Errorf("unreached = %q, want %q", plan.Unreached, c.wantUnreached)
			}
		})
	}
}

// A test that opened another module's project file when recorded reads it
// as a file, and runs when it changes: that test, and no other.
func TestATestThatOpenedAProjectFileRunsWhenItChanges(t *testing.T) {
	t.Parallel()
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestReadsTheProject", Passed: true, Read: []string{"libs/host/project.json"}}},
		{Test: testimpact.Test{Package: "e2e/a", Name: "TestReadsNothing", Passed: true}},
	}, nil)
	tests := map[string][]string{"e2e/a": {"TestReadsNothing", "TestReadsTheProject"}}
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Source: source{}, Changes: []testimpact.Change{{Path: "libs/host/project.json", Status: 'M'}}})
	if plan.Mode != testimpact.ModePicked || len(plan.Picks) != 1 || plan.Picks[0].Name != "TestReadsTheProject" {
		t.Errorf("mode %q, picked %+v: want TestReadsTheProject alone, as the reader of the file", plan.Mode, plan.Picks)
	}
}

// ProjectOf answers by whole directories: a module is not under a project
// whose directory its name merely starts with.
func TestProjectOfGoesByWholeDirectories(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		file, module string
		want         bool
	}{
		{"libs/rules/project.json", "libs/rules", true},
		{"libs/rules/project.json", "libs/runner", false},
		{"libs/runner/project.json", "libs/rules", false},
		{"tools/checks/deps/project.json", "tools", true},
		{"deploy/helm/project.json", "deploy/helm/helmcheck", true},
		{"project.json", "libs/rules", true},
		{"libs/rules/project.yaml", "libs/rules", false},
		{"libs/rules/internal/project.json.md", "libs/rules", false},
	} {
		if got := fixtureConfig(t).ProjectOf(c.file, c.module) != ""; got != c.want {
			t.Errorf("ProjectOf(%q, %q) answers %v, want %v", c.file, c.module, got, c.want)
		}
	}
}

// A test whose record is older than the code it runs is picked when the
// change touches a package that came after the map's commit, which no record
// knows. A test file of another package is in no binary but its own
// package's: it picks no such test, unless the test reads sources as files.
func TestATestFileOfAnotherPackageIsNoCodeOfAStaleTestsBinary(t *testing.T) {
	t.Parallel()
	// Since the map's commit the board changed, which TestTask executed:
	// TestTask's record is older than its code. libs/host/fresh came after
	// the map's commit, so every file of it is new to the map.
	const board = "package board\n\nimport hostapi \"example.com/repo/libs/host/api\"\n\nfunc Board(h hostapi.Hold) int { return h.ID + 1 }\n"
	const freshTest = "package fresh\n\nimport \"testing\"\n\nfunc TestOne(t *testing.T) { One() }\n"
	cases := []struct {
		name string
		// read is what each test opened when recorded, by its name, beside
		// what the fixture says it opened.
		read          map[string][]string
		change        map[string]string
		want          []string
		wantUnreached []string
	}{
		{
			name:          "a test file of a package that came after the map picks no stale test",
			change:        map[string]string{"libs/host/fresh/fresh_test.go": freshTest},
			wantUnreached: []string{"libs/host/fresh/fresh_test.go"},
		},
		{
			name:   "a Go file of the same package picks it",
			change: map[string]string{"libs/host/fresh/one.go": "package fresh\n\nfunc One() int { return 1 }\n"},
			want:   []string{"e2e/team TestTask"},
		},
		{
			name:   "a test that opened a Go file reads sources, and is picked",
			read:   map[string][]string{"TestTask": {"libs/team/board/board.go"}},
			change: map[string]string{"libs/host/fresh/fresh_test.go": freshTest},
			want:   []string{"e2e/team TestTask"},
		},
		{
			// TestHold listed the nearest directory above the new file, so
			// the rule of a listed directory picks TestHold and not TestTask.
			name:   "a test that listed a directory above the file's is picked",
			read:   map[string][]string{"TestHold": {"libs/host/"}, "TestTask": {"libs/"}},
			change: map[string]string{"libs/host/fresh/fresh_test.go": freshTest},
			want:   []string{"e2e/host TestHold", "e2e/team TestTask"},
		},
		{
			name:   "a test that listed another directory is not",
			read:   map[string][]string{"TestHold": {"libs/host/"}, "TestTask": {"libs/host/api/"}},
			change: map[string]string{"libs/host/fresh/fresh_test.go": freshTest},
			want:   []string{"e2e/host TestHold"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := fixture()
			for at := range m.Tests {
				m.Tests[at].Read = append(m.Tests[at].Read, c.read[m.Tests[at].Name]...)
				slices.Sort(m.Tests[at].Read)
			}
			updated := map[string]string{}
			for file, body := range tree {
				updated[file] = body
			}
			updated["libs/team/board/board.go"] = board
			updated["libs/host/fresh/doc.go"] = "// Package fresh came after the map's commit.\npackage fresh\n"
			in := testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Since: []testimpact.Change{
				{Path: "libs/host/fresh/doc.go", Status: 'A'}, {Path: "libs/team/board/board.go", Status: 'M'},
			}}
			for file, body := range c.change {
				updated[file] = body
				in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: 'A'})
			}
			in.Source = source{old: tree, updated: updated}
			plan := selectPlan(t, in)
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if !slices.Equal(plan.Unreached, c.wantUnreached) {
				t.Errorf("unreached = %q, want %q", plan.Unreached, c.wantUnreached)
			}
		})
	}
}

// A changed test file of the package of a test whose record is older than
// the code it runs is code of that test's binary, and no reason to run it by
// itself: the test runs where its record reaches the change, as every test
// does.
func TestAChangedTestFunctionBesideAnOlderRecordRunsItsOwnTestAlone(t *testing.T) {
	t.Parallel()
	m, tests, tree := fixture()
	updated := map[string]string{}
	for file, body := range tree {
		updated[file] = body
	}
	updated["libs/team/board/board.go"] = "package board\n\nimport hostapi \"example.com/repo/libs/host/api\"\n\nfunc Board(h hostapi.Hold) int { return h.ID + 1 }\n"
	// Only TestBoot's own function changes: by the rule of a test file that
	// is TestBoot alone. TestTask's record is older than its code, and the
	// file is one of its own binary; its record does not reach TestBoot.
	updated["e2e/team/team_test.go"] = "package team\n\nfunc TestTask(t *testing.T) {}\n\nfunc TestBoot(t *testing.T) { t.Log(1) }\n"
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
		Map: m, Tests: tests, Source: source{old: tree, updated: updated},
		Since:   []testimpact.Change{{Path: "libs/team/board/board.go", Status: 'M'}},
		Changes: []testimpact.Change{{Path: "e2e/team/team_test.go", Status: 'M'}},
	})
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Package+" "+pick.Name)
	}
	if want := []string{"e2e/team TestBoot"}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q", got, want)
	}
}

// A contract test holds a message to its fields by reading the proto file's
// descriptor through the variable the generated code declares for it. It
// executes no generated function, so a changed proto file reaches it by
// that name: the test function that names the variable, or one that names a
// declaration of its package's test files that does. Pull request
// 2276 added a field to a message of conductor.proto;
// TestTheSealingTargetIsAReadOfPublicValues of libs/conductor/api, which
// lists that message's fields, was not picked and failed on the trunk.
func TestAProtoFileReachesTheTestsThatReadItsDescriptor(t *testing.T) {
	t.Parallel()
	const (
		gen       = "example.com/repo/libs/host/api/gen/v1"
		proto     = "option go_package = \"" + gen + ";hostv1\";\nmessage Hold { int64 id = 1; }\n"
		readsHold = "e2e/host TestHold"
	)
	cases := []struct {
		name     string
		taskTest string
		want     []string
		reason   string
	}{
		{
			name:     "a test function that names the variable is picked alone",
			taskTest: "package team\n\nimport hostv1 \"" + gen + "\"\n\nfunc TestTask(t *testing.T) { _ = hostv1.File_host_proto.Messages() }\n\nfunc TestBoot(t *testing.T) {}\n",
			want:     []string{readsHold, "e2e/team TestTask"},
			reason:   "its test function in e2e/team/team_test.go reads the descriptor of proto/host.proto, which changed",
		},
		{
			name:     "an import without a name goes by the package clause of the generated code",
			taskTest: "package team\n\nimport \"" + gen + "\"\n\nfunc TestTask(t *testing.T) {}\n\nfunc TestBoot(t *testing.T) { _ = hostv1.File_host_proto }\n",
			want:     []string{readsHold, "e2e/team TestBoot"},
			reason:   "its test function in e2e/team/team_test.go reads the descriptor of proto/host.proto, which changed",
		},
		{
			name:     "a helper that names it makes the tests that call it readers",
			taskTest: "package team\n\nimport hostv1 \"" + gen + "\"\n\nfunc message() any { return hostv1.File_host_proto.Messages() }\n\nfunc TestTask(t *testing.T) { message() }\n\nfunc TestBoot(t *testing.T) {}\n",
			want:     []string{readsHold, "e2e/team TestTask"},
			reason:   "it references message of e2e/team/team_test.go reads the descriptor of proto/host.proto, which changed",
		},
		{
			name:     "a package-level variable that holds it does too",
			taskTest: "package team\n\nimport hostv1 \"" + gen + "\"\n\nvar file = hostv1.File_host_proto\n\nfunc TestTask(t *testing.T) { _ = file }\n\nfunc TestBoot(t *testing.T) {}\n",
			want:     []string{readsHold, "e2e/team TestTask"},
			reason:   "it references file of e2e/team/team_test.go reads the descriptor of proto/host.proto, which changed",
		},
		{
			name:     "a helper that another one calls, too",
			taskTest: "package team\n\nimport hostv1 \"" + gen + "\"\n\nfunc message() any { return hostv1.File_host_proto.Messages() }\n\nfunc check() any { return message() }\n\nfunc TestTask(t *testing.T) { check() }\n\nfunc TestBoot(t *testing.T) {}\n",
			want:     []string{readsHold, "e2e/team TestTask"},
			reason:   "it references message of e2e/team/team_test.go reads the descriptor of proto/host.proto, which changed",
		},
		{
			name:     "a helper that TestMain calls makes every test of the package a reader",
			taskTest: "package team\n\nimport hostv1 \"" + gen + "\"\n\nfunc message() any { return hostv1.File_host_proto.Messages() }\n\nfunc TestMain(m *testing.M) { message() }\n\nfunc TestTask(t *testing.T) {}\n\nfunc TestBoot(t *testing.T) {}\n",
			want:     []string{readsHold, "e2e/team TestBoot", "e2e/team TestTask"},
			reason:   "what runs as the process of its package starts reads the descriptor of proto/host.proto, which changed: it references message of e2e/team/team_test.go reads the descriptor of proto/host.proto, which changed",
		},
		{
			name:     "a method of a type of the package's other code that names it does, too",
			taskTest: "package team\n\nimport hostv1 \"" + gen + "\"\n\nfunc (b Board) message() any { return hostv1.File_host_proto.Messages() }\n\nfunc TestTask(t *testing.T) {}\n\nfunc TestBoot(t *testing.T) {}\n",
			want:     []string{readsHold, "e2e/team TestBoot", "e2e/team TestTask"},
			reason:   "a test file of its package reads the descriptor of proto/host.proto, which changed, and which of its tests run that cannot be told: a test file of its package can see it, and Board.message is a method of a type of its other code",
		},
		{
			name:     "the variable of another proto file of the same package is no reader",
			taskTest: "package team\n\nimport hostv1 \"" + gen + "\"\n\nfunc TestTask(t *testing.T) { _ = hostv1.File_waiver_proto }\n\nfunc TestBoot(t *testing.T) {}\n",
			want:     []string{readsHold},
		},
		{
			name:     "a variable of that name of another package is no reader",
			taskTest: "package team\n\nimport teamv1 \"example.com/repo/libs/team/api/gen/v1\"\n\nfunc TestTask(t *testing.T) { _ = teamv1.File_host_proto }\n\nfunc TestBoot(t *testing.T) {}\n",
			want:     []string{readsHold},
		},
		{
			name:     "a test file that does not parse may read it",
			taskTest: "package team\n\nfunc TestTask(t *testing.T) { _ = hostv1.File_host_proto\n",
			want:     []string{readsHold, "e2e/team TestBoot", "e2e/team TestTask"},
			reason:   "the test file e2e/team/team_test.go of its package does not parse and may read the descriptor of proto/host.proto, which changed",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := fixture()
			// The test file is as it is in both trees: only the proto file
			// changes. Code that the tree does not hold may read anything.
			tree["e2e/team/team_test.go"] = c.taskTest
			tree["db/embed.go"], tree["db/migrations/0001.sql"] = "package db\n\nfunc Migrations() {}\n", "SELECT 1;\n"
			tree["libs/clustertest/clustertest.go"] = "package clustertest\n\nfunc Main() {}\n"
			updated := map[string]string{}
			for file, body := range tree {
				updated[file] = body
			}
			updated["proto/host.proto"] = proto
			plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
				Map: m, Tests: tests, Source: source{old: tree, updated: updated},
				Changes: []testimpact.Change{{Path: "proto/host.proto", Status: 'M'}},
			})
			var got []string
			reasons := map[string]string{}
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
				reasons[pick.Package+" "+pick.Name] = pick.Reason
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("picked %q, want %q (reasons %q)", got, c.want, reasons)
			}
			if got, want := reasons[readsHold], "executed libs/host/api/gen/v1/host.pb.go Hold.GetID, generated from proto/host.proto, which changed in Hold"; got != want {
				t.Errorf("reason of %s = %q, want %q", readsHold, got, want)
			}
			if len(c.want) > 1 {
				if got := reasons[c.want[len(c.want)-1]]; got != c.reason {
					t.Errorf("reason of %s = %q, want %q", c.want[len(c.want)-1], got, c.reason)
				}
			}
		})
	}
}

// The generated code names the descriptor's variable after the proto file's
// path below the generator's root, which the selection does not read: it
// names the variable for the path from each directory on.
func TestDescriptorVarsNameTheFileFromEachDirectoryOn(t *testing.T) {
	t.Parallel()
	got := testimpact.DescriptorVars("proto/example/conductor/v1/conductor.proto")
	want := []string{
		"File_proto_example_conductor_v1_conductor_proto",
		"File_example_conductor_v1_conductor_proto",
		"File_conductor_v1_conductor_proto",
		"File_v1_conductor_proto",
		"File_conductor_proto",
	}
	if !slices.Equal(got, want) {
		t.Errorf("DescriptorVars = %q, want %q", got, want)
	}
}

// selectorFixture is a map of the module tools: two tests of the
// selector's command and one of the selector's package, and their files.
//
//	tools/cmd/selector TestFlowA   executed the command's plan, and the helper of its test file
//	tools/cmd/selector TestFlowB   executed the command's plan
//	tools/selector     TestSelect  executed Select
func selectorFixture() (*testimpact.Map, map[string][]string, map[string]string) {
	rec := func(pkg, name string, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: 1000}, Funcs: funcs}
	}
	m := testimpact.Build("c0", "tools", nil, []testimpact.Recorded{
		rec("tools/cmd/selector", "TestFlowA", "tools/cmd/selector/main.go#plan", "tools/selector/select.go#Select"),
		rec("tools/cmd/selector", "TestFlowB", "tools/cmd/selector/main.go#plan", "tools/selector/select.go#Select"),
		rec("tools/selector", "TestSelect", "tools/selector/select.go#Select"),
	}, map[string]testimpact.Package{
		"tools/cmd/selector": {Imports: []string{"tools/selector"}},
		"tools/selector":     {},
	})
	tests := map[string][]string{"tools/cmd/selector": {"TestFlowA", "TestFlowB"}, "tools/selector": {"TestSelect"}}
	tree := map[string]string{
		"tools/cmd/selector/main.go":                       "package main\n\nfunc plan() {}\n",
		"tools/cmd/selector/flow_test.go":                  "package main\n\nimport \"testing\"\n\nfunc helper() int { return 1 }\n\nfunc TestFlowA(t *testing.T) { _ = helper() }\n\nfunc TestFlowB(t *testing.T) {}\n",
		"tools/cmd/selector/testdata/aftermerge/runs.json": "[]",
		"tools/selector/select.go":                         "package testimpact\n\nfunc Select() {}\n",
		"tools/selector/select_test.go":                    "package testimpact_test\n\nimport \"testing\"\n\nfunc TestSelect(t *testing.T) {}\n",
	}
	return m, tests, tree
}

// A test file is compiled into its own package's test binary and into no
// other binary (the go command's rule foreignTestFile rests on): a test
// file of the selector is none of the selector's code, and reaches what
// any test file reaches, the tests of its own package by the rules of a
// test file (a helper, the tests that call it): a change to
// tools/cmd/selector/flow_test.go alone runs no test of another module. The selector's code still runs every test, and
// so does its test data: unlike a test file, only a reading of today's code
// says the selector does not open it when it runs, and its run in the gate
// is no recorded test.
func TestATestFileOfTheSelectorReachesWhatAnyTestFileReaches(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const flow = "tools/cmd/selector/flow_test.go"
	cases := []struct {
		name string
		// tools judges the change for the module tools, the selector's own;
		// otherwise for e2e.
		tools         bool
		change        map[string]string
		wantMode      string
		want          []string
		wantUnreached []string
	}{
		{
			name:          "a test file of the selector, for another module",
			change:        map[string]string{flow: "package main\n\nimport \"testing\"\n\nfunc helper() int { return 2 }\n\nfunc TestFlowA(t *testing.T) { _ = helper() }\n\nfunc TestFlowB(t *testing.T) {}\n"},
			wantMode:      testimpact.ModeEmpty,
			wantUnreached: []string{flow},
		},
		{
			name:     "a test function of the selector's test file, for its own module",
			tools:    true,
			change:   map[string]string{flow: "package main\n\nimport \"testing\"\n\nfunc helper() int { return 1 }\n\nfunc TestFlowA(t *testing.T) { _ = helper() }\n\nfunc TestFlowB(t *testing.T) { t.Log(1) }\n"},
			wantMode: testimpact.ModePicked,
			want:     []string{"tools/cmd/selector TestFlowB"},
		},
		{
			name:     "a helper of the selector's test file, for its own module",
			tools:    true,
			change:   map[string]string{flow: "package main\n\nimport \"testing\"\n\nfunc helper() int { return 2 }\n\nfunc TestFlowA(t *testing.T) { _ = helper() }\n\nfunc TestFlowB(t *testing.T) {}\n"},
			wantMode: testimpact.ModePicked,
			want:     []string{"tools/cmd/selector TestFlowA"},
		},
		{
			name:     "a Go file of the selector",
			change:   map[string]string{"tools/cmd/selector/main.go": "package main\n\nfunc plan() { _ = 1 }\n"},
			wantMode: testimpact.ModeFull,
		},
		{
			name:     "test data of the selector",
			tools:    true,
			change:   map[string]string{"tools/cmd/selector/testdata/aftermerge/runs.json": "[{}]"},
			wantMode: testimpact.ModeFull,
		},
		{
			name:     "a file named as a test file in the selector's test data, which the go command does not build",
			change:   map[string]string{"tools/cmd/selector/testdata/case_test.go": "package main\n"},
			wantMode: testimpact.ModeFull,
		},
		{
			name: "a test file of the selector with its test data",
			change: map[string]string{
				flow: "package main\n\nimport \"testing\"\n\nfunc helper() int { return 2 }\n\nfunc TestFlowA(t *testing.T) { _ = helper() }\n\nfunc TestFlowB(t *testing.T) {}\n",
				"tools/cmd/selector/testdata/aftermerge/runs.json": "[{}]",
			},
			wantMode:      testimpact.ModeFull,
			wantUnreached: []string{flow},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := fixture()
			if c.tools {
				m, tests, tree = selectorFixture()
			}
			updated := map[string]string{}
			for file, body := range tree {
				updated[file] = body
			}
			in := testimpact.Input{Config: cfg, Map: m, Tests: tests, Blocks: true}
			for file, body := range c.change {
				status := byte('M')
				if _, ok := tree[file]; !ok {
					status = 'A'
				}
				updated[file] = body
				in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: status})
			}
			in.Source = source{old: tree, updated: updated}
			plan := selectPlan(t, in)
			if plan.Mode != c.wantMode {
				t.Fatalf("mode %q (%v), want %q", plan.Mode, plan.Full, c.wantMode)
			}
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if !slices.Equal(plan.Unreached, c.wantUnreached) {
				t.Errorf("unreached = %q, want %q", plan.Unreached, c.wantUnreached)
			}
		})
	}
}

// A test file is compiled into its own package's test binary and into no
// other: a test file of a library the selector's command is built on is
// none of the selector's code, as a test file of the selector's own
// directories is not, and reaches what any test file reaches. Pull request
// 4213 changed libs/pkg/clock/runs_on_test.go, and every test ran. The
// libraries' Go files and their test data still run every test.
func TestATestFileOfALibraryTheSelectorIsBuiltOnIsNoFullRun(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const (
		code     = "package x\n\nfunc Run() {}\n"
		tests    = "package x\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { Run() }\n\nfunc TestB(t *testing.T) { Run() }\n"
		testB    = "package x\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) { Run() }\n\nfunc TestB(t *testing.T) { t.Log(1) }\n"
		goFile   = "package x\n\nfunc Run() { _ = 1 }\n"
		dataFile = "package x\n"
	)
	cases := []struct {
		name, dir, module, file, body, wantMode, want string
	}{
		{"a test function of entry", "libs/pkg/entry", "libs/pkg", "libs/pkg/entry/x_test.go", testB, testimpact.ModePicked, "libs/pkg/entry TestB"},
		{"a test function of fail", "libs/pkg/fail", "libs/pkg", "libs/pkg/fail/x_test.go", testB, testimpact.ModePicked, "libs/pkg/fail TestB"},
		{"a test function of secret", "libs/pkg/secret", "libs/pkg", "libs/pkg/secret/x_test.go", testB, testimpact.ModePicked, "libs/pkg/secret TestB"},
		{"a test function of clock", "libs/pkg/clock", "libs/pkg", "libs/pkg/clock/x_test.go", testB, testimpact.ModePicked, "libs/pkg/clock TestB"},
		{"a test function of modlist", "tools/modlist", "tools", "tools/modlist/x_test.go", testB, testimpact.ModePicked, "tools/modlist TestB"},
		{"a Go file of entry", "libs/pkg/entry", "libs/pkg", "libs/pkg/entry/x.go", goFile, testimpact.ModeFull, ""},
		{"a Go file of fail", "libs/pkg/fail", "libs/pkg", "libs/pkg/fail/x.go", goFile, testimpact.ModeFull, ""},
		{"a Go file of secret", "libs/pkg/secret", "libs/pkg", "libs/pkg/secret/x.go", goFile, testimpact.ModeFull, ""},
		{"a Go file of clock", "libs/pkg/clock", "libs/pkg", "libs/pkg/clock/x.go", goFile, testimpact.ModeFull, ""},
		{"a Go file of modlist", "tools/modlist", "tools", "tools/modlist/x.go", goFile, testimpact.ModeFull, ""},
		{"a file named as a test file below the testdata of entry", "libs/pkg/entry", "libs/pkg", "libs/pkg/entry/testdata/x_test.go", dataFile, testimpact.ModeFull, ""},
		{"a file named as a test file below the testdata of fail", "libs/pkg/fail", "libs/pkg", "libs/pkg/fail/testdata/x_test.go", dataFile, testimpact.ModeFull, ""},
		{"a file named as a test file below the testdata of secret", "libs/pkg/secret", "libs/pkg", "libs/pkg/secret/testdata/x_test.go", dataFile, testimpact.ModeFull, ""},
		{"a file named as a test file below the testdata of clock", "libs/pkg/clock", "libs/pkg", "libs/pkg/clock/testdata/x_test.go", dataFile, testimpact.ModeFull, ""},
		{"a file named as a test file below the testdata of modlist", "tools/modlist", "tools", "tools/modlist/testdata/x_test.go", dataFile, testimpact.ModeFull, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			rec := func(name string) testimpact.Recorded {
				return testimpact.Recorded{Test: testimpact.Test{Package: c.dir, Name: name, Passed: true, Millis: 1000}, Funcs: []string{c.dir + "/x.go#Run"}}
			}
			m := testimpact.Build("c0", c.module, nil, []testimpact.Recorded{rec("TestA"), rec("TestB")}, map[string]testimpact.Package{c.dir: {}})
			tree := map[string]string{c.dir + "/x.go": code, c.dir + "/x_test.go": tests}
			updated := map[string]string{}
			for file, body := range tree {
				updated[file] = body
			}
			status := byte('M')
			if _, ok := tree[c.file]; !ok {
				status = 'A'
			}
			updated[c.file] = c.body
			plan := selectPlan(t, testimpact.Input{Config: cfg,
				Map: m, Tests: map[string][]string{c.dir: {"TestA", "TestB"}}, Blocks: true,
				Source:  source{old: tree, updated: updated},
				Changes: []testimpact.Change{{Path: c.file, Status: status}},
			})
			if got, want := plan.Mode, c.wantMode; got != want {
				t.Fatalf("mode %q (%v), want %q", got, plan.Full, want)
			}
			var picked []string
			for _, pick := range plan.Picks {
				picked = append(picked, pick.Package+" "+pick.Name)
			}
			if got, want := strings.Join(picked, ", "), c.want; got != want {
				t.Errorf("picked %q, want %q", got, want)
			}
		})
	}
}

// The recording's workflow records the map after a push to the trunk, its
// only trigger; the gate never runs it, and fetches the map by the
// workflow's name. So a change to it runs every test where the recording
// asks (no base), and where the gate judges a change from its base it
// reaches the tests that opened it, as any file does, also beside two test
// files.
func TestTheRecordingsWorkflowRunsEveryTestOnlyForTheRecording(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const workflow = ".github/workflows/record.yml"
	cases := []struct {
		name string
		// gate judges the change from its base (Input.Blocks).
		gate          bool
		changes       []string
		wantMode      string
		want          []string
		wantUnreached []string
	}{
		{name: "for the recording", changes: []string{workflow}, wantMode: testimpact.ModeFull},
		{name: "for the gate", gate: true, changes: []string{workflow}, wantMode: testimpact.ModePicked, want: []string{"e2e/host TestHold"}},
		{name: "the gate's own workflow, for the gate", gate: true, changes: []string{".github/workflows/ci.yml"}, wantMode: testimpact.ModeFull},
		{
			name: "the workflow beside two test files, for the gate", gate: true,
			changes:       []string{workflow, "tools/cmd/selector/flow_test.go", "tools/repolint/after_merge_net_test.go"},
			wantMode:      testimpact.ModePicked,
			want:          []string{"e2e/host TestHold"},
			wantUnreached: []string{"tools/cmd/selector/flow_test.go", "tools/repolint/after_merge_net_test.go"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := fixture()
			// TestHold read the workflow when it was recorded.
			for at := range m.Tests {
				if m.Tests[at].Name == "TestHold" {
					m.Tests[at].Read = append(m.Tests[at].Read, workflow)
					slices.Sort(m.Tests[at].Read)
				}
			}
			updated := map[string]string{}
			for file, body := range tree {
				updated[file] = body
			}
			in := testimpact.Input{Config: cfg, Map: m, Tests: tests, Blocks: c.gate}
			for _, file := range c.changes {
				tree[file] = "before\n"
				updated[file] = "after\n"
				if strings.HasSuffix(file, ".go") {
					tree[file] = "package x\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {}\n"
					updated[file] = "package x\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) { t.Log(1) }\n"
				}
				in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: 'M'})
			}
			in.Source = source{old: tree, updated: updated}
			plan := selectPlan(t, in)
			if plan.Mode != c.wantMode {
				t.Fatalf("mode %q (%v), want %q", plan.Mode, plan.Full, c.wantMode)
			}
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			if !slices.Equal(plan.Unreached, c.wantUnreached) {
				t.Errorf("unreached = %q, want %q", plan.Unreached, c.wantUnreached)
			}
		})
	}
}
