// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/forgecart/test-impact"
)

// manyTests is a package of tests that all hold a database: a test file
// whose init function and TestMain every test runs first, a method of a
// test file one test calls, and as many tests as given, each with a helper
// of its own. It returns the map of its tests, built over dbFixture's
// catalog, and the tree.
func manyTests(count int) (*testimpact.Map, textSource) {
	var tests, helpers strings.Builder
	tests.WriteString("package db\n\nfunc TestFills(t *testing.T) { var k kit; k.Fill() }\n\nfunc TestQuiet(t *testing.T) {}\n")
	recorded := []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/db", Name: "TestFills", Passed: true, DB: &testimpact.DBUse{}}},
		{Test: testimpact.Test{Package: "e2e/db", Name: "TestQuiet", Passed: true, DB: &testimpact.DBUse{}}},
	}
	helpers.WriteString("package db\n")
	for i := range count {
		name := fmt.Sprintf("TestCase%03d", i)
		_, _ = fmt.Fprintf(&tests, "\nfunc %s(t *testing.T) { helper%03d(t) }\n", name, i)
		_, _ = fmt.Fprintf(&helpers, "\nfunc helper%03d(t *testing.T) { prepare(); helper%03d(t) }\n", i, (i+1)%count)
		recorded = append(recorded, testimpact.Recorded{Test: testimpact.Test{Package: "e2e/db", Name: name, Passed: true, DB: &testimpact.DBUse{}}})
	}
	tree := textSource{
		"e2e/db/kit_test.go": "package db\n\nvar rows = []string{\"INSERT INTO actors VALUES (1)\"}\n\n" +
			"func init() { register(prepare) }\n\nfunc prepare() { exec(\"DELETE FROM watched\") }\n\n" +
			"type kit struct{}\n\nfunc (kit) Fill() { exec(\"INSERT INTO tasks VALUES (1)\") }\n\n" +
			"func TestMain(m *testing.M) { start(rows) }\n",
		"e2e/db/cases_test.go":   tests.String(),
		"e2e/db/helpers_test.go": helpers.String(),
	}
	fixture, _ := dbFixture()
	m := testimpact.Build("c0", "e2e", nil, recorded, nil)
	m.Catalog = fixture.Catalog
	return m, tree
}

// Every test of a package takes what its TestMain and init functions name,
// and a test's helpers can name most of the package's test files. Each is
// read once for the whole package, not again for every test: a package of
// 756 tests and 43 test files with an init function or TestMain kept the
// recording of the map busy for hours.
func TestATestFilesInitAndTestMainAreReadOnceForEveryTest(t *testing.T) {
	t.Parallel()
	const count = 60
	m, tree := manyTests(count)
	walks := testimpact.NameUseWalks(fixtureConfig(t), m, tree)
	for _, test := range m.Tests {
		if test.Name == "TestFills" {
			continue
		}
		// TestQuiet runs only what every test runs: TestMain and init.
		if got, want := test.DB.Named, []string{"table public.actors", "table public.watched"}; !slices.Equal(got, want) {
			t.Errorf("%s names %q, want %q", test.Name, got, want)
		}
	}
	// One walk from each test function, and one for what every test runs
	// first.
	if got, want := walks, count+2+1; got != want {
		t.Errorf("walks of the text = %d, want %d", got, want)
	}
}

func TestAMethodOfATestFileIsFoundOnAValueOfItsType(t *testing.T) {
	t.Parallel()
	m, tree := manyTests(3)
	testimpact.NameUse(fixtureConfig(t), m, tree)
	for _, test := range m.Tests {
		if test.Name != "TestFills" {
			continue
		}
		if got, want := test.DB.Named, []string{"table public.actors", "table public.tasks", "table public.watched"}; !slices.Equal(got, want) {
			t.Errorf("TestFills names %q, want %q", got, want)
		}
		return
	}
	t.Fatalf("the map holds no TestFills: %+v", m.Tests)
}

// goFile is the text of a Go file of the package pkg: the imports that body
// names, of these few packages, and body.
func goFile(pkg, body string) string {
	var imports strings.Builder
	for _, at := range []string{"fmt", "os", "reflect", "testing", "time", "example.com/repo/e2e/shop", "example.com/repo/libs/names", "example.com/repo/libs/pg"} {
		if name := path.Base(at); name != pkg && strings.Contains(body, name+".") {
			_, _ = fmt.Fprintf(&imports, "import %q\n", at)
		}
	}
	return "package " + pkg + "\n\n" + imports.String() + "\n" + body
}

// shopCode is the code of the package e2e/shop, whose tests the cases below
// are, but where a case has its own.
const shopCode = `type Runner interface{ Run() }

type Store struct{ table, actors string }

func (s *Store) Load() string { return s.table }

const table = "holds"

var registered []Runner

func Register(r Runner) bool { registered = append(registered, r); return true }

func RunRegistered() {
	for _, r := range registered {
		r.Run()
	}
}

func Drive(value any) {
	if r, ok := value.(Runner); ok {
		r.Run()
	}
	if s, ok := value.(interface{ settle() }); ok {
		s.settle()
	}
}
`

// methodCase is a package whose test files name objects of the database in
// methods, with the tables that the text of each test names. The files are
// those of e2e/shop, by name, or by path where they lie elsewhere.
type methodCase struct {
	name        string
	files, want map[string]string
}

