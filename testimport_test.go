// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"cmp"
	"maps"
	"math/rand/v2"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/config"
)

// The cases of this file are test files that gain an import no file of
// their package had: it reaches every test of the package only where what
// it links anew runs something when the test binary starts, or may make the
// packages start in another order (testImport, startup.go).

// kit is the import path of the package the test file gains.
const kit = mp + "libs/kit"

// shopTree is e2e/shop, whose test file is shopTest and whose own code
// imports libs/store, a package with an init function.
func shopTree() map[string]string {
	return map[string]string{
		"e2e/shop/shop.go":      "package shop\n\nimport (\n\t\"strings\"\n\n\t\"example.com/repo/libs/store\"\n)\n\ntype Store struct{}\n\nfunc (s *Store) Name() string { return strings.ToLower(store.Name) }\n",
		"e2e/shop/shop_test.go": shopTest,
		"libs/store/store.go":   "package store\n\nconst Name = \"store\"\n\nfunc init() { println() }\n",
	}
}

// shopLinked is what the test binary of e2e/shop links at the map's commit,
// and bareLinked what that of e2e/bare does, whose test imports nothing: no
// more than what go test's main program brings into every test binary.
var (
	shopLinked = append([]string{mp + "e2e/shop", mp + "libs/store"}, bareLinked[1:]...)
	bareLinked = []string{mp + "e2e/bare", "errors", "fmt", "go/ast", "os", "regexp", "strings", "testing", "unsafe"}
)

// gaining is a text of a test file of e2e/shop that also imports the given
// specs, each as it stands in the import declaration.
func gaining(t *testing.T, text string, specs ...string) string {
	t.Helper()
	return edit(t, text, `import "testing"`, "import (\n\t\"testing\"\n\n\t"+strings.Join(specs, "\n\t")+"\n)")
}

// usingKit is shopTest whose TestFive uses the package it now imports.
func usingKit(t *testing.T) string {
	t.Helper()
	return edit(t, gaining(t, shopTest, `"`+kit+`"`), "func TestFive(t *testing.T) {}", "func TestFive(t *testing.T) { _ = kit.K }")
}

// shopInput is what a plan over the five tests of shopTest and the one of
// e2e/bare is made of, for what differs between two trees: the test binary
// of e2e/shop links linked, nil where the map does not say what any does.
// TestFour is the cheapest of the five.
func shopInput(t *testing.T, linked []string, old, updated map[string]string) testimpact.Input {
	t.Helper()
	rec := func(pkg, name string, millis int64) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: millis}, Funcs: []string{"e2e/shop/shop.go#Store.Name"}}
	}
	recs := []testimpact.Recorded{rec("e2e/bare", "TestBare", 1)}
	for _, name := range everyShopTest {
		millis := int64(100)
		if name == "TestFour" {
			millis = 10
		}
		recs = append(recs, rec("e2e/shop", name, millis))
	}
	recs[0].Funcs = nil
	m := testimpact.Build("c0", "e2e", nil, recs, map[string]testimpact.Package{"e2e/bare": {}, "e2e/shop": {Imports: []string{"libs/store"}}})
	if linked != nil {
		m.SetLinked(map[string][]string{"e2e/shop": linked, "e2e/bare": bareLinked})
	}
	in := testimpact.Input{
		Config: fixtureConfig(t), Map: m, Source: source{old: old, updated: updated},
		Tests: map[string][]string{"e2e/bare": {"TestBare"}, "e2e/shop": slices.Clone(everyShopTest)},
	}
	files := maps.Clone(old)
	maps.Copy(files, updated)
	for _, file := range slices.Sorted(maps.Keys(files)) {
		was, had := old[file]
		is, has := updated[file]
		switch {
		case !had:
			in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: 'A'})
		case !has:
			in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: 'D'})
		case was != is:
			in.Changes = append(in.Changes, testimpact.Change{Path: file, Status: 'M'})
		}
	}
	return in
}

// shopPicks plans in, beside a new test (besideNew), and returns the tests of
// e2e/shop it picks, with the first reason of each, and the plan.
func shopPicks(t *testing.T, in testimpact.Input) ([]string, map[string]string, testimpact.Plan) {
	t.Helper()
	plan := besideNew(t, in)
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	got, reasons := picked(plan)
	slices.Sort(got)
	return got, reasons, plan
}

// importNotes are the notes of a plan on what a test file imports.
func importNotes(plan testimpact.Plan) []string {
	var notes []string
	for _, note := range plan.Notes {
		if strings.HasPrefix(note, "e2e/shop/shop_test.go imports ") {
			notes = append(notes, note)
		}
	}
	return notes
}

// kitOnly are the files of libs/kit with the text of kit.go given.
func kitOnly(text string) map[string]string { return map[string]string{"libs/kit/kit.go": text} }

// everyShopTest are the tests of shopTest.
var everyShopTest = []string{"TestFive", "TestFour", "TestOne", "TestThree", "TestTwo"}

func TestATestFilesNewImportThatRunsNothingAtStartReachesTheTestsThatNameItAlone(t *testing.T) {
	t.Parallel()
	const plain = "package kit\n\nconst K = 1\n\ntype Text string\n\nfunc Make() Text { return \"x\" }\n"
	cases := []struct {
		name string
		// extra are the files of the tree under test beside shopTree's, in
		// both trees where the binary links them already; test is
		// shop_test.go in the tree under test, "" for usingKit.
		extra map[string]string
		test  string
		// links are what the binary links beside shopLinked.
		links []string
		want  []string
		// anew are the packages the plan's note names; "" for no note.
		anew string
	}{
		{"functions, types and constants alone", kitOnly(plain), "", nil, []string{"TestFive"}, "libs/kit"},
		{
			"initialisers that only make values",
			map[string]string{
				"libs/kit/kit.go": "package kit\n\nimport (\n\t_ \"embed\"\n\t\"errors\"\n)\n\nconst K = 1\n\ntype T struct{ N int }\n\nvar names = map[string]int{\"a\": 1}\n\n" +
					"var one = &T{N: 1}\n\nvar errOld = errors.New(\"kit: too old\")\n\nvar make = func() *T { return &T{N: 2} }\n\nvar _ error = (*T)(nil)\n\nfunc (*T) Error() string { return \"t\" }\n\n//go:embed data.txt\nvar data string\n",
				"libs/kit/data.txt": "data\n",
			},
			"", []string{"embed"}, []string{"TestFive"}, "libs/kit",
		},
		{
			"packages that link others anew, none of which runs anything",
			map[string]string{
				"libs/kit/kit.go":   "package kit\n\nimport (\n\t\"example.com/repo/libs/money\"\n\t\"example.com/repo/libs/units\"\n)\n\nconst K = money.Cents + units.Hundred\n",
				"libs/money/m.go":   "package money\n\nimport (\n\t\"fmt\"\n\n\t\"example.com/repo/libs/units\"\n)\n\nconst Cents = units.Hundred\n\nfunc Text(n int) string { return fmt.Sprint(n) }\n",
				"libs/units/u.go":   "package units\n\nconst Hundred = 100\n",
				"libs/units/u_t.go": "package units\n\nvar all = []int{Hundred}\n",
			},
			"", nil, []string{"TestFive"}, "libs/kit, libs/money, libs/units",
		},
		{
			"a package that imports what the binary links, whose init function runs in it already",
			kitOnly("package kit\n\nimport \"example.com/repo/libs/store\"\n\nconst K = 1\n\nvar Name = store.Name\n"),
			"", nil, []string{"TestFive"}, "libs/kit",
		},
		{
			"a package the binary links already, whatever it runs",
			kitOnly(plain + "\nfunc init() { println() }\n"), "", []string{kit}, []string{"TestFive"}, "",
		},
		{
			"a package outside the workspace that the binary links already",
			nil, gaining(t, shopTest, `_ "net/http/httptest"`, `_ "example.org/driver"`), []string{"net/http/httptest", "example.org/driver"}, nil, "",
		},
		{"a blank import of a package that runs nothing", kitOnly(plain), gaining(t, shopTest, `_ "`+kit+`"`), nil, nil, "libs/kit"},
		{"a name of its own for it", kitOnly(plain), edit(t, usingKit(t), `"`+kit+`"`, `own "`+kit+`"`, "kit.K", "own.K"), nil, []string{"TestFive"}, "libs/kit"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := shopTree(), shopTree()
			maps.Copy(updated, c.extra)
			if slices.Contains(c.links, kit) {
				maps.Copy(old, c.extra)
			}
			updated["e2e/shop/shop_test.go"] = c.test
			if c.test == "" {
				updated["e2e/shop/shop_test.go"] = usingKit(t)
			}
			got, reasons, plan := shopPicks(t, shopInput(t, append(slices.Clone(shopLinked), c.links...), old, updated))
			if !slices.Equal(got, c.want) {
				t.Fatalf("picked %q (%q), want %q", got, reasons, c.want)
			}
			var want []string
			if c.anew != "" {
				want = []string{"e2e/shop/shop_test.go imports " + kit + ", which no file of its package did: what that links anew (" + c.anew + ") only makes values when the test binary starts " +
					"(no init function, no initialiser that is not pure or calls a function of the workspace, no link directive, no cgo, no file but Go), and no package starts in another order: no test of e2e/shop is picked for it"}
			}
			if notes := importNotes(plan); !slices.Equal(notes, want) {
				t.Errorf("notes = %q, want %q", notes, want)
			}
		})
	}
}

// The test binary links the test files of the package and those of its
// external test package, a new file as well as one that was there.
func TestANewImportOfAnyTestFileOfAPackageIsJudgedByWhatItRunsAtStart(t *testing.T) {
	t.Parallel()
	const internal, external = "package shop", "package shop_test"
	body := func(clause string) string {
		return clause + "\n\nimport (\n\t\"testing\"\n\n\t\"" + kit + "\"\n)\n\nfunc TestMore(t *testing.T) { _ = kit.K }\n"
	}
	was := func(clause string) string {
		return clause + "\n\nimport \"testing\"\n\nfunc TestMore(t *testing.T) {}\n"
	}
	for _, clause := range []string{internal, external} {
		for how, before := range map[string]string{"a new file": "", "a changed file": was(clause)} {
			for _, start := range []string{"", "\nfunc init() { println() }\n"} {
				old, updated, linked := shopTree(), shopTree(), slices.Clone(shopLinked)
				if before != "" {
					old["e2e/shop/more_test.go"] = before
					if clause == external {
						linked = append(linked, mp+"e2e/shop_test")
					}
				}
				updated["e2e/shop/more_test.go"] = body(clause)
				updated["libs/kit/kit.go"] = "package kit\n\nconst K = 1\n" + start
				in := shopInput(t, linked, old, updated)
				in.Tests["e2e/shop"] = append(slices.Clone(everyShopTest), "TestMore")
				got, reasons, _ := shopPicks(t, in)
				// TestMore is none of the map's, and runs as every new test.
				want := []string{"TestMore"}
				if start != "" {
					want = slices.Sorted(slices.Values(append(slices.Clone(everyShopTest), "TestMore")))
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s of %s, libs/kit with %q: picked %q (%q), want %q", how, clause, start, got, reasons, want)
				}
			}
		}
	}
}

