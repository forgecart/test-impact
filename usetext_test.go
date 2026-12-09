// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// manyTests is a package of tests that all hold a database: a test file
// whose init function and TestMain every test runs first, a method of a
// test file one test calls, and as many tests as given, each with a helper
// of its own. It returns the map of its tests, built over dbFixture's
// catalog, and the tree.
func manyTests(count int) (*testimpact.Map, textSource) {
	var tests, helpers strings.Builder
	tests.WriteString("package db\n\nfunc TestFills(t *testing.T) { var k kit; k.Fill() }\n\nfunc TestQuiet(t *testing.T) {}\n")
	recorded := []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/db", Name: "TestFills", Passed: true, DB: &testimpact.DBUse{}}},
		{Test: testimpact.Test{Package: "e2e/db", Name: "TestQuiet", Passed: true, DB: &testimpact.DBUse{}}},
	}
	helpers.WriteString("package db\n")
	for i := range count {
		name := fmt.Sprintf("TestCase%03d", i)
		_, _ = fmt.Fprintf(&tests, "\nfunc %s(t *testing.T) { helper%03d(t) }\n", name, i)
		_, _ = fmt.Fprintf(&helpers, "\nfunc helper%03d(t *testing.T) { prepare(); helper%03d(t) }\n", i, (i+1)%count)
		recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/db", Name: name, Passed: true, DB: &testimpact.DBUse{}}})
	}
	tree := textSource{
		"e2e/db/kit_test.go": "package db\n\nvar rows = []string{\"INSERT INTO actors VALUES (1)\"}\n\n" +
			"func init() { register(prepare) }\n\nfunc prepare() { exec(\"DELETE FROM watched\") }\n\n" +
			"type kit struct{}\n\nfunc (kit) Fill() { exec(\"INSERT INTO tasks VALUES (1)\") }\n\n" +
			"func TestMain(m *testing.M) { start(rows) }\n",
		"e2e/db/cases_test.go":   tests.String(),
		"e2e/db/helpers_test.go": helpers.String(),
	}
	fixture, _ := dbFixture()
	m := testimpact.Build("c0", "e2e", nil, recorded, nil)
	m.Catalog = fixture.Catalog
	return m, tree
}

// Every test of a package takes what its TestMain and init functions name,
// and a test's helpers can name most of the package's test files. Each is
// read once for the whole package, not again for every test: a package of
// 756 tests and 43 test files with an init function or TestMain kept the
// recording of the map busy for hours.
func TestATestFilesInitAndTestMainAreReadOnceForEveryTest(t *testing.T) {
	t.Parallel()
	const count = 60
	m, tree := manyTests(count)
	walks := testimpact.NameUseWalks(fixtureConfig(t), m, tree)
	for _, test := range m.Tests {
		if test.Name == "TestFills" {
			continue
		}
		// TestQuiet runs only what every test runs: TestMain and init.
		if got, want := test.DB.Named, []string{"table public.actors", "table public.watched"}; !slices.Equal(got, want) {
			t.Errorf("%s names %q, want %q", test.Name, got, want)
		}
	}
	// One walk from each test function, one from init, one from TestMain.
	if got, want := walks, count+2+2; got != want {
		t.Errorf("walks of the text = %d, want %d", got, want)
	}
}

func TestAMethodOfATestFileIsFoundByItsNameAlone(t *testing.T) {
	t.Parallel()
	m, tree := manyTests(3)
	testimpact.NameUse(fixtureConfig(t), m, tree)
	for _, test := range m.Tests {
		if test.Name != "TestFills" {
			continue
		}
		if got, want := test.DB.Named, []string{"table public.actors", "table public.tasks", "table public.watched"}; !slices.Equal(got, want) {
			t.Errorf("TestFills names %q, want %q", got, want)
		}
		return
	}
	t.Fatalf("the map holds no TestFills: %+v", m.Tests)
}
