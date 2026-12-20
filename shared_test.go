// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The first test process on a database server builds the template every
// later one copies: only its recording holds the code that migrates. A
// change to that code reaches every test that stands on the template.
func TestWhatOneProcessBuildsForAllReachesAll(t *testing.T) {
	t.Parallel()
	cfg := exampleConfig(t)
	const (
		dbtest  = "libs/pkg/dbtest/dbtest.go"
		pool    = "libs/pkg/dbtest/pool.go"
		migrate = "libs/pkg/db/migrate.go"
		expand  = "libs/pkg/db/migrate_expand.go"
		other   = "libs/host/store/store.go"
		reader  = "db/read.go"
	)
	rec := func(name string, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: true}, Funcs: funcs}
	}
	m := testimpact.Build("c0", "e2e", []string{expand + "#Expand", pool + "#sweep"}, []testimpact.Recorded{
		rec("TestBuilder", dbtest+"#server.makeTemplate", migrate+"#Migrate", "db/embed.go#Open", reader+"#ReadAll", other+"#InTenant"),
		rec("TestSecond", dbtest+"#server.makeTemplate", other+"#InTenant"),
		rec("TestThird", dbtest+"#server.makeTemplate"),
		rec("TestNoDatabase", "libs/z/z.go#Z"),
	}, nil)
	tests := map[string][]string{"e2e/a": {"TestBuilder", "TestNoDatabase", "TestSecond", "TestThird"}}
	body := func(fn, value string) string { return "package p\n\nfunc " + fn + "() int { return " + value + " }\n" }
	all := []string{"TestBuilder", "TestSecond", "TestThird"}
	cases := []struct {
		name, file, fn string
		want           []string
	}{
		{"the migrator, which the builder alone executed", migrate, "Migrate", all},
		{"a file of the database package no test executed", expand, "Expand", all},
		{"the pool of the test databases", pool, "sweep", all},
		// The migrator reads them through an fs.FS value: no name leads
		// the guard's walk from the builders to this file.
		{"the migrations' files as the builder hands them to the migrator", "db/embed.go", "Open", all},
		{"what the builder executed on its way, outside the listed paths", reader, "ReadAll", []string{"TestBuilder"}},
		{"what tests execute for themselves", other, "InTenant", []string{"TestBuilder", "TestSecond"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			plan := selectPlan(t, testimpact.Input{Config: cfg,
				Map: m, Tests: tests, Changes: []testimpact.Change{{Path: c.file, Status: 'M'}},
				Source: source{old: map[string]string{c.file: body(c.fn, "1")}, updated: map[string]string{c.file: body(c.fn, "2")}},
			})
			var got []string
			for _, pick := range plan.Picks {
				got = append(got, pick.Name)
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
		})
	}
}

