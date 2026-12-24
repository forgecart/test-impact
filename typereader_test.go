// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The binaries of the map may have been built otherwise than the config says:
// with a tag of the environment, for another system, or with cgo. A file that
// such a build alone holds is read where the map holds a function or a test
// of it, and counts beside those of the plain build that declare the same.
func TestAFieldReachesWhoReadsAValueWholeInABuildThatTheConfigDoesNotName(t *testing.T) {
	t.Parallel()
	const box = "import \"example.com/repo/libs/box\"\n"
	const plain, special = "//go:build !special\n\n", "//go:build special\n\n"
	const whole = "\nfunc text(b box.Box) string { return fmt.Sprint(b) }\n"
	const others = "func TestNames(t *testing.T) { _ = box.Box{} }\n\nfunc TestUses(t *testing.T) { _ = box.Box{} }\n\nfunc TestOther(t *testing.T) {}\n"
	const in = "package see\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/repo/libs/box\"\n\t\"example.com/repo/libs/make\"\n)\n\nvar _ box.Lid\n\n"
	cases := []struct {
		name string
		more map[string]string
		// left is a file of which no binary of the map held a function.
		left, want string
	}{
		{"a tag", map[string]string{"libs/see/text.go": special + "package see\n\nimport \"fmt\"\n" + box + whole}, "", "TestSee"},
		{"a tag, of a file that no binary held", map[string]string{"libs/see/text.go": special + "package see\n\nimport \"fmt\"\n" + box + whole}, "libs/see/text.go", "TestNames"},
		{"another system", map[string]string{"libs/see/text_plan9.go": "package see\n\nimport \"fmt\"\n" + box + whole}, "", "TestSee"},
		{"another system and machine", map[string]string{"libs/see/text_windows_arm.go": "package see\n\nimport \"fmt\"\n" + box + whole}, "", "TestSee"},
		{"cgo", map[string]string{"libs/see/text.go": "package see\n\nimport \"C\"\n\nimport \"fmt\"\n" + box + whole}, "", "TestSee"},
		{"code of C", map[string]string{"libs/see/text.go": "package see\n\n// int text(void *b);\nimport \"C\"\n\n" + box + "\nfunc text(b box.Box) int { return int(C.text(b)) }\n"}, "", "TestSee"},
		{"a function that the plain build declares too", map[string]string{
			"libs/see/plain.go": plain + "package see\n\n" + box + "\nfunc text(b box.Box) string { return b.Name }\n",
			"libs/see/text.go":  special + "package see\n\nimport \"fmt\"\n" + box + whole,
		}, "", "TestSee"},
		{"a function that two builds beside the plain one declare", map[string]string{
			"libs/see/text_plan9.go":   "package see\n\n" + box + "\nfunc text(b box.Box) string { return b.Name }\n",
			"libs/see/text_windows.go": "package see\n\nimport \"fmt\"\n" + box + whole,
		}, "", "TestSee"},
		{"a type that the plain build declares too", map[string]string{
			"libs/see/plain.go": plain + "package see\n\ntype held struct{ n int }\n",
			"libs/see/held.go":  special + "package see\n\n" + box + "\ntype held struct{ box box.Box }\n",
			"libs/see/text.go":  "package see\n\nimport \"fmt\"\n\nfunc text(h held) string { return fmt.Sprint(h) }\n",
		}, "", "TestSee"},
		{"a generic type that the plain build declares too", map[string]string{
			"libs/see/plain.go": plain + "package see\n\ntype held[E any] struct{ n E }\n\nfunc (h held[E]) text() string { return \"\" }\n",
			"libs/see/held.go":  special + "package see\n\nimport \"fmt\"\n\ntype held[E any] struct{ e E }\n\nfunc (h held[E]) text() string { return fmt.Sprint(h.e) }\n",
			"libs/see/text.go":  "package see\n\n" + box + "\nfunc make() string { return held[box.Box]{}.text() }\n",
		}, "", "TestSee"},
		{"a function of a package that is imported, with another result", map[string]string{
			"libs/make/plain.go":   plain + "package make\n\nfunc Make() string { return \"b\" }\n",
			"libs/make/special.go": special + "package make\n\n" + box + "\nfunc Make() box.Box { return box.Box{} }\n",
			"libs/see/text.go":     "package see\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/repo/libs/make\"\n)\n\nfunc text() string { return fmt.Sprint(make.Make()) }\n",
		}, "", "TestSee"},
		{"a function that another build alone declares, of a package that is imported", map[string]string{
			"libs/make/plain.go":   "package make\n",
			"libs/make/special.go": special + "package make\n\n" + box + "\nfunc Make() box.Box { return box.Box{} }\n",
			"libs/see/text.go":     special + "package see\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/repo/libs/make\"\n)\n\nfunc text() string { return fmt.Sprint(make.Make()) }\n",
		}, "", "TestSee"},
		{"a type of a package that another one hands on", map[string]string{
			"libs/make/plain.go":   plain + "package make\n\ntype Held struct{ N int }\n",
			"libs/make/special.go": special + "package make\n\n" + box + "\ntype Held struct{ Box box.Box }\n",
			"libs/hand/hand.go":    "package hand\n\nimport \"example.com/repo/libs/make\"\n\nfunc New() make.Held { return make.Held{} }\n",
			"libs/see/text.go":     "package see\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/repo/libs/hand\"\n)\n\nfunc text() string { return fmt.Sprint(hand.New()) }\n",
		}, "", "TestSee"},
		{"an interface type of a package that is imported", map[string]string{
			"libs/make/plain.go":   plain + "package make\n\ntype Seen interface{ Label() string }\n\nfunc Show(s Seen) string { return s.Label() }\n",
			"libs/make/special.go": special + "package make\n\nimport \"fmt\"\n\ntype Seen interface{ Label() string }\n\nfunc Show(s Seen) string { return fmt.Sprint(s) }\n",
			"libs/see/text.go":     in + "func text(b box.Box) string { return fmt.Sprint(1) + make.Show(b) }\n",
		}, "", "TestSee"},
		{"a generic function of a package that is imported", map[string]string{
			"libs/make/plain.go":   plain + "package make\n\nfunc Show[E any](e E) string { return \"\" }\n",
			"libs/make/special.go": special + "package make\n\nimport \"fmt\"\n\nfunc Show[E any](e E) string { return fmt.Sprint(e) }\n",
			"libs/see/text.go":     in + "func text(b box.Box) string { return fmt.Sprint(1) + make.Show(b) }\n",
		}, "", "TestSee"},
		{"a type that is not exported, of which a function returns one", map[string]string{
			"libs/make/make.go":    "package make\n\nfunc New() held { return held{} }\n",
			"libs/make/plain.go":   plain + "package make\n\ntype held struct{ Of string }\n",
			"libs/make/special.go": special + "package make\n\n" + box + "\ntype held struct{ Of box.Box }\n",
			"libs/see/text.go":     in + "func text() string { return fmt.Sprint(make.New().Of) }\n",
		}, "", "TestSee"},
		{"a method of a type of a package that is imported, with another result", map[string]string{
			"libs/make/make.go":    "package make\n\ntype Held struct{}\n",
			"libs/make/plain.go":   plain + "package make\n\nfunc (Held) Of() string { return \"\" }\n",
			"libs/make/special.go": special + "package make\n\n" + box + "\nfunc (Held) Of() box.Box { return box.Box{} }\n",
			"libs/see/text.go":     in + "func text() string { return fmt.Sprint(make.Held{}.Of()) }\n",
		}, "", "TestSee"},
		{"a function that a file of another tag declares", map[string]string{
			"libs/see/crate.go": special + "package see\n\n" + box + "\nfunc crate() box.Box { return box.Box{} }\n",
			"libs/see/text.go":  "//go:build special && more\n\npackage see\n\nimport \"fmt\"\n\nfunc text() string { return fmt.Sprint(crate()) }\n",
		}, "", "TestSee"},
		{"a type that a file of another system declares too", map[string]string{
			"libs/see/held.go":       "//go:build !plan9\n\npackage see\n\ntype held struct{ n int }\n",
			"libs/see/held_plan9.go": "package see\n\n" + box + "\ntype held struct{ box box.Box }\n",
			"libs/see/text.go":       "package see\n\nimport \"fmt\"\n\nfunc text(h held) string { return fmt.Sprint(h) }\n",
		}, "", "TestSee"},
		{"a type that a file with cgo declares too", map[string]string{
			"libs/see/held.go":     "//go:build !cgo\n\npackage see\n\ntype held struct{ n int }\n",
			"libs/see/held_cgo.go": "package see\n\nimport \"C\"\n\n" + box + "\ntype held struct{ box box.Box }\n",
			"libs/see/text.go":     "package see\n\nimport \"fmt\"\n\nfunc text(h held) string { return fmt.Sprint(h) }\n",
		}, "", "TestSee"},
		{"a type of a file whose function does nothing", map[string]string{
			"libs/see/plain.go": plain + "package see\n\ntype held struct{ n int }\n",
			"libs/see/held.go":  special + "package see\n\n" + box + "\ntype held struct{ box box.Box }\n\nfunc (held) hook() {}\n",
			"libs/see/text.go":  "package see\n\nimport \"fmt\"\n\nfunc text(h held) string { return fmt.Sprint(h) }\n",
		}, "libs/see/held.go", "TestSee"},
		{"a test file", map[string]string{
			"e2e/x/x_test.go": withImports("x", others),
			"e2e/x/y_test.go": special + withImports("x", "func TestSee(t *testing.T) { _ = fmt.Sprint(box.Box{}) }\n"),
		}, "", "TestSee"},
		{"a test file whose second test alone the map holds", map[string]string{
			"e2e/x/x_test.go": withImports("x", others),
			"e2e/x/y_test.go": special + withImports("x", "func TestNew(t *testing.T) {}\n\nfunc TestSee(t *testing.T) { _ = fmt.Sprint(box.Box{}) }\n"),
		}, "", "TestSee"},
		{"a test file with helpers alone", map[string]string{
			"e2e/x/x_test.go":     withImports("x", others+"\nfunc TestSee(t *testing.T) { _ = text(box.Box{}) }\n"),
			"e2e/x/plain_test.go": plain + withImports("x", "func text(b box.Box) string { return b.Name }\n"),
			"e2e/x/text_test.go":  special + withImports("x", whole),
		}, "", "TestSee"},
		{"a test file with helpers alone, of a tag that no binary was built with", map[string]string{
			"e2e/x/x_test.go":    withImports("x", others),
			"e2e/x/perf_test.go": special + withImports("x", "const around = 1\n\nvar whole = fmt.Sprint(box.Box{})\n\nfunc TestPerf(t *testing.T) {}\n"),
			"e2e/x/text_test.go": special + withImports("x", "func text(b box.Box) string { return fmt.Sprint(b, around) }\n"),
		}, "", "TestNames"},
		{"a test file with a suite alone", map[string]string{
			"e2e/x/x_test.go":     withImports("x", others+"\nfunc TestSee(t *testing.T) { suite{}.TestText() }\n"),
			"e2e/x/suite_test.go": special + withImports("x", "type suite struct{}\n\nfunc (suite) TestText() string { return fmt.Sprint(box.Box{}) }\n"),
		}, "", "TestSee"},
		{"a function of the test files that the external test package calls, with another result", map[string]string{
			"e2e/x/x_test.go":       withImports("x", others),
			"e2e/x/plain_test.go":   plain + "package x\n\nfunc Of() string { return \"\" }\n",
			"e2e/x/special_test.go": special + "package x\n\n" + box + "\nfunc Of() box.Box { return box.Box{} }\n",
			"e2e/x/see_test.go":     "package x_test\n\nimport (\n\t\"fmt\"\n\t\"testing\"\n\n\t\"example.com/repo/e2e/x\"\n)\n\nfunc TestSee(t *testing.T) { _ = fmt.Sprint(x.Of()) }\n",
		}, "", "TestSee"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := wholeInput(t, "func See(b box.Box) string { return b.Name }\n", c.more)
			if c.left != "" {
				in.Map = withoutFunctions(in.Map, c.left)
			}
			for pkg, imports := range map[string][]string{"libs/make": {"libs/box"}, "libs/hand": {"libs/make"}} {
				if in.Source.GoFiles(pkg) != nil {
					in.Map.Packages[pkg] = testimpact.Package{Imports: imports}
					in.Map.Packages["libs/see"] = testimpact.Package{Imports: append(in.Map.Packages["libs/see"].Imports, pkg)}
				}
			}
			in.Map.Packages["e2e/x"] = testimpact.Package{Imports: []string{"libs/box", "libs/see"}}
			if got, plan := wholePicks(t, in); !slices.Equal(got, []string{c.want}) {
				t.Errorf("picked %q, want %s alone; the plan says %q", got, c.want, plan.Notes)
			}
		})
	}
}

