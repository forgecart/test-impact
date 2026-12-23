// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are what the importing package itself does at
// start when an import of it comes or is swapped: its own initialisers and
// init functions run in every binary that links it, whether their text
// changed or not, and its own values give it a place in the order the
// packages start in.

// treeWith returns a tree with the files of each set added in turn; one with
// no body goes.
func treeWith(tree map[string]string, sets ...map[string]string) map[string]string {
	out := maps.Clone(tree)
	for _, files := range sets {
		maps.Copy(out, files)
	}
	maps.DeleteFunc(out, func(_, body string) bool { return body == "" })
	return out
}

// changesBetween are the files in which two trees differ, by path.
func changesBetween(old, updated map[string]string) []testimpact.Change {
	var changes []testimpact.Change
	for _, file := range slices.Sorted(maps.Keys(treeWith(old, updated))) {
		was, had := old[file]
		is, has := updated[file]
		switch {
		case !had:
			changes = append(changes, testimpact.Change{Path: file, Status: 'A'})
		case !has:
			changes = append(changes, testimpact.Change{Path: file, Status: 'D'})
		case was != is:
			changes = append(changes, testimpact.Change{Path: file, Status: 'M'})
		}
	}
	return changes
}

// probesOfBoth is the cheapest test of each binary of startupMap.
var probesOfBoth = []string{"e2e/a TestB", "e2e/b TestC"}

// The errors of libs/i move from the package libs/old/errs to libs/errs,
// and var errGone = errs.New("gone") keeps its text. The process makes the
// variable by the new package's function, so it is judged as one whose text
// changed is: by what both versions do at start, whether the binaries link
// the new package already or not. A dependency keeps the old package linked,
// so no import of libs/i goes for good, and both import nothing that libs/i
// does not wait for: no other rule keeps the tests.
func TestAnInitialiserThatKeepsItsTextIsJudgedUnderTheImportThatWasSwapped(t *testing.T) {
	t.Parallel()
	const (
		makes   = "package errs\n\nimport _ \"errors\"\n\ntype Error string\n\nfunc New(code string) Error { return Error(code) }\n"
		notes   = "package errs\n\nimport _ \"errors\"\n\ntype Error string\n\nvar codes []string\n\nfunc New(code string) Error {\n\tcodes = append(codes, code)\n\treturn Error(code)\n}\n"
		matches = "package errs\n\nimport \"regexp\"\n\nfunc New(string) *regexp.Regexp { return regexp.MustCompile(\"^a$\") }\n"
		gone    = "package i\n\nimport \"example.com/repo/libs/old/errs\"\n\nvar errGone = errs.New(\"gone\")\n"
		reason  = "its binary links the package libs/i, and the initialiser of errGone in libs/i/e.go changed, is new, or stands under an import that did"
	)
	cases := []struct {
		name     string
		old, new string
		// file is libs/i/e.go under the old import.
		file string
		want []string
		why  string
	}{
		{name: "the new function notes the code", old: makes, new: notes, want: every, why: reason + ", and the initialiser of errGone is not pure: it calls errs.New, which is not known to act on its arguments alone"},
		{name: "the old function noted it", old: notes, new: makes, want: every, why: reason + ", and the old initialiser of errGone is not pure: it calls errs.New, which is not known to act on its arguments alone"},
		{name: "a function that may fail, alike in every test", old: makes, new: matches, want: probesOfBoth, why: reason + ": it is pure, so it registers nothing and acts alike in every test of the binary, where it may still fail at start: the cheapest test of its binary"},
		{name: "both functions only make the value", old: makes, new: strings.Replace(makes, "Error(code)", "Error(\"shop \" + code)", 1)},
		{name: "a variable without a name", old: makes, new: notes, file: strings.Replace(gone, "errGone", "_", 1), want: every, why: strings.ReplaceAll(reason, "errGone", "_") + ", and the initialiser of _ is not pure: it calls errs.New, which is not known to act on its arguments alone"},
		{
			name: "a variable whose text changed beside it", old: makes, new: notes, file: gone + "\nvar one = 1\n",
			want: every, why: strings.Replace(reason, "errGone in", "errGone, one in", 1) + ", and the initialiser of errGone is not pure: it calls errs.New, which is not known to act on its arguments alone",
		},
	}
	for _, c := range cases {
		for _, linked := range []bool{false, true} {
			name := c.name + ", linked for the first time"
			links := append(slices.Clone(startupLinked), "errors", "regexp", mp+"libs/old/errs")
			if linked {
				name, links = c.name+", linked already", append(links, mp+"libs/errs")
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				file := c.file
				if file == "" {
					file = gone
				}
				old := treeWith(startupTree(), map[string]string{
					"libs/old/errs/errs.go": c.old, "libs/i/e.go": file,
					"libs/i/d.go": "package i\n\nimport (\n\t_ \"regexp\"\n\n\t_ \"example.com/repo/libs/old/errs\"\n)\n",
				})
				if linked {
					old["libs/errs/errs.go"] = c.new
				}
				updated := treeWith(old, map[string]string{"libs/errs/errs.go": c.new, "libs/i/e.go": strings.Replace(strings.Replace(file, "libs/old/errs", "libs/errs", 1), "one = 1", "one = 2", 1)})
				got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, links, changesBetween(old, updated))
				if !slices.Equal(got, c.want) {
					t.Fatalf("picked %q (%q), want %q", got, reasonsOf(plan), c.want)
				}
				if len(got) > 0 && !slices.Contains(allOf(plan, "e2e/b TestC"), c.why) {
					t.Errorf("TestC's reasons %q, want %q among them", allOf(plan, "e2e/b TestC"), c.why)
				}
				// A recording that carries the others needs every test that
				// executes the new function at start, whatever it does.
				carried := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: startupMap(links),
					Tests: map[string][]string{"e2e/a": {"TestA", "TestB"}, "e2e/b": {"TestC"}}, Source: source{old: old, updated: updated}, Changes: changesBetween(old, updated), Carries: true})
				if got := pickedIDs(carried); len(got) != len(every) {
					t.Errorf("a recording picks %v, want %q", got, every)
				}
			})
		}
	}
}

