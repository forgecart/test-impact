// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// The cases of this file are files a package embeds into an unexported
// variable that few of its functions read: a changed file reaches the tests
// that executed a reader, and every test that executed the package where
// the readers cannot be told.

// catalogMap: five recorded tests of libs/app, a package that imports
// libs/catalog, which embeds its data directory.
//
//	TestLoad      executed Load, which reads the embedded files, and Helper
//	TestDescribe  executed Describe, which calls Load
//	TestHelperA   executed only Helper
//	TestHelperB   executed only Helper
//	TestOther     executed nothing of libs/catalog
func catalogMap(funcs map[string][]string) *testimpact.Map {
	rec := func(name string, keys ...string) testimpact.Recorded {
		if more, ok := funcs[name]; ok {
			keys = more
		}
		return testimpact.Recorded{Test: testimpact.Test{Package: "libs/app", Name: name, Passed: true, Millis: 100}, Funcs: keys}
	}
	return testimpact.Build("c0", "libs", nil, []testimpact.Recorded{
		rec("TestLoad", "libs/catalog/catalog.go#Load", "libs/catalog/catalog.go#Helper"),
		rec("TestDescribe", "libs/catalog/describe.go#Describe", "libs/catalog/catalog.go#Load"),
		rec("TestHelperA", "libs/catalog/catalog.go#Helper"),
		rec("TestHelperB", "libs/catalog/catalog.go#Helper"),
		rec("TestOther", "libs/app/app.go#Run"),
	}, map[string]testimpact.Package{
		"libs/app":     {Imports: []string{"libs/catalog"}},
		"libs/catalog": {Embeds: []string{"libs/catalog/data/a.json", "libs/catalog/data/b.json"}, Patterns: []string{"data"}},
	})
}

// catalogTree is the package with the file catalog.go it is given.
func catalogTree(catalog string) map[string]string {
	return map[string]string{
		"libs/catalog/catalog.go":  catalog,
		"libs/catalog/describe.go": "package catalog\n\nfunc Describe() string { return string(Load(\"a.json\")) }\n",
		"libs/catalog/data/a.json": "{\"message\": \"one\"}\n",
		"libs/catalog/data/b.json": "{}\n",
		"libs/app/app.go":          "package app\n\nfunc Run() {}\n",
		"libs/app/app_test.go":     "package app\n\nfunc TestLoad(t *testing.T) {}\n",
	}
}

// catalogGo is the embedding file: catalogFiles, read only by Load, and
// Helper, which most tests execute. extra is added at its end.
func catalogGo(extra string) string {
	return "package catalog\n\nimport \"embed\"\n\n//go:embed data\nvar catalogFiles embed.FS\n\n" +
		"func Load(name string) []byte {\n\tb, _ := catalogFiles.ReadFile(\"data/\" + name)\n\treturn b\n}\n\n" +
		"func Helper() int { return 1 }\n" + extra
}

// everyCatalogTest are the tests that executed libs/catalog.
var everyCatalogTest = []string{"TestDescribe", "TestHelperA", "TestHelperB", "TestLoad"}

// selectCatalog selects over m for a change to libs/catalog/data/a.json in
// the tree, with since the files that changed after the map's commit.
func selectCatalog(t *testing.T, m *testimpact.Map, tree map[string]string, status byte, since ...testimpact.Change) ([]string, map[string]string) {
	t.Helper()
	old := map[string]string{}
	for file, body := range tree {
		old[file] = body
	}
	updated := map[string]string{}
	for file, body := range tree {
		updated[file] = body
	}
	change := testimpact.Change{Path: "libs/catalog/data/a.json", Status: status}
	updated[change.Path] = "{\"message\": \"two\"}\n"
	if status == 'A' {
		delete(old, change.Path)
	}
	plan := selectPlan(t, testimpact.Input{
		Config:  fixtureConfig(t),
		Map:     m,
		Tests:   map[string][]string{"libs/app": {"TestDescribe", "TestHelperA", "TestHelperB", "TestLoad", "TestOther"}},
		Source:  source{old: old, updated: updated},
		Changes: []testimpact.Change{change},
		Since:   since,
	})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	got, reasons := picked(plan)
	slices.Sort(got)
	return got, reasons
}

