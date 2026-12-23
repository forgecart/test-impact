// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are test files of one module that change, and the
// jobs of the modules that build with their package: libs/a imports the package
// libs/b/x, libs/u imports libs/a, and libs/t imports libs/b/x in a test alone.

// testOfB is the test file of libs/b/x, which every commit holds.
const testOfB = "libs/b/x/x_test.go"

// testFileWorkspace is protoWorkspace with those imports. packages changes what
// go list says, as there.
func testFileWorkspace(t *testing.T, packages map[string]listedPackage) *clone {
	t.Helper()
	listed := map[string]listedPackage{
		"libs/a/x": {Imports: []string{"libs/b/x"}},
		"libs/b/x": {TestGoFiles: []string{"x_test.go"}},
		"libs/t/x": {TestImports: []string{"libs/b/x"}},
	}
	maps.Copy(listed, packages)
	c := protoWorkspace(t, listed)
	c.add(testOfB, "package x\n")
	return c
}

// changeTest changes the test file of libs/b/x.
func changeTest(c *clone) { c.change(testOfB, "package x\n\nfunc helper() {}\n") }

// The go command builds a test file into the test binary of its own directory
// alone, so a changed one keeps the job of its own module and no other.
func TestAChangedTestFileKeepsItsOwnModulesJobAlone(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		packages map[string]listedPackage
		edit     func(c *clone)
		want     []string // libs/b where it is empty
	}{
		{name: "one of the package", edit: changeTest},
		{
			name:     "its export_test.go",
			packages: map[string]listedPackage{"libs/b/x": {TestGoFiles: []string{"export_test.go", "x_test.go"}}},
			edit: func(c *clone) {
				c.add("libs/b/x/export_test.go", "package x\n")
				c.change("libs/b/x/export_test.go", "package x\n\nvar Run = run\n")
			},
		},
		{
			name:     "one of its external test package",
			packages: map[string]listedPackage{"libs/b/x": {XTestGoFiles: []string{"x_test.go"}}},
			edit: func(c *clone) {
				c.add(testOfB, "package x_test\n")
				c.change(testOfB, "package x_test\n\nvar more int\n")
			},
		},
		{
			name:     "a new one",
			packages: map[string]listedPackage{"libs/b/x": {TestGoFiles: []string{"more_test.go", "x_test.go"}}},
			edit:     func(c *clone) { c.change("libs/b/x/more_test.go", "package x\n") },
		},
		{name: "one that went", packages: map[string]listedPackage{"libs/b/x": {}}, edit: func(c *clone) { c.change(testOfB, "") }},
		{
			// The only Go file of its directory: a package came with it.
			name:     "a new one in a directory below the package, which held no Go file",
			packages: map[string]listedPackage{"libs/b/x/e2e": {TestGoFiles: []string{"flow_test.go"}}},
			edit:     func(c *clone) { c.change("libs/b/x/e2e/flow_test.go", "package e2e\n") },
		},
		{
			name: "one that went from there, and its package with it",
			edit: func(c *clone) {
				c.add("libs/b/x/e2e/flow_test.go", "package e2e\n")
				c.change("libs/b/x/e2e/flow_test.go", "")
			},
		},
		{
			name:     "one that moved to another package of its module",
			packages: map[string]listedPackage{"libs/b/x": {}, "libs/b/y": {TestGoFiles: []string{"x_test.go"}}},
			edit: func(c *clone) {
				c.add("libs/b/y/y.go", "package y\n")
				c.change(testOfB, "")
				c.change("libs/b/y/x_test.go", "package y\n")
			},
		},
		{
			name:     "one that moved to a package of another module",
			packages: map[string]listedPackage{"libs/b/x": {}, "libs/c/x": {TestGoFiles: []string{"x_test.go"}}},
			edit:     func(c *clone) { c.change(testOfB, ""); c.change("libs/c/x/x_test.go", "package x\n") },
			want:     []string{"libs/b", "libs/c"},
		},
		{
			name: "one that a test file of the package embeds",
			edit: func(c *clone) {
				c.add("libs/b/x/sources_test.go", "package x\n\nimport \"embed\"\n\n//go:embed *_test.go\nvar sources embed.FS\n")
				changeTest(c)
			},
		},
		{
			name: "one beside files that the package embeds",
			edit: func(c *clone) {
				c.add("libs/b/x/x.go", "package x\n\nimport \"embed\"\n\n//go:embed *.json all:data\nvar data embed.FS\n")
				changeTest(c)
			},
		},
		{
			name: "one that names a generator's call and holds none",
			edit: func(c *clone) {
				c.change(testOfB, "package x\n\n// The line //go:generate mockgen stands in tools.go.\n")
			},
		},
		{
			name: "one of a repository with symbolic links to other files",
			edit: func(c *clone) {
				c.symlinks = []string{"libs/a/x/rows.json", "libs/a/b"}
				c.add("libs/a/x/rows.json", "../../b/x/rows.json")
				c.add("libs/a/b", "../b/x")
				c.add("libs/a/x/name.txt", "../../b/x/x_test.go") // no link: a file that says so
				changeTest(c)
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := testFileWorkspace(t, c.packages)
			c.edit(r)
			want := c.want
			if want == nil {
				want = []string{"libs/b"}
			}
			if got, log := jobsKept(t, r, nil); !slices.Equal(got, want) {
				t.Errorf("the jobs that stay are %q, want %q\n%v", got, want, log)
			}
		})
	}
}

