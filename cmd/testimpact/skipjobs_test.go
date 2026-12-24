// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// skipClone is a workspace of four modules at a base commit.
//
//	libs/a  the module under judgement: package libs/a/x imports libs/b/used,
//	        the generated libs/a/gen and the typed queries of libs/b
//	        (libs/b/internal/store/gen); its test imports libs/b/testkit
//	libs/b  used imports libs/c/deep, and its own tests libs/c/other, which
//	        no binary of libs/a is built with; unused is imported by nothing
//	        of libs/a
//	libs/c  deep, and other, which nothing of libs/a builds with
//	apps/p  a module without tests, which imports libs/b/used
func skipClone(t *testing.T) *clone {
	t.Helper()
	c := newClone(t)
	c.commits = []string{firstCommit, secondCommit}
	files := map[string]string{
		"go.work":       "go 1.27\n\nuse (\n\t./apps/p\n\t./libs/a\n\t./libs/b\n\t./libs/c\n)\n",
		"libs/a/go.mod": "module example.com/repo/libs/a\n\ngo 1.27\n\nrequire example.com/driver v1.0.0\n",
		"libs/b/go.mod": "module example.com/repo/libs/b\n\ngo 1.27\n\nrequire example.com/driver v1.0.0\n",
		"libs/c/go.mod": "module example.com/repo/libs/c\n\ngo 1.27\n",
		"apps/p/go.mod": "module example.com/repo/apps/p\n\ngo 1.27\n",
		// A pinned tool, outside the workspace file: the lint's binary.
		"tools/pins/golangci-lint/go.mod": "module example.com/repo/tools/pins/golangci-lint\n\ngo 1.27\n\nrequire example.com/lint v2.0.0\n",
	}
	var tracked []string
	for file, body := range files {
		c.blobs[firstCommit+":"+file] = body
		c.blobs[secondCommit+":"+file] = body
		c.write(file, body)
		tracked = append(tracked, file)
	}
	sort.Strings(tracked)
	c.tracked = strings.Join(tracked, "\x00") + "\x00"
	pkg := func(dir string, imports, tests []string) string {
		quote := func(dirs []string) string {
			var out []string
			for _, d := range dirs {
				out = append(out, `"`+fixturePrefix+d+`"`)
			}
			return strings.Join(append(out, `"fmt"`), ", ")
		}
		return `{"ImportPath": "` + fixturePrefix + dir + `", "Imports": [` + quote(imports) + `], "TestImports": [` + quote(tests) + `]}` + "\n"
	}
	c.work = pkg("libs/a/x", []string{"libs/b/used", "libs/a/gen", "libs/b/internal/store/gen"}, []string{"libs/b/testkit"}) +
		pkg("libs/b/used", []string{"libs/c/deep"}, []string{"libs/c/other"}) + pkg("libs/b/unused", []string{"libs/c/other"}, nil) + pkg("libs/b/testkit", nil, nil) +
		pkg("libs/c/deep", nil, nil) + pkg("libs/c/other", nil, nil) + pkg("apps/p", []string{"libs/b/used"}, nil)
	return c
}