// methodCases are packages that compile: what a test of one sends when it
// runs is among what it names.
var methodCases = []methodCase{
	{
		"a method is not reached by a parameter, a variable, a field, a function or a constant of its name, nor they by the method",
		map[string]string{"a_test.go": goFile("shop", `type shelf struct{}

func (shelf) ready() { pg.Exec("DELETE FROM actors") }

func (shelf) limit() { pg.Exec("DELETE FROM tasks") }

func (shelf) clean() { pg.Exec("DELETE FROM audit") }

const limit = "DELETE FROM lonely"

func clean() { pg.Exec("DELETE FROM watched") }

type options struct{ ready, clean string }

type cleaner interface{ clean() }

func label(ready, clean string) string { return ready }

func TestParameter(t *testing.T) { label("x", "y") }

func TestVariable(t *testing.T) { ready := 1; _ = ready }

func TestField(t *testing.T) { _ = options{ready: "x"}.ready }

func TestInterface(t *testing.T) { var c cleaner; _ = c }

func TestFunction(t *testing.T) { clean(); pg.Exec(limit) }

func TestMethod(t *testing.T) { shelf{}.ready(); shelf{}.limit(); shelf{}.clean() }
`)},
		map[string]string{"TestParameter": "", "TestVariable": "", "TestField": "", "TestInterface": "", "TestFunction": "lonely watched", "TestMethod": "actors audit tasks"},
	},
	{
		"one of two types with a method of the name",
		map[string]string{"a_test.go": goFile("shop", `type counter interface{ count() }

type fake struct{}

func (fake) count() { pg.Exec("DELETE FROM actors") }

type other struct{}

func (*other) count() { pg.Exec("DELETE FROM tasks") }

func each(counters ...counter) {
	for _, c := range counters {
		c.count()
	}
}

func made() counter { return &other{} }

func TestVariable(t *testing.T) { f := fake{}; f.count() }

func TestInterface(t *testing.T) { each(&other{}) }

func TestResult(t *testing.T) { made().count() }

func TestBoth(t *testing.T) { each(fake{}, made()) }

type world struct {
	rows  int
	store fake
}

func TestInAField(t *testing.T) { var w world; w.store.count() }

func TestInAMap(t *testing.T) { map[string]counter{"one": &other{}}["one"].count() }

func counted() { fake{}.count() }

func TestByAVariableFirst(t *testing.T) { count := 1; _ = count; counted() }

func TestNeither(t *testing.T) { each() }
`)},
		map[string]string{"TestByAVariableFirst": "actors", "TestVariable": "actors", "TestInterface": "tasks", "TestResult": "tasks", "TestBoth": "actors tasks", "TestInAField": "actors", "TestInAMap": "tasks", "TestNeither": ""},
	},
	{
		"a type that is embedded, in a struct, by its pointer, and in a type of a function",
		map[string]string{"a_test.go": goFile("shop", `type fake struct{}

func (fake) count() { pg.Exec("DELETE FROM actors") }

type outer struct{ *fake }

type outest struct{ outer }

func TestEmbedded(t *testing.T) { outest{outer{&fake{}}}.count() }

func made() (o outest) { return o }

func TestPromoted(t *testing.T) { _ = made().outer.fake; made().outer.show() }

func (outer) show() { pg.Exec("DELETE FROM tasks") }

func TestLocal(t *testing.T) {
	type local struct{ fake }
	local{}.count()
}
`)},
		map[string]string{"TestEmbedded": "actors", "TestPromoted": "tasks", "TestLocal": "actors"},
	},
	{
		"a method value, a method expression and a function that holds one",
		map[string]string{"a_test.go": goFile("shop", `type fake struct{}

func (fake) count() { pg.Exec("DELETE FROM actors") }

func (*fake) clear() { pg.Exec("DELETE FROM tasks") }

var steps = []func(){fake{}.count}

func TestValue(t *testing.T) { run := (&fake{}).clear; run() }

func TestExpression(t *testing.T) { fake.count(fake{}); (*fake).clear(&fake{}) }

func TestTable(t *testing.T) { steps[0]() }
`)},
		map[string]string{"TestValue": "tasks", "TestExpression": "actors tasks", "TestTable": "actors"},
	},
	{
		"constants without a type and a value, which repeat those of the last one that has them",
		map[string]string{"a_test.go": goFile("shop", `type rule int

func (rule) clear() { pg.Exec("DELETE FROM actors") }

type other int

func (other) clear() { pg.Exec("DELETE FROM audit") }

const (
	plain       = iota
	keyed  rule = iota
	named
	_
	last
	apart other = iota
	next
)

const (
	first = "DELETE FROM tasks"
	second
)

func TestNamed(t *testing.T) { named.clear() }

func TestLast(t *testing.T) { last.clear() }

func TestNext(t *testing.T) { next.clear() }

func TestText(t *testing.T) { pg.Exec(second) }

func TestOfTheCode(t *testing.T) { pg.Exec("DELETE FROM " + kept) }

func TestNeither(t *testing.T) { _ = plain }
`), "held.go": "package shop\n\nconst (\n\tHeld = \"holds\"\n\tkept\n)\n"},
		map[string]string{"TestNamed": "actors", "TestLast": "actors", "TestNext": "audit", "TestText": "tasks", "TestOfTheCode": "holds", "TestNeither": ""},
	},
	{
		"generic types and functions",
		map[string]string{"a_test.go": goFile("shop", `type counter interface{ count() }

type box[T any] struct{ value T }

func (b box[T]) count() { pg.Exec("DELETE FROM actors") }

type pair[K comparable, V any] struct{}

func (p *pair[K, V]) count() { pg.Exec("DELETE FROM tasks") }

func each[T counter](value T) { value.count() }

func zero[T counter]() { var value T; value.count() }

func TestBox(t *testing.T) { box[int]{}.count() }

func TestPair(t *testing.T) { each(&pair[int, string]{}) }

func TestZero(t *testing.T) { zero[box[string]]() }
`)},
		map[string]string{"TestBox": "actors", "TestPair": "tasks", "TestZero": "actors"},
	},
	{
		"an alias of a type, and the methods that an alias is given",
		map[string]string{
			"a_test.go": goFile("shop", `type fake struct{}

func (fake) count() { pg.Exec("DELETE FROM actors") }

func (same) total() { pg.Exec("DELETE FROM tasks") }

func (again) settle() { pg.Exec("DELETE FROM audit") }

type other struct{}

func (other) total() {}

type apart Store

func (apart) total() { pg.Exec("DELETE FROM lonely") }

func TestAlias(t *testing.T) { same{}.count() }

func TestOfTheAlias(t *testing.T) { fake{}.total() }

func TestOnlyTheCode(t *testing.T) { Drive(&fake{}) }

func TestOther(t *testing.T) { other{}.total() }

func TestNeither(t *testing.T) {}
`),
			"b_test.go": "package shop\n\ntype same = fake\n\ntype again = *same\n\ntype none = struct{}\n",
		},
		map[string]string{"TestAlias": "actors audit", "TestOfTheAlias": "audit tasks", "TestOnlyTheCode": "audit", "TestOther": "", "TestNeither": ""},
	},
	{
		"two names, each of which is an alias of the other in one build",
		map[string]string{
			"a_test.go":       goFile("shop", "func (one) count() { pg.Exec(\"DELETE FROM actors\") }\n\nfunc TestOne(t *testing.T) { one{}.count() }\n\nfunc TestTheOther(t *testing.T) { two{}.count() }\n\nfunc TestNeither(t *testing.T) {}\n"),
			"b_linux_test.go": "package shop\n\ntype one = two\n\ntype two struct{}\n",
			"b_other_test.go": "//go:build !linux\n\npackage shop\n\ntype one struct{}\n\ntype two = one\n",
		},
		map[string]string{"TestOne": "actors", "TestTheOther": "actors", "TestNeither": ""},
	},
	{
		"a method given to a name that is an alias in one build and a type of the package in the others",
		map[string]string{
			"a_test.go": goFile("shop", `func (Fake) count() { pg.Exec("DELETE FROM actors") }

func TestCounts(t *testing.T) {
	if c, ok := Made().(interface{ count() }); ok {
		c.count()
	}
}

func TestNeither(t *testing.T) { Made() }
`),
			"fake_other_test.go": "//go:build !linux\n\npackage shop\n\ntype Fake = helper\n\ntype helper struct{}\n",
			"shop_linux.go":      "package shop\n\ntype Fake struct{}\n\nfunc Made() any { return Fake{} }\n",
			"shop_other.go":      "//go:build !linux\n\npackage shop\n\nfunc Made() any { return nil }\n",
			"shop.go":            "package shop\n",
		},
		map[string]string{"TestCounts": "actors", "TestNeither": ""},
	},
	{
		"a method given to a name that is an alias in one build and a type in the others",
		map[string]string{
			"a_test.go": goFile("shop", `func (c *cart) count() { pg.Exec("DELETE FROM actors") }

func TestCounts(t *testing.T) {
	var made any = Made()
	if c, ok := made.(interface{ count() }); ok {
		c.count()
	}
}

func TestNeither(t *testing.T) { Made() }
`),
			"cart_linux_test.go": "package shop\n\ntype cart = Store\n",
			"cart_other_test.go": "//go:build !linux\n\npackage shop\n\ntype cart struct{}\n",
			"shop.go":            "package shop\n\ntype Store struct{}\n\nfunc Made() *Store { return &Store{} }\n",
		},
		map[string]string{"TestCounts": "actors", "TestNeither": ""},
	},
	{
		"a name that a variable takes from a type: the type counts as named",
		map[string]string{"a_test.go": goFile("shop", `type fake struct{}

func (fake) count() { pg.Exec("DELETE FROM actors") }

type other struct{}

func (other) count() {}

func TestShadow(t *testing.T) { fake := other{}; fake.count() }
`)},
		map[string]string{"TestShadow": "actors"},
	},
	{
		"a type, its method and the helper that makes it in files of their own, one of them of another build",
		map[string]string{
			"a_test.go":       goFile("shop", "func TestMade(t *testing.T) { made().count() }\n"),
			"b_test.go":       goFile("shop", "func made() *fake { return &shared }\n\nvar shared fake\n"),
			"c_test.go":       goFile("shop", "type fake struct{}\n\nfunc (f *fake) count() { pg.Exec(\"DELETE FROM \" + f.held()) }\n"),
			"d_linux_test.go": goFile("shop", "func (*fake) held() string { return \"actors\" }\n"),
			"d_other_test.go": "//go:build !linux\n\n" + goFile("shop", "func (*fake) held() string { return \"tasks\" }\n"),
		},
		map[string]string{"TestMade": "actors tasks"},
	},
	{
		"a method that only the code under test calls",
		map[string]string{"a_test.go": goFile("shop", `type double struct{}

func (double) Run() { pg.Exec("DELETE FROM actors") }

func (double) settle() { pg.Exec("DELETE FROM tasks") }

func (double) unsettle() { pg.Exec("DELETE FROM audit") }

type label struct{}

func (label) String() string { pg.Exec("DELETE FROM lonely"); return "" }

func TestDrives(t *testing.T) { Drive(double{}) }

func TestReflects(t *testing.T) { reflect.ValueOf(&double{}).MethodByName("Run").Call(nil) }

func TestPrints(t *testing.T) { _ = fmt.Sprint(label{}) }

func TestNeither(t *testing.T) { Drive(nil) }
`)},
		map[string]string{"TestDrives": "actors tasks", "TestReflects": "actors tasks", "TestPrints": "lonely", "TestNeither": ""},
	},
	{
		"a value that an initialiser hands to the code under test, for every test",
		map[string]string{"a_test.go": goFile("shop", `type double struct{}

func (double) Run() { pg.Exec("DELETE FROM actors") }

var given = Register(double{})

func TestRunsIt(t *testing.T) { RunRegistered() }

func TestQuiet(t *testing.T) {}
`)},
		map[string]string{"TestRunsIt": "actors", "TestQuiet": "actors"},
	},
	{
		"what an initialiser sends and hands on by a method that a test file gives a type of the package, for every test",
		map[string]string{"a_test.go": goFile("shop", `type double struct{}

func (double) Run() { pg.Exec("DELETE FROM actors") }

func (s *Store) enrol() bool { pg.Exec("DELETE FROM tasks"); return Register(double{}) }

var enrolled = (&Store{}).enrol()

func TestRunsIt(t *testing.T) { RunRegistered() }

func TestQuiet(t *testing.T) {}
`)},
		map[string]string{"TestRunsIt": "actors tasks", "TestQuiet": "actors tasks"},
	},
	{
		"a function, a constant and a variable that an initialiser puts into fields, of any name, for every test",
		map[string]string{"a_test.go": goFile("shop", `type till struct {
	run      func()
	one, two string
}

func fill(h *till, run func(), one, two string) bool {
	h.run, h.one, h.two = run, one, two
	return true
}

var open = &till{}

var filled = fill(open, empty, rows, lines)

func empty() { pg.Exec("DELETE FROM actors") }

const rows = "tasks"

var lines = "audit"

func TestFunction(t *testing.T) { open.run() }

func TestConstant(t *testing.T) { pg.Exec("DELETE FROM " + open.one) }

func TestVariable(t *testing.T) { pg.Exec("DELETE FROM " + open.two) }

func TestQuiet(t *testing.T) {}
`)},
		map[string]string{"TestFunction": "actors audit tasks", "TestConstant": "actors audit tasks", "TestVariable": "actors audit tasks", "TestQuiet": "actors audit tasks"},
	},
	{
		"a constant that the package's code puts into a field of its name as the process starts, for the tests that select it",
		map[string]string{
			"a_test.go": goFile("shop", `func TestHeld(t *testing.T) {
	for _, s := range All {
		pg.Exec("DELETE FROM " + s.table)
	}
}

func TestNeither(t *testing.T) { _ = All }
`),
			"shop.go": "package shop\n\nconst table = \"holds\"\n\ntype Store struct{ table string }\n\nvar All []*Store\n\nvar added = add(&Store{table: table})\n\nfunc add(s *Store) bool { All = append(All, s); return true }\n",
		},
		map[string]string{"TestHeld": "holds", "TestNeither": ""},
	},
	{
		"what an initialiser that calls names itself, for every test",
		map[string]string{"a_test.go": goFile("shop", `func listed(all ...string) []string { return all }

var emptied = listed("actors", "tasks")

func TestEmpties(t *testing.T) {
	for _, one := range emptied {
		pg.Exec("DELETE FROM " + one)
	}
}

func TestQuiet(t *testing.T) {}
`)},
		map[string]string{"TestEmpties": "actors tasks", "TestQuiet": "actors tasks"},
	},
	{
		"what the initialiser of a variable without a name calls, for every test",
		map[string]string{"a_test.go": goFile("shop", `type double struct{}

func (double) Run() { pg.Exec("DELETE FROM actors") }

func made() Runner { pg.Exec("DELETE FROM tasks"); return double{} }

var _, _ = Register(made()), 1

func TestRunsIt(t *testing.T) { RunRegistered() }

func TestQuiet(t *testing.T) {}
`)},
		map[string]string{"TestRunsIt": "actors tasks", "TestQuiet": "actors tasks"},
	},
	{
		"what the initialisers of two files call for a variable without a name beside one with a name, for every test",
		map[string]string{
			"a_test.go": goFile("shop", `var ready, _ = true, prepare()

func prepare() error { pg.Exec("DELETE FROM actors"); return nil }

func TestReady(t *testing.T) { _ = ready }

func TestQuiet(t *testing.T) {}
`),
			"b_test.go": goFile("shop", "var _, open = check(), true\n\nfunc check() error { pg.Exec(\"DELETE FROM tasks\"); return nil }\n"),
		},
		map[string]string{"TestReady": "actors tasks", "TestQuiet": "actors tasks"},
	},
	{
		"a value that an init function hands to the code under test, for every test",
		map[string]string{"a_test.go": goFile("shop", `type double struct{}

func (double) Run() { pg.Exec("DELETE FROM actors") }

func init() { Register(&double{}) }

func TestQuiet(t *testing.T) {}
`)},
		map[string]string{"TestQuiet": "actors"},
	},
	{
		"what two init functions of a file name, and the methods that they call on the value of a test",
		map[string]string{"a_test.go": goFile("shop", `type fake struct{}

func (fake) count() { pg.Exec("DELETE FROM actors") }

func (fake) total() { pg.Exec("DELETE FROM tasks") }

var steps []func(any)

func prepare() { pg.Exec("DELETE FROM lonely") }

func init() {
	prepare()
	(&Store{}).reset()
	pg.Exec("DELETE FROM watched")
	pg.Exec("DELETE FROM " + names.Holds)
	steps = append(steps, func(value any) { value.(interface{ count() }).count() })
}

func init() { steps = append(steps, func(value any) { value.(interface{ total() }).total() }) }

func (s *Store) reset() { pg.Exec("DELETE FROM audit") }

func TestCounts(t *testing.T) {
	for _, step := range steps {
		step(fake{})
	}
}

func TestQuiet(t *testing.T) {}
`)},
		map[string]string{"TestCounts": "actors audit holds lonely tasks watched", "TestQuiet": "audit holds lonely watched"},
	},
	{
		"an initialiser that makes nothing, or a value that nothing takes",
		map[string]string{"a_test.go": goFile("shop", `type double struct{}

func (*double) Run() { pg.Exec("DELETE FROM actors") }

var _ Runner = (*double)(nil)

var _ Runner = &double{}

var later = func() { Register(&double{}) }

type label string

func (label) String() string { pg.Exec("DELETE FROM tasks"); return "" }

const kind = label("one")

func TestQuiet(t *testing.T) { _ = 1 }

func TestLater(t *testing.T) { later(); RunRegistered() }
`)},
		map[string]string{"TestQuiet": "", "TestLater": "actors"},
	},
	{
		"a value that TestMain makes, whose method one test calls",
		map[string]string{"a_test.go": goFile("shop", `type counter interface{ count() }

type fake struct{}

func (fake) count() { pg.Exec("DELETE FROM actors") }

var store counter

func TestMain(m *testing.M) { store = fake{}; os.Exit(m.Run()) }

func TestCounts(t *testing.T) { store.count() }

func TestQuiet(t *testing.T) {}
`)},
		map[string]string{"TestCounts": "actors", "TestQuiet": ""},
	},
	{
		"a value that an initialiser makes, whose method one test calls",
		map[string]string{"a_test.go": goFile("shop", `type fake struct{}

func (fake) count() { pg.Exec("DELETE FROM actors") }

func keep(value any) any { kept = append(kept, value); return value }

var kept []any

var first = keep(fake{})

func TestCounts(t *testing.T) { kept[0].(interface{ count() }).count() }

func TestQuiet(t *testing.T) {}
`)},
		map[string]string{"TestCounts": "actors", "TestQuiet": ""},
	},
	{
		"methods that a test file gives a type of the package: for every test, or by the bare name where no other code can call it",
		map[string]string{"a_test.go": goFile("shop", `func (s *Store) Run() { pg.Exec("DELETE FROM actors") }

func (s *Store) settle() { pg.Exec("DELETE FROM audit") }

func (s *Store) reset() { pg.Exec("DELETE FROM tasks") }

func opened() any { return &Store{} }

func TestDrives(t *testing.T) { Drive(opened()) }

func TestSelects(t *testing.T) { opened().(*Store).reset() }

func TestInterface(t *testing.T) { var r interface{ reset() } = &Store{}; r.reset() }

func TestVariable(t *testing.T) { reset := 1; _ = reset }

type till struct{ reset func() }

func TestType(t *testing.T) { opened(); _ = till{} }

func TestNeither(t *testing.T) { opened() }
`)},
		map[string]string{"TestDrives": "actors audit", "TestSelects": "actors audit tasks", "TestInterface": "actors audit tasks", "TestVariable": "actors audit tasks", "TestType": "actors audit", "TestNeither": "actors audit"},
	},
	{
		"a method that a test file gives a type of the package, which hands the code under test a value of a test type",
		map[string]string{"a_test.go": goFile("shop", `type double struct{}

func (double) Run() { pg.Exec("DELETE FROM actors") }

func (s *Store) Runner() Runner { return double{} }

type unused struct{}

func (unused) Run() { pg.Exec("DELETE FROM tasks") }

func (s *Store) runner() Runner { return unused{} }

func TestQuiet(t *testing.T) { All() }
`), "shop.go": goFile("shop", `type Runner interface{ Run() }

type Store struct{}

func All() {
	var store any = &Store{}
	if s, ok := store.(interface{ Runner() Runner }); ok {
		s.Runner().Run()
	}
}
`)},
		map[string]string{"TestQuiet": "actors"},
	},
	{
		"methods of a package that binds a name aside, by their names, and functions by a name that is selected",
		map[string]string{
			"a_test.go": goFile("shop", "type fake struct{}\n\nfunc (fake) count() { pg.Exec(\"DELETE FROM actors\") }\n\nfunc newFake() any { return fake{} }\n\nfunc empty() { pg.Exec(\"DELETE FROM tasks\") }\n\nfunc TestCounts(t *testing.T) { Kept().count() }\n\nfunc TestEmpties(t *testing.T) { Held.empty() }\n"),
			"shop.go":   "package shop\n\nimport _ \"unsafe\"\n\n//go:linkname kept example.com/repo/e2e/shop.newFake\nfunc kept() any\n\n//go:linkname emptied example.com/repo/e2e/shop.empty\nfunc emptied()\n\nvar Held = struct{ empty func() }{emptied}\n\nfunc Kept() interface{ count() } { return kept().(interface{ count() }) }\n",
		},
		map[string]string{"TestCounts": "actors", "TestEmpties": "actors tasks"},
	},
	{
		"a method of two names, each of which is an alias of the other in one build, in a package that binds a name aside",
		map[string]string{
			"a_test.go":       "package shop\n\nimport (\n\t\"testing\"\n\t_ \"unsafe\"\n\n\t\"example.com/repo/libs/pg\"\n)\n\nfunc (one) count() { pg.Exec(\"DELETE FROM actors\") }\n\n//go:linkname kept example.com/repo/e2e/shop.newOne\nfunc kept() any\n\nfunc TestCounts(t *testing.T) { kept().(interface{ count() }).count() }\n",
			"b_linux_test.go": "package shop\n\ntype one = two\n\ntype two struct{}\n\nfunc newOne() any { return one{} }\n",
			"b_other_test.go": "//go:build !linux\n\npackage shop\n\ntype one struct{}\n\ntype two = one\n\nfunc newOne() any { return two{} }\n",
		},
		map[string]string{"TestCounts": "actors"},
	},
	{
		"methods of a package whose test files bind a name aside, by their names",
		map[string]string{
			"a_test.go": "package shop\n\nimport (\n\t\"testing\"\n\t_ \"unsafe\"\n)\n\n//go:linkname kept example.com/repo/e2e/shop.newFake\nfunc kept() any\n\nfunc TestCounts(t *testing.T) { kept().(interface{ count() }).count() }\n",
			"b_test.go": goFile("shop", "type fake struct{}\n\nfunc (fake) count() { pg.Exec(\"DELETE FROM actors\") }\n\nfunc newFake() any { return fake{} }\n"),
		},
		map[string]string{"TestCounts": "actors"},
	},
	{
		"the external test package, and what the package's own test files export to it",
		map[string]string{
			"export_test.go": goFile("shop", `type Fake struct{}

func (Fake) Count() { pg.Exec("DELETE FROM actors") }

func (Fake) hidden() { pg.Exec("DELETE FROM audit") }

func Prepare() { pg.Exec("DELETE FROM tasks") }

var Counters = []interface{ Count() }{Fake{}}
`),
			"a_test.go": goFile("shop_test", `type fake struct{}

func (fake) hidden() {}

func TestType(t *testing.T) { shop.Fake{}.Count() }

func TestFunction(t *testing.T) { shop.Prepare() }

func TestVariable(t *testing.T) { shop.Counters[0].Count() }

func TestNeither(t *testing.T) { fake{}.hidden(); _ = shop.Store{} }
`),
		},
		map[string]string{"TestType": "actors", "TestFunction": "tasks", "TestVariable": "actors", "TestNeither": ""},
	},
	{
		"a type of the external test package that has the name of one of the package",
		map[string]string{
			"shop.go":        "package shop\n\ntype Store struct{}\n\nfunc Made() *Store { return &Store{} }\n",
			"export_test.go": goFile("shop", "func (s *Store) count() { pg.Exec(\"DELETE FROM actors\") }\n\nfunc TestOfThePackage(t *testing.T) { Made().count() }\n"),
			"a_test.go":      goFile("shop_test", "type Store struct{}\n\nfunc (Store) count() { pg.Exec(\"DELETE FROM tasks\") }\n\nfunc TestOutside(t *testing.T) { Store{}.count() }\n\nfunc TestNeither(t *testing.T) { _ = Store{} }\n"),
		},
		map[string]string{"TestOfThePackage": "actors tasks", "TestOutside": "actors tasks", "TestNeither": ""},
	},
	{
		"an alias of the external test package that has the name of a type of the package's test files",
		map[string]string{
			"a_test.go": goFile("shop", "type fake struct{}\n\nfunc (fake) Count() { pg.Exec(\"DELETE FROM actors\") }\n\nfunc TestInside(t *testing.T) { fake{}.Count() }\n\nfunc TestNeither(t *testing.T) {}\n"),
			"b_test.go": goFile("shop_test", "type helper struct{}\n\ntype fake = helper\n\nfunc (helper) Count() { pg.Exec(\"DELETE FROM tasks\") }\n\nfunc TestOutside(t *testing.T) { fake{}.Count() }\n"),
		},
		map[string]string{"TestInside": "actors tasks", "TestOutside": "actors tasks", "TestNeither": ""},
	},
	{
		"the package under test by another name than the last element of its path, and by a name the file gives it",
		map[string]string{
			"e2e/shop.v2/shop.go":        "package till\n",
			"e2e/shop.v2/export_test.go": goFile("till", "func Prepare() { pg.Exec(\"DELETE FROM actors\") }\n"),
			"e2e/shop.v2/a_test.go":      "package till_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/e2e/shop.v2\"\n)\n\nfunc TestByItsName(t *testing.T) { till.Prepare() }\n",
			"e2e/shop.v2/b_test.go":      "package till_test\n\nimport (\n\t\"testing\"\n\n\tcounter \"example.com/repo/e2e/shop.v2\"\n)\n\nfunc TestByAnother(t *testing.T) { counter.Prepare() }\n",
		},
		map[string]string{"TestByItsName": "actors", "TestByAnother": "actors"},
	},
	{
		"packages whose names are not the last elements of their paths, beside one that has such a name",
		map[string]string{
			"export_test.go":    goFile("shop", "func Prepare() { pg.Exec(\"DELETE FROM actors\") }\n"),
			"a_test.go":         "package shop_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/e2e/shop\"\n\t\"example.com/repo/libs/shop\"\n)\n\nfunc TestBefore(t *testing.T) { shop.Prepare(); till.Open() }\n",
			"b_test.go":         "package shop_test\n\nimport \"example.com/repo/libs/shop\"\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/e2e/shop\"\n)\n\nfunc TestAfter(t *testing.T) { shop.Prepare(); till.Open() }\n",
			"c_test.go":         "package shop_test\n\nimport (\n\t\"testing\"\n\n\tshop \"example.com/repo/libs/names\"\n\t\"example.com/repo/libs/pg\"\n\t\"example.com/repo/libs/shop\"\n)\n\nfunc TestGiven(t *testing.T) { pg.Exec(\"DELETE FROM \" + shop.Tasks); till.Open() }\n",
			"libs/shop/till.go": "package till\n\nfunc Open() {}\n",
		},
		map[string]string{"TestBefore": "actors", "TestAfter": "actors", "TestGiven": "tasks"},
	},
	{
		"a test of the package and one of its external test package that share a name",
		map[string]string{
			"a_test.go": goFile("shop", "func TestSame(t *testing.T) { pg.Exec(\"DELETE FROM actors\") }\n"),
			"b_test.go": goFile("shop_test", "func TestSame(t *testing.T) { pg.Exec(\"DELETE FROM tasks\") }\n"),
		},
		map[string]string{"TestSame": "actors tasks"},
	},
	{
		"constants of the package, and of another by a dot import and by its path",
		map[string]string{
			"a_test.go": "package shop\n\nimport (\n\t\"testing\"\n\n\t. \"example.com/repo/libs/names\"\n\t\"example.com/repo/libs/pg\"\n)\n\nfunc TestDot(t *testing.T) { pg.Exec(\"DELETE FROM \" + Tasks) }\n",
			"b_test.go": goFile("shop", "func TestOwn(t *testing.T) { pg.Exec(\"DELETE FROM \" + table) }\n\nfunc TestPath(t *testing.T) { pg.Exec(\"DELETE FROM \" + names.Tasks) }\n"),
		},
		map[string]string{"TestDot": "tasks", "TestOwn": "holds", "TestPath": "tasks"},
	},
	{
		"the package under test by a dot import",
		map[string]string{
			"export_test.go": goFile("shop", "type Fake struct{}\n\nfunc (Fake) Count() { pg.Exec(\"DELETE FROM actors\") }\n\nfunc Prepare() { pg.Exec(\"DELETE FROM tasks\") }\n"),
			"a_test.go":      "package shop_test\n\nimport (\n\t\"testing\"\n\n\t. \"example.com/repo/e2e/shop\"\n)\n\nfunc TestType(t *testing.T) { Fake{}.Count() }\n\nfunc TestFunction(t *testing.T) { Prepare() }\n",
		},
		map[string]string{"TestType": "actors", "TestFunction": "tasks"},
	},
	{
		"a name selected on a value is no function, constant or variable of the test files, and may be one of the package's code",
		map[string]string{"a_test.go": goFile("shop", `type plan struct{ prepare func(); rows string }

func prepare() { pg.Exec("DELETE FROM actors") }

const rows = "tasks"

func TestField(t *testing.T) { p := plan{}; _ = p.prepare; pg.Exec("SELECT 1" + p.rows) }

func TestGiven(t *testing.T) { plan{prepare: prepare}.prepare() }

func TestStore(t *testing.T) { _ = (&Store{}).actors }

func TestOfTheCode(t *testing.T) { _ = (&Store{}).table }
`)},
		map[string]string{"TestField": "", "TestGiven": "actors", "TestStore": "", "TestOfTheCode": "holds"},
	},
	{
		"the tags of a struct's fields and the length of an array are no statements",
		map[string]string{"a_test.go": goFile("shop", "type row struct{ ID int `check:\"delete from actors\"` }\n\ntype rows [len(names.Tasks)]row\n\nfunc TestRow(t *testing.T) { _ = row{} }\n\nfunc TestRows(t *testing.T) { _ = rows{} }\n")},
		map[string]string{"TestRow": "", "TestRows": ""},
	},
}

