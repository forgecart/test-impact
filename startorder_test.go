// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"cmp"
	"fmt"
	"go/parser"
	"go/token"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are what a changed file does to the packages that a
// binary starts beside its own (startorder.go): an import between packages that
// the binary links already, one that goes, and a value that gives a package its
// place in the order the packages start in.

// noting is a package of the workspace that notes its name in libs/log as it
// starts, with the imports, each a path, and the declarations of more.
func noting(name string, more string, imports ...string) string {
	body := "package " + name + "\n\nimport (\n\t\"example.com/repo/libs/log\"\n"
	for _, imported := range imports {
		body += "\t_ \"" + imported + "\"\n"
	}
	return body + ")\n\n" + more + "\nfunc init() { log.Order = append(log.Order, \"" + name + "\") }\n"
}

// notingTree is the workspace of the cases: libs/a and libs/b note their names
// as they start, and the test binary of e2e/a links both. That of e2e/b links
// libs/log alone.
func notingTree(sets ...map[string]string) map[string]string {
	return treeWith(map[string]string{
		"libs/log/log.go":   "package log\n\nvar Order []string\n",
		"libs/a/a.go":       noting("a", ""),
		"libs/b/b.go":       noting("b", "const Two = 2\n"),
		"libs/names/n.go":   "package names\n\nconst Zero = 0\n",
		"e2e/a/a.go":        "package a\n",
		"e2e/a/a_test.go":   "package a\n\nimport (\n\t\"testing\"\n\n\t_ \"example.com/repo/libs/a\"\n\t_ \"example.com/repo/libs/b\"\n\t\"example.com/repo/libs/log\"\n)\n\nfunc TestOrder(t *testing.T) { _ = log.Order }\n",
		"e2e/b/b_test.go":   "package b\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/libs/log\"\n)\n\nfunc TestLog(t *testing.T) { _ = log.Order }\n",
		"e2e/b/b.go":        "package b\n",
		"libs/apart/one.go": "package apart\n",
	}, mergeFiles(sets))
}

// mergeFiles joins sets of files, the later over the earlier.
func mergeFiles(sets []map[string]string) map[string]string {
	all := map[string]string{}
	for _, files := range sets {
		maps.Copy(all, files)
	}
	return all
}

// importPathsOf returns the import paths of a Go file.
func importPathsOf(text string) []string {
	var paths []string
	file, err := parser.ParseFile(token.NewFileSet(), "", text, parser.ImportsOnly)
	if err != nil {
		return nil
	}
	for _, spec := range file.Imports {
		if importPath, err := strconv.Unquote(spec.Path.Value); err == nil {
			paths = append(paths, importPath)
		}
	}
	return paths
}

// linkedBy returns the import paths that the test binary of dir links in a
// tree, the standard library as the toolchain has it.
func linkedBy(src toolchain, tree map[string]string, dir string) []string {
	linked, std := map[string]bool{mp + dir: true}, map[string]bool{"testing": true, "testing/internal/testdeps": true}
	// The external test package of dir has its files there too.
	for file, text := range tree {
		if dirOf(file) == dir && strings.HasPrefix(text, "package "+path.Base(dir)+"_test\n") {
			linked[mp+dir+"_test"] = true
		}
	}
	for queue := []string{dir}; len(queue) > 0; queue = queue[1:] {
		for file, text := range tree {
			if dirOf(file) != queue[0] || strings.HasSuffix(file, "_test.go") && queue[0] != dir || strings.HasSuffix(file, "_windows.go") {
				continue
			}
			for _, importPath := range importPathsOf(text) {
				inner, ok := strings.CutPrefix(importPath, mp)
				if !ok {
					std[importPath] = true
				} else if !linked[importPath] {
					linked[importPath] = true
					queue = append(queue, inner)
				}
			}
		}
	}
	outside, _ := src.Outside(slices.Sorted(maps.Keys(std))...)
	return slices.Concat(slices.Sorted(maps.Keys(linked)), outside)
}

// importersIn returns the packages of a tree, as the map lists them.
func importersIn(tree map[string]string) map[string]testimpact.Package {
	packages := map[string]testimpact.Package{}
	for _, file := range slices.Sorted(maps.Keys(tree)) {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		p := packages[dirOf(file)]
		for _, importPath := range importPathsOf(tree[file]) {
			if inner, ok := strings.CutPrefix(importPath, mp); ok && !slices.Contains(p.Imports, inner) {
				p.Imports = append(p.Imports, inner)
			}
		}
		packages[dirOf(file)] = p
	}
	return packages
}

// notingInput is what a plan is made of for the change of one tree into
// another, over a map of the first: a test of e2e/a, which executed nothing of
// the workspace, and one of e2e/b.
func notingInput(t *testing.T, old, updated map[string]string) testimpact.Input {
	t.Helper()
	src := toolchain{source: source{old: old, updated: updated}}
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{passedTest("e2e/a", "TestOrder", 10, nil), passedTest("e2e/b", "TestLog", 10, nil)}, importersIn(old))
	m.SetLinked(map[string][]string{"e2e/a": linkedBy(src, old, "e2e/a"), "e2e/b": linkedBy(src, old, "e2e/b")})
	return testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: testsOf(m), Source: src, Changes: changesBetween(old, updated)}
}