func TestPruneLeavesOutAModulesJobOnlyWhenTheChangeReachesNoneOfItsCode(t *testing.T) {
	t.Parallel()
	sourceRules := exampleConfigFile(t)
	const (
		jobA    = `{"project":"a","dir":"libs/a","database":true,"envtest":false,"race":false}`
		burnA   = `{"project":"a:burn","dir":"libs/a","database":true,"envtest":false,"race":true}`
		jobP    = `{"project":"p","dir":"apps/p","database":false,"envtest":false,"race":false}`
		leftA   = "a: the change reaches none of its code: no file of libs/a, none that goes into the 6 packages it builds with, and none of its 2 tests"
		leftP   = "p: the change reaches none of its code: no file of apps/p, and none that goes into the 3 packages it builds with; it has no tests"
		noTests = "none"
	)
	empty := testimpact.Plan{Module: "libs/a", Mode: testimpact.ModeEmpty, MapCommit: firstCommit, Tests: 2}
	picked := testimpact.Plan{Module: "libs/a", Mode: testimpact.ModePicked, MapCommit: firstCommit, Tests: 2, Picks: []testimpact.Pick{{Package: "libs/a/x", Name: "TestX"}}}
	driverUp := "module example.com/repo/libs/b\n\ngo 1.27\n\nrequire example.com/driver v1.4.0\n"
	cases := []struct {
		name    string
		changed string
		plan    *testimpact.Plan
		edit    func(c *clone)
		left    []string
	}{
		// The two the rule stands on.
		{"a package the module imports and no test of it executes: its build could break", "M\x00libs/b/used/used.go\x00", &empty, nil, nil},
		{"a package of a module it depends on that nothing of it builds with", "M\x00libs/b/unused/u.go\x00", &empty, nil, []string{leftA, leftP}},

		{"a module nothing of it depends on", "M\x00libs/c/other/o.go\x00", &empty, nil, []string{leftA, leftP}},
		{"a file of the module itself", "M\x00libs/a/x/x.go\x00", &empty, nil, []string{leftP}},
		{"a file of the module that is no Go file", "A\x00libs/a/README.txt\x00", &empty, nil, []string{leftP}},
		{"a package it imports through another", "M\x00libs/c/deep/d.go\x00", &empty, nil, nil},
		{"a package only its tests import", "M\x00libs/b/testkit/kit.go\x00", &empty, nil, []string{leftP}},
		{"a file under a package it builds with: embedded, perhaps", "M\x00libs/b/used/data/rows.json\x00", &empty, nil, nil},
		{"a test of the module is picked", "M\x00libs/c/other/o.go\x00", &picked, nil, []string{leftP}},
		{"the lint configuration", "M\x00.golangci.yml\x00", &empty, nil, nil},
		{"a lint analyzer", "M\x00tools/analyzers/scopeproof/scopeproof.go\x00", &empty, nil, nil},
		{"a proto file", "M\x00proto/example/rules/v1/step.proto\x00", &empty, nil, nil},
		{"a migration", "A\x00db/migrations/run/0002.sql\x00", &empty, nil, nil},
		{"the gate's script", "M\x00tools/ci.sh\x00", &empty, nil, nil},
		{"the workspace file", "M\x00go.work\x00", &empty, nil, nil},
		{"a file no Go job reads", "M\x00docs/notes.md\x00", &empty, nil, []string{leftA, leftP}},
		// A project file decides how its own project's targets run
		// (testimpact.ProjectOf), and no other project's.
		{"another module's project file", "M\x00libs/c/project.json\x00", &empty, nil, []string{leftA, leftP}},
		{"the project file of a directory the module lies under", "A\x00libs/project.json\x00", &empty, nil, []string{leftP}},
		{"the project file of the workspace's root", "A\x00project.json\x00", &empty, nil, nil},
		{
			"the inputs of a target of a directory the module lies under", "M\x00libs/project.json\x00", &empty,
			func(c *clone) {
				c.blobs[firstCommit+":libs/project.json"] = `{"targets": {"test": {"inputs": ["goModule"], "options": {"race": true}}}}`
				c.blobs[secondCommit+":libs/project.json"] = `{"targets": {"test": {"inputs": ["goModule", "goWorkspace"], "options": {"race": true}}}}`
			},
			[]string{leftA, leftP},
		},
		{
			"the inputs of a target that leaves files by nx.json", "M\x00libs/project.json\x00", &empty,
			func(c *clone) {
				c.blobs[firstCommit+":libs/project.json"] = `{"targets": {"test": {"inputs": ["goModule"]}}}`
				c.blobs[secondCommit+":libs/project.json"] = `{"targets": {"test": {"inputs": ["goModule", "goWorkspace"]}}}`
				c.blobs[secondCommit+":nx.json"] = `{"targetDefaults": {"test": {"outputs": ["{projectRoot}/gen"]}}}`
			},
			[]string{leftP},
		},
		{
			"an option of a target of a directory the module lies under", "M\x00libs/project.json\x00", &empty,
			func(c *clone) {
				c.blobs[firstCommit+":libs/project.json"] = `{"targets": {"test": {"inputs": ["goModule"], "options": {"race": true}}}}`
				c.blobs[secondCommit+":libs/project.json"] = `{"targets": {"test": {"inputs": ["goModule", "goWorkspace"], "options": {"race": false}}}}`
			},
			[]string{leftP},
		},
		{"the project file of the typed queries' code generation", "M\x00db/project.json\x00", &empty, nil, nil},
		{"the project file of the proto code generation", "M\x00proto/project.json\x00", &empty, nil, nil},
		{
			"another module's go.mod, no version moved", "M\x00libs/c/go.mod\x00", &empty,
			func(c *clone) {
				c.blobs[secondCommit+":libs/c/go.mod"] = "module example.com/repo/libs/c\n\ngo 1.27\n\nrequire example.com/driver v0.9.0\n"
			},
			[]string{leftA, leftP},
		},
		{
			"another module's go.mod moves a version of the workspace", "M\x00libs/b/go.mod\x00", &empty,
			func(c *clone) { c.blobs[secondCommit+":libs/b/go.mod"] = driverUp },
			nil,
		},
		{
			"its project file gives its tests more inputs, none of which changed", "M\x00libs/c/other/o.go\x00", &empty,
			func(c *clone) {
				c.blobs[secondCommit+":libs/a/project.json"] = `{"targets": {"test": {"inputs": ["goModule", "^goModule", "goWorkspace", "generatedFrom", {"runtime": "go version"}, "{workspaceRoot}/schemas/**/*", "{workspaceRoot}/deploy/helm/values.schema.json"]}}}`
			},
			[]string{leftA, leftP},
		},
		{
			"an input its project file names", "M\x00schemas/run/step.json\x00", &empty,
			func(c *clone) {
				c.blobs[secondCommit+":libs/a/project.json"] = `{"targets": {"test": {"inputs": ["goModule", "{workspaceRoot}/schemas/**/*"]}}}`
			},
			[]string{leftP},
		},
		{
			"a file its project file names", "M\x00deploy/helm/values.schema.json\x00", &empty,
			func(c *clone) {
				c.blobs[secondCommit+":libs/a/project.json"] = `{"targets": {"test": {"inputs": ["{workspaceRoot}/deploy/helm/values.schema.json"]}}}`
			},
			[]string{leftP},
		},
		{
			"its project file sets how a target runs", "M\x00libs/c/other/o.go\x00", &empty,
			func(c *clone) {
				c.blobs[secondCommit+":libs/a/project.json"] = `{"targets": {"test": {"executor": "nx:run-commands", "options": {"command": "go test ./..."}}}}`
			},
			[]string{leftP},
		},
		{
			"its project file names an input of a kind that is not judged", "M\x00libs/c/other/o.go\x00", &empty,
			func(c *clone) {
				c.blobs[secondCommit+":libs/a/project.json"] = `{"targets": {"test": {"inputs": ["goModule", {"dependentTasksOutputFiles": "**/*"}]}}}`
			},
			[]string{leftP},
		},
		{
			"its project file names a project it depends on beyond db and proto", "M\x00libs/c/other/o.go\x00", &empty,
			func(c *clone) {
				c.blobs[secondCommit+":libs/a/project.json"] = `{"implicitDependencies": ["db", "proto", "c"]}`
			},
			[]string{leftP},
		},
		{
			"its project file as most are", "M\x00libs/c/other/o.go\x00", &empty,
			func(c *clone) {
				c.blobs[secondCommit+":libs/a/project.json"] = `{"implicitDependencies": ["db", "proto"]}`
			},
			[]string{leftA, leftP},
		},
		{
			"a generated package the map does not hold either", "M\x00libs/c/other/o.go\x00", &empty,
			func(c *clone) { c.work = strings.Replace(c.work, "libs/a/gen", "libs/a/gen2", 1) },
			[]string{leftP},
		},
		// The typed queries a module builds with are generated from the
		// query files beside them: a change there is a change to them.
		{"a query file whose generated code the module builds with", "M\x00libs/b/internal/store/queries/rows.sql\x00", &empty, nil, []string{leftP}},
		{"a query file whose generated code it does not build with", "M\x00libs/c/internal/store/queries/rows.sql\x00", &empty, nil, []string{leftA, leftP}},
		{"the check of the proto files, an input of all generated code", "M\x00tools/protolint/check.go\x00", &empty, nil, nil},
		{
			"a pinned tool's go.mod: the lint's version", "M\x00tools/pins/golangci-lint/go.mod\x00", &empty,
			func(c *clone) {
				c.blobs[secondCommit+":tools/pins/golangci-lint/go.mod"] = "module example.com/repo/tools/pins/golangci-lint\n\ngo 1.27\n\nrequire example.com/lint v2.1.0\n"
			},
			nil,
		},
		{
			"an imported package that is deleted", "D\x00libs/b/used/used.go\x00", &empty,
			func(c *clone) {
				at := strings.Index(c.work, `{"ImportPath": "`+fixturePrefix+`libs/b/used"`)
				c.work = c.work[:at] + c.work[at+strings.Index(c.work[at:], "\n")+1:]
			},
			nil,
		},
		{"git gives no answer about any file", "M\x00libs/c/other/o.go\x00", &empty, func(c *clone) { c.broken = true }, nil},
		{
			// The project file names a project the job depends on; unread,
			// it would pass for a module without one.
			"git gives no answer about the project file", "M\x00libs/c/other/o.go\x00", &empty,
			func(c *clone) {
				c.blobs[secondCommit+":libs/a/project.json"] = `{"implicitDependencies": ["c"]}`
				c.brokenFile = "libs/a/project.json"
			},
			nil,
		},
		{"no plan was made", "M\x00libs/c/other/o.go\x00", nil, nil, []string{leftP}},
		{"a plan without a map", "M\x00libs/c/other/o.go\x00", &testimpact.Plan{Module: "libs/a", Mode: testimpact.ModeFull, Tests: 2}, nil, []string{leftP}},
		{"the packages cannot be listed", "M\x00libs/c/other/o.go\x00", &empty, func(c *clone) { c.work = "" }, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := skipClone(t)
			r.config = sourceRules
			r.changed = c.changed
			if c.edit != nil {
				c.edit(r)
			}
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
			if c.plan != nil {
				write("libs-a.plan.json", *c.plan)
			}
			write("apps-p.plan.json", testimpact.Plan{Module: "apps/p", Mode: testimpact.ModeFull, Full: []string{"no map"}})
			// The map of libs/a holds what its packages were built with
			// when recorded: the generated package among them.
			m := testimpact.Build(firstCommit, "libs/a", nil, nil, map[string]testimpact.Package{"libs/a/x": {Imports: []string{"libs/a/gen", "libs/b/used"}}, "libs/a/gen": {}, "libs/b/used": {}, "libs/b/internal/store/gen": {}})
			if err := os.Rename(r.writeMap("map", m), filepath.Join(dir, "libs-a.json.gz")); err != nil {
				t.Fatalf("place the map: %v", err)
			}
			matrix := filepath.Join(dir, "matrix.json")
			if err := os.WriteFile(matrix, []byte("["+jobA+","+burnA+","+jobP+"]"), 0o600); err != nil {
				t.Fatalf("write the matrix: %v", err)
			}
			out := filepath.Join(dir, "outputs")
			var stdout bytes.Buffer
			if err := r.do(&stdout, "prune", "-root", r.root, "-matrix", matrix, "-plans", dir, "-maps", dir, "-mode", "on", "-base", firstCommit, "-head", secondCommit, "-out", out); err != nil {
				t.Fatalf("prune: %v\n%s", err, stdout.String())
			}
			data, err := os.ReadFile(out)
			if err != nil {
				t.Fatalf("read the outputs: %v", err)
			}
			want := noTests
			if len(c.left) > 0 {
				want = strings.Join(c.left, "; ")
			}
			_, left, _ := strings.Cut(string(data), "\nleft=")
			if got := strings.TrimSuffix(left, "\n"); got != strings.TrimPrefix(want, noTests) {
				t.Errorf("left = %q, want %q\n%s", got, strings.TrimPrefix(want, noTests), stdout.String())
			}
			// The burn-in job is never left out, and each job has one line
			// in the log: left out, or why it stays.
			if !strings.Contains(string(data), `"project":"a:burn"`) {
				t.Errorf("the burn-in job was left out: %s", data)
			}
			for _, job := range []string{"a", "p"} {
				if strings.Count(stdout.String(), "testimpact: left out of the matrix: "+job+": ")+strings.Count(stdout.String(), "testimpact: stays in the matrix: "+job+": ") != 1 {
					t.Errorf("the log does not say in one line what became of the job %s:\n%s", job, stdout.String())
				}
			}
		})
	}
	// Before any map is fetched: the modules a plan is worth making for.
	{
		r := skipClone(t)
		r.changed = "M\x00libs/b/unused/u.go\x00M\x00apps/p/main.go\x00"
		dir := t.TempDir()
		matrix := filepath.Join(dir, "matrix.json")
		if err := os.WriteFile(matrix, []byte("["+jobA+","+burnA+","+jobP+"]"), 0o600); err != nil {
			t.Fatalf("write the matrix: %v", err)
		}
		var stdout bytes.Buffer
		if err := r.do(&stdout, "prune", "-candidates", "-root", r.root, "-matrix", matrix, "-mode", "on", "-base", firstCommit, "-head", secondCommit); err != nil {
			t.Fatalf("prune -candidates: %v", err)
		}
		if stdout.String() != "libs/a\n" {
			t.Errorf("the candidates are %q, want libs/a alone: a file of apps/p changed, and a burn-in job is none", stdout.String())
		}
	}
	// Without the commits to compare, no module's job is judged.
	r := skipClone(t)
	dir := t.TempDir()
	matrix := filepath.Join(dir, "matrix.json")
	if err := os.WriteFile(matrix, []byte("["+jobA+"]"), 0o600); err != nil {
		t.Fatalf("write the matrix: %v", err)
	}
	out := filepath.Join(dir, "outputs")
	if err := r.do(&bytes.Buffer{}, "prune", "-root", r.root, "-matrix", matrix, "-plans", dir, "-mode", "on", "-out", out); err != nil {
		t.Fatalf("prune: %v", err)
	}
	if data, _ := os.ReadFile(out); !strings.Contains(string(data), "\nleft=\n") {
		t.Errorf("without -base and -head: %s, want no job left out", data)
	}
}

