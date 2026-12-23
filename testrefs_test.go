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
			"a method, by a test that calls it through an interface on what a helper makes",
			shopTest + "\nfunc made() interface{ Count() int } { return &fake{} }\n\nfunc TestSix(t *testing.T) { _ = made().Count() }\n",
			edit(t, shopTest, "return f.n", "return f.n + 1") + "\nfunc made() interface{ Count() int } { return &fake{} }\n\nfunc TestSix(t *testing.T) { _ = made().Count() }\n", nil,
			[]string{"TestFour", "TestSix"},
			"TestSix: references made, which references fake.Count of " + file + ", which changed",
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
			shopTest + "\nfunc value() any { return &fake{} }\n\nfunc TestSix(t *testing.T) { _ = reflect.ValueOf(value()).MethodByName(\"Count\") }\n",
			edit(t, shopTest, "return f.n", "return f.n + 1") + "\nfunc value() any { return &fake{} }\n\nfunc TestSix(t *testing.T) { _ = reflect.ValueOf(value()).MethodByName(\"Count\") }\n", nil,
			[]string{"TestFour", "TestSix"},
			"TestSix: references value, which references fake.Count of " + file + ", which changed",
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

// A text is a use of the tests it names, where it is handed on: a test may
// start another one by it, in a child process. TestFive changed in every
// case, and helper, fake and BenchmarkSum with it.
func TestATextIsAUseOfTheTestsItNamesWhereItIsHandedOn(t *testing.T) {
	t.Parallel()
	const file = "e2e/shop/shop_test.go"
	const five = "references TestFive of " + file + ", which changed"
	old := shopTest + "\nfunc BenchmarkSum(b *testing.B) {}\n"
	updated := edit(t, old, "func TestFive(t *testing.T) {}", "func TestFive(t *testing.T) { t.Log() }", "func helper() int { return 1 }", "func helper() int { return 2 }",
		"n int }", "n, m int }", "func BenchmarkSum(b *testing.B) {}", "func BenchmarkSum(b *testing.B) { b.Log() }")
	// Those that name helper and fake otherwise, and TestFive itself.
	named := []string{"TestFive", "TestFour", "TestOne", "TestThree", "TestTwo"}
	// start is a child process of the test binary.
	start := func(args string) string {
		return "func TestSix(t *testing.T) {\n\tif exec.Command(os.Args[0], " + args + ").Run() != nil {\n\t\tt.Fatal()\n\t}\n}"
	}
	const six = "func TestSix(t *testing.T) { _ = %s }"
	cases := []struct {
		name string
		// tail is the end of the test file in both trees.
		tail string
		// reason is why TestSix is reached, "" where it is not.
		reason string
	}{
		{"a pattern of the flag", start("`-test.run=^TestFive$`"), five},
		{"a pattern of a subtest", start(`"-test.run", "^TestFive$/^one$"`), five},
		{"a pattern of two tests", start(`"-test.run=TestNine|TestFive"`), five},
		{"a pattern in a command line", "func TestSix(t *testing.T) {\n\tif exec.Command(\"sh\", \"-c\", os.Args[0]+\" -test.run=^TestFive$ -test.v\").Run() != nil {\n\t\tt.Fatal()\n\t}\n}", five},
		{"a name for a helper that makes the pattern", "func child(name string) { _ = exec.Command(os.Args[0], \"-test.run=\"+name).Run() }\n\nfunc TestSix(t *testing.T) { child(\"TestFive\") }", five},
		{"a name in a table", "var children = map[string]int{\"TestFive\": 1}\n\nfunc TestSix(t *testing.T) { _ = children }", "references children, which " + five},
		{"a name in a constant", "const childName = \"TestFive\"\n\nfunc TestSix(t *testing.T) { _ = childName }", "references childName, which " + five},
		{"a name that a sum is made of", start(`"-test.run="+"TestFive"+"$"`), five},
		{"a name that a call gets, and the call is compared", strings.Replace(six, "%s", `strings.HasPrefix(t.Name(), "TestFive") == true`, 1), five},
		{"a name that a call gets, in a case", "func TestSix(t *testing.T) {\n\tswitch {\n\tcase strings.HasPrefix(t.Name(), \"TestFive\"):\n\t}\n}", five},
		{"a name in the body of a case", "func TestSix(t *testing.T) {\n\tswitch t.Name() {\n\tcase \"TestNine\":\n\t\tchild(\"TestFive\")\n\t}\n}", five},
		{"a benchmark", start(`"-test.run=^$", "-test.bench=^BenchmarkSum$"`), "references BenchmarkSum of " + file + ", which changed"},

		{"a switch over the running test's name", "func patience(t *testing.T) int {\n\tswitch t.Name() {\n\tcase \"TestNine\", (\"TestFive\"):\n\t\treturn 2\n\t}\n\treturn 1\n}\n\nfunc TestSix(t *testing.T) { _ = patience(t) }", ""},
		{"a comparison", strings.Replace(six, "%s", `t.Name() == "TestFive"`, 1), ""},
		{"a comparison, the text first", strings.Replace(six, "%s", `("TestFive") != t.Name()`, 1), ""},
		{"a sentence", "func TestSix(t *testing.T) { t.Log(\"TestFive has the rest\") }", ""},
		{"a longer name", start(`"-test.run=TestFiveMore"`), ""},
		{"a part of a name", start(`"-test.run=^Test"`), ""},
		{"the name of a helper", "func TestSix(t *testing.T) { t.Run(\"helper\", func(t *testing.T) {}) }", ""},
		{"the name of a type, and a field's", "func TestSix(t *testing.T) { _ = map[string]string{\"fake\": \"n\"} }", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tail := "\n" + c.tail + "\n"
			reasons, why := testimpact.ReachOfTestFile(shopPackage(updated+tail, nil), file, old+tail)
			if why != "" {
				t.Fatalf("the change could not be told apart: %s", why)
			}
			want := named
			if c.reason != "" {
				want = slices.Sorted(slices.Values(append(slices.Clone(named), "TestSix")))
			}
			delete(reasons, "BenchmarkSum")
			if got := slices.Sorted(maps.Keys(reasons)); !slices.Equal(got, want) {
				t.Errorf("reached %q, want %q", got, want)
			}
			if reasons["TestSix"] != c.reason {
				t.Errorf("the reason of TestSix = %q, want %q", reasons["TestSix"], c.reason)
			}
		})
	}
}

