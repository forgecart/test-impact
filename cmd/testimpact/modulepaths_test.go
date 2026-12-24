// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/entry"
	"github.com/forgecart/test-impact/internal/fail"
)

// offPrefixTree is a workspace of three modules, one of which has an import
// path off the prefix of the others:
//
//	e2e         example.com/repo/e2e; the tests of e2e/hello call greet
//	            and the SDK's client
//	libs/greet  example.com/repo/libs/greet
//	sdk/go      example.com/sdk: client, and other, which nothing imports
const offPrefixTree = "testdata/modulepaths"

// offPrefixConfig gives sdk/go its path; the prefix is derived from the
// other modules.
const offPrefixConfig = "version: 1\nmodule:\n  paths: {sdk/go: example.com/sdk}\n"

// offPrefixClone is a clone of offPrefixTree, by the config of the text: its
// working tree, which git tracks, and the files of the first and the second
// commit, both the tree.
func offPrefixClone(t *testing.T, config string) *clone {
	t.Helper()
	c := newClone(t)
	c.commits = []string{firstCommit, secondCommit}
	if err := os.CopyFS(c.root, os.DirFS(offPrefixTree)); err != nil {
		t.Fatalf("copy %s: %v", offPrefixTree, err)
	}
	var tracked []string
	err := fs.WalkDir(os.DirFS(c.root), ".", func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(filepath.Join(c.root, filepath.FromSlash(file)))
		c.blobs[firstCommit+":"+file] = string(body)
		c.blobs[secondCommit+":"+file] = string(body)
		tracked = append(tracked, file)
		return err
	})
	if err != nil {
		t.Fatalf("read %s: %v", offPrefixTree, err)
	}
	c.tracked = strings.Join(tracked, "\x00") + "\x00"
	c.config = filepath.Join(t.TempDir(), "testimpact.yaml")
	if err := os.WriteFile(c.config, []byte(config), 0o600); err != nil {
		t.Fatalf("write the config: %v", err)
	}
	return c
}