// A pure initialiser registers nothing, but one that may fail does so as
// the test binary starts, in every test of it alike: one test sees it.
func TestATestFilesNewImportWhoseInitialiserMayFailPicksTheCheapestTest(t *testing.T) {
	t.Parallel()
	old, updated := shopTree(), shopTree()
	// The file gains a package that cannot fail too, and the one that may
	// has initialisers and a file after it that cannot.
	updated["e2e/shop/shop_test.go"] = edit(t, usingKit(t), "\t\""+kit+"\"\n", "\t_ \"example.com/repo/libs/ant\"\n\t\""+kit+"\"\n")
	updated["libs/ant/ant.go"] = "package ant\n\nconst A = 1\n"
	updated["libs/kit/kit.go"] = "package kit\n\nimport \"example.com/repo/libs/words\"\n\nconst K = words.W\n"
	updated["libs/words/words.go"] = "package words\n\nimport (\n\t\"errors\"\n\t\"regexp\"\n)\n\nconst W = 1\n\nvar word = regexp.MustCompile(\"[a-z]+\")\n\nvar errNone = errors.New(\"no word\")\n"
	updated["libs/words/zwords.go"] = "package words\n\nimport \"errors\"\n\nvar errMore = errors.New(\"more than a word\")\n"
	for _, tree := range []map[string]string{old, updated} {
		tree["e2e/shop/words.go"] = "package shop\n\nimport \"regexp\"\n\nfunc Word(s string) bool { return regexp.MustCompile(\"[a-z]\").MatchString(s) }\n"
	}
	got, reasons, plan := shopPicks(t, shopInput(t, shopLinked, old, updated))
	if want := []string{"TestFive", "TestFour"}; !slices.Equal(got, want) {
		t.Fatalf("picked %q (%q), want %q", got, reasons, want)
	}
	const imports = "e2e/shop/shop_test.go imports " + kit + ", which no file of its package did"
	if want := "the test file " + imports + ", and a pure initialiser of what that links anew may fail when the test binary starts, in every test of it alike: the cheapest test of its binary"; reasons["TestFour"] != want {
		t.Errorf("the reason of TestFour = %q, want %q", reasons["TestFour"], want)
	}
	if notes := importNotes(plan); len(notes) != 2 || !strings.HasPrefix(notes[1], imports+": what that links anew (libs/kit, libs/words) only makes values") || !strings.HasSuffix(notes[1], ": the cheapest test of e2e/shop is picked for it, for an initialiser may still fail") {
		t.Errorf("notes = %q, want one that says why the cheapest test runs", notes)
	}

	// Where the tree has none of the recorded tests, those that took their
	// place run as every new test.
	in := shopInput(t, shopLinked, old, updated)
	in.Tests["e2e/shop"] = []string{"TestSix"}
	if got, reasons, _ := shopPicks(t, in); !slices.Equal(got, []string{"TestSix"}) {
		t.Errorf("none of the recorded tests is left: picked %q (%q), want TestSix", got, reasons)
	}

	// The cheapest may be the first test of the map, here one that does not
	// name the import.
	updated["e2e/shop/shop_test.go"] = gaining(t, shopTest, `_ "`+kit+`"`)
	in = shopInput(t, shopLinked, old, updated)
	delete(in.Tests, "e2e/bare")
	in.Map.Tests = in.Map.Tests[1:]
	in.Map.Tests[0].Millis = 1
	if got, reasons, _ := shopPicks(t, in); !slices.Equal(got, []string{"TestFive"}) {
		t.Errorf("the map's first test is the cheapest: picked %q (%q), want TestFive", got, reasons)
	}
}

func TestATestFilesNewImportThatMayActAtStartReachesThePackage(t *testing.T) {
	t.Parallel()
	const plain = "package kit\n\nconst K = 1\n"
	blank := gaining(t, shopTest, `_ "`+kit+`"`)
	cases := []struct {
		name  string
		extra map[string]string
		// test is shop_test.go in the tree under test; "" for usingKit.
		test string
		// why is what the reason says beyond the import.
		why string
	}{
		{"an init function", kitOnly(plain + "\nfunc init() { println() }\n"), "", "libs/kit/kit.go has an init function"},
		{"a blank import of a package with an init function", kitOnly(plain + "\nfunc init() { println() }\n"), blank, "libs/kit/kit.go has an init function"},
		{
			"an init function two packages down",
			map[string]string{
				"libs/kit/kit.go": "package kit\n\nimport \"example.com/repo/libs/money\"\n\nconst K = money.Cents\n",
				"libs/money/m.go": "package money\n\nimport _ \"example.com/repo/libs/units\"\n\nconst Cents = 1\n",
				"libs/units/u.go": "package units\n\nfunc init() { println() }\n",
			},
			"", "libs/units/u.go has an init function",
		},
		{"an init function of one build", map[string]string{"libs/kit/kit.go": plain, "libs/kit/k_linux.go": "//go:build linux\n\npackage kit\n\nfunc init() { println() }\n"}, "", "libs/kit/k_linux.go has an init function"},
		{
			"an initialiser that calls what may act",
			kitOnly("package kit\n\nimport \"strings\"\n\nconst K = 1\n\nvar plain = strings.NewReplacer(\"a\", \"b\")\n"),
			"", "the initialiser of plain in libs/kit/kit.go is not pure: it calls strings.NewReplacer, which is not known to act on its arguments alone",
		},
		{
			"an initialiser that registers, in a package linked after a quiet one",
			map[string]string{
				"libs/kit/kit.go": "package kit\n\nimport (\n\t\"errors\"\n\n\t\"example.com/repo/libs/money\"\n)\n\nconst K = money.Cents\n\nvar errOld = errors.New(\"old\")\n",
				"libs/money/m.go": "package money\n\nimport \"example.com/repo/libs/store\"\n\nconst Cents = 1\n\nvar _ = store.Register(\"money\")\n",
			},
			"", "the initialiser of _ in libs/money/m.go is not pure: it calls store.Register, which is not known to act on its arguments alone",
		},
		{
			"an initialiser that calls a function of the package, pure as it is",
			kitOnly("package kit\n\nvar K = made()\n\nfunc made() int { return 1 }\n"),
			"", "the initialiser of K in libs/kit/kit.go is not pure: it calls made, which is not known to act on its arguments alone",
		},
		{
			"an initialiser that calls a function of another package of the workspace, pure as it is",
			map[string]string{
				"libs/kit/kit.go": "package kit\n\nimport \"example.com/repo/libs/money\"\n\nvar K = money.Cents()\n",
				"libs/money/m.go": "package money\n\nfunc Cents() int { return 1 }\n",
			},
			"", "the initialiser of K in libs/kit/kit.go is not pure: it calls money.Cents, which is not known to act on its arguments alone",
		},
		{"a package outside the workspace", nil, gaining(t, shopTest, `_ "example.org/driver"`), "example.org/driver is no package of the workspace, and the binary does not link it yet"},
		{"a package of the standard library that the binary does not link", nil, gaining(t, shopTest, `_ "html"`), "html is no package of the workspace, and the binary does not link it yet"},
		{
			"a package outside the workspace that a package of it imports",
			kitOnly("package kit\n\nimport _ \"example.org/driver\"\n\nconst K = 1\n"), "", "example.org/driver is no package of the workspace, and the binary does not link it yet",
		},
		{"a link directive", kitOnly("package kit\n\nimport _ \"unsafe\"\n\nconst K = 1\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n"), "", "libs/kit/kit.go has a //go:linkname directive"},
		{"cgo", kitOnly("package kit\n\nimport \"C\"\n\nconst K = 1\n"), "", "libs/kit/kit.go uses cgo"},
		{"assembly beside the Go files", map[string]string{"libs/kit/kit.go": plain, "libs/kit/k.s": "TEXT ·K(SB),$0"}, "", "libs/kit holds libs/kit/k.s, which is linked but not Go"},
		{"generated code", map[string]string{"libs/kit/gen/k.go": "package gen\n\nconst K = 1\n"}, gaining(t, shopTest, `_ "`+kit+`/gen"`), "libs/kit/gen is generated code, which the tree under test does not hold"},
		{"a file that does not parse", kitOnly("package kit\n\nfunc {"), "", "libs/kit/kit.go does not parse"},
		{"a package the tree does not hold", nil, "", "libs/kit has no Go file in the tree under test"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := shopTree(), shopTree()
			maps.Copy(updated, c.extra)
			updated["e2e/shop/shop_test.go"] = c.test
			if c.test == "" {
				updated["e2e/shop/shop_test.go"] = usingKit(t)
			}
			in := shopInput(t, shopLinked, old, updated)
			in.Config.Generated.Dirs = []string{"gen"}
			got, reasons, _ := shopPicks(t, in)
			if !slices.Equal(got, everyShopTest) {
				t.Fatalf("picked %q (%q), want %q", got, reasons, everyShopTest)
			}
			if want := ": what it runs at start is new to every test (" + c.why + ")"; !strings.HasSuffix(reasons["TestOne"], want) || !strings.Contains(reasons["TestOne"], " came, and no other file of the package imports it") {
				t.Errorf("the reason of TestOne = %q, want it to end with %q", reasons["TestOne"], want)
			}
		})
	}
}

// What the test binaries link is read with a recording: a landing that
// records no test carries the lists of the map before, by which a binary
// does not link what this import brings, and a later change of that would
// not reach its tests. So where a recording that carries tests
// (Input.Carries) would run nothing else, it runs one.
func TestAPlanOfNoTestRunsOneWhereABinaryLinksAPackageAnew(t *testing.T) {
	t.Parallel()
	const reason = " for the first time, and no other test runs: the next map learns what the test binaries link only from a recording, so one test runs"
	shop := func(updated map[string]string, links ...string) testimpact.Input {
		tree := shopTree()
		maps.Copy(tree, updated)
		return shopInput(t, append(slices.Clone(shopLinked), links...), shopTree(), tree)
	}
	own, changes := firstImport(map[string]string{"libs/f/f.go": "package f\n"}, mp+"libs/f")
	blank := gaining(t, shopTest, `_ "`+kit+`"`)
	const plain = "package kit\n\nconst K = 1\n"
	cases := []struct {
		name string
		in   testimpact.Input
		want string
		why  string
	}{
		{"an import of a test file", shop(map[string]string{"e2e/shop/shop_test.go": blank, "libs/kit/kit.go": plain}), "e2e/shop TestFour", "e2e/shop/shop_test.go imports " + kit + reason},
		{
			"an import of the package's own file",
			// Of the recorded tests the tree has the map's first alone.
			testimpact.Input{Config: fixtureConfig(t), Map: startupMap(startupLinked), Tests: map[string][]string{"e2e/a": {"TestA"}}, Source: own, Changes: changes},
			"e2e/a TestA", "libs/i/a.go imports " + mp + "libs/f" + reason,
		},
		{"an import that a test names", shop(map[string]string{"e2e/shop/shop_test.go": usingKit(t), "libs/kit/kit.go": plain}), "e2e/shop TestFive", "its test function changed in"},
		{"an import of a package the binary links already", shop(map[string]string{"e2e/shop/shop_test.go": gaining(t, shopTest, `_ "`+mp+`libs/store"`)}), "", ""},
	}
	for _, c := range cases {
		c.in.Carries = true
		plan := selectPlan(t, c.in)
		var got []string
		for _, pick := range plan.Picks {
			got = append(got, pick.Package+" "+pick.Name)
		}
		if strings.Join(got, ", ") != c.want {
			t.Errorf("%s: picked %q, want %q", c.name, got, c.want)
		} else if len(got) > 0 && !strings.Contains(plan.Picks[0].Reason, c.why) {
			t.Errorf("%s: %s runs because %q, want a reason that holds %q", c.name, c.want, plan.Picks[0].Reason, c.why)
		}
	}
}

// An import of the package's own file is held to more: other packages may
// wait for that one, and start later than they did for what it imports. Pure
// as its initialiser is, it then reaches every test whose binary links the
// package.
func TestAPureInitialiserReachesEveryTestWhereAnImportOfThePackagesOwnFileMovesTheOrder(t *testing.T) {
	t.Parallel()
	src, changes := firstImport(map[string]string{"libs/f/f.go": "package f\n\nimport \"regexp\"\n\nvar shape = regexp.MustCompile(\"^a$\")\n"}, mp+"libs/f")
	got, plan := startupPicks(t, fixtureConfig(t), src, append(slices.Clone(startupLinked), "regexp"), changes)
	if why := " starts after libs/f in the linker's order and waits for every import of it"; !slices.Equal(got, every) || !strings.HasSuffix(plan.Picks[0].Reason, why) {
		t.Errorf("picked %q (%q), want %q for a reason that ends with %q", got, reasonsOf(plan), every, why)
	}
}

// Where the map does not say what the test binary links, or the tree cannot
// be listed, what an import links anew is not known. A dot import may give
// any name of the file another meaning, whatever its package runs.
func TestATestFilesNewImportThatCannotBeJudgedReachesThePackage(t *testing.T) {
	t.Parallel()
	old, updated := shopTree(), shopTree()
	updated["e2e/shop/shop_test.go"] = usingKit(t)
	updated["libs/kit/kit.go"] = "package kit\n\nconst K = 1\n"
	unlisted := shopInput(t, nil, old, updated)
	noDirs := shopInput(t, shopLinked, old, updated)
	noDirs.Source = noListing{source{old: old, updated: updated}}
	imported := shopInput(t, shopLinked, old, updated)
	imported.Map.Imported = true
	dotted := maps.Clone(updated)
	dotted["e2e/shop/shop_test.go"] = gaining(t, shopTest, `. "`+kit+`"`)
	// beside is a map without the links, and another test file of the
	// package that has the import in both trees.
	beside := func(clause string) testimpact.Input {
		trees := [2]map[string]string{maps.Clone(old), maps.Clone(updated)}
		for _, tree := range trees {
			tree["libs/kit/kit.go"] = "package kit\n\nconst K = 1\n\nfunc init() { println() }\n"
			tree["e2e/shop/more_test.go"] = "package " + clause + "\n\nimport _ \"" + kit + "\"\n"
		}
		return shopInput(t, nil, trees[0], trees[1])
	}
	if got, reasons, _ := shopPicks(t, beside("shop")); !slices.Equal(got, []string{"TestFive"}) {
		t.Errorf("an import that another file of the test file's package has: picked %q (%q), want TestFive alone", got, reasons)
	}
	cases := []struct {
		name string
		in   testimpact.Input
		why  string
	}{
		{
			"a map without the binaries' links, and the external test package has the import",
			beside("shop_test"), "the import of " + kit + " came, and the file's package did not have it: what it runs at start is new to every test (the map does not say what the test binary of e2e/shop links)",
		},
		{"a map without the binaries' links", unlisted, "what it runs at start is new to every test (the map does not say what the test binary of e2e/shop links)"},
		{"an imported map, whose lists are of the program its tests ran against", imported, "what it runs at start is new to every test (the map does not say what the test binary of e2e/shop links)"},
		{"a source without listings", noDirs, "what it runs at start is new to every test (the directory listing of libs/kit cannot be read)"},
		{"a dot import", shopInput(t, shopLinked, old, dotted), "a dot import of " + kit + " came"},
	}
	for _, c := range cases {
		got, reasons, _ := shopPicks(t, c.in)
		if !slices.Equal(got, everyShopTest) || !strings.HasSuffix(reasons["TestOne"], c.why) {
			t.Errorf("%s: picked %q for %q, want %q for %q", c.name, got, reasons["TestOne"], everyShopTest, c.why)
		}
	}
}

