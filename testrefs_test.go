// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are test files whose change lies outside their
// test functions: it reaches the tests that name a changed declaration,
// directly or through the package's other test-file declarations, and
// every test of the package where that cannot be told.

// shopTest is the test file e2e/shop/shop_test.go at the map's commit:
//
//	TestOne    calls helper
//	TestTwo    calls outer, which calls helper
//	TestThree  calls outer
//	TestFour   makes a fake, whose method is Count
//	TestFive   names nothing of the file
const shopTest = `package shop

import "testing"

type fake struct{ n int }

func (f *fake) Count() int { return f.n }

func helper() int { return 1 }

func outer() int { return helper() }

func TestOne(t *testing.T) { _ = helper() }

func TestTwo(t *testing.T) { _ = outer() }

func TestThree(t *testing.T) { _ = outer() }

func TestFour(t *testing.T) { f := &fake{}; _ = f }

func TestFive(t *testing.T) {}
`

// shopFile is e2e/shop/shop.go, the package's own code.
const shopFile = "package shop\n\nimport \"strings\"\n\ntype Store struct{}\n\nfunc (s *Store) Name() string { return strings.ToLower(\"x\") }\n"

// shopPackage is the package's files with the test file's text as given,
// and more files, by path under e2e/shop.
func shopPackage(test string, more map[string]string) map[string]string {
	files := map[string]string{"e2e/shop/shop.go": shopFile, "e2e/shop/shop_test.go": test}
	for name, body := range more {
		files["e2e/shop/"+name] = body
	}
	return files
}

// edit returns the text with each pair of old and new in edits replaced,
// and fails the test where one is not in it.
func edit(t *testing.T, text string, edits ...string) string {
	t.Helper()
	for i := 0; i+1 < len(edits); i += 2 {
		if !strings.Contains(text, edits[i]) {
			t.Fatalf("the text holds no %q", edits[i])
		}
		text = strings.Replace(text, edits[i], edits[i+1], 1)
	}
	return text
}