func TestAnEmbeddedFileReachesTheTestsThatExecutedAReaderOfItsVariable(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		catalog    string
		funcs      map[string][]string
		want       []string
		wantReason string // of the test named first in it, "<test>: <part of its reason>"
	}{
		{
			"the function that reads it, directly or through a caller",
			catalogGo(""), nil,
			[]string{"TestDescribe", "TestLoad"},
			"TestDescribe: executed libs/catalog/catalog.go Load, which can read catalogFiles of libs/catalog, whose //go:embed patterns take libs/catalog/data/a.json, which changed",
		},
		{
			"a function that reads a package-level variable that holds it",
			catalogGo("\nvar sources = []fs.FS{catalogFiles}\n\nfunc Count() int { return len(sources) }\n"),
			map[string][]string{"TestHelperA": {"libs/catalog/catalog.go#Helper", "libs/catalog/catalog.go#Count"}},
			[]string{"TestDescribe", "TestHelperA", "TestLoad"},
			"TestHelperA: executed libs/catalog/catalog.go Count, which can read catalogFiles",
		},
		{
			"a function literal of a package-level variable that reads it",
			catalogGo("\nvar read = func() int { _, err := catalogFiles.ReadDir(\".\"); return len(err.Error()) }\n"),
			map[string][]string{"TestHelperB": {"libs/catalog/catalog.go#Helper", "libs/catalog/catalog.go#(vars)"}},
			[]string{"TestDescribe", "TestHelperB", "TestLoad"},
			"TestHelperB: executed libs/catalog/catalog.go (vars), which can read catalogFiles",
		},
		{
			"a function that returns it, and one that hands it on",
			catalogGo("\nfunc files() embed.FS { return catalogFiles }\n\nfunc Walk() { walk(catalogFiles) }\n\nfunc walk(fsys embed.FS) {}\n"),
			map[string][]string{"TestHelperA": {"libs/catalog/catalog.go#files"}, "TestHelperB": {"libs/catalog/catalog.go#Walk", "libs/catalog/catalog.go#walk"}},
			[]string{"TestDescribe", "TestHelperA", "TestHelperB", "TestLoad"},
			"TestHelperA: executed libs/catalog/catalog.go files, which can read catalogFiles",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons := selectCatalog(t, catalogMap(c.funcs), catalogTree(c.catalog), 'M')
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q", got, c.want)
			}
			name, part, _ := strings.Cut(c.wantReason, ": ")
			if !strings.Contains(reasons[name], part) {
				t.Errorf("the reason of %s = %q, want it to hold %q", name, reasons[name], part)
			}
			if _, ok := reasons["TestOther"]; ok {
				t.Errorf("TestOther, which executed nothing of the package, was picked: %q", reasons["TestOther"])
			}
		})
	}
}