// A method of a type the test files define is followed by the name of the
// type: a test that holds a value of it names the type, or a declaration
// that leads to it. fake.Count changed its body in every case, and came,
// went or changed its signature beside it where code of the case does not
// name it on a fake.
func TestAMethodOfATestTypeIsFollowedByTheNameOfItsType(t *testing.T) {
	t.Parallel()
	const file = "e2e/shop/shop_test.go"
	const outside = "package shop_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/e2e/shop\"\n)\n\n"
	changes := map[string]string{
		"its body":      edit(t, shopTest, "return f.n", "return f.n + 1"),
		"its signature": edit(t, shopTest, "Count() int { return f.n }", "Count() int64 { return int64(f.n) }"),
		"it went":       edit(t, shopTest, "func (f *fake) Count() int { return f.n }\n", ""),
	}
	cases := []struct {
		name string
		// tail is the end of the test file in both trees, more its package's
		// other files.
		tail string
		more map[string]string
		// also are the tests reached beside TestFour, which makes a fake.
		also []string
	}{
		// Code that only shares the method's name.
		{"an interface that no fake is stored in", "func TestSix(t *testing.T) { var c interface{ Count() int }; _ = c }", nil, nil},
		{"a method of another test type", "type other struct{}\n\nfunc (other) Count() int { return 2 }\n\nfunc TestSix(t *testing.T) { _ = other{}.Count() }", nil, nil},
		{"a method of a type of the package's own code", "func TestSix(t *testing.T) { _ = (&Store{}).Count() }", nil, nil},
		{"a function of an imported package", "func TestSix(t *testing.T) { _ = strings.Count(\"a\", \"b\") }", nil, nil},
		{"a type of an imported package, by a helper", "func amount() money.Count { return 1 }\n\nfunc TestSix(t *testing.T) { _ = amount() }", nil, nil},
		{"a function of the package", "func Count() int { return 1 }\n\nfunc TestSix(t *testing.T) { _ = Count() }", nil, nil},
		{"a local variable", "func TestSix(t *testing.T) { Count := 1; _ = Count }", nil, nil},
		{"a field, and the key of a literal", "type stats struct{ Count int }\n\nfunc TestSix(t *testing.T) { s := stats{Count: 1}; _ = s.Count }", nil, nil},
		{"the name of a subtest", "func TestSix(t *testing.T) { t.Run(\"Count\", func(t *testing.T) {}) }", nil, nil},
		{"a reflection on another value", "func TestSix(t *testing.T) { _ = reflect.ValueOf(&Store{}).MethodByName(\"Count\") }", nil, nil},
		{"a type of the external test package", "", map[string]string{"ext_test.go": outside + "type other struct{}\n\nfunc (other) Count() int { return 2 }\n\nfunc TestOutside(t *testing.T) { _ = other{}.Count() }\n"}, nil},
		{"a method of another type of the external test package, whose name is the fake's", "", map[string]string{"ext_test.go": outside + "type fake struct{}\n\nfunc (fake) Count() int { return 2 }\n\nvar made = fake{}\n\nfunc TestOutside(t *testing.T) { _ = made.Count() }\n\nfunc TestApart(t *testing.T) { _ = (&shop.Store{}).Count() }\n"}, []string{"TestOutside"}},
		// Code that may hold a fake.
		{"what a helper makes, through an interface", "func made() interface{ Count() int } { return &fake{} }\n\nfunc TestSix(t *testing.T) { _ = made().Count() }", nil, []string{"TestSix"}},
		{"what a helper of a helper makes", "func made() any { return &fake{} }\n\nfunc handed() any { return made() }\n\nfunc TestSix(t *testing.T) { _ = handed() }", nil, []string{"TestSix"}},
		{"a type that embeds it, whose value a helper makes", "type wrapper struct{ *fake }\n\nfunc wrapped() wrapper { return wrapper{} }\n\nfunc TestSix(t *testing.T) { _ = wrapped().Count() }", nil, []string{"TestSix"}},
		{"a type with a field of it", "type stage struct{ c *fake }\n\nfunc TestSix(t *testing.T) { var s stage; _ = s.c.Count() }", nil, []string{"TestSix"}},
		{"a method value a helper returns", "func counter() func() int { return (&fake{}).Count }\n\nfunc TestSix(t *testing.T) { _ = counter()() }", nil, []string{"TestSix"}},
		{"a method expression in a table", "var table = []func(*fake) int{(*fake).Count}\n\nfunc TestSix(t *testing.T) { _ = table[0](nil) }", nil, []string{"TestSix"}},
		{"a table whose elements leave the type out", "var fakes = []fake{{n: 1}}\n\nfunc TestSix(t *testing.T) { for i := range fakes { _ = fakes[i].Count() } }", nil, []string{"TestSix"}},
		{"a generic helper on what another makes", "func total[C interface{ Count() int }](c C) int { return c.Count() }\n\nfunc made() *fake { return nil }\n\nfunc TestSix(t *testing.T) { _ = total(made()) }", nil, []string{"TestSix"}},
		{"a value made of a function's type alone", "func take(f fake) {}\n\nfunc zero[T any](func(T)) (z T) { return }\n\nfunc TestSix(t *testing.T) { z := zero(take); _ = z.Count() }", nil, []string{"TestSix"}},
		{"an alias of the type", "type alias = fake\n\nfunc TestSix(t *testing.T) { var a alias; _ = a.Count() }", nil, []string{"TestSix"}},
		{"a template that calls it by its name", "func value() any { return &fake{} }\n\nfunc TestSix(t *testing.T) { _ = template.Must(template.New(\"\").Parse(\"{{.Count}}\")).Execute(io.Discard, value()) }", nil, []string{"TestSix"}},
		{"a channel of it", "func stream() chan *fake { return nil }\n\nfunc TestSix(t *testing.T) { _ = (<-stream()).Count() }", nil, []string{"TestSix"}},
		{"an interface whose method returns it", "type maker interface{ make() *fake }\n\nfunc with(m maker) int { return m.make().Count() }\n\nfunc TestSix(t *testing.T) { _ = with(nil) }", nil, []string{"TestSix"}},
		{"another test file's helper", "", map[string]string{"made_test.go": "package shop\n\nimport \"testing\"\n\nfunc made() any { return &fake{} }\n\nfunc TestSix(t *testing.T) { _ = made() }\n"}, []string{"TestSix"}},
		{"the external test package, by an alias", "", map[string]string{"export_test.go": "package shop\n\ntype Fake = fake\n", "ext_test.go": outside + "func TestOutside(t *testing.T) { _ = (&shop.Fake{}).Count() }\n"}, []string{"TestOutside"}},
		{"the external test package, by a helper", "", map[string]string{"export_test.go": "package shop\n\nfunc Made() interface{ Count() int } { return &fake{} }\n", "ext_test.go": outside + "func TestOutside(t *testing.T) { _ = shop.Made().Count() }\n"}, []string{"TestOutside"}},
	}
	for _, c := range cases {
		for what, changed := range changes {
			t.Run(c.name+", "+what, func(t *testing.T) {
				t.Parallel()
				tail := "\n" + c.tail + "\n"
				reasons, why := testimpact.ReachOfTestFile(shopPackage(changed+tail, c.more), file, shopTest+tail)
				if why != "" {
					t.Fatalf("the change could not be told apart: %s", why)
				}
				want := append([]string{"TestFour"}, c.also...)
				slices.Sort(want)
				if got := slices.Sorted(maps.Keys(reasons)); !slices.Equal(got, want) {
					t.Errorf("reached %q, want %q", got, want)
				}
			})
		}
	}
}

