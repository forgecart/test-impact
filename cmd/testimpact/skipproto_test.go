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

// The cases of this file are proto files that change in a workspace whose
// generated code is not in the tree: which Go jobs build with the code made
// from them. No file of proto/ is an input of every Go job here.

// protoFile is a proto file of the workspace whose code goes to the package
// of module (libs/<module>/api/gen/example/<module>/v1), with body beside.
func protoFile(module, body string) string {
	return "syntax = \"proto3\";\npackage example." + module + ".v1;\noption go_package = \"" + fixturePrefix + "libs/" + module + "/api/gen/example/" + module + "/v1;" + module + "v1\";\n" + body
}

// protoSources are the proto files of the workspace: a imports b, d imports
// a, and lone is imported by nothing.
var protoSources = map[string]string{
	"proto/example/a/v1/a.proto":       protoFile("a", "import \"example/b/v1/b.proto\";\nmessage A { example.b.v1.B b = 1; }\n"),
	"proto/example/b/v1/b.proto":       protoFile("b", "message B { string name = 1; }\nservice BService { rpc Get(B) returns (B); }\n"),
	"proto/example/d/v1/d.proto":       protoFile("d", "import \"example/a/v1/a.proto\";\nmessage D { example.a.v1.A a = 1; }\n"),
	"proto/example/lone/v1/lone.proto": protoFile("lone", "message Lone {}\n"),
}

// protoWorkspace is a workspace of eight modules, each with the package x.
//
//	libs/a         x imports the code of a.proto
//	libs/b         holds the code of b.proto, which x does not import
//	libs/c         x imports no generated code
//	libs/d         x imports the code of d.proto
//	libs/s         x imports the service package of b.proto
//	libs/t         only the test of x imports the code of a.proto
//	libs/u         x imports the package x of libs/a
//	apps/fleetctl  holds a contract made of every proto file, which x imports
//
// packages changes what go list says of them, by directory.
func protoWorkspace(t *testing.T, packages map[string]listedPackage) *clone {
	t.Helper()
	const gen = "/api/gen/example/"
	listed := map[string]listedPackage{
		"libs/a/x":        {Imports: []string{"libs/a" + gen + "a/v1"}},
		"libs/b/x":        {},
		"libs/c/x":        {},
		"libs/d/x":        {Imports: []string{"libs/d" + gen + "d/v1"}},
		"libs/s/x":        {Imports: []string{"libs/b" + gen + "b/v1/bv1connect"}},
		"libs/t/x":        {TestImports: []string{"libs/a" + gen + "a/v1"}},
		"libs/u/x":        {Imports: []string{"libs/a/x"}},
		"apps/fleetctl/x": {Imports: []string{"apps/fleetctl/internal/contract/gen"}},
	}
	maps.Copy(listed, packages)
	c := newClone(t)
	c.commits = []string{firstCommit, secondCommit}
	c.config = exampleWithout(t, everyProtoInput)
	files := maps.Clone(protoSources)
	files["go.work"] = "go 1.27\n\nuse (\n"
	for _, dir := range slices.Sorted(maps.Keys(listed)) {
		module := path2(dir)
		if _, had := files[module+"/go.mod"]; !had {
			files["go.work"] += "\t./" + module + "\n"
			files[module+"/go.mod"] = "module " + fixturePrefix + module + "\n\ngo 1.27\n"
		}
		p := listed[dir]
		p.ImportPath = fixturePrefix + dir
		for _, imports := range [][]string{p.Imports, p.TestImports} {
			for i := range imports {
				imports[i] = fixturePrefix + imports[i]
			}
		}
		line, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("write the package %s: %v", dir, err)
		}
		c.work += string(line) + "\n"
	}
	files["go.work"] += ")\n"
	for file, body := range files {
		c.add(file, body)
	}
	return c
}

// path2 is the first two elements of a directory: its module.
func path2(dir string) string {
	return strings.Join(strings.SplitN(dir, "/", 3)[:2], "/")
}

// add puts a file into both commits, or changes it in both.
func (c *clone) add(file, body string) {
	for _, commit := range c.commits {
		c.blobs[commit+":"+file] = body
	}
	if !slices.Contains(strings.Split(c.tracked, "\x00"), file) {
		c.tracked += file + "\x00"
	}
}