func TestAChangedTestFileDeclarationReachesTheTestsThatNameIt(t *testing.T) {
	t.Parallel()
	const file = "e2e/shop/shop_test.go"
	cases := []struct {
		name string
		// old is the test file at the map's commit, new in the tree under
		// test; more are other files of the package in both.
		old, new string
		more     map[string]string
		want     []string
		// wantReason is "<test>: <its reason>".
		wantReason string
	}{
		{
			"a helper, by the tests that call it and those that call a caller",
			shopTest, edit(t, shopTest, "func helper() int { return 1 }", "func helper() int { return 2 }"), nil,
			[]string{"TestOne", "TestThree", "TestTwo"},
			"TestTwo: references outer, which references helper of " + file + ", which changed",
		},
		{
			"a helper of helpers, by the tests that call its callers alone",
			shopTest, edit(t, shopTest, "func outer() int { return helper() }", "func outer() int { return helper() + 1 }"), nil,
			[]string{"TestThree", "TestTwo"},
			"TestThree: references outer of " + file + ", which changed",
		},
		{
			"a new helper, by the changed test that calls it",
			shopTest, edit(t, shopTest, "func TestFive(t *testing.T) {}", "func fresh() int { return 3 }\n\nfunc TestFive(t *testing.T) { _ = fresh() }"), nil,
			[]string{"TestFive"},
			"TestFive: its test function changed in " + file,
		},
		{
			"a method, by the tests that name its receiver type",
			shopTest, edit(t, shopTest, "return f.n", "return f.n + 1"), nil,
			[]string{"TestFour"},
			"TestFour: references fake.Count of " + file + ", which changed",
		},
		{
			"a method, by a test that names it alone, through an interface",
			shopTest + "\nfunc TestSix(t *testing.T) { var c interface{ Count() int }; _ = c }\n",
			edit(t, shopTest, "return f.n", "return f.n + 1") + "\nfunc TestSix(t *testing.T) { var c interface{ Count() int }; _ = c }\n", nil,
			[]string{"TestFour", "TestSix"},
			"TestSix: references fake.Count of " + file + ", which changed",
		},
		{
			"a method, by a test that names a type that embeds its type",
			shopTest + "\ntype wrapper struct{ *fake }\n\nfunc TestSix(t *testing.T) { var w wrapper; _ = w }\n",
			edit(t, shopTest, "return f.n", "return f.n + 1") + "\ntype wrapper struct{ *fake }\n\nfunc TestSix(t *testing.T) { var w wrapper; _ = w }\n", nil,
			[]string{"TestFour", "TestSix"},
			"TestSix: references wrapper, which references fake.Count of " + file + ", which changed",
		},
		{
			"a function value in a table a test reads",
			shopTest + "\nvar table = map[string]func() int{\"one\": helper}\n\nfunc TestSix(t *testing.T) {\n\tfor name, f := range table {\n\t\tt.Run(name, func(t *testing.T) { _ = f() })\n\t}\n}\n",
			edit(t, shopTest, "func helper() int { return 1 }", "func helper() int { return 2 }") + "\nvar table = map[string]func() int{\"one\": helper}\n\nfunc TestSix(t *testing.T) {\n\tfor name, f := range table {\n\t\tt.Run(name, func(t *testing.T) { _ = f() })\n\t}\n}\n", nil,
			[]string{"TestOne", "TestSix", "TestThree", "TestTwo"},
			"TestSix: references table, which references helper of " + file + ", which changed",
		},
		{
			"a generic helper, by the test that instantiates it",
			shopTest + "\nfunc first[T any](xs []T) T { return xs[0] }\n\nfunc TestSix(t *testing.T) { _ = first[int]([]int{1}) }\n",
			shopTest + "\nfunc first[T any](xs []T) T { return xs[len(xs)-1] }\n\nfunc TestSix(t *testing.T) { _ = first[int]([]int{1}) }\n", nil,
			[]string{"TestSix"},
			"TestSix: references first of " + file + ", which changed",
		},
		{
			"a method of a generic type, by the test that names the type",
			shopTest + "\ntype box[T any] struct{ v T }\n\nfunc (b box[T]) get() T { return b.v }\n\nfunc TestSix(t *testing.T) { _ = box[int]{} }\n",
			shopTest + "\ntype box[T any] struct{ v T }\n\nfunc (b box[T]) get() T { var zero T; return zero }\n\nfunc TestSix(t *testing.T) { _ = box[int]{} }\n", nil,
			[]string{"TestSix"},
			"TestSix: references box.get of " + file + ", which changed",
		},
		{
			"a helper the external test package reads through export_test.go",
			shopTest, edit(t, shopTest, "func helper() int { return 1 }", "func helper() int { return 2 }"),
			map[string]string{
				"export_test.go": "package shop\n\nfunc Helper() int { return helper() }\n",
				"ext_test.go":    "package shop_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/e2e/shop\"\n)\n\nfunc TestOutside(t *testing.T) { _ = shop.Helper() }\n\nfunc TestApart(t *testing.T) {}\n",
			},
			[]string{"TestOne", "TestOutside", "TestThree", "TestTwo"},
			"TestOutside: references Helper, which references helper of " + file + ", which changed",
		},
		{
			"a helper an external test package reaches through a dot import",
			shopTest, edit(t, shopTest, "func helper() int { return 1 }", "func helper() int { return 2 }"),
			map[string]string{
				"export_test.go": "package shop\n\nfunc Helper() int { return helper() }\n",
				"ext_test.go":    "package shop_test\n\nimport (\n\t\"testing\"\n\n\t. \"example.com/repo/e2e/shop\"\n)\n\nfunc TestOutside(t *testing.T) { _ = Helper() }\n",
			},
			[]string{"TestOne", "TestOutside", "TestThree", "TestTwo"},
			"TestOutside: references Helper, which references helper of " + file + ", which changed",
		},
		{
			"a method a test reaches by reflection on its name",
			shopTest + "\nfunc value() any { return nil }\n\nfunc TestSix(t *testing.T) { _ = reflect.ValueOf(value()).MethodByName(\"Count\") }\n",
			edit(t, shopTest, "return f.n", "return f.n + 1") + "\nfunc value() any { return nil }\n\nfunc TestSix(t *testing.T) { _ = reflect.ValueOf(value()).MethodByName(\"Count\") }\n", nil,
			[]string{"TestFour", "TestSix"},
			"TestSix: references fake.Count of " + file + ", which changed",
		},
		{
			"an import the testing package links that came, and one that went",
			edit(t, shopTest, `import "testing"`, "import (\n\t\"runtime\"\n\t\"testing\"\n)", "func helper() int { return 1 }", "func helper() int { runtime.Gosched(); return 1 }"),
			edit(t, shopTest, `import "testing"`, "import (\n\t\"sync\"\n\t\"testing\"\n)", "func helper() int { return 1 }", "func helper() int { var once sync.Once; once.Do(func() {}); return 1 }"), nil,
			[]string{"TestOne", "TestThree", "TestTwo"},
			"TestOne: references helper of " + file + ", which changed",
		},
		{
			"an import that came, which another file of the package has",
			shopTest,
			edit(t, shopTest, `import "testing"`, "import (\n\t\"testing\"\n\n\t\"example.com/repo/libs/money\"\n)", "func helper() int { return 1 }", "func helper() int { return money.Cents }"),
			map[string]string{"money_test.go": "package shop\n\nimport \"example.com/repo/libs/money\"\n\nvar cents = money.Cents\n"},
			[]string{"TestOne", "TestThree", "TestTwo"},
			"TestOne: references helper of " + file + ", which changed",
		},
		{
			"a blank variable that only makes a value",
			shopTest + "\nvar _ = &fake{}\n", shopTest + "\nvar _ = &fake{n: 1}\n", nil,
			nil, "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			reasons, why := testimpact.ReachOfTestFile(shopPackage(c.new, c.more), file, c.old)
			if why != "" {
				t.Fatalf("the change could not be told apart: %s", why)
			}
			got := slices.Sorted(maps.Keys(reasons))
			if !slices.Equal(got, c.want) {
				t.Errorf("reached %q, want %q", got, c.want)
			}
			if c.wantReason == "" {
				return
			}
			name, reason, _ := strings.Cut(c.wantReason, ": ")
			if reasons[name] != reason {
				t.Errorf("the reason of %s = %q, want %q", name, reasons[name], reason)
			}
		})
	}
}