// The map joins what a test binary links in every pass of the tests, the
// plain one and each variant's. What a file brings that one pass builds and
// another does not may be new to the other: the list then answers for no
// import, whichever pass is planned.
func TestAPackageThatOnePassAloneMayLinkIsNewToTheOthers(t *testing.T) {
	t.Parallel()
	const driver = "example.org/driver"
	proxy := []testimpact.Variant{{Name: "proxy", Tags: []string{"viaproxy"}, Env: []string{"SHOP_PROXY_URL"}}}
	legacy := testimpact.Variant{Name: "legacy", Tags: []string{"legacy"}}
	file := func(constraint, clause string, paths ...string) string {
		text := "//go:build " + constraint + "\n\npackage " + clause + "\n"
		for _, path := range paths {
			text += "\nimport _ \"" + path + "\"\n"
		}
		return text
	}
	cases := []struct {
		name string
		// both are the files of both trees beside shopTree's.
		both     map[string]string
		variants []testimpact.Variant
		// tags are those of every pass.
		tags []string
		// from is the file the reason names; "" where the import is quiet.
		from string
		// first is set where a first external test file brings the import,
		// after that of testing, which is quiet; else shop_test.go does.
		first bool
	}{
		{"a test file of a variant's build", map[string]string{"e2e/shop/proxy_test.go": file("viaproxy", "shop", driver)}, proxy, nil, "e2e/shop/proxy_test.go", false},
		{"a test file every build but the variant's holds", map[string]string{"e2e/shop/direct_test.go": file("!viaproxy", "shop", driver)}, proxy, nil, "e2e/shop/direct_test.go", false},
		{"a file of a package the binary links", map[string]string{"libs/store/proxy.go": file("viaproxy && linux", "store", driver)}, proxy, nil, "libs/store/proxy.go", false},
		{"a test file of a variant's build and of a tag of every pass", map[string]string{"e2e/shop/proxy_test.go": file("viaproxy && shared", "shop", driver)}, proxy, []string{"shared"}, "e2e/shop/proxy_test.go", false},
		{"a test file of the build of the second of two variants, which the first's leaves out", map[string]string{"e2e/shop/old_test.go": file("legacy && !viaproxy", "shop", driver)}, append(proxy, legacy), nil, "e2e/shop/old_test.go", false},
		{"a test file that a tag of every pass leaves out, and that of a variant too", map[string]string{"e2e/shop/old_test.go": file("!shared || legacy", "shop", driver)}, []testimpact.Variant{{Name: "proxy", Tags: []string{"shared", "legacy"}}}, []string{"shared"}, "e2e/shop/old_test.go", false},
		{"the second of two files of a variant's build", map[string]string{"e2e/shop/a_test.go": file("viaproxy", "shop", mp+"libs/store"), "e2e/shop/proxy_test.go": file("viaproxy", "shop", driver)}, proxy, nil, "e2e/shop/proxy_test.go", false},
		{"the second import of a file of a variant's build", map[string]string{"e2e/shop/proxy_test.go": file("viaproxy", "shop", mp+"libs/store", driver)}, proxy, nil, "e2e/shop/proxy_test.go", false},
		{"a test file of a variant's build, beside the first of the external test package", map[string]string{"e2e/shop/proxy_test.go": file("viaproxy", "shop", driver)}, proxy, nil, "e2e/shop/proxy_test.go", true},
		{"no file that the passes hold unlike", nil, proxy, nil, "", false},
		{"a file of a variant's build of the external test package, whose imports every pass has", map[string]string{"e2e/shop/proxy_test.go": file("viaproxy", "shop_test", mp+"e2e/shop", mp+"libs/store")}, proxy, nil, "", false},
		{"a file of a variant's build whose imports every pass has", map[string]string{"e2e/shop/proxy_test.go": file("viaproxy", "shop", mp+"libs/store")}, proxy, nil, "", false},
		{"a file of a build that is no pass", map[string]string{"e2e/shop/old_test.go": file("legacy", "shop", driver)}, proxy, nil, "", false},
		{"a file of a tag of every pass", map[string]string{"e2e/shop/proxy_test.go": file("shared", "shop", driver)}, proxy, []string{"shared"}, "", false},
		{"no variant", map[string]string{"e2e/shop/proxy_test.go": file("viaproxy", "shop", driver)}, nil, nil, "", false},
		{"a variant of environment variables alone", map[string]string{"e2e/shop/proxy_test.go": file("viaproxy", "shop", driver)}, []testimpact.Variant{{Name: "proxy", Env: []string{"SHOP_PROXY_URL"}}}, nil, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := shopTree(), shopTree()
			maps.Copy(old, c.both)
			maps.Copy(updated, c.both)
			if c.first {
				updated["e2e/shop/first_test.go"] = "package shop_test\n\nimport \"testing\"\n\nimport _ \"" + driver + "\"\n\nfunc help(*testing.T) {}\n"
			} else {
				updated["e2e/shop/shop_test.go"] = gaining(t, shopTest, `_ "`+driver+`"`)
			}
			in := shopInput(t, append(slices.Clone(shopLinked), driver), old, updated)
			in.Config.Variants, in.Config.Build.Tags = c.variants, c.tags
			var want []string
			if c.from != "" {
				want = everyShopTest
			}
			why := "what it runs at start is new to every test (the map joins what the test binary of e2e/shop links in every pass of the tests, and " + c.from + ", which not every pass builds, imports " + driver + ", which no file of every build is seen to bring)"
			passes := []*testimpact.Config{in.Config}
			for _, v := range c.variants {
				of, ok := in.Config.ForVariant(v.Name)
				if !ok {
					t.Fatalf("the config has no variant %s", v.Name)
				}
				passes = append(passes, of)
			}
			for _, pass := range passes {
				in.Config = pass
				got, reasons, _ := shopPicks(t, in)
				if !slices.Equal(got, want) {
					t.Fatalf("the pass %q: picked %q (%q), want %q", pass.VariantName(), got, reasons, want)
				}
				if c.from != "" && !strings.HasSuffix(reasons["TestOne"], why) {
					t.Errorf("the pass %q: the reason of TestOne = %q, want it to end with %q", pass.VariantName(), reasons["TestOne"], why)
				}
			}
		})
	}
}

// The packages start one at a time, always the first by the linker's key
// among those whose imports have started. A new import delays the test
// file's package until what it links anew has started: a package that sorts
// between the two may then start before it that started after it.
func TestATestFilesNewImportIsQuietOnlyWhereThePackagesStartInTheirOrder(t *testing.T) {
	t.Parallel()
	const (
		plain = "package kit\n\nconst K = 1\n"
		zooed = "package kit\n\nimport _ \"example.com/repo/libs/zoo\"\n\nconst K = 1\n"
		order = "the packages may start in another order: "
		app   = mp + "libs/app"
		zoo   = mp + "libs/zoo"
	)
	starting := func(name string) string { return "package " + name + "\n\nfunc init() { println() }\n" }
	// own is shop.go with one more import, and outside a test file of the
	// external test package with the given ones.
	own := func(path string) string {
		return edit(t, shopTree()["e2e/shop/shop.go"], "\t\"strings\"\n", "\t\"strings\"\n\n\t_ \""+path+"\"\n")
	}
	outside := func(paths ...string) string {
		body := "package shop_test\n\nimport (\n\t\"testing\"\n\n"
		for _, path := range paths {
			body += "\t_ \"" + path + "\"\n"
		}
		return body + ")\n\nfunc TestMore(t *testing.T) {}\n"
	}
	const shop, external = mp + "e2e/shop", mp + "e2e/shop_test"
	cases := []struct {
		name string
		// both are the files of both trees, and extra those of the tree
		// under test alone, that differ from shopTree and shopTest.
		both, extra map[string]string
		links       []string
		// why is why every test runs; "" where the import is quiet.
		why string
	}{
		{
			"a package between them that the external test package alone waits for",
			map[string]string{"libs/app/app.go": starting("app"), "e2e/shop/more_test.go": outside(shop, app)}, kitOnly(plain), []string{external, app},
			order + app + " sorts between e2e/shop and libs/kit in the linker's order, and neither e2e/shop is known to wait for it nor it for e2e/shop",
		},
		{
			"a package between them that the importer waits for too",
			map[string]string{"libs/app/app.go": starting("app"), "e2e/shop/more_test.go": outside(shop, app), "e2e/shop/shop.go": own(app)}, kitOnly(plain), []string{external, app}, "",
		},
		{
			"the external test package between them, which does not import the importer",
			map[string]string{"e2e/shop/more_test.go": outside()}, kitOnly(plain), []string{external},
			order + external + " sorts between e2e/shop and libs/kit in the linker's order, and neither e2e/shop is known to wait for it nor it for e2e/shop",
		},
		{
			"a package between them that waits for the importer, as the external test package does through it",
			map[string]string{"libs/app/app.go": "package app\n\nimport _ \"" + shop + "\"\n\nfunc init() { println() }\n", "e2e/shop/more_test.go": outside(app)}, kitOnly(plain), []string{external, app}, "",
		},
		{
			"a package between them that waited for the importer until the change",
			map[string]string{"libs/app/app.go": starting("app"), "libs/app/shop.go": "package app\n\nimport _ \"" + shop + "\"\n", "e2e/shop/more_test.go": outside(app)},
			map[string]string{"libs/kit/kit.go": plain, "libs/app/shop.go": "package app\n"}, []string{external, app},
			order + app + " sorts between e2e/shop and libs/kit in the linker's order, and neither e2e/shop is known to wait for it nor it for e2e/shop",
		},
		{
			"packages that sort before the importer, and after what it imports",
			map[string]string{"apps/a/a.go": starting("a"), "libs/zoo/z.go": starting("zoo"), "e2e/shop/more_test.go": outside(shop, mp+"apps/a", zoo)}, kitOnly(plain), []string{external, mp + "apps/a", zoo, "net/http"}, "",
		},
		{
			"a package between the importer and one linked two packages down",
			map[string]string{"libs/lot/lot.go": starting("lot"), "e2e/shop/more_test.go": outside(shop, mp+"libs/lot")},
			map[string]string{"libs/kit/kit.go": "package kit\n\nimport \"example.com/repo/libs/money\"\n\nconst K = money.Cents\n", "libs/money/m.go": "package money\n\nconst Cents = 1\n"},
			[]string{external, mp + "libs/lot"},
			order + mp + "libs/lot sorts between e2e/shop and libs/money in the linker's order, and neither e2e/shop is known to wait for it nor it for e2e/shop",
		},
		{
			"a package between the importer and the new one, which links another that sorts before both",
			map[string]string{"libs/app/app.go": starting("app"), "e2e/shop/more_test.go": outside(shop, app)},
			map[string]string{"libs/kit/kit.go": "package kit\n\nimport \"example.com/repo/libs/ant\"\n\nconst K = ant.A\n", "libs/ant/ant.go": "package ant\n\nconst A = 1\n"},
			[]string{external, app},
			order + app + " sorts between e2e/shop and libs/kit in the linker's order, and neither e2e/shop is known to wait for it nor it for e2e/shop",
		},
		{
			"an import of the new package that the external test package alone waits for",
			map[string]string{"libs/zoo/z.go": starting("zoo"), "e2e/shop/more_test.go": outside(shop, zoo)}, kitOnly(zooed), []string{external, zoo},
			order + "libs/kit waits for " + zoo + ", which e2e/shop is not known to wait for",
		},
		{
			"an import of the new package that the importer waits for through another",
			map[string]string{"libs/zoo/z.go": starting("zoo"), "e2e/shop/more_test.go": outside(shop, zoo), "libs/store/store.go": "package store\n\nimport _ \"" + zoo + "\"\n\nconst Name = \"store\"\n"},
			kitOnly(zooed), []string{external, zoo}, "",
		},
		{
			"an import of the new package that the importer waits for in one build alone",
			map[string]string{"libs/zoo/z.go": starting("zoo"), "e2e/shop/more_test.go": outside(shop, zoo), "e2e/shop/shop_linux.go": "package shop\n\nimport _ \"" + zoo + "\"\n"},
			kitOnly(zooed), []string{external, zoo},
			order + "libs/kit waits for " + zoo + ", which e2e/shop is not known to wait for",
		},
		{
			"an import of the new package that a test file of the importer had",
			map[string]string{"libs/zoo/z.go": starting("zoo"), "e2e/shop/more_test.go": outside(shop), "e2e/shop/zoo_test.go": "package shop\n\nimport _ \"" + zoo + "\"\n"},
			kitOnly(zooed), []string{external, zoo}, "",
		},
		{
			"an import of the new package that the importer gains with it",
			map[string]string{"libs/zoo/z.go": starting("zoo"), "e2e/shop/more_test.go": outside(shop, zoo)},
			map[string]string{"libs/kit/kit.go": zooed, "e2e/shop/zoo_test.go": "package shop\n\nimport _ \"" + zoo + "\"\n"},
			[]string{external, zoo},
			order + "libs/kit waits for " + zoo + ", which e2e/shop is not known to wait for",
		},
		{
			// What packages outside the workspace import is not read.
			"an import of the new package that the external test package may have brought",
			map[string]string{"e2e/shop/more_test.go": outside(shop, "example.org/pages")}, kitOnly("package kit\n\nimport _ \"html\"\n\nconst K = 1\n"), []string{external, "example.org/pages", "html"},
			order + "libs/kit waits for html, which e2e/shop is not known to wait for",
		},
		{
			"without an external test package the importer waits for all the binary links",
			map[string]string{"libs/app/app.go": starting("app")}, kitOnly("package kit\n\nimport _ \"html\"\n\nconst K = 1\n"), []string{app, "example.org/pages", "html"}, "",
		},
		{
			"but for what the main program of go test may have brought, as into every test binary",
			nil, kitOnly("package kit\n\nimport _ \"go/ast\"\n\nconst K = 1\n"), nil,
			order + "libs/kit waits for go/ast, which e2e/shop is not known to wait for",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := shopTree(), shopTree()
			maps.Copy(old, c.both)
			maps.Copy(updated, c.both)
			maps.Copy(updated, c.extra)
			updated["e2e/shop/shop_test.go"] = usingKit(t)
			got, reasons, _ := shopPicks(t, shopInput(t, append(slices.Clone(shopLinked), c.links...), old, updated))
			want := []string{"TestFive"}
			if c.why != "" {
				want = everyShopTest
			}
			if !slices.Equal(got, want) {
				t.Fatalf("picked %q (%q), want %q", got, reasons, want)
			}
			if c.why != "" && !strings.Contains(reasons["TestOne"], ": what it runs at start is new to every test ("+c.why) {
				t.Errorf("the reason of TestOne = %q, want it to hold %q", reasons["TestOne"], c.why)
			}
		})
	}
}