// change puts a version of a file into the second commit, "" for none.
func (c *clone) change(file, body string) {
	before, had := c.blobs[firstCommit+":"+file]
	c.add(file, body)
	status := "A"
	if had {
		status = "M"
		c.blobs[firstCommit+":"+file] = before
	} else {
		delete(c.blobs, firstCommit+":"+file)
	}
	if body == "" {
		status = "D"
		delete(c.blobs, secondCommit+":"+file)
		c.tracked = strings.Replace(c.tracked, file+"\x00", "", 1)
	}
	c.changed += status + "\x00" + file + "\x00"
}

// everyProtoInput is the line of the example config that makes every file of
// proto/ an input of every Go job, and everyProtoPackage what names a package
// made of every proto file.
const (
	everyProtoInput   = "    - {path: proto/, why: \"code is generated from it\"}\n"
	everyProtoPackage = ", importsEvery: [apps/fleetctl/internal/contract/gen]"
)

// exampleWithout is the example config without these parts of its text.
func exampleWithout(t *testing.T, parts ...string) string {
	t.Helper()
	data, err := os.ReadFile(exampleConfigFile(t))
	if err != nil {
		t.Fatalf("read the example config: %v", err)
	}
	text := string(data)
	for _, part := range parts {
		if strings.Count(text, part) != 1 {
			t.Fatalf("the example config does not hold %q once", part)
		}
		text = strings.Replace(text, part, "", 1)
	}
	file := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	return file
}