// An entry "!x" of a project file's implicitDependencies removes the
// dependency on the project x in Nx and adds none: it keeps no job. The
// module's own code is still judged as before, so a package of x that the
// module imports through another keeps its job all the same.
func TestAnExcludedProjectIsNoDependencyOfTheJob(t *testing.T) {
	t.Parallel()
	sourceRules := exampleConfigFile(t)
	const (
		jobA  = `{"project":"a","dir":"libs/a","database":true,"envtest":false,"race":false}`
		burnA = `{"project":"a:burn","dir":"libs/a","database":true,"envtest":false,"race":true}`
		jobP  = `{"project":"p","dir":"apps/p","database":false,"envtest":false,"race":false}`
		leftA = "a: the change reaches none of its code: no file of libs/a, none that goes into the 6 packages it builds with, and none of its 2 tests"
		leftP = "p: the change reaches none of its code: no file of apps/p, and none that goes into the 3 packages it builds with; it has no tests"
	)
	cases := []struct {
		name, dependencies, changed, want string
	}{
		{"an excluded project and a change the module does not build with", `["db", "proto", "!c"]`, "M\x00libs/c/other/o.go\x00", leftA + "; " + leftP},
		{"db and proto alone", `["db", "proto"]`, "M\x00libs/c/other/o.go\x00", leftA + "; " + leftP},
		{"a project it depends on beyond db and proto", `["db", "proto", "c"]`, "M\x00libs/c/other/o.go\x00", leftP},
		{"an excluded project with a package the module imports through another", `["db", "proto", "!c"]`, "M\x00libs/c/deep/d.go\x00", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := skipClone(t)
			r.config = sourceRules
			r.changed = c.changed
			r.blobs[secondCommit+":libs/a/project.json"] = `{"implicitDependencies": ` + c.dependencies + `}`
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
			write("libs-a.plan.json", testimpact.Plan{Module: "libs/a", Mode: testimpact.ModeEmpty, MapCommit: firstCommit, Tests: 2})
			write("apps-p.plan.json", testimpact.Plan{Module: "apps/p", Mode: testimpact.ModeFull, Full: []string{"no map"}})
			m := testimpact.Build(firstCommit, "libs/a", nil, nil, map[string]testimpact.Package{"libs/a/x": {Imports: []string{"libs/a/gen", "libs/b/used"}}, "libs/a/gen": {}, "libs/b/used": {}, "libs/b/internal/store/gen": {}})
			if err := os.Rename(r.writeMap("map", m), filepath.Join(dir, "libs-a.json.gz")); err != nil {
				t.Fatalf("place the map: %v", err)
			}
			matrix := filepath.Join(dir, "matrix.json")
			if err := os.WriteFile(matrix, []byte("["+jobA+","+burnA+","+jobP+"]"), 0o600); err != nil {
				t.Fatalf("write the matrix: %v", err)
			}
			out := filepath.Join(dir, "outputs")
			var stdout bytes.Buffer
			if err := r.do(&stdout, "prune", "-root", r.root, "-matrix", matrix, "-plans", dir, "-maps", dir, "-mode", "on", "-base", firstCommit, "-head", secondCommit, "-out", out); err != nil {
				t.Fatalf("prune: %v\n%s", err, stdout.String())
			}
			data, err := os.ReadFile(out)
			if err != nil {
				t.Fatalf("read the outputs: %v", err)
			}
			_, left, _ := strings.Cut(string(data), "\nleft=")
			if got, want := strings.TrimSuffix(left, "\n"), c.want; got != want {
				t.Errorf("left = %q, want %q\n%s", got, want, stdout.String())
			}
		})
	}
}