// A module whose path is off the prefix, given its path by module.paths,
// is recorded: its test binaries take coverage of it, and its functions
// are the map's under its directory. A change to one reaches the tests that
// executed it.
func TestAModuleOffThePrefixIsRecordedAndPlanned(t *testing.T) {
	t.Parallel()
	r := offPrefixClone(t, offPrefixConfig)
	at := func(dir string) string { return filepath.Join(r.root, filepath.FromSlash(dir)) }
	r.listed = `{"ImportPath": "example.com/repo/libs/greet", "Dir": "` + at("libs/greet") + `"}
{"ImportPath": "example.com/sdk/client", "Dir": "` + at("sdk/go/client") + `"}
{"ImportPath": "example.com/repo/e2e/hello [example.com/repo/e2e/hello.test]", "Dir": "` + at("e2e/hello") + `",
 "TestImports": ["example.com/repo/libs/greet", "example.com/sdk/client", "testing"], "TestGoFiles": ["hello_test.go"]}
{"ImportPath": "example.com/repo/e2e/hello.test", "Dir": "` + at("e2e/hello") + `",
 "Deps": ["example.com/repo/e2e/hello [example.com/repo/e2e/hello.test]", "example.com/repo/libs/greet", "example.com/sdk/client", "testing"]}
`
	// Hello of greet.go, and Dial and Close of client.go, as a profile
	// names them: executed or not.
	profile := func(hello, dial int) string {
		return fmt.Sprintf("example.com/repo/libs/greet/greet.go:3.21,3.38 1 %d\nexample.com/sdk/client/client.go:3.20,3.36 1 %d\nexample.com/sdk/client/client.go:5.14,5.15 0 0\n", hello, dial)
	}
	r.binary = map[string]testRun{
		"TestGreet": {profile: profile(1, 0), prints: "--- PASS: TestGreet (0.00s)\nPASS\n"},
		"TestDial":  {profile: profile(0, 1), prints: "--- PASS: TestDial (0.00s)\nPASS\n"},
	}
	out := filepath.Join(t.TempDir(), "e2e.json.gz")
	var stdout bytes.Buffer
	if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", out); err != nil {
		t.Fatalf("record: %v\n%s", err, stdout.String())
	}
	build := slices.IndexFunc(r.calls, func(call string) bool { return strings.HasPrefix(call, "go test -c ") })
	if build < 0 || !strings.Contains(r.calls[build], " -coverpkg=example.com/repo/...,example.com/sdk/... ") {
		t.Errorf("the test binary is built by %q, want coverage of the prefix's packages and the SDK's", r.calls)
	}
	m, problem := readMap(out)
	if m == nil {
		t.Fatalf("the map: %s", problem)
	}
	if !slices.Contains(m.Funcs, "sdk/go/client/client.go#Close") {
		t.Errorf("functions = %q, want the SDK's that no test executed among them", m.Funcs)
	}
	executed := map[string][]string{}
	for _, test := range m.Tests {
		for _, f := range test.Executed {
			executed[test.Name] = append(executed[test.Name], m.Funcs[f])
		}
	}
	if want := map[string][]string{"TestGreet": {"libs/greet/greet.go#Hello"}, "TestDial": {"sdk/go/client/client.go#Dial"}}; !reflect.DeepEqual(executed, want) {
		t.Errorf("executed %q, want %q", executed, want)
	}
	if got := m.Packages["e2e/hello"].Imports; !slices.Equal(got, []string{"libs/greet", "sdk/go/client"}) {
		t.Errorf("e2e/hello imports %q, want libs/greet and sdk/go/client", got)
	}

	// A change to the SDK's Dial reaches the test that executed it, and no
	// other.
	r.write("sdk/go/client/client.go", strings.Replace(r.blobs[firstCommit+":sdk/go/client/client.go"], `"dial"`, `"redial"`, 1))
	r.changed = "M\x00sdk/go/client/client.go\x00"
	p, _ := r.plan("-module", "e2e", "-map", out)
	if got := names(p.Picks); p.Mode != testimpact.ModePicked || !slices.Equal(got, []string{"TestDial"}) {
		t.Fatalf("plan = %s %q (%q), want TestDial alone", p.Mode, got, p.Full)
	}
	if want := "executed sdk/go/client/client.go Dial, which changed"; p.Picks[0].Reason != want {
		t.Errorf("TestDial is picked because %q, want %q", p.Picks[0].Reason, want)
	}
	// A function of it no test executed reaches no test.
	r.write("sdk/go/client/client.go", strings.Replace(r.blobs[firstCommit+":sdk/go/client/client.go"], "func Close() {}", "func Close() { println() }", 1))
	if p, _ := r.plan("-module", "e2e", "-map", out); p.Mode != testimpact.ModeEmpty {
		t.Errorf("a change to Close, which no test executed: plan = %s %q (%q), want empty", p.Mode, names(p.Picks), p.Full)
	}
}

// A workspace with a module off the prefix is refused, by plan and by
// record alike, unless module.paths gives the module the path its go.mod
// names.
func TestAModuleOffThePrefixNeedsItsPathInTheConfig(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, config, says string }{
		{"no module.paths", "version: 1\n", "no module prefix fits every module: example.com/repo/e2e at e2e takes \"example.com/repo/\", example.com/sdk at sdk/go does not; set module.prefix in the config, or give sdk/go its path under module.paths"},
		{"a directory that is no module", "version: 1\nmodule: {paths: {sdk: example.com/sdk}}\n", "the config's module.paths names sdk, which is no module of go.work: it uses e2e, libs/greet, sdk/go"},
		{"another path than the go.mod's", "version: 1\nmodule: {paths: {sdk/go: example.com/sdk/v2}}\n", "the config's module.paths gives the module at sdk/go the path example.com/sdk/v2, and its go.mod names example.com/sdk"},
	} {
		for _, command := range []string{"plan", "record"} {
			t.Run(c.name+", "+command, func(t *testing.T) {
				t.Parallel()
				r := offPrefixClone(t, c.config)
				err := r.do(io.Discard, command, "-root", r.root, "-module", "e2e", "-out", filepath.Join(t.TempDir(), "out.json"))
				if !fail.Has(err, entry.CodeUsage) || !strings.Contains(err.Error(), c.says) {
					t.Errorf("%v, want %s saying %q", err, entry.CodeUsage, c.says)
				}
			})
		}
	}
}