// startedAs returns what the toolchain has a program note as it starts that
// links what the test file of e2e/a imports. A tree with a go.mod of its own is
// built by that. Without the paths of its files in it (-trimpath), a package that
// more trees hold is compiled once.
func startedAs(t *testing.T, tree map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files := treeWith(tree, map[string]string{
		"go.mod":  cmp.Or(tree["go.mod"], "module example.com/repo\n\ngo 1.27\n"),
		"main.go": strings.NewReplacer("package a\n", "package main\n", "\t\"testing\"\n", "", "func TestOrder(t *testing.T) { _ = log.Order }", "func main() {\n\tfor _, name := range log.Order {\n\t\tprint(name, \" \")\n\t}\n}").Replace(tree["e2e/a/a_test.go"]),
	})
	for name, text := range files {
		file := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatalf("write the program: %v", err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatalf("write the program: %v", err)
		}
	}
	run := exec.CommandContext(t.Context(), "go", "run", "-trimpath", ".")
	run.Dir = dir
	run.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off", "GOFLAGS=", "GOWORK=off", "GOTOOLCHAIN=local", "GODEBUG=")
	out, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("run the program: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

// Every case is put to the toolchain as well: a program that links what the
// test binary does notes the packages in the order it says, before the change
// and after it. A test that sees the order fails where the two differ, and the
// plan picks it for the reason given; where they are the same, the plan picks
// no test but for what it cannot tell.
func TestAChangeOfWhatABinaryStartsAndInWhichOrderPicksItsTests(t *testing.T) {
	t.Parallel()
	const (
		a       = "its binary links the package libs/a, "
		order   = ": the packages may start in another order: "
		both    = " than libs/b now, and libs/a/a.go has an init function, and libs/b/b.go has an init function"
		later   = "libs/a starts later" + both
		earlier = "libs/a starts earlier" + both
		filled  = "package names\n\nconst Zero = 0\n\nvar Names = map[string]int{\"zero\": 0}\n"
		place   = "its binary links the package libs/names, which may get a place in the order the packages start in, or lose it, by the value of a variable in libs/names/n.go" + order
	)
	type files = map[string]string
	gains := func(imports ...string) files { return files{"libs/a/a.go": noting("a", "", imports...)} }
	// alone has the test binary link libs/b by libs/a alone.
	alone := files{"e2e/a/a_test.go": strings.Replace(notingTree()["e2e/a/a_test.go"], "\t_ \"example.com/repo/libs/b\"\n", "", 1)}
	value := func(decl string) files {
		return files{"libs/names/n.go": "package names\n\nconst Zero = 0\n\n" + decl + "\n"}
	}
	for _, c := range []struct {
		name         string
		old, updated files
		// was and is are what the program notes, is "" where that is was.
		was, is string
		// why is the reason of the pick, "" for none.
		why string
	}{
		{
			name: "an import of a package that the binary links", updated: files{"libs/a/a.go": strings.Replace(noting("a", "func Four() int { return 2 * b.Two }\n"), "import (\n", "import (\n\t\"example.com/repo/libs/b\"\n", 1)},
			was: "a b", is: "b a", why: a + "which imports " + mp + "libs/b, a package that the binary links already, for the first time in libs/a/a.go" + order + later,
		},
		{name: "that import goes again", old: gains(mp + "libs/b"), updated: gains(), was: "b a", is: "a b", why: a + "whose file libs/a/a.go no longer imports " + mp + "libs/b" + order + earlier},
		{name: "a package of constants alone gets a map", old: gains(mp + "libs/names"), updated: files{"libs/names/n.go": filled}, was: "a b", is: "b a", why: place + later},
		{name: "that map goes again", old: mergeFiles([]files{gains(mp + "libs/names"), {"libs/names/n.go": filled}}), updated: files{"libs/names/n.go": notingTree()["libs/names/n.go"]}, was: "b a", is: "a b", why: place + earlier},
		{name: "an import of a package of constants alone that gets a map with it", old: files{"e2e/a/names_test.go": "package a\n\nimport _ \"example.com/repo/libs/names\"\n"}, updated: mergeFiles([]files{gains(mp + "libs/names"), {"libs/names/n.go": filled}}), was: "a b", is: "b a", why: a + "which imports " + mp + "libs/names, a package that the binary links already, for the first time in libs/a/a.go" + order + later},
		{name: "a constant becomes a variable that a kept value reads", old: mergeFiles([]files{gains(mp + "libs/names"), {"libs/names/n.go": "package names\n\nconst Zero = 0\n\nvar List = []int{Zero}\n"}}), updated: files{"libs/names/n.go": "package names\n\nvar Zero = 0\n\nvar List = []int{Zero}\n"}, was: "a b", why: place + "libs/a starts later, and libs/a/a.go has an init function"},
		{name: "the last import of a package goes", old: mergeFiles([]files{alone, gains(mp + "libs/b")}), updated: gains(), was: "b a", is: "a", why: a + "whose file libs/a/a.go no longer imports " + mp + "libs/b: " + mp + "libs/b may be gone from the binary, with what it did at start: libs/b/b.go has an init function"},
		{name: "a file of a blank import alone loses it", old: mergeFiles([]files{alone, {"libs/a/reg.go": "package a\n\nimport _ \"example.com/repo/libs/b\"\n"}}), updated: files{"libs/a/reg.go": "package a\n"}, was: "b a", is: "a", why: a + "whose file libs/a/reg.go no longer imports " + mp + "libs/b: " + mp + "libs/b may be gone from the binary, with what it did at start: libs/b/b.go has an init function"},
		{name: "a file of a blank import alone goes", old: mergeFiles([]files{alone, {"libs/a/reg.go": "package a\n\nimport _ \"example.com/repo/libs/b\"\n"}}), updated: files{"libs/a/reg.go": ""}, was: "b a", is: "a", why: a + "whose file libs/a/reg.go no longer imports " + mp + "libs/b: " + mp + "libs/b may be gone from the binary, with what it did at start: libs/b/b.go has an init function"},
		{name: "a package goes with what it alone imports", old: mergeFiles([]files{alone, gains(mp + "libs/mid"), {"libs/mid/m.go": "package mid\n\nimport _ \"example.com/repo/libs/b\"\n"}}), updated: gains(), was: "b a", is: "a", why: a + "whose file libs/a/a.go no longer imports " + mp + "libs/mid: " + mp + "libs/b may be gone from the binary, with what it did at start: libs/b/b.go has an init function"},
		{name: "an import of the standard library", old: files{"e2e/a/s_test.go": "package a\n\nimport _ \"strings\"\n"}, updated: gains("strings"), was: "a b", is: "b a", why: a + "which imports strings, a package that the binary links already, for the first time in libs/a/a.go" + order + later},
		{name: "a driver of the standard library goes", old: gains("image/png"), updated: gains(), was: "b a", is: "a b", why: a + "whose file libs/a/a.go no longer imports image/png: image/png may be gone from the binary, with what it did at start: /image/png/reader.go has an init function"},

		{name: "an import of a package that starts first in any case", updated: files{"libs/b/b.go": noting("b", "const Two = 2\n", mp+"libs/a")}, was: "a b"},
		{name: "that import goes", old: files{"libs/b/more.go": "package b\n\nimport _ \"example.com/repo/libs/a\"\n"}, updated: files{"libs/b/more.go": "package b\n"}, was: "a b"},
		{name: "an import that another file of the package had", old: files{"libs/a/reg.go": "package a\n\nimport _ \"example.com/repo/libs/b\"\n"}, updated: mergeFiles([]files{gains(mp + "libs/b"), {"libs/a/reg.go": ""}}), was: "b a"},
		{name: "an import of a package it waits for by another", old: mergeFiles([]files{gains(mp + "libs/mid"), {"libs/mid/m.go": "package mid\n\nimport _ \"example.com/repo/libs/b\"\n"}}), updated: gains(mp+"libs/mid", mp+"libs/b"), was: "b a"},
		{name: "a package of the standard library that it waits for by another", old: gains("fmt"), updated: gains("fmt", "strconv"), was: "b a"},
		{name: "a package of the standard library that sorts first and waits for no more", old: mergeFiles([]files{gains("fmt"), {"e2e/a/s_test.go": "package a\n\nimport _ \"context\"\n"}}), updated: gains("fmt", "context"), was: "b a"},
		{name: "an import of a package of constants alone", old: files{"e2e/a/names_test.go": "package a\n\nimport _ \"example.com/repo/libs/names\"\n"}, updated: gains(mp + "libs/names"), was: "a b"},
		{name: "values that the compiler lays out", old: gains(mp + "libs/names"), updated: value("var Names, on, less = []string{\"zero\", 2: \"two\"}, true, -(1 + 2)\n\nvar f = func() int { return 1 }"), was: "a b"},
		{name: "a map beside an init function", old: mergeFiles([]files{gains(mp + "libs/names"), {"libs/names/i.go": "package names\n\nfunc init() { println() }\n"}}), updated: files{"libs/names/n.go": filled}, was: "b a"},
		{name: "a map in a package that waits for the standard library", old: mergeFiles([]files{gains(mp + "libs/names"), {"libs/names/i.go": "package names\n\nimport _ \"fmt\"\n"}}), updated: files{"libs/names/n.go": filled}, was: "b a"},
		{name: "an import in a file of another system", updated: files{"libs/a/a_windows.go": "package a\n\nimport _ \"example.com/repo/libs/b\"\n"}, was: "a b"},
		{name: "an import of a package that does nothing at start goes", old: files{"libs/a/more.go": "package a\n\nimport _ \"example.com/repo/libs/Names\"\n", "libs/Names/n.go": filled}, updated: files{"libs/a/more.go": "package a\n"}, was: "a b"},
		{name: "that package goes with it", old: files{"libs/a/more.go": "package a\n\nimport _ \"example.com/repo/libs/Names\"\n", "libs/Names/n.go": filled}, updated: files{"libs/a/more.go": "", "libs/Names/n.go": ""}, was: "a b"},
		{name: "a package that cannot tell when it starts", old: files{"libs/a/a.go": "package a\n\nvar list = []int{1}\n"}, updated: files{"libs/a/a.go": "package a\n\nimport _ \"example.com/repo/libs/b\"\n\nvar list = []int{1}\n"}, was: "b"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := notingTree(c.old)
			updated := treeWith(old, c.updated)
			if was := startedAs(t, old); was != c.was {
				t.Errorf("the packages started as %q before, want %q", was, c.was)
			}
			is := c.is
			if is == "" {
				is = c.was
			}
			if got := startedAs(t, updated); got != is {
				t.Errorf("the packages start as %q, want %q", got, is)
			}
			plan := besideNew(t, notingInput(t, old, updated))
			got := pickedIDs(plan)
			if c.why == "" {
				if len(got) != 0 {
					t.Errorf("picked %v (%q), want none", got, reasonsOf(plan))
				}
				return
			}
			if len(got) != 1 || !slices.Contains(allOf(plan, "e2e/a TestOrder"), c.why) {
				t.Errorf("picked %v (%q), want e2e/a TestOrder alone for %q", got, allOf(plan, "e2e/a TestOrder"), c.why)
			}
		})
	}
}

// Whatever a binary is made of, and whatever imports and values of its packages
// come and go at once, a plan that picks no test leaves every package that acts
// at start in it, and all of them in their order. The plan is held against the
// linker's own schedule (linkGraph), over binaries made at random: of those whose
// schedule the change alters it lets none pass, and of the others nine in ten. In
// half of them landings came before the change, some packages are generated code
// that the plan reads in the map alone, and an import may link a package anew.
//
// The sources of the generated code change too, and it then imports any part of
// what it may. No plan is told which, and none may tell an order that is not the
// program's: neither one that picks no test, nor one that is asked for no order.
// Where the schedule is the same for every part, it lets nine in ten pass too.
func TestAQuietChangeOfImportsAndValuesLeavesTheLinkersScheduleAsItWas(t *testing.T) {
	t.Parallel()
	const enough = 150
	moved, told := 0, 0
	// kept and quiet are the changes that alter no schedule, and those of them that
	// pass, without a changed source of generated code and with one.
	var kept, quiet [2]int
	for seed := uint64(0); moved < enough || kept[0] < enough || kept[1] < enough; seed++ {
		if seed == 100*enough {
			t.Fatalf("of %d binaries the change alters the schedule of %d and not that of %v, want %d of each", seed, moved, kept, enough)
		}
		w := randomWorkspace(rand.New(rand.NewPCG(seed, 31)))
		old, was := w.files(), w.started()
		linked, base, recorded, landed, always := w.graph().links("main"), old, was, 0, true
		if w.chance(50) {
			for range 1 + w.rnd.IntN(2) {
				w.mutate()
			}
			base, was, landed, always = w.files(), w.started(), len(w.did), w.inAnyCase()
		}
		for range 1 + w.rnd.IntN(3) {
			w.mutate()
		}
		if len(w.did) == landed {
			continue
		}
		updated, is, before := w.files(), w.started(), was
		// What takes back all that landed is held against the map's commit, where the
		// tests passed as they are again (takenback.go).
		if !slices.ContainsFunc(differing(old, base, old), func(c testimpact.Change) bool { return old[c.Path] != updated[c.Path] }) && slices.Equal(recorded, is) {
			was = recorded
		}
		remakes := func(did string) bool { return strings.HasPrefix(did, "a source of ") }
		of, remade := 0, slices.ContainsFunc(w.did[landed:], remakes)
		if slices.ContainsFunc(w.did, remakes) {
			of = 1
		}
		switch same := slices.Equal(was, is); {
		case !same && (moved < enough || of == 1):
			moved++
		case same && kept[of] < enough && (of == 0 || always && w.inAnyCase() && slices.ContainsFunc(w.did[landed:], func(did string) bool { return !remakes(did) })):
			kept[of]++
		default:
			continue
		}
		delete(linked, "main")
		m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{passedTest("e2e/shop", "TestShop", 10, nil)}, importersIn(old))
		m.SetLinked(map[string][]string{"e2e/shop": slices.Sorted(maps.Keys(linked))})
		cfg := fixtureConfig(t)
		cfg.Generated.Dirs, cfg.Generated.From, cfg.Generated.Proto.Root = []string{"gen"}, []string{"db/schema/"}, "proto"
		cfg.Generated.Sqlc = &testimpact.Sqlc{ConfigFiles: []string{"**/sqlc.yaml"}, Queries: "queries", Gen: "gen"}
		recordBuilds(cfg, m, old)
		// The packages outside the workspace differ in no tree, and no tree holds
		// generated code.
		between := func(from, to map[string]string) []testimpact.Change {
			return slices.DeleteFunc(differing(from, to, old), func(c testimpact.Change) bool {
				return strings.HasPrefix(c.Path, "/") || cfg.GeneratedDir(dirOf(c.Path))
			})
		}
		in := testimpact.Input{Config: cfg, Map: m, Tests: testsOf(m), Changes: between(base, updated), Since: between(old, base)}
		in.Source = landedBeyond{beyond{source{old: withoutMade(cfg, old), updated: withoutMade(cfg, updated)}}, withoutMade(cfg, base)}
		plan := besideNew(t, in)
		stays := testimpact.OrderStays(in, "e2e/shop")
		both := func(order, other []string) []string {
			return slices.DeleteFunc(slices.Clone(order), func(p string) bool { return !slices.Contains(other, p) })
		}
		if stays && of == 1 {
			told++
		}
		switch passes := len(plan.Picks) == 0; {
		case stays && !slices.Equal(both(before, is), both(is, before)):
			t.Fatalf("seed %d: the plan tells the order for the change %q, after the landings %q, and the packages that act start as %q before and as %q after", seed, w.did[landed:], w.did[:landed], before, is)
		// A change of sources alone asks for no order: then what the plan tells is held
		// against the schedule above.
		case passes && !slices.Equal(was, is) && (stays || !remade):
			t.Fatalf("seed %d: the change %q is let pass, after the landings %q, and the packages that act start as %q before and as %q after", seed, w.did[landed:], w.did[:landed], was, is)
		case passes && slices.Equal(was, is):
			quiet[of]++
		}
	}
	for of, what := range []string{"without a changed source of generated code", "with one"} {
		if quiet[of]*100 < kept[of]*90 {
			t.Errorf("%s the plan lets %d of %d changes pass that alter no schedule, want 90 percent", what, quiet[of], kept[of])
		}
		t.Logf("%s the plan lets %d of %d changes pass that alter no schedule", what, quiet[of], kept[of])
	}
	// How many there are to tell hangs on the binaries too: the more of their packages
	// act, the more changes alter the order.
	if want := enough * 9 / 10; told < want {
		t.Errorf("the plan tells %d orders with a changed source of generated code, want %d at least", told, want)
	}
	t.Logf("the plan tells %d orders with a changed source of generated code", told)
}