// jobsKept runs prune over a matrix of every module's job, each with a plan
// that picks nothing, and returns the modules whose job stays, sorted, and
// what the log says of each. recorded are the packages the maps hold beside
// the module's own, by module.
func jobsKept(t *testing.T, c *clone, recorded map[string][]string) (kept []string, log map[string]string) {
	t.Helper()
	dir := t.TempDir()
	write := func(name string, value any) {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	var jobs []map[string]string
	for file := range strings.SplitSeq(c.tracked, "\x00") {
		module, ok := strings.CutSuffix(file, "/go.mod")
		if !ok || !strings.Contains(c.blobs[secondCommit+":go.work"], "./"+module+"\n") {
			continue
		}
		jobs = append(jobs, map[string]string{"project": module, "dir": module})
		write(testimpact.Slug(module)+".plan.json", testimpact.Plan{Module: module, Mode: testimpact.ModeEmpty, MapCommit: firstCommit, Tests: 1})
		packages := map[string]testimpact.Package{module + "/x": {}}
		for _, pkg := range recorded[module] {
			packages[pkg] = testimpact.Package{}
		}
		if err := os.Rename(c.writeMap("map", testimpact.Build(firstCommit, module, nil, nil, packages)), filepath.Join(dir, testimpact.Slug(module)+".json.gz")); err != nil {
			t.Fatalf("place the map: %v", err)
		}
	}
	write("matrix.json", jobs)
	var stdout bytes.Buffer
	if err := c.do(&stdout, "prune", "-root", c.root, "-matrix", filepath.Join(dir, "matrix.json"), "-plans", dir, "-maps", dir, "-mode", "on", "-base", firstCommit, "-head", secondCommit, "-out", filepath.Join(dir, "outputs")); err != nil {
		t.Fatalf("prune: %v\n%s", err, stdout.String())
	}
	log = map[string]string{}
	for line := range strings.Lines(stdout.String()) {
		if stays, ok := strings.CutPrefix(line, "testimpact: stays in the matrix: "); ok {
			module, why, _ := strings.Cut(strings.TrimSuffix(stays, "\n"), ": ")
			kept = append(kept, module)
			log[module] = why
		}
	}
	slices.Sort(kept)
	return kept, log
}

// everyJob are the jobs of protoWorkspace.
var everyJob = []string{"apps/fleetctl", "libs/a", "libs/b", "libs/c", "libs/d", "libs/s", "libs/t", "libs/u"}

func TestAChangedProtoFileKeepsTheJobsThatBuildWithItsCode(t *testing.T) {
	t.Parallel()
	const (
		a = "proto/example/a/v1/a.proto"
		b = "proto/example/b/v1/b.proto"
	)
	cases := []struct {
		name     string
		packages map[string]listedPackage
		edit     func(c *clone)
		want     []string
		why      map[string]string // part of what the log says, by module
	}{
		{
			"a file others import: the modules of its package, of its service package and of the files that import it", nil,
			func(c *clone) { c.change(b, protoSources[b]+"message More {}\n") },
			[]string{"apps/fleetctl", "libs/a", "libs/b", "libs/d", "libs/s", "libs/t", "libs/u"},
			map[string]string{"libs/d": b + " changed: the code of libs/b/api/gen/example/b/v1, which the module builds with, is generated from it"},
		},
		{
			"a file one other imports", nil,
			func(c *clone) { c.change(a, protoSources[a]+"message More {}\n") },
			[]string{"apps/fleetctl", "libs/a", "libs/d", "libs/t", "libs/u"},
			map[string]string{"apps/fleetctl": a + " changed: the code of apps/fleetctl/internal/contract/gen, which the module builds with, is generated from it"},
		},
		{
			"a file nothing imports: the contract made of every one", nil,
			func(c *clone) {
				c.change("proto/example/lone/v1/lone.proto", protoFile("lone", "message Lone { string name = 1; }\n"))
			},
			[]string{"apps/fleetctl"}, nil,
		},
		{
			"a file nothing imports, without a contract: the module its code lies in",
			map[string]listedPackage{"apps/fleetctl/x": {}},
			func(c *clone) {
				c.config = exampleWithout(c.t, everyProtoInput, everyProtoPackage)
				c.change("proto/example/c/v1/c.proto", protoFile("c", "message C {}\n"))
			},
			[]string{"libs/c"}, nil,
		},
		{
			"a new file", nil,
			func(c *clone) { c.change("proto/example/new/v1/new.proto", protoFile("new", "message New {}\n")) },
			[]string{"apps/fleetctl"}, nil,
		},
		{
			"a file that went, whose code a module still builds with", nil,
			func(c *clone) {
				c.change("proto/example/d/v1/d.proto", "")
			},
			[]string{"apps/fleetctl", "libs/d"}, nil,
		},
		{
			"a file whose code moved to another module's package: both ends count", nil,
			func(c *clone) {
				c.change("proto/example/d/v1/d.proto", strings.Replace(protoSources["proto/example/d/v1/d.proto"], "libs/d/api/gen/example/d/v1;dv1", "libs/b/api/gen/example/b/v1;bv1", 1))
			},
			[]string{"apps/fleetctl", "libs/a", "libs/b", "libs/d", "libs/s", "libs/t", "libs/u"}, nil,
		},
		{
			"one of two files of a package moved to another", nil,
			func(c *clone) {
				c.add("proto/example/b/v1/more.proto", protoFile("b", "message More {}\n"))
				c.change("proto/example/b/v1/more.proto", protoFile("lone", "message More {}\n"))
			},
			[]string{"apps/fleetctl", "libs/a", "libs/b", "libs/d", "libs/s", "libs/t", "libs/u"}, nil,
		},
		{
			"one of two files of a package went", nil,
			func(c *clone) {
				c.add("proto/example/b/v1/more.proto", protoFile("b", "message More {}\n"))
				c.change("proto/example/b/v1/more.proto", "")
			},
			[]string{"apps/fleetctl", "libs/a", "libs/b", "libs/d", "libs/s", "libs/t", "libs/u"}, nil,
		},
		{
			"an import the change took away: the file that held it changed too", nil,
			func(c *clone) {
				c.change(b, protoSources[b]+"message More {}\n")
				c.change(a, protoFile("a", "message A {}\n"))
			},
			[]string{"apps/fleetctl", "libs/a", "libs/b", "libs/d", "libs/s", "libs/t", "libs/u"}, nil,
		},
		{
			"a module in libs/c that go.work does not use builds with its code", nil,
			func(c *clone) {
				c.add("libs/c/tool/go.mod", "module "+fixturePrefix+"libs/c/tool\n")
				c.add("libs/c/tool/main.go", "package main\n\nimport _ \""+fixturePrefix+"libs/a/api/gen/example/a/v1\"\n")
				c.change(a, protoSources[a]+"message More {}\n")
			},
			[]string{"apps/fleetctl", "libs/a", "libs/d", "libs/t", "libs/u"}, nil,
		},
		{"a fixture under testdata", nil, func(c *clone) { c.change("proto/testdata/f.proto", protoFile("a", "")) }, nil, nil},
		{"a proto file outside the root", nil, func(c *clone) { c.change("docs/f.proto", protoFile("a", "")) }, nil, nil},
		{"Go code beside the proto files", nil, func(c *clone) { c.change("proto/example/a/v1/doc.go", "package av1\n") }, nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := protoWorkspace(t, c.packages)
			c.edit(r)
			got, log := jobsKept(t, r, nil)
			if !slices.Equal(got, c.want) {
				t.Errorf("the jobs that stay are %q, want %q\n%v", got, c.want, log)
			}
			for module, why := range c.why {
				if !strings.Contains(log[module], why) {
					t.Errorf("the job of %s stays with %q, want it to hold %q", module, log[module], why)
				}
			}
		})
	}
}