func TestAChangedTestFileThatCannotBeToldApartReachesThePackage(t *testing.T) {
	t.Parallel()
	const file = "e2e/shop/shop_test.go"
	changedHelper := edit(t, shopTest, "func helper() int { return 1 }", "func helper() int { return 2 }")
	withImport := func(text, imports string) string {
		return edit(t, text, `import "testing"`, "import (\n\t\"testing\"\n\n"+imports+"\n)")
	}
	cases := []struct {
		name     string
		old, new string
		more     map[string]string
		why      string // part of why
	}{
		{
			"its TestMain changed",
			shopTest + "\nfunc TestMain(m *testing.M) { m.Run() }\n", shopTest + "\nfunc TestMain(m *testing.M) { _ = 1; m.Run() }\n", nil,
			"its TestMain changed",
		},
		{
			"its TestMain calls a helper that calls the changed one",
			shopTest + "\nfunc TestMain(m *testing.M) { _ = outer(); m.Run() }\n", changedHelper + "\nfunc TestMain(m *testing.M) { _ = outer(); m.Run() }\n", nil,
			"TestMain, which runs as every test's process starts, references outer, which references helper of " + file + ", which changed",
		},
		{
			"another test file's TestMain calls the changed one",
			shopTest, changedHelper, map[string]string{"main_test.go": "package shop\n\nimport \"testing\"\n\nfunc TestMain(m *testing.M) { _ = helper(); m.Run() }\n"},
			"TestMain, which runs as every test's process starts, references helper",
		},
		{
			"an init function changed",
			shopTest + "\nfunc init() {}\n", shopTest + "\nfunc init() { _ = helper() }\n", nil,
			"an init function of it changed",
		},
		{
			"an init function calls the changed one",
			shopTest + "\nfunc init() { _ = helper() }\n", changedHelper + "\nfunc init() { _ = helper() }\n", nil,
			"an init function of " + file + ", which runs as every test's process starts, references helper",
		},
		{
			"a changed variable whose initialiser calls",
			shopTest + "\nvar seeded = helper()\n", shopTest + "\nvar seeded = helper() + 1\n", nil,
			"the initialiser of seeded calls or receives",
		},
		{
			"an initialiser that calls the changed one",
			shopTest + "\nvar seeded = outer()\n", changedHelper + "\nvar seeded = outer()\n", nil,
			"the initialiser of seeded, which runs as every test's process starts, references outer, which references helper",
		},
		{
			"a blank variable whose initialiser calls the changed one",
			shopTest + "\nvar _ = outer()\n", changedHelper + "\nvar _ = outer()\n", nil,
			"the initialiser of a blank variable of " + file,
		},
		{
			"an import came that no other file of the package has",
			shopTest, withImport(shopTest, "\t_ \"example.com/repo/libs/driver\""), nil,
			"the import of example.com/repo/libs/driver came, and no other file of the package imports it",
		},
		{
			"an import went that no other file of the package has",
			withImport(shopTest, "\t_ \"example.com/repo/libs/driver\""), shopTest, nil,
			"the import of example.com/repo/libs/driver went, and no other file of the package imports it",
		},
		{
			"an import came that only a file of another build has",
			shopTest, withImport(changedHelper, "\t_ \"example.com/repo/libs/driver\""),
			map[string]string{"driver_linux_test.go": "package shop\n\nimport _ \"example.com/repo/libs/driver\"\n"},
			"the import of example.com/repo/libs/driver came",
		},
		{
			"an import came that only a file the go command leaves out has",
			shopTest, withImport(changedHelper, "\t_ \"example.com/repo/libs/driver\""),
			map[string]string{"_driver_test.go": "package shop\n\nimport _ \"example.com/repo/libs/driver\"\n", ".driver_test.go": "package shop\n\nimport _ \"example.com/repo/libs/driver\"\n"},
			"the import of example.com/repo/libs/driver came",
		},
		{
			"a dot import came",
			shopTest, withImport(shopTest, "\t. \"strings\""), nil,
			"a dot import of strings came",
		},
		{
			"an import came that may take the name of one that went",
			withImport(shopTest, "\t\"example.com/repo/libs/a/util\""), withImport(shopTest, "\t\"example.com/repo/libs/b/util\""),
			map[string]string{"util_test.go": "package shop\n\nimport (\n\t_ \"example.com/repo/libs/a/util\"\n\t_ \"example.com/repo/libs/b/util\"\n)\n"},
			"the import of example.com/repo/libs/b/util came and that of example.com/repo/libs/a/util went, and the one may take the other's name",
		},
		{
			"its build constraint changed",
			shopTest, "//go:build integration\n\n" + shopTest, nil,
			"a //go: directive of it changed",
		},
		{
			"an embed directive of it moved to another variable",
			withImport(shopTest, "\t_ \"embed\"") + "\n//go:embed shop.go\nvar source string\n\nvar other string\n",
			withImport(shopTest, "\t_ \"embed\"") + "\nvar source string\n\n//go:embed shop.go\nvar other string\n", nil,
			"a //go: directive of it changed",
		},
		{
			"an old build constraint of it came",
			shopTest, "// +build integration\n\n" + shopTest, nil,
			"a build constraint of it, or a comment that names one, changed",
		},
		{
			"its package clause changed",
			shopTest, strings.Replace(shopTest, "package shop", "package shop_test", 1), nil,
			"its package clause changed",
		},
		{
			"it does not parse",
			shopTest, shopTest + "\nfunc broken( {\n", nil,
			"the test file " + file + " of the package does not parse",
		},
		{
			"a test file of the package has a //go:linkname directive",
			shopTest, changedHelper, map[string]string{"link_test.go": "package shop\n\nimport _ \"unsafe\"\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n"},
			"e2e/shop/link_test.go of the package has a //go:linkname directive",
		},
		{
			"a file of the package uses cgo",
			shopTest, changedHelper, map[string]string{"native.go": "package shop\n\nimport \"C\"\n"},
			"e2e/shop/native.go of the package uses cgo",
		},
		{
			"a changed method of a type of the package's own code",
			shopTest + "\nfunc (s *Store) String() string { return \"store\" }\n", shopTest + "\nfunc (s *Store) String() string { return \"a store\" }\n", nil,
			"Store.String is a method of Store, which the package's non-test code declares",
		},
		{
			"a new declaration takes a predeclared name",
			shopTest, shopTest + "\nfunc min(a, b int) int { return a }\n", nil,
			"min takes a predeclared name",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			reasons, why := testimpact.ReachOfTestFile(shopPackage(c.new, c.more), file, c.old)
			if !strings.Contains(why, c.why) {
				t.Errorf("why = %q, want it to hold %q (reached %q)", why, c.why, slices.Sorted(maps.Keys(reasons)))
			}
		})
	}
}