// landedBeyond is beyond that reads the change's base too.
type landedBeyond struct {
	beyond
	base map[string]string
}

func (s landedBeyond) Base(file string) []byte { return content(s.base, file) }

// workspace is a binary made at random: the packages of the workspace, each a
// directory, in an order in which each may import those before it, with what
// each imports and does; and those outside it.
type workspace struct {
	rnd     *rand.Rand
	dirs    []string
	imports map[string][]string
	// acts are the packages with an init function that a test sees, by its
	// text, and made those that only make a value.
	acts    map[string]string
	made    map[string]bool
	outside linkGraph
	// tests are what the test files of the package under test import, and
	// outer those of its external test package.
	tests, outer []string
	// did says what mutate changed.
	did []string
	// sqlc says that sqlc makes madeQueries, and takes are the packages that its
	// config has it take types from. lines are the packages of the files that the
	// proto file of madeMessages imports.
	sqlc         bool
	takes, lines []string
	// versions count the changes of each source of generated code. Of a package
	// that is made from a changed one, sure are the packages it imports in any
	// case, and free those that it may import beside.
	versions   map[string]int
	sure, free map[string][]string
}

// The generated packages of a workspace made at random: of typed queries, or of
// something that never changes, of the messages of a proto file, of its services,
// and of a proto file that never changes, in a directory that sqlc would write to
// by the layout of the queries; and the sources of the first and of the two after
// it.
const (
	madeQueries  = "apps/gen/k"
	madeMessages = "libs/gen/f"
	madeServices = "libs/gen/f/fconnect"
	madeBeside   = "tools/gen"
	aSchema      = "db/schema/1.sql"
	aProto       = "proto/libs-gen-f.proto"
)