// Where it cannot be told which code hangs on the changed file, the jobs
// that could build with it stay: all of them, or the module's whose own
// packages are not all known.
func TestAChangedProtoFileKeepsEveryJobWhoseCodeCannotBeTold(t *testing.T) {
	t.Parallel()
	const a = "proto/example/a/v1/a.proto"
	const c1 = "libs/c/x"
	more := func(c *clone) { c.change(a, protoSources[a]+"message More {}\n") }
	cases := []struct {
		name     string
		packages map[string]listedPackage
		recorded map[string][]string
		edit     func(c *clone)
		want     []string
		job, why string // part of what the log says of the job
	}{
		{
			"the file does not parse", nil, nil,
			func(c *clone) { c.change(a, protoSources[a]+"message {\n") },
			everyJob, "libs/c", a + " does not parse",
		},
		{
			"the file did not parse", nil, nil,
			func(c *clone) { c.add(a, protoSources[a]); more(c); c.blobs[firstCommit+":"+a] = "message {" },
			everyJob, "libs/c", a + " does not parse",
		},
		{
			"the file names no go_package", nil, nil,
			func(c *clone) { c.change(a, "syntax = \"proto3\";\n") },
			everyJob, "libs/c", a + " names no go_package",
		},
		{
			"the file's code went outside the workspace", nil, nil,
			func(c *clone) { c.change(a, strings.Replace(protoSources[a], fixturePrefix, "example.org/other/", 1)) },
			everyJob, "libs/c", a + " names no package of the workspace",
		},
		{
			"another proto file does not parse: it may import the changed one", nil, nil,
			func(c *clone) { c.add("proto/example/z/v1/z.proto", "message {"); more(c) },
			everyJob, "libs/c", "proto/example/z/v1/z.proto does not parse",
		},
		{
			"another proto file names no go_package: its code is somewhere", nil, nil,
			func(c *clone) {
				c.add("proto/example/z/v1/z.proto", "syntax = \"proto3\";\nimport \"example/a/v1/a.proto\";\n")
				more(c)
			},
			everyJob, "libs/c", "proto/example/z/v1/z.proto names no go_package",
		},
		{
			"proto files import each other by another root", nil, nil,
			func(c *clone) {
				c.add("proto/example/d/v1/d.proto", protoFile("d", "import \"a/v1/a.proto\";\n"))
				more(c)
			},
			everyJob, "libs/c", "proto/example/d/v1/d.proto imports a/v1/a.proto, which proto/example/a/v1/a.proto may be",
		},
		{
			"a proto file imports a fixture, which is none then", nil, nil,
			func(c *clone) {
				c.add("proto/testdata/f.proto", protoFile("f", ""))
				c.add("proto/example/d/v1/d.proto", protoFile("d", "import \"testdata/f.proto\";\n"))
				more(c)
			},
			everyJob, "libs/c", "proto/example/d/v1/d.proto imports testdata/f.proto, which proto/testdata/f.proto may be",
		},
		{
			"a file beside the proto files", nil, nil,
			func(c *clone) { c.change("proto/buf.yaml", "version: v2\n") },
			everyJob, "libs/c", "proto/buf.yaml changed: it lies beside the proto files",
		},
		{
			"a file whose code nothing builds with", map[string]listedPackage{"apps/fleetctl/x": {}}, nil,
			func(c *clone) {
				c.config = exampleWithout(c.t, everyProtoInput, everyProtoPackage)
				c.change("proto/example/new/v1/new.proto", protoFile("new", "message New {}\n"))
			},
			everyJob, "libs/c", "nothing in the workspace builds with the code generated from it",
		},
		{
			"a module that builds with a generated package no rule answers for", map[string]listedPackage{c1: {Imports: []string{"libs/c/other/gen"}}},
			map[string][]string{"libs/c": {"libs/c/other/gen"}}, more,
			[]string{"apps/fleetctl", "libs/a", "libs/c", "libs/d", "libs/t", "libs/u"},
			"libs/c", "the module builds with libs/c/other/gen, which is not there when the matrix is made and may be generated from it",
		},
		{
			"a module that built with one when it was recorded", nil,
			map[string][]string{"libs/c": {"libs/c/other/gen"}}, more,
			[]string{"apps/fleetctl", "libs/a", "libs/c", "libs/d", "libs/t", "libs/u"},
			"libs/c", "the module builds with libs/c/other/gen",
		},
		{
			// The listed package holds Go files of its own beside the code
			// generated into it, whose imports go list does not see.
			"a module that builds with a package some of whose files are generated",
			map[string]listedPackage{"libs/d/api/gen/example/d/v1": {}}, nil, more,
			[]string{"apps/fleetctl", "libs/a", "libs/d", "libs/t", "libs/u"},
			"libs/d", "the code of libs/a/api/gen/example/a/v1, which the module builds with, is generated from it",
		},
		{
			"a file that a build constraint keeps out of the listing imports its code",
			map[string]listedPackage{c1: {IgnoredGoFiles: []string{"x_windows.go"}}}, nil,
			func(c *clone) {
				c.add("libs/c/x/x_windows.go", "package x\n\nimport _ \""+fixturePrefix+"libs/a/api/gen/example/a/v1\"\n")
				more(c)
			},
			[]string{"apps/fleetctl", "libs/a", "libs/c", "libs/d", "libs/t", "libs/u"},
			"libs/c", "the code of libs/a/api/gen/example/a/v1",
		},
		{
			"a test a build constraint keeps out of the listing imports its code",
			map[string]listedPackage{c1: {IgnoredGoFiles: []string{"x_test.go"}}}, nil,
			func(c *clone) {
				c.add("libs/c/x/x_test.go", "//go:build slow\n\npackage x_test\n\nimport _ \""+fixturePrefix+"libs/a/api/gen/example/a/v1\"\n")
				more(c)
			},
			[]string{"apps/fleetctl", "libs/a", "libs/c", "libs/d", "libs/t", "libs/u"},
			"libs/c", "the code of libs/a/api/gen/example/a/v1",
		},
		{
			"a package whose every file a build constraint keeps out of the listing imports its code", nil, nil,
			func(c *clone) {
				c.add("libs/c/slow/slow.go", "//go:build slow\n\npackage slow\n\nimport _ \""+fixturePrefix+"libs/a/api/gen/example/a/v1\"\n")
				more(c)
			},
			[]string{"apps/fleetctl", "libs/a", "libs/c", "libs/d", "libs/t", "libs/u"},
			"libs/c", "the code of libs/a/api/gen/example/a/v1",
		},
		{
			"a file that a build constraint keeps out of the listing cannot be read", nil, nil,
			func(c *clone) { c.add("libs/c/slow/slow.go", "//go:build slow\n\npackage\n"); more(c) },
			everyJob, "libs/c", "what libs/c/slow/slow.go imports",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := protoWorkspace(t, c.packages)
			c.edit(r)
			got, log := jobsKept(t, r, c.recorded)
			if !slices.Equal(got, c.want) {
				t.Errorf("the jobs that stay are %q, want %q\n%v", got, c.want, log)
			}
			if !strings.Contains(log[c.job], c.why) {
				t.Errorf("the job of %s stays with %q, want it to hold %q", c.job, log[c.job], c.why)
			}
		})
	}
}