// A method that did not change, and names what did, is on the way to it by
// the name of its type as well.
func TestAMethodOfATestTypeThatNamesAChangeIsFollowedByTheNameOfItsType(t *testing.T) {
	t.Parallel()
	const file = "e2e/shop/shop_test.go"
	const tail = `
type crate struct{}

func (crate) Size() int { return helper() }

func packed() any { return crate{} }

func TestSix(t *testing.T) { _ = packed() }

func TestSeven(t *testing.T) { _ = len(t.Name()) + shelf.Size() }

func TestEight(t *testing.T) { _ = reflect.ValueOf(crate{}).MethodByName("Size") }
`
	old, updated := shopTest+tail, edit(t, shopTest, "func helper() int { return 1 }", "func helper() int { return 2 }")+tail
	reasons, why := testimpact.ReachOfTestFile(shopPackage(updated, nil), file, old)
	if why != "" {
		t.Fatalf("the change could not be told apart: %s", why)
	}
	if got, want := slices.Sorted(maps.Keys(reasons)), []string{"TestEight", "TestOne", "TestSix", "TestThree", "TestTwo"}; !slices.Equal(got, want) {
		t.Errorf("reached %q, want %q: TestSeven names a Size of another package's type", got, want)
	}
	if got, want := reasons["TestSix"], "references packed, which references crate.Size, which references helper of "+file+", which changed"; got != want {
		t.Errorf("the reason of TestSix = %q, want %q", got, want)
	}
}