// generatedDir reports whether a package of a workspace made at random is
// generated code.
func generatedDir(dir string) bool { return strings.Contains(dir+"/", "/gen/") }

func (w *workspace) chance(percent int) bool { return w.rnd.IntN(100) < percent }

func (w *workspace) some(of []string, percent int) []string {
	var out []string
	for _, p := range of {
		if w.chance(percent) {
			out = append(out, p)
		}
	}
	return out
}

func randomWorkspace(rnd *rand.Rand) *workspace {
	w := &workspace{rnd: rnd, imports: map[string][]string{}, acts: map[string]string{}, made: map[string]bool{}, versions: map[string]int{}, sure: map[string][]string{}, free: map[string][]string{}}
	w.outside = linkGraph{imports: map[string][]string{
		"errors": nil, "strings": {"errors"}, "os": {"errors"}, "fmt": {"os", "strings"}, "testing": {"errors", "fmt", "os", "strings"},
		"go/ast": {"strings"}, "text/tabwriter": {"fmt"}, "testing/internal/testdeps": {"go/ast", "text/tabwriter"},
		"html": {"strings"}, "archive/tar": {"strings"}, "text/template": {"fmt", "html"}, "example.org/z": {"html"}, "example.org/a": nil,
	}, starts: map[string]bool{"os": true, "strings": w.chance(50), "testing": true, "go/ast": w.chance(50), "html": w.chance(50), "archive/tar": w.chance(50), "text/tabwriter": w.chance(50), "example.org/z": w.chance(50), "example.org/a": w.chance(50)}}
	// pgx waits for all that sqlc chooses for a type.
	for _, p := range testimpact.SqlcTyped {
		if w.outside.imports[p] == nil && p != "errors" {
			w.outside.imports[p], w.outside.starts[p] = []string{"errors"}, w.chance(50)
		}
	}
	w.outside.imports["context"] = []string{"errors"}
	w.outside.imports[pgconn], w.outside.imports[pgx] = []string{"context", "errors"}, slices.Concat([]string{"context", pgconn}, testimpact.SqlcTyped)
	w.outside.starts["context"], w.outside.starts[pgconn], w.outside.starts[pgx] = true, w.chance(50), w.chance(50)
	w.dirs = []string{"apps/a", madeQueries, "libs/b", "libs/c-d", "libs/c", madeMessages, "libs/m", "libs/x", madeBeside, "tools/t"}
	rnd.Shuffle(len(w.dirs), func(i, j int) { w.dirs[i], w.dirs[j] = w.dirs[j], w.dirs[i] })
	// The services import the messages.
	w.dirs = slices.Insert(w.dirs, 1+slices.Index(w.dirs, madeMessages)+rnd.IntN(len(w.dirs)-slices.Index(w.dirs, madeMessages)), madeServices)
	std := []string{"archive/tar", "errors", "example.org/a", "example.org/z", "fmt", "html", "strings", "text/template"}
	for i, dir := range w.dirs {
		for _, below := range w.some(w.dirs[:i], 35) {
			w.imports[dir] = append(w.imports[dir], mp+below)
		}
		w.imports[dir] = append(w.imports[dir], w.some(std, 10)...)
		switch {
		case generatedDir(dir) && w.chance(80), !generatedDir(dir) && w.chance(30):
			w.acts[dir] = "func init() { println() }\n"
		case w.chance(20):
			w.acts[dir] = "var noted int\n\nfunc init() { noted = 1 }\n"
		case w.chance(10):
			w.acts[dir] = "func init() {\n\tif on {\n\t\tprintln()\n\t}\n}\n\nvar on bool\n"
		case w.chance(40) && !generatedDir(dir):
			w.made[dir] = true
		}
	}
	inside := func(p string) bool { return strings.HasPrefix(p, mp) }
	if w.sqlc = w.chance(60); w.sqlc {
		for _, below := range w.some(w.dirs[:slices.Index(w.dirs, madeQueries)], 30) {
			w.takes = append(w.takes, mp+below)
		}
		w.imports[madeQueries] = slices.Concat(testimpact.SqlcAlways, w.some(slices.Concat(testimpact.SqlcTyped, w.takes), 40))
	}
	w.lines = slices.DeleteFunc(slices.Clone(w.imports[madeMessages]), func(p string) bool { return !inside(p) })
	w.imports[madeServices] = slices.Concat([]string{mp + madeMessages, "fmt"}, w.some(w.lines, 50))
	for _, dir := range w.some(w.dirs, 60) {
		w.tests = append(w.tests, mp+dir)
	}
	// Most of what the queries may take a type from is linked otherwise too.
	for _, p := range w.some(w.takes, 90) {
		if !slices.Contains(w.tests, p) {
			w.tests = append(w.tests, p)
		}
	}
	if w.chance(40) {
		w.outer = append(w.some(w.tests, 40), mp+"e2e/shop")
	}
	return w
}