// A function literal that a package-level variable holds is executed under
// no function's name: the recording gives it the file's. One that names a
// swapped import reaches the tests that executed one of the file.
func TestAFunctionOfAVariableIsReachedByTheImportItStandsUnder(t *testing.T) {
	t.Parallel()
	const file = "package i\n\nimport \"example.com/repo/libs/old/names\"\n\nvar _ = struct{ of func() string }{func() string { return names.Of(\"worker\") }}\n"
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
		passedTest("e2e/a", "TestA", 30, []string{testimpact.FuncKey("libs/i/w.go", testimpact.VarsFunc)}),
		passedTest("e2e/a", "TestB", 20, []string{"libs/i/i.go#I"}),
	}, nil)
	links := append(slices.Clone(startupLinked), mp+"libs/names", mp+"libs/old/names")
	m.SetLinked(map[string][]string{"e2e/a": links})
	old := treeWith(startupTree(), map[string]string{
		"libs/names/names.go": "package names\n\nfunc Of(kind string) string { return kind }\n", "libs/old/names/names.go": "package names\n\nfunc Of(kind string) string { return \"shop \" + kind }\n", "libs/i/w.go": file,
	})
	updated := treeWith(old, map[string]string{"libs/i/w.go": strings.Replace(file, "libs/old/names", "libs/names", 1)})
	got, reasons := picksOf(t, selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: testsOf(m), Source: source{old: old, updated: updated}, Changes: changesBetween(old, updated)}))
	if want := []string{"e2e/a TestA"}; !slices.Equal(got, want) {
		t.Errorf("picked %q for %q, want %q: it executed the function that names the swapped import", got, reasons, want)
	}
}

