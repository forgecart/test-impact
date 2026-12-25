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

// A //go: directive counts the file whole too, but gives no name of it another
// meaning: a variable there is judged, and named, for its own change alone.
func TestAnInitialiserBesideADirectiveIsJudgedForItsOwnChange(t *testing.T) {
	t.Parallel()
	const (
		file   = "package i\n\nimport \"os\"\n\nvar made = os.Getenv(\"A\")\n\nvar other = os.Getenv(\"C\")\n\nfunc Make() string { return made + other }\n"
		reason = "its binary links the package libs/i, and the initialiser of made in libs/i/e.go changed or is new, and the initialiser of made is not pure: it calls os.Getenv, which is not known to act on its arguments alone"
	)
	old := treeWith(startupTree(), map[string]string{"libs/i/e.go": file})
	updated := treeWith(old, map[string]string{"libs/i/e.go": strings.NewReplacer("\"A\"", "\"B\"", "func Make", "//go:noinline\nfunc Make").Replace(file)})
	got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, append(slices.Clone(startupLinked), "os"), changesBetween(old, updated))
	if !slices.Equal(got, every) || !slices.Contains(allOf(plan, "e2e/b TestC"), reason) {
		t.Errorf("picked %q for %q, want %q and %q among TestC's reasons", got, allOf(plan, "e2e/b TestC"), every, reason)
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

// The first import of a package with nothing to start may bring what the
// importer's own initialiser fails by: an index past the end of its list, a
// method of an interface that holds nil. The rule Live does not count such
// an initialiser as work, for it calls nothing (inert). It fails alike in
// every test of the binary, and the cheapest shows it, in whatever file of
// the package it is, and where it kept its text but names what changed.
func TestAFirstTimeImportRunsOneTestWhereTheImporterMayFailAtStart(t *testing.T) {
	t.Parallel()
	const (
		sizes    = "package sizes\n\nvar All = []string{\"small\", \"large\"}\n\nconst Last = 2\n\ntype Sizer interface{ Size() int }\n\nvar Default Sizer\n"
		imports  = "package i\n\nimport \"example.com/repo/libs/f/sizes\"\n\n"
		constant = "package i\n\nconst at = 1\n"
		indexed  = "package i\n\nconst (\n\tfirst = 0\n\tplace = first + at\n)\n\nvar all = []string{\"small\", \"large\"}\n\nvar third = all[place]\n"
	)
	cases := []struct {
		name         string
		old, updated map[string]string
		// fails is the initialiser the one test of a binary runs for; "" for
		// no test.
		fails string
	}{
		{name: "an index into the list it brought", updated: map[string]string{"libs/i/a.go": imports + "var third = sizes.All[2]\n"}, fails: "third in libs/i/a.go"},
		{
			name: "an index beside a call that cannot fail", old: map[string]string{"libs/i/b.go": "package i\n\nimport _ \"errors\"\n"},
			updated: map[string]string{"libs/i/a.go": "package i\n\nimport (\n\t\"errors\"\n\n\t\"example.com/repo/libs/f/sizes\"\n)\n\nvar errThird = errors.New(\"no third\")\n\nvar third = sizes.All[2]\n"}, fails: "third in libs/i/a.go",
		},
		{name: "an index in another file that changed", updated: map[string]string{"libs/i/a.go": imports + "var all = sizes.All\n", "libs/i/b.go": "package i\n\nvar third = all[2]\n"}, fails: "third in libs/i/b.go"},
		{name: "an index that kept its text", old: map[string]string{"libs/i/a.go": constant, "libs/i/b.go": indexed}, updated: map[string]string{"libs/i/a.go": imports + "const at = sizes.Last\n"}, fails: "third in libs/i/b.go"},
		{name: "a method of an interface that holds nil", updated: map[string]string{"libs/i/a.go": imports + "var size = sizes.Default.Size\n"}, fails: "size in libs/i/a.go"},
		{name: "a type assertion", updated: map[string]string{"libs/i/a.go": imports + "var _ = sizes.Default.(interface{ Word() string })\n"}, fails: "_ in libs/i/a.go"},
		{name: "an index that names nothing that changed", old: map[string]string{"libs/i/a.go": constant, "libs/i/b.go": strings.Replace(indexed, "all[place]", "all[first]", 1)}, updated: map[string]string{"libs/i/a.go": imports + "const at = sizes.Last\n"}},
		{name: "values that cannot fail", updated: map[string]string{"libs/i/a.go": imports + "var (\n\tall  = sizes.All\n\tlast = map[string]int{\"large\": sizes.Last}\n\tnone sizes.Sizer\n)\n"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := treeWith(startupTree(), c.old)
			updated := treeWith(old, map[string]string{"libs/f/sizes/sizes.go": sizes}, c.updated)
			got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, append(slices.Clone(startupLinked), "errors"), changesBetween(old, updated))
			if c.fails == "" {
				if len(got) != 0 {
					t.Errorf("picked %q (%q), want none", got, reasonsOf(plan))
				}
				return
			}
			want := "its binary links the package libs/i, which imports " + mp + "libs/f/sizes for the first time in libs/i/a.go: what that links anew does nothing at start, but by what it brings the initialiser of " + c.fails + " may fail there, alike in every test of the binary: the cheapest test of its binary"
			if !slices.Equal(got, probesOfBoth) || !slices.Contains(allOf(plan, "e2e/b TestC"), want) {
				t.Errorf("picked %q (%q), want %q for %q", got, allOf(plan, "e2e/b TestC"), probesOfBoth, want)
			}
		})
	}
}