// graph is the binary as the linker sees it.
func (w *workspace) graph() linkGraph {
	const shop = mp + "e2e/shop"
	g := linkGraph{imports: maps.Clone(w.outside.imports), starts: maps.Clone(w.outside.starts)}
	for _, dir := range w.dirs {
		g.imports[mp+dir], g.starts[mp+dir] = w.imports[dir], w.acts[dir] != "" || w.made[dir]
	}
	g.imports[shop] = append([]string{"testing"}, w.tests...)
	g.imports["main"] = []string{shop, "testing", "testing/internal/testdeps", "os"}
	if w.outer != nil {
		g.imports[shop+"_test"] = append([]string{"testing"}, w.outer...)
		g.imports["main"] = append(g.imports["main"], shop+"_test")
	}
	return g
}

// started returns the packages that act, in the order they start in.
func (w *workspace) started() []string {
	return slices.DeleteFunc(w.graph().order(), func(p string) bool {
		dir, inside := strings.CutPrefix(p, mp)
		return inside && w.acts[dir] == ""
	})
}

// files are the files of the binary, those outside the workspace under a slash
// (beyond). The imports of a package stand in a file of their own.
func (w *workspace) files() map[string]string {
	importing := func(name string, imports []string) string {
		body := "package " + name + "\n"
		for _, imported := range imports {
			body += "\nimport _ \"" + imported + "\"\n"
		}
		return body
	}
	files := map[string]string{
		"e2e/shop/shop.go":      "package shop\n",
		"e2e/shop/deps_test.go": importing("shop", w.tests),
		"e2e/shop/shop_test.go": "package shop\n\nimport \"testing\"\n\nfunc TestShop(t *testing.T) {}\n",
	}
	if w.outer != nil {
		files["e2e/shop/outer_test.go"] = importing("shop_test", append([]string{"testing"}, w.outer...))
	}
	for p := range w.outside.imports {
		files["/"+p+"/p.go"] = w.outside.file("p", p)
	}
	for _, dir := range w.dirs {
		files[dir+"/deps.go"] = importing("p", w.imports[dir])
		files[dir+"/p.go"] = "package p\n\nconst P = 1\n\n" + w.acts[dir]
		if w.made[dir] {
			files[dir+"/made.go"] = "package p\n" + started
		} else {
			files[dir+"/made.go"] = "package p\n"
		}
		// A proto file says its Go package, whatever stands there.
		files[protoAt(dir)] = "syntax = \"proto3\";\n\noption go_package = \"" + mp + dir + "\";\n\nmessage M {}\n"
	}
	delete(files, protoAt(madeServices))
	text, sqlc := strings.Replace(files[aProto], "M {}", fmt.Sprintf("M {\n  int64 v%d = 1;\n}", w.versions[aProto]), 1), "version: \"2\"\nsql: []\n"
	for _, p := range w.lines {
		text = strings.Replace(text, "\noption", "import \""+strings.TrimPrefix(protoAt(strings.TrimPrefix(p, mp)), "proto/")+"\";\noption", 1)
	}
	files[aProto] = text + fmt.Sprintf("\nservice S {\n  rpc Get(M) returns (M);\n  rpc V%d(M) returns (M);\n}\n", w.versions[aProto])
	if w.sqlc {
		sqlc = "version: \"2\"\nsql:\n  - queries: queries\n    gen: {go: {out: ../../" + madeQueries + ", overrides: ["
		for _, p := range w.takes {
			sqlc += "{db_type: uuid, go_type: " + p + ".ID}, "
		}
		sqlc += "]}}\n"
	}
	files["libs/store/sqlc.yaml"], files[aSchema] = sqlc, fmt.Sprintf("-- %d\n", w.versions[aSchema])
	return files
}