// A test file that something reads as more than a test of its package, or may,
// keeps the jobs of the modules that build with the package, as any other file
// in or under it does.
func TestATestFileThatIsMoreThanATestKeepsTheJobsThatBuildWithItsPackage(t *testing.T) {
	t.Parallel()
	const (
		stays    = " changed, in the package libs/b/x that the module builds with"
		noTest   = stays + ": go list names it as no test file of a package that loads"
		wasNone  = stays + ": it was no test file of a package"
		embeds   = stays + ": the package embeds it (//go:embed "
		generate = "//go:generate go run ../gen -in x_test.go -out made.go\n"
	)
	// embed is a Go file of libs/b/x with a //go:embed directive.
	embed := func(patterns string) string {
		return "package x\n\nimport \"embed\"\n\n//go:embed " + patterns + "\nvar files embed.FS\n"
	}
	// below is a test file in a directory under libs/b/x, a package of its own.
	const below = "libs/b/x/cases/one_test.go"
	withBelow := map[string]listedPackage{"libs/b/x/cases": {TestGoFiles: []string{"one_test.go"}}}
	changeBelow := func(c *clone) {
		c.add(below, "package cases\n")
		c.change(below, "package cases\n\nvar more int\n")
	}
	cases := []struct {
		name     string
		packages map[string]listedPackage
		edit     func(c *clone)
		want     []string // libs/a, libs/b, libs/t and libs/u where it is empty
		why      string   // the end of what the log says of the job of libs/a
	}{
		// The package embeds it.
		{name: "the package embeds every file beside it", edit: func(c *clone) { c.add("libs/b/x/x.go", embed("*")); changeTest(c) }, why: testOfB + embeds + "*)"},
		{name: "the package embeds it by a name in quotes", edit: func(c *clone) { c.add("libs/b/x/x.go", embed("a.txt \"x_test.go\"")); changeTest(c) }, why: embeds + "x_test.go)"},
		{
			name: "the package embeds the directory it lies in", packages: maps.Clone(withBelow),
			edit: func(c *clone) { c.add("libs/b/x/x.go", embed("cases")); changeBelow(c) }, why: below + embeds + "cases)",
		},
		{
			name: "the package embeds every file of that directory", packages: maps.Clone(withBelow),
			edit: func(c *clone) { c.add("libs/b/x/x.go", embed("all:cases")); changeBelow(c) }, why: embeds + "all:cases)",
		},
		{
			name: "a package above its own embeds it, and the module builds with both",
			packages: map[string]listedPackage{
				"libs/a/x":       {Imports: []string{"libs/b/x", "libs/b/x/cases"}},
				"libs/b/x/cases": {TestGoFiles: []string{"one_test.go"}},
			},
			edit: func(c *clone) {
				c.add("libs/b/x/x.go", embed("cases"))
				c.add("libs/b/x/cases/cases.go", "package cases\n")
				changeBelow(c)
			}, why: below + embeds + "cases)",
		},
		{
			name: "a new one that the package embeds", packages: maps.Clone(withBelow),
			edit: func(c *clone) { c.add("libs/b/x/x.go", embed("*/*.go")); c.change(below, "package cases\n") }, why: embeds + "*/*.go)",
		},
		{name: "one that went, which the package still asks for", packages: map[string]listedPackage{"libs/b/x": {}}, edit: func(c *clone) { c.add("libs/b/x/x.go", embed("x_test.go")); c.change(testOfB, "") }, why: embeds + "x_test.go)"},
		{
			name: "the package embeds it under a build constraint", packages: map[string]listedPackage{"libs/b/x": {TestGoFiles: []string{"x_test.go"}, IgnoredGoFiles: []string{"slow.go"}}},
			edit: func(c *clone) { c.add("libs/b/x/slow.go", "//go:build slow\n\n"+embed("*.go")); changeTest(c) }, why: embeds + "*.go)",
		},
		{
			name: "a Go file of the package does not parse, so what it embeds is not known",
			edit: func(c *clone) { c.add("libs/b/x/half.go", "package x\n\nfunc {\n"); changeTest(c) }, why: stays + ": the package may embed it: libs/b/x/half.go does not parse",
		},
		{
			name:     "the package is generated, so what it embeds is not known",
			packages: map[string]listedPackage{"libs/a/x": {Imports: []string{"libs/b/made"}}, "libs/b/made": {TestGoFiles: []string{"made_test.go"}}},
			edit: func(c *clone) {
				c.add("libs/b/made/made_test.go", "package made\n")
				c.change("libs/b/made/made_test.go", "package made\n\nvar more int\n")
			},
			want: []string{"libs/a", "libs/b", "libs/u"},
			why:  "libs/b/made/made_test.go changed, in the package libs/b/made that the module builds with: the package may embed it: none of its code is in the tree",
		},
		{
			name:     "a part of the package may be generated",
			packages: map[string]listedPackage{"libs/a/x": {Imports: []string{"libs/b/gen"}}, "libs/b/gen": {TestGoFiles: []string{"gen_test.go"}}},
			edit: func(c *clone) {
				c.add("libs/b/gen/doc.go", "package gen\n")
				c.change("libs/b/gen/gen_test.go", "package gen\n")
			},
			want: []string{"libs/a", "libs/b", "libs/u"},
			why:  "the package may embed it: the config's generated.dirs names its directory, and generated code is not in the tree",
		},

		// Named so, and no test file the go command builds.
		{name: "one in testdata", edit: func(c *clone) { c.change("libs/b/x/testdata/case_test.go", "package x\n") }, why: noTest},
		{name: "one in a directory whose name starts with an underscore", edit: func(c *clone) { c.change("libs/b/x/_old/x_test.go", "package x\n") }, why: noTest},
		{name: "one in a directory whose name starts with a dot", edit: func(c *clone) { c.change("libs/b/x/.old/x_test.go", "package x\n") }, why: noTest},
		{name: "one whose name starts with an underscore", edit: func(c *clone) { c.change("libs/b/x/_x_test.go", "package x\n") }, why: noTest},
		{
			name: "one that a build constraint leaves out", packages: map[string]listedPackage{"libs/b/x": {TestGoFiles: []string{"x_test.go"}, IgnoredGoFiles: []string{"slow_test.go"}}},
			edit: func(c *clone) { c.change("libs/b/x/slow_test.go", "//go:build slow\n\npackage x\n") }, why: noTest,
		},
		{
			// It has a directory of its own, which go list names for it.
			name: "a template", packages: map[string]listedPackage{"libs/b/x/cases": {TestGoFiles: []string{"one_test.go"}, Error: &struct{ Err string }{"expected 'IDENT', found '{'"}}},
			edit: func(c *clone) { c.change(below, "package {{.Name}}\n") }, why: noTest,
		},
		{name: "one that went from testdata", edit: func(c *clone) {
			c.add("libs/b/x/testdata/case_test.go", "package x\n")
			c.change("libs/b/x/testdata/case_test.go", "")
		}, why: wasNone},
		{name: "a template that went", edit: func(c *clone) { c.add(below, "package {{.Name}}\n"); c.change(below, "") }, why: wasNone},
		{
			name: "a template that became a test file", packages: maps.Clone(withBelow),
			edit: func(c *clone) { c.add(below, "package {{.Name}}\n"); c.change(below, "package cases\n") }, why: wasNone,
		},

		// The go command reads the head of every test file of a package it loads.
		{
			name:     "one of another package, with which no importer builds",
			packages: map[string]listedPackage{"libs/b/x": {TestGoFiles: []string{"x_test.go"}, Error: &struct{ Err string }{"found packages x (x.go) and y (x_test.go) in libs/b/x"}}},
			edit:     func(c *clone) { c.change(testOfB, "package y\n") }, why: testOfB + noTest,
		},

		// A renamed file is the change of both its names.
		{
			name: "a Go file that became a test file", packages: map[string]listedPackage{"libs/b/x": {TestGoFiles: []string{"more_test.go", "x_test.go"}}},
			edit: func(c *clone) {
				c.add("libs/b/x/more.go", "package x\n")
				c.change("libs/b/x/more_test.go", "package x\n")
				c.change("libs/b/x/more.go", "")
			}, why: "libs/b/x/more.go" + stays,
		},
		{
			name: "a test file that became a Go file", packages: map[string]listedPackage{"libs/b/x": {}},
			edit: func(c *clone) { c.change(testOfB, ""); c.change("libs/b/x/y.go", "package x\n") }, why: "libs/b/x/y.go" + stays,
		},

		// Code is generated from it.
		{
			name: "one the config names as what code is generated from", packages: map[string]listedPackage{"libs/b/x/internal/store/queries": {TestGoFiles: []string{"rows_test.go"}}},
			edit: func(c *clone) { c.change("libs/b/x/internal/store/queries/rows_test.go", "package queries\n") }, why: stays + ": the config says that code is generated from it",
		},
		{name: "a generator runs in its package", edit: func(c *clone) { c.add("libs/b/x/x.go", "package x\n\n"+generate); changeTest(c) }, why: stays + ": a //go:generate line of libs/b/x/x.go may read it"},
		{name: "it runs a generator", edit: func(c *clone) { c.change(testOfB, "package x\n\n"+generate) }, why: "a //go:generate line of " + testOfB + " may read it"},
		{name: "it ran a generator", edit: func(c *clone) { c.add(testOfB, "package x\n\n"+generate); changeTest(c) }, why: "a //go:generate line of " + testOfB + " may read it"},
		{
			name: "a generator runs in its directory, below the package", packages: maps.Clone(withBelow),
			edit: func(c *clone) { c.add("libs/b/x/cases/doc.go", "package cases\n\n"+generate); changeBelow(c) }, why: "a //go:generate line of libs/b/x/cases/doc.go may read it",
		},
		{
			name: "a generator runs in the package, above its directory", packages: maps.Clone(withBelow),
			edit: func(c *clone) { c.add("libs/b/x/x.go", "package x\n\n"+generate); changeBelow(c) }, why: "a //go:generate line of libs/b/x/x.go may read it",
		},

		// It is a file of another package too, or an input of another module.
		{
			name: "a symbolic link leads to it",
			edit: func(c *clone) {
				c.symlinks = []string{"libs/a/x/shared_test.go"}
				c.add("libs/a/x/shared_test.go", "../../b/x/x_test.go")
				changeTest(c)
			}, why: stays + ": the symbolic link libs/a/x/shared_test.go may lead to it",
		},
		{
			name: "git does not list the symbolic links",
			edit: func(c *clone) { c.brokenTree = "-z " + secondCommit; changeTest(c) }, why: stays + ": the symbolic links of the tree could not be listed",
		},
		{
			name: "the project file of a module names it as an input",
			edit: func(c *clone) {
				c.add("libs/a/project.json", `{"targets": {"test": {"inputs": ["goModule", "{workspaceRoot}/libs/b/x/*_test.go"]}}}`)
				changeTest(c)
			}, want: []string{"libs/a", "libs/b"}, why: testOfB + " changed, an input its project file names",
		},
		{
			name: "a Go file of the package changed too",
			edit: func(c *clone) { changeTest(c); c.change("libs/b/x/x.go", "package x\n\nvar more int\n") }, why: "libs/b/x/x.go" + stays,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := testFileWorkspace(t, c.packages)
			c.edit(r)
			want := c.want
			if want == nil {
				want = []string{"libs/a", "libs/b", "libs/t", "libs/u"}
			}
			got, log := jobsKept(t, r, nil)
			if !slices.Equal(got, want) {
				t.Errorf("the jobs that stay are %q, want %q\n%v", got, want, log)
			}
			if !strings.HasSuffix(log["libs/a"], c.why) {
				t.Errorf("the job of libs/a stays with %q, want it to end with %q", log["libs/a"], c.why)
			}
		})
	}
}

