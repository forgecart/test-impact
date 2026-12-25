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

// mapsCommit is the commit the modules' maps were recorded at, and
// everyCommit the one every test was last recorded at together where the maps
// are of a part. The base (firstCommit) came after both.
var mapsCommit, everyCommit = strings.Repeat("4", 40), strings.Repeat("3", 40)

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
	c.ancestors = []string{firstCommit + " " + secondCommit}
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
// A map is one of a recording of every test. It holds, of the packages go
// list names and the maps' commit has files of, the ones its module builds
// with, and with their functions those the one test binary of the module
// links, the one of its package x. It holds no generated package, so that a
// case shows what the tree alone says of them. recorded adds to it, by
// module: a package by its directory, one the test binary links
// ("<directory>#", or "<file>#<function>" with a function of it), or noMap.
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

// jobs is the matrix of a job for every module go.work uses, but the jobless.
func (c *clone) jobs() []map[string]string {
	var jobs []map[string]string
	for line := range strings.Lines(c.blobs[secondCommit+":go.work"]) {
		module, ok := strings.CutPrefix(strings.TrimSuffix(line, "\n"), "\t./")
		if !ok || slices.Contains(c.jobless, module) {
			continue
		}
		project := module
		if slices.Contains(c.targets, module) {
			project += ":e2e"
		}
		jobs = append(jobs, map[string]string{"project": project, "dir": module})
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
				var imports []string
				for _, imported := range append(append(slices.Clone(p.Imports), p.TestImports...), p.XTestImports...) {
					imports = append(imports, strings.TrimPrefix(imported, fixturePrefix))
				}
				packages[dir] = testimpact.Package{Imports: imports}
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
		packages[dir] = packages[dir] // with what the listing says it imports
	}
	ran := testimpact.Recorded{Test: testimpact.Test{Package: module + "/x", Name: "TestX", Passed: true}}
	m := testimpact.Build(mapsCommit, module, functions, []testimpact.Recorded{ran}, packages)
	m.FullCommit = mapsCommit
	var paths []string
	for dir := range linked {
		paths = append(paths, fixturePrefix+dir)
	}
	m.SetLinked(map[string][]string{module + "/x": paths})
	if c.remap != nil {
		c.remap(m)
	}
	return m
}