// brokenCases are packages that do not compile: a file does not parse, or a
// type that a file names is not there.
var brokenCases = []methodCase{
	{
		"a method of a type that no file there is declares, as one of generated code",
		map[string]string{
			"a_test.go": goFile("shop", "func (q *Queries) reset() { pg.Exec(\"DELETE FROM actors\") }\n\nfunc TestReset(t *testing.T) { Opened().reset() }\n\nfunc TestNeither(t *testing.T) {}\n"),
			"shop.go":   goFile("shop", "func Opened() *Queries { return nil }\n"),
		},
		map[string]string{"TestReset": "actors", "TestNeither": ""},
	},
	{
		"methods of a package with a file that does not parse, for every test: it may call any",
		map[string]string{
			"a_test.go": goFile("shop", "type fake struct{}\n\nfunc (fake) count() { pg.Exec(\"DELETE FROM actors\") }\n\nfunc TestCounts(t *testing.T) { Kept().count() }\n\nfunc TestQuiet(t *testing.T) {}\n"),
			"shop.go":   "package shop\n\nfunc {\n",
		},
		map[string]string{"TestCounts": "actors", "TestQuiet": "actors"},
	},
	{
		"methods of a package with a test file that does not parse, by their names, and all the text of that file",
		map[string]string{
			"a_test.go": goFile("shop", "type fake struct{}\n\nfunc (fake) count() { pg.Exec(\"DELETE FROM actors\") }\n\nfunc TestCounts(t *testing.T) { Kept().count() }\n\nfunc TestQuiet(t *testing.T) {}\n"),
			"b_test.go": "package shop\n\nfunc { pg.Exec(\"DELETE FROM tasks\")\n",
		},
		map[string]string{"TestCounts": "actors tasks", "TestQuiet": "tasks"},
	},
}

