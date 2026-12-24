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

// The cases of this file are Go files of one module that change and are no code
// of the package libs/b/x, a test file of it or a file in a directory below, and
// the jobs of the modules that build with that package: libs/a imports it, libs/u
// imports libs/a, and libs/t imports it in a test alone.

// testOfB is the test file of libs/b/x, which every commit holds.
const testOfB = "libs/b/x/x_test.go"

// testFileWorkspace is protoWorkspace with those imports. packages changes what
// go list says, as there; of libs/b/x it says that the go command builds x.go,
// where a case says nothing of the package's code.
func testFileWorkspace(t *testing.T, packages map[string]listedPackage) *clone {
	t.Helper()
	listed := map[string]listedPackage{
		"libs/a/x": {Imports: []string{"libs/b/x"}},
		"libs/b/x": {TestGoFiles: []string{"x_test.go"}},
		"libs/t/x": {TestImports: []string{"libs/b/x"}},
	}
	maps.Copy(listed, packages)
	if p := listed["libs/b/x"]; len(p.GoFiles)+len(p.CgoFiles)+len(p.IgnoredGoFiles) == 0 {
		p.GoFiles = []string{"x.go"}
		listed["libs/b/x"] = p
	}
	c := protoWorkspace(t, listed)
	c.add(testOfB, "package x\n")
	return c
}

// changeTest changes the test file of libs/b/x.
func changeTest(c *clone) { c.change(testOfB, "package x\n\nfunc helper() {}\n") }

// importing is a Go file of package x that imports the paths.
func importing(paths ...string) string {
	return "package x\n\nimport (\n\t\"" + strings.Join(paths, "\"\n\t\"") + "\"\n)\n"
}

// replacing makes the go.mod of libs/a replace the module libs/b by what is given.
func replacing(c *clone, by string) {
	c.add("libs/a/go.mod", "module "+fixturePrefix+"libs/a\n\ngo 1.27\n\nrequire "+fixturePrefix+"libs/b v0.0.0\n\nreplace "+fixturePrefix+"libs/b => "+by+"\n")
}

// toolLine is the go.mod of a module, with a tool line that names a package of
// the workspace.
func toolLine(module, program string) string {
	return "module " + fixturePrefix + module + "\n\ngo 1.27\n\ntool " + fixturePrefix + program + "\n"
}

// inWork adds a line to go.work.
func inWork(c *clone, line string) {
	c.add("go.work", c.blobs[secondCommit+":go.work"]+"\n"+line+"\n")
}

// requires is a line of go mod graph: one module of the prefix requires another.
func requires(module, other string) string {
	return fixturePrefix + module + " " + fixturePrefix + other + "\n"
}