// withoutFunctions is a map whose binaries held no function of a file.
func withoutFunctions(m *testimpact.Map, file string) *testimpact.Map {
	of := func(key string) bool { return strings.HasPrefix(key, file+"#") }
	var tests []testimpact.Recorded
	for _, one := range m.Tests {
		rec := testimpact.Recorded{Test: testimpact.Test{Package: one.Package, Name: one.Name, Passed: true, Millis: one.Millis}}
		for _, at := range one.Executed {
			if !of(m.Funcs[at]) {
				rec.Funcs = append(rec.Funcs, m.Funcs[at])
			}
		}
		tests = append(tests, rec)
	}
	return testimpact.Build("c0", "e2e", slices.DeleteFunc(slices.Clone(m.Funcs), of), tests, m.Packages)
}

// A tree that does not compile, for a type holds itself, packages import each
// other or a name stands for two things, still gets a plan.
func TestAFieldOfATreeThatDoesNotCompileGetsAPlan(t *testing.T) {
	t.Parallel()
	for name, more := range map[string]map[string]string{
		"a type that holds itself": {"libs/see/more.go": withImports("see", "type loop struct{ loop; box box.Box }\n\ntype ring [2]ring\n\ntype a struct{ b }\n\ntype b struct{ a }\n\ntype c[E any] struct{ d *c[c[E]] }\n\ntype i interface{ i }\n\nfunc text(l loop, r ring, a a, c c[a], i i) string { l.Size = nil; m := map[a]int{a: 1}; return fmt.Sprint(l, r, a == a, c, i, m) }\n")},
		"packages that import each other": {
			"libs/a/a.go":      "package a\n\nimport \"example.com/repo/libs/b\"\n\ntype A struct{ B b.B }\n",
			"libs/b/b.go":      "package b\n\nimport \"example.com/repo/libs/a\"\n\ntype B struct{ A a.A }\n",
			"libs/see/more.go": "package see\n\nimport \"example.com/repo/libs/a\"\n\nfunc text(a a.A) any { return a }\n",
		},
		"a name for two things":    {"libs/see/more.go": withImports("see", "type held struct{ box box.Box }\n\nfunc held() {}\n\nvar held any = held{}\n\nfunc (h held) held() any { return h }\n\nfunc See() {}\n")},
		"code that no build takes": {"libs/see/more.go": withImports("see", "func (box.Box) Extra() {}\n\nfunc (x none) y() {}\n\nfunc text[E box.Box | ~[]E | interface{ Size() E }](e E) any { goto end; append(); _ = unsafe.Offsetof(); delete(); switch e := any(e).(type) { case E, int, box.None: return e }; var f func(E) = text; f(e...); return append(1, box.Box{}...)[box.Box{}] }\n\nvar _, _ = any(box.Box{}).(box.Box), box.Box.(any)\n\nvar x = [...]box.Box{-1: {1, 2, 3}, \"a\": {Lid: nil}}[x]\n\ntype t = u\n\ntype u = t\n")},
	} {
		in := wholeInput(t, "", more)
		for _, pkg := range []string{"a", "b"} {
			in.Map.Packages["libs/"+pkg] = testimpact.Package{Imports: []string{map[string]string{"a": "libs/b", "b": "libs/a"}[pkg]}}
		}
		in.Map.Packages["libs/see"] = testimpact.Package{Imports: []string{"libs/a", "libs/box", "libs/show"}}
		if got, plan := wholePicks(t, in); !slices.Contains(got, "TestNames") && !slices.Contains(got, "TestSee") {
			t.Errorf("%s: picked %q; the plan says %q", name, got, plan.Notes)
		}
	}
}