// methodTree is the tree of a case of methodCases.
func methodTree(files map[string]string) textSource {
	tree := textSource{
		"e2e/shop/shop.go":    goFile("shop", shopCode),
		"libs/names/names.go": "package names\n\nconst (\n\tHolds = \"holds\"\n\tTasks = table\n\ttable = \"tasks\"\n)\n",
		"libs/pg/pg.go":       goFile("pg", "// Exec sends a statement.\nfunc Exec(statement string) { fmt.Println(\"sent\", statement) }\n"),
	}
	for name, body := range files {
		if !strings.Contains(name, "/") {
			name = "e2e/shop/" + name
		}
		tree[name] = body
	}
	return tree
}

// usesOf returns what the code of each test of the tree says of its use of
// the database, where the kit wrote the line of it.
func usesOf(t *testing.T, tree textSource, line testimpact.UseLine) map[string]*testimpact.DBUse {
	t.Helper()
	// Two tests of a name, one of the package and one of its external test
	// package, are recorded as one.
	recorded := map[string]testimpact.Recorded{}
	for file, text := range tree {
		if !strings.HasSuffix(file, "_test.go") {
			continue
		}
		for _, name := range testimpact.ParseFuncs([]byte(text)).Names() {
			if strings.HasPrefix(name, "Test") && name != "TestMain" {
				recorded[name] = testimpact.Recorded{Test: testimpact.Test{Package: path.Dir(file), Name: name, Passed: true, DB: testimpact.FoldUse([]testimpact.UseLine{line})}}
			}
		}
	}
	fixture, _ := dbFixture()
	m := testimpact.Build("c0", "e2e", nil, slices.Collect(maps.Values(recorded)), nil)
	m.Catalog = fixture.Catalog
	testimpact.NameUse(fixtureConfig(t), m, tree)
	uses := map[string]*testimpact.DBUse{}
	for _, test := range m.Tests {
		uses[test.Name] = test.DB
	}
	return uses
}