// part makes the maps ones of a recording of a part of the tests: every test
// was last recorded together at everyCommit, the files changed since then,
// and a test binary came to link the packages unseen, of whose functions a map
// holds none, and did not run since.
func (c *clone) part(changed []string, unseen ...string) {
	c.diffs = map[string]string{everyCommit + " " + mapsCommit: ""}
	for _, file := range changed {
		c.diffs[everyCommit+" "+mapsCommit] += "M\x00" + file + "\x00"
	}
	c.remap = func(m *testimpact.Map) {
		m.FullCommit = everyCommit
		m.Funcs = slices.DeleteFunc(m.Funcs, func(key string) bool {
			file, _, _ := strings.Cut(key, "#")
			return slices.Contains(unseen, path.Dir(file))
		})
	}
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
			"a file whose code lies in a module without a job: the jobs that build with it show that it can be generated",
			map[string]listedPackage{"apps/fleetctl/x": {}},
			func(c *clone) {
				c.config = exampleWithout(c.t, everyProtoInput, everyProtoPackage)
				c.jobless = []string{"libs/a"}
				c.change(a, protoSources[a]+"message More {}\n")
			},
			[]string{"libs/d", "libs/t", "libs/u"}, nil,
		},
		{
			// What the package imports is read from the proto files, though no
			// other package imports it.
			"a file whose code a module does not build with, whose test alone imports a service package",
			map[string]listedPackage{"libs/t/x": {TestImports: []string{"libs/a/api/gen/example/a/v1/av1connect"}}},
			func(c *clone) { c.change(lone, protoSources[lone]+"message More {}\n") },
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
		{
			"Go code beside the proto files, which names a generator's call and holds none", nil,
			func(c *clone) {
				c.change("proto/example/a/v1/doc.go", "package av1\n\n// The line //go:generate buf generate stands in tools/proto.go.\n")
			}, nil, nil,
		},
		{"a program under testdata", nil, func(c *clone) { c.change("proto/testdata/main.go", "package main\n") }, nil, nil},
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
			"a Go file beside the proto files runs the generator another way", nil, nil,
			func(c *clone) {
				c.add("proto/generate.go", "package proto\n\n//go:generate buf generate --template buf.gen.yaml\n")
				c.change("proto/generate.go", "package proto\n\n//go:generate buf generate --template other.gen.yaml\n")
			},
			everyJob, "libs/c", "proto/generate.go changed: it lies beside the proto files code is generated from, and may run the generator",
		},
		{
			"a Go file beside the proto files that ran the generator went", nil, nil,
			func(c *clone) {
				c.add("proto/generate.go", "package proto\n\n//go:generate\tbuf generate\n")
				c.change("proto/generate.go", "")
			},
			everyJob, "libs/c", "may run the generator",
		},
		{
			"a program beside the proto files", nil, nil,
			func(c *clone) { c.change("proto/gen/main.go", "//go:build ignore\n\npackage main\n") },
			everyJob, "libs/c", "may run the generator",
		},
		{
			"a Go file beside the proto files that does not parse", nil, nil,
			func(c *clone) { c.change("proto/generate.go", "package {{.Name}}\n") },
			everyJob, "libs/c", "may run the generator",
		},
		{
			"a file whose code no module holds", map[string]listedPackage{"apps/fleetctl/x": {}}, nil,
			func(c *clone) {
				c.config = exampleWithout(c.t, everyProtoInput, everyProtoPackage)
				c.change("proto/example/new/v1/new.proto", protoFile("new", "message New {}\n"))
			},
			everyJob, "libs/c", "no job of the matrix builds with the code generated from it",
		},
		{
			// libs/b holds the code of b.proto, and no other package imports
			// it: a file that breaks the generation would break every job.
			"a file whose code only a module without a job holds",
			map[string]listedPackage{"apps/fleetctl/x": {}, "libs/a/x": {}, "libs/d/x": {}, "libs/s/x": {}, "libs/t/x": {}}, nil,
			func(c *clone) {
				c.config = exampleWithout(c.t, everyProtoInput, everyProtoPackage)
				c.jobless = []string{"libs/a", "libs/b", "libs/d"}
				c.change("proto/example/b/v1/b.proto", protoSources["proto/example/b/v1/b.proto"]+"message Broken { Missing m = 1; }\n")
			},
			[]string{"apps/fleetctl", "libs/c", "libs/s", "libs/t", "libs/u"}, "libs/c", "no job of the matrix builds with the code generated from it",
		},
		{
			"a module that builds with a generated package no rule answers for", map[string]listedPackage{c1: {Imports: []string{"libs/c/other/gen"}}},
			map[string][]string{"libs/c": {"libs/c/other/gen"}}, more,
			[]string{"apps/fleetctl", "libs/a", "libs/c", "libs/d", "libs/t", "libs/u"},
			"libs/c", "the module builds with libs/c/other/gen, which is not there when the matrix is made and may be generated from it",
		},
		{
			"a module that builds with one in a file that a build constraint keeps out of the listing",
			map[string]listedPackage{c1: {IgnoredGoFiles: []string{"x_windows.go"}}},
			map[string][]string{"libs/c": {"libs/c/made"}},
			func(c *clone) {
				c.add("libs/c/x/x_windows.go", "package x\n\nimport _ \""+fixturePrefix+"libs/c/made\"\n")
				more(c)
			},
			[]string{"apps/fleetctl", "libs/a", "libs/c", "libs/d", "libs/t", "libs/u"},
			"libs/c", "the module builds with libs/c/made, which is not there when the matrix is made and may be generated from it",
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
			// What libs/b:e2e runs is not known here, nor that it generates.
			"a file whose code only the module of a job of a target of its own builds with",
			map[string]listedPackage{"apps/fleetctl/x": {}, "libs/a/x": {}, "libs/d/x": {}, "libs/s/x": {}, "libs/t/x": {}}, nil,
			func(c *clone) {
				c.config = exampleWithout(c.t, everyProtoInput, everyProtoPackage)
				c.jobless, c.targets = []string{"libs/a", "libs/d"}, []string{"libs/b"}
				c.change("proto/example/b/v1/b.proto", protoSources["proto/example/b/v1/b.proto"]+"message Broken { Missing m = 1; }\n")
			},
			[]string{"apps/fleetctl", "libs/c", "libs/s", "libs/t", "libs/u"}, "libs/c", "no job of the matrix builds with the code generated from it",
		},
		{
			// libs/t builds with a tag alone, and so does the package: its test
			// is what the changed code breaks.
			"a package whose every file a build constraint keeps out of the listing, which a file without one imports",
			map[string]listedPackage{"libs/t/x": {Imports: []string{"libs/c/slow"}}},
			map[string][]string{"libs/c": {"libs/c/slow"}, "libs/t": {"libs/c/slow"}},
			func(c *clone) {
				c.add("libs/c/slow/slow.go", "//go:build slow\n\npackage slow\n")
				c.add("libs/c/slow/slow_test.go", "//go:build slow\n\npackage slow\n\nimport _ \""+fixturePrefix+"libs/a/api/gen/example/a/v1\"\n")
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

// A package may lie behind a build constraint whole, and a file without one
// import it: go list then does not name it, and what its files import counts
// all the same, for the module that holds it and for the one that imports it.
// The first builds with nothing else that could be missing: its map does not
// name the package, and that does not keep its job.
func TestAPackageBehindABuildConstraintCountsThoughGoListDoesNotNameIt(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, changed string
		want          []string
	}{
		{"what it imports changed", "libs/b/x/x.go", []string{"libs/b", "libs/c", "libs/t"}},
		{"what it does not import changed", "libs/d/x/x.go", []string{"libs/d"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := protoWorkspace(t, map[string]listedPackage{"libs/t/x": {Imports: []string{"libs/c/slow"}}})
			r.add("libs/c/slow/slow.go", "//go:build slow\n\npackage slow\n\nimport _ \""+fixturePrefix+"libs/b/x\"\n")
			r.change(c.changed, "package x\n\nvar More int\n")
			got, log := jobsKept(t, r, map[string][]string{"libs/t": {"libs/c/slow"}})
			if !slices.Equal(got, c.want) {
				t.Errorf("the jobs that stay are %q, want %q\n%v", got, c.want, log)
			}
		})
	}
}

// A module may build with a package only through generated code, which its map
// names. Where that package came to import a generated one since the map was
// recorded, what it builds with is not known, whatever changed.
func TestAPackageAnotherCameToImportSinceTheMapKeepsTheJob(t *testing.T) {
	t.Parallel()
	r := protoWorkspace(t, map[string]listedPackage{"libs/a/y": {Imports: []string{"libs/a/made"}}})
	r.add("libs/a/y/y.go", "package y\n")
	r.change("libs/d/x/x.go", "package x\n\nvar More int\n")
	got, log := jobsKept(t, r, map[string][]string{"libs/c": {"libs/a/y"}})
	if want := []string{"libs/a", "libs/c", "libs/d"}; !slices.Equal(got, want) {
		t.Errorf("the jobs that stay are %q, want %q\n%v", got, want, log)
	}
	if want := "it imports libs/a/made, which is not there when the matrix is made"; !strings.Contains(log["libs/c"], want) {
		t.Errorf("the job of libs/c stays with %q, want it to hold %q", log["libs/c"], want)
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
			// The change to libs/c/x that came to import the package picked no
			// test: what no test executes calls it.
			"a further plugin's code, in a package that a test binary came to link and did not run since",
			map[string]listedPackage{"libs/c/mocks": {}, "libs/c/x": {Imports: []string{"libs/c/mocks"}}}, nil,
			func(c *clone) {
				c.add("libs/c/mocks/doc.go", handWritten)
				c.part([]string{"libs/c/x/x.go"}, "libs/c/mocks")
			},
			[]string{"libs/c"}, "the module builds with libs/c/mocks, some of whose code may be generated from it",
		},
		{
			"the same in a package of another module",
			map[string]listedPackage{"libs/a/pb": {}, "libs/c/x": {Imports: []string{"libs/a/pb"}}}, nil,
			func(c *clone) {
				c.add("libs/a/pb/text.go", handWritten)
				c.part([]string{"libs/c/x/x.go"}, "libs/a/pb")
			},
			[]string{"libs/a", "libs/c"}, "the module builds with libs/a/pb",
		},
		{
			// The map holds the functions of a file that a landing changed,
			// whichever binary ran.
			"the same where the map holds the functions of the hand-written file",
			map[string]listedPackage{"libs/c/mocks": {}, "libs/c/x": {Imports: []string{"libs/c/mocks"}}}, nil,
			func(c *clone) {
				c.add("libs/c/mocks/doc.go", handWritten)
				c.part([]string{"libs/c/x/x.go"})
			},
			[]string{"libs/c"}, "the module builds with libs/c/mocks",
		},
		{
			"a package of names alone, which a binary linked at the last recording of every test",
			map[string]listedPackage{"libs/a/names": {}, "libs/c/x": {Imports: []string{"libs/a/names"}}}, nil,
			func(c *clone) {
				c.add("libs/a/names/names.go", handWritten)
				c.part([]string{"libs/a/x/x.go"}, "libs/a/names")
			}, nil, "",
		},
		{
			// The generated code may import it only since every test was last
			// recorded: it says nothing of what a binary showed then.
			"a package of names alone, which generated code imports",
			map[string]listedPackage{"libs/a/names": {}, "libs/c/mocks": {Imports: []string{"libs/a/names"}}, "libs/c/x": {Imports: []string{"libs/c/mocks"}}},
			map[string][]string{"libs/c": {"libs/c/mocks/lone.go#New"}},
			func(c *clone) {
				c.add("libs/a/names/names.go", handWritten)
				c.add("libs/c/mocks/doc.go", handWritten)
				c.part(nil, "libs/a/names")
			},
			[]string{"libs/a", "libs/c"}, "the module builds with libs/a/names",
		},
		{
			"the maps are of two commits, and the first of them held none of the files", nil, nil,
			func(c *clone) {
				c.remap = func(m *testimpact.Map) {
					if m.Module == "apps/fleetctl" {
						m.Commit, m.FullCommit = everyCommit, everyCommit
					}
				}
			}, nil, "",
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
			"the same of a package that a test alone imports",
			map[string]listedPackage{"libs/c/x": {TestImports: []string{"libs/c/mocks"}}},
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
			r.change("README.md", "The proto file is not the last file of the change.\n")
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

// Of the packages the test binaries link, a map shows those of a binary that
// ran for the recording. In every case the tests of libs/c/x, which imports
// util and names, and of libs/c/y, which imports mocks, ran last at the last
// recording of every test; util imports kinds, and that one units. A test
// executed functions of x, y and util; the others have none the map holds.
func TestAMapShowsThePackagesOfTheBinariesThatRan(t *testing.T) {
	t.Parallel()
	const (
		x, y, util, names, kinds, units, mocks = "libs/c/x", "libs/c/y", "libs/c/util", "libs/c/names", "libs/c/kinds", "libs/c/units", "libs/c/mocks"
		hand                                   = mocks + "/hand.go#Hand"
	)
	all := []string{kinds, mocks, names, units, util, x, y}
	part := func(m *testimpact.Map) { m.FullCommit = everyCommit }
	// known makes hand a function of the map, which the test of y executed or
	// not.
	known := func(executed bool) func(m *testimpact.Map) {
		return func(m *testimpact.Map) {
			part(m)
			m.Funcs = append(m.Funcs, hand)
			if executed {
				m.Tests[1].Executed = append(m.Tests[1].Executed, len(m.Funcs)-1)
			}
		}
	}
	cases := []struct {
		name      string
		edit      func(m *testimpact.Map)
		changed   []string            // since the last recording of every test
		imports   map[string][]string // in place of what the tree says a package imports
		generated string
		want      []string
	}{
		{name: "every test was recorded", want: all},
		{
			name: "the shard of y was lost, or it has a test binary and no test",
			edit: func(m *testimpact.Map) { m.Tests = m.Tests[:1] }, want: []string{kinds, names, units, util, x},
		},
		{
			name: "the binary of y did not build",
			edit: func(m *testimpact.Map) { m.Tests[1].Passed, m.Tests[1].Executed = false, nil }, want: []string{kinds, names, units, util, x},
		},
		{
			name: "the test of y failed when it had run", edit: func(m *testimpact.Map) { m.Tests[1].Passed = false }, want: all,
		},
		{
			name: "the test of y executed no function of the workspace", edit: func(m *testimpact.Map) { m.Tests[1].Executed = nil }, want: all,
		},
		{name: "a part was recorded, and nothing changed", edit: part, want: all},
		{name: "y came to import mocks", edit: part, changed: []string{y + "/y.go"}, want: []string{kinds, names, units, util, x, y}},
		{
			// The function is in the map for a change of its file.
			name: "y came to import mocks, and the map holds a function of it that no test executed",
			edit: known(false), changed: []string{y + "/y.go"}, want: []string{kinds, names, units, util, x, y},
		},
		{name: "the same, and a test executed the function", edit: known(true), changed: []string{y + "/y.go"}, want: all},
		{name: "util changed, and x still imports it", edit: part, changed: []string{util + "/util.go"}, want: []string{mocks, names, util, x, y}},
		{name: "a test of x came to import names", edit: part, changed: []string{x + "/x_test.go"}, want: []string{kinds, mocks, units, util, x, y}},
		{name: "a file beside the Go files of x changed", edit: part, changed: []string{x + "/README.md"}, want: all},
		{
			name: "the tests of x alone import names, and those of util alone kinds",
			edit: part, imports: map[string][]string{x: {util}, util: {}, y: {mocks}, kinds: {units}}, want: []string{mocks, names, util, x, y},
		},
		{name: "a part of util is generated: it may import kinds since", edit: part, generated: util, want: []string{mocks, names, util, x, y}},
		{name: "the map does not say when every test was recorded", edit: func(m *testimpact.Map) { m.FullCommit = "" }, want: []string{util, x, y}},
		{name: "git does not know the commit every test was recorded at", edit: part, changed: []string{""}, want: []string{util, x, y}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			imports := map[string][]string{x: {util, names}, util: {kinds}, kinds: {units}, y: {mocks}}
			packages := map[string]testimpact.Package{}
			for dir, imported := range imports {
				packages[dir] = testimpact.Package{Imports: imported}
			}
			ran := func(dir string, functions ...string) testimpact.Recorded {
				return testimpact.Recorded{Test: testimpact.Test{Package: dir, Name: "Test", Passed: true}, Funcs: functions}
			}
			m := testimpact.Build(mapsCommit, "libs/c", nil, []testimpact.Recorded{ran(x, x+"/x.go#Run", util+"/util.go#Run"), ran(y, y+"/y.go#Run")}, packages)
			links := map[string][]string{x: {"strings"}}
			for _, dir := range []string{x, util, names, kinds, units} {
				links[x] = append(links[x], fixturePrefix+dir)
			}
			links[y] = []string{fixturePrefix + y, fixturePrefix + mocks}
			m.SetLinked(links)
			m.FullCommit = mapsCommit
			if c.edit != nil {
				c.edit(m)
			}
			if c.imports != nil {
				imports = c.imports
			}
			r := newClone(t)
			since := everyCommit + " " + mapsCommit
			r.diffs = map[string]string{since: ""}
			for _, file := range c.changed {
				r.diffs[since] += "M\x00" + file + "\x00"
				if file == "" {
					r.brokenDiff = since
				}
			}
			reached := &reach{cfg: exampleConfig(t), git: &git{ctx: t.Context(), root: r.root, programs: r}, imports: imports}
			changed := reached.changedSince(m.FullCommit, m.Commit)
			got := slices.Sorted(maps.Keys(reached.shownBy(m, map[string]bool{c.generated: true}, changed)))
			if !slices.Equal(got, c.want) {
				t.Errorf("the map shows %q, want %q", got, c.want)
			}
		})
	}
}