// Whose method it is cannot be told by the name of a type that is, or may
// be, one of the package's non-test code too: a value of such a type may
// come from any code.
func TestAMethodOfATypeThatMayBeTheNonTestCodesReachesThePackage(t *testing.T) {
	t.Parallel()
	const file = "e2e/shop/shop_test.go"
	count := []string{shopTest, edit(t, shopTest, "return f.n", "return f.n + 1")}
	helper := []string{shopTest, edit(t, shopTest, "func helper() int { return 1 }", "func helper() int { return 2 }")}
	cases := []struct {
		name string
		// change is the test file at the map's commit and in the tree under
		// test, tail the end of both.
		change []string
		tail   string
		more   map[string]string
		why    string // part of why
	}{
		{
			"a type the package's own code declares, under a name the external test package gives one too",
			[]string{
				"package shop\n\nfunc (c *Cart) Count() int { return 1 }\n",
				"package shop\n\nfunc (c *Cart) Count() int { return 2 }\n",
			}, "",
			map[string]string{"cart.go": "package shop\n\ntype Cart struct{}\n", "ext_test.go": "package shop_test\n\ntype Cart struct{}\n"},
			"Cart.Count is a method of Cart, which the package's non-test code declares",
		},
		{
			"a type the package's own code declares, under a name the external test package gives an alias",
			[]string{
				"package shop\n\nfunc (c *Cart) Count() int { return 1 }\n",
				"package shop\n\nfunc (c *Cart) Count() int { return 2 }\n",
			}, "",
			map[string]string{"cart_gen.go": "package shop\n\ntype (\n\tCart struct{}\n)\n", "ext_test.go": "package shop_test\n\ntype Cart = int\n"},
			"Cart.Count is a method of Cart, which the package's non-test code declares",
		},
		{
			"a type no file declares, as one of generated code no commit holds",
			[]string{
				"package shop\n\nfunc (r *Row) Count() int { return 1 }\n",
				"package shop\n\nfunc (r *Row) Count() int { return 2 }\n",
			}, "", nil,
			"Row.Count is a method of Row, which the package's non-test code declares",
		},
		{
			"such a type, under a name the external test package gives one too",
			[]string{
				"package shop\n\nfunc (r *Row) Count() int { return 1 }\n",
				"package shop\n\nfunc (r *Row) Count() int { return 2 }\n",
			}, "",
			map[string]string{"ext_test.go": "package shop_test\n\ntype Row struct{}\n"},
			"Row.Count is a method of Row, which the package's non-test code declares",
		},
		{
			"such a type, and the method went",
			[]string{"package shop\n\nfunc (r *Row) Count() int { return 1 }\n", "package shop\n"}, "",
			map[string]string{"ext_test.go": "package shop_test\n\ntype Row struct{}\n"},
			"Row.Count is a method of Row, which the package's non-test code declares",
		},
		{
			"such a type, by a method that names what changed",
			helper, "func (r *Row) Label() int { return outer() }",
			map[string]string{"ext_test.go": "package shop_test\n\ntype Row struct{}\n"},
			"Row.Label is a method of Row, which the package's non-test code declares and may call through an interface, and references outer",
		},
		{
			"a type the package's own code declares on one system, and a test file on the others",
			[]string{
				"package shop\n\nfunc (c *Cart) Count() int { return 1 }\n",
				"package shop\n\nfunc (c *Cart) Count() int { return 2 }\n",
			}, "",
			map[string]string{"cart_linux.go": "package shop\n\ntype Cart struct{}\n", "cart_test.go": "//go:build !linux\n\npackage shop\n\ntype Cart struct{}\n"},
			"Cart.Count is a method of Cart, which the package's non-test code declares",
		},
		{
			"an alias of a type of the package's own code",
			[]string{
				"package shop\n\ntype mine = Store\n\nfunc (m *mine) Count() int { return 1 }\n",
				"package shop\n\ntype mine = Store\n\nfunc (m *mine) Count() int { return 2 }\n",
			}, "", nil,
			"mine.Count is a method of mine, which is or was an alias",
		},
		{
			"an alias on one system, and on the others a type, in a file after its own",
			[]string{
				"package shop\n\nfunc (c *Cart) Count() int { return 1 }\n",
				"package shop\n\nfunc (c *Cart) Count() int { return 2 }\n",
			}, "",
			map[string]string{"cart_linux_test.go": "package shop\n\ntype Cart = Store\n", "cart_test.go": "//go:build !linux\n\npackage shop\n\ntype Cart struct{}\n"},
			"Cart.Count is a method of Cart, which is or was an alias",
		},
		{
			"an alias on one system, and on the others a type, in a file before its own",
			[]string{
				"package shop\n\nfunc (c *Cart) Count() int { return 1 }\n",
				"package shop\n\nfunc (c *Cart) Count() int { return 2 }\n",
			}, "",
			map[string]string{"cart_linux_test.go": "package shop\n\ntype Cart = Store\n", "bare_test.go": "//go:build !linux\n\npackage shop\n\ntype Cart struct{}\n"},
			"Cart.Count is a method of Cart, which is or was an alias",
		},
		{
			"a type another test file declares, and a file of the package that does not parse may",
			[]string{
				"package shop\n\nfunc (c *Cart) Count() int { return 1 }\n",
				"package shop\n\nfunc (c *Cart) Count() int { return 2 }\n",
			}, "",
			map[string]string{"broken.go": "package shop\n\nfunc broken( {\n", "cart_test.go": "package shop\n\ntype Cart struct{}\n"},
			"Cart.Count is a method of Cart, which the package's non-test code declares",
		},
		{
			"an alias of a type of the package's own code, under a name the external test package gives a type",
			[]string{
				"package shop\n\ntype mine = Store\n\nfunc (m *mine) Count() int { return 1 }\n",
				"package shop\n\ntype mine = Store\n\nfunc (m *mine) Count() int { return 2 }\n",
			}, "",
			map[string]string{"ext_test.go": "package shop_test\n\ntype mine struct{}\n"},
			"mine.Count is a method of mine, which is or was an alias",
		},
		{
			"a method of the package's own type that names what changed",
			helper, "func (s *Store) Label() int { return outer() }\n\nfunc TestSix(t *testing.T) { _ = Describe(&Store{}) }", nil,
			"Store.Label is a method of Store, which the package's non-test code declares and may call through an interface, and references outer, which references helper of the changed file",
		},
		{
			"a method of the package's own type that hands out a fake",
			count, "func (s *Store) Counter() Counter { return &fake{} }\n\nfunc TestSix(t *testing.T) { _ = CounterOf(&Store{}).Count() }",
			map[string]string{"counter.go": "package shop\n\ntype Counter interface{ Count() int }\n\nfunc CounterOf(v any) Counter { return v.(interface{ Counter() Counter }).Counter() }\n"},
			"Store.Counter is a method of Store, which the package's non-test code declares and may call through an interface, and references fake.Count of the changed file",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tail := "\n" + c.tail + "\n"
			reasons, why := testimpact.ReachOfTestFile(shopPackage(c.change[1]+tail, c.more), file, c.change[0]+tail)
			if !strings.Contains(why, c.why) {
				t.Errorf("why = %q, want it to hold %q (reached %q)", why, c.why, slices.Sorted(maps.Keys(reasons)))
			}
		})
	}
}