// A blank import that goes takes what its package did at start along, which
// an initialiser of the file may stand on: the file counts as changed whole,
// its variables with it.
func TestAnInitialiserBesideABlankImportThatWentIsJudgedAnew(t *testing.T) {
	t.Parallel()
	const file = "package i\n\nimport (\n\t\"example.com/repo/libs/r\"\n\t_ \"example.com/repo/libs/driver\"\n)\n\nvar shop = r.Open(\"shop\")\n"
	old := treeWith(startupTree(), map[string]string{
		"libs/r/r.go":           "package r\n\nvar names = map[string]bool{}\n\nfunc Add(name string) { names[name] = true }\n\nfunc Open(name string) bool {\n\tif !names[name] {\n\t\tpanic(name)\n\t}\n\treturn true\n}\n",
		"libs/driver/driver.go": "package driver\n\nimport \"example.com/repo/libs/r\"\n\nfunc init() { r.Add(\"shop\") }\n", "libs/i/o.go": file,
	})
	updated := treeWith(old, map[string]string{"libs/i/o.go": strings.Replace(file, "\t_ \"example.com/repo/libs/driver\"\n", "", 1)})
	got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, append(slices.Clone(startupLinked), mp+"libs/driver", mp+"libs/r"), changesBetween(old, updated))
	if !slices.Equal(got, every) {
		t.Errorf("picked %q (%q), want %q", got, reasonsOf(plan), every)
	}
}

// Go lets no file import a package under a name its own package declares. So
// an import that takes such a name came with the end of the declaration, in
// this file or another, and code that kept its text (limits.Max, a
// variable's field once) reads the import now: a function, an initialiser,
// an init function alike.
func TestAnImportThatTakesANameOfThePackageChangesTheFileThatHeldIt(t *testing.T) {
	t.Parallel()
	const (
		variable = "var limits = struct{ Max, Min int }{4, 1}\n"
		fits     = "\nfunc Fits(n int) bool { return n <= limits.Max }\n"
		readers  = "executed libs/i/fit.go Fits, which changed"
		bare     = "package limits\n\nconst (\n\tMax = 2\n\tMin = 1\n)\n\nfunc Of() int { return Max }\n"
	)
	cases := []struct {
		name string
		// fit is what follows the package clause and the import in
		// libs/i/fit.go, in both versions; variable is the declaration that
		// goes with it, from the file named.
		fit, variable, file string
		want                []string
		reason              string
	}{
		{name: "a function reads the variable of another file", fit: fits, variable: variable, file: "libs/i/x.go", want: []string{"e2e/a TestA"}, reason: readers},
		{name: "a function reads the variable of its file", fit: fits, variable: variable, file: "libs/i/fit.go", want: []string{"e2e/a TestA"}, reason: readers},
		{
			name: "an initialiser calls a field of the variable", fit: "\nvar most = limits.Of()\n",
			variable: "var limits = struct{ Of func() int }{func() int {\n\tprintln()\n\treturn 4\n}}\n", file: "libs/i/x.go", want: every,
			reason: "its binary links the package libs/i, and the initialiser of most in libs/i/fit.go changed, is new, or stands under an import that did, and the old initialiser of most is not pure: it calls limits.Of, which is not known to act on its arguments alone",
		},
		{
			name: "an init function reads the variable", fit: "\nfunc init() { println(limits.Max) }\n", variable: variable, file: "libs/i/x.go", want: every,
			reason: "its binary links the package libs/i, whose file libs/i/fit.go has an init function and an import that went, changed or takes a predeclared name",
		},
		{name: "the file did not hold the name", fit: "\nfunc Fits(n int) bool { return n <= 4 }\n", variable: variable, file: "libs/i/x.go"},
		{name: "a variable of a function has the name", fit: "\nfunc Fits(n int) bool {\n\tlimits := struct{ Max int }{4}\n\treturn n <= limits.Max\n}\n", variable: "var other = 1\n", file: "libs/i/x.go"},
		{name: "and another package declared it", fit: "\nfunc Fits(n int) bool {\n\tlimits := struct{ Max int }{4}\n\treturn n <= limits.Max\n}\n", variable: variable, file: "libs/q/x.go"},
	}
	for _, c := range cases {
		for _, linked := range []bool{false, true} {
			name := c.name + ", linked for the first time"
			links := slices.Clone(startupLinked)
			if linked {
				name, links = c.name+", linked already", append(links, mp+"libs/limits")
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{
					passedTest("e2e/a", "TestA", 30, []string{"libs/i/fit.go#Fits", "libs/i/i.go#I"}),
					passedTest("e2e/a", "TestB", 20, []string{"libs/i/i.go#I"}),
					passedTest("e2e/b", "TestC", 10, []string{"libs/z/z.go#Z"}),
				}, nil)
				m.SetLinked(map[string][]string{"e2e/a": links, "e2e/b": links})
				old := treeWith(startupTree(), map[string]string{"libs/i/fit.go": "package i\n" + c.fit})
				if c.file == "libs/i/fit.go" {
					old[c.file] += "\n" + c.variable
				} else {
					old[c.file] = "package i\n\n" + c.variable
				}
				if linked {
					old["libs/limits/limits.go"] = bare
				}
				updated := treeWith(old, map[string]string{c.file: ""}, map[string]string{"libs/limits/limits.go": bare, "libs/i/fit.go": "package i\n\nimport \"example.com/repo/libs/limits\"\n" + c.fit + "\nfunc Least() int { return limits.Min }\n"})
				got, reasons := picksOf(t, selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: testsOf(m), Source: source{old: old, updated: updated}, Changes: changesBetween(old, updated)}))
				if !slices.Equal(got, c.want) {
					t.Fatalf("picked %q for %q, want %q", got, reasons, c.want)
				}
				if len(got) > 0 && reasons[got[len(got)-1]] != c.reason {
					t.Errorf("%s runs for %q, want %q", got[len(got)-1], reasons[got[len(got)-1]], c.reason)
				}
				// A landing since the map's commit that did the same makes the
				// same records older than their code.
				landed := selectPlan(t, testimpact.Input{Config: exampleConfig(t), Map: m, Tests: testsOf(m), Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: olderProbe, Status: 'A'}}, Since: changesBetween(old, updated)})
				if stale, reasons := picksOf(t, landed); !slices.Equal(stale, c.want) {
					t.Errorf("a landing makes the records of %q older for %q, want %q", stale, reasons, c.want)
				}
			})
		}
	}
}