// Where the readers cannot be told, every test that executed the package
// runs, as before.
func TestAnEmbeddedFileWhoseReadersCannotBeToldReachesThePackage(t *testing.T) {
	t.Parallel()
	exported := strings.ReplaceAll(catalogGo(""), "catalogFiles", "CatalogFiles")
	testFile := catalogTree(catalogGo(""))
	testFile["libs/catalog/export_test.go"] = "package catalog\n\nvar Files = catalogFiles\n"
	testEmbed := catalogTree(catalogGo(""))
	testEmbed["libs/catalog/data_test.go"] = "package catalog\n\nimport \"embed\"\n\n//go:embed data/a.json\nvar golden embed.FS\n"
	cases := []struct {
		name   string
		tree   map[string]string
		status byte
		since  []testimpact.Change
		why    string // part of the reason, "" for the rule's reason as it always was
	}{
		{"an exported variable", catalogTree(exported), 'M', nil, "CatalogFiles is exported"},
		{
			"an exported variable that holds it",
			catalogTree(catalogGo("\nvar Sources = []*embed.FS{&catalogFiles}\n")), 'M', nil,
			"Sources of libs/catalog/catalog.go holds catalogFiles, and any package may read it",
		},
		{
			"its address handed on when the process starts",
			catalogTree(catalogGo("\nvar _ = register(&catalogFiles)\n\nfunc register(any) int { return 0 }\n")), 'M', nil,
			"a blank variable of libs/catalog/catalog.go is initialised from catalogFiles",
		},
		{
			"an initialiser that reads it when the process starts",
			catalogTree(catalogGo("\nvar parsed = parse(catalogFiles)\n\nfunc parse(embed.FS) int { return 0 }\n\nfunc Parsed() int { return parsed }\n")), 'M', nil,
			"the initialiser of parsed in libs/catalog/catalog.go reads catalogFiles when every process",
		},
		{
			"an init function",
			catalogTree(catalogGo("\nfunc init() { _, _ = catalogFiles.ReadFile(\"data/a.json\") }\n")), 'M', nil,
			"an init function of libs/catalog/catalog.go reads catalogFiles",
		},
		{
			"reflection on it",
			catalogTree(strings.Replace(catalogGo("\nfunc Inspect() any { return reflect.ValueOf(&catalogFiles).Interface() }\n"), "import \"embed\"", "import (\n\t\"embed\"\n\t\"reflect\"\n)", 1)), 'M', nil,
			"libs/catalog/catalog.go hands a variable the files are read from to reflect.ValueOf",
		},
		{
			"a //go:linkname directive",
			catalogTree(catalogGo("\n//go:linkname shared libs/catalog.catalogFiles\nvar shared embed.FS\n")), 'M', nil,
			"names catalogFiles in a //go:linkname directive",
		},
		{"a test file that names it", testFile, 'M', nil, "the test file libs/catalog/export_test.go names catalogFiles"},
		{"a test file's own //go:embed variable", testEmbed, 'M', nil, ""},
		{
			"a Go file of the package changed since the map's commit",
			catalogTree(catalogGo("")), 'M', []testimpact.Change{{Path: "libs/catalog/describe.go", Status: 'M'}},
			"libs/catalog/describe.go changed since the map's commit",
		},
		{"a file added", catalogTree(catalogGo("")), 'A', nil, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons := selectCatalog(t, catalogMap(nil), c.tree, c.status, c.since...)
			if !slices.Equal(got, everyCatalogTest) {
				t.Errorf("picked %q, want every test that executed the package, %q", got, everyCatalogTest)
			}
			reason := reasons["TestHelperA"]
			if !strings.HasPrefix(reason, "executed the package libs/catalog, ") {
				t.Errorf("the reason of TestHelperA = %q, want the package's", reason)
			}
			if c.why == "" && strings.Contains(reason, "every function of the package stands for it") {
				t.Errorf("the reason of TestHelperA = %q, want the rule's as it always was", reason)
			}
			if !strings.Contains(reason, c.why) {
				t.Errorf("the reason of TestHelperA = %q, want it to hold %q", reason, c.why)
			}
		})
	}
}

// A map that holds no function of the package: what stands for it are
// the functions of the packages that import it, as before.
func TestAnEmbeddedFileOfAPackageTheMapHoldsNoFunctionOfReachesItsImporters(t *testing.T) {
	t.Parallel()
	m := catalogMap(map[string][]string{
		"TestLoad": {"libs/app/app.go#Run"}, "TestDescribe": {"libs/app/app.go#Run"},
		"TestHelperA": {"libs/app/app.go#Run"}, "TestHelperB": {"libs/app/app.go#Run"},
	})
	got, reasons := selectCatalog(t, m, catalogTree(catalogGo("")), 'M')
	want := append(slices.Clone(everyCatalogTest), "TestOther")
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("picked %q, want every test that executed an importer, %q", got, want)
	}
	if why := "the map holds no function of the package"; !strings.Contains(reasons["TestLoad"], why) {
		t.Errorf("the reason of TestLoad = %q, want it to hold %q", reasons["TestLoad"], why)
	}
}

// A reader that a test executes in one run and not in another reaches every
// test that executed the package, as the rule sometimes does at its widest,
// and the tests that executed it alone at sometimes=function.
func TestAnEmbeddedFileWhoseReaderIsExecutedSometimesReachesThePackage(t *testing.T) {
	t.Parallel()
	m := catalogMap(nil)
	m.Sometimes = []int{slices.Index(m.Funcs, "libs/catalog/catalog.go#Load")}
	if m.Sometimes[0] < 0 {
		t.Fatal("the map holds no Load")
	}
	got, reasons := selectCatalog(t, m, catalogTree(catalogGo("")), 'M')
	if !slices.Equal(got, everyCatalogTest) {
		t.Errorf("picked %q, want every test that executed the package, %q", got, everyCatalogTest)
	}
	if why := "is one a test executes in one run and not in another"; !strings.Contains(reasons["TestHelperA"], why) {
		t.Errorf("the reason of TestHelperA = %q, want it to hold %q", reasons["TestHelperA"], why)
	}
	updated := catalogTree(catalogGo(""))
	updated["libs/catalog/data/a.json"] = "{\"message\": \"two\"}\n"
	plan := selectPlan(t, testimpact.Input{
		Config:  fixtureConfig(t),
		Map:     m,
		Tests:   map[string][]string{"libs/app": {"TestDescribe", "TestHelperA", "TestHelperB", "TestLoad", "TestOther"}},
		Source:  source{old: catalogTree(catalogGo("")), updated: updated},
		Changes: []testimpact.Change{{Path: "libs/catalog/data/a.json", Status: 'M'}},
		Levels:  testimpact.Levels{Sometimes: "function"},
	})
	narrow, _ := picked(plan)
	slices.Sort(narrow)
	if want := []string{"TestDescribe", "TestLoad"}; !slices.Equal(narrow, want) {
		t.Errorf("at sometimes=function picked %q, want %q", narrow, want)
	}
}