// A type of the external test package is its own, though the package's code
// has one of that name: a method of it that changed, and one that names what
// did.
func TestAMethodOfATypeOfTheExternalTestPackageIsFollowedByItsName(t *testing.T) {
	t.Parallel()
	const file = "e2e/shop/ext_test.go"
	const ext = "package shop_test\n\nimport \"testing\"\n\nfunc (Store) Count() int { return size() }\n\nfunc size() int { return 1 }\n\nfunc TestOutside(t *testing.T) { _ = Store{}.Count() }\n\nfunc TestApart(t *testing.T) {}\n"
	for what, updated := range map[string]string{
		"the method":    edit(t, ext, "return size()", "return size() + 1"),
		"what it names": edit(t, ext, "return 1", "return 2"),
	} {
		more := map[string]string{"ext_test.go": updated, "types_test.go": "package shop_test\n\ntype Store struct{}\n"}
		reasons, why := testimpact.ReachOfTestFile(shopPackage(shopTest, more), file, ext)
		if got, want := slices.Sorted(maps.Keys(reasons)), []string{"TestOutside"}; why != "" || !slices.Equal(got, want) {
			t.Errorf("%s changed: reached %q (why %q), want %q", what, got, why, want)
		}
	}
}

// shopChange plans the change between two trees of the package e2e/shop, each
// given as the texts of its files by their names, and returns the tests it
// picks, sorted, each with its reason. A name with a slash is a file's path.
// The map holds the tests of the first tree, none of which executed a function
// of the package's own code.
func shopChange(t *testing.T, old, updated map[string]string) ([]string, map[string]string) {
	t.Helper()
	trees, tests := [2]map[string]string{{}, {}}, [2][]string{}
	for at, files := range []map[string]string{old, updated} {
		for name, text := range files {
			if strings.Contains(name, "/") {
				trees[at][name] = text
				continue
			}
			trees[at]["e2e/shop/"+name] = text
			if strings.HasSuffix(name, "_test.go") {
				tests[at] = append(tests[at], testimpact.TestsOf([]byte(text))...)
			}
		}
	}
	var recs []testimpact.Recorded
	for _, name := range tests[0] {
		recs = append(recs, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/shop", Name: name, Passed: true, Millis: 100}})
	}
	plan := selectPlan(t, testimpact.Input{
		Config:  fixtureConfig(t),
		Map:     testimpact.Build("c0", "e2e", nil, recs, map[string]testimpact.Package{"e2e/shop": {}}),
		Tests:   map[string][]string{"e2e/shop": tests[1]},
		Source:  source{old: trees[0], updated: trees[1]},
		Changes: differing(trees[0], trees[1], trees[0]),
	})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	got, reasons := picked(plan)
	slices.Sort(got)
	return got, reasons
}

// The package e2e/shop of the cases of an alias: a Real counts 0, as the Store
// in it does, unless a method that a test file declares is nearer.
const (
	countShop  = "package shop\n\ntype Store struct{}\n\nfunc (Store) Count() int { return 0 }\n\ntype Cart struct{ Store }\n"
	countTests = "package shop\n\nimport \"testing\"\n\ntype Real struct{ Cart }\n\nfunc TestReal(t *testing.T) {\n\tvar r Real\n\tif got := r.Count(); got != 19 {\n\t\tt.Errorf(\"it counts %d\", got)\n\t}\n}\n\nfunc TestApart(t *testing.T) {}\n"
	countFake  = "\nfunc (Fake) Count() int { return 19 }\n"
)

// A method that a test file declares on an alias is one of the type the alias
// stands for, and code that holds a value of that names no alias. Where the
// name is an alias no more, the other type has lost the method: TestReal fails,
// and names neither the alias nor what became of it.
func TestAMethodDeclaredOnWhatWasAnAliasReachesThePackage(t *testing.T) {
	t.Parallel()
	const (
		none  = "package shop\n"
		alias = "package shop\n\ntype Fake = Real\n"
		own   = "package shop\n\ntype Fake struct{}\n"
	)
	cases := []struct {
		name string
		// old and updated are the package's files in the two trees, beside
		// shop.go and real_test.go where they give none of that name.
		old, updated map[string]string
	}{
		{
			"the alias became a type, which has the method now",
			map[string]string{"fake_test.go": alias, "count_test.go": none + countFake},
			map[string]string{"fake_test.go": own, "count_test.go": none + countFake},
		},
		{
			"the alias became a type, and the method went from its file",
			map[string]string{"fake_test.go": alias + countFake},
			map[string]string{"fake_test.go": own},
		},
		{
			"the alias became a type, and the method went from another file",
			map[string]string{"fake_test.go": alias, "count_test.go": none + countFake},
			map[string]string{"fake_test.go": own, "count_test.go": none},
		},
		{
			"the alias went with its file, and a type of its name came with another",
			map[string]string{"fake_test.go": alias, "count_test.go": none + countFake},
			map[string]string{"own_test.go": own, "count_test.go": none + countFake},
		},
		{
			"an alias of an alias became a type",
			map[string]string{"fake_test.go": "package shop\n\ntype Fake = (middle)\n\ntype middle = Real\n", "count_test.go": none + countFake},
			map[string]string{"fake_test.go": "package shop\n\ntype Fake struct{}\n\ntype middle = Real\n", "count_test.go": none + countFake},
		},
		{
			"what an alias stands for was an alias, and became a type",
			map[string]string{"fake_test.go": "package shop\n\ntype Fake = middle\n\ntype middle = Real\n", "count_test.go": none + countFake},
			map[string]string{"fake_test.go": "package shop\n\ntype Fake = middle\n\ntype middle struct{}\n", "count_test.go": none + countFake},
		},
		{
			"an alias of a pointer became a type",
			map[string]string{"fake_test.go": "package shop\n\ntype Fake = *(Real)\n", "count_test.go": none + countFake},
			map[string]string{"fake_test.go": own, "count_test.go": none + countFake},
		},
		{
			"an alias of the package's own code went with the method, and a test file defines a type of its name",
			map[string]string{"shop.go": countShop + "\ntype Fake = Cart\n", "count_test.go": none + countFake},
			map[string]string{"fake_test.go": own, "count_test.go": none},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var trees [2]map[string]string
			for at, files := range []map[string]string{c.old, c.updated} {
				trees[at] = map[string]string{"shop.go": countShop, "real_test.go": countTests}
				maps.Copy(trees[at], files)
			}
			got, reasons := shopChange(t, trees[0], trees[1])
			if want := []string{"TestApart", "TestReal"}; !slices.Equal(got, want) {
				t.Fatalf("picked %q, want %q", got, want)
			}
			if part := "Fake.Count is a method of Fake, which is or was an alias"; !strings.Contains(reasons["TestReal"], part) {
				t.Errorf("reason %q, want one that holds %q", reasons["TestReal"], part)
			}
		})
	}
}