// The first import of a package with no place in the order the packages
// start in moves none itself, but may bring the importer the first value it
// has to make at start, or spare it the last. The importer then gets a place
// or loses its own, and whatever imports it waits for one package more or
// less. It moves nothing where the importer surely has a place all along, or
// no other value than it had.
func TestAFirstTimeImportThatMayGiveOrTakeTheImportersPlaceInTheOrderPicksEveryLinker(t *testing.T) {
	t.Parallel()
	const (
		p     = "package p\n\nconst P = 1\n\nvar Set int\n"
		table = "var table = map[string]int{\"one\": p.P}\n"
		own   = "package i\n\nvar table = map[string]int{\"one\": 1}\n"
	)
	imports := "package i\n\nimport \"" + mp + "libs/p\"\n\n"
	cases := []struct {
		name         string
		old, updated map[string]string
		// landed are the files of updated that a landing since the map's
		// commit changed.
		landed []string
		// file gives the value; "" where nothing moves.
		file string
	}{
		{name: "a map of its constants", updated: map[string]string{"libs/i/a.go": imports + table}, file: "libs/i/a.go"},
		{name: "a list, which the compiler may lay out itself", updated: map[string]string{"libs/i/a.go": imports + "var list = []int{p.P}\n"}, file: "libs/i/a.go"},
		{name: "a map in another file", updated: map[string]string{"libs/i/a.go": importing(mp + "libs/p"), "libs/i/b.go": own}, file: "libs/i/b.go"},
		{name: "a map in another file, by a landing since the map", updated: map[string]string{"libs/i/a.go": importing(mp + "libs/p"), "libs/i/b.go": own}, landed: []string{"libs/i/b.go"}, file: "libs/i/b.go"},
		{name: "a constant that becomes a variable", old: map[string]string{"libs/i/a.go": "package i\n\nconst one = 1\n", "libs/i/b.go": "package i\n\nvar list = []int{one}\n"}, updated: map[string]string{"libs/i/a.go": imports + "var one int\n\nfunc Two() int { return p.P }\n"}, file: "libs/i/a.go"},
		{
			name: "a list that keeps its text under a swapped import",
			old: map[string]string{
				"libs/a/p/p.go": "package p\n\nconst Set = 1\n", "libs/i/a.go": "package i\n\nimport \"example.com/repo/libs/a/p\"\n\nvar list = []int{p.Set}\n", "libs/i/b.go": "package i\n\nimport _ \"example.com/repo/libs/a/p\"\n",
			},
			updated: map[string]string{"libs/i/a.go": imports + "var list = []int{p.Set}\n"}, file: "libs/i/a.go",
		},
		{name: "the last map, for a constant", old: map[string]string{"libs/i/a.go": own}, updated: map[string]string{"libs/i/a.go": imports + "const one = p.P\n"}, file: "libs/i/a.go"},
		{name: "the last map, with its file", old: map[string]string{"libs/i/b.go": own}, updated: map[string]string{"libs/i/a.go": importing(mp + "libs/p"), "libs/i/b.go": ""}, file: "libs/i/b.go"},
		{name: "a value without a name", updated: map[string]string{"libs/i/a.go": imports + "var _ = map[string]int{\"one\": p.P}\n"}, file: "libs/i/a.go"},
		{name: "a variable without a value and a function", updated: map[string]string{"libs/i/a.go": imports + "var one int\n\nfunc Two() int { return p.P }\n"}},
		{name: "a map it had", old: map[string]string{"libs/i/b.go": own}, updated: map[string]string{"libs/i/a.go": importing(mp + "libs/p"), "libs/i/b.go": own + "\nfunc One() int { return table[\"one\"] }\n"}},
		{name: "a map where the importer waits for an init function", old: map[string]string{"libs/i/b.go": "package i\n\nimport _ \"example.com/repo/libs/k\"\n", "libs/k/k.go": "package k\n\nfunc init() { println() }\n"}, updated: map[string]string{"libs/i/a.go": imports + table}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// libs/i has no inittask for all its text shows.
			old := treeWith(map[string]string{
				"libs/i/i.go": "package i\n\nimport _ \"example.com/repo/libs/q\"\n", "libs/i/a.go": "package i\n\nfunc A() int { return 1 }\n", "libs/q/q.go": "package q\n",
			}, c.old)
			updated := treeWith(old, map[string]string{"libs/p/p.go": p}, c.updated)
			var changes, since []testimpact.Change
			for _, change := range changesBetween(old, updated) {
				if slices.Contains(c.landed, change.Path) {
					since = append(since, change)
				} else {
					changes = append(changes, change)
				}
			}
			linked := []string{mp + "libs/i", mp + "libs/q", mp + "libs/k", mp + "libs/a/p"}
			got, plan := startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, linked, changes, since...)
			if c.file == "" {
				if len(got) != 0 {
					t.Errorf("picked %q (%q), want none", got, reasonsOf(plan))
				}
				return
			}
			want := "its binary links the package libs/i, which imports " + mp + "libs/p for the first time in libs/i/a.go: the packages may start in another order: libs/i may get its place in it, or lose it, for " + c.file + " changes the value of a variable, which may have to be made at start"
			if !slices.Equal(got, every) || reasonsOf(plan)[0] != want {
				t.Errorf("picked %q (%q), want %q for %q", got, reasonsOf(plan), every, want)
			}
			// A package that has a place itself is the reason, whatever the
			// importer's values.
			updated["libs/p/p.go"] = p + started
			got, plan = startupPicks(t, fixtureConfig(t), source{old: old, updated: updated}, linked, changes, since...)
			if want := "no package that libs/i waits for starts after libs/p in the linker's order and waits for every import of it"; !slices.Equal(got, every) || !strings.HasSuffix(reasonsOf(plan)[0], want) {
				t.Errorf("a package with a place of its own: picked %q (%q), want %q for %q", got, reasonsOf(plan), every, want)
			}
		})
	}
}

