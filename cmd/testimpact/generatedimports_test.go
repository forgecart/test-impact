// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// generatedConfig is a config of whose fixtures the packages under a directory
// gen are generated, some from the proto files.
func generatedConfig(t *testing.T) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "generated.testimpact.yaml")
	if err := os.WriteFile(file, []byte(fixtureConfigText+"generated:\n  dirs: [gen]\n  proto: {root: proto}\n"), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	return file
}

// emptyPlan is a file of a plan of the module e2e that picks no test.
func emptyPlan(t *testing.T) string {
	t.Helper()
	plan := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(plan, []byte(`{"module": "e2e", "mode": "empty"}`), 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	return plan
}

// The recording has the generated code at hand, which no plan has: the map says
// what each of its packages imports, those outside the workspace too, in each
// build of the tests. The files of another build count, the test files do not,
// and of a package that the repository holds a plan reads the tree.
func TestRecordTellsWhatGeneratedCodeImports(t *testing.T) {
	t.Parallel()
	r := newClone(t)
	r.config = generatedConfig(t)
	r.commits = []string{firstCommit}
	r.write("libs/p/p.go", "package p\n\nimport \"errors\"\n\nvar Lost = errors.New(\"lost\")\n")
	r.write("libs/gen/a/a.pb.go", "package a\n\nimport (\n\t\"sync\"\n\n\t\"example.org/wire\"\n\n\t\""+fixturePrefix+"libs/p\"\n)\n\nfunc init() { wire.Register() }\n")
	r.write("libs/gen/a/a_test.go", "package a\n\nimport \"testing\"\n")
	r.write("libs/gen/b/b.go", "package b\n")
	r.write("libs/gen/b/race.go", "//go:build race\n\npackage b\n\nimport \"os\"\n")
	r.tracked = "libs/p/p.go\x00"
	pkg := func(importPath string, more map[string]any) string {
		of := map[string]any{"ImportPath": fixturePrefix + importPath, "Dir": filepath.Join(r.root, filepath.FromSlash(strings.TrimSuffix(importPath, ".test")))}
		for key, value := range more {
			of[key] = value
		}
		line, err := json.Marshal(of)
		if err != nil {
			t.Fatal(err)
		}
		return string(line) + "\n"
	}
	r.listed = pkg("libs/p", map[string]any{"GoFiles": []string{"p.go"}, "Imports": []string{"errors"}}) +
		pkg("libs/gen/a", map[string]any{"GoFiles": []string{"a.pb.go"}, "TestGoFiles": []string{"a_test.go"}, "Imports": []string{"sync", "example.org/wire", fixturePrefix + "libs/p"}}) +
		pkg("libs/gen/b", map[string]any{"GoFiles": []string{"b.go"}, "IgnoredGoFiles": []string{"race.go"}}) +
		pkg("libs/gen/b.test", map[string]any{"Deps": []string{"testing"}})
	out := filepath.Join(t.TempDir(), "map.json.gz")
	if err := r.do(io.Discard, "record", "-root", r.root, "-module", "e2e", "-plan", emptyPlan(t), "-out", out); err != nil {
		t.Fatalf("record: %v", err)
	}
	if at := slices.IndexFunc(r.calls, func(call string) bool { return strings.HasPrefix(call, "go list ") }); at < 0 || !strings.Contains(r.calls[at], ",IgnoredGoFiles,") {
		t.Errorf("ran %q, want a go list that is asked for the files that another build has", r.calls)
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	if got := m.Packages["libs/gen/a"].Builds; len(got) != 1 || got[0].Builds != nil || !got[0].Starts || !slices.Equal(got[0].Imports, []string{fixturePrefix + "libs/p", "example.org/wire", "sync"}) {
		t.Errorf("the map says of the first package %+v, want its three imports for every build, and that it starts", got)
	}
	if got := m.Packages["libs/gen/b"].Builds; len(got) != 2 || len(got[0].Imports) != 0 || !slices.Equal(got[1].Imports, []string{"os"}) || len(got[1].Builds) != 1 || !strings.HasSuffix(got[1].Builds[0], " race") {
		t.Errorf("the map says of the second package %+v, want none, and os with the race detector", got)
	}
	if got := m.Packages["libs/p"].Builds; got != nil {
		t.Errorf("the map says of a package of the repository %+v, want nothing", got)
	}
}

// A landing that reaches no test is recorded by nothing, and nobody read what was
// generated since: of a package whose proto file it had import another, the map
// says no more what it imports.
func TestMergeOfNoRecordingForgetsTheImportsOfCodeGeneratedAnew(t *testing.T) {
	t.Parallel()
	file := func(name, more string) string {
		return "syntax = \"proto3\";\n\npackage " + name + ";\n\noption go_package = \"" + fixturePrefix + "libs/gen/" + name + "\";\n\n" + more + "message Part {}\n"
	}
	r, before := twoTests(t)
	r.config = generatedConfig(t)
	builds := []testimpact.BuildImports{{Imports: []string{"sync"}, Starts: true}}
	for _, name := range []string{"a", "b"} {
		before.Packages["libs/gen/"+name] = testimpact.Package{Builds: builds}
		r.blobs[firstCommit+":proto/"+name+".proto"] = file(name, "")
	}
	previous := r.writeMap("before", before)
	r.changed = "M\x00proto/a.proto\x00M\x00proto/b.proto\x00"
	r.commits = append([]string{secondCommit}, r.commits...)
	r.history = []string{firstCommit, secondCommit}
	r.write("proto/a.proto", file("a", "import \"google/protobuf/any.proto\";\n"))
	r.write("proto/b.proto", file("b", "// A part.\n"))
	out := filepath.Join(t.TempDir(), "map.json.gz")
	if err := r.do(io.Discard, "merge", "-root", r.root, "-previous", previous, "-plan", emptyPlan(t), "-out", out); err != nil {
		t.Fatalf("merge: %v", err)
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	if a, b := m.Packages["libs/gen/a"].Builds, m.Packages["libs/gen/b"].Builds; a != nil || len(b) != 1 {
		t.Errorf("the map says %+v of the package whose proto file gained an import and %+v of the one with a comment, want nothing and what the map before says", a, b)
	}
}