// kitMap: four recorded tests, two of libs/kit (one in the package, one in
// its external test package kit_test) and two of libs/app, which imports
// libs/kit. A test file of libs/kit embeds the package's Go files and its
// golden directory.
//
//	libs/kit TestInternal  executed Helper
//	libs/kit TestExternal  executed Helper
//	libs/app TestUses      executed Helper
//	libs/app TestOther     executed nothing of libs/kit
func kitMap() *testimpact.Map {
	rec := func(pkg, name string, keys ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: 100}, Funcs: keys}
	}
	return testimpact.Build("c0", "libs", nil, []testimpact.Recorded{
		rec("libs/kit", "TestInternal", "libs/kit/kit.go#Helper"),
		rec("libs/kit", "TestExternal", "libs/kit/kit.go#Helper"),
		rec("libs/app", "TestUses", "libs/kit/kit.go#Helper"),
		rec("libs/app", "TestOther", "libs/app/app.go#Run"),
	}, map[string]testimpact.Package{
		"libs/app": {Imports: []string{"libs/kit"}},
		"libs/kit": {
			Embeds:   []string{"libs/kit/golden/a.txt", "libs/kit/kit.go", "libs/kit/kit_internal_test.go", "libs/kit/kit_test.go", "libs/kit/sources_test.go"},
			Patterns: []string{"*.go", "golden"},
		},
	})
}

// kitTree is libs/kit and libs/app, with kit.go as given and the embedding
// test file sources_test.go in the package clause given (kit or kit_test).
func kitTree(kit, clause string) map[string]string {
	return map[string]string{
		"libs/kit/kit.go":               kit,
		"libs/kit/kit_internal_test.go": "package kit\n\nimport \"testing\"\n\nfunc TestInternal(t *testing.T) { Helper() }\n",
		"libs/kit/kit_test.go":          "package kit_test\n\nimport \"testing\"\n\nfunc TestExternal(t *testing.T) {}\n",
		"libs/kit/sources_test.go":      "package " + clause + "\n\nimport \"embed\"\n\n//go:embed *.go golden\nvar sources embed.FS\n",
		"libs/kit/golden/a.txt":         "one\n",
		"libs/app/app.go":               "package app\n\nfunc Run() {}\n",
		"libs/app/app_test.go":          "package app\n\nimport \"testing\"\n\nfunc TestUses(t *testing.T) {}\n\nfunc TestOther(t *testing.T) {}\n",
	}
}

const kitGo = "package kit\n\nfunc Helper() int { return 1 }\n\nfunc Other() int { return 2 }\n"

// selectKit selects over kitMap for the changes from old to updated, and
// returns the picks with every reason of each, one to a line.
func selectKit(t *testing.T, old, updated map[string]string, changes ...testimpact.Change) ([]string, map[string]string) {
	t.Helper()
	plan := selectPlan(t, testimpact.Input{
		Config: fixtureConfig(t),
		Map:    kitMap(),
		Tests: map[string][]string{
			"libs/kit": {"TestExternal", "TestInternal"},
			"libs/app": {"TestOther", "TestUses"},
		},
		Source:  source{old: old, updated: updated},
		Changes: changes,
	})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	var got []string
	reasons := map[string]string{}
	for _, pick := range plan.Picks {
		got = append(got, pick.Package+" "+pick.Name)
		var all []string
		for _, at := range pick.All {
			all = append(all, plan.PickReasons[at])
		}
		reasons[pick.Package+" "+pick.Name] = strings.Join(all, "\n")
	}
	slices.Sort(got)
	return got, reasons
}