// What the importing package makes of the import may reach an initialiser of a
// package that imports it in turn, by a declaration that names another. The
// one test then runs in each binary that links that package.
func TestAFirstTimeImportRunsOneTestWhereAPackageAboveTheImporterMayFailAtStart(t *testing.T) {
	t.Parallel()
	const (
		place = "package i\n\nconst Place = 1\n"
		above = "package w\n\nimport \"example.com/repo/libs/i\"\n\nvar all = []string{\"small\", \"large\"}\n\nvar third = all[i.Place]\n\nvar tiny, whole = all[:i.Place], all\n"
	)
	above2 := strings.NewReplacer("package w", "package v", "i.Place", "w.Place", "libs/i", "libs/w").Replace(above)
	cases := []struct {
		name string
		old  map[string]string
		// updated are the files that change with libs/i/a.go.
		updated map[string]string
		fails   string
	}{
		{name: "an index by a constant of the importer", old: map[string]string{"libs/w/w.go": above}, fails: "third in libs/w/w.go"},
		{name: "an index by a constant that names it", old: map[string]string{"libs/w/w.go": "package w\n\nimport \"example.com/repo/libs/i\"\n\nconst Place = i.Place\n", "libs/v/v.go": above2}, fails: "third in libs/v/v.go"},
		{name: "an index by a constant of its own that names it", old: map[string]string{"libs/w/w.go": strings.NewReplacer("i.Place", "place", "var all", "const place = i.Place\n\nvar all").Replace(above)}, fails: "third in libs/w/w.go"},
		{name: "an importer with a program beside it", old: map[string]string{"libs/w/w.go": above, "libs/i/gen.go": "//go:build ignore\n\npackage main\n\nfunc main() {}\n"}, fails: "third in libs/w/w.go"},
		{name: "a package of another name than its directory, with a program beside it", old: map[string]string{"libs/w/gen.go": "//go:build ignore\n\npackage main\n\nfunc main() {}\n", "libs/w/w.go": strings.NewReplacer("package w", "package wide", "i.Place", "place", "var all", "const place = i.Place\n\nvar all").Replace(above)}, fails: "third in libs/w/w.go"},
		{name: "a package that imports it now", old: map[string]string{"libs/v/v.go": "package v\n", "libs/v/needs.go": "package v\n\nimport (\n\t_ \"example.com/repo/libs/k\"\n\t_ \"example.com/repo/libs/q\"\n)\n"}, updated: map[string]string{"libs/v/v.go": strings.Replace(above, "package w", "package v", 1)}, fails: "third in libs/v/v.go"},
		{name: "an index that names nothing that changed", old: map[string]string{"libs/w/w.go": strings.ReplaceAll(above, "i.Place", "i.First"), "libs/i/b.go": "package i\n\nconst First = 0\n"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := startupMap(startupLinked)
			// TestC's binary links neither package above libs/i.
			m.SetLinked(map[string][]string{"e2e/a": append(slices.Clone(startupLinked), mp+"libs/w", mp+"libs/v"), "e2e/b": startupLinked})
			m.Packages = map[string]testimpact.Package{"libs/w": {Imports: []string{"libs/i"}}}
			if _, ok := c.old["libs/w/w.go"]; ok {
				m.Packages["libs/v"] = testimpact.Package{Imports: []string{"libs/w"}}
			}
			old := treeWith(startupTree(), map[string]string{"libs/i/a.go": place}, c.old)
			updated := treeWith(old, map[string]string{
				"libs/f/sizes/sizes.go": "package sizes\n\nconst Last = 2\n",
				"libs/i/a.go":           "package i\n\nimport \"example.com/repo/libs/f/sizes\"\n\nconst Place = sizes.Last\n",
			}, c.updated)
			plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: testsOf(m), Source: source{old: old, updated: updated}, Changes: changesBetween(old, updated)})
			got := pickedIDs(plan)
			if c.fails == "" {
				if len(got) != 0 {
					t.Errorf("picked %v (%q), want none", got, reasonsOf(plan))
				}
				return
			}
			want := "its binary links the package libs/i, which imports " + mp + "libs/f/sizes for the first time in libs/i/a.go: what that links anew does nothing at start, but by what it brings the initialiser of " + c.fails + " may fail there, alike in every test of the binary: the cheapest test of its binary"
			if len(got) != 1 || !slices.Contains(allOf(plan, "e2e/a TestB"), want) {
				t.Errorf("picked %v (%q), want e2e/a TestB for %q", got, reasonsOf(plan), want)
			}
			if rest := "no test is picked for it in 1 of the 2 binaries that link libs/i"; !slices.ContainsFunc(plan.Notes, func(note string) bool { return strings.HasSuffix(note, rest) }) {
				t.Errorf("notes %q, want one that ends with %q", plan.Notes, rest)
			}
		})
	}
}