// selectShop selects over a map of the five tests of shopTest for a change
// to the test file e2e/shop/shop_test.go, old at the map's commit and new
// in the tree under test, that has the status given.
func selectShop(t *testing.T, old, updated string, status byte) ([]string, map[string]string) {
	t.Helper()
	const file = "e2e/shop/shop_test.go"
	tests := []string{"TestFive", "TestFour", "TestOne", "TestThree", "TestTwo"}
	var recs []testimpact.Recorded
	for _, name := range tests {
		recs = append(recs, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/shop", Name: name, Passed: true, Millis: 100}, Funcs: []string{"e2e/shop/shop.go#Store.Name"}})
	}
	m := testimpact.Build("c0", "e2e", nil, recs, map[string]testimpact.Package{"e2e/shop": {}})
	// Another test file of the package stands in both trees.
	more := map[string]string{"more_test.go": "package shop\n\nimport \"testing\"\n\nfunc check(t *testing.T) {}\n"}
	before, after := shopPackage(old, more), shopPackage(updated, more)
	if status == 'A' {
		delete(before, file)
	}
	plan := selectPlan(t, testimpact.Input{
		Config:  fixtureConfig(t),
		Map:     m,
		Tests:   map[string][]string{"e2e/shop": tests},
		Source:  source{old: before, updated: after},
		Changes: []testimpact.Change{{Path: file, Status: status}},
	})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	got, reasons := picked(plan)
	slices.Sort(got)
	return got, reasons
}

func TestATestFileChangedOutsideItsTestFunctionsRunsTheTestsItsDeclarationsReach(t *testing.T) {
	t.Parallel()
	every := []string{"TestFive", "TestFour", "TestOne", "TestThree", "TestTwo"}
	cases := []struct {
		name     string
		old, new string
		status   byte
		want     []string
		// wantReason is "<test>: <part of its reason>".
		wantReason string
	}{
		{
			"a helper it gains that one test calls, and a test that changed",
			shopTest,
			edit(t, shopTest, "func TestFive(t *testing.T) {}", "func fresh() int { return 3 }\n\nfunc TestFive(t *testing.T) { _ = fresh() }", "func TestOne(t *testing.T) { _ = helper() }", "func TestOne(t *testing.T) { _ = helper() + 1 }"),
			'M',
			[]string{"TestFive", "TestOne"},
			"TestFive: its test function changed in e2e/shop/shop_test.go",
		},
		{
			"a helper of a helper that two tests call",
			shopTest, edit(t, shopTest, "func outer() int { return helper() }", "func outer() int { return helper() * 2 }"), 'M',
			[]string{"TestThree", "TestTwo"},
			"TestTwo: references outer of e2e/shop/shop_test.go, which changed",
		},
		{
			"its TestMain",
			shopTest + "\nfunc TestMain(m *testing.M) { m.Run() }\n", shopTest + "\nfunc TestMain(m *testing.M) { _ = 1; m.Run() }\n", 'M',
			every,
			"TestFive: the test file e2e/shop/shop_test.go of its package changed outside its test functions: its TestMain changed",
		},
		{
			"an init function",
			shopTest, shopTest + "\nfunc init() {}\n", 'M',
			every,
			"TestFive: changed outside its test functions: an init function of it changed",
		},
		{
			"an import that came",
			shopTest, edit(t, shopTest, `import "testing"`, "import (\n\t\"testing\"\n\n\t_ \"example.com/repo/libs/driver\"\n)"), 'M',
			every,
			"TestFive: changed outside its test functions: the import of example.com/repo/libs/driver came",
		},
		{
			"a new test file",
			"", shopTest, 'A',
			every,
			"TestFive: its test function is new in e2e/shop/shop_test.go",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons := selectShop(t, c.old, c.new, c.status)
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			name, part, _ := strings.Cut(c.wantReason, ": ")
			if !strings.Contains(reasons[name], part) {
				t.Errorf("the reason of %s = %q, want it to hold %q", name, reasons[name], part)
			}
		})
	}
}