// A changed test file of another module leaves each module worth a map and a
// plan: the plan alone says whether a test of the module opened the file.
func TestATestThatOpenedATestFileOfAnotherModuleKeepsItsModulesJob(t *testing.T) {
	t.Parallel()
	r := testFileWorkspace(t, nil)
	r.add("libs/a/x/x_test.go", "package x\n\nfunc TestX(t *testing.T) {}\n")
	changeTest(r)
	r.history = []string{mapsCommit, firstCommit, secondCommit}
	dir := t.TempDir()
	matrix := filepath.Join(dir, "matrix.json")
	data, err := json.Marshal(r.jobs())
	if err != nil {
		t.Fatalf("write the matrix: %v", err)
	}
	if err := os.WriteFile(matrix, data, 0o600); err != nil {
		t.Fatalf("write the matrix: %v", err)
	}
	run := func(args ...string) string {
		t.Helper()
		var stdout bytes.Buffer
		if err := r.do(&stdout, args...); err != nil {
			t.Fatalf("%s: %v\n%s", args[0], err, stdout.String())
		}
		return stdout.String()
	}
	if got, want := run("prune", "-candidates", "-root", r.root, "-matrix", matrix, "-mode", "on", "-base", firstCommit, "-head", secondCommit), "apps/fleetctl\nlibs/a\nlibs/c\nlibs/d\nlibs/s\nlibs/t\nlibs/u\n"; got != want {
		t.Errorf("the candidates are %q, want %q", got, want)
	}
	for _, c := range []struct {
		name string
		read []string // what the test of libs/a opened when it was recorded
		want string   // part of what prune says of the job of libs/a
	}{
		{"it opened another file of the module", []string{"libs/b/x/rows.json"}, "left out of the matrix: libs/a: the change reaches none of its code"},
		{"it opened the test file", []string{testOfB}, "stays in the matrix: libs/a: the plan of its tests is picked, 1 picked of 1"},
	} {
		m := r.recording("libs/a", nil)
		m.Tests[0].Read = c.read
		if err := os.Rename(r.writeMap("map", m), filepath.Join(dir, "libs-a.json.gz")); err != nil {
			t.Fatalf("place the map: %v", err)
		}
		run("plan", "-root", r.root, "-module", "libs/a", "-map", filepath.Join(dir, "libs-a.json.gz"), "-base", firstCommit, "-head", secondCommit, "-out", filepath.Join(dir, testimpact.Slug("libs/a")+".plan.json"))
		if got := run("prune", "-root", r.root, "-matrix", matrix, "-plans", dir, "-maps", dir, "-mode", "on", "-base", firstCommit, "-head", secondCommit, "-out", filepath.Join(dir, "outputs")); !strings.Contains(got, "testimpact: "+c.want) {
			t.Errorf("%s: prune says\n%swant it to say %q", c.name, got, c.want)
		}
	}
}
