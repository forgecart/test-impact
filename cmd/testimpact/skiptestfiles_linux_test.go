// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgecart/test-impact/internal/fail"
)

// neighbours are two modules, of which libs/a builds with the package libs/b/x.
// The cases below change the test file of that package.
var neighbours = map[string]string{
	reachedConfig:        "version: 1\nnx: {projectFile: project.json}\n",
	"go.work":            "go 1.27\n\nuse (\n\t./libs/a\n\t./libs/b\n)\n",
	"libs/a/go.mod":      "module " + fixturePrefix + "libs/a\n\ngo 1.27\n",
	"libs/a/x/x.go":      "package x\n\nimport \"" + fixturePrefix + "libs/b/x\"\n\n// Twice is two.\nfunc Twice() int { return 2 * x.One() }\n",
	"libs/a/x/x_test.go": "package x\n\nimport \"testing\"\n\nfunc TestTwice(t *testing.T) {\n\tif Twice() != 2 {\n\t\tt.Error(\"not two\")\n\t}\n}\n",
	"libs/b/go.mod":      "module " + fixturePrefix + "libs/b\n\ngo 1.27\n",
	"libs/b/x/x.go":      "package x\n\n// One is one.\nfunc One() int { return 1 }\n",
	testOfB:              "package x\n\nimport \"testing\"\n\nfunc TestOne(t *testing.T) {}\n",
}

// goIn runs the go command in a directory of the workspace.
func (w *realWorkspace) goIn(dir string, args ...string) error {
	out, err := w.world.programs.output(w.t.Context(), filepath.Join(w.root, filepath.FromSlash(dir)), true, "go", args...)
	if err != nil {
		return fail.Wrap(err, codeProgram, "go "+strings.Join(args, " ")+"\n"+string(out))
	}
	return nil
}

// servesDep makes the go command take modules from a proxy of the test's own,
// which has one, example.org/dep at v1.0.0.
func (w *realWorkspace) servesDep() {
	w.t.Helper()
	const mod = "module example.org/dep\n\ngo 1.27\n"
	var zipped bytes.Buffer
	archive := zip.NewWriter(&zipped)
	for name, text := range map[string]string{"go.mod": mod, "dep.go": "package dep\n"} {
		file, err := archive.Create("example.org/dep@v1.0.0/" + name)
		if err == nil {
			_, err = file.Write([]byte(text))
		}
		if err != nil {
			w.t.Fatalf("pack the module: %v", err)
		}
	}
	if err := archive.Close(); err != nil {
		w.t.Fatalf("pack the module: %v", err)
	}
	proxy := filepath.Join(w.dir, "proxy")
	versions := filepath.Join(proxy, "example.org", "dep", "@v")
	if err := os.MkdirAll(versions, 0o700); err != nil {
		w.t.Fatalf("make the proxy: %v", err)
	}
	for name, data := range map[string][]byte{"list": []byte("v1.0.0\n"), "v1.0.0.info": []byte(`{"Version":"v1.0.0","Time":"2026-01-01T00:00:00Z"}`), "v1.0.0.mod": []byte(mod), "v1.0.0.zip": zipped.Bytes()} {
		if err := os.WriteFile(filepath.Join(versions, name), data, 0o600); err != nil {
			w.t.Fatalf("write the proxy: %v", err)
		}
	}
	programs := w.world.programs.(cacheHolePrograms)
	// -modcacherw: the test's directory can be removed afterwards.
	programs.env = append(programs.env, "GOPROXY=file://"+filepath.ToSlash(proxy), "GOSUMDB=off", "GOFLAGS=-modcacherw")
	w.world.programs = programs
}