// The go command builds a package from the Go files of its own directory, and a
// test file into the test binary of that directory alone. So a changed one of
// these keeps the job of its own module and no other.
func TestAChangedGoFileThatIsNoCodeOfThePackageKeepsItsOwnModulesJobAlone(t *testing.T) {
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
			name:     "one of a package whose code calls C, and holds a file for another system",
			packages: map[string]listedPackage{"libs/b/x": {CgoFiles: []string{"x.go"}, IgnoredGoFiles: []string{"x_windows.go"}, TestGoFiles: []string{"x_test.go"}}},
			edit:     func(c *clone) { c.add("libs/b/x/x_windows.go", "package x\n"); changeTest(c) },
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
			name: "one of a directory below the package that holds code too", packages: map[string]listedPackage{"libs/b/x/cases": {GoFiles: []string{"cases.go"}, TestGoFiles: []string{"one_test.go"}}},
			edit: func(c *clone) {
				c.add("libs/b/x/cases/cases.go", "package cases\n")
				c.add("libs/b/x/cases/one_test.go", "package cases\n")
				c.change("libs/b/x/cases/one_test.go", "package cases\n\nvar more int\n")
			},
		},
		{
			name: "code of a package below", packages: map[string]listedPackage{"libs/b/x/cases": {GoFiles: []string{"cases.go"}}},
			edit: func(c *clone) {
				c.add("libs/b/x/cases/cases.go", "package cases\n")
				c.change("libs/b/x/cases/cases.go", "package cases\n\nvar more int\n")
			},
		},
		{name: "code of a new package below", packages: map[string]listedPackage{"libs/b/x/cases": {GoFiles: []string{"cases.go"}}}, edit: func(c *clone) { c.change("libs/b/x/cases/cases.go", "package cases\n") }},
		{
			name: "code of a package below that went",
			edit: func(c *clone) {
				c.add("libs/b/x/cases/cases.go", "package cases\n")
				c.change("libs/b/x/cases/cases.go", "")
			},
		},
		{
			name: "code of a package below, whose module go.work and the go.mod of another replace by its directory",
			edit: func(c *clone) {
				inWork(c, "replace "+fixturePrefix+"libs/b => ./libs/b")
				replacing(c, "../b")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			},
		},
		{
			name: "a test file beside the code, whose module a replace takes in by another path",
			edit: func(c *clone) {
				inWork(c, "replace example.org/old => ./libs/b")
				changeTest(c)
			},
		},
		{
			name: "code of a package below, beside a program that a tool line names",
			edit: func(c *clone) {
				c.add("libs/b/go.mod", toolLine("libs/b", "libs/b/x/cmd/say"))
				c.add("libs/b/x/cmd/say/main.go", "package main\n")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			},
		},
		{
			// The files of a module that go.work does not use speak for that
			// module alone, and those of libs/c take in nothing whose imports
			// are not read.
			name: "code of a package below, in a repository with other files of modules that say nothing of its own",
			edit: func(c *clone) {
				c.add("e2e/go.mod", "module "+fixturePrefix+"e2e\n\ngo 1.27\n\nreplace "+fixturePrefix+"libs/b => ../libs/b\n")
				c.add("tools/go.mod", toolLine("tools", "tools/say"))
				c.add("tools/say/main.go", "package main\n")
				c.add("libs/c/lint.mod", "module "+fixturePrefix+"libs/c\n\ngo 1.27\n\ntool example.org/lint\n\nreplace example.org/more => example.org/fork v1.0.0\n")
				c.add("third/copy/go.mod", "module copy\n\ngo 1.27\n\nreplace example.org/more => ../more\n") // more is not there
				c.add("third/copy/go.work", "go 1.27\n\nuse (\n\t.\n\t../more\n)\n")
				c.add("libs/c/go.work", "go 1.27\n\nuse (\n\t.\n\t../b\n)\n")
				c.add("libs/c/x/testdata/bad/go.mod", "module {{.Name}} {{.Version}}\n")
				c.add("libs/c/theme.mod", "M.K. 4CHN\n")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			},
		},
		{
			// The modules that go mod graph names are of go.work, or require none
			// of it: go.work does not use third/lib.
			name: "code of a package below, beside a tool line that names a program of another repository",
			edit: func(c *clone) {
				c.add("libs/c/go.mod", "module "+fixturePrefix+"libs/c\n\ngo 1.27\n\ntool golang.org/x/tools/cmd/stringer\n")
				c.graph = requires("libs/a", "libs/b@v0.0.0") + requires("libs/b@v0.0.0", "libs/c@v0.0.0") +
					fixturePrefix + "libs/c golang.org/x/tools@v0.30.0\ngolang.org/x/tools@v0.30.0 " + fixturePrefix + "third/lib@v1.0.0\n"
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			},
		},
		{
			name: "code of a package below, in a repository with symbolic links to other directories",
			edit: func(c *clone) {
				c.symlinks = []string{"libs/a/c", "libs/a/root"}
				c.add("libs/a/c", "../c/y")
				c.add("libs/a/root", "/") // a go.mod lies in the way of any import through it
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			},
		},
		// The go command passes over these directories, and no package is built
		// from what lies in them.
		{name: "a test file in testdata", edit: func(c *clone) { c.change("libs/b/x/testdata/case_test.go", "package x\n") }},
		{name: "code in testdata", edit: func(c *clone) { c.change("libs/b/x/testdata/src/case.go", "package {{.Name}}\n") }},
		{name: "one in a directory whose name starts with an underscore", edit: func(c *clone) { c.change("libs/b/x/_old/x_test.go", "package x\n") }},
		{name: "one in a directory whose name starts with a dot", edit: func(c *clone) { c.change("libs/b/x/.old/x.go", "package x\n") }},
		{
			// Its own package breaks with it, and no other: the module of the
			// file shows it.
			name: "a template in a directory below", packages: map[string]listedPackage{"libs/b/x/cases": {TestGoFiles: []string{"one_test.go"}, Error: &struct{ Err string }{"expected 'IDENT', found '{'"}}},
			edit: func(c *clone) { c.change("libs/b/x/cases/one_test.go", "package {{.Name}}\n") },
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
			// It holds the line in the commit of the maps, and no longer before the change.
			name: "one of a repository that ran a generator once",
			edit: func(c *clone) {
				c.went("libs/c/x/doc.go", "package x\n\n//go:generate mockgen\n")
				c.add("docs/generate.md", "//go:generate mockgen\n") // no Go file
				c.add("docs/more.md", "//go:generate mockgen\n")
				c.change("docs/more.md", "none\n")
				changeTest(c)
			},
		},
		// go mod tidy reads of another module what a replace of the go.mod
		// names, and of a Go file what it imports from other modules.
		{name: "one that imports another module than before, of a module that no go.mod replaces", edit: func(c *clone) { c.change(testOfB, importing("golang.org/x/mod/semver")) }},
		{name: "the same, where a go.mod replaces its module by a version", edit: func(c *clone) {
			replacing(c, "example.com/fork v1.0.0")
			c.change(testOfB, importing("golang.org/x/mod/semver"))
		}},
		{name: "the same, where a go.mod replaces its module by another directory", edit: func(c *clone) { replacing(c, "../c"); c.change(testOfB, importing("golang.org/x/mod/semver")) }},
		{
			name: "one that imports the same modules as before, and another package of the standard library",
			edit: func(c *clone) {
				replacing(c, "../b")
				c.add(testOfB, importing("golang.org/x/mod/semver", "strings"))
				c.change(testOfB, importing("os", "golang.org/x/mod/semver", "golang.org/x/mod/semver"))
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

// One that more than its own package takes, or may, keeps the jobs of the modules
// that build with the package, as any other file in or under it does.
func TestAGoFileThatMoreThanItsOwnPackageTakesKeepsTheJobsThatBuildWithThePackage(t *testing.T) {
	t.Parallel()
	const (
		stays    = " changed, in the package libs/b/x that the module builds with"
		noTest   = stays + ": go list names it as no test file of a package whose code loads"
		wasNone  = stays + ": it was no test file of a package"
		embeds   = stays + ": the package embeds it (//go:embed "
		generate = "//go:generate go run ../gen -in x_test.go -out made.go\n"
		reads    = " has a //go:generate line, which may read it"
		tidies   = stays + ": it imports other packages than before, which go mod tidy of the module reads: its go.mod replaces libs/b"
		takesIn  = " takes in a module whose imports are not read, and which may import its package"
		mayBuild = " may build with its package, and go tool may run it here"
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
				"libs/b/x/cases": {GoFiles: []string{"cases.go"}, TestGoFiles: []string{"one_test.go"}},
			},
			edit: func(c *clone) {
				c.add("libs/b/x/x.go", embed("cases"))
				c.add("libs/b/x/cases/cases.go", "package cases\n")
				changeBelow(c)
			}, why: below + embeds + "cases)",
		},
		{
			name: "the package embeds the directory of a package below, whose code changed", packages: map[string]listedPackage{"libs/b/x/cases": {GoFiles: []string{"cases.go"}}},
			edit: func(c *clone) {
				c.add("libs/b/x/x.go", embed("cases"))
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + embeds + "cases)",
		},
		{
			name: "the package embeds its testdata", edit: func(c *clone) {
				c.add("libs/b/x/x.go", embed("testdata/*"))
				c.change("libs/b/x/testdata/case.go", "package x\n")
			}, why: embeds + "testdata/*)",
		},
		{
			name: "a new one that the package embeds", packages: maps.Clone(withBelow),
			edit: func(c *clone) { c.add("libs/b/x/x.go", embed("*/*.go")); c.change(below, "package cases\n") }, why: embeds + "*/*.go)",
		},
		{name: "one that went, which the package still asks for", packages: map[string]listedPackage{"libs/b/x": {}}, edit: func(c *clone) { c.add("libs/b/x/x.go", embed("x_test.go")); c.change(testOfB, "") }, why: embeds + "x_test.go)"},
		{
			name: "the package embeds it under a build constraint", packages: map[string]listedPackage{"libs/b/x": {GoFiles: []string{"x.go"}, IgnoredGoFiles: []string{"slow.go"}, TestGoFiles: []string{"x_test.go"}}},
			edit: func(c *clone) { c.add("libs/b/x/slow.go", "//go:build slow\n\n"+embed("*.go")); changeTest(c) }, why: embeds + "*.go)",
		},
		{
			name: "a Go file of the package does not parse, so what it embeds is not known",
			edit: func(c *clone) { c.add("libs/b/x/half.go", "package x\n\nfunc {\n"); changeTest(c) }, why: stays + ": the package may embed it: libs/b/x/half.go does not parse",
		},
		{
			name:     "the package is generated, so what it embeds is not known",
			packages: map[string]listedPackage{"libs/a/x": {Imports: []string{"libs/b/made"}}, "libs/b/made": {TestGoFiles: []string{"made_test.go"}}},
			edit:     func(c *clone) { c.change("libs/b/made/cases/cases.go", "package cases\n") },
			want:     []string{"libs/a", "libs/b", "libs/u"},
			why:      "libs/b/made/cases/cases.go changed, in the package libs/b/made that the module builds with: the package may embed it: none of its code is in the tree",
		},
		{
			name:     "a part of the package may be generated",
			packages: map[string]listedPackage{"libs/a/x": {Imports: []string{"libs/b/gen"}}, "libs/b/gen": {GoFiles: []string{"doc.go"}, TestGoFiles: []string{"gen_test.go"}}},
			edit: func(c *clone) {
				c.add("libs/b/gen/doc.go", "package gen\n")
				c.change("libs/b/gen/gen_test.go", "package gen\n")
			},
			want: []string{"libs/a", "libs/b", "libs/u"},
			why:  "the package may embed it: the config's generated.dirs names its directory, and generated code is not in the tree",
		},

		// Named so, and no test file the go command builds.
		{name: "one whose name starts with an underscore", edit: func(c *clone) { c.change("libs/b/x/_x_test.go", "package x\n") }, why: noTest},
		{
			name: "one that a build constraint leaves out", packages: map[string]listedPackage{"libs/b/x": {GoFiles: []string{"x.go"}, IgnoredGoFiles: []string{"slow_test.go"}, TestGoFiles: []string{"x_test.go"}}},
			edit: func(c *clone) { c.change("libs/b/x/slow_test.go", "//go:build slow\n\npackage x\n") }, why: noTest,
		},
		{name: "one that went, whose name starts with an underscore", edit: func(c *clone) { c.add("libs/b/x/_x_test.go", "package x\n"); c.change("libs/b/x/_x_test.go", "") }, why: wasNone},
		{name: "a template that became a test file", edit: func(c *clone) { c.add(testOfB, "package {{.Name}}\n"); c.change(testOfB, "package x\n") }, why: wasNone},
		{name: "a template that went", packages: map[string]listedPackage{"libs/b/x": {}}, edit: func(c *clone) { c.add(testOfB, "package {{.Name}}\n"); c.change(testOfB, "") }, why: wasNone},

		// The go command reads the head of every test file of a package it loads.
		{
			name:     "one of another package, with which no importer builds",
			packages: map[string]listedPackage{"libs/b/x": {TestGoFiles: []string{"x_test.go"}, Error: &struct{ Err string }{"found packages x (x.go) and y (x_test.go) in libs/b/x"}}},
			edit:     func(c *clone) { c.change(testOfB, "package y\n") }, why: testOfB + noTest,
		},
		{
			// go list says nothing of that package clause: the code it does not
			// fit is built with a tag or for another system.
			name:     "one of a package all of whose code lies behind a build constraint",
			packages: map[string]listedPackage{"libs/b/x": {TestGoFiles: []string{"x_test.go"}, IgnoredGoFiles: []string{"more_test.go", "x.go"}}},
			edit: func(c *clone) {
				c.add("libs/b/x/more_test.go", "//go:build slow\n\npackage x\n")
				c.change(testOfB, "package y\n")
			}, why: testOfB + noTest,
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
		{name: "a generator runs in its package", edit: func(c *clone) { c.add("libs/b/x/x.go", "package x\n\n"+generate); changeTest(c) }, why: testOfB + stays + ": libs/b/x/x.go" + reads},
		{name: "it runs a generator", edit: func(c *clone) { c.change(testOfB, "package x\n\n"+generate) }, why: stays + ": " + testOfB + reads},
		{name: "it ran a generator", edit: func(c *clone) { c.add(testOfB, "package x\n\n"+generate); changeTest(c) }, why: stays + ": " + testOfB + reads},
		{name: "a generator runs in another module", edit: func(c *clone) { c.add("libs/c/x/doc.go", "package x\n\n"+generate); changeTest(c) }, why: stays + ": libs/c/x/doc.go" + reads},
		{name: "a generator runs behind a build constraint", edit: func(c *clone) {
			c.add("libs/c/x/doc.go", "//go:build generate\n\npackage x\n\n"+generate)
			changeTest(c)
		}, why: stays + ": libs/c/x/doc.go" + reads},
		{
			name: "a generator ran in another module, and its line went with the change",
			edit: func(c *clone) {
				c.add("libs/c/x/doc.go", "package x\n\n"+generate)
				c.change("libs/c/x/doc.go", "package x\n")
				changeTest(c)
			}, want: []string{"libs/a", "libs/b", "libs/c", "libs/t", "libs/u"}, why: stays + ": libs/c/x/doc.go" + reads,
		},
		{
			name: "a generator runs somewhere, and code of a package below changed",
			edit: func(c *clone) {
				c.add("libs/c/x/doc.go", "package x\n\n"+generate)
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			},
			why: "libs/b/x/cases/cases.go" + stays + ": libs/c/x/doc.go" + reads,
		},
		{name: "git does not search the tree", edit: func(c *clone) { c.brokenGrep = true; changeTest(c) }, why: stays + ": the tree could not be searched for a //go:generate line, which may read it"},

		// go mod tidy of a module that takes libs/b from its directory counts
		// what the test files there import.
		{
			name: "it imports another module, and a go.mod replaces its own",
			edit: func(c *clone) { replacing(c, "../b"); c.change(testOfB, importing("golang.org/x/mod/semver")) }, want: []string{"libs/a", "libs/b"}, why: testOfB + tidies,
		},
		{
			name: "it imports another module, and a go.mod replaces its own by an absolute path",
			edit: func(c *clone) { replacing(c, "/libs/b"); c.change(testOfB, importing("golang.org/x/mod/semver")) }, want: []string{"libs/a", "libs/b"}, why: testOfB + tidies,
		},
		{
			name: "it imports another module, and a go.mod replaces its own by a path that leaves the tree",
			edit: func(c *clone) {
				replacing(c, "../../../repo/libs/b")
				c.change(testOfB, importing("golang.org/x/mod/semver"))
			}, want: []string{"libs/a", "libs/b"}, why: testOfB + tidies,
		},
		{
			name: "it imports another module no longer",
			edit: func(c *clone) {
				replacing(c, "../b")
				c.add(testOfB, importing("os", "golang.org/x/mod/semver"))
				c.change(testOfB, importing("os"))
			}, want: []string{"libs/a", "libs/b"}, why: testOfB + tidies,
		},
		{
			name: "it went, and what it imported with it", packages: map[string]listedPackage{"libs/b/x": {}},
			edit: func(c *clone) {
				replacing(c, "../b")
				c.add(testOfB, importing("golang.org/x/mod/semver"))
				c.change(testOfB, "")
			}, want: []string{"libs/a", "libs/b"}, why: testOfB + tidies,
		},
		{
			name: "code of a package below, which a test of the package may import, imports another module",
			edit: func(c *clone) {
				replacing(c, "../b")
				c.change("libs/b/x/cases/cases.go", importing("golang.org/x/mod/semver"))
			}, want: []string{"libs/a", "libs/b"}, why: "libs/b/x/cases/cases.go" + tidies,
		},

		// It is a file of another package too, or an input of another module.
		{
			name: "a new one that is a symbolic link", packages: map[string]listedPackage{"libs/b/x": {TestGoFiles: []string{"more_test.go", "x_test.go"}}},
			edit: func(c *clone) {
				c.symlinks = []string{"libs/b/x/more_test.go"}
				c.change("libs/b/x/more_test.go", "../../c/x/x_test.go")
			}, why: "libs/b/x/more_test.go" + stays + ": it is a symbolic link",
		},
		{
			name: "a symbolic link leads to it",
			edit: func(c *clone) {
				c.symlinks = []string{"libs/a/x/shared_test.go"}
				c.add("libs/a/x/shared_test.go", "../../b/x/x_test.go")
				changeTest(c)
			}, why: stays + ": the symbolic link libs/a/x/shared_test.go may lead to it",
		},
		{
			// Its last name alone says so: the path it holds goes through
			// libs/a/shared.
			name: "a symbolic link leads to it through another one",
			edit: func(c *clone) {
				c.symlinks = []string{"libs/a/shared", "libs/a/x/shared_test.go"}
				c.add("libs/a/shared", "../b")
				c.add("libs/a/x/shared_test.go", "../shared/x/x_test.go")
				changeTest(c)
			}, why: stays + ": the symbolic link libs/a/x/shared_test.go may lead to it",
		},
		{
			name: "a symbolic link leads to code of a package below",
			edit: func(c *clone) {
				c.symlinks = []string{"libs/a/x/cases.go"}
				c.add("libs/a/x/cases.go", "../../b/x/cases/cases.go")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": the symbolic link libs/a/x/cases.go may lead to it",
		},
		{
			// A package of libs/a may be imported by it, though "./..." passes it over.
			name: "a symbolic link leads to a directory above code of a package below",
			edit: func(c *clone) {
				c.symlinks = []string{"libs/a/b"}
				c.add("libs/a/b", "../b/x")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": the symbolic link libs/a/b may lead to it",
		},
		{
			name: "a symbolic link leads to a directory above it, and its path ends in two dots",
			edit: func(c *clone) {
				c.symlinks = []string{"libs/a/b"}
				c.add("libs/a/b", "../b/x/y/..")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": the symbolic link libs/a/b may lead to it",
		},
		{
			name: "a symbolic link leads to a directory above it, and its path ends in one dot",
			edit: func(c *clone) {
				c.symlinks = []string{"libs/a/b"}
				c.add("libs/a/b", "../b/x/.")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": the symbolic link libs/a/b may lead to it",
		},

		// The module may build with the package below though no import shows it.
		{
			// Nothing in the tree takes the module in, but a job may write a
			// go.work that does.
			name: "go.work does not use its module",
			edit: func(c *clone) {
				c.add("libs/b/x/cases/go.mod", "module example.org/cases\n\ngo 1.27\n")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": it is of a module that go.work does not use, and a replace may take that in",
		},
		{
			name: "a replace takes in a module by another path, which may import it",
			edit: func(c *clone) {
				inWork(c, "replace example.org/old => ./libs/c")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": go.work" + takesIn,
		},
		{
			name: "a replace takes in a module that go.work does not use, by its own path",
			edit: func(c *clone) {
				c.add("go.mod", "module example.org/root\n\ngo 1.27\n") // nor this one
				inWork(c, "replace "+fixturePrefix+"third/fork => ./third/fork")
				c.add("third/fork/go.mod", "module "+fixturePrefix+"third/fork\n\ngo 1.27\n")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": go.work" + takesIn,
		},
		{
			// GOWORK hands the go command such a file.
			name: "a file like go.work uses a module that go.work does not",
			edit: func(c *clone) {
				c.add("tools/all.work", "go 1.27\n\nuse (\n\t../libs/a\n\t../third/fork\n)\n")
				c.add("third/fork/go.mod", "module "+fixturePrefix+"third/fork\n\ngo 1.27\n")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": tools/all.work" + takesIn,
		},
		{
			// The path starts at the root of the machine, not of the tree.
			name: "a go.work of a module uses a module by an absolute path",
			edit: func(c *clone) {
				c.add("libs/c/go.work", "go 1.27\n\nuse (\n\t.\n\t/../b\n)\n")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": libs/c/go.work" + takesIn,
		},
		{
			name: "a replace takes in a module over a symbolic link, by its own path",
			edit: func(c *clone) {
				c.symlinks = []string{"tools/c"}
				c.add("tools/c", "../libs/c")
				inWork(c, "replace "+fixturePrefix+"libs/c => ./tools/c")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": go.work" + takesIn,
		},
		{
			// The path starts at the root of the machine, not of the tree.
			name: "a replace takes in a module by an absolute path",
			edit: func(c *clone) {
				inWork(c, "replace "+fixturePrefix+"libs/c => /libs/c")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": go.work" + takesIn,
		},
		{
			name: "a replace of a module takes in one by a path that leaves the tree",
			edit: func(c *clone) {
				c.add("libs/c/go.mod", "module "+fixturePrefix+"libs/c\n\ngo 1.27\n\nreplace example.org/old => ../../../repo/libs/b\n")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": libs/c/go.mod" + takesIn,
		},
		{
			// go tool runs it beside that go.mod, and the program may import
			// the package.
			name: "a module outside go.work has a tool line, and replaces a module by its directory",
			edit: func(c *clone) {
				c.add("tools/go.mod", "module "+fixturePrefix+"tools\n\ngo 1.27\n\ntool example.org/gen\n\nreplace "+fixturePrefix+"libs/b => ../libs/b\n")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": tools/go.mod" + takesIn,
		},
		{
			// -modfile hands the go command such a file.
			name: "a file beside the go.mod replaces a module by its directory",
			edit: func(c *clone) {
				c.add("libs/c/more.mod", "module "+fixturePrefix+"libs/c\n\ngo 1.27\n\nreplace "+fixturePrefix+"libs/b => ../b\n")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": libs/c/more.mod" + takesIn,
		},
		{
			name: "a tool line names it in a file beside the go.mod",
			edit: func(c *clone) {
				c.add("libs/c/tools.mod", toolLine("libs/c", "libs/b/x/cases"))
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": a tool that libs/c/tools.mod names" + mayBuild,
		},
		{
			// go list does not name the program: a pattern passes testdata over.
			name: "a tool line names a program of testdata that imports it",
			edit: func(c *clone) {
				c.add("libs/c/go.mod", toolLine("libs/c", "libs/c/x/testdata/say"))
				c.add("libs/c/x/testdata/say/main.go", importing(fixturePrefix+"libs/b/x/cases"))
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, want: []string{"libs/a", "libs/b", "libs/c", "libs/t", "libs/u"}, why: "libs/b/x/cases/cases.go" + stays + ": a tool that libs/c/go.mod names" + mayBuild,
		},
		{
			name: "a tool line names a program over a package that is not there",
			edit: func(c *clone) {
				c.add("libs/c/go.mod", toolLine("libs/c", "libs/d/x/cmd/say"))
				c.add("libs/d/x/cmd/say/main.go", importing(fixturePrefix+"libs/d/made"))
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, want: []string{"libs/a", "libs/b", "libs/d", "libs/t", "libs/u"}, why: "libs/b/x/cases/cases.go" + stays + ": a tool that libs/c/go.mod names" + mayBuild,
		},
		{
			name: "a module of another repository requires one of the workspace",
			edit: func(c *clone) {
				c.graph = requires("libs/a", "libs/b@v0.0.0") + "example.org/gen@v1.0.0 " + fixturePrefix + "libs/c@v1.0.0\n"
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": example.org/gen@v1.0.0 requires " + fixturePrefix + "libs/c@v1.0.0, and may import its package",
		},
		{
			name: "a module under the prefix that go.work does not use requires one of the workspace",
			edit: func(c *clone) {
				c.graph = requires("third/lib@v1.0.0", "libs/c@v1.0.0")
				c.change("libs/b/x/cases/cases.go", "package cases\n")
			}, why: "libs/b/x/cases/cases.go" + stays + ": " + fixturePrefix + "third/lib@v1.0.0 requires " + fixturePrefix + "libs/c@v1.0.0, and may import its package",
		},
		{
			name: "the go command does not say what the modules require",
			edit: func(c *clone) { c.brokenGraph = true; c.change("libs/b/x/cases/cases.go", "package cases\n") },
			why:  "libs/b/x/cases/cases.go" + stays + ": what the modules of other repositories require could not be listed, and one may import its package",
		},
		{
			name: "a tool line of the module names it, though the module builds with no package above",
			edit: func(c *clone) {
				c.add("libs/a/go.mod", toolLine("libs/a", "libs/c/x/cmd/say"))
				c.add("libs/c/x/cmd/say/main.go", importing(fixturePrefix+"libs/c/x/cases"))
				c.change("libs/c/x/cases/cases.go", "package cases\n")
			}, want: []string{"libs/a", "libs/c"}, why: "libs/c/x/cases/cases.go changed, in the package libs/c/x/cases that the module builds with",
		},
		{
			// The go command of the job may take it all the same.
			name: "the go.mod of a module holds a line that is not known",
			edit: func(c *clone) {
				c.add("libs/c/go.mod", "module "+fixturePrefix+"libs/c\n\ngo 1.27\n\nlater x\n")
				changeTest(c)
			}, want: everyJob, why: "libs/c/go.mod does not parse",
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
			name: "the module builds with the package below too", packages: map[string]listedPackage{"libs/a/x": {Imports: []string{"libs/b/x", "libs/b/x/cases"}}, "libs/b/x/cases": {GoFiles: []string{"cases.go"}}},
			edit: func(c *clone) { c.change("libs/b/x/cases/cases.go", "package cases\n") }, want: []string{"libs/a", "libs/b", "libs/u"}, why: "libs/b/x/cases/cases.go changed, in the package libs/b/x/cases that the module builds with",
		},
		{name: "a file below the package that is no Go file", edit: func(c *clone) { c.change("libs/b/x/cases/rows.json", "{}\n") }, why: "libs/b/x/cases/rows.json" + stays},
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

// go list names no package of testdata, for a pattern of the go command passes it
// over. The map names the one that a test of libs/a imported when it was recorded.
// What that one came to import since, directly or through another, the tree says.
func TestAPackageOfTestdataThatCameToImportOthersSinceTheMapKeepsTheJob(t *testing.T) {
	t.Parallel()
	const first, second, third = "libs/b/x/testdata/first", "libs/b/x/testdata/second", "libs/b/x/testdata/third"
	r := testFileWorkspace(t, map[string]listedPackage{"libs/a/x": {TestImports: []string{first}}})
	r.add(first+"/first.go", importing(fixturePrefix+second))
	r.add(second+"/second.go", importing(fixturePrefix+third))
	r.add(third+"/third.go", "package x\n")
	r.change(third+"/third.go", "package x\n\nvar more int\n")
	got, log := jobsKept(t, r, map[string][]string{"libs/a": {first}})
	if want := []string{"libs/a", "libs/b"}; !slices.Equal(got, want) {
		t.Errorf("the jobs that stay are %q, want %q\n%v", got, want, log)
	}
	if want := third + "/third.go changed, in the package " + third + " that the module builds with"; log["libs/a"] != want {
		t.Errorf("the job of libs/a stays with %q, want %q", log["libs/a"], want)
	}
}

// What a Go file imports from outside the standard library: by a domain, or a
// package of the workspace, whose paths need not start with one.
func TestWhatAGoFileImportsFromOutsideTheStandardLibrary(t *testing.T) {
	t.Parallel()
	r := &reach{cfg: &testimpact.Config{ModulePrefix: "shop/"}}
	body := importing("testing", "shop/libs/a", "net/http", "golang.org/x/mod/semver", "C", "golang.org/x/mod/semver")
	if got, want := r.outside([]byte(body)), []string{"golang.org/x/mod/semver", "shop/libs/a"}; !slices.Equal(got, want) {
		t.Errorf("the packages are %q, want %q", got, want)
	}
	for _, body := range []string{"", "package {{.Name}}\n", importing("testing")} {
		if got := r.outside([]byte(body)); len(got) > 0 {
			t.Errorf("the packages of %q are %q, want none", body, got)
		}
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
