// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// A recording reads what the code that the test binaries hold beside the
// repository's own Go files asks of methods: the packages outside the
// workspace, cgo files and the templates they embed among them, and the files
// of the workspace that git does not track. The repository's own are left to
// the plan, which reads them in the tree it judges, and the tests of a
// package outside are in no binary. What a file selects counts only where it
// may know a type of the repository: a generated one, and one of a package
// that depends on it.
func TestRecordReadsWhatTheCodeOutsideAsksOfMethods(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		// dep are the Go files go list names of the package outside, as JSON.
		dep  string
		want []string
		says string
	}{
		{"every file is read", `"GoFiles": ["dep.go"], "CgoFiles": ["c.go"], "TestGoFiles": ["dep_test.go"], "EmbedFiles": ["page.tmpl", "gen.go"]`, []string{"Cgo", "Close", "Generated", "Paged", "Picked", "Selected", "V"}, ""},
		{"go list names no file of a package", `"TestGoFiles": ["dep_test.go"]`, nil, "go list names no Go file of example.org/dep"},
		{"a file is not there", `"GoFiles": ["gone.go"]`, nil, "read a file of example.org/dep"},
		{"a file that it embeds is not there", `"GoFiles": ["dep.go"], "EmbedFiles": ["gone.tmpl"]`, nil, "read a file of example.org/dep"},
		{"a file does not parse", `"GoFiles": ["broken.go"]`, nil, "a Go file of the package example.org/dep does not parse"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := onePackage(t, map[string]testRun{"TestA": {prints: "--- PASS: TestA (0.00s)\nPASS\n"}}, []string{"TestA"}, map[string]string{"e2e/lib/port.go": "package lib\n\ntype T interface{ Tracked() }\n\nfunc F(v V) { v.Written() }\n"})
			r.write("e2e/lib/lib.gen.go", "package lib\n\ntype G interface{ Generated() }\n\nfunc G(v V) { v.Selected() }\n")
			dep := t.TempDir()
			for file, body := range map[string]string{
				"dep.go": "package dep\n\ntype Closer interface{ Close() error }\n\nfunc F(v V) { v.Unknowing() }\n", "kit.go": "package kit\n\nfunc F(v lib.V) { v.Picked() }\n", "c.go": "package dep\n\nimport \"C\"\n\ntype C interface{ Cgo() }\n",
				"dep_test.go": "package dep\n\ntype T interface{ Tested() }\n", "broken.go": "package dep\n\nfunc (\n",
				"page.tmpl": "<b>{{.Paged}}</b>", "gen.go": "package main\n\ntype T interface{ Written() }\n",
			} {
				if err := os.WriteFile(filepath.Join(dep, file), []byte(body), 0o600); err != nil {
					t.Fatalf("write %s: %v", file, err)
				}
			}
			const lib = `"ImportPath": "` + fixturePrefix + `e2e/lib", `
			r.listed = strings.Replace(r.listed, lib, lib+`"GoFiles": ["lib.go", "port.go", "lib.gen.go"], `, 1)
			// The test binary: what it links, the package under test among
			// it, which has test files alone, and its main package, a file
			// that go test writes and none can read here.
			r.listed = strings.TrimSuffix(strings.TrimSpace(r.listed), "}") + `, "GoFiles": ["/nowhere/_testmain.go"], "Deps": ["` + fixturePrefix + `e2e/lib", "` + fixturePrefix + `e2e/host", "example.org/dep", "example.org/kit"]}
{"ImportPath": "example.org/dep", "Dir": "` + dep + `", ` + c.dep + `, "Deps": ["errors"]}
{"ImportPath": "example.org/kit", "Dir": "` + dep + `", "GoFiles": ["kit.go"], "Deps": ["errors", "` + fixturePrefix + `e2e/lib"]}
`
			out := filepath.Join(t.TempDir(), "map.json.gz")
			var stdout bytes.Buffer
			if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", out); err != nil {
				t.Fatalf("record: %v\n%s", err, stdout.String())
			}
			m, problem := readMap(out)
			if m == nil {
				t.Fatalf("the map: %s", problem)
			}
			if c.want == nil {
				if m.Methods != nil || !strings.Contains(stdout.String(), c.says) {
					t.Errorf("the map says %+v, printed %q, want none and a line that says %q", m.Methods, stdout.String(), c.says)
				}
				return
			}
			if m.Methods == nil || !slices.Equal(m.Methods.Names, c.want) || strings.Contains(stdout.String(), "asks for") {
				t.Errorf("the map says %+v, printed %q, want the methods %q", m.Methods, stdout.String(), c.want)
			}
		})
	}
}