// A recording says which packages of the workspace a package from outside
// imports, of those that a test binary links: one that a program alone links
// says nothing to a test. The external test package at the root of a module is
// not from outside.
func TestARecordingSaysWhichPackagesCodeFromOutsideImports(t *testing.T) {
	t.Parallel()
	r := offPrefixClone(t, offPrefixConfig)
	at := func(dir string) string { return filepath.Join(r.root, filepath.FromSlash(dir)) }
	own := `{"ImportPath": "example.com/repo/e2e/hello", "Name": "hello", "Dir": "` + at("e2e/hello") + `", "Imports": ["example.com/repo/libs/greet"], "TestGoFiles": ["hello_test.go"]}
{"ImportPath": "example.com/sdk_test [example.com/sdk.test]", "Name": "sdk_test", "Dir": "` + at("sdk/go") + `", "Imports": ["example.com/sdk [example.com/sdk.test]", "example.com/sdk/client"]}
{"ImportPath": "example.com/sdk.test", "Name": "main", "Dir": "` + at("sdk/go") + `", "Imports": ["example.com/sdk [example.com/sdk.test]"], "Deps": ["example.com/sdk [example.com/sdk.test]", "example.com/sdk/client", "example.com/sdk_test [example.com/sdk.test]"]}
{"ImportPath": "example.org/none", "Name": "none", "Dir": "/mod/none", "Imports": ["fmt"]}
`
	plugs := `{"ImportPath": "example.org/plug [example.com/repo/e2e/hello.test]", "Name": "plug", "Dir": "/mod/plug", "Imports": ["example.com/sdk/client", "example.com/repo/libs/greet [example.com/repo/e2e/hello.test]", "fmt"]}
{"ImportPath": "example.org/more", "Name": "more", "Dir": "/mod/more", "Imports": ["example.com/repo/libs/greet"]}
{"ImportPath": "example.org/far", "Name": "far", "Dir": "/mod/far", "Imports": ["example.com/sdk/other"]}
{"ImportPath": "example.com/repo/e2e/hello.test", "Name": "main", "Dir": "` + at("e2e/hello") + `", "Deps": ["example.com/repo/libs/greet", "example.org/more", "example.org/plug [example.com/repo/e2e/hello.test]", "fmt"]}
`
	for name, c := range map[string]struct {
		listed string
		want   []string
	}{
		"nobody": {own, []string{}},
		"two":    {own + plugs, []string{"libs/greet", "sdk/go/client"}},
	} {
		r.listed = c.listed
		out := filepath.Join(t.TempDir(), "e2e.json.gz")
		var stdout bytes.Buffer
		if err := r.do(&stdout, "record", "-root", r.root, "-module", "e2e", "-out", out); err != nil {
			t.Fatalf("%s: record: %v\n%s", name, err, stdout.String())
		}
		if m, problem := readMap(out); m == nil || m.Outside == nil || !slices.Equal(m.Outside, c.want) {
			t.Errorf("%s: the map: %+v, %q, want one that names %q", name, m, problem, c.want)
		}
	}
}

// prune reads the packages of the workspace by the module paths: a module
// whose tests import the SDK's client builds with it, and one that nothing
// imports is no package the module builds with.
func TestPruneReadsAModuleOffThePrefix(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, changed, candidates string }{
		{"a package of the SDK the tests import", "M\x00sdk/go/client/client.go\x00", ""},
		{"a package of the SDK nothing imports", "M\x00sdk/go/other/other.go\x00", "e2e\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := offPrefixClone(t, offPrefixConfig+"nx: {projectFile: project.json}\n")
			r.changed = c.changed
			r.work = `{"ImportPath": "example.com/repo/e2e/hello", "TestImports": ["example.com/repo/libs/greet", "example.com/sdk/client", "testing"]}
{"ImportPath": "example.com/repo/libs/greet"}
{"ImportPath": "example.com/sdk/client"}
{"ImportPath": "example.com/sdk/other"}
`
			matrix := filepath.Join(t.TempDir(), "matrix.json")
			if err := os.WriteFile(matrix, []byte(`[{"project":"e2e","dir":"e2e"}]`), 0o600); err != nil {
				t.Fatalf("write the matrix: %v", err)
			}
			var stdout bytes.Buffer
			if err := r.do(&stdout, "prune", "-candidates", "-root", r.root, "-matrix", matrix, "-mode", "on", "-base", firstCommit, "-head", secondCommit); err != nil {
				t.Fatalf("prune -candidates: %v", err)
			}
			if stdout.String() != c.candidates {
				t.Errorf("the candidates are %q, want %q", stdout.String(), c.candidates)
			}
		})
	}
}