// The compiler refuses a method on some aliases: such a name had none when it
// was one. The method of the type it became is new, and reaches the tests that
// name the type, as it does where something else had an alias of its name.
func TestAMethodOfWhatWasAnAliasWithoutMethodsIsFollowedByTheNameOfItsType(t *testing.T) {
	t.Parallel()
	const own = "package shop\n\ntype Fake struct{}\n\nfunc (Fake) Count() int { return 19 }\n"
	money := map[string]string{"libs/money/money.go": "package money\n\ntype Kind struct{}\n", "money_test.go": "package shop\n\nimport \"example.com/repo/libs/money\"\n\nvar _ money.Kind\n"}
	box := map[string]string{"box_test.go": "package shop\n\ntype box[T any] struct{}\n"}
	cases := []struct {
		name string
		// old and updated are files of the two trees, and more of both.
		old, updated, more map[string]string
	}{
		{"of another package's type", map[string]string{"fake_test.go": "package shop\n\nimport \"example.com/repo/libs/money\"\n\ntype Fake = money.Kind\n"}, map[string]string{"fake_test.go": own}, money},
		{"of a pointer to one", map[string]string{"fake_test.go": "package shop\n\nimport \"example.com/repo/libs/money\"\n\ntype Fake = *money.Kind\n"}, map[string]string{"fake_test.go": own}, money},
		{"of an instantiated type", map[string]string{"fake_test.go": "package shop\n\ntype Fake = box[int]\n"}, map[string]string{"fake_test.go": own}, box},
		{"of a type literal", map[string]string{"fake_test.go": "package shop\n\ntype Fake = struct{}\n"}, map[string]string{"fake_test.go": own}, nil},
		{"with type parameters", map[string]string{"fake_test.go": "package shop\n\ntype Fake[T any] = bare\n"}, map[string]string{"fake_test.go": "package shop\n\ntype Fake[T any] struct{}\n\nfunc (Fake[T]) Count() int { return 19 }\n"}, map[string]string{"bare_test.go": "package shop\n\ntype bare struct{}\n"}},
		{
			"of another package that has the package's name",
			map[string]string{"fake_test.go": "package shop\n", "libs/shop/shop_test.go": "package shop\n\ntype Real struct{}\n\ntype Fake = Real\n"},
			map[string]string{"fake_test.go": "package shop\n\nfunc (Fake) Count() int { return 19 }\n", "libs/shop/shop_test.go": "package shop\n\ntype Real struct{}\n"},
			map[string]string{"type_test.go": "package shop\n\ntype Fake struct{}\n"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var trees [2]map[string]string
			for at, files := range []map[string]string{c.old, c.updated} {
				names := "var f Fake"
				if strings.Contains(files["fake_test.go"], "Fake[T any]") {
					names = "var f Fake[int]"
				}
				trees[at] = map[string]string{
					"shop.go": countShop,
					"real_test.go": strings.Replace(countTests, "got != 19", "got != 0", 1) +
						"\nfunc TestFake(t *testing.T) {\n\t" + names + "\n\tif _, ok := any(f).(interface{ Count() int }); ok {\n\t\tt.Error(\"it counts\")\n\t}\n}\n",
				}
				maps.Copy(trees[at], files)
				maps.Copy(trees[at], c.more)
			}
			got, reasons := shopChange(t, trees[0], trees[1])
			if want := []string{"TestFake"}; !slices.Equal(got, want) {
				t.Errorf("picked %q (%q), want %q", got, reasons, want)
			}
		})
	}
}