// protoAt is the proto file whose Go code goes to a directory of the workspace.
func protoAt(dir string) string { return "proto/" + strings.ReplaceAll(dir, "/", "-") + ".proto" }

// remake changes a source of generated code that the binary links, and has what
// is made from it import some of what it may by then: no plan is told which. It
// reports whether there is one.
func (w *workspace) remake() bool {
	linked, remade := w.graph().links("main"), madeServices
	switch queries, messages := w.sqlc && linked[mp+madeQueries], linked[mp+madeMessages]; {
	case queries && (!messages || w.chance(50)):
		remade = madeQueries
		w.sure[remade], w.free[remade] = testimpact.SqlcAlways, slices.Concat(testimpact.SqlcTyped, w.takes)
		w.versions[aSchema]++
	case messages:
		var may []string
		for _, below := range w.dirs[:slices.Index(w.dirs, madeMessages)] {
			if p := mp + below; (linked[p] || w.chance(20)) && !slices.Contains(w.lines, p) {
				may = append(may, p)
			}
		}
		beside := slices.DeleteFunc(slices.Clone(w.imports[madeMessages]), func(p string) bool { return slices.Contains(w.lines, p) })
		if n := len(w.lines); n > 0 && (len(may) == 0 || w.chance(50)) {
			w.lines = slices.Delete(slices.Clone(w.lines), n-1, n)
		} else if len(may) > 0 {
			w.lines = append(slices.Clone(w.lines), may[w.rnd.IntN(len(may))])
		}
		w.imports[madeMessages] = slices.Concat(beside, w.lines)
		w.sure[remade], w.free[remade] = []string{mp + madeMessages, "fmt"}, w.lines
		w.versions[aProto]++
	default:
		return false
	}
	w.imports[remade] = slices.Concat(w.sure[remade], w.some(w.free[remade], 50))
	w.did = append(w.did, fmt.Sprintf("a source of %s: it imports %q", remade, w.imports[remade]))
	return true
}

