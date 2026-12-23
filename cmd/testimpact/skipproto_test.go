// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are proto files that change in a workspace whose
// generated code is not in the tree: which Go jobs build with the code made
// from them. No file of proto/ is an input of every Go job here.

// mapsCommit is the commit the modules' maps were recorded at. The base
// (firstCommit) came after it.
var mapsCommit = strings.Repeat("4", 40)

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

// protoWorkspace is a workspace of eight modules, each with the package x,
// whose file x.go is in the tree.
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
// packages changes what go list says of them, by directory. A case adds the
// files of a package it brings.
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
	c := newClone(t)
	c.commits = []string{mapsCommit, firstCommit, secondCommit}
	c.whole = true
	c.config = exampleWithout(t, everyProtoInput)
	files := maps.Clone(protoSources)
	files["go.work"] = "go 1.27\n\nuse (\n"
	for _, dir := range slices.Sorted(maps.Keys(listed)) {
		files[dir+"/x.go"] = "package x\n"
		files[path2(dir)+"/go.mod"] = "module " + fixturePrefix + path2(dir) + "\n\ngo 1.27\n"
		files["go.work"] += "\t./" + path2(dir) + "\n"
	}
	files["go.work"] += ")\n"
	for file, body := range files {
		c.add(file, body)
	}
	maps.Copy(listed, packages)
	for _, dir := range slices.Sorted(maps.Keys(listed)) {
		p := listed[dir]
		p.ImportPath = fixturePrefix + dir
		for _, imports := range [][]string{p.Imports, p.TestImports, p.XTestImports} {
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
	return c
}

// path2 is the first two elements of a directory: its module.
func path2(dir string) string {
	return strings.Join(strings.SplitN(dir, "/", 3)[:2], "/")
}

// add puts a file into every commit, or changes it in every one.
func (c *clone) add(file, body string) {
	for _, commit := range c.commits {
		c.blobs[commit+":"+file] = body
	}
}

// came puts a file into the base and the tree under test: it came after the
// maps were recorded, and no file of the change.
func (c *clone) came(file, body string) {
	c.add(file, body)
	delete(c.blobs, mapsCommit+":"+file)
}

// went leaves a file to the maps' commit alone.
func (c *clone) went(file, body string) {
	c.blobs[mapsCommit+":"+file] = body
}

// change puts a version of a file into the second commit, "" for none.
func (c *clone) change(file, body string) {
	_, had := c.blobs[firstCommit+":"+file]
	status := "A"
	if had {
		status = "M"
	}
	c.blobs[secondCommit+":"+file] = body
	if body == "" {
		status = "D"
		delete(c.blobs, secondCommit+":"+file)
	}
	c.changed += status + "\x00" + file + "\x00"
}

// everyProtoInput is the line of the example config that makes every file of
// proto/ an input of every Go job, everyProtoPackage what names a package
// made of every proto file, and protoLayout the line that holds it.
const (
	everyProtoInput   = "    - {path: proto/, why: \"code is generated from it\"}\n"
	everyProtoPackage = ", importsEvery: [apps/fleetctl/internal/contract/gen]"
	protoLayout       = "  proto: {root: proto" + everyProtoPackage + "}\n"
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

// noMap stands in place of what a module's map holds for a module without
// tests, which has none. A module named after it is the one whose map lies
// under the module's name.
const noMap = "no map"

// jobsKept runs prune over a matrix of every module's job, each with a plan
// that picks nothing and a map, and returns the modules whose job stays,
// sorted, and what the log says of each.
//
// A map holds, of the packages go list names and the maps' commit has files
// of, the ones its module builds with, and with their functions those the
// one test binary of the module links, the one of its package x. It holds
// no generated package, so that a case shows what the tree alone says of
// them. recorded adds to it, by module: a package by its directory, one
// the test binary links ("<directory>#", or "<file>#<function>" with a
// function of it), or noMap.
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
	jobs := c.jobs()
	for _, job := range jobs {
		module, more := job["dir"], recorded[job["dir"]]
		plan, of := testimpact.Plan{Module: module, Mode: testimpact.ModeEmpty, MapCommit: mapsCommit, Tests: 1}, module
		if len(more) > 0 && more[0] == noMap {
			plan, of = testimpact.Plan{Module: module, Mode: testimpact.ModeFull, Full: more[:1]}, strings.Join(more[1:], "")
			more = nil
		}
		write(testimpact.Slug(module)+".plan.json", plan)
		if of == "" {
			continue
		}
		if err := os.Rename(c.writeMap("map", c.recording(of, more)), filepath.Join(dir, testimpact.Slug(module)+".json.gz")); err != nil {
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

// jobs is the matrix of a job for every module go.work uses.
func (c *clone) jobs() []map[string]string {
	var jobs []map[string]string
	for line := range strings.Lines(c.blobs[secondCommit+":go.work"]) {
		if module, ok := strings.CutPrefix(line, "\t./"); ok {
			module = strings.TrimSuffix(module, "\n")
			jobs = append(jobs, map[string]string{"project": module, "dir": module})
		}
	}
	return jobs
}

// recording is the map of a module as jobsKept says.
func (c *clone) recording(module string, more []string) *testimpact.Map {
	c.t.Helper()
	files := map[string]string{} // a Go file of each package
	for file := range strings.SplitSeq(c.tree(mapsCommit, nil), "\x00") {
		if strings.HasSuffix(file, ".go") {
			files[path.Dir(file)] = file
		}
	}
	listed := map[string]listedPackage{}
	for decoder := json.NewDecoder(strings.NewReader(c.work)); decoder.More(); {
		var p listedPackage
		if err := decoder.Decode(&p); err != nil {
			c.t.Fatalf("read the packages: %v", err)
		}
		if dir := strings.TrimPrefix(p.ImportPath, fixturePrefix); files[dir] != "" {
			listed[dir] = p
		}
	}
	// with adds to packages what those of the import paths build with, they
	// among them.
	var with func(packages map[string]testimpact.Package, importPaths ...string)
	with = func(packages map[string]testimpact.Package, importPaths ...string) {
		for _, importPath := range importPaths {
			dir := strings.TrimPrefix(importPath, fixturePrefix)
			p, ok := listed[dir]
			if _, had := packages[dir]; ok && !had {
				packages[dir] = testimpact.Package{}
				with(packages, p.Imports...)
			}
		}
	}
	packages, linked := map[string]testimpact.Package{}, map[string]testimpact.Package{}
	for dir, p := range listed {
		tests := append(append([]string{p.ImportPath}, p.TestImports...), p.XTestImports...)
		if path2(dir) == module {
			with(packages, tests...)
		}
		if dir == module+"/x" {
			with(linked, tests...)
		}
	}
	var functions []string
	for dir := range linked {
		functions = append(functions, files[dir]+"#Run")
	}
	for _, one := range more {
		dir, function, links := strings.Cut(one, "#")
		if function != "" {
			functions = append(functions, one)
			dir = path.Dir(dir)
		}
		if links {
			linked[dir] = testimpact.Package{}
		}
		packages[dir] = testimpact.Package{}
	}
	m := testimpact.Build(mapsCommit, module, functions, nil, packages)
	var paths []string
	for dir := range linked {
		paths = append(paths, fixturePrefix+dir)
	}
	m.SetLinked(map[string][]string{module + "/x": paths})
	return m
}

// everyJob are the jobs of protoWorkspace.
var everyJob = []string{"apps/fleetctl", "libs/a", "libs/b", "libs/c", "libs/d", "libs/s", "libs/t", "libs/u"}

func TestAChangedProtoFileKeepsTheJobsThatBuildWithItsCode(t *testing.T) {
	t.Parallel()
	const (
		a    = "proto/example/a/v1/a.proto"
		b    = "proto/example/b/v1/b.proto"
		lone = "proto/example/lone/v1/lone.proto"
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
			func(c *clone) { c.change(lone, protoFile("lone", "message Lone { string name = 1; }\n")) },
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
			"a file that went, whose code nothing builds with but the module it lay in",
			map[string]listedPackage{"apps/fleetctl/x": {}},
			func(c *clone) {
				c.config = exampleWithout(c.t, everyProtoInput, everyProtoPackage)
				c.add("proto/example/c/v1/c.proto", protoFile("c", ""))
				c.change("proto/example/c/v1/c.proto", "")
			},
			[]string{"libs/c"}, nil,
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
		{
			"files in directories the go command passes over import its code", nil,
			func(c *clone) {
				for _, dir := range []string{"libs/c/testdata/m", "libs/c/_old", "libs/c/.old/m"} {
					c.add(dir+"/m.go", "package m\n\nimport _ \""+fixturePrefix+"libs/a/api/gen/example/a/v1\"\n")
				}
				c.change(a, protoSources[a]+"message More {}\n")
			},
			[]string{"apps/fleetctl", "libs/a", "libs/d", "libs/t", "libs/u"}, nil,
		},
		{
			"a package made from two files, the first of which imports the file", nil,
			func(c *clone) {
				c.add("proto/example/d/v1/e.proto", protoFile("d", "message E {}\n"))
				c.change(a, protoSources[a]+"message More {}\n")
			},
			[]string{"apps/fleetctl", "libs/a", "libs/d", "libs/t", "libs/u"}, nil,
		},
		{
			"a file others import through one whose code goes outside the workspace", nil,
			func(c *clone) {
				c.add("proto/vendored/w.proto", "syntax = \"proto3\";\noption go_package = \"example.org/other/w\";\nimport public \"example/lone/v1/lone.proto\";\n")
				c.add("proto/example/d/v1/d.proto", protoFile("d", "import \"vendored/w.proto\";\n"))
				c.change(lone, protoSources[lone]+"message More {}\n")
			},
			[]string{"apps/fleetctl", "libs/d"}, nil,
		},
		{
			"an external test imports its code",
			map[string]listedPackage{"libs/c/x": {XTestImports: []string{"libs/a/api/gen/example/a/v1"}}},
			func(c *clone) { c.change(a, protoSources[a]+"message More {}\n") },
			[]string{"apps/fleetctl", "libs/a", "libs/c", "libs/d", "libs/t", "libs/u"}, nil,
		},
		{
			"a package generated from a file that imports it, which nothing imports",
			map[string]listedPackage{"apps/fleetctl/x": {}},
			func(c *clone) {
				c.config = exampleWithout(c.t, everyProtoInput, everyProtoPackage)
				c.add("proto/example/c/v1/c.proto", protoFile("c", "import \"example/a/v1/a.proto\";\n"))
				c.change(a, protoSources[a]+"message More {}\n")
			},
			[]string{"libs/a", "libs/c", "libs/d", "libs/t", "libs/u"}, nil,
		},
		{
			// Go files of its own lie beside the code generated into it: go
			// list names it, and what the generated code imports it does not
			// see.
			"a package partly generated from a file that imports it, which nothing imports",
			map[string]listedPackage{"libs/c/api/gen/example/c/v1": {}},
			func(c *clone) {
				c.add("proto/example/c/v1/c.proto", protoFile("c", "import \"example/a/v1/a.proto\";\n"))
				c.change(a, protoSources[a]+"message More {}\n")
			},
			[]string{"apps/fleetctl", "libs/a", "libs/c", "libs/d", "libs/t", "libs/u"}, nil,
		},
		{
			"a package partly generated from a file that does not, whose own file imports its code",
			map[string]listedPackage{"libs/c/api/gen/example/c/v1": {Imports: []string{"libs/a/api/gen/example/a/v1"}}},
			func(c *clone) {
				c.add("proto/example/c/v1/c.proto", protoFile("c", ""))
				c.change(a, protoSources[a]+"message More {}\n")
			},
			[]string{"apps/fleetctl", "libs/a", "libs/c", "libs/d", "libs/t", "libs/u"}, nil,
		},
		{
			"a file behind a build constraint beside generated code imports its code", nil,
			func(c *clone) {
				c.add("libs/d/api/gen/example/d/v1/slow.go", "//go:build slow\n\npackage dv1\n\nimport _ \""+fixturePrefix+"libs/lone/api/gen/example/lone/v1\"\n")
				c.change(lone, protoSources[lone]+"message More {}\n")
			},
			[]string{"apps/fleetctl", "libs/d"}, nil,
		},
		{
			"a file behind a build constraint that does not parse: no job builds with it", nil,
			func(c *clone) {
				c.add("libs/c/templates/main.go", "//go:build ignore\n\npackage {{.Name}}\n")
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
			"proto files import each other by their paths in the repository", nil, nil,
			func(c *clone) {
				c.add("proto/example/d/v1/d.proto", protoFile("d", "import \"proto/example/a/v1/a.proto\";\n"))
				more(c)
			},
			everyJob, "libs/c", "proto/example/d/v1/d.proto imports proto/example/a/v1/a.proto, which proto/example/a/v1/a.proto may be",
		},
		{
			"proto files import each other by paths that begin above the repository", nil, nil,
			func(c *clone) {
				c.add("proto/example/d/v1/d.proto", protoFile("d", "import \"example.com/repo/proto/example/a/v1/a.proto\";\n"))
				more(c)
			},
			everyJob, "libs/c", "proto/example/d/v1/d.proto imports example.com/repo/proto/example/a/v1/a.proto, which proto/example/a/v1/a.proto may be",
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
			// The package of a.proto holds a Go file of its own: nothing would
			// say that a module builds with the code of a file a.proto imports.
			"the config does not say where the proto files lie", map[string]listedPackage{"libs/a/api/gen/example/a/v1": {}, "apps/fleetctl/x": {}}, nil,
			func(c *clone) {
				c.config = exampleWithout(c.t, everyProtoInput, protoLayout)
				c.add("libs/a/api/gen/example/a/v1/text.go", "package av1\n")
				c.change("proto/example/b/v1/b.proto", protoSources["proto/example/b/v1/b.proto"]+"message More {}\n")
			},
			everyJob, "libs/c", "the config names no generated.proto.root",
		},
		{
			"git does not list the proto files", nil, nil,
			func(c *clone) {
				c.change("proto/example/lone/v1/lone.proto", "")
				c.brokenTree = secondCommit + " proto/"
			},
			everyJob, "libs/c", "the proto files under proto could not be listed",
		},
		{
			"git does not list the files of the tree", nil, nil,
			func(c *clone) { more(c); c.brokenTree = secondCommit },
			everyJob, "libs/c", "the files of the workspace could not be listed",
		},
		{
			"a file beside the proto files", nil, nil,
			func(c *clone) { c.change("proto/buf.yaml", "version: v2\n") },
			everyJob, "libs/c", "proto/buf.yaml changed: it lies beside the proto files",
		},
		{
			"a file whose code no module holds", map[string]listedPackage{"apps/fleetctl/x": {}}, nil,
			func(c *clone) {
				c.config = exampleWithout(c.t, everyProtoInput, everyProtoPackage)
				c.change("proto/example/new/v1/new.proto", protoFile("new", "message New {}\n"))
			},
			everyJob, "libs/c", "no module of the workspace holds the code generated from it",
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
			// The test is no part of the package that libs/b/x imports.
			"a test a build constraint keeps out of the listing imports its code",
			map[string]listedPackage{c1: {IgnoredGoFiles: []string{"x_test.go"}}, "libs/b/x": {Imports: []string{c1}}}, nil,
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
			"a file that a build constraint keeps out of the listing is not in the tree under test",
			map[string]listedPackage{c1: {IgnoredGoFiles: []string{"made_windows.go"}}}, nil, more,
			everyJob, "libs/c", "what libs/c/x/made_windows.go imports",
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

// A generator may write beside the packages the go_package lines name: those
// of a further plugin, or the same code in another directory (buf's managed
// mode). No rule answers for such a package, and the tree holds no more of
// it than the hand-written files that may lie beside its code. A module that
// builds with one keeps its job, and so does one whose maps do not show that
// its packages hold no such code. In every case lone.proto changes, and only
// the contract is made from it as far as the rules say.
func TestAPackageThatMayHoldGeneratedCodeKeepsTheJob(t *testing.T) {
	t.Parallel()
	const handWritten = "package p\n"
	cases := []struct {
		name     string
		packages map[string]listedPackage
		recorded map[string][]string
		edit     func(c *clone)
		want     []string // the jobs that stay beside the contract's
		why      string   // part of what the log says of the last of them
	}{
		{
			"a map names the external tests of a package by its directory", nil,
			map[string][]string{"libs/b": {"libs/b/x_test"}, "libs/c": {"libs/c/x_test"}}, nil, nil, "",
		},
		{
			"a map names a package as the tests of a package of another module would be", nil,
			map[string][]string{"libs/c": {"libs/a/x_test"}}, nil,
			[]string{"libs/c"}, "the module builds with libs/a/x_test, some of whose code may be generated from it",
		},
		{
			"a map names a package as the tests of one that is not there would be", nil,
			map[string][]string{"libs/c": {"libs/c/mocks_test"}}, nil,
			[]string{"libs/c"}, "the module builds with libs/c/mocks_test",
		},
		{
			"generated code lies in a directory named as the tests of a package", nil,
			map[string][]string{"libs/c": {"libs/c/x_test/lone.go#New"}}, nil,
			[]string{"libs/c"}, "the module builds with libs/c/x_test",
		},
		{
			"a further plugin's code, beside a hand-written file",
			map[string]listedPackage{"libs/c/mocks": {}, "libs/c/x": {Imports: []string{"libs/c/mocks"}}},
			map[string][]string{"libs/c": {"libs/c/mocks/lone.go#New"}},
			func(c *clone) { c.add("libs/c/mocks/doc.go", handWritten) },
			[]string{"libs/c"}, "the module builds with libs/c/mocks, some of whose code may be generated from it: the modules' maps do not show that the repository held all of it",
		},
		{
			// No test of libs/a links the package: the map of libs/c shows
			// what it holds.
			"the code in another package than the go_package, beside a hand-written file",
			map[string]listedPackage{"libs/a/pb": {}, "libs/c/x": {Imports: []string{"libs/a/pb"}}},
			map[string][]string{"libs/c": {"libs/a/pb/lone.pb.go#init"}},
			func(c *clone) { c.add("libs/a/pb/text.go", handWritten) },
			[]string{"libs/a", "libs/c"}, "the module builds with libs/a/pb",
		},
		{
			"a package of another module that no test links",
			map[string]listedPackage{"libs/a/pb": {}, "libs/c/cmd": {Imports: []string{"libs/a/pb"}}}, nil,
			func(c *clone) {
				c.add("libs/a/pb/text.go", handWritten)
				c.add("libs/c/cmd/main.go", handWritten)
			},
			[]string{"libs/c"}, "the module builds with libs/a/pb",
		},
		{
			"a package that came after the maps were recorded",
			map[string]listedPackage{"libs/c/mocks": {}}, nil,
			func(c *clone) { c.came("libs/c/mocks/doc.go", handWritten) },
			[]string{"libs/c"}, "the module builds with libs/c/mocks",
		},
		{
			"a package of which the repository held no Go file", nil,
			map[string][]string{"libs/c": {"libs/c/mocks"}},
			func(c *clone) { c.add("libs/c/mocks/README.md", "Mocks.\n") },
			[]string{"libs/c"}, "the module builds with libs/c/mocks",
		},
		{
			"a package without functions of which the repository held no Go file", nil,
			map[string][]string{"libs/c": {"libs/c/kinds#"}}, nil,
			[]string{"libs/c"}, "the module builds with libs/c/kinds",
		},
		{
			"a package in a directory of generated code",
			map[string]listedPackage{"libs/c/mocks/gen": {}}, nil,
			func(c *clone) { c.add("libs/c/mocks/gen/doc.go", handWritten) },
			[]string{"libs/c"}, "the module builds with libs/c/mocks/gen, which may be generated from it: the config's generated.dirs names its directory",
		},
		{
			"a package that is there no longer, and that nothing asks for", nil,
			map[string][]string{"libs/c": {"libs/c/old"}},
			func(c *clone) { c.went("libs/c/old/old.go", handWritten) }, nil, "",
		},
		{
			"a package that is there no longer, and that the module still asks for",
			map[string]listedPackage{"libs/c/x": {Imports: []string{"libs/c/old"}}},
			map[string][]string{"libs/c": {"libs/c/old"}},
			func(c *clone) { c.went("libs/c/old/old.go", handWritten) },
			[]string{"libs/c"}, "the module builds with libs/c/old, which is not there when the matrix is made and may be generated from it",
		},
		{
			"a package of which the tree holds the generator alone, behind a build constraint",
			map[string]listedPackage{"libs/c/x": {Imports: []string{"libs/c/mocks"}}},
			map[string][]string{"libs/c": {"libs/c/mocks"}},
			func(c *clone) { c.add("libs/c/mocks/main.go", "//go:build ignore\n\npackage main\n") },
			[]string{"libs/c"}, "the module builds with libs/c/mocks, which is not there when the matrix is made",
		},
		{
			// Generated code that libs/c builds with imported libs/a/y when
			// the maps were recorded; libs/a/y imports the code since.
			"a package the module built with when it was recorded imports the code now",
			map[string]listedPackage{"libs/a/x": {Imports: []string{"libs/a/y"}}, "libs/a/y": {Imports: []string{"libs/lone/api/gen/example/lone/v1"}}},
			map[string][]string{"libs/c": {"libs/a/y"}},
			func(c *clone) { c.add("libs/a/y/y.go", handWritten) },
			[]string{"libs/a", "libs/c", "libs/u"}, "the code of libs/lone/api/gen/example/lone/v1, which the module builds with, is generated from it",
		},
		{
			// The map of libs/u shows the one package go list names.
			"a module without tests and without a map, which may hold generated packages nothing imports",
			map[string]listedPackage{"libs/u/x": {Imports: []string{"libs/c/x"}}},
			map[string][]string{"libs/c": {noMap}}, nil,
			[]string{"libs/c"}, "no map of the module is at hand",
		},
		{
			"a module without a map, under whose name lies the map of another module",
			map[string]listedPackage{"libs/u/x": {Imports: []string{"libs/c/x"}}},
			map[string][]string{"libs/c": {noMap, "libs/u"}}, nil,
			[]string{"libs/c"}, "no map of the module is at hand",
		},
		{
			"git does not list the files of the maps' commit", nil, nil,
			func(c *clone) { c.brokenTree = mapsCommit },
			[]string{"libs/a", "libs/b", "libs/c", "libs/d", "libs/s", "libs/t", "libs/u"}, "the module builds with libs/a/x",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := protoWorkspace(t, c.packages)
			if c.edit != nil {
				c.edit(r)
			}
			r.change("proto/example/lone/v1/lone.proto", protoFile("lone", "message Lone { string name = 1; }\n"))
			got, log := jobsKept(t, r, c.recorded)
			want := append([]string{"apps/fleetctl"}, c.want...)
			if !slices.Equal(got, want) {
				t.Errorf("the jobs that stay are %q, want %q\n%v", got, want, log)
			}
			if last := want[len(want)-1]; !strings.Contains(log[last], c.why) {
				t.Errorf("the job of %s stays with %q, want it to hold %q", last, log[last], c.why)
			}
		})
	}
}

// Before the maps are at hand, a module is worth one where the tree alone
// does not keep its job: libs/c builds with a generated package no rule
// answers for, and libs/b holds one in a directory of generated code.
func TestAChangedProtoFileLeavesTheModulesWorthAMap(t *testing.T) {
	t.Parallel()
	r := protoWorkspace(t, map[string]listedPackage{"libs/c/x": {Imports: []string{"libs/c/mocks"}}, "libs/b/mocks/gen": {}})
	r.add("libs/b/mocks/gen/doc.go", "package gen\n")
	r.change("proto/example/a/v1/a.proto", protoSources["proto/example/a/v1/a.proto"]+"message More {}\n")
	matrix := filepath.Join(t.TempDir(), "matrix.json")
	data, err := json.Marshal(r.jobs())
	if err != nil {
		t.Fatalf("write the matrix: %v", err)
	}
	if err := os.WriteFile(matrix, data, 0o600); err != nil {
		t.Fatalf("write the matrix: %v", err)
	}
	var stdout bytes.Buffer
	if err := r.do(&stdout, "prune", "-candidates", "-root", r.root, "-matrix", matrix, "-mode", "on", "-base", firstCommit, "-head", secondCommit); err != nil {
		t.Fatalf("prune -candidates: %v", err)
	}
	if got, want := stdout.String(), "libs/s\n"; got != want {
		t.Errorf("the candidates are %q, want %q", got, want)
	}
}
