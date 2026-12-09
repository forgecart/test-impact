// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// A go.mod or go.sum decides which version of each module every test
// binary is built from, and in a workspace the answer is one for all
// modules. With that answer given for both trees (Input.BuildList), a change
// to those files reaches the tests whose binary links a module whose
// version it moved, and no other.
func TestAChangeOfModuleFilesReachesTheBinariesOfTheModulesItMoved(t *testing.T) {
	t.Parallel()
	hold, task, other := "e2e/host TestHold", "e2e/team TestTask", "e2e/team TestOther"
	driver := testimpact.Moved{Path: "example.com/driver", From: "v1.2.0", To: "v1.3.0"}
	cases := []struct {
		name    string
		build   *testimpact.BuildList
		changed []string
		want    []string
	}{
		{"the lists were not compared: every test, as before", nil, []string{"libs/z/go.mod"}, []string{"every test"}},
		{"no version moved: a require of a workspace module, a tidy", &testimpact.BuildList{}, []string{"libs/z/go.mod", "libs/z/go.sum"}, nil},
		// The trap: libs/z's go.mod raises the driver. e2e/host does not
		// require libs/z and links the driver all the same.
		{"a version moved under a binary of another module", &testimpact.BuildList{Moved: []testimpact.Moved{driver}}, []string{"libs/z/go.mod"}, []string{hold}},
		{"a module no binary links", &testimpact.BuildList{Moved: []testimpact.Moved{{Path: "example.com/unused", To: "v0.1.0"}}}, []string{"libs/z/go.mod"}, nil},
		{"a module named like the start of another", &testimpact.BuildList{Moved: []testimpact.Moved{{Path: "example.com/drive", From: "v1.0.0"}}}, []string{"libs/z/go.mod"}, nil},
		// The selector that judges the change is itself built from the
		// tree under test: a module it links cannot be judged by it.
		{"a version moved under the selector itself", &testimpact.BuildList{Moved: []testimpact.Moved{driver}, Selector: []string{"example.com/other", "example.com/driver"}}, []string{"libs/z/go.mod"}, []string{"every test"}},
		{"a version moved that the selector does not link", &testimpact.BuildList{Moved: []testimpact.Moved{driver}, Selector: []string{"example.com/driverless"}}, []string{"libs/z/go.mod"}, []string{hold}},
		{"the lists could not be compared", &testimpact.BuildList{Problem: "go list -m all failed"}, []string{"libs/z/go.mod"}, []string{"every test"}},
		{"the workspace file itself", &testimpact.BuildList{}, []string{"go.work"}, []string{"every test"}},
		{"the workspace's sums", &testimpact.BuildList{}, []string{"go.work.sum"}, []string{"every test"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := reachFixture()
			m.SetLinked(map[string][]string{
				"e2e/host": {testimpact.FixturePrefix + "libs/p", "example.com/driver/pq"},
				"e2e/team": {testimpact.FixturePrefix + "libs/p", "example.com/driverless"},
			})
			var changes []testimpact.Change
			for _, file := range c.changed {
				changes = append(changes, testimpact.Change{Path: file, Status: 'M'})
			}
			plan := testimpact.Select(testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Source: source{old: tree, updated: tree}, Changes: changes, BuildList: c.build})
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Package+" "+pick.Name)
			}
			if plan.Mode == testimpact.ModeFull {
				got = []string{"every test"}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
		})
	}
	// A binary the map does not say the links of cannot be cleared: its
	// tests run when any version moved.
	m, tests, tree := reachFixture()
	m.SetLinked(map[string][]string{"e2e/host": {"example.com/other"}})
	plan := testimpact.Select(testimpact.Input{Config: fixtureConfig(t),
		Map: m, Tests: tests, Source: source{old: tree, updated: tree},
		Changes: []testimpact.Change{{Path: "libs/z/go.mod", Status: 'M'}}, BuildList: &testimpact.BuildList{Moved: []testimpact.Moved{driver}},
	})
	var got []string
	for _, pick := range plan.Picks {
		got = append(got, pick.Package+" "+pick.Name)
	}
	if want := []string{other, task}; !slices.Equal(got, want) {
		t.Errorf("picked %q, want %q: what the binary of e2e/team links is not in the map", got, want)
	}
}

// A module's root directory may hold tests: its go.mod beside them is no
// test data of theirs.
func TestAModuleFileIsNotTestDataOfThePackageBesideIt(t *testing.T) {
	t.Parallel()
	m, tests, tree := reachFixture()
	m.SetLinked(map[string][]string{"e2e/host": {}, "e2e/team": {}})
	for _, file := range []string{"e2e/host/go.mod", "e2e/host/go.sum"} {
		plan := testimpact.Select(testimpact.Input{Config: fixtureConfig(t),
			Map: m, Tests: tests, Source: source{old: tree, updated: tree},
			Changes: []testimpact.Change{{Path: file, Status: 'M'}}, BuildList: &testimpact.BuildList{},
		})
		if len(plan.Picks) != 0 || plan.Mode != testimpact.ModeEmpty {
			t.Errorf("%s changed, no version moved: plan = %s %+v, want empty", file, plan.Mode, plan.Picks)
		}
	}
}

// Generated code is not in the map's link lists until it is recorded: a
// version that moved together with a change to what code is generated from
// could reach a binary through code no list knows yet.
func TestAMovedVersionWithAChangeToGeneratedCodesInputsRunsEveryTest(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	moved := &testimpact.BuildList{Moved: []testimpact.Moved{{Path: "example.com/unused", To: "v0.1.0"}}}
	for _, file := range []string{
		"proto/example/rules/v1/step.proto", "libs/host/internal/store/queries/host.sql", "db/sqlc/host.yaml",
		"db/migrations/host/0002.sql", "tools/protolint/check.go", "tools/cmd/protolint/main.go",
	} {
		for _, build := range []*testimpact.BuildList{moved, {}} {
			m, tests, tree := reachFixture()
			m.SetLinked(map[string][]string{"e2e/host": {}, "e2e/team": {}})
			plan := testimpact.Select(testimpact.Input{Config: cfg,
				Map: m, Tests: tests, Source: source{old: tree, updated: tree},
				Changes: []testimpact.Change{{Path: "libs/z/go.mod", Status: 'M'}, {Path: file, Status: 'M'}}, BuildList: build,
			})
			// A proto file whose generated code this map does not know
			// runs every test by its own rule.
			if full := plan.Mode == testimpact.ModeFull; full != (len(build.Moved) > 0 || strings.HasSuffix(file, ".proto")) {
				t.Errorf("%s changed, %d versions moved: mode %s; want every test only with a version moved", file, len(build.Moved), plan.Mode)
			}
		}
	}
}