// inAnyCase reports whether the packages that act start in one order whatever
// the generated packages import of what they may.
func (w *workspace) inAnyCase() bool {
	really, order := w.imports, w.started()
	defer func() { w.imports = really }()
	same := func(more func(dir string) []string) bool {
		w.imports = maps.Clone(really)
		for dir, sure := range w.sure {
			w.imports[dir] = slices.Concat(sure, more(dir))
		}
		return slices.Equal(w.started(), order)
	}
	if !same(func(string) []string { return nil }) || !same(func(dir string) []string { return w.free[dir] }) {
		return false
	}
	for of, free := range w.free {
		for _, p := range free {
			if !same(func(dir string) []string { return map[bool][]string{true: {p}}[dir == of] }) {
				return false
			}
		}
	}
	return true
}

// mutate has a package that the binary linked gain an import of another that it
// may not have linked, or lose one, or gain or lose a value that is made at start.
// Generated code changes with its source alone (remake).
func (w *workspace) mutate() {
	if w.chance(25) && w.remake() {
		return
	}
	linked := w.graph().links("main")
	var held []int
	for i, dir := range w.dirs {
		if linked[mp+dir] && !generatedDir(dir) {
			held = append(held, i)
		}
	}
	if len(held) == 0 {
		return
	}
	at := held[w.rnd.IntN(len(held))]
	dir := w.dirs[at]
	switch pick := w.rnd.IntN(5); {
	case pick < 2:
		var may []string
		for _, below := range w.dirs[:at] {
			may = append(may, mp+below)
		}
		may = append(may, "errors", "strings", "html", "archive/tar", "example.org/a", "example.org/z")
		may = slices.DeleteFunc(may, func(p string) bool { return !linked[p] && w.chance(50) || slices.Contains(w.imports[dir], p) })
		if len(may) > 0 {
			gained := may[w.rnd.IntN(len(may))]
			w.imports[dir] = append(slices.Clone(w.imports[dir]), gained)
			w.did = append(w.did, dir+" imports "+gained)
		}
	case pick < 4:
		if n := len(w.imports[dir]); n > 0 {
			lost := w.imports[dir][w.rnd.IntN(n)]
			w.imports[dir] = slices.DeleteFunc(slices.Clone(w.imports[dir]), func(p string) bool { return p == lost })
			w.did = append(w.did, dir+" no longer imports "+lost)
		}
	default:
		w.made[dir] = !w.made[dir]
		w.did = append(w.did, dir+" makes a value or ceases to")
	}
}

// landedToolchain is a toolchain that reads the change's base too.
type landedToolchain struct {
	toolchain
	base map[string]string
}

func (s landedToolchain) Base(file string) []byte { return content(s.base, file) }

// An import that landed after the map's commit is the landing's: the change
// that leaves it reaches no test by it, and the change that takes it back, or
// brings back one that a landing took, moves the packages again.
func TestAnImportThatLandedMovesThePackagesOfTheChangeThatTakesItBackAlone(t *testing.T) {
	t.Parallel()
	const (
		reason = "its binary links the package libs/a, "
		order  = ": the packages may start in another order: libs/a starts "
		acts   = " than libs/b now, and libs/a/a.go has an init function, and libs/b/b.go has an init function"
	)
	without := "package a\n\nfunc One() int { return 1 }\n"
	with := "package a\n\nimport _ \"example.com/repo/libs/b\"\n\nfunc One() int { return 1 }\n"
	edited := strings.NewReplacer("return 1", "return 2")
	for _, c := range []struct {
		// old, base and updated are libs/a/more.go as the map's commit has it,
		// as the landing left it, and as the change does.
		name, old, base, updated string
		// apart are files that the change brings beside it.
		apart map[string]string
		why   string
	}{
		{name: "the change leaves the import that landed", old: without, base: with, updated: edited.Replace(with)},
		{name: "the change leaves the file", old: without, base: with, updated: with, apart: map[string]string{"libs/a/new.go": "package a\n\nfunc Two() int { return 2 }\n"}},
		{name: "the change takes the import back", old: without, base: with, updated: edited.Replace(without), why: reason + "whose file libs/a/more.go no longer imports " + mp + "libs/b" + order + "earlier" + acts},
		{name: "the change takes the file back", old: without, base: with, updated: without, why: reason + "whose file libs/a/more.go no longer imports " + mp + "libs/b" + order + "earlier" + acts},
		{name: "the change brings back the import that a landing took", old: with, base: without, updated: edited.Replace(with), why: reason + "which imports " + mp + "libs/b, a package that the binary links already, for the first time in libs/a/more.go" + order + "later" + acts},
		{name: "the change leaves the file without it", old: with, base: without, updated: edited.Replace(without)},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var trees [3]map[string]string
			for i, text := range []string{c.old, c.base, c.updated} {
				trees[i] = notingTree(map[string]string{"libs/a/more.go": text})
			}
			maps.Copy(trees[2], c.apart)
			in := notingInput(t, trees[0], trees[2])
			in.Source = landedToolchain{in.Source.(toolchain), trees[1]}
			in.Changes, in.Since = differing(trees[1], trees[2], trees[0]), differing(trees[0], trees[1], trees[0])
			plan := besideNew(t, in)
			if reasons := allOf(plan, "e2e/a TestOrder"); c.why == "" && len(plan.Picks) != 0 || c.why != "" && !slices.Contains(reasons, c.why) {
				t.Errorf("picked %v (%q), want e2e/a TestOrder for %q", pickedIDs(plan), reasons, c.why)
			}
		})
	}
}

