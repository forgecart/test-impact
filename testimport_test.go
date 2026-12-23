// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"maps"
	"math/rand/v2"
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

// shopPicks plans in and returns the tests of e2e/shop it picks, with the
// first reason of each, and the plan.
func shopPicks(t *testing.T, in testimpact.Input) ([]string, map[string]string, testimpact.Plan) {
	t.Helper()
	plan := selectPlan(t, in)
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
				"libs/kit/kit.go":   "package kit\n\nimport \"example.com/repo/libs/money\"\n\nconst K = money.Cents\n",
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
					"(no init function, no initialiser that is not pure, no link directive, no cgo, no file but Go), and no package starts in another order: no test of e2e/shop is picked for it"}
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
	updated["e2e/shop/shop_test.go"] = usingKit(t)
	updated["libs/kit/kit.go"] = "package kit\n\nimport \"example.com/repo/libs/words\"\n\nconst K = words.W\n"
	updated["libs/words/words.go"] = "package words\n\nimport \"regexp\"\n\nconst W = 1\n\nvar word = regexp.MustCompile(\"[a-z]+\")\n"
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
	if notes := importNotes(plan); len(notes) != 1 || !strings.HasPrefix(notes[0], imports+": what that links anew (libs/kit, libs/words) only makes values") || !strings.HasSuffix(notes[0], ": the cheapest test of e2e/shop is picked for it, for an initialiser may still fail") {
		t.Errorf("notes = %q, want one that says why the cheapest test runs", notes)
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
	cases := []struct {
		name string
		in   testimpact.Input
		why  string
	}{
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
// import.
func TestAPackageThatOnePassAloneMayLinkIsNewToTheOthers(t *testing.T) {
	t.Parallel()
	const driver = "example.org/driver"
	proxy := []testimpact.Variant{{Name: "proxy", Tags: []string{"viaproxy"}, Env: []string{"SHOP_PROXY_URL"}}}
	file := func(constraint, clause, path string) string {
		return "//go:build " + constraint + "\n\npackage " + clause + "\n\nimport _ \"" + path + "\"\n"
	}
	cases := []struct {
		name string
		// both are the files of both trees beside shopTree's.
		both     map[string]string
		variants []testimpact.Variant
		// from is the file the reason names; "" where the import is quiet.
		from string
	}{
		{"a test file of a variant's build", map[string]string{"e2e/shop/proxy_test.go": file("viaproxy", "shop", driver)}, proxy, "e2e/shop/proxy_test.go"},
		{"a test file every build but the variant's holds", map[string]string{"e2e/shop/direct_test.go": file("!viaproxy", "shop", driver)}, proxy, "e2e/shop/direct_test.go"},
		{"a file of a package the binary links", map[string]string{"libs/store/proxy.go": file("viaproxy && linux", "store", driver)}, proxy, "libs/store/proxy.go"},
		{"no file that the passes hold unlike", nil, proxy, ""},
		{"a file of a variant's build whose imports every pass has", map[string]string{"e2e/shop/proxy_test.go": file("viaproxy", "shop", mp+"libs/store")}, proxy, ""},
		{"a file of a build that is no pass", map[string]string{"e2e/shop/old_test.go": file("legacy", "shop", driver)}, proxy, ""},
		{"no variant", map[string]string{"e2e/shop/proxy_test.go": file("viaproxy", "shop", driver)}, nil, ""},
		{"a variant of environment variables alone", map[string]string{"e2e/shop/proxy_test.go": file("viaproxy", "shop", driver)}, []testimpact.Variant{{Name: "proxy", Env: []string{"SHOP_PROXY_URL"}}}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := shopTree(), shopTree()
			maps.Copy(old, c.both)
			maps.Copy(updated, c.both)
			updated["e2e/shop/shop_test.go"] = gaining(t, shopTest, `_ "`+driver+`"`)
			in := shopInput(t, append(slices.Clone(shopLinked), driver), old, updated)
			in.Config.Variants = c.variants
			var want []string
			if c.from != "" {
				want = everyShopTest
			}
			got, reasons, _ := shopPicks(t, in)
			if !slices.Equal(got, want) {
				t.Fatalf("picked %q (%q), want %q", got, reasons, want)
			}
			why := "what it runs at start is new to every test (the map joins what the test binary of e2e/shop links in every pass of the tests, and " + c.from + ", which not every pass builds, imports " + driver + ", which no file of every build is seen to bring)"
			if c.from != "" && !strings.HasSuffix(reasons["TestOne"], why) {
				t.Errorf("the reason of TestOne = %q, want it to end with %q", reasons["TestOne"], why)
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
	const shop, app = mp + "e2e/shop", mp + "libs/app"
	// Every tree holds libs/app, which the package under test imports.
	tree := func() map[string]string {
		files := shopTree()
		files["libs/app/app.go"] = "package app\n\nfunc init() { println() }\n"
		files["e2e/shop/app.go"] = "package shop\n\nimport _ \"" + app + "\"\n"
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

// Whatever a test binary is made of, a test file's new import that the plan
// lets pass leaves every package that runs something where it started. The
// plan is held against the linker's own schedule, over binaries made at
// random: of those whose schedule the import changes it lets none pass, and
// of those it does not change a good part.
func TestAQuietImportOfATestFileLeavesTheLinkersScheduleAsItWas(t *testing.T) {
	t.Parallel()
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
		before := g.order()

		// The new import, and what it links anew.
		var anew []string
		after := linkGraph{maps.Clone(g.imports), g.starts}
		// may be imported by a new package: of what the binary links, all
		// that does not wait for the test file's own package.
		may := slices.Concat(below, foreign, std)
		if external {
			may = append(may, above...)
		}
		may = slices.DeleteFunc(may, func(p string) bool { return !linked[p] })
		for _, dir := range []string{"libs/q", "apps/q", "libs/kit"} {
			if dir == "libs/kit" || chance(30) {
				after.imports[mp+dir] = slices.Concat(some(anew, 60), some(may, 20))
				anew = append(anew, mp+dir)
			}
		}
		importer, file := shop, "e2e/shop/in_test.go"
		if external {
			importer, file = outside, "e2e/shop/out_test.go"
		}
		after.imports[importer] = append(slices.Clone(after.imports[importer]), kit)
		if external && !hasOutside {
			after.imports[importer] = []string{"testing", kit}
			after.imports["main"] = append(slices.Clone(after.imports["main"]), outside)
		}
		updated := maps.Clone(old)
		for _, p := range anew {
			updated[strings.TrimPrefix(p, mp)+"/p.go"] = after.file("p", p)
		}
		if external {
			updated[file] = after.file("shop_test", outside)
		} else {
			updated[file] = linkGraph{map[string][]string{shop: append(slices.Clone(inside), kit)}, nil}.file("shop", shop)
		}

		now := after.order()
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
		in := shopInput(t, slices.Sorted(maps.Keys(linked)), old, updated)
		in.Map.SetLinked(map[string][]string{"e2e/shop": slices.Sorted(maps.Keys(linked)), "e2e/bare": slices.Sorted(maps.Keys(g.links("testing", "testing/internal/testdeps", "os")))})
		got, reasons, plan := shopPicks(t, in)
		switch {
		case len(got) == 0 && !slices.Equal(before, now):
			t.Fatalf("seed %d: the import is let pass, and the packages start in another order: %q before, %q after (%q)", seed, before, now, plan.Notes)
		case len(got) == 0:
			quiet++
		case !strings.Contains(reasons["TestOne"], "the packages may start in another order"):
			t.Fatalf("seed %d: picked %q for %q, want no other reason than the order", seed, got, reasons["TestOne"])
		}
	}
	if quiet < enough/3 {
		t.Errorf("the plan lets %d of %d imports pass that change no schedule, want a third", quiet, kept)
	}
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
			if part := "the import of " + kit + " came to several files of the package at once, none of which had it: what it runs at start is new to every test"; want != nil && !strings.Contains(reasons["TestOne"], part) {
				t.Errorf("the reason of TestOne = %q, want one that holds %q", reasons["TestOne"], part)
			}
		}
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
		in.Changes = []testimpact.Change{{Path: olderProbe, Status: 'A'}}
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