// What a test executes differs from run to run. A function seen in one
// recording of a test and not in another is marked, and a change to it
// reaches every test that executed its package: the flicker seen in one
// test stands for the others.
func TestAFunctionATestExecutesOnlySometimesIsMarked(t *testing.T) {
	t.Parallel()
	rec := func(name string, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/a", Name: name, Passed: true}, Funcs: funcs}
	}
	// Late was in the binaries of the recording before, and TestF did not
	// execute it then.
	before := testimpact.Build("c0", "e2e", []string{"libs/p/p.go#Late"}, []testimpact.Recorded{
		rec("TestF", "libs/p/p.go#Always", "libs/p/p.go#Pass", "libs/p/old.go#Moved"),
		rec("TestG", "libs/p/q.go#Other"),
		rec("TestH", "libs/z/z.go#Z"),
	}, nil)
	fresh := testimpact.Build("c1", "e2e", nil, []testimpact.Recorded{rec("TestF", "libs/p/p.go#Always", "libs/p/p.go#Late")}, nil)
	head := map[string][]string{"e2e/a": {"TestF", "TestG", "TestH"}}
	// The landing moved Moved out of old.go.
	gone := func(key string) bool { return key == "libs/p/old.go#Moved" }
	m, err := testimpact.Carry(fixtureConfig(t), before, fresh, false, head, gone, nil)
	if err != nil {
		t.Fatalf("carry: %v", err)
	}
	var marked []string
	for _, at := range m.Sometimes {
		marked = append(marked, m.Funcs[at])
	}
	if want := []string{"libs/p/p.go#Late", "libs/p/p.go#Pass"}; !slices.Equal(marked, want) {
		t.Errorf("marked %q, want %q: seen in one recording of TestF and not in the other", marked, want)
	}
	pick := func(m *testimpact.Map, file, fn string) []string {
		body := func(value string) string { return "package p\n\nfunc " + fn + "() int { return " + value + " }\n" }
		plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t),
			Map: m, Tests: head, Changes: []testimpact.Change{{Path: file, Status: 'M'}},
			Source: source{old: map[string]string{file: body("1")}, updated: map[string]string{file: body("2")}},
		})
		var got []string
		for _, p := range plan.Picks {
			got = append(got, p.Name)
		}
		return got
	}
	if got, want := pick(m, "libs/p/p.go", "Pass"), []string{"TestF", "TestG"}; !slices.Equal(got, want) {
		t.Errorf("a change to a marked function picked %q, want %q: every test that executed its package", got, want)
	}
	if got, want := pick(m, "libs/p/p.go", "Always"), []string{"TestF"}; !slices.Equal(got, want) {
		t.Errorf("a change to a function without a mark picked %q, want %q", got, want)
	}
	// A function the tree no longer has under its old name cannot be
	// matched to its new one: the test stays picked for the package.
	if got, want := pick(m, "libs/p/new.go", "Moved"), []string{"TestF"}; !slices.Equal(got, want) {
		t.Errorf("a change in the package a lost function was in picked %q, want %q", got, want)
	}
	// A function that went to another package: the package a function of
	// its name is in now counts too.
	moved, err := testimpact.Carry(fixtureConfig(t), before, fresh, false, head, gone, []string{"libs/q/moved.go#Moved"})
	if err != nil {
		t.Fatalf("carry: %v", err)
	}
	if got, want := pick(moved, "libs/q/other.go", "Else"), []string{"TestF"}; !slices.Equal(got, want) {
		t.Errorf("a change in the package the lost function moved to picked %q, want %q", got, want)
	}
	// The marks and the lost package are kept by a carry that records
	// other tests.
	later := testimpact.Build("c2", "e2e", nil, []testimpact.Recorded{rec("TestH", "libs/z/z.go#Z")}, nil)
	m2, err := testimpact.Carry(fixtureConfig(t), m, later, false, head, func(string) bool { return false }, nil)
	if err != nil {
		t.Fatalf("carry: %v", err)
	}
	if got, want := pick(m2, "libs/p/p.go", "Pass"), []string{"TestF", "TestG"}; !slices.Equal(got, want) {
		t.Errorf("after another carry a change to the marked function picked %q, want %q", got, want)
	}
	if got, want := pick(m2, "libs/p/new.go", "Moved"), []string{"TestF"}; !slices.Equal(got, want) {
		t.Errorf("after another carry a change in the lost function's package picked %q, want %q", got, want)
	}
}

// reach follows, by name, what a function of a package of the workspace
// calls: the functions of its own package it names, the methods of its
// package of a name it selects, and what it names of other packages of the
// workspace. It is wider than the truth and never narrower.
type reach struct {
	t *testing.T
	// root is the root of the tree the packages are read in.
	root string
	// files are the parsed files of each package directory read so far.
	files map[string][]*ast.File
	names map[string][]string
	// seen are the declarations reached, each "<file>#<name>".
	seen map[string]bool
}

func (r *reach) parse(dir string) []*ast.File {
	if files, ok := r.files[dir]; ok {
		return files
	}
	paths, err := filepath.Glob(filepath.Join(r.root, filepath.FromSlash(dir), "*.go"))
	if err != nil {
		r.t.Fatalf("list %s: %v", dir, err)
	}
	var files []*ast.File
	for _, file := range paths {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			r.t.Fatalf("read %s: %v", file, err)
		}
		files = append(files, parsed)
		r.names[dir] = append(r.names[dir], dir+"/"+filepath.Base(file))
	}
	r.files[dir] = files
	return files
}

// visit reaches the declarations of the name in a package: a function, the
// methods of that name, or the type, constant or variable.
func (r *reach) visit(dir, name string) {
	for at, file := range r.parse(dir) {
		path := r.names[dir][at]
		imports := map[string]string{}
		for _, spec := range file.Imports {
			inner, ok := strings.CutPrefix(strings.Trim(spec.Path.Value, `"`), testimpact.FixturePrefix)
			if !ok {
				continue
			}
			local := filepath.Base(inner)
			if spec.Name != nil {
				local = spec.Name.Name
			}
			imports[local] = inner
		}
		for _, decl := range file.Decls {
			var body ast.Node
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Name.Name != name {
					continue
				}
				body = d
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						if s.Name.Name == name {
							body = s
						}
					case *ast.ValueSpec:
						for _, n := range s.Names {
							if n.Name == name {
								body = s
							}
						}
					}
				}
			}
			if body == nil || r.seen[path+"#"+name] {
				continue
			}
			r.seen[path+"#"+name] = true
			ast.Inspect(body, func(n ast.Node) bool {
				switch e := n.(type) {
				case *ast.SelectorExpr:
					if x, ok := e.X.(*ast.Ident); ok && imports[x.Name] != "" {
						r.visit(imports[x.Name], e.Sel.Name)
						return false
					}
					r.visit(dir, e.Sel.Name)
				case *ast.Ident:
					r.visit(dir, e.Name)
				}
				return true
			})
		}
	}
}