// The import paths of a workspace's modules may lie far apart, so that a
// package outside it sorts between two of it. Which package that waits for is
// not read, whatever a package at the root of the workspace imports.
func TestAPackageOutsideTheWorkspaceMayStartBetweenTwoOfIt(t *testing.T) {
	t.Parallel()
	const module, between = "example.net/sdk", "example.com/shelf"
	old := shopTree()
	old["root.go"] = "package repo\n\nimport _ \"" + mp + "e2e/shop\"\n"
	old["e2e/shop/more_test.go"] = "package shop_test\n\nimport (\n\t_ \"" + between + "\"\n\t_ \"" + mp + "e2e/shop\"\n)\n"
	old["sdk/kit/kit.go"] = "package kit\n\nconst K = 1\n"
	updated := maps.Clone(old)
	updated["e2e/shop/shop_test.go"] = gaining(t, shopTest, `_ "`+module+`/kit"`)
	in := shopInput(t, append(slices.Clone(shopLinked), mp+"e2e/shop_test", between), old, updated)
	in.Config.ModulePaths = map[string]string{"sdk": module}
	got, reasons, _ := shopPicks(t, in)
	if why := "the packages may start in another order: " + between + " sorts between e2e/shop and sdk/kit in the linker's order, and neither e2e/shop is known to wait for it nor it for e2e/shop)"; !slices.Equal(got, everyShopTest) || !strings.HasSuffix(reasons["TestOne"], why) {
		t.Errorf("picked %q (%q), want every test of e2e/shop for a reason that ends with %q", got, reasons, why)
	}
}

// A package that the binary links already runs nothing anew, but the test
// file's package now starts after it: that is the order it started in only
// where it waited for that package before. The same holds for an import that
// went, of a package that the binary still links.
func TestATestFilesImportOfALinkedPackageIsQuietOnlyWhereItsOwnPackageWaitsForItInBothTrees(t *testing.T) {
	t.Parallel()
	const (
		test, external = "e2e/shop/shop_test.go", "e2e/shop/more_test.go"
		shop, outside  = mp + "e2e/shop", mp + "e2e/shop_test"
		hub            = mp + "libs/hub"
		came           = "a package that the test binary links already: the packages may start in another order: e2e/shop is not known to have waited for it"
		cameOutside    = "a package that the test binary links already: the packages may start in another order: e2e/shop_test is not known to have waited for it"
		went           = "went: the packages may start in another order: e2e/shop is not known to wait for it any more"
		wentOutside    = "went: the packages may start in another order: e2e/shop_test is not known to wait for it any more"
		// gone is what is said of every import that no other file of every
		// build has, whether the binary still links it or not.
		gone = "went, and no other file of the package imports it: what it ran at start is gone from every test"
	)
	// importing is a file that imports the paths, and tests a test file that
	// also imports testing.
	importing := func(clause string, paths ...string) string {
		body := "package " + clause + "\n"
		for _, path := range paths {
			body += "\nimport _ \"" + path + "\"\n"
		}
		return body
	}
	tests := func(clause string, paths ...string) string {
		return importing(clause, append([]string{"testing"}, paths...)...) + "\nfunc help() {}\n\nfunc TestMore(t *testing.T) { help() }\n"
	}
	// used is such a file without the helper, whose test function names what
	// path imports: the import comes and goes with that function alone.
	used := func(text, path string) string {
		if !strings.Contains(text, "TestMore") {
			return text
		}
		text = strings.Replace(text, "func help() {}\n\n", "", 1)
		if named := strings.Replace(text, "_ \""+path+"\"", "k \""+path+"\"", 1); named != text {
			return strings.Replace(named, "{ help() }", "{ _ = k.K }", 1)
		}
		return strings.Replace(text, "{ help() }", "{}", 1)
	}
	// all is shop_test.go as the external test package's: the package's own
	// files then import no testing package.
	all := strings.Replace(shopTest, "package shop\n", "package shop_test\n", 1)
	cases := []struct {
		name string
		// with are files of both trees beside shopTree's, whose
		// shop_test.go imports testing alone, and libs/kit, which runs
		// something. The file more_test.go or the one the case names
		// otherwise has the import in one tree alone.
		with map[string]string
		// file gains or loses the import: without and having are its texts
		// in the tree that does not have it and in the one that does, "" for
		// none.
		file, without, having string
		// also are files that differ between the two trees too, with their
		// texts in the one and in the other, "" for none.
		also map[string][2]string
		// path is what it imports, "" for kit.
		path string
		// links are what the binary links beside shopLinked.
		links []string
		// came is why every test runs where the import came, and went where
		// it went; "" where that is quiet.
		came, went string
	}{
		{
			name: "one the external test package alone waits for, through another",
			with: map[string]string{external: tests("shop_test", shop, hub), "libs/hub/hub.go": importing("hub", kit)},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{outside, hub, kit},
			came: came, went: gone,
		},
		{
			name: "one the external test package alone waits for, as a file of it imports it",
			with: map[string]string{external: tests("shop_test", shop, kit)},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{outside, kit},
			came: came, went: went,
		},
		{
			name: "one the test file's package waits for through another",
			with: map[string]string{external: tests("shop_test", shop, kit), "libs/store/store.go": importing("store", kit) + "\nconst Name = \"store\"\n"},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{outside, kit},
		},
		{
			name: "one the test file's package waits for through two others, by the last import of the last file of each",
			with: map[string]string{
				external: tests("shop_test", shop, kit), "libs/store/a.go": importing("store", "errors"), "libs/store/store.go": importing("store", "strings", mp+"libs/mid") + "\nconst Name = \"store\"\n",
				"libs/mid/a.go": importing("mid", "errors"), "libs/mid/mid.go": importing("mid", "strings", kit),
			},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{outside, mp + "libs/mid", kit},
		},
		{
			name: "one the test file's package waits for through another too, but only in the tree that has the import",
			with: map[string]string{external: tests("shop_test", shop, kit)},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{outside, kit},
			also: map[string][2]string{"libs/store/store.go": {shopTree()["libs/store/store.go"], edit(t, shopTree()["libs/store/store.go"], "package store\n", "package store\n\nimport \""+kit+"\"\n\nvar K = kit.K\n")}},
			came: came, went: went,
		},
		{
			name: "one that a package at the root of the workspace imports, which is none of the binary's",
			with: map[string]string{external: tests("shop_test", shop, kit), "root.go": importing("root", kit), "libs/store/store.go": importing("store", "errors") + "\nconst Name = \"store\"\n"},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{outside, kit},
			came: came, went: went,
		},
		{
			name: "one that another test file of the package imports in the tree in which this one does not",
			with: map[string]string{external: tests("shop_test", shop, kit)},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{outside, kit},
			also: map[string][2]string{"e2e/shop/other_test.go": {importing("shop", kit), ""}},
		},
		{
			name: "one a file of the package imports",
			with: map[string]string{external: tests("shop_test", shop, kit), "e2e/shop/kit.go": importing("shop", kit)},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{outside, kit},
		},
		{
			name: "one a file of the package imports, where no other test file does",
			with: map[string]string{"e2e/shop/kit.go": importing("shop", kit)},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{kit},
		},
		{
			name: "one the file has in both trees, under another name, as only one build does",
			with: map[string]string{external: tests("shop_test", shop, kit)},
			file: "e2e/shop/kit_linux_test.go", without: importing("shop", kit), having: "package shop\n\nimport k \"" + kit + "\"\n\nvar _ k.T\n", links: []string{outside, kit},
		},
		{
			name: "one another test file of the package imports",
			with: map[string]string{external: tests("shop_test", shop, kit), "e2e/shop/other_test.go": importing("shop", kit)},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{outside, kit},
		},
		{
			name: "one a file of the package imports in one build alone",
			with: map[string]string{external: tests("shop_test", shop, kit), "e2e/shop/kit_linux.go": importing("shop", kit)},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{outside, kit},
			came: came, went: went,
		},
		{
			name: "one a file of the package imports in one build alone, and another file of the package changed too",
			with: map[string]string{external: tests("shop_test", shop, kit), "e2e/shop/kit_linux.go": importing("shop", kit)},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{outside, kit},
			also: map[string][2]string{"e2e/shop/more.go": {importing("shop") + "\nfunc more() int { return 1 }\n", importing("shop") + "\nfunc more() int { return 2 }\n"}},
			came: came, went: went,
		},
		{
			name: "one of a binary without an external test package, whose every package but the main program's the test file's waits for",
			with: map[string]string{"e2e/shop/kit_linux.go": importing("shop", kit)},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", kit), links: []string{kit},
			went: gone,
		},
		{
			name: "one that the main program of go test may have brought",
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", "go/ast"), path: "go/ast",
			came: came, went: gone,
		},
		{
			name: "one of the standard library that the external test package alone waits for",
			with: map[string]string{external: tests("shop_test", shop, "text/template")},
			file: "e2e/shop/kit_test.go", without: tests("shop"), having: tests("shop", "text/template"), path: "text/template", links: []string{outside, "text/template"},
			came: came, went: went,
		},
		{
			name: "one that the testing package waits for, as the test file's package does",
			with: map[string]string{external: tests("shop_test", shop)},
			file: "e2e/shop/kit_test.go", without: importing("shop"), having: importing("shop", "path/filepath"), path: "path/filepath", links: []string{outside, "path/filepath"},
		},
		{
			name: "one of the external test package, which waits for the package and so for all that came with it",
			with: map[string]string{"e2e/shop/kit.go": importing("shop", hub), "libs/hub/hub.go": importing("hub", kit)},
			file: external, without: tests("shop_test", shop), having: tests("shop_test", shop, kit), links: []string{outside, hub, kit},
			went: gone,
		},
		{
			name: "one of the external test package that a test file of the package it waits for imports",
			with: map[string]string{"e2e/shop/other_test.go": importing("shop", kit)},
			file: external, without: tests("shop_test", shop), having: tests("shop_test", shop, kit), links: []string{outside, kit},
		},
		{
			name: "one of the external test package, which does not wait for the package",
			with: map[string]string{"e2e/shop/other_test.go": importing("shop", kit)},
			file: external, without: tests("shop_test"), having: tests("shop_test", kit), links: []string{outside, kit},
			came: cameOutside, went: wentOutside,
		},
		{
			name: "one of an external test package that the binary holds in one of the trees alone",
			with: map[string]string{"e2e/shop/other_test.go": importing("shop", kit)},
			file: external, having: tests("shop_test", kit), links: []string{kit},
		},
		{
			name: "one that every test binary links, of a package whose test files do not import the testing package",
			with: map[string]string{test: all},
			file: "e2e/shop/kit_test.go", without: importing("shop"), having: importing("shop", "path/filepath"), path: "path/filepath", links: []string{outside, "path/filepath"},
			came: came, went: went,
		},
		{
			name: "unsafe, which holds no code, of such a package",
			with: map[string]string{test: all},
			file: "e2e/shop/kit_test.go", without: importing("shop"), having: importing("shop", "unsafe"), path: "unsafe", links: []string{outside},
		},
		{
			name: "one that changes place with another, which the test file's package waits for through a file of its own",
			with: map[string]string{external: tests("shop_test", shop, kit, hub), "libs/hub/hub.go": importing("hub"), "e2e/shop/hub.go": importing("shop", hub)},
			file: "e2e/shop/kit_test.go", without: tests("shop", hub), having: tests("shop", kit), links: []string{outside, hub, kit},
			came: came, went: went,
		},
		{
			name: "one of a package whose own name ends as that of an external test package",
			with: map[string]string{"e2e/shop/shop.go": importing("shop_test", mp+"libs/store"), test: all, external: tests("shop_test_test", shop, kit)},
			file: "e2e/shop/kit_test.go", without: tests("shop_test"), having: tests("shop_test", kit), links: []string{outside, kit},
			came: came, went: went,
		},
		{
			name: "one of a file that holds nothing else, which the external test package has too",
			with: map[string]string{external: tests("shop_test", shop, kit)},
			file: "e2e/shop/deps_test.go", having: importing("shop", kit), links: []string{outside, kit},
			came: came, went: went,
		},
		{
			name: "one of a file that holds nothing else, which no other file of the package has",
			with: map[string]string{external: tests("shop_test", shop, hub), "libs/hub/hub.go": importing("hub", kit)},
			file: "e2e/shop/deps_test.go", having: importing("shop", kit), links: []string{outside, hub, kit},
			came: came, went: gone,
		},
		{
			name: "one of a file that holds nothing else, which a file of the package has too",
			with: map[string]string{external: tests("shop_test", shop, kit), "e2e/shop/kit.go": importing("shop", kit)},
			file: "e2e/shop/deps_test.go", having: importing("shop", kit), links: []string{outside, kit},
		},
		{
			name: "the testing package itself, with the one test file of such a package",
			with: map[string]string{test: all},
			file: "e2e/shop/kit_test.go", having: tests("shop"), path: "testing", links: []string{outside},
			came: came, went: went,
		},
	}
	for _, c := range cases {
		for i := range 4 {
			c, leaves, alone := c, i%2 == 1, i > 1
			name, why := c.name+", came", c.came
			if leaves {
				name, why = c.name+", went", c.went
			}
			if alone {
				name += " with a test function"
				c.without, c.having = used(c.without, cmp.Or(c.path, kit)), used(c.having, cmp.Or(c.path, kit))
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				tree := shopTree()
				tree["libs/kit/kit.go"] = "package kit\n\nconst K = 1\n\nfunc init() { println() }\n"
				maps.Copy(tree, c.with)
				trees := [2]map[string]string{maps.Clone(tree), maps.Clone(tree)}
				texts := maps.Clone(c.also)
				if texts == nil {
					texts = map[string][2]string{}
				}
				texts[c.file] = [2]string{c.without, c.having}
				for name, text := range texts {
					trees[0][name], trees[1][name] = text[0], text[1]
				}
				if leaves {
					trees[0], trees[1] = trees[1], trees[0]
				}
				for _, tree := range trees {
					maps.DeleteFunc(tree, func(_, text string) bool { return text == "" })
				}
				links := c.links
				if c.file == external && c.without == "" && leaves {
					links = append(slices.Clone(links), outside)
				}
				got, reasons, _ := shopPicks(t, shopInput(t, append(slices.Clone(shopLinked), links...), trees[0], trees[1]))
				var want []string
				if why != "" {
					want = everyShopTest
				}
				if !slices.Equal(got, want) {
					t.Fatalf("picked %q (%q), want %q", got, reasons, want)
				}
				if part := "the import of " + cmp.Or(c.path, kit) + " "; why != "" && (!strings.Contains(reasons["TestOne"], part) || !strings.HasSuffix(reasons["TestOne"], why)) {
					t.Errorf("the reason of TestOne = %q, want it to hold %q and to end with %q", reasons["TestOne"], part, why)
				}
			})
		}
	}
}