// A file that only a test file's //go:embed directive takes reaches the
// tests of the package alone, those of its external test package among
// them: the go command builds both into the one test binary of the
// directory, and no other binary links the variable. A test of a package
// that imports it is not picked for having executed the package.
func TestAFileATestFileEmbedsReachesTheTestsOfItsPackageAlone(t *testing.T) {
	t.Parallel()
	kitTests := []string{"libs/kit TestExternal", "libs/kit TestInternal"}
	for _, clause := range []string{"kit", "kit_test"} {
		t.Run("package "+clause+", a file it embeds changed", func(t *testing.T) {
			t.Parallel()
			old := kitTree(kitGo, clause)
			updated := kitTree(kitGo, clause)
			updated["libs/kit/golden/a.txt"] = "two\n"
			got, reasons := selectKit(t, old, updated, testimpact.Change{Path: "libs/kit/golden/a.txt", Status: 'M'})
			if !slices.Equal(got, kitTests) {
				t.Errorf("picked %q, want the tests of libs/kit alone, %q", got, kitTests)
			}
			want := "a test of libs/kit, whose test binary alone links sources of libs/kit/sources_test.go, whose patterns take libs/kit/golden/a.txt, which changed"
			if reasons["libs/kit TestInternal"] != want {
				t.Errorf("the reasons of TestInternal = %q, want %q", reasons["libs/kit TestInternal"], want)
			}
		})
		t.Run("package "+clause+", a test file added", func(t *testing.T) {
			t.Parallel()
			old := kitTree(kitGo, clause)
			updated := kitTree(kitGo, clause)
			updated["libs/kit/more_internal_test.go"] = "package kit\n\nimport \"testing\"\n\nfunc TestMore(t *testing.T) {}\n"
			got, _ := selectKit(t, old, updated, testimpact.Change{Path: "libs/kit/more_internal_test.go", Status: 'A'})
			if slices.Contains(got, "libs/app TestUses") {
				t.Errorf("picked %q, want no test of libs/app", got)
			}
		})
		t.Run("package "+clause+", a Go file of the package changed", func(t *testing.T) {
			t.Parallel()
			old := kitTree(kitGo, clause)
			updated := kitTree(strings.Replace(kitGo, "return 2", "return 3", 1), clause)
			got, _ := selectKit(t, old, updated, testimpact.Change{Path: "libs/kit/kit.go", Status: 'M'})
			if !slices.Equal(got, kitTests) {
				t.Errorf("picked %q, want the tests of libs/kit alone, %q (none executed Other)", got, kitTests)
			}
		})
	}
}

// Where a directive of a Go file of the package that is no test file takes
// the file too, in the tree under test or as the map's commit had a file
// that changed, the rule stands as it always was: every test that executed
// the package.
func TestAFileTheEmbeddingPackageItselfTakesStillReachesItsImporters(t *testing.T) {
	t.Parallel()
	withGolden := "package kit\n\nimport \"embed\"\n\n//go:embed golden\nvar Golden embed.FS\n\nfunc Helper() int { return 1 }\n\nfunc Other() int { return 2 }\n"
	withoutGolden := "package kit\n\nimport \"embed\"\n\nvar Golden embed.FS\n\nfunc Helper() int { return 1 }\n\nfunc Other() int { return 2 }\n"
	cases := []struct {
		name     string
		old, new string
		changes  []testimpact.Change
	}{
		{"in the tree under test", withGolden, withGolden, nil},
		{"as the map's commit had it", withGolden, withoutGolden, []testimpact.Change{{Path: "libs/kit/kit.go", Status: 'M'}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old := kitTree(c.old, "kit")
			updated := kitTree(c.new, "kit")
			updated["libs/kit/golden/a.txt"] = "two\n"
			got, reasons := selectKit(t, old, updated, append(c.changes, testimpact.Change{Path: "libs/kit/golden/a.txt", Status: 'M'})...)
			if !slices.Contains(got, "libs/app TestUses") {
				t.Fatalf("picked %q, want TestUses of libs/app among them", got)
			}
			if why := "executed the package libs/kit, one of whose //go:embed patterns takes libs/kit/golden/a.txt"; !strings.Contains(reasons["libs/app TestUses"], why) {
				t.Errorf("the reasons of TestUses = %q, want one to hold %q", reasons["libs/app TestUses"], why)
			}
		})
	}
}