// A changed test file of libs/b/x can break what the job of libs/a runs, in a way
// that no test of libs/a shows. The real go and git say so here: the check of the
// job passes before the change and fails after it. So the job has to stay, with a
// map recorded before the change and an empty plan. The first case is the change of
// a test file that breaks nothing, and whose job goes.
func TestTheJobThatATestFileOfAnotherModuleBreaksStays(t *testing.T) {
	t.Parallel()
	const reads = "libs/b/x/x_test.go changed, in the package libs/b/x that the module builds with: "
	cases := []struct {
		name string
		// files are added to neighbours, and prepare finishes the workspace.
		files   map[string]string
		prepare func(w *realWorkspace) error
		change  string // the changed test file
		check   func(w *realWorkspace) error
		why     string // why the job of libs/a stays, "" where it goes
	}{
		{
			name:   "none",
			change: "package x\n\nimport \"testing\"\n\nfunc TestOne(t *testing.T) { t.Log(One()) }\n",
			check:  func(w *realWorkspace) error { return w.goIn("libs/a", "vet", "./...") },
		},
		{
			// A generator of libs/a counts the tests of libs/b/x.
			name: "code generated from it is not what it was",
			files: map[string]string{
				"go.work":             "go 1.27\n\nuse (\n\t./libs/a\n\t./libs/b\n\t./tools/count\n)\n",
				"tools/count/go.mod":  "module " + fixturePrefix + "tools/count\n\ngo 1.27\n",
				"tools/count/main.go": "// Command count writes how many tests a file has.\npackage main\n\nimport (\n\t\"bytes\"\n\t\"fmt\"\n\t\"os\"\n)\n\nfunc main() {\n\tbody, err := os.ReadFile(os.Args[1])\n\tif err == nil {\n\t\terr = os.WriteFile(os.Args[2], fmt.Appendf(nil, \"package x\\n\\nconst tests = %d\\n\", bytes.Count(body, []byte(\"func Test\"))), 0o600)\n\t}\n\tif err != nil {\n\t\tpanic(err)\n\t}\n}\n",
				"libs/a/x/gen.go":     "package x\n\n//go:generate go run ../../../tools/count ../../b/x/x_test.go tests.go\n",
				"libs/a/x/tests.go":   "package x\n\nconst tests = 1\n",
			},
			change: "package x\n\nimport \"testing\"\n\nfunc TestOne(t *testing.T) {}\n\nfunc TestTwo(t *testing.T) {}\n",
			check: func(w *realWorkspace) error {
				if err := w.goIn("libs/a", "generate", "./..."); err != nil {
					return err
				}
				left := w.git("status", "--porcelain")
				w.git("checkout", "--", ".")
				if left != "" {
					return fail.New(codeProgram, "go generate changed "+left)
				}
				return nil
			},
			why: reads + "libs/a/x/gen.go has a //go:generate line, which may read it",
		},
		{
			name: "go mod tidy asks for another go.sum",
			files: map[string]string{
				"libs/a/go.mod": "module " + fixturePrefix + "libs/a\n\ngo 1.27\n\nrequire " + fixturePrefix + "libs/b v0.0.0\n\nreplace " + fixturePrefix + "libs/b => ../b\n",
				"libs/b/go.mod": "module " + fixturePrefix + "libs/b\n\ngo 1.27\n\nrequire example.org/dep v1.0.0\n",
				"libs/b/y/y.go": "package y\n\nimport _ \"example.org/dep\"\n",
			},
			prepare: func(w *realWorkspace) error {
				w.servesDep()
				for _, module := range []string{"libs/b", "libs/a"} {
					if err := w.goIn(module, "mod", "tidy"); err != nil {
						return err
					}
				}
				return nil
			},
			change: "package x\n\nimport (\n\t\"testing\"\n\n\t_ \"example.org/dep\"\n)\n\nfunc TestOne(t *testing.T) {}\n",
			check:  func(w *realWorkspace) error { return w.goIn("libs/a", "mod", "tidy", "-diff") },
			why:    reads + "it imports other packages than before, which go mod tidy of the module reads: its go.mod replaces libs/b",
		},
		{
			// go list, which is asked without the tag, finds no fault with it.
			name: "it does not fit code that is built with a tag",
			files: map[string]string{
				"libs/a/x/x.go":      "//go:build spec\n\n" + neighbours["libs/a/x/x.go"],
				"libs/a/x/doc.go":    "package x\n",
				"libs/a/x/x_test.go": "package x\n\nimport \"testing\"\n\nfunc TestNone(t *testing.T) {}\n",
				"libs/b/x/x.go":      "//go:build spec\n\n" + neighbours["libs/b/x/x.go"],
			},
			change: "package y\n\nimport \"testing\"\n\nfunc TestOne(t *testing.T) {}\n",
			check:  func(w *realWorkspace) error { return w.goIn("libs/a", "build", "-tags", "spec", "./...") },
			why:    reads + "go list names it as no test file of a package whose code loads",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			files := maps.Clone(neighbours)
			maps.Copy(files, c.files)
			w := newRealWorkspace(t, files)
			base := w.git("rev-parse", "HEAD")
			if c.prepare != nil {
				if err := c.prepare(w); err != nil {
					t.Fatalf("make the workspace: %v", err)
				}
				base = w.commit(nil)
			}
			if err := c.check(w); err != nil {
				t.Fatalf("the job of libs/a is red before the change: %v", err)
			}
			dir := t.TempDir()
			recorded, plan := filepath.Join(dir, "libs-a.json.gz"), filepath.Join(dir, "libs-a.plan.json")
			run := func(subcommand string, args ...string) string {
				t.Helper()
				printed, err := w.try(subcommand, args...)
				if err != nil {
					t.Fatalf("testimpact %s: %v\n%s", subcommand, err, printed)
				}
				return printed
			}
			run("record", "-module", "libs/a", "-jobs", "1", "-out", recorded)
			w.commit(map[string]string{testOfB: c.change})
			if err := c.check(w); (err != nil) != (c.why != "") {
				t.Fatalf("the job of libs/a after the change says %v, want it red: %t", err, c.why != "")
			}
			run("plan", "-module", "libs/a", "-map", recorded, "-base", base, "-head", "HEAD", "-out", plan)
			matrix := filepath.Join(dir, "matrix.json")
			jobs, err := json.Marshal([]map[string]string{{"project": "a", "dir": "libs/a"}, {"project": "b", "dir": "libs/b"}})
			if err != nil {
				t.Fatalf("write the matrix: %v", err)
			}
			if err := os.WriteFile(matrix, jobs, 0o600); err != nil {
				t.Fatalf("write the matrix: %v", err)
			}
			said := run("prune", "-matrix", matrix, "-mode", "on", "-base", base, "-head", "HEAD", "-plans", dir, "-maps", dir, "-out", filepath.Join(dir, "outputs"))
			want := "testimpact: stays in the matrix: a: " + c.why + "\n"
			if c.why == "" {
				want = "testimpact: left out of the matrix: a: the change reaches none of its code: no file of libs/a, none that goes into the 2 packages it builds with, and none of its 1 tests\n"
			}
			if !strings.Contains(said, want) {
				t.Errorf("prune says\n%swant it to say\n%s", said, want)
			}
		})
	}
}