// The first test file of a package brings its imports, testing among them,
// to a package that did not wait for them. The binary of the external tests
// holds the package where it has a file but tests, and that package then
// starts later than it did; where it has none, the package is new to the
// binary, and nothing waits for it. An external test package is new to the
// binary with its first file, whatever the map says of the binary.
func TestTheFirstTestFileOfAPackageMayMoveItInTheStartOrder(t *testing.T) {
	t.Parallel()
	const file, order = "e2e/shop/first_test.go", "the import of testing came, a package that the test binary links already: the packages may start in another order: e2e/shop is not known to have waited for it"
	const oneBuild = "//go:build linux\n\n"
	outside := strings.Replace(shopTest, "package shop\n", "package shop_test\n", 1)
	first := func(clause string) string {
		return "package " + clause + "\n\nimport \"testing\"\n\nfunc TestFirst(t *testing.T) {}\n"
	}
	cases := []struct {
		name string
		// tests is shop_test.go in both trees, and first the new file; own
		// says that the package has a file but tests.
		tests, first string
		own          bool
		linked       []string
		why          string
	}{
		{"beside external tests, of a package the binary holds", outside, first("shop"), true, append([]string{mp + "e2e/shop_test"}, shopLinked...), order},
		{"beside external tests, of a package the map does not say the binary of", outside, first("shop"), true, nil, order},
		{"beside a test file of one build, of a package the map does not say the binary of", oneBuild + shopTest, first("shop"), true, nil, order},
		{"of an external test package that has a file of one build, of a binary the map does not say", oneBuild + outside, first("shop_test"), true, nil, strings.Replace(order, "e2e/shop is", "e2e/shop_test is", 1)},
		{"beside external tests, of a package that has no file but tests", outside, first("shop"), false, append([]string{mp + "e2e/shop_test"}, bareLinked[1:]...), ""},
		{"with a new package, beside external tests, of a package that has no file but tests", outside, strings.Replace(first("shop"), "\"testing\"\n", "\"testing\"\n\nimport _ \""+kit+"\"\n", 1), false, append([]string{mp + "e2e/shop_test", mp + "libs/app"}, bareLinked[1:]...), ""},
		{"of an external test package", shopTest, first("shop_test"), true, shopLinked, ""},
		{"of an external test package, of a binary the map does not say", shopTest, first("shop_test"), true, nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := shopTree(), shopTree()
			for _, tree := range []map[string]string{old, updated} {
				tree["e2e/shop/shop_test.go"] = c.tests
				if !c.own {
					delete(tree, "e2e/shop/shop.go")
				}
			}
			updated[file], updated["libs/kit/kit.go"] = c.first+"\nfunc help() {}\n", "package kit\n\nconst K = 1\n"
			in := shopInput(t, c.linked, old, updated)
			in.Tests["e2e/shop"] = append(slices.Clone(everyShopTest), "TestFirst")
			got, reasons, _ := shopPicks(t, in)
			want := []string{"TestFirst"}
			if c.why != "" {
				want = slices.Sorted(slices.Values(append(want, everyShopTest...)))
			}
			if !slices.Equal(got, want) {
				t.Fatalf("picked %q (%q), want %q", got, reasons, want)
			}
			if !strings.HasSuffix(reasons["TestOne"], c.why) {
				t.Errorf("the reason of TestOne = %q, want it to end with %q", reasons["TestOne"], c.why)
			}
		})
	}
}

// The external test package has a place of its own in the start order,
// under its own key. Where it waits for the package under test it waits for
// all the binary links but what go test's main program does; where it is new
// to the binary, nothing waits for it.
func TestAnExternalTestFilesNewImportIsHeldToTheOrderOfItsOwnPackage(t *testing.T) {
	t.Parallel()
	const file, external, order = "e2e/shop/more_test.go", mp + "e2e/shop_test", "the packages may start in another order: "
	outside := func(paths ...string) string {
		body := "package shop_test\n\nimport (\n\t\"testing\"\n\n"
		for _, path := range paths {
			body += "\t_ \"" + path + "\"\n"
		}
		return body + ")\n\nfunc TestMore(t *testing.T) {}\n"
	}
	const shop, app, bay = mp + "e2e/shop", mp + "libs/app", mp + "libs/bay"
	// Every tree holds libs/app, which the package under test imports, and
	// libs/bay, which imports that.
	tree := func() map[string]string {
		files := shopTree()
		files["libs/app/app.go"] = "package app\n\nfunc init() { println() }\n"
		files["e2e/shop/app.go"] = "package shop\n\nimport _ \"" + app + "\"\n"
		files["libs/bay/bay.go"] = "package bay\n\nimport _ \"" + shop + "\"\n\nfunc init() { println() }\n"
		return files
	}
	cases := []struct {
		name    string
		was, is string // more_test.go in the two trees, "" for none
		kit     string
		links   []string
		why     string // why every test runs, "" where the import is quiet
	}{
		{"it waits for the package under test, and for a package between them with it", outside(shop), outside(shop, kit), "package kit\n\nconst K = 1\n", []string{external}, ""},
		{"it waits for what a package outside the workspace may have brought", outside(shop), outside(shop, kit), "package kit\n\nimport _ \"html\"\n\nconst K = 1\n", []string{external, "html"}, ""},
		{
			"it is not known to wait for what every test binary links",
			outside(shop), outside(shop, kit), "package kit\n\nimport _ \"go/ast\"\n\nconst K = 1\n", []string{external},
			order + "libs/kit waits for go/ast, which e2e/shop_test is not known to wait for",
		},
		{
			"it does not import the package under test, whose imports it need not wait for",
			outside(), outside(kit), "package kit\n\nconst K = 1\n", []string{external},
			order + app + " sorts between e2e/shop_test and libs/kit in the linker's order, and neither e2e/shop_test is known to wait for it nor it for e2e/shop_test",
		},
		{
			"it is not known to wait for the package under test, for which a package between them waits",
			outside(app), outside(app, kit), "package kit\n\nconst K = 1\n", []string{external, bay},
			order + bay + " sorts between e2e/shop_test and libs/kit in the linker's order, and neither e2e/shop_test is known to wait for it nor it for e2e/shop_test",
		},
		{"it is new to the binary", "", outside(kit), "package kit\n\nimport _ \"go/ast\"\n\nconst K = 1\n", nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := tree(), tree()
			if c.was != "" {
				old[file] = c.was
			}
			updated[file], updated["libs/kit/kit.go"] = c.is, c.kit
			got, reasons, _ := shopPicks(t, shopInput(t, append(append(slices.Clone(shopLinked), app), c.links...), old, updated))
			var want []string
			if c.why != "" {
				want = everyShopTest
			}
			if !slices.Equal(got, want) {
				t.Fatalf("picked %q (%q), want %q", got, reasons, want)
			}
			if c.why != "" && !strings.HasSuffix(reasons["TestOne"], "("+c.why+")") {
				t.Errorf("the reason of TestOne = %q, want it to end with %q", reasons["TestOne"], c.why)
			}
		})
	}
}

// linkGraph is a test binary: what each package imports, and which run
// something when it starts.
type linkGraph struct {
	imports map[string][]string
	starts  map[string]bool
}

// links returns what the packages import, directly or through others, and
// themselves.
func (g linkGraph) links(from ...string) map[string]bool {
	seen := map[string]bool{}
	for queue := from; len(queue) > 0; queue = queue[1:] {
		if !seen[queue[0]] {
			seen[queue[0]] = true
			queue = append(queue, g.imports[queue[0]]...)
		}
	}
	return seen
}