// A landing that reaches no test is recorded by nothing, and the map before
// is carried to it. The code generated from a source it changed was read by
// nobody: what the source names, before and after, may be asked for.
func TestMergeOfNoRecordingKeepsWhatAChangedSourceNames(t *testing.T) {
	t.Parallel()
	r, before := twoTests(t)
	before.Methods = &testimpact.Methods{Names: []string{"Close"}}
	previous := r.writeMap("before", before)
	r.changed = "M\x00proto/x.proto\x00M\x00docs/notes.md\x00"
	r.commits = append([]string{secondCommit}, r.commits...)
	r.history = []string{firstCommit, secondCommit}
	r.blobs[firstCommit+":proto/x.proto"] = "rpc Whole();"
	r.blobs[firstCommit+":docs/notes.md"] = "Read"
	r.write("proto/x.proto", "rpc Half();")
	r.write("docs/notes.md", "Write")
	plan := filepath.Join(t.TempDir(), "plan.json")
	if err := os.WriteFile(plan, []byte(`{"module": "e2e", "mode": "empty"}`), 0o600); err != nil {
		t.Fatalf("write the plan: %v", err)
	}
	out := filepath.Join(t.TempDir(), "map.json.gz")
	if err := r.do(io.Discard, "merge", "-root", r.root, "-previous", previous, "-plan", plan, "-out", out); err != nil {
		t.Fatalf("merge: %v", err)
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	if want := []string{"Close", "Half", "Whole", "rpc"}; m.Methods == nil || !slices.Equal(m.Methods.Names, want) {
		t.Errorf("the map says %+v, want the methods %q", m.Methods, want)
	}
}

// A plan of a commit asks git once for the names of its files, however many
// packages it looks into: a method that a type gains is held against the Go
// files of every package that a binary links. Where git does not answer,
// each of them would read as one without a file, so there is no plan.
func TestAPlanOfACommitListsItsFilesOnce(t *testing.T) {
	t.Parallel()
	c, m := twoTests(t)
	m.SetLinked(map[string][]string{"e2e/a": {fixturePrefix + "e2e/a", fixturePrefix + "libs/p"}})
	m.Methods = &testimpact.Methods{Names: []string{"Close"}}
	file := c.writeMap("e2e.json.gz", m)
	c.commits, c.history, c.whole = append(c.commits, secondCommit), []string{firstCommit, secondCommit}, true
	const library = "package p\n\ntype T struct{}\n\nfunc (*T) Serve() {}\n\nfunc F() {}\n\nfunc G() *T { return nil }\n"
	c.blobs[firstCommit+":libs/p/p.go"], c.blobs[secondCommit+":libs/p/p.go"] = library, library+"\nfunc (*T) Half() {}\n"
	c.blobs[secondCommit+":e2e/a/a_test.go"] = testsOfA
	c.blobs[secondCommit+":libs/p/testdata/p.go"] = "package broken\n\nfunc Half(\n"

	out := filepath.Join(t.TempDir(), "plan.json")
	args := []string{"plan", "-root", c.root, "-module", "e2e", "-map", file, "-head", secondCommit, "-out", out}
	if err := c.do(io.Discard, args...); err != nil {
		t.Fatalf("plan: %v", err)
	}
	p, _, err := readPlan(out)
	if err != nil {
		t.Fatalf("read the plan: %v", err)
	}
	if !slices.Equal(names(p.Picks), []string{"TestF"}) {
		t.Errorf("picked %q, want TestF, the cheapest that compiles the package; notes %q", names(p.Picks), p.Notes)
	}
	var listings []string
	for _, call := range c.calls {
		if strings.HasPrefix(call, "git ls-tree ") {
			listings = append(listings, call)
		}
	}
	if want := []string{"git ls-tree -r --name-only -z " + secondCommit + " e2e/", "git ls-tree -r --name-only -z " + secondCommit}; !slices.Equal(listings, want) {
		t.Errorf("git was asked %q, want %q", listings, want)
	}

	// What the commit does not hold is not read from the disk.
	c.write("libs/gone/gone.go", "package gone\n")
	src := &trees{git: &git{ctx: t.Context(), root: c.root, programs: c}, root: c.root, head: secondCommit}
	for dir, want := range map[string][]string{"libs/p": {"libs/p/p.go"}, "libs/p/testdata": {"libs/p/testdata/p.go"}, "libs/gone": nil} {
		if got := src.Files(dir); !slices.Equal(got, want) {
			t.Errorf("the commit holds %q in %s, want %q", got, dir, want)
		}
	}

	c.brokenTree = secondCommit
	if err := c.do(io.Discard, args...); err == nil || !strings.Contains(err.Error(), "list the files of "+secondCommit) {
		t.Errorf("a plan whose files git does not list: %v, want an error that says so", err)
	}
}