// What the source says of one change holds for the binaries that link its
// package. A plan for two changes says of each what a plan for it alone says,
// though the other one's binaries hold code that gives on what these keep.
func TestAFieldIsToldOfByTheBinariesThatHoldItsType(t *testing.T) {
	t.Parallel()
	in := wholeInput(t, "func See(b box.Box) string { return show.Label(b) + show.Print(1) }\n", map[string]string{
		"libs/far/far.go":   withImports("far", "type Far struct{ Name string }\n\nfunc Names(f Far) string { return f.Name }\n"),
		"libs/cast/cast.go": withImports("cast", "func Cast(l show.Labeled) string { return show.Print(l) }\n"),
		"e2e/z/z_test.go":   withImports("z", "import \"example.com/repo/libs/far\"\n\nfunc TestFar(t *testing.T) { _ = far.Names(far.Far{}) }\n"),
	}, "Whole", "Text", "Count", "Pair.Text", "Pair.First", "Cast")
	in.Map.Packages["libs/far"] = testimpact.Package{}
	in.Map.Packages["libs/cast"] = testimpact.Package{Imports: []string{"libs/show"}}
	in.Map.Packages["e2e/z"] = testimpact.Package{Imports: []string{"libs/cast", "libs/far"}}
	in.Map.Tests = append(in.Map.Tests, testimpact.Test{Package: "e2e/z", Name: "TestFar", Passed: true, Executed: []int{slices.Index(in.Map.Funcs, "libs/far/far.go#Names")}})
	in.Tests["e2e/z"] = []string{"TestFar"}
	tree := in.Source.(source)
	tree.updated["libs/far/far.go"] = strings.Replace(tree.old["libs/far/far.go"], "Name string }", "Name string; Size int }", 1)
	for name, c := range map[string]struct{ changes, want []string }{
		"one":           {[]string{"libs/box/box.go"}, []string{"TestNames"}},
		"both":          {[]string{"libs/box/box.go", "libs/far/far.go"}, []string{"TestNames", "TestFar"}},
		"both, turned":  {[]string{"libs/far/far.go", "libs/box/box.go"}, []string{"TestNames", "TestFar"}},
		"the other one": {[]string{"libs/far/far.go"}, []string{"TestFar"}},
	} {
		in.Changes = nil
		for _, file := range c.changes {
			in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: 'M'})
		}
		if got, plan := wholePicks(t, in); !slices.Equal(got, c.want) {
			t.Errorf("%s: picked %q, want %q; the plan says %q", name, got, c.want, plan.Notes)
		}
	}
}