// order returns the packages that run something in the order they start in,
// as the linker schedules them (cmd/link/internal/ld/inittask.go): always
// the first by its symbol's name of those whose imports have all started. A
// package that runs nothing takes a place too, where one it imports has one
// (cmd/compile/internal/pkginit).
func (g linkGraph) order() []string {
	tasks := map[string]bool{}
	var task func(string) bool
	task = func(p string) bool {
		if has, ok := tasks[p]; ok {
			return has
		}
		has := g.starts[p] || p == "main"
		for _, imp := range g.imports[p] {
			has = task(imp) || has
		}
		tasks[p] = has
		return has
	}
	key := func(p string) string { return testimpact.PathToPrefix(p) + "..inittask" }
	waiting := map[string]bool{}
	for p := range g.links("main") {
		if task(p) {
			waiting[p] = true
		}
	}
	var order []string
	for len(waiting) > 0 {
		next := ""
		for p := range waiting {
			ready := !slices.ContainsFunc(g.imports[p], func(imp string) bool { return waiting[imp] })
			if ready && (next == "" || key(p) < key(next)) {
				next = p
			}
		}
		delete(waiting, next)
		if g.starts[next] {
			order = append(order, next)
		}
	}
	return order
}

// file is the Go file of package name that imports what p does, with an
// init function where p runs something.
func (g linkGraph) file(name, p string) string {
	body := "package " + name + "\n"
	for _, imp := range g.imports[p] {
		body += "\nimport _ \"" + imp + "\"\n"
	}
	if g.starts[p] {
		body += "\nfunc init() { println() }\n"
	}
	return body
}

// Whatever a test binary is made of, an import that a test file gains or
// loses and that the plan lets pass leaves every package that runs something
// where it started. The plan is held against the linker's own schedule, over
// binaries made at random: of those whose schedule the import changes it lets
// none pass, and of those it does not change a good part.
func TestAQuietImportOfATestFileLeavesTheLinkersScheduleAsItWas(t *testing.T) {
	t.Parallel()
	for _, what := range []struct {
		name string
		// linked says that the binary links the package without the import,
		// and gone that the file loses the import instead of gaining it.
		linked, gone bool
		// quiet is the least share, in percent, of the imports that change
		// no schedule and that the plan lets pass.
		quiet int
	}{
		{"of a package new to the binary came", false, false, 33},
		{"of a package the binary links came", true, false, 33},
		{"of a package the binary links went", true, true, 20},
	} {
		t.Run("an import "+what.name, func(t *testing.T) {
			t.Parallel()
			quietImports(t, what.linked, what.gone, what.quiet)
		})
	}
}

// quietImports holds the plan against the linker's schedule for imports of
// one kind (TestAQuietImportOfATestFileLeavesTheLinkersScheduleAsItWas).
func quietImports(t *testing.T, ofLinked, gone bool, share int) {
	const shop, outside, enough = mp + "e2e/shop", mp + "e2e/shop_test", 150
	moved, kept, quiet := 0, 0, 0
	for seed := uint64(0); moved < enough || kept < enough; seed++ {
		if seed == 100*enough {
			t.Fatalf("of %d binaries the import changes the schedule of %d and not that of %d, want %d of each", seed, moved, kept, enough)
		}
		rnd := rand.New(rand.NewPCG(seed, 27))
		chance := func(percent int) bool { return rnd.IntN(100) < percent }
		some := func(of []string, percent int) []string {
			var out []string
			for _, p := range of {
				if chance(percent) {
					out = append(out, p)
				}
			}
			return out
		}
		// The standard library: what the testing package imports, what go
		// test's main program does beside it, and what neither does, some
		// of which sorts after the testing package and so starts after it.
		g := linkGraph{imports: map[string][]string{
			"errors": nil, "strings": {"errors"}, "os": {"errors"}, "fmt": {"os", "strings"}, "testing": {"errors", "fmt", "os", "strings"},
			"go/ast": {"strings"}, "text/tabwriter": {"fmt"}, "testing/internal/testdeps": {"go/ast", "text/tabwriter"},
			"html": {"strings"}, "text/template": {"fmt", "html"}, "vendor/net/idna": nil, "net/http": {"fmt", "vendor/net/idna"},
		}, starts: map[string]bool{"os": true, "strings": chance(50), "testing": true, "go/ast": chance(50), "html": chance(50), "net/http": chance(50), "text/tabwriter": chance(50), "text/template": chance(50)}}
		add := func(p string, starts bool, imports ...string) {
			g.imports[p], g.starts[p] = imports, starts
		}
		std := []string{"go/ast", "html", "net/http", "text/tabwriter", "text/template"}
		// Packages outside the workspace, whose imports the plan does not
		// read, then those the package under test may import, then those
		// that may import it.
		var foreign, below, above []string
		for _, name := range []string{"example.org/a", "example.org/z"} {
			add(name, chance(50), append(some(foreign, 50), some(std, 25)...)...)
			foreign = append(foreign, name)
		}
		places := []string{"apps/a", "e2e/shop/part", "libs/b", "libs/kit/a", "libs/m", "libs/x", "tools/t"}
		rnd.Shuffle(len(places), func(i, j int) { places[i], places[j] = places[j], places[i] })
		for _, dir := range places[:3] {
			add(mp+dir, chance(80), slices.Concat(some(below, 30), some(foreign, 25), some(std, 30))...)
			below = append(below, mp+dir)
		}
		add(shop, chance(80), slices.Concat(some(below, 40), some(foreign, 25), some(std, 15))...)
		for _, dir := range places[3:5] {
			add(mp+dir, chance(80), slices.Concat(some(below, 30), some(above, 30), some([]string{shop}, 40), some(foreign, 25), some(std, 30))...)
			above = append(above, mp+dir)
		}
		// The tests are the package's own, or its external test package's:
		// a file of the package that serves those need not import testing.
		external, inPackage := chance(50), chance(75)
		hasOutside := !inPackage || chance(70)
		if hasOutside {
			add(outside, chance(80), slices.Concat([]string{"testing"}, some([]string{shop}, 60), some(above, 70), some(below, 30), some(foreign, 25), some(std, 15))...)
		}
		own, inside, tests := g.imports[shop], some(foreign, 10), "package shop_test"
		if inPackage {
			inside, tests = append(inside, "testing"), "package shop"
		}
		g.imports[shop] = slices.Concat(own, inside)
		g.imports["main"] = []string{shop, "testing", "testing/internal/testdeps", "os"}
		if hasOutside {
			g.imports["main"] = append(g.imports["main"], outside)
		}

		old := map[string]string{
			"e2e/shop/shop.go":      linkGraph{map[string][]string{shop: own}, g.starts}.file("shop", shop),
			"e2e/shop/in_test.go":   linkGraph{map[string][]string{shop: inside}, nil}.file("shop", shop),
			"e2e/shop/shop_test.go": strings.Replace(shopTest, "package shop", tests, 1),
		}
		for _, p := range slices.Concat(below, above) {
			old[strings.TrimPrefix(p, mp)+"/p.go"] = g.file("p", p)
		}
		if hasOutside {
			old["e2e/shop/out_test.go"] = g.file("shop_test", outside)
		}
		linked := g.links("main")
		delete(linked, "main")
		importer, file := shop, "e2e/shop/in_test.go"
		if external {
			importer, file = outside, "e2e/shop/out_test.go"
		}

		// What the file imports, and what that links anew.
		after, imported, updated := linkGraph{maps.Clone(g.imports), g.starts}, kit, maps.Clone(old)
		if ofLinked {
			// A package that waits for the importer it cannot import.
			var may []string
			for _, p := range slices.Sorted(maps.Keys(linked)) {
				if !g.links(p)[importer] && !slices.Contains(inside, p) && !(external && slices.Contains(g.imports[outside], p)) {
					may = append(may, p)
				}
			}
			imported = may[rnd.IntN(len(may))]
		} else {
			// may be imported by a new package: of what the binary links, all
			// that does not wait for the test file's own package.
			may := slices.Concat(below, foreign, std)
			if external {
				may = append(may, above...)
			}
			may = slices.DeleteFunc(may, func(p string) bool { return !linked[p] })
			var anew []string
			for _, dir := range []string{"libs/q", "apps/q", "libs/kit"} {
				if dir == "libs/kit" || chance(30) {
					after.imports[mp+dir] = slices.Concat(some(anew, 60), some(may, 20))
					anew = append(anew, mp+dir)
				}
			}
			for _, p := range anew {
				updated[strings.TrimPrefix(p, mp)+"/p.go"] = after.file("p", p)
			}
		}
		after.imports[importer] = append(slices.Clone(after.imports[importer]), imported)
		if external && !hasOutside {
			after.imports[importer] = []string{"testing", imported}
			after.imports["main"] = append(slices.Clone(after.imports["main"]), outside)
		}
		if external {
			updated[file] = after.file("shop_test", outside)
		} else {
			updated[file] = linkGraph{map[string][]string{shop: append(slices.Clone(inside), imported)}, nil}.file("shop", shop)
		}
		if gone {
			g, after, old, updated = after, g, updated, old
		}

		before, now := g.order(), after.order()
		if slices.Equal(before, now) {
			if kept == enough {
				continue
			}
			kept++
		} else {
			if moved == enough {
				continue
			}
			moved++
		}
		links := g.links("main")
		delete(links, "main")
		in := shopInput(t, slices.Sorted(maps.Keys(links)), old, updated)
		in.Map.SetLinked(map[string][]string{"e2e/shop": slices.Sorted(maps.Keys(links)), "e2e/bare": slices.Sorted(maps.Keys(g.links("testing", "testing/internal/testdeps", "os")))})
		got, reasons, plan := shopPicks(t, in)
		switch {
		case len(got) == 0 && !slices.Equal(before, now):
			t.Fatalf("seed %d: the import of %s is let pass, and the packages start in another order: %q before, %q after (%q)", seed, imported, before, now, plan.Notes)
		case len(got) == 0:
			quiet++
		case !strings.Contains(reasons["TestOne"], "the packages may start in another order") && !(gone && strings.Contains(reasons["TestOne"], "what it ran at start is gone from every test")):
			t.Fatalf("seed %d: picked %q for %q, want no other reason than the order", seed, got, reasons["TestOne"])
		}
	}
	if quiet*100 < kept*share {
		t.Errorf("the plan lets %d of %d imports pass that change no schedule, want %d percent", quiet, kept, share)
	}
	t.Logf("the plan lets %d of %d imports pass that change no schedule", quiet, kept)
}

// Two test files that gain one import in one change do not answer for each
// other: the package had it in neither, and the binary links it anew.
func TestAnImportThatCameToTwoTestFilesOfAPackageIsNewToIt(t *testing.T) {
	t.Parallel()
	for start, want := range map[string][]string{"": nil, "\nfunc init() { println() }\n": everyShopTest} {
		for _, linked := range [][]string{shopLinked, nil} {
			old, updated := shopTree(), shopTree()
			updated["libs/kit/kit.go"] = "package kit\n\nconst K = 1\n" + start
			updated["e2e/shop/shop_test.go"] = gaining(t, shopTest, `_ "`+kit+`"`)
			updated["e2e/shop/more_test.go"] = "package shop\n\nimport _ \"" + kit + "\"\n"
			got, reasons, _ := shopPicks(t, shopInput(t, linked, old, updated))
			if linked == nil {
				// The map does not say what the binary links.
				want = everyShopTest
			}
			if !slices.Equal(got, want) {
				t.Errorf("libs/kit with %q, a binary that links %q: picked %q (%q), want %q", start, linked, got, reasons, want)
			}
			if part := "the import of " + kit + " came, and the file's package did not have it: what it runs at start is new to every test"; want != nil && !strings.Contains(reasons["TestOne"], part) {
				t.Errorf("the reason of TestOne = %q, want one that holds %q", reasons["TestOne"], part)
			}
		}
	}
}