// A test file may hold the name too. Its test functions kept their text, and
// which of them read the import now no recording says: every test of the
// package runs. One that has the name for a variable of its own reads what it
// did.
func TestAnImportThatTakesANameOfThePackageInATestFileReachesThePackage(t *testing.T) {
	t.Parallel()
	const (
		reads = "func TestFits(t *testing.T) {\n\tif 3 > limits.Max {\n\t\tt.Fatal(limits.Max)\n\t}\n}\n"
		other = "\nfunc TestOther(t *testing.T) {}\n"
	)
	m := testimpact.Build("c0", "e2e", nil, []testimpact.Recorded{passedTest("e2e/a", "TestFits", 30, nil), passedTest("e2e/a", "TestOther", 20, nil)}, nil)
	m.SetLinked(map[string][]string{"e2e/a": {mp + "e2e/a", mp + "libs/limits"}})
	for _, c := range []struct {
		name, test string
		want       []string
	}{
		{"a test function reads the variable of the package", reads + other, []string{"e2e/a TestFits", "e2e/a TestOther"}},
		{"a test function has a variable of the name", strings.Replace(reads, "{\n\tif", "{\n\tlimits := struct{ Max int }{4}\n\tif", 1) + other, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			variable := "package a\n\nvar limits = struct{ Max int }{4}\n"
			if c.want == nil {
				variable = "package a\n\nvar bounds = struct{ Max int }{4}\n"
			}
			old := map[string]string{
				"libs/limits/limits.go": "package limits\n\nconst Max = 2\n", "e2e/a/x.go": variable, "e2e/a/a.go": "package a\n",
				"e2e/a/a_test.go": "package a\n\nimport \"testing\"\n\n" + c.test,
			}
			updated := treeWith(old, map[string]string{
				"e2e/a/x.go": "", "e2e/a/a.go": "package a\n\nimport \"example.com/repo/libs/limits\"\n\nfunc Max() int { return limits.Max }\n",
				"e2e/a/a_test.go": "package a\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/libs/limits\"\n)\n\n" + c.test,
			})
			got, reasons := picksOf(t, selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: testsOf(m), Source: source{old: old, updated: updated}, Changes: changesBetween(old, updated)}))
			if !slices.Equal(got, c.want) {
				t.Fatalf("picked %q for %q, want %q", got, reasons, c.want)
			}
			const why = "the test file e2e/a/a_test.go of its package changed outside its test functions: an import of it takes a name that the package declared, and what kept its text may read the import now"
			if len(got) > 0 && reasons["e2e/a TestOther"] != why {
				t.Errorf("TestOther runs for %q, want %q", reasons["e2e/a TestOther"], why)
			}
		})
	}
}