// A file that holds test functions alone may still change as a whole. What
// its head says, the builds it is of and which of the directory's two
// packages, reaches the tests of the package's other files.
func TestTheHeadOfAFileOfTestFunctionsAloneReachesThePackage(t *testing.T) {
	t.Parallel()
	const file, text = "e2e/shop/more_test.go", "package shop\n\nimport \"testing\"\n\nfunc TestMore(t *testing.T) {}\n"
	const external = "package shop_test\n\nimport \"testing\"\n\nfunc TestMore(t *testing.T) {}\n"
	const clause = "its package clause changed"
	cases := []struct {
		name string
		// old, base and updated are the file as the map's commit has it, as
		// a landing left it ("" for no landing) and as the change does.
		old, base, updated string
		// why ends the reason of every test of the package, "" for none.
		why string
	}{
		{"its build line", text, "", "//go:build !windows\n\n" + text, "a //go: directive of it changed"},
		{"its package clause", text, "", external, clause},
		{"the package clause of a file that holds an import alone", "package shop\n\nimport _ \"errors\"\n", "", "package shop_test\n\nimport _ \"errors\"\n", clause},
		{"its package clause, which a landing left", text, text + "\n// More to come.\n", external, clause},
		{"nothing: a landing changed its package clause", text, external, external + "\nfunc TestLater(t *testing.T) {}\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var trees [3]map[string]string
			for i, text := range []string{c.old, cmp.Or(c.base, c.old), c.updated} {
				trees[i] = shopTree()
				trees[i][file] = text
			}
			in := shopInput(t, shopLinked, trees[0], trees[2])
			in.Source = baseSource{source{old: trees[0], updated: trees[2]}, trees[1]}
			in.Changes, in.Since = differing(trees[1], trees[2], trees[0]), differing(trees[0], trees[1], trees[0])
			got, reasons, _ := shopPicks(t, in)
			var want []string
			if c.why != "" {
				want = everyShopTest
			}
			if !slices.Equal(got, want) || !strings.HasSuffix(reasons["TestOne"], c.why) {
				t.Errorf("picked %q (%q), want %q for a reason that ends with %q", got, reasons, want, c.why)
			}
		})
	}
}