// The map says what a test binary linked at its own commit. The change comes to
// the binary of its base, which a landing since may have made another one: the
// import of a test file is held against what that is known to link, and to wait
// for.
func TestATestFilesNewImportIsHeldAgainstTheBinaryOfTheChangesBase(t *testing.T) {
	t.Parallel()
	const (
		own, more = "e2e/shop/shop.go", "e2e/shop/more_test.go"
		// These two are of the external test package.
		out, outMore = "e2e/shop/out_test.go", "e2e/shop/out_more_test.go"
		acts         = "package kit\n\nconst K = 1\n\nfunc init() { println() }\n"
		quiet        = "package kit\n\nconst K = 1\n"
		since        = "the map does not say what the test binary of e2e/shop links since a landing after the map's commit changed the import of "
	)
	with := func(text string, paths ...string) string {
		for _, p := range paths {
			clause, rest, _ := strings.Cut(text, "\n")
			text = clause + "\n\nimport _ \"" + p + "\"\n" + rest
		}
		return text
	}
	shop := shopTree()[own]
	type files = map[string]string
	cases := []struct {
		name string
		// kit is the text of libs/kit; mapped are the files the map's commit
		// has beside shopTree's, landed those a landing wrote since ("" for
		// one it removed), and test the test file the change makes import it.
		kit            string
		mapped, landed files
		test           string
		// links are what the binary linked beside shopLinked at the map's
		// commit; why is what the reason of every test says, "" where none is
		// picked.
		links []string
		why   string
	}{
		{"a landing took it from the binary", acts, files{own: with(shop, kit)}, files{own: shop}, more, []string{kit}, since + kit + " in " + own},
		{"a landing took it from a package below", acts, files{"libs/low/low.go": with("package low\n", kit), own: with(shop, mp+"libs/low")}, files{"libs/low/low.go": "package low\n"}, more, []string{kit, mp + "libs/low"}, since + kit + " in libs/low/low.go"},
		{"a landing removed the file that imported it", acts, files{"e2e/shop/kit.go": with("package shop\n", kit)}, files{"e2e/shop/kit.go": ""}, more, []string{kit}, since + kit + " in e2e/shop/kit.go"},
		{"a landing left it to the external test package", acts, files{own: with(shop, kit), out: with("package shop_test\n", kit)}, files{own: shop}, more, []string{kit, mp + "e2e/shop_test"}, since + kit + " in " + own},
		{"a landing took it from one of two files", acts, files{own: with(shop, kit), "e2e/shop/kit.go": with("package shop\n", kit)}, files{own: shop}, more, []string{kit}, ""},
		{"a landing gave it to a package below", acts, files{out: with("package shop_test\n", kit)}, files{"libs/store/store.go": with(shopTree()["libs/store/store.go"], kit)}, more, []string{kit, mp + "e2e/shop_test"}, ""},
		{"a landing brought another package", quiet, files{out: "package shop_test\n"}, files{out: with("package shop_test\n", mp+"libs/late")}, more, []string{mp + "e2e/shop_test"}, since + mp + "libs/late in " + out},
		{"a landing brought another package to the file the change edits", quiet, files{more: "package shop\n"}, files{more: with("package shop\n", mp+"libs/late")}, more, nil, since + mp + "libs/late in " + more},
		{"a landing edited the file that the change edits", acts, files{more: "package shop\n"}, files{more: with("package shop\n", "os")}, more, nil, "libs/kit/kit.go has an init function"},
		{"a landing changed the versions of modules", quiet, files{"libs/go.mod": "module example.com/repo/libs\n"}, files{"libs/go.mod": "module example.com/repo/libs\n\ngo 1.27\n"}, more, nil, "since a landing after the map's commit changed libs/go.mod"},
		{"a landing had a file import what the binary links", quiet, nil, files{own: with(shop, "regexp", mp+"libs/store")}, more, nil, ""},
		{"a landing took an import that the package still waits for", quiet, files{own: with(shop, "os")}, files{own: shop}, more, nil, ""},
		{"a landing changed what other binaries link", quiet, files{"libs/far/far.go": with("package far\n", mp+"libs/store")}, files{"libs/far/far.go": with("package far\n", mp+"libs/late"), "libs/store/store_test.go": with("package store\n", mp+"libs/late")}, more, nil, ""},
		{"a landing brought the external test package", acts, files{own: with(shop, kit)}, files{out: "package shop_test\n"}, outMore, []string{kit}, "the packages may start in another order: e2e/shop_test is not known to have waited for it"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := shopTree()
			old["libs/kit/kit.go"], old["libs/late/late.go"] = c.kit, "package late\n\nfunc init() { println() }\n"
			maps.Copy(old, c.mapped)
			base := maps.Clone(old)
			maps.Copy(base, c.landed)
			maps.DeleteFunc(base, func(_, text string) bool { return text == "" })
			updated := maps.Clone(base)
			text := cmp.Or(base[c.test], "package shop\n")
			if c.test == outMore {
				text = "package shop_test\n"
			}
			updated[c.test] = with(text, kit)
			linked := append(slices.Clone(shopLinked), c.links...)
			in := shopInput(t, linked, base, updated)
			in.Since, in.Source = shopInput(t, linked, old, base).Changes, source{old: old, updated: updated}
			// A source that does not read the base picks no fewer tests.
			blind, _, _ := shopPicks(t, in)
			in.Source = baseSource{source: source{old: old, updated: updated}, base: base}
			got, reasons, _ := shopPicks(t, in)
			if len(blind) < len(got) {
				t.Errorf("without the base: picked %q, want no fewer than %q", blind, got)
			}
			if c.why == "" {
				if len(got) > 0 {
					t.Errorf("picked %q (%q), want none", got, reasons)
				}
				return
			}
			if !slices.Equal(got, everyShopTest) || !strings.Contains(reasons["TestOne"], c.why) {
				t.Errorf("picked %q (%q), want every test of e2e/shop for a reason that holds %q", got, reasons["TestOne"], c.why)
			}
		})
	}
}

// A landing may have changed a go.mod or go.sum that no package of the test
// binary is built with, such as that of a module that pins a tool: what the map
// says of the binary still holds. It may not hold any more where the workspace
// is built with that module, at the map's commit or in the tree under test, for
// go.work uses it or a replace names its directory; nor where the tool may have
// generated code that the binary links, or came with the landing.
func TestALandedModuleFileCountsOnlyWhereItMayDecideWhatTheTestBinaryLinks(t *testing.T) {
	t.Parallel()
	type files = map[string]string
	const (
		pin    = "tools/pins/lint/go.mod"
		module = "module example.com/m\n\ngo 1.27\n"
		other  = module + "\nrequire example.com/driver v1.1.0\n"
		work   = "go 1.27\n\nuse (\n\t./e2e\n\t./libs\n\t./tools\n)\n"
		byPin  = "\nreplace example.com/lint => "
		gen    = "libs/api/gen/v1"
		view   = "libs/view/view_gen.go"
		byTest = "e2e/shop/view_test.go"
		brings = "package shop\n\nimport _ \"" + mp + "libs/view\"\n"
	)
	// alone is a repository without a workspace file.
	alone := func(root string) files { return files{"go.work": "", "e2e/go.mod": root} }
	generates := func(rules ...testimpact.Rule) func(*testimpact.Config) {
		return func(cfg *testimpact.Config) { cfg.Generated.Dirs, cfg.FullRun = []string{"gen"}, rules }
	}
	once, always := testimpact.Rule{Pattern: "tools/pins/lint/", Why: "the linter", Once: true}, testimpact.Rule{Pattern: "tools/pins/", Why: "the pinned tools"}
	cases := []struct {
		name string
		// mapped are the files of the map's commit beside those of the
		// workspace, landed those a landing wrote since and changed those the
		// change writes beside the import, "" for one that is not there. module
		// is the one under test, by default e2e.
		mapped, landed, changed files
		module                  string
		config                  func(*testimpact.Config)
		// links is a package the binary links beside shopLinked, and generated
		// a file of a function the map knows that is not in the repository.
		links, generated string
		// counts is the landed file for which every test of the package runs,
		// "" where none does.
		counts string
	}{
		{name: "the pin of a tool", landed: files{pin: other}},
		{name: "the sums of a tool", landed: files{"tools/pins/lint/go.sum": "example.com/lint v1.1.0 h1:abc=\n"}},
		{name: "a new tool, which may generate code that no map knows", landed: files{"tools/pins/fmt/go.mod": module}, counts: "tools/pins/fmt/go.mod"},
		{name: "a new tool of a rule marked once", config: generates(testimpact.Rule{Pattern: "tools/pins/", Why: "the pinned tools", Once: true}), landed: files{"tools/pins/fmt/go.mod": module}},
		{name: "a tool that is gone", landed: files{pin: ""}},
		{name: "a file of a module that is no module file", landed: files{"libs/readme.md": "libs"}},

		{name: "a module of the workspace", landed: files{"libs/go.mod": other}, counts: "libs/go.mod"},
		{name: "the sums of a module of the workspace", landed: files{"libs/go.sum": "example.com/driver v1.1.0 h1:abc=\n"}, counts: "libs/go.sum"},
		{name: "a module of the workspace that lies in another", mapped: files{"go.work": work + "\nuse ./tools/pins/lint\n"}, landed: files{pin: other}, counts: pin},
		{name: "the workspace file", landed: files{"go.work": work + "\ntoolchain go1.27.3\n"}, counts: "go.work"},
		{name: "the workspace's sums", landed: files{"go.work.sum": "example.com/driver v1.1.0 h1:abc=\n"}, counts: "go.work.sum"},

		// go.work names the tool's module since the landing, or no longer does.
		{name: "a landing took a module into the workspace", landed: files{"go.work": work + "\nuse ./tools/pins/lint\n", pin: other}, counts: "go.work"},
		{name: "a landing took a module from the workspace", mapped: files{"go.work": work + "\nuse ./tools/pins/lint\n"}, landed: files{"go.work": work, pin: other}, counts: "go.work"},
		{name: "the change takes a module into the workspace", landed: files{pin: other}, changed: files{"go.work": work + "\nuse ./tools/pins/lint\n"}, counts: pin},
		{name: "the change takes a module from the workspace", mapped: files{"go.work": work + "\nuse ./tools/pins/lint\n"}, landed: files{pin: other}, changed: files{"go.work": work}, counts: pin},

		// A replace takes the tool's module into the workspace.
		{name: "a replace of the workspace file", mapped: files{"go.work": work + byPin + "./tools/pins/lint\n"}, landed: files{pin: other}, counts: pin},
		{name: "a replace of a module of the workspace", mapped: files{"libs/go.mod": module + byPin + "../tools/pins/lint\n"}, landed: files{pin: other}, counts: pin},
		{name: "a replace that the change makes", landed: files{pin: other}, changed: files{"libs/go.mod": module + byPin + "../tools/pins/lint\n"}, counts: pin},
		{name: "a replace that the change takes away", mapped: files{"libs/go.mod": module + byPin + "../tools/pins/lint\n"}, landed: files{pin: other}, changed: files{"libs/go.mod": module}, counts: pin},
		{name: "a replace by another directory", mapped: files{"tools/pins/fmt/go.mod": module, "libs/go.mod": module + byPin + "../tools/pins/fmt\n"}, landed: files{pin: other}},
		{name: "a replace by an absolute path", mapped: files{"libs/go.mod": module + byPin + "/src/repo/tools/pins/lint\n"}, landed: files{pin: other}, counts: pin},

		// A pass with GOWORK=off builds a module with its own go.mod.
		{name: "the module of a pass without the workspace", config: func(cfg *testimpact.Config) {
			cfg.Variants = []testimpact.Variant{{Name: "alone", Env: []string{"GOWORK"}}}
		}, mapped: files{"e2e/go.mod": module + byPin + "../tools/pins/lint\n"}, landed: files{pin: other}, counts: pin},

		{name: "no workspace file, the module under test", mapped: alone(module), landed: files{"e2e/go.mod": other}, counts: "e2e/go.mod"},
		{name: "no workspace file, a module that is built alone", mapped: alone(module), landed: files{"libs/go.mod": other, pin: other}},
		{name: "no workspace file, a replace that the change gives the module under test", mapped: alone(module), landed: files{pin: other}, changed: files{"e2e/go.mod": module + byPin + "../tools/pins/lint\n"}, counts: pin},
		{name: "no workspace file, a replace that the change takes from the module under test", mapped: alone(module + byPin + "../tools/pins/lint\n"), landed: files{pin: other}, changed: files{"e2e/go.mod": module}, counts: pin},
		{name: "no workspace file, a replace of the module under test", mapped: alone(module + byPin + "../tools/pins/lint\n"), landed: files{pin: other}, counts: pin},
		{name: "a module under test that the workspace file does not name", module: "e2e/shop", mapped: files{"e2e/shop/go.mod": module}, landed: files{"e2e/shop/go.mod": other}, counts: "e2e/shop/go.mod"},
		{name: "a workspace file that does not parse", mapped: files{"go.work": "use (\n"}, landed: files{pin: other}, counts: pin},

		// The tool may be what generates code the binary links.
		{name: "a tool, and generated code", config: generates(), links: gen, landed: files{pin: other}, counts: pin},
		{name: "a tool, and generated code the binary does not link", config: generates(), landed: files{pin: other}},
		{name: "a tool of a rule marked once, and generated code", config: generates(once), links: gen, landed: files{pin: other}},
		{name: "a tool of a second rule that is not, and generated code", config: generates(once, always), links: gen, landed: files{pin: other}, counts: pin},
		{name: "a module of the workspace of a rule marked once", config: generates(testimpact.Rule{Pattern: "libs/", Why: "the libraries", Once: true}), landed: files{"libs/go.mod": other}, counts: "libs/go.mod"},
		{name: "a tool, and a generated file beside others", links: "libs/view", generated: view, landed: files{pin: other}, counts: pin},
		{name: "a tool, and a generated file the repository holds", links: "libs/view", generated: view, mapped: files{view: "package view\n\nfunc View() {}\n", byTest: brings}, landed: files{pin: other}},
		// A file without a function is in no map: the binary links more than the
		// files of the repository bring.
		{name: "a tool, and a package that no file of the repository brings", links: "libs/view", mapped: files{"libs/view/view.go": "package view\n"}, landed: files{pin: other}, counts: pin},
		{name: "a tool, and a package that a file of another build brings", links: "libs/view", mapped: files{"libs/view/view.go": "package view\n", byTest: "//go:build viaproxy\n\n" + brings}, landed: files{pin: other}, counts: pin},
		{name: "a tool, and a package that a file of the tests' build brings", config: func(cfg *testimpact.Config) {
			cfg.Build.Tags = []string{"viaproxy"}
		}, links: "libs/view", mapped: files{"libs/view/view.go": "package view\n", byTest: "//go:build viaproxy\n\n" + brings}, landed: files{pin: other}},
		{name: "a tool, and a package of which the repository holds no file", links: "libs/view", mapped: files{byTest: brings}, landed: files{pin: other}, counts: pin},
		{name: "a tool, and an external test package", links: "e2e/shop_test", mapped: files{"e2e/shop/out_test.go": "package shop_test\n\nimport _ \"" + mp + "e2e/shop\"\n"}, landed: files{pin: other}},
		{name: "a tool, and a generated file the binary does not link", generated: view, landed: files{pin: other}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			// tree is a tree with the files given over it.
			tree := func(under, over files) files {
				under = maps.Clone(under)
				maps.Copy(under, over)
				maps.DeleteFunc(under, func(_, text string) bool { return text == "" })
				return under
			}
			old := shopTree()
			maps.Copy(old, files{"go.work": work, "e2e/go.mod": module, "libs/go.mod": module, "tools/go.mod": module, pin: module, "libs/kit/kit.go": "package kit\n\nconst K = 1\n"})
			old = tree(old, c.mapped)
			base := tree(old, c.landed)
			updated := tree(base, c.changed)
			updated["e2e/shop/more_test.go"] = "package shop\n\nimport _ \"" + kit + "\"\n"
			linked := slices.Clone(shopLinked)
			if c.links != "" {
				linked = append(linked, mp+c.links)
			}
			in := shopInput(t, linked, base, updated)
			// Another binary links all that a tool may have generated.
			in.Map.SetLinked(map[string][]string{"e2e/shop": linked, "e2e/bare": append(slices.Clone(bareLinked), mp+gen, mp+path.Dir(view))})
			in.Since, in.Source = shopInput(t, linked, old, base).Changes, baseSource{source: source{old: old, updated: updated}, base: base}
			// No version of the workspace moved with the change.
			in.BuildList = &testimpact.BuildList{}
			in.Map.Module = cmp.Or(c.module, in.Map.Module)
			if c.generated != "" {
				in.Map.Funcs = append(in.Map.Funcs, c.generated+"#View")
			}
			if c.config != nil {
				c.config(in.Config)
			}
			plan := besideNew(t, in)
			got, reasons := picked(plan)
			if full := c.changed["go.work"] != ""; full {
				// The change runs every test for the workspace file: what the
				// other rules pick is beside that.
				if plan.Mode != testimpact.ModeFull || len(plan.Full) != 1 || !strings.HasPrefix(plan.Full[0], "go.work changed: ") {
					t.Fatalf("the plan is %s (%q), want every test for go.work", plan.Mode, plan.Full)
				}
				got, reasons = nil, nil
				for _, test := range plan.Instead.Picks {
					if name, ok := strings.CutPrefix(test, "e2e/shop "); ok {
						got = append(got, name)
					}
				}
			} else if plan.Mode == testimpact.ModeFull {
				t.Fatalf("the plan runs every test: %q", plan.Full)
			}
			slices.Sort(got)
			if c.counts == "" {
				if len(got) > 0 {
					t.Errorf("picked %q (%q), want none", got, reasons)
				}
				return
			}
			why := "the map does not say what the test binary of e2e/shop links since a landing after the map's commit changed " + c.counts + ")"
			if !slices.Equal(got, everyShopTest) || reasons != nil && !strings.Contains(reasons["TestOne"], why) {
				t.Errorf("picked %q (%q), want every test of e2e/shop for a reason that holds %q", got, reasons["TestOne"], why)
			}
		})
	}
}