// tablesOf returns the names of tables by themselves, without the schema.
func tablesOf(named []string) string {
	return strings.ReplaceAll(strings.Join(named, " "), "table public.", "")
}

// namesOf returns what the code of each test of the tree names: its tables,
// sorted, each test with a database of its own.
func namesOf(t *testing.T, tree textSource) map[string]string {
	t.Helper()
	names := map[string]string{}
	for name, use := range usesOf(t, tree, testimpact.UseLine{Database: "test_1"}) {
		names[name] = tablesOf(use.Named)
	}
	return names
}

func TestAMethodOfATestFileIsReachedThroughItsType(t *testing.T) {
	t.Parallel()
	for _, c := range slices.Concat(methodCases, brokenCases) {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := namesOf(t, methodTree(c.files)); !maps.Equal(got, c.want) {
				t.Errorf("the tests name\n%q, want\n%q", got, c.want)
			}
		})
	}
}

// A test on the shared database runs for every migration while its record names
// nothing, and is judged by its names alone once it has one. What its own text
// and that of init and TestMain name stands alone there. What only other code
// may call never does, for nothing says that the test runs it: it counts beside
// a name of the former, as it does on a database of the test's own.
func TestWhatOnlyOtherCodeMayCallNeverStandsAlone(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, body, test, alone string }{
		{
			"a method that a test file gives a type of the package",
			"func (s *Store) Empty() { pg.Exec(\"DELETE FROM actors\") }", "", "",
		},
		{
			"what such a method leads to",
			"func (s *Store) Empty() { empty() }\n\nfunc empty() { made().count() }\n\ntype fake struct{}\n\nfunc (fake) count() { pg.Exec(\"DELETE FROM actors\") }\n\nfunc made() fake { return fake{} }", "", "",
		},
		{
			"a method of a type that the test hands to the code under test",
			"type double struct{}\n\nfunc (double) Run() { pg.Exec(\"DELETE FROM actors\") }", "Drive(double{})", "",
		},
		{
			"what an initialiser hands to the code under test",
			"type double struct{}\n\nfunc (double) Run() { pg.Exec(\"DELETE FROM actors\") }\n\nvar given = Register(double{})", "", "",
		},
		{
			"what init hands to the code under test",
			"type double struct{}\n\nfunc (double) Run() { pg.Exec(\"DELETE FROM actors\") }\n\nfunc init() { Register(double{}) }", "", "",
		},
		{
			"what an initialiser calls",
			"var ready = prepare()\n\nfunc prepare() bool { pg.Exec(\"DELETE FROM actors\"); return true }", "", "",
		},
		{
			"a function that an initialiser puts into a field of another name",
			"type till struct{ run func() }\n\nvar open = &till{}\n\nvar filled = fill(empty)\n\nfunc fill(run func()) bool { open.run = run; return true }\n\nfunc empty() { pg.Exec(\"DELETE FROM actors\") }", "open.run()", "",
		},
		{
			"a function that an initialiser puts into a field of its name, which the test selects",
			"type till struct{ empty func() }\n\nvar open = &till{}\n\nvar filled = fill(empty)\n\nfunc fill(run func()) bool { open.empty = run; return true }\n\nfunc empty() { pg.Exec(\"DELETE FROM actors\") }", "open.empty()", "actors",
		},
		{
			"a method by the name of a type that a type of the test holds",
			"type fake struct{}\n\nfunc (fake) File() { pg.Exec(\"DELETE FROM actors\") }\n\ntype held struct{ *os.File }", "_ = held{}; Drive(fake{})", "",
		},
		{
			"a method that a function calls which an initialiser has kept for the test",
			"type fake struct{}\n\nfunc (fake) count() { pg.Exec(\"DELETE FROM actors\") }\n\nvar steps []func(any)\n\nvar kept = keep(func(value any) { value.(interface{ count() }).count() })\n\nfunc keep(step func(any)) bool { steps = append(steps, step); return true }", "steps[0](fake{})", "",
		},
		{
			"a method that a function calls which init has kept for the test",
			"type fake struct{}\n\nfunc (fake) count() { pg.Exec(\"DELETE FROM actors\") }\n\nvar steps []func(any)\n\nfunc init() { steps = append(steps, func(value any) { value.(interface{ count() }).count() }) }", "steps[0](fake{})", "",
		},
		{
			"what init names itself, which every test of the package runs",
			"func init() { pg.Exec(\"DELETE FROM actors\") }", "", "actors",
		},
		{
			"a method that the test selects itself",
			"type fake struct{}\n\nfunc (fake) count() { pg.Exec(\"DELETE FROM actors\") }", "fake{}.count()", "actors",
		},
		{
			"a method declared on an alias, that the test selects on the type itself",
			"type fake struct{}\n\ntype same = fake\n\nfunc (same) count() { pg.Exec(\"DELETE FROM actors\") }", "fake{}.count()", "actors",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			tree := methodTree(map[string]string{"a_test.go": goFile("shop", c.body+"\n\nfunc TestRuns(t *testing.T) { "+c.test+" }\n\nfunc TestRunsAndNames(t *testing.T) { "+c.test+"; pg.Exec(\"DELETE FROM tasks\") }\n")})
			own, shared := usesOf(t, tree, testimpact.UseLine{Database: "test_1"}), usesOf(t, tree, testimpact.UseLine{Database: "shared", Shared: true})
			if got := tablesOf(own["TestRuns"].Named); got != "actors" {
				t.Errorf("on a database of its own TestRuns names %q, want actors", got)
			}
			if got := tablesOf(shared["TestRuns"].Named); got != c.alone {
				t.Errorf("on the shared database TestRuns names %q, want %q", got, c.alone)
			}
			if got := tablesOf(shared["TestRunsAndNames"].Named); got != "actors tasks" {
				t.Errorf("on the shared database TestRunsAndNames names %q, want actors and tasks", got)
			}
		})
	}
	// That it reads the catalogs only adds to what runs the test, and counts.
	tree := methodTree(map[string]string{"a_test.go": goFile("shop", "func (s *Store) Empty() { pg.Exec(\"DELETE FROM actors USING pg_class\") }\n\nfunc TestRuns(t *testing.T) {}\n")})
	use := usesOf(t, tree, testimpact.UseLine{Database: "shared", Shared: true})["TestRuns"]
	if want := "a statement of its code reads the catalog (pg_class)"; len(use.Named) > 0 || use.Catalog != want {
		t.Errorf("on the shared database TestRuns names %q with the mark %q, want nothing and the mark %q", use.Named, use.Catalog, want)
	}
}

