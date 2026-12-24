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

// serves makes the go command take modules from a proxy of the test's own, which
// has one, example.org/<name> at v1.0.0: a go.mod with the lines required, and a
// Go file.
func (w *realWorkspace) serves(name, required, body string) {
	w.t.Helper()
	module := "example.org/" + name
	mod := "module " + module + "\n\ngo 1.27\n" + required
	var zipped bytes.Buffer
	archive := zip.NewWriter(&zipped)
	for file, text := range map[string]string{"go.mod": mod, name + ".go": body} {
		file, err := archive.Create(module + "@v1.0.0/" + file)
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
	versions := filepath.Join(proxy, "example.org", name, "@v")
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

// A changed test file of libs/b/x, or code in a directory below, can break what
// the job of libs/a runs, in a way that no test of libs/a shows. The real go and
// git say so here: the check of the job passes before the change and fails after
// it. So the job has to stay, with a map recorded before the change and an empty
// plan. The first case is the change of a test file that breaks nothing, and whose
// job goes.
func TestTheJobThatATestFileOfAnotherModuleBreaksStays(t *testing.T) {
	t.Parallel()
	const reads = "libs/b/x/x_test.go changed, in the package libs/b/x that the module builds with: "
	cases := []struct {
		name string
		// files are added to neighbours, and prepare finishes the workspace.
		files   map[string]string
		prepare func(w *realWorkspace) error
		change  string // the changed test file
		// changed are the files of a change that is not that one, and landed
		// those that a landing changed before it, since the map was recorded.
		changed, landed map[string]string
		link            [2]string // a symbolic link, and the path it holds
		check           func(w *realWorkspace) error
		why             string // why the job of libs/a stays, "" where it goes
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
				w.serves("dep", "", "package dep\n")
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

		// Code of a directory below the package, which libs/a builds all the same.
		{
			name: "a package is imported through a link to its directory",
			files: map[string]string{
				"libs/b/x/more/more.go": "package more\n\nfunc More() int { return 1 }\n",
				"libs/a/x/more.go":      "package x\n\nimport \"" + fixturePrefix + "libs/a/more\"\n\nvar _ = more.More\n",
			},
			link:    [2]string{"libs/a/more", "../b/x/more"},
			changed: map[string]string{"libs/b/x/more/more.go": "package more\n"},
			check:   func(w *realWorkspace) error { return w.goIn("libs/a", "build", "./...") },
			why:     "libs/b/x/more/more.go changed, in the package libs/b/x that the module builds with: the symbolic link libs/a/more may lead to it",
		},
		{
			name: "a package is of a module that a replace takes in",
			files: map[string]string{
				"go.work":               neighbours["go.work"] + "\nreplace example.org/fork => ./libs/b/x/fork\n",
				"libs/a/go.mod":         neighbours["libs/a/go.mod"] + "\nrequire example.org/fork v0.0.0\n",
				"libs/a/x/fork.go":      "package x\n\nimport \"example.org/fork\"\n\nvar _ = fork.Fork\n",
				"libs/b/x/fork/go.mod":  "module example.org/fork\n\ngo 1.27\n",
				"libs/b/x/fork/fork.go": "package fork\n\nfunc Fork() int { return 1 }\n",
			},
			changed: map[string]string{"libs/b/x/fork/fork.go": "package fork\n"},
			check:   func(w *realWorkspace) error { return w.goIn("libs/a", "build", "./...") },
			why:     "libs/b/x/fork/fork.go changed, in the package libs/b/x that the module builds with: it is of a module that go.work does not use, and a replace may take that in",
		},
		{
			// The map knows fakes and not that it imports more: a landing has
			// it do so, and go list names neither.
			name: "a package of testdata came to import it",
			files: map[string]string{
				"libs/a/x/x_test.go":               "package x\n\nimport (\n\t\"testing\"\n\n\t\"" + fixturePrefix + "libs/b/x/testdata/fakes\"\n)\n\nfunc TestTwice(t *testing.T) { t.Log(fakes.Fake()) }\n",
				"libs/b/x/testdata/fakes/fakes.go": "package fakes\n\nfunc Fake() int { return 1 }\n",
				"libs/b/x/testdata/more/more.go":   "package more\n\nfunc More() int { return 1 }\n",
			},
			landed:  map[string]string{"libs/b/x/testdata/fakes/fakes.go": "package fakes\n\nimport \"" + fixturePrefix + "libs/b/x/testdata/more\"\n\nfunc Fake() int { return more.More() }\n"},
			changed: map[string]string{"libs/b/x/testdata/more/more.go": "package more\n"},
			check:   func(w *realWorkspace) error { return w.goIn("libs/a", "vet", "./...") },
			why:     "libs/b/x/testdata/more/more.go changed, in the package libs/b/x/testdata/more that the module builds with",
		},
		{
			name: "a replace takes its module in by another path",
			files: map[string]string{
				"libs/a/go.mod":         neighbours["libs/a/go.mod"] + "\nrequire example.org/old v0.0.0\n\nreplace example.org/old => ../b\n",
				"libs/a/x/more.go":      "package x\n\nimport \"example.org/old/x/more\"\n\nvar _ = more.More\n",
				"libs/b/x/more/more.go": "package more\n\nfunc More() int { return 1 }\n",
			},
			changed: map[string]string{"libs/b/x/more/more.go": "package more\n"},
			check:   func(w *realWorkspace) error { return w.goIn("libs/a", "build", "./...") },
			why:     "libs/b/x/more/more.go changed, in the package libs/b/x that the module builds with: libs/a/go.mod takes in a module whose imports are not read, and which may import its package",
		},
		{
			// go.work uses neither fork nor own, and own came to import more
			// since the map was recorded.
			name: "a package of a module outside go.work came to import it",
			files: map[string]string{
				"go.work":               neighbours["go.work"] + "\nreplace (\n\texample.org/fork => ./fork\n\t" + fixturePrefix + "own => ./own\n)\n",
				"fork/go.mod":           "module example.org/fork\n\ngo 1.27\n\nrequire " + fixturePrefix + "own v0.0.0\n",
				"fork/fork.go":          "package fork\n\nimport \"" + fixturePrefix + "own\"\n\nfunc Fork() int { return own.Own() }\n",
				"own/go.mod":            "module " + fixturePrefix + "own\n\ngo 1.27\n\nrequire " + fixturePrefix + "libs/b v0.0.0\n",
				"own/own.go":            "package own\n\nfunc Own() int { return 1 }\n",
				"libs/a/go.mod":         neighbours["libs/a/go.mod"] + "\nrequire example.org/fork v0.0.0\n",
				"libs/a/x/fork.go":      "package x\n\nimport \"example.org/fork\"\n\nvar _ = fork.Fork\n",
				"libs/b/x/more/more.go": "package more\n\nfunc More() int { return 1 }\n",
			},
			landed:  map[string]string{"own/own.go": "package own\n\nimport \"" + fixturePrefix + "libs/b/x/more\"\n\nfunc Own() int { return more.More() }\n"},
			changed: map[string]string{"libs/b/x/more/more.go": "package more\n"},
			check:   func(w *realWorkspace) error { return w.goIn("libs/a", "build", "./...") },
			why:     "libs/b/x/more/more.go changed, in the package libs/b/x that the module builds with: go.work takes in a module whose imports are not read, and which may import its package",
		},
		{
			// The tool line stands in the go.mod of libs/b, and go tool runs
			// the program in libs/a too.
			name: "a program that a tool line of another module names imports it",
			files: map[string]string{
				"libs/b/go.mod":            neighbours["libs/b/go.mod"] + "\ntool " + fixturePrefix + "libs/b/x/cmd/say\n",
				"libs/b/x/cmd/say/main.go": "package main\n\nimport \"" + fixturePrefix + "libs/b/x/more\"\n\nfunc main() { more.More() }\n",
				"libs/b/x/more/more.go":    "package more\n\nfunc More() {}\n",
			},
			changed: map[string]string{"libs/b/x/more/more.go": "package more\n"},
			check:   func(w *realWorkspace) error { return w.goIn("libs/a", "tool", "say") },
			why:     "libs/b/x/more/more.go changed, in the package libs/b/x that the module builds with: a tool that libs/b/go.mod names may build with its package, and go tool may run it here",
		},
		{
			// It is built with the package as the workspace has it. go tool
			// writes the go.sum before the map is recorded.
			name: "a program of another repository, which a tool line names, imports it",
			files: map[string]string{
				"libs/a/go.mod":         neighbours["libs/a/go.mod"] + "\ntool example.org/gen\n\nrequire example.org/gen v1.0.0\n",
				"libs/b/x/more/more.go": "package more\n\nfunc More() {}\n",
			},
			prepare: func(w *realWorkspace) error {
				w.serves("gen", "\nrequire "+fixturePrefix+"libs/b v1.0.0\n", "package main\n\nimport \""+fixturePrefix+"libs/b/x/more\"\n\nfunc main() { more.More() }\n")
				return w.goIn("libs/a", "tool", "gen")
			},
			changed: map[string]string{"libs/b/x/more/more.go": "package more\n"},
			check:   func(w *realWorkspace) error { return w.goIn("libs/a", "tool", "gen") },
			why:     "libs/b/x/more/more.go changed, in the package libs/b/x that the module builds with: example.org/gen@v1.0.0 requires " + fixturePrefix + "libs/b@v1.0.0, and may import its package",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			files := maps.Clone(neighbours)
			maps.Copy(files, c.files)
			w := newRealWorkspace(t, files)
			if c.link[0] != "" {
				if err := os.Symlink(c.link[1], filepath.Join(w.root, filepath.FromSlash(c.link[0]))); err != nil {
					t.Fatalf("make the link: %v", err)
				}
				w.commit(nil)
			}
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
			if c.landed != nil {
				base = w.commit(c.landed)
			}
			if c.changed == nil {
				c.changed = map[string]string{testOfB: c.change}
			}
			w.commit(c.changed)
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