// A landing since the map's commit that made an alias a type is judged alike,
// for which records are older than their code: a migration of the change picks
// those tests again.
func TestALandingThatMadeAnAliasATypeLeavesNoRecordOfThePackageNew(t *testing.T) {
	t.Parallel()
	const file, migration = "e2e/shop/fake_test.go", "db/migrations/team/2.sql"
	old := map[string]string{"e2e/shop/shop.go": countShop, "e2e/shop/real_test.go": countTests + countFake, file: "package shop\n\ntype Fake = Real\n"}
	updated := maps.Clone(old)
	updated[file], updated[migration] = "package shop\n\ntype Fake struct{}\n", "CREATE TABLE marks (id int PRIMARY KEY);\n"
	var recs []testimpact.Recorded
	for _, name := range []string{"TestApart", "TestReal"} {
		recs = append(recs, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/shop", Name: name, Passed: true}})
	}
	plan := selectPlan(t, testimpact.Input{
		Config:  exampleConfig(t),
		Map:     testimpact.Build("c0", "e2e", nil, recs, map[string]testimpact.Package{"e2e/shop": {}}),
		Tests:   map[string][]string{"e2e/shop": {"TestApart", "TestReal"}},
		Source:  source{old: old, updated: updated},
		Changes: []testimpact.Change{{Path: migration, Status: 'A'}},
		Since:   []testimpact.Change{{Path: file, Status: 'M'}},
	})
	got, reasons := picked(plan)
	slices.Sort(got)
	if want := []string{"TestApart", "TestReal"}; !slices.Equal(got, want) {
		t.Errorf("picked %q (%q), want %q", got, reasons, want)
	}
}

// The package and its external test package may each declare a name. Where the
// package's changed, the other's is code that may name it, like any other; the
// package's code can name nothing of the external test package.
func TestWhatHasAChangedNameInTheOtherTestPackageIsFollowed(t *testing.T) {
	t.Parallel()
	const (
		one     = "package shop\n\ntype Fake struct{}\n\nfunc (Fake) Count() int { return 1 }\n"
		outside = "package shop_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/e2e/shop\"\n)\n\nfunc TestApart(t *testing.T) {}\n\n"
		counts  = "func (Fake) Count() int { return shop.Fake{}.Count() }\n\n"
		real    = "func TestReal(t *testing.T) {\n\tif got := made.Count(); got != 1 {\n\t\tt.Errorf(\"it counts %d\", got)\n\t}\n}\n"
	)
	cases := []struct {
		name string
		// old are the package's test files at the map's commit, and edit is
		// what of one of them the change replaces, and by what.
		old  map[string]string
		edit [2]string
		want []string
	}{
		{
			"a method, which the other package declares on an alias",
			map[string]string{"fake_test.go": one, "ext_test.go": outside + "type kind struct{}\n\nvar made kind\n\ntype Fake = kind\n\n" + counts + real},
			[2]string{"return 1", "return 2"}, []string{"TestApart", "TestReal"},
		},
		{
			"a method, which the other package declares on a type of its own",
			map[string]string{"fake_test.go": one, "ext_test.go": outside + "type Fake struct{}\n\nvar made Fake\n\n" + counts + real},
			[2]string{"return 1", "return 2"}, []string{"TestReal"},
		},
		{
			"a function, which a variable of its name calls as the process starts",
			map[string]string{"export_test.go": "package shop\n\nfunc Default() int { return 1 }\n", "ext_test.go": outside + "var Default = shop.Default()\n\nfunc TestOther(t *testing.T) {}\n"},
			[2]string{"{ return 1 }", "{ panic(\"no default\") }"}, []string{"TestApart", "TestOther"},
		},
		{
			"a method of the external test package, which the package declares on an alias",
			map[string]string{"fake_test.go": "package shop\n\ntype Fake = Cart\n\nfunc (Fake) Count() int { return 0 }\n", "ext_test.go": outside + "type Fake struct{ shop.Store }\n\nvar made Fake\n\nfunc (Fake) Count() int { return 1 }\n\n" + real},
			[2]string{"return 1", "return 2"}, []string{"TestReal"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := maps.Clone(c.old)
			old["shop.go"] = countShop
			updated := maps.Clone(old)
			for name, text := range old {
				updated[name] = strings.Replace(text, c.edit[0], c.edit[1], 1)
			}
			if got, reasons := shopChange(t, old, updated); !slices.Equal(got, c.want) {
				t.Errorf("picked %q (%q), want %q", got, reasons, c.want)
			}
		})
	}
}

// Where a test comes to a changed declaration by two ways, its reason tells the
// one of the helper that the test files declare first, and where it names two of
// them, the first by name.
func TestTheReasonOfAChangedDeclarationTellsTheFirstOfTwoWays(t *testing.T) {
	t.Parallel()
	const file = "e2e/shop/shop_test.go"
	text := func(value string) string {
		return shopTest + `
func alpha() int { return ` + value + ` }

func omega() int { return ` + value + ` }

func callsOmega() int { return omega() }

func callsAlpha() int { return alpha() }

func TestSix(t *testing.T) { _ = callsAlpha() + callsOmega() }

func TestSeven(t *testing.T) { _ = omega() + alpha() }
`
	}
	reasons, why := testimpact.ReachOfTestFile(shopPackage(text("2"), nil), file, text("1"))
	want := map[string]string{
		"TestSix":   "references callsOmega, which references omega of " + file + ", which changed",
		"TestSeven": "references alpha of " + file + ", which changed",
	}
	if why != "" || !maps.Equal(reasons, want) {
		t.Errorf("reached %q, why %q, want %q", reasons, why, want)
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
			"a file of the package that does not parse has a //go:linkname directive",
			shopTest, changedHelper, map[string]string{"link.go": "package shop\n\nimport _ \"unsafe\"\n\n//go:linkname now runtime.nanotime\nfunc now( int64\n"},
			"e2e/shop/link.go of the package has a //go:linkname directive",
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

// selectShop selects over a map of the five tests of shopTest, and of TestSix
// where old has it, for a change to the test file e2e/shop/shop_test.go, old
// at the map's commit and new in the tree under test, that has the status
// given.
func selectShop(t *testing.T, old, updated string, status byte) ([]string, map[string]string) {
	t.Helper()
	const file = "e2e/shop/shop_test.go"
	tests := []string{"TestFive", "TestFour", "TestOne", "TestThree", "TestTwo"}
	if strings.Contains(old, "func TestSix(") {
		tests = append(tests, "TestSix")
	}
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
	const starts = "\nfunc TestSix(t *testing.T) { _ = exec.Command(os.Args[0], \"-test.run=^TestFive$\").Run() }\n"
	const names = "\nvar slow = []string{\"TestFive\"}\n\nfunc TestSix(t *testing.T) { _ = slices.Contains(slow, t.Name()) }\n"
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
			"a test alone, which another starts in a child process",
			shopTest + starts, edit(t, shopTest, "func TestFive(t *testing.T) {}", "func TestFive(t *testing.T) { t.Log() }") + starts, 'M',
			[]string{"TestFive", "TestSix"},
			"TestSix: references TestFive of e2e/shop/shop_test.go, which changed",
		},
		{
			"a test alone, which another only names",
			shopTest + names, edit(t, shopTest, "func TestFive(t *testing.T) {}", "func TestFive(t *testing.T) { t.Log() }") + names, 'M',
			[]string{"TestFive"},
			"TestFive: its test function changed in e2e/shop/shop_test.go",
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