// sentBy compiles the tree and runs its tests. It returns the tables of the
// statements that each test sent, and with every test those of the statements
// sent before the first.
func sentBy(t *testing.T, tree textSource) map[string][]string {
	t.Helper()
	files := fstest.MapFS{"go.mod": {Data: []byte("module example.com/repo\n\ngo 1.27\n")}}
	for name, text := range tree {
		files[name] = &fstest.MapFile{Data: []byte(text)}
	}
	dir := t.TempDir()
	if err := os.CopyFS(dir, files); err != nil {
		t.Fatalf("write the packages: %v", err)
	}
	run := exec.CommandContext(t.Context(), "go", "test", "-vet=off", "-count=1", "-v", "./...")
	run.Dir = dir
	run.Env = append(os.Environ(), "CGO_ENABLED=0", "GOPROXY=off", "GOFLAGS=", "GOWORK=off", "GOTOOLCHAIN=local", "GODEBUG=")
	out, err := run.CombinedOutput()
	if err != nil {
		t.Fatalf("the tests do not run: %v\n%s", err, out)
	}
	var first []string
	sent, test := map[string][]string{}, ""
	for line := range strings.Lines(string(out)) {
		line = strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(line, "=== RUN "); ok {
			test = strings.TrimSpace(name)
			sent[test] = slices.Clone(first)
		} else if table, ok := strings.CutPrefix(line, "sent DELETE FROM "); ok && test == "" {
			first = append(first, table)
		} else if ok {
			sent[test] = append(sent[test], table)
		}
	}
	return sent
}

// The packages of methodCases run for real, with a package that prints each
// statement in place of a database: no test sends one on a table that its
// text does not name.
func TestWhatATestSendsIsAmongWhatItsTextNames(t *testing.T) {
	t.Parallel()
	for _, c := range methodCases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			sent := sentBy(t, methodTree(c.files))
			if ran := slices.Sorted(maps.Keys(sent)); !slices.Equal(ran, slices.Sorted(maps.Keys(c.want))) {
				t.Errorf("the tests that ran are %q", ran)
			}
			for test, tables := range sent {
				named := strings.Fields(c.want[test])
				for _, table := range tables {
					if !slices.Contains(named, table) {
						t.Errorf("%s sent a statement on %s, and names %q alone", test, table, named)
					}
				}
			}
		})
	}
}