// A test file that gains an import may stand on it as its test binary starts.
// Where such an initialiser may fail, every test of the package fails alike,
// and one of them runs: a test the file reaches by name, or the cheapest.
func TestATestFilesImportRunsOneTestWhereAValueOfItMayFailAtStart(t *testing.T) {
	t.Parallel()
	const (
		list  = "package kit\n\nvar All = []string{\"small\", \"large\"}\n\nconst Last = 2\n"
		index = "package shop\n\nvar all = []string{\"small\", \"large\"}\n\nvar third = all[place]\n"
	)
	cases := []struct {
		name, imported string
		// old and updated end the test file that gains the import, beside
		// is another test file of the package.
		old, updated, beside string
		// five is the body of TestFive then.
		five string
		want string
		why  string
	}{
		{name: "a variable without a name", updated: "\nvar _ = kit.All[2]\n", want: "TestFour", why: "_ in e2e/shop/shop_test.go"},
		{name: "a variable that no test names", updated: "\nvar third = kit.All[2]\n\nfunc last() string { return third }\n", want: "TestFour", why: "third in e2e/shop/shop_test.go"},
		{name: "a variable of another file, by a constant", old: "\nconst place = 1\n", updated: "\nconst place = kit.Last\n", beside: index, want: "TestFour", why: "third in e2e/shop/all_test.go"},
		{name: "a variable without a name of another file", old: "\nconst place = 1\n", updated: "\nconst place = kit.Last\n", beside: strings.Replace(index, "third", "_", 1), want: "TestFour", why: "_ in e2e/shop/all_test.go"},
		{name: "a package the binary links already", imported: mp + "libs/store", updated: "\nvar _ = store.All[2]\n", want: "TestFour", why: "_ in e2e/shop/shop_test.go"},
		{name: "no import that came", imported: "none", updated: "\nvar _ = []string{\"small\"}[1:]\n", want: "TestFour", why: "_ in e2e/shop/shop_test.go"},
		{name: "a variable without a name beside one of another file", updated: "\nvar _ = kit.All\n", beside: strings.Replace(index, "third = all[place]", "_ = all[1]", 1)},
		{name: "a variable that a test names", updated: "\nvar third = kit.All[2]\n", five: "_ = third", want: "TestFive"},
		{name: "values that cannot fail", updated: "\nvar (\n\tall  = kit.All\n\tlast = map[string]int{\"large\": kit.Last}\n\t_    = kit.All\n)\n"},
		{name: "a variable of another file that names nothing that changed", updated: "\nconst other = kit.Last\n", beside: strings.Replace(index, "all[place]", "all[1]", 1)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			imported := c.imported
			if imported == "" {
				imported = kit
			}
			old := treeWith(shopTree(), map[string]string{"e2e/shop/shop_test.go": shopTest + c.old, "libs/store/store.go": "package store\n\nconst Name = \"store\"\n\nvar All = []string{\"small\", \"large\"}\n\nfunc init() { println() }\n", "e2e/shop/all_test.go": c.beside})
			text := shopTest
			if imported != "none" {
				text = gaining(t, text, `"`+imported+`"`)
			}
			updated := treeWith(old, map[string]string{"libs/kit/kit.go": list, "e2e/shop/shop_test.go": edit(t, text, "func TestFive(t *testing.T) {}", "func TestFive(t *testing.T) { "+c.five+" }") + c.updated})
			got, reasons, _ := shopPicks(t, shopInput(t, shopLinked, old, updated))
			if strings.Join(got, ", ") != c.want {
				t.Fatalf("picked %q (%q), want %q", got, reasons, c.want)
			}
			how := " imports " + imported + ", which it did not"
			if imported == "none" {
				how = " changed"
			}
			if want := "the test file e2e/shop/shop_test.go" + how + ", and the initialiser of " + c.why + " may fail when the test binary starts, in every test of it alike: the cheapest test of its binary"; c.why != "" && reasons[c.want] != want {
				t.Errorf("%s runs because %q, want %q", c.want, reasons[c.want], want)
			}
		})
	}
}