// A map that lists nothing of what a binary links is asked by what its packages
// import; and one of before a landing that may have moved the versions of modules
// cannot say what waits for the importer. What a landing had a package import the
// tree says.
func TestAnImportBetweenLinkedPackagesIsJudgedByWhatTheMapSays(t *testing.T) {
	t.Parallel()
	quiet := map[string]string{"libs/a/a.go": "package a\n"}
	gains := map[string]string{"libs/a/a.go": "package a\n\nimport _ \"example.com/repo/libs/b\"\n"}
	uses := map[string]string{"e2e/a/a.go": "package a\n\nimport (\n\t_ \"example.com/repo/libs/a\"\n\t_ \"example.com/repo/libs/b\"\n\t_ \"example.com/repo/libs/user\"\n)\n"}
	const user = "package user\n\nimport _ \"example.com/repo/libs/a\"\n"
	for _, c := range []struct {
		name string
		user string
		// unlisted strips the lists from the map; lands is a file that a landing wrote,
		// and brings what it says.
		unlisted      bool
		lands, brings string
		why           string
	}{
		{name: "nothing that waits for the importer acts", user: user},
		{name: "a package that waits for both acts, after both in any case", user: user + "\nfunc init() { println() }\n"},
		{name: "nothing acts, by a map without lists", user: user, unlisted: true},
		{name: "a package that waits for it acts, by a map without lists", user: user + "\nfunc init() { println() }\n", unlisted: true, why: "libs/user starts later, and libs/user/u.go has an init function"},
		{name: "a landing brought a package", user: user, lands: "libs/user/more.go", brings: "package user\n\nimport _ \"example.com/repo/libs/apart\"\n"},
		{name: "a landing changed the versions of modules", user: user, lands: "e2e/go.mod", brings: "module example.com/repo/e2e\n", why: "the map does not say what the test binary of e2e/a links since a landing after the map's commit changed e2e/go.mod"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := notingTree(quiet, uses, map[string]string{"libs/user/u.go": c.user, "libs/user/more.go": "package user\n"})
			updated := treeWith(old, gains)
			if c.lands != "" {
				updated[c.lands] = c.brings
			}
			in := notingInput(t, old, updated)
			if c.lands != "" {
				landed := func(change testimpact.Change) bool { return change.Path == c.lands }
				in.Since = slices.DeleteFunc(slices.Clone(in.Changes), func(change testimpact.Change) bool { return !landed(change) })
				in.Changes = slices.DeleteFunc(in.Changes, landed)
			}
			if c.unlisted {
				in.Map.Paths, in.Map.Linked = nil, nil
			}
			plan := besideNew(t, in)
			want := "its binary links the package libs/a, which imports " + mp + "libs/b, a package that the binary links already, for the first time in libs/a/a.go: the packages may start in another order: " + c.why
			if reasons := allOf(plan, "e2e/a TestOrder"); c.why == "" && len(plan.Picks) != 0 || c.why != "" && !slices.Contains(reasons, want) {
				t.Errorf("picked %v (%q), want e2e/a TestOrder for %q", pickedIDs(plan), reasons, want)
			}
		})
	}
}

// A test that asks the go command what a package or its test files import opens
// the package's directory alone. It runs for each import that came to a file of
// the package or went from one, a test file's among them.
func TestATestThatOpenedAPackagesDirectoryRunsForEachImportThatCameOrWent(t *testing.T) {
	t.Parallel()
	const (
		file, tests = "libs/apart/one.go", "libs/apart/one_test.go"
		bare        = "package apart\n\nfunc One() int { return 1 }\n"
		imports     = "package apart\n\nimport _ \"example.com/repo/libs/log\"\n\nfunc One() int { return 1 }\n"
	)
	for _, c := range []struct{ name, file, was, is, why string }{
		{"a file gains one", file, bare, imports, "whose file " + file + " imports " + mp + "libs/log, which it did not"},
		{"a file loses one", file, imports, bare, "whose file " + file + " no longer imports " + mp + "libs/log"},
		{"a test file gains one", tests, bare, imports, "whose file " + tests + " imports " + mp + "libs/log, which it did not"},
		{"a test file loses one", tests, imports, bare, "whose file " + tests + " no longer imports " + mp + "libs/log"},
		{"a file keeps its own", file, imports, strings.Replace(imports, "return 1", "return 2", 1), ""},
		{"a test file keeps its own", tests, imports, strings.Replace(imports, "return 1", "return 2", 1), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := notingTree(map[string]string{file: bare, tests: bare, c.file: c.was})
			in := notingInput(t, old, treeWith(old, map[string]string{c.file: c.is}))
			graph := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{passedTest("e2e/a", "TestGraph", 10, nil, "libs/apart/"), passedTest("e2e/b", "TestLog", 10, nil)}, importersIn(old))
			graph.SetLinked(map[string][]string{"e2e/a": {"os/exec"}, "e2e/b": {mp + "libs/log"}})
			in.Map, in.Tests = graph, testsOf(graph)
			plan := besideNew(t, in)
			reasons := allOf(plan, "e2e/a TestGraph")
			if c.why == "" && len(plan.Picks) != 0 || c.why != "" && !slices.Equal(reasons, []string{"opened the directory libs/apart/, " + c.why}) {
				t.Errorf("picked %v (%q), want e2e/a TestGraph for %q", pickedIDs(plan), reasons, c.why)
			}
		})
	}
}