// The answer is each package's own: where two gain the import in one change, a
// tool's pin that landed counts for the one whose binary links generated code,
// and not for the other. e2e/bare holds test files alone.
func TestALandedPinCountsForThePackageThatLinksGeneratedCodeAlone(t *testing.T) {
	t.Parallel()
	const pin, gen = "tools/pins/lint/go.mod", mp + "libs/api/gen/v1"
	const module, more = "module example.com/m\n\ngo 1.27\n", "import _ \"" + kit + "\"\n"
	for pkg, want := range map[string][]string{"e2e/bare": {"TestBare"}, "e2e/shop": everyShopTest} {
		t.Run(pkg, func(t *testing.T) {
			t.Parallel()
			old := shopTree()
			maps.Copy(old, map[string]string{
				"go.work": "go 1.27\n\nuse (\n\t./e2e\n\t./libs\n)\n", "e2e/go.mod": module, "libs/go.mod": module, pin: module,
				"libs/kit/kit.go": "package kit\n\nconst K = 1\n", "e2e/bare/bare_test.go": "package bare\n\nimport \"testing\"\n\nfunc TestBare(t *testing.T) {}\n",
			})
			base := maps.Clone(old)
			base[pin] = module + "\nrequire example.com/lint v1.1.0\n"
			updated := maps.Clone(base)
			updated["e2e/bare/more_test.go"], updated["e2e/shop/more_test.go"] = "package bare\n\n"+more, "package shop\n\n"+more
			in := shopInput(t, shopLinked, base, updated)
			in.Since, in.Source = shopInput(t, shopLinked, old, base).Changes, baseSource{source: source{old: old, updated: updated}, base: base}
			in.Config.Generated.Dirs = []string{"gen"}
			links := map[string][]string{"e2e/bare": bareLinked, "e2e/shop": shopLinked}
			links[pkg] = append(slices.Clone(links[pkg]), gen)
			in.Map.SetLinked(links)
			plan := besideNew(t, in)
			got := map[string][]string{}
			for _, pick := range plan.Picks {
				got[pick.Package] = append(got[pick.Package], pick.Name)
			}
			slices.Sort(got[pkg])
			if len(got) != 1 || !slices.Equal(got[pkg], want) {
				t.Errorf("%s: picked %q (%q), want %q of %s and no other", plan.Mode, got, plan.Full, want, pkg)
			}
		})
	}
}

// Code that did not change names another package where an import that came has
// the package clause of one that went, whatever the paths end in.
func TestAnImportThatTakesThePackageClauseOfAnotherReachesThePackage(t *testing.T) {
	t.Parallel()
	const alpha, beta = mp + "libs/alpha", mp + "libs/beta"
	words := func(clause string) string { return "package " + clause + "\n\nfunc Word() string { return \"w\" }\n" }
	names := func(path string) string {
		return edit(t, gaining(t, shopTest, `"`+path+`"`), "func TestFive(t *testing.T) {}", "func TestFive(t *testing.T) { _ = words.Word() }")
	}
	for name, c := range map[string]struct {
		came map[string]string
		gone bool
		want []string
	}{
		"the same clause":                          {map[string]string{"libs/beta/b.go": words("words")}, false, everyShopTest},
		"another clause":                           {map[string]string{"libs/beta/b.go": words("beta")}, false, nil},
		"files that do not agree on the clause":    {map[string]string{"libs/beta/b.go": words("words"), "libs/beta/gen.go": "//go:build ignore\n\npackage main\n"}, false, everyShopTest},
		"the package that went is gone altogether": {map[string]string{"libs/beta/b.go": words("words")}, true, everyShopTest},
	} {
		old := shopTree()
		old["libs/alpha/a.go"], old["e2e/shop/shop_test.go"] = words("words"), names(alpha)
		updated := maps.Clone(old)
		maps.Copy(updated, c.came)
		updated["e2e/shop/shop_test.go"] = names(beta)
		if c.gone {
			delete(updated, "libs/alpha/a.go")
		} else {
			old["e2e/shop/more_test.go"] = "package shop\n\nimport _ \"" + alpha + "\"\n"
			updated["e2e/shop/more_test.go"] = old["e2e/shop/more_test.go"]
		}
		got, reasons, _ := shopPicks(t, shopInput(t, append(slices.Clone(shopLinked), alpha), old, updated))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: picked %q (%q), want %q", name, got, reasons, c.want)
		}
		if part := "the import of " + beta + " came and that of " + alpha + " went, and the one may take the other's name"; c.want != nil && !c.gone && !strings.Contains(reasons["TestOne"], part) {
			t.Errorf("%s: the reason of TestOne = %q, want one that holds %q", name, reasons["TestOne"], part)
		}
	}
}

// Of a test file that a landing changed since the map's commit and the change
// edits too, the change answers for the import it took itself. One the landing
// took makes the records of the package's tests older than their code.
func TestAnImportThatWentFromATestFileALandingChangedTooIsOfTheOneThatTookIt(t *testing.T) {
	t.Parallel()
	const file = "e2e/shop/shop_test.go"
	with := usingKit(t)
	edited := func(text string) string {
		return edit(t, text, "f := &fake{}; _ = f", "f := &fake{}; _ = f.n")
	}
	cases := []struct {
		name string
		// old, base and updated are the file as the map's commit has it, as
		// the landing left it and as the change does; the change touches the
		// database too where migrates is set.
		old, base, updated string
		migrates           bool
		want               []string
	}{
		{"the landing took it", with, shopTest, edited(shopTest), false, []string{"TestFour"}},
		{"the change took it", with, edited(with), edited(shopTest), false, everyShopTest},
		{"the landing brought it and the change took it", shopTest, with, edited(shopTest), false, []string{"TestFour"}},
		{"the landing took it, and the change touches the database", with, shopTest, edited(shopTest), true, everyShopTest},
		{"the landing took it, and the change brought it back and touches the database", with, shopTest, edited(with), true, []string{"TestFive", "TestFour"}},
		{"the landing left it, and the change touches the database", with, edited(with), edited(edit(t, with, "= kit.K", "= kit.K + 1")), true, []string{"TestFive", "TestFour"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var trees [3]map[string]string
			for i, text := range []string{c.old, c.base, c.updated} {
				trees[i] = shopTree()
				trees[i]["libs/kit/kit.go"] = "package kit\n\nconst K = 1\n\nfunc init() { println() }\n"
				trees[i][file] = text
			}
			if c.migrates {
				trees[2][olderProbe] = "ALTER TABLE team ADD COLUMN note text;\n"
			}
			in := shopInput(t, append(slices.Clone(shopLinked), kit), trees[0], trees[2])
			in.Source = baseSource{source{old: trees[0], updated: trees[2]}, trees[1]}
			in.Changes, in.Since = differing(trees[1], trees[2], trees[0]), differing(trees[0], trees[1], trees[0])
			cfg, err := config.Load(exampleConfigFile)
			if err != nil {
				t.Fatalf("read the config %s: %v", exampleConfigFile, err)
			}
			in.Config = &cfg
			if got, reasons, _ := shopPicks(t, in); !slices.Equal(got, c.want) {
				t.Errorf("picked %q (%q), want %q", got, reasons, c.want)
			}
		})
	}
}

// A landing whose test file gained an import that runs nothing at start
// leaves the records of the package's other tests as they are; one that
// runs something makes them all older than their code.
func TestALandedImportOfATestFileMakesRecordsOlderOnlyWhereItRunsAtStart(t *testing.T) {
	t.Parallel()
	for start, want := range map[string][]string{"": {"TestFive"}, "\nfunc init() { println() }\n": everyShopTest} {
		old, updated := shopTree(), shopTree()
		updated["e2e/shop/shop_test.go"] = usingKit(t)
		updated["libs/kit/kit.go"] = "package kit\n\nconst K = 1\n" + start
		in := shopInput(t, shopLinked, old, updated)
		in.Since = in.Changes
		updated[olderProbe] = "ALTER TABLE team ADD COLUMN note text;\n"
		// What the package waited for is asked of the change's base too,
		// which has the landed import.
		updated["e2e/shop/more_test.go"] = "package shop\n\nimport _ \"os\"\n"
		in.Changes = []testimpact.Change{{Path: olderProbe, Status: 'A'}, {Path: "e2e/shop/more_test.go", Status: 'A'}}
		cfg, err := config.Load(exampleConfigFile)
		if err != nil {
			t.Fatalf("read the config %s: %v", exampleConfigFile, err)
		}
		in.Config = &cfg
		if got, reasons, _ := shopPicks(t, in); !slices.Equal(got, want) {
			t.Errorf("libs/kit with %q: picked %q (%q), want %q", start, got, reasons, want)
		}
	}
}