// selectExtra selects over the map of selectShop's five tests, their file
// e2e/shop/shop_test.go the same in both trees, for a test file
// e2e/shop/extra_test.go that came (status 'A', body its text in the tree
// under test) or went ('D', body its text at the map's commit). tests are
// the extra file's test functions where it came; the map holds none.
func selectExtra(t *testing.T, body string, status byte, tests ...string) ([]string, map[string]string) {
	t.Helper()
	const file = "e2e/shop/extra_test.go"
	shop := []string{"TestFive", "TestFour", "TestOne", "TestThree", "TestTwo"}
	var recs []testimpact.Recorded
	for _, name := range shop {
		recs = append(recs, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/shop", Name: name, Passed: true, Millis: 100}, Funcs: []string{"e2e/shop/shop.go#Store.Name"}})
	}
	m := testimpact.Build("c0", "e2e", nil, recs, map[string]testimpact.Package{"e2e/shop": {}})
	before, after := shopPackage(shopTest, nil), shopPackage(shopTest, nil)
	if status == 'A' {
		after[file] = body
	} else {
		before[file] = body
	}
	plan := selectPlan(t, testimpact.Input{
		Config:  fixtureConfig(t),
		Map:     m,
		Tests:   map[string][]string{"e2e/shop": append(shop, tests...)},
		Source:  source{old: before, updated: after},
		Changes: []testimpact.Change{{Path: file, Status: status}},
	})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	got, reasons := picked(plan)
	slices.Sort(got)
	return got, reasons
}

// A test file that came, or went, is judged as a change from, or to, a file
// that holds its package clause alone: the tests of the package's other
// files run where they name one of its declarations, and every test of the
// package runs where what it declares runs as the process starts or may be
// reached past its names.
func TestATestFileThatCameOrWentRunsTheTestsItsDeclarationsReach(t *testing.T) {
	t.Parallel()
	every := []string{"TestFive", "TestFour", "TestOne", "TestThree", "TestTwo"}
	const helpers = `package shop

import "testing"

type probe struct{ n int }

func (p probe) Size() int { return p.n }

const limit = 3

var sizes = []int{1, 2, limit}

func build() probe { return probe{n: limit} }

func TestNewOne(t *testing.T) { _ = build().Size() + len(sizes) }
`
	cases := []struct {
		name   string
		body   string
		status byte
		// tests are the new file's test functions.
		tests []string
		want  []string
		// wantReason is "<test>: <part of its reason>".
		wantReason string
	}{
		{
			"a new file of tests, helpers, a type, a constant and an inert variable",
			helpers, 'A', []string{"TestNewOne"},
			[]string{"TestNewOne"},
			"TestNewOne: the map does not hold it",
		},
		{
			"a new file of an external test package, of tests and helpers",
			"package shop_test\n\nimport \"testing\"\n\nfunc ext() int { return 1 }\n\nfunc TestExt(t *testing.T) { _ = ext() }\n", 'A', []string{"TestExt"},
			[]string{"TestExt"},
			"TestExt: the map does not hold it",
		},
		{
			"a new file with a method of a type another test file declares",
			"package shop\n\nfunc (f *fake) String() string { return \"fake\" }\n", 'A', nil,
			[]string{"TestFour"},
			"TestFour: references fake.String of e2e/shop/extra_test.go, which is new",
		},
		{
			"a new file with an init function",
			helpers + "\nfunc init() {}\n", 'A', []string{"TestNewOne"},
			append([]string{"TestNewOne"}, every...),
			"TestOne: changed outside its test functions: it is new: an init function of it changed, which runs as every test's process starts",
		},
		{
			"a new file with TestMain",
			helpers + "\nfunc TestMain(m *testing.M) { m.Run() }\n", 'A', []string{"TestNewOne"},
			append([]string{"TestNewOne"}, every...),
			"TestTwo: changed outside its test functions: it is new: its TestMain changed, which runs every test",
		},
		{
			"a new file with a variable whose initialiser calls",
			edit(t, helpers, `import "testing"`, "import (\n\t\"flag\"\n\t\"testing\"\n)", "var sizes = []int{1, 2, limit}", "var sizes = []int{1, 2, limit}\n\nvar verbose = flag.Bool(\"shop.verbose\", false, \"\")"), 'A', []string{"TestNewOne"},
			append([]string{"TestNewOne"}, every...),
			"TestFive: it is new: the initialiser of verbose calls or receives, and runs as every test's process starts",
		},
		{
			"a new file of an external test package with an init function",
			"package shop_test\n\nimport \"testing\"\n\nfunc init() {}\n\nfunc TestExt(t *testing.T) {}\n", 'A', []string{"TestExt"},
			append([]string{"TestExt"}, every...),
			"TestFour: it is new: an init function of it changed",
		},
		{
			"a new file with a method of a type the package's non-test code declares",
			"package shop\n\nfunc (s *Store) String() string { return \"store\" }\n", 'A', nil,
			every,
			"TestOne: it is new: Store.String is a method of Store, which the package's non-test code declares",
		},
		{
			"a new file with an import no other file of the package has",
			edit(t, helpers, `import "testing"`, "import (\n\t\"testing\"\n\n\t_ \"example.com/repo/libs/driver\"\n)"), 'A', []string{"TestNewOne"},
			append([]string{"TestNewOne"}, every...),
			"TestOne: it is new: the import of example.com/repo/libs/driver came, and no other file of the package imports it",
		},
		{
			"a new file with a declaration that takes a predeclared name",
			"package shop\n\nfunc len(s string) int { return 0 }\n", 'A', nil,
			every,
			"TestThree: it is new: len takes a predeclared name",
		},
		{
			"a gone file of tests and helpers",
			helpers, 'D', nil,
			nil,
			"",
		},
		{
			"a gone file that held TestMain",
			helpers + "\nfunc TestMain(m *testing.M) { m.Run() }\n", 'D', nil,
			every,
			"TestFive: changed outside its test functions: it is gone: its TestMain changed, which runs every test",
		},
		{
			"a gone file that held an init function",
			helpers + "\nfunc init() {}\n", 'D', nil,
			every,
			"TestFive: it is gone: an init function of it changed",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons := selectExtra(t, c.body, c.status, c.tests...)
			want := slices.Sorted(slices.Values(c.want))
			if !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q (reasons %q)", got, want, reasons)
			}
			if c.wantReason == "" {
				return
			}
			name, part, _ := strings.Cut(c.wantReason, ": ")
			if !strings.Contains(reasons[name], part) {
				t.Errorf("the reason of %s = %q, want it to hold %q", name, reasons[name], part)
			}
		})
	}
}
