// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"cmp"
	"fmt"
	"maps"
	"path"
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

// editsBetween are the files that differ between two trees, with the status
// git gives each.
func editsBetween(from, to map[string]string) []testimpact.Change {
	var out []testimpact.Change
	for file, body := range to {
		if before, had := from[file]; !had {
			out = append(out, testimpact.Change{Path: file, Status: 'A'})
		} else if before != body {
			out = append(out, testimpact.Change{Path: file, Status: 'M'})
		}
	}
	for file := range from {
		if _, has := to[file]; !has {
			out = append(out, testimpact.Change{Path: file, Status: 'D'})
		}
	}
	slices.SortFunc(out, func(a, b testimpact.Change) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// goFilesOf gives the versions of the Go files of libs/catalog at three
// commits, where they are not catalogTree's: the map's, the base of the
// change, nil where nothing landed between the two, and the tree under test.
type goFilesOf struct{ mapped, base, updated map[string]string }

// selectBeside selects over catalogMap for a change to
// libs/catalog/data/a.json in a tree whose Go files are files. It returns
// the tests picked, and why the readers of the embedded file could not be
// told, "" where they were.
func selectBeside(t *testing.T, files goFilesOf) (got []string, why string) {
	t.Helper()
	tree := func(edits map[string]string) map[string]string {
		out := catalogTree(catalogGo(""))
		for file, body := range edits {
			if body == "" {
				delete(out, file)
				continue
			}
			out[file] = body
		}
		return out
	}
	mapped, base, updated := tree(files.mapped), tree(files.base), tree(files.updated)
	if files.base == nil {
		base = mapped
	}
	updated["libs/catalog/data/a.json"] = "{\"message\": \"two\"}\n"
	plan := selectPlan(t, testimpact.Input{
		Config:  fixtureConfig(t),
		Map:     catalogMap(nil),
		Tests:   map[string][]string{"libs/app": {"TestDescribe", "TestHelperA", "TestHelperB", "TestLoad", "TestOther"}},
		Source:  baseSource{source: source{old: mapped, updated: updated}, base: base},
		Changes: editsBetween(base, updated),
		Since:   editsBetween(mapped, base),
	})
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	got, _ = picked(plan)
	slices.Sort(got)
	for _, reason := range plan.PickReasons {
		if _, after, ok := strings.Cut(reason, "(every function of the package stands for it: "); ok {
			why = strings.TrimSuffix(after, ")")
		}
	}
	return got, why
}

// A Go file of the embedding package whose change is in its comments alone
// holds the functions the map knows, each under the name the map knows it
// by: the readers of the variable are told as without that change, and the
// embedded file reaches their tests alone.
func TestAnEmbeddedFileBesideACommentEditReachesItsReaders(t *testing.T) {
	t.Parallel()
	const file = "libs/catalog/catalog.go"
	commented := strings.Replace(catalogGo(""), "func Load(", "// Load reads one of the files.\nfunc Load(", 1)
	cases := []struct {
		name  string
		files goFilesOf
	}{
		{"no Go file changed", goFilesOf{}},
		{"a doc comment came", goFilesOf{updated: map[string]string{file: commented}}},
		{"a doc comment went", goFilesOf{mapped: map[string]string{file: commented}}},
		{
			"a comment in the directive's own group",
			goFilesOf{updated: map[string]string{file: strings.Replace(catalogGo(""), "//go:embed data\n", "// catalogFiles are the texts.\n//\n//go:embed data\n", 1)}},
		},
		{
			"another Go file of the package",
			goFilesOf{updated: map[string]string{"libs/catalog/describe.go": "// Package catalog holds the texts.\npackage catalog\n\nfunc Describe() string { return string(Load(\"a.json\")) }\n"}},
		},
		{"a landing did it", goFilesOf{base: map[string]string{file: commented}, updated: map[string]string{file: commented}}},
		{"a landing did it, and the change too", goFilesOf{base: map[string]string{file: commented}, updated: map[string]string{file: commented + "\n// The end.\n"}}},
		{"the change took back a comment of a landing", goFilesOf{base: map[string]string{file: commented}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, why := selectBeside(t, c.files)
			if want := []string{"TestDescribe", "TestLoad"}; !slices.Equal(got, want) || why != "" {
				t.Errorf("picked %q, want the tests that executed the reader, %q (%s)", got, want, why)
			}
		})
	}
}

// Where a landing changed a Go file of the package in more than its comments,
// or the change did in what no rule of functions follows for certain (a
// directive, a build constraint, a comment that is more than one, generated
// code), the map may know its functions by other names or hold too few of them:
// every test that executed the package runs.
func TestAnEmbeddedFileBesideMoreThanACommentEditReachesThePackage(t *testing.T) {
	t.Parallel()
	const file = "libs/catalog/catalog.go"
	const describe = "libs/catalog/describe.go"
	const comment = "// Package catalog holds the texts.\n"
	const mark = "// Code generated by textgen. DO NOT EDIT.\n\n"
	edit := func(old, updated string) string {
		if !strings.Contains(catalogGo(""), old) {
			t.Fatalf("catalog.go holds no %q", old)
		}
		return strings.Replace(catalogGo(""), old, updated, 1)
	}
	is := func(body string) map[string]string { return map[string]string{file: body} }
	renamed := strings.ReplaceAll(catalogGo(""), "Load", "Read")
	split := "package catalog\n\nfunc Describe() string { return string(text(\"a.json\")) }\n\nfunc text(name string) []byte { return Load(name) }\n"
	cgo := func(preamble string) string {
		return edit("import \"embed\"\n", "/*\n"+preamble+"\n*/\nimport \"C\"\nimport \"embed\"\n")
	}
	cases := []struct {
		name  string
		files goFilesOf
	}{
		{
			// From the base of the change the file differs in a comment
			// alone; the map knows the reader by the name it had before.
			"a comment, where a landing renamed the reader",
			goFilesOf{base: is(renamed), updated: is(comment + renamed)},
		},
		{"a landing changed the code", goFilesOf{base: map[string]string{describe: split}, updated: map[string]string{describe: split}}},
		{
			// The tests a landing edited together with the code stay as it
			// left them: the code as the map knows it may fail them.
			"the change took back what a landing did to the code",
			goFilesOf{base: is(edit("return 1", "return 2"))},
		},
		{"the change took it back beside a comment", goFilesOf{base: is(edit("return 1", "return 2")), updated: is(comment + catalogGo(""))}},
		{
			// TestHelperA came to no reader when it was recorded, and comes to
			// one now, by what the landing did.
			"a landing changed the code, and the change more of the file",
			goFilesOf{base: is(edit("return 1", "return len(Load(\"a.json\"))")), updated: is(strings.Replace(edit("return 1", "return len(Load(\"a.json\"))"), "return b", "return b[:]", 1))},
		},
		{"a Go file came", goFilesOf{updated: map[string]string{"libs/catalog/doc.go": comment + "package catalog\n"}}},
		{"a Go file went", goFilesOf{mapped: map[string]string{"libs/catalog/doc.go": comment + "package catalog\n"}}},
		{"a comment whose new line ends the statement before it", goFilesOf{mapped: is(edit("return 1", "return 1 /* and */ + 1")), updated: is(edit("return 1", "return 1 /* and\n*/ + 1"))}},
		{"the directive moved to where it is none", goFilesOf{updated: is(edit("import \"embed\"\n\n//go:embed data", "import \"embed\" //go:embed data"))}},
		{"an embed pattern", goFilesOf{updated: is(edit("//go:embed data", "//go:embed data all:data"))}},
		{"a build constraint", goFilesOf{updated: is("//go:build linux\n\n" + catalogGo(""))}},
		{"an old build constraint", goFilesOf{updated: is("// +build linux\n\n" + catalogGo(""))}},
		{"a comment go vet refuses", goFilesOf{updated: is("// The +build line went.\n\n" + catalogGo(""))}},
		{"a generator's call", goFilesOf{updated: is(edit("func Load(", "//go:generate go run ./textgen\nfunc Load("))}},
		{"a link name", goFilesOf{updated: is(catalogGo("\n//go:linkname helper libs/catalog.Helper\n"))}},
		{"a line directive", goFilesOf{updated: is(edit("func Load(", "//line texts.go:1\nfunc Load("))}},
		{"the preamble of cgo", goFilesOf{mapped: is(cgo("int one;")), updated: is(cgo("int two;"))}},
		{"a comment of generated code", goFilesOf{mapped: is(mark + catalogGo("")), updated: is(mark + comment + catalogGo(""))}},
		{"the mark of generated code came", goFilesOf{updated: is(mark + catalogGo(""))}},
		{"the mark of generated code went", goFilesOf{mapped: is(mark + catalogGo(""))}},
		{"the code of a generated file", goFilesOf{mapped: is(mark + catalogGo("")), updated: is(mark + edit("return 1", "return 2"))}},
		{"the code of a file that imports C", goFilesOf{mapped: is(cgo("int one;")), updated: is(strings.Replace(cgo("int one;"), "return 1", "return 2", 1))}},
		{"a version that did not parse", goFilesOf{mapped: is(catalogGo("\nfunc {\n"))}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, why := selectBeside(t, c.files)
			for _, test := range everyCatalogTest {
				if !slices.Contains(got, test) {
					t.Errorf("picked %q, want every test that executed the package, %q", got, everyCatalogTest)
					break
				}
			}
			if want := "changed since the map's commit, whose functions the map holds"; !strings.Contains(why, want) {
				t.Errorf("why the readers were not told = %q, want it to hold %q", why, want)
			}
		})
	}
}

// At the level declUses=direct a changed variable reaches the code that names it
// and not the code that names another made of it. A function that read the embedded
// file so, and does not any more, is found in the package as the map's commit has
// it.
func TestAnEmbeddedFileReachesWhoCouldReadItAtTheMapsCommit(t *testing.T) {
	t.Parallel()
	const file, data = "libs/catalog/catalog.go", "libs/catalog/data/a.json"
	tree := func(sources, text string) map[string]string {
		out := catalogTree(strings.Replace(catalogGo("\nvar sources = []embed.FS{"+sources+"}\n\nvar all = sources\n"), "return 1", "return len(all)", 1))
		out[data] = text
		return out
	}
	mapped, updated := tree("catalogFiles", "{}\n"), tree("", "{\"message\": \"two\"}\n")
	plan := selectPlan(t, testimpact.Input{
		Config:  fixtureConfig(t),
		Map:     catalogMap(nil),
		Tests:   map[string][]string{"libs/app": {"TestDescribe", "TestHelperA", "TestHelperB", "TestLoad", "TestOther"}},
		Source:  source{old: mapped, updated: updated},
		Changes: []testimpact.Change{{Path: file, Status: 'M'}, {Path: data, Status: 'M'}},
		Levels:  testimpact.Levels{DeclUses: "direct"},
	})
	got, reasons := picked(plan)
	if slices.Sort(got); !slices.Equal(got, everyCatalogTest) {
		t.Errorf("picked %q, want %q", got, everyCatalogTest)
	}
	want := "executed libs/catalog/catalog.go Helper, which could read catalogFiles of libs/catalog at the map's commit, where its //go:embed patterns took " + data + ", which changed"
	if got := reasons["TestHelperA"]; got != want {
		t.Errorf("TestHelperA runs for %q, want %q", got, want)
	}
}

// Where the change alone edits the code of the package beside the embedded file,
// the file reaches the tests that executed one of its readers, as the map's
// commit has the package or as the tree under test does: the others that
// executed the package run only where they executed what changed.
func TestAnEmbeddedFileBesideAnEditOfTheChangeReachesItsReadersInBothVersions(t *testing.T) {
	t.Parallel()
	const (
		file     = "libs/catalog/catalog.go"
		describe = "libs/catalog/describe.go"
		text     = "// Package catalog holds the texts.\n"
		calls    = "package catalog\n\nfunc Describe() string { return string(Load(\"a.json\")) }\n"
		reads    = "func Load(name string) []byte {\n\tb, _ := catalogFiles.ReadFile(\"data/\" + name)\n\treturn b\n}\n\n"
		readers  = "TestDescribe TestLoad"
		every    = "TestDescribe TestHelperA TestHelperB TestLoad"
	)
	edit := func(old, updated string) string {
		if !strings.Contains(catalogGo(""), old) {
			t.Fatalf("catalog.go holds no %q", old)
		}
		return strings.Replace(catalogGo(""), old, updated, 1)
	}
	exported := strings.ReplaceAll(catalogGo(""), "catalogFiles", "CatalogFiles")
	atStart := catalogGo("\nfunc init() { _, _ = catalogFiles.ReadFile(\"data/a.json\") }\n")
	cases := []struct {
		name  string
		files goFilesOf
		want  string
		why   string // part of why the readers were not told, "" where they were
	}{
		{"a function of another file", goFilesOf{updated: map[string]string{describe: strings.Replace(calls, "}", "+ \".\" }", 1)}}, readers, ""},
		{"a comment beside it", goFilesOf{updated: map[string]string{file: text + catalogGo(""), describe: strings.Replace(calls, "}", "+ \".\" }", 1)}}, readers, ""},
		{"a function that some tests executed", goFilesOf{updated: map[string]string{file: edit("return 1", "return 2")}}, every, ""},
		{"the reader got another name", goFilesOf{updated: map[string]string{file: strings.ReplaceAll(catalogGo(""), "Load", "Read"), describe: strings.ReplaceAll(calls, "Load", "Read")}}, readers, ""},
		{"the reader went to a file that came", goFilesOf{updated: map[string]string{file: edit(reads, ""), "libs/catalog/load.go": "package catalog\n\n" + reads}}, readers, ""},
		{"the reader came from a file that went", goFilesOf{mapped: map[string]string{file: edit(reads, ""), "libs/catalog/load.go": "package catalog\n\n" + reads}}, readers, ""},
		{"it reads the file no more", goFilesOf{updated: map[string]string{file: edit("b, _ := catalogFiles.ReadFile(\"data/\" + name)\n\treturn b", "return nil")}}, readers, ""},
		{"the variable got another name", goFilesOf{updated: map[string]string{file: strings.ReplaceAll(catalogGo(""), "catalogFiles", "texts")}}, readers, ""},
		{"a reader came", goFilesOf{updated: map[string]string{file: catalogGo("\nfunc List() int { e, _ := catalogFiles.ReadDir(\".\"); return len(e) }\n")}}, readers, ""},
		{"a function came to read it", goFilesOf{updated: map[string]string{file: edit("return 1", "return len(Load(\"a.json\")) + len(catalogFiles)")}}, every, ""},
		{"any package may read it now", goFilesOf{updated: map[string]string{file: exported}}, every, "CatalogFiles is exported, and any package may read it"},
		{"any package could read it before", goFilesOf{mapped: map[string]string{file: exported}}, every, "at the map's commit CatalogFiles is exported, and any package may read it"},
		{"it is read as every process starts now", goFilesOf{updated: map[string]string{file: atStart}}, every + " TestOther", "an init function of libs/catalog/catalog.go reads catalogFiles when every process that links the package starts"},
		{"it was read as every process started", goFilesOf{mapped: map[string]string{file: atStart}}, every + " TestOther", "at the map's commit an init function of libs/catalog/catalog.go reads catalogFiles when every process that links the package starts"},
		{
			"a test file did not parse",
			goFilesOf{mapped: map[string]string{"libs/catalog/export_test.go": "package catalog\n\nfunc {\n"}, updated: map[string]string{describe: strings.Replace(calls, "}", "+ \".\" }", 1)}},
			every, "at the map's commit libs/catalog/export_test.go does not parse",
		},
		{
			"a directive stood before no variable of its own",
			goFilesOf{mapped: map[string]string{"libs/catalog/more.go": "package catalog\n\nimport \"embed\"\n\n//go:embed data\nvar one, two embed.FS\n"}, updated: map[string]string{describe: strings.Replace(calls, "}", "+ \".\" }", 1)}},
			every, "at the map's commit a //go:embed directive of libs/catalog/more.go stands before no variable of its own",
		},
		{
			"a test file named it",
			goFilesOf{mapped: map[string]string{"libs/catalog/export_test.go": "package catalog\n\nvar Files = catalogFiles\n"}, updated: map[string]string{describe: strings.Replace(calls, "}", "+ \".\" }", 1)}},
			every, "at the map's commit the test file libs/catalog/export_test.go names catalogFiles, and test code is no function of the map",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, why := selectBeside(t, c.files)
			if want := strings.Fields(c.want); !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q", got, want)
			}
			if !strings.Contains(why, c.why) || (c.why == "") != (why == "") {
				t.Errorf("why the readers were not told = %q, want it to hold %q", why, c.why)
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
		"libs/kit/sources_test.go":      "package " + clause + "\n\nimport \"embed\"\n\n//go:embed *.go golden\nvar Sources embed.FS\n",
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
// that imports it is not picked for having executed the package. The variable
// of this package is exported, so that all of its tests stand for it.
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
			want := "a test of libs/kit, whose test binary alone links Sources of libs/kit/sources_test.go, whose patterns take libs/kit/golden/a.txt, which changed (every test of the package stands for it: Sources is exported, and another package of the test binary may read it)"
			if reasons["libs/kit TestInternal"] != want {
				t.Errorf("the reasons of TestInternal = %q, want %q", reasons["libs/kit TestInternal"], want)
			}
		})
		t.Run("package "+clause+", a file it embeds changed, and the test file too", func(t *testing.T) {
			t.Parallel()
			old := kitTree(kitGo, clause)
			updated := kitTree(kitGo, clause)
			updated["libs/kit/golden/a.txt"] = "two\n"
			updated["libs/kit/sources_test.go"] += "\nvar more int\n"
			got, _ := selectKit(t, old, updated, testimpact.Change{Path: "libs/kit/golden/a.txt", Status: 'M'}, testimpact.Change{Path: "libs/kit/sources_test.go", Status: 'M'})
			if !slices.Equal(got, kitTests) {
				t.Errorf("picked %q, want the tests of libs/kit alone, %q", got, kitTests)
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
// that changed, or may have where that one does not parse, the rule stands as
// it always was: every test that executed the package.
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
		{"in a file that did not parse at the map's commit", withGolden + "\nfunc {\n", withoutGolden, []testimpact.Change{{Path: "libs/kit/kit.go", Status: 'M'}}},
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

// seenPackage is the package libs/kit and what builds with it, whose test file
// kit_test.go embeds golden.txt into the variable text. TestDirect names it,
// TestThrough names check, which does, TestApart names neither.
func seenPackage(edits map[string]string) map[string]string {
	files := map[string]string{
		"libs/kit/kit.go":      "package kit\n\ntype Kit struct{ size int }\n\nfunc New() *Kit { return &Kit{size: 1} }\n",
		"libs/kit/golden.txt":  "one\n",
		"libs/kit/kit_test.go": seenTest,
		"libs/app/app.go":      "package app\n\nimport \"example.com/repo/libs/kit\"\n\nfunc Run() { kit.New() }\n",
		"libs/app/app_test.go": "package app\n\nimport \"testing\"\n\nfunc TestRun(t *testing.T) { Run() }\n",
	}
	for file, body := range edits {
		files["libs/"+file] = body
	}
	return files
}

const seenTest = `package kit

import (
	_ "embed"
	"testing"
)

//go:embed golden.txt
var text string

func check(t *testing.T) {
	if text == "" {
		t.Fatal("no text")
	}
}

func TestDirect(t *testing.T) { _ = text }

func TestThrough(t *testing.T) { check(t) }

func TestApart(t *testing.T) { New() }
`

// seenInput asks for a change to the file of libs/kit, which has the status
// given, over a map in which every test of the files but those idle executed
// New. Of libs/kit TestQuick took the least time, and any test of another
// package less.
func seenInput(cfg *testimpact.Config, files map[string]string, file string, status byte, idle ...string) testimpact.Input {
	old, updated, tests := maps.Clone(files), maps.Clone(files), map[string][]string{}
	var recorded []testimpact.Recorded
	// The map knows the patterns of the package's directives.
	patterns := []string{"*.txt"}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		for line := range strings.Lines(files[name]) {
			if of, ok := strings.CutPrefix(line, "//go:embed "); ok && path.Dir(name) == "libs/kit" {
				patterns = append(patterns, strings.Fields(of)...)
			}
		}
		if !strings.HasSuffix(name, "_test.go") || !cfg.Built(name, []byte(files[name])) {
			continue
		}
		dir := path.Dir(name)
		for _, test := range testimpact.TestsOf([]byte(files[name])) {
			rec := testimpact.Recorded{Test: testimpact.Test{Package: dir, Name: test, Passed: true, Millis: 100}, Funcs: []string{"libs/kit/kit.go#New"}}
			switch {
			case dir != "libs/kit":
				rec.Millis = 1
			case test == "TestQuick":
				rec.Millis = 10
			}
			if slices.Contains(idle, test) {
				rec.Funcs = nil
			}
			tests[dir] = append(tests[dir], test)
			recorded = append(recorded, rec)
		}
	}
	switch status {
	case 'A':
		delete(old, "libs/kit/"+file)
	case 'M':
		old["libs/kit/"+file] = "another text\n"
	case 'D':
		delete(updated, "libs/kit/"+file)
	}
	return testimpact.Input{
		Config: cfg,
		Map: testimpact.Build("c0", "libs", nil, recorded, map[string]testimpact.Package{
			"libs/app": {Imports: []string{"libs/kit"}},
			"libs/kit": {Patterns: patterns},
		}),
		Tests: tests, Source: source{old: old, updated: updated},
		Changes: []testimpact.Change{{Path: "libs/kit/" + file, Status: status}},
	}
}

// selectSeen returns the picks of a selection, without the directory libs/, and
// every reason of each.
func selectSeen(t *testing.T, in testimpact.Input) ([]string, map[string]string) {
	t.Helper()
	plan := selectPlan(t, in)
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	var got []string
	reasons := map[string]string{}
	for _, pick := range plan.Picks {
		name := strings.TrimPrefix(pick.Package, "libs/") + " " + pick.Name
		got = append(got, name)
		var all []string
		for _, at := range pick.All {
			all = append(all, plan.PickReasons[at])
		}
		reasons[name] = strings.Join(all, "\n")
	}
	slices.Sort(got)
	return got, reasons
}

// Of the tests of its package, a file that only a test file embeds reaches
// those that name the variable, directly or through other declarations of the
// test files, those of the external test package among them, whether the file
// changed or went.
func TestAFileATestFileEmbedsReachesTheTestsThatNameItsVariable(t *testing.T) {
	t.Parallel()
	const readers = "kit TestDirect, kit TestThrough"
	const takes = ", whose patterns take libs/kit/golden.txt, which changed"
	cases := []struct {
		name  string
		files map[string]string
		// want are the picks, and reason "<test>: <its reasons>" of one.
		want, reason string
	}{
		{
			"the tests that name it, and those of a helper that does", nil, readers,
			"kit TestThrough: references check, which references the //go:embed variable text of libs/kit/kit_test.go" + takes,
		},
		{
			"a test of the external test package, by a selector",
			map[string]string{
				"kit/export_test.go": "package kit\n\nfunc Text() string { return text }\n",
				"kit/out_test.go":    "package kit_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/libs/kit\"\n)\n\nfunc TestOut(t *testing.T) { _ = kit.Text() }\n\nfunc TestNone(t *testing.T) { kit.New() }\n",
			},
			readers + ", kit TestOut",
			"kit TestOut: references Text, which references the //go:embed variable text of libs/kit/kit_test.go" + takes,
		},
		{
			"a test of the external test package, by a dot import",
			map[string]string{
				"kit/export_test.go": "package kit\n\nfunc Text() string { return text }\n",
				"kit/out_test.go":    "package kit_test\n\nimport (\n\t\"testing\"\n\n\t. \"example.com/repo/libs/kit\"\n)\n\nfunc TestOut(t *testing.T) { _ = Text() }\n\nfunc TestNone(t *testing.T) { New() }\n",
			},
			readers + ", kit TestOut", "",
		},
		{
			"a variable and a helper of the external test package, and others of those names in the package",
			map[string]string{
				"kit/kit_test.go": "package kit\n\nimport \"testing\"\n\nfunc TestApart(t *testing.T) { New() }\n",
				"kit/out_test.go": "package kit_test\n\nimport (\n\t_ \"embed\"\n\t\"testing\"\n)\n\n//go:embed golden.txt\nvar text string\n\nfunc load() string { return text }\n\nfunc TestOut(t *testing.T) { _ = load() }\n\nfunc TestNone(t *testing.T) {}\n",
				"kit/other.go":    "package kit\n\nfunc Other() string { return text + load() }\n",
				"kit/text.go":     "package kit\n\nvar text = \"\"\n\nfunc load() string { return \"\" }\n",
			},
			"kit TestOut",
			"kit TestOut: references load, which references the //go:embed variable text of libs/kit/out_test.go" + takes,
		},
		{
			"the readers of each variable that takes it",
			map[string]string{"kit/more_test.go": "package kit\n\nimport (\n\t\"embed\"\n\t\"testing\"\n)\n\n//go:embed *.txt\nvar all embed.FS\n\nfunc TestAll(t *testing.T) { _ = all }\n\nfunc TestNone(t *testing.T) { New() }\n"},
			"kit TestAll, " + readers,
			"kit TestAll: references the //go:embed variable all of libs/kit/more_test.go" + takes,
		},
		{
			"not those of a variable that takes another file",
			map[string]string{"kit/more_test.go": "package kit\n\nimport (\n\t_ \"embed\"\n\t\"testing\"\n)\n\n//go:embed other.txt\nvar other string\n\nfunc TestOther(t *testing.T) { _ = other }\n"}, readers, "",
		},
		{
			"through a variable that holds it, a function literal of one, and a method of a type of the test files",
			map[string]string{"kit/more_test.go": "package kit\n\nimport \"testing\"\n\nvar copied = text\n\nvar read = func() string { return text }\n\ntype suite struct{}\n\nfunc (suite) load() string { return text }\n\n" +
				"func TestCopied(t *testing.T) { _ = copied }\n\nfunc TestRead(t *testing.T) { read() }\n\nfunc TestSuite(t *testing.T) { suite{}.load() }\n\nfunc TestNone(t *testing.T) { New() }\n"},
			"kit TestCopied, " + readers + ", kit TestRead, kit TestSuite",
			"kit TestSuite: references suite.load, which references the //go:embed variable text of libs/kit/kit_test.go" + takes,
		},
		{
			"through a method of a type of the external test package, one of whose name the package has",
			map[string]string{"kit/out_test.go": "package kit_test\n\nimport (\n\t_ \"embed\"\n\t\"testing\"\n)\n\n//go:embed golden.txt\nvar golden string\n\ntype Kit struct{}\n\nfunc (Kit) load() string { return golden }\n\n" +
				"func TestOut(t *testing.T) { Kit{}.load() }\n\nfunc TestNone(t *testing.T) {}\n"},
			readers + ", kit TestOut",
			"kit TestOut: references Kit.load, which references the //go:embed variable golden of libs/kit/out_test.go" + takes,
		},
		{
			"another thing of its name in a Go file of the package that is no test file",
			map[string]string{"kit/other.go": "package kit\n\ntype note struct{ text string }\n\nfunc (n note) String() string {\n\ttext := n.text\n\treturn text\n}\n"}, readers, "",
		},
		{
			"a field of its name in the literals of a Go file of the package that is no test file",
			map[string]string{"kit/other.go": "package kit\n\ntype note struct{ text string }\n\n" +
				"var notes = []any{note{text: \"a\"}, &note{text: \"b\"}, struct{ text string }{text: \"c\"}, []*note{{text: \"d\"}}, map[string][]note{\"e\": {{text: \"f\"}}}}\n"}, readers, "",
		},
		{
			"a parameter of its name as a key of a map in a Go file of the package that is no test file",
			map[string]string{"kit/other.go": "package kit\n\nfunc known(text string) map[string]bool { return map[string]bool{text: true} }\n"}, readers, "",
		},
		{
			"the flag that starts a test in a comment, and as a field",
			map[string]string{"kit/other.go": "package kit\n\n// Run it alone with -test.run=^TestApart$.\ntype test struct{ run string }\n\nfunc (test test) name() string { return test.run }\n"}, readers, "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for _, status := range "MD" {
				got, reasons := selectSeen(t, seenInput(fixtureConfig(t), seenPackage(c.files), "golden.txt", byte(status)))
				if want := slices.Sorted(strings.SplitSeq(c.want, ", ")); !slices.Equal(got, want) {
					t.Errorf("the file has status %c: picked %q, want %q", status, got, want)
				}
				if name, reason, ok := strings.Cut(c.reason, ": "); ok && reasons[name] != reason {
					t.Errorf("the file has status %c: the reasons of %s = %q, want %q", status, name, reasons[name], reason)
				}
			}
		})
	}
}

// Where the tests that can read the variable cannot be told, every test of
// the package stands for them, and no test of another package.
func TestAFileATestFileEmbedsWhoseReadersCannotBeToldReachesItsPackage(t *testing.T) {
	t.Parallel()
	more := func(body string) map[string]string {
		return map[string]string{"kit/more_test.go": "package kit\n\n" + body + "\n"}
	}
	generated := func(t *testing.T) *testimpact.Config {
		cfg := *fixtureConfig(t)
		cfg.Generated.Dirs = []string{"kit"}
		return &cfg
	}
	cases := []struct {
		name   string
		config func(*testing.T) *testimpact.Config
		files  map[string]string
		// of is what the reasons say is linked, text of the test file where
		// it is empty, and why their end.
		of, why string
	}{
		{
			"the test files cannot be read by name", fixtureConfig,
			more("import _ \"unsafe\"\n\n//go:linkname now runtime.nanotime\nfunc now() int64"),
			"", "libs/kit/more_test.go of the package has a //go:linkname directive",
		},
		{
			"no single variable follows the directive", fixtureConfig,
			map[string]string{"kit/kit_test.go": strings.Replace(seenTest, "var text string", "var text, other string", 1)},
			"the //go:embed directive of libs/kit/kit_test.go", "no variable of its own follows the directive",
		},
		{
			"a blank variable", fixtureConfig,
			map[string]string{"kit/kit_test.go": strings.Replace(seenTest, "var text string", "var _ string\n\nvar text string", 1)},
			"_ of libs/kit/kit_test.go", "no variable of its own follows the directive",
		},
		{
			"an exported variable", fixtureConfig,
			map[string]string{"kit/kit_test.go": strings.ReplaceAll(seenTest, "text", "Text")},
			"Text of libs/kit/kit_test.go", "Text is exported, and another package of the test binary may read it",
		},
		{
			"an exported variable beside one whose readers are told", fixtureConfig,
			more("import \"embed\"\n\n//go:embed *.txt\nvar All embed.FS"),
			"All of libs/kit/more_test.go", "All is exported, and another package of the test binary may read it",
		},
		{
			"a Go file that is no test file names it", fixtureConfig,
			map[string]string{"kit/other.go": "package kit\n\nfunc Text() string { return text }\n"},
			"", "libs/kit/other.go, which is no test file, names text",
		},
		{
			"the config lists the package as generated code", generated, nil,
			"", "the config lists libs/kit as generated code",
		},
		{
			"a test file is generated code", fixtureConfig,
			map[string]string{"kit/more_test.go": "// Code generated by mocks. DO NOT EDIT.\n\npackage kit\n"},
			"", "libs/kit/more_test.go is generated code",
		},
		{
			"a test file of the external test package is generated code", fixtureConfig,
			map[string]string{"kit/out_test.go": "// Code generated by mocks. DO NOT EDIT.\n\npackage kit_test\n"},
			"", "libs/kit/out_test.go is generated code",
		},
		{
			"a Go file that is no test file names a helper that does", fixtureConfig,
			map[string]string{"kit/more_test.go": "package kit\n\nfunc read() string { return text }\n", "kit/other.go": "package kit\n\nfunc Text() string { return read() }\n"},
			"", "libs/kit/other.go, which is no test file, names read, and read of libs/kit/more_test.go reads the variable",
		},
		{
			"a Go file that is no test file names a type, a method of which does", fixtureConfig,
			map[string]string{
				"kit/more_test.go": "package kit\n\ntype note struct{}\n\nfunc (note) String() string { return text }\n",
				"kit/other.go":     "package kit\n\nimport \"fmt\"\n\nfunc Text() string { return fmt.Sprint(note{}) }\n",
			},
			"", "libs/kit/other.go, which is no test file, names note, and note.String of libs/kit/more_test.go reads the variable",
		},
		{
			"a Go file that is no test file names a variable that holds it", fixtureConfig,
			map[string]string{"kit/more_test.go": "package kit\n\nvar held = []string{text}\n", "kit/other.go": "package kit\n\nfunc Text() string { return held[0] }\n"},
			"", "libs/kit/other.go, which is no test file, names held, and held of libs/kit/more_test.go reads the variable",
		},
		{
			"a Go file that is no test file names it as a key of a map", fixtureConfig,
			map[string]string{"kit/other.go": "package kit\n\nvar known = map[string]bool{text: true}\n"},
			"", "libs/kit/other.go, which is no test file, names text",
		},
		{
			"a Go file that is no test file names it as a key of a map in a list", fixtureConfig,
			map[string]string{"kit/other.go": "package kit\n\nvar known = []map[string]bool{{text: true}}\n"},
			"", "libs/kit/other.go, which is no test file, names text",
		},
		{
			"a Go file that is no test file names it as a key of a map type of its own", fixtureConfig,
			map[string]string{"kit/other.go": "package kit\n\ntype set map[string]bool\n\nvar known = set{text: true}\n"},
			"", "libs/kit/other.go, which is no test file, names text",
		},
		{
			"a helper takes the name of a predeclared function, which a Go file that is no test file calls", fixtureConfig,
			map[string]string{"kit/more_test.go": "package kit\n\nfunc min(string, string) string { return text }\n", "kit/other.go": "package kit\n\nfunc Least() string { return min(\"a\", \"b\") }\n"},
			"", "libs/kit/other.go, which is no test file, names min, and min of libs/kit/more_test.go reads the variable",
		},
		{
			"a Go file that is no test file may start a test", fixtureConfig,
			map[string]string{"kit/again.go": "package kit\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n)\n\nfunc Again(match string) error { return exec.Command(os.Args[0], \"-test.run=\"+match).Run() }\n"},
			"", "libs/kit/again.go holds the flag test.run, by which a test may start another",
		},
		{
			"a test may start another", fixtureConfig,
			more("import (\n\t\"os\"\n\t\"os/exec\"\n\t\"testing\"\n)\n\nfunc TestChild(t *testing.T) { _ = exec.Command(os.Args[0], \"-test.run=^TestDirect$\").Run() }"),
			"", "libs/kit/more_test.go holds the flag test.run, by which a test may start another",
		},
		{
			"a test of the external test package may start another", fixtureConfig,
			map[string]string{"kit/out_test.go": "package kit_test\n\nimport (\n\t\"os\"\n\t\"os/exec\"\n\t\"testing\"\n)\n\nfunc TestChild(t *testing.T) { _ = exec.Command(os.Args[0], \"-test.run=^TestDirect$\").Run() }\n"},
			"", "libs/kit/out_test.go holds the flag test.run, by which a test may start another",
		},
		{
			"TestMain comes to it", fixtureConfig,
			more("import \"testing\"\n\nfunc size() int { return len(text) }\n\nfunc TestMain(m *testing.M) {\n\t_ = size()\n\tm.Run()\n}"),
			"", "TestMain of libs/kit/more_test.go reads the variable, and runs as every test's process starts",
		},
		{
			"an init function comes to it", fixtureConfig,
			more("func init() { _ = text }"),
			"", "init of libs/kit/more_test.go reads the variable, and runs as every test's process starts",
		},
		{
			"an initialiser that calls comes to it", fixtureConfig,
			more("import \"strings\"\n\nvar lines = strings.Fields(text)"),
			"", "lines of libs/kit/more_test.go reads the variable, and runs as every test's process starts",
		},
		{
			"an initialiser that may fail comes to it", fixtureConfig,
			more("var head = text[:2]"),
			"", "head of libs/kit/more_test.go reads the variable, and runs as every test's process starts",
		},
		{
			"a method of a type of the package's other code comes to it", fixtureConfig,
			more("func (k *Kit) String() string { return text }"),
			"", "Kit.String of libs/kit/more_test.go reads the variable, and is a method of Kit, which the package's non-test code declares and may call through an interface",
		},
		{
			"a method of such a type, one of whose name the external test package defines", fixtureConfig,
			map[string]string{
				"kit/more_test.go": "package kit\n\nfunc (k *Kit) String() string { return text }\n",
				"kit/out_test.go":  "package kit_test\n\ntype Kit struct{}\n",
			},
			"", "Kit.String of libs/kit/more_test.go reads the variable, and is a method of Kit, which the package's non-test code declares and may call through an interface",
		},
		{
			"a method of a type that no file of the package declares, one of whose name the external test package defines", fixtureConfig,
			map[string]string{
				"kit/more_test.go": "package kit\n\nfunc (Made) String() string { return text }\n",
				"kit/out_test.go":  "package kit_test\n\ntype Made struct{}\n",
			},
			"", "Made.String of libs/kit/more_test.go reads the variable, and is a method of Made, which the package's non-test code declares and may call through an interface",
		},
		{
			"a method of such a type, by an alias", fixtureConfig,
			more("type same = Kit\n\nfunc (k *same) String() string { return text }"),
			"", "same.String of libs/kit/more_test.go reads the variable, and is a method of same, which is or was an alias, and may be called on any value of the type it stands for",
		},
		{
			"a method of a type that another build has in the package's other code", fixtureConfig,
			map[string]string{
				"kit/box.go":       "//go:build linux\n\npackage kit\n\ntype box struct{}\n",
				"kit/box_test.go":  "//go:build !linux\n\npackage kit\n\ntype box struct{}\n",
				"kit/more_test.go": "package kit\n\nfunc (box) String() string { return text }\n",
			},
			"", "box.String of libs/kit/more_test.go reads the variable, and is a method of box, which the package's non-test code declares and may call through an interface",
		},
		{
			"a method of a type that one build's test file defines, and another's makes an alias", fixtureConfig,
			map[string]string{
				"kit/box_test.go":   "//go:build linux\n\npackage kit\n\ntype box struct{}\n",
				"kit/crate_test.go": "//go:build !linux\n\npackage kit\n\ntype box = Kit\n",
				"kit/more_test.go":  "package kit\n\nfunc (box) String() string { return text }\n",
			},
			"", "box.String of libs/kit/more_test.go reads the variable, and is a method of box, which is or was an alias, and may be called on any value of the type it stands for",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reasons := selectSeen(t, seenInput(c.config(t), seenPackage(c.files), "golden.txt", 'M'))
			want := "a test of libs/kit, whose test binary alone links " + cmp.Or(c.of, "text of libs/kit/kit_test.go") + ", whose patterns take libs/kit/golden.txt, which changed (every test of the package stands for it: " + c.why + ")"
			for _, test := range []string{"kit TestApart", "kit TestDirect", "kit TestThrough"} {
				if reasons[test] != want {
					t.Errorf("picked %q, %s for %q, want every test of the package, for %q", got, test, reasons[test], want)
				}
			}
			if slices.Contains(got, "app TestRun") {
				t.Errorf("picked %q, want no test of another package", got)
			}
		})
	}
}

// Where the package's own code embeds the file as well, it reaches the tests
// that executed the package, and beside them those that read the variable of
// the test file, which may run none of the package's code.
func TestAFileThatThePackageAndATestFileEmbedReachesTheReadersOfBoth(t *testing.T) {
	t.Parallel()
	const executed = "executed the package libs/kit, one of whose //go:embed patterns takes libs/kit/golden.txt, which changed"
	const names = "references the //go:embed variable text of libs/kit/kit_test.go, whose patterns take libs/kit/golden.txt, which changed"
	own := map[string]string{"kit/own.go": "package kit\n\nimport _ \"embed\"\n\n//go:embed golden.txt\nvar own string\n\nfunc Own() string { return own }\n"}
	exported := map[string]string{"kit/kit_test.go": strings.ReplaceAll(seenTest, "text", "Text")}
	maps.Copy(exported, own)
	cases := []struct {
		name  string
		files map[string]string
		// idle are the tests that ran none of the package's code.
		idle []string
		// want are the picks, and direct the reasons of TestDirect.
		want, direct string
	}{
		{"the tests that read it", own, []string{"TestDirect", "TestThrough"}, "app TestRun, kit TestApart, kit TestDirect, kit TestThrough", names},
		{"no test ran the package's code", own, []string{"TestApart", "TestDirect", "TestRun", "TestThrough"}, "kit TestDirect, kit TestThrough", names},
		{
			"every test of the package, where those cannot be told", exported, []string{"TestApart", "TestDirect", "TestThrough"}, "app TestRun, kit TestApart, kit TestDirect, kit TestThrough",
			"a test of libs/kit, whose test binary alone links Text of libs/kit/kit_test.go, whose patterns take libs/kit/golden.txt, which changed (every test of the package stands for it: Text is exported, and another package of the test binary may read it)",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for _, status := range "MD" {
				got, reasons := selectSeen(t, seenInput(fixtureConfig(t), seenPackage(c.files), "golden.txt", byte(status), c.idle...))
				if want := slices.Sorted(strings.SplitSeq(c.want, ", ")); !slices.Equal(got, want) {
					t.Errorf("the file has status %c: picked %q, want %q", status, got, want)
				}
				if reasons["kit TestDirect"] != c.direct {
					t.Errorf("the file has status %c: the reasons of TestDirect = %q, want %q", status, reasons["kit TestDirect"], c.direct)
				}
				if slices.Contains(got, "app TestRun") && reasons["app TestRun"] != executed {
					t.Errorf("the file has status %c: the reasons of TestRun = %q, want %q", status, reasons["app TestRun"], executed)
				}
			}
		})
	}
}

// embedsMore is a test file of libs/kit whose test TestMore reads the files that
// the pattern takes.
func embedsMore(pattern string) string {
	return "package kit\n\nimport (\n\t\"embed\"\n\t\"testing\"\n)\n\n//go:embed " + pattern + "\nvar more embed.FS\n\nfunc TestMore(t *testing.T) { _ = more }\n"
}

// A test may have looked for a new file when it was recorded, and a recording does
// not see one that finds nothing: the file reaches every test of the package,
// whoever reads the variable. A Go file is code, and reaches the readers alone,
// unless it lies in testdata.
func TestANewFileThatATestFileEmbedsReachesEveryTestOfItsPackage(t *testing.T) {
	t.Parallel()
	const every, readers = "kit TestApart, kit TestDirect, kit TestThrough", "kit TestDirect, kit TestThrough"
	const text, more = "text of libs/kit/kit_test.go", "more of libs/kit/more_test.go"
	cases := []struct {
		name string
		// file has the status given as from the map's commit, and landed the one
		// that a landing since left it with, 0 for none.
		file           string
		status, landed byte
		files          map[string]string
		// idle are the tests that ran none of the package's code.
		idle []string
		// want are the picks, and of what the reason of TestApart says is
		// linked, "" where it is not picked.
		want, of string
	}{
		{"it came", "golden.txt", 'A', 0, nil, nil, every, text},
		{"it came with a landing, and the change edits it", "golden.txt", 'A', 'A', nil, nil, every, text},
		{"it is not new", "golden.txt", 'M', 'M', nil, nil, readers, ""},
		{
			"no test reads the variable", "golden.txt", 'A', 0,
			map[string]string{"kit/kit_test.go": strings.NewReplacer("_ = text", "", "check(t)", "").Replace(seenTest)}, nil, every, text,
		},
		{
			"the package's own code embeds it too, and no test ran any", "golden.txt", 'A', 0,
			map[string]string{"kit/own.go": "package kit\n\nimport _ \"embed\"\n\n//go:embed golden.txt\nvar own string\n"},
			[]string{"TestApart", "TestDirect", "TestRun", "TestThrough"}, every, text,
		},
		{
			"a corpus file", "testdata/fuzz/FuzzKit/one", 'A', 0,
			map[string]string{"kit/more_test.go": embedsMore("testdata"), "kit/testdata/fuzz/FuzzKit/one": "go test fuzz v1\n"},
			nil, every + ", kit TestMore", more,
		},
		{
			"a Go file in testdata", "testdata/more.go", 'A', 0,
			map[string]string{"kit/more_test.go": embedsMore("testdata"), "kit/testdata/more.go": "package more\n"},
			nil, every + ", kit TestMore", more,
		},
		{
			"a Go file of the package", "more.go", 'A', 0,
			map[string]string{"kit/more_test.go": embedsMore("*.go"), "kit/more.go": "package kit\n"}, nil, "kit TestMore", "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := seenInput(fixtureConfig(t), seenPackage(c.files), c.file, c.status, c.idle...)
			if c.landed != 0 {
				in.Since = []testimpact.Change{{Path: "libs/kit/" + c.file, Status: c.landed}}
			}
			got, reasons := selectSeen(t, in)
			if want := slices.Sorted(strings.SplitSeq(c.want, ", ")); !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q", got, want)
			}
			why := ""
			if c.of != "" {
				why = "a test of libs/kit, whose test binary alone links " + c.of + ", whose patterns take libs/kit/" + c.file + ", which changed (every test of the package stands for it: the file is new, and a test may have looked for it when it was recorded)"
			}
			if reasons["kit TestApart"] != why {
				t.Errorf("the reasons of TestApart = %q, want %q", reasons["kit TestApart"], why)
			}
		})
	}
}

// Which tests open a file by its name, their records say, and one that is older
// than the code its test runs does not say it of the test as it is now. So such a
// test runs for a file that a test file of its package embeds, at every level. A
// Go file is code, and an older record is trusted for it, unless it lies in
// testdata.
func TestAFileATestFileEmbedsRunsTheTestsOfItsPackageWhoseRecordIsOld(t *testing.T) {
	t.Parallel()
	const readers, apart = "kit TestDirect, kit TestThrough", "kit TestApart, "
	// Before the landing TestApart did nothing.
	test := map[string]string{"kit/kit_test.go": strings.Replace(seenTest, "{ New() }", "{}", 1)}
	code := map[string]string{"kit/kit.go": "package kit\n\ntype Kit struct{ size int }\n\nfunc New() *Kit { return &Kit{size: 2} }\n"}
	const own, ran = "its test function changed in libs/kit/kit_test.go", "executed libs/kit/kit.go New, which changed"
	came := testimpact.Levels{Stale: "came"}
	cases := []struct {
		name string
		// file has the status given as from the map's commit, and landed the one
		// that a landing since left it with, 0 for none.
		file           string
		status, landed byte
		files          map[string]string
		// before are the other files that the landing changed, as the map's
		// commit had them, and also is another file that the change changes.
		before map[string]string
		also   string
		levels testimpact.Levels
		// idle are the tests that ran none of the package's code.
		idle []string
		// want are the picks, and old says why the record of TestApart is old, ""
		// where that test is not picked.
		want, old string
	}{
		{"it changed", "golden.txt", 'M', 0, nil, test, "", testimpact.Levels{}, nil, apart + readers, own},
		{"it changed, at the level that trusts older records", "golden.txt", 'M', 0, nil, test, "", came, nil, apart + readers, own},
		{"it went", "golden.txt", 'D', 0, nil, test, "", testimpact.Levels{}, nil, apart + readers, own},
		{"the landing changed it too", "golden.txt", 'M', 'M', nil, test, "", testimpact.Levels{}, nil, apart + readers, own},
		{"the landing brought it, and the change takes it away", "golden.txt", 'M', 'A', nil, test, "", testimpact.Levels{}, nil, apart + readers, own},
		{"the landing took it away, and the change brings it back", "golden.txt", 'M', 'D', nil, test, "", testimpact.Levels{}, nil, apart + readers, own},
		{"the landing changed it alone", "golden.txt", 'M', 'M', nil, nil, "", testimpact.Levels{}, nil, readers, ""},
		{
			"it stands for another file of the package", "golden.txt", 'M', 0,
			map[string]string{"kit/more_test.go": embedsMore("more.txt"), "kit/more.txt": "one\n"}, test, "more.txt", testimpact.Levels{}, nil,
			apart + readers + ", kit TestMore", own,
		},
		{
			"the landing changed what a test runs, and one of another package", "golden.txt", 'M', 0, nil, code, "", testimpact.Levels{},
			[]string{"TestDirect", "TestThrough"}, apart + readers, ran,
		},
		{
			"the package's own code embeds it too, and no test ran any", "golden.txt", 'M', 0,
			map[string]string{"kit/own.go": "package kit\n\nimport _ \"embed\"\n\n//go:embed golden.txt\nvar own string\n"}, test, "", testimpact.Levels{},
			[]string{"TestApart", "TestDirect", "TestRun", "TestThrough"}, apart + readers, own,
		},
		{
			"a Go file in testdata", "testdata/more.go", 'M', 0,
			map[string]string{"kit/more_test.go": embedsMore("testdata"), "kit/testdata/more.go": "package more\n"}, test, "", testimpact.Levels{}, nil,
			apart + "kit TestMore", own,
		},
		{
			"a Go file of the package", "more.go", 'M', 0,
			map[string]string{"kit/more_test.go": embedsMore("*.go"), "kit/more.go": "package kit\n"}, test, "", testimpact.Levels{}, nil,
			"kit TestMore", "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := seenInput(fixtureConfig(t), seenPackage(c.files), c.file, c.status, c.idle...)
			in.Levels = c.levels
			trees := in.Source.(source)
			for file, body := range c.before {
				trees.old["libs/"+file] = body
				in.Since = append(in.Since, testimpact.Change{Path: "libs/" + file, Status: 'M'})
			}
			if c.landed != 0 {
				in.Since = append(in.Since, testimpact.Change{Path: "libs/kit/" + c.file, Status: c.landed})
			}
			if c.also != "" {
				trees.old["libs/kit/"+c.also] = "another text\n"
				in.Changes = append(in.Changes, testimpact.Change{Path: "libs/kit/" + c.also, Status: 'M'})
			}
			if strings.HasSuffix(c.file, ".go") {
				trees.old["libs/kit/"+c.file] = trees.updated["libs/kit/"+c.file] + "\nconst before = 1\n"
			}
			if c.status == 'M' && c.landed == 'A' {
				delete(trees.old, "libs/kit/"+c.file)
				delete(trees.updated, "libs/kit/"+c.file)
			}
			got, reasons := selectSeen(t, in)
			if want := slices.Sorted(strings.SplitSeq(c.want, ", ")); !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q", got, want)
			}
			why := ""
			if c.old != "" {
				why = "its record is older than the code it runs (" + c.old + ", since the map's commit), and the change touches libs/kit/" + c.file + ", which reaches a test by what its record says it opened"
			}
			if reasons["kit TestApart"] != why {
				t.Errorf("the reasons of TestApart = %q, want %q", reasons["kit TestApart"], why)
			}
		})
	}
}

// All that a file which no test reads can break is the build of the test
// binary, which each of its tests shows: the cheapest runs, and none beside
// the readers of another variable that takes the file.
func TestAFileATestFileEmbedsThatNoTestReadsPicksTheCheapestTestOfItsPackage(t *testing.T) {
	t.Parallel()
	unread := strings.NewReplacer("_ = text", "", "check(t)", "").Replace(seenTest) + "\nfunc TestQuick(t *testing.T) {}\n"
	with := func(file, body string) map[string]string {
		return map[string]string{"kit/kit_test.go": unread, "kit/" + file: body}
	}
	const reason = "a test of libs/kit, whose test binary alone links text of libs/kit/kit_test.go, whose patterns take libs/kit/golden.txt, which changed: no test reads it, but it may break the build of the binary, in every test of it alike: the cheapest test of its binary"
	cases := []struct {
		name  string
		files map[string]string
		// want are the picks, and reason the reasons of TestQuick.
		want, reason string
	}{
		{"only a helper that no test calls names it", with("kit_test.go", unread), "kit TestQuick", reason},
		{"only a benchmark names it", with("bench_test.go", "package kit\n\nimport \"testing\"\n\nfunc BenchmarkText(b *testing.B) { _ = text }\n"), "kit TestQuick", reason},
		{"only a test of another build names it", with("more_test.go", "//go:build another\n\npackage kit\n\nimport \"testing\"\n\nfunc TestMore(t *testing.T) { _ = text }\n"), "kit TestQuick", reason},
		{"tests read another variable that takes the file", with("more_test.go", "package kit\n\nimport (\n\t\"embed\"\n\t\"testing\"\n)\n\n//go:embed *.txt\nvar all embed.FS\n\nfunc TestAll(t *testing.T) { _ = all }\n"), "kit TestAll", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for _, status := range "MD" {
				got, reasons := selectSeen(t, seenInput(fixtureConfig(t), seenPackage(c.files), "golden.txt", byte(status)))
				if !slices.Equal(got, []string{c.want}) || reasons["kit TestQuick"] != c.reason {
					t.Errorf("the file has status %c: picked %q, TestQuick for %q, want %q, for %q", status, got, reasons["kit TestQuick"], c.want, c.reason)
				}
			}
		})
	}
}

// Where Go's rules do not tell what the tests ran against, as with an imported
// map, or a Go file of the package does not parse, the rule stands as it always
// was: the file reaches the tests that executed the package.
func TestAFileATestFileEmbedsReachesTheUsersOfItsPackageWhereItsTestFilesDoNotTell(t *testing.T) {
	t.Parallel()
	imported := seenInput(fixtureConfig(t), seenPackage(nil), "golden.txt", 'M', "TestDirect")
	imported.Map.Imported = true
	for name, in := range map[string]testimpact.Input{
		"an imported map":                          imported,
		"a Go file that does not parse":            seenInput(fixtureConfig(t), seenPackage(map[string]string{"kit/other.go": "package kit\n\nfunc {\n"}), "golden.txt", 'M', "TestDirect"),
		"a test file that does not parse, neither": seenInput(fixtureConfig(t), seenPackage(map[string]string{"kit/more_test.go": "package kit\n\nfunc {\n"}), "golden.txt", 'M', "TestDirect"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, reasons := selectSeen(t, in)
			if want := []string{"app TestRun", "kit TestApart", "kit TestThrough"}; !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q", got, want)
			}
			if want := "executed the package libs/kit, one of whose //go:embed patterns takes libs/kit/golden.txt, which changed"; reasons["kit TestThrough"] != want {
				t.Errorf("the reasons of TestThrough = %q, want %q", reasons["kit TestThrough"], want)
			}
		})
	}
}

// A package whose tests the map does not hold runs them all, and the file that
// one of its test files embeds has reached them.
func TestAFileATestFileOfANewPackageEmbedsReachesItsTests(t *testing.T) {
	t.Parallel()
	files := seenPackage(map[string]string{"kit/kit_test.go": "package kit\n\nimport (\n\t\"embed\"\n\t\"testing\"\n)\n\n//go:embed *.go\nvar sources embed.FS\n\nfunc TestNew(t *testing.T) { New() }\n"})
	old := maps.Clone(files)
	old["libs/kit/kit.go"] = "// The kit.\n" + old["libs/kit/kit.go"]
	plan := selectPlan(t, testimpact.Input{
		Config: fixtureConfig(t),
		Map: testimpact.Build("c0", "libs", nil, []testimpact.Recorded{{Test: testimpact.Test{Package: "libs/app", Name: "TestRun", Passed: true}}}, map[string]testimpact.Package{
			"libs/app": {Imports: []string{"libs/kit"}},
			"libs/kit": {Patterns: []string{"*.go"}},
		}),
		Tests:   map[string][]string{"libs/app": {"TestRun"}, "libs/kit": {"TestNew"}},
		Source:  source{old: old, updated: files},
		Changes: []testimpact.Change{{Path: "libs/kit/kit.go", Status: 'M'}},
	})
	if got, _ := picked(plan); !slices.Equal(got, []string{"TestNew"}) || len(plan.Unreached) > 0 {
		t.Errorf("picked %q, and %q reach no test, want TestNew, and every file to reach one", got, plan.Unreached)
	}
}

// A package of benchmarks alone has no test that the file could reach.
func TestAFileThatAPackageOfBenchmarksEmbedsReachesNoTest(t *testing.T) {
	t.Parallel()
	files := seenPackage(map[string]string{"kit/kit_test.go": "package kit\n\nimport (\n\t_ \"embed\"\n\t\"testing\"\n)\n\n//go:embed golden.txt\nvar text string\n\nfunc BenchmarkText(b *testing.B) { _ = text }\n"})
	plan := selectPlan(t, seenInput(fixtureConfig(t), files, "golden.txt", 'M'))
	if got, _ := picked(plan); len(got) > 0 || !slices.Equal(plan.Unreached, []string{"libs/kit/golden.txt"}) {
		t.Errorf("picked %q, and %q reach no test, want no test, and the file to reach none", got, plan.Unreached)
	}
}

// The test files of a package may hold hundreds of //go:embed directives, and a
// change may touch hundreds of files that one of them takes. A selection reads
// each test file once, follows only the directives that take a changed file, and
// each of these once. The test counts what the process allocates, so no other may
// run beside it: it is not parallel.
func TestTheDirectivesOfTestFilesAreFollowedOnceAndOnlyForTheFilesThatChanged(t *testing.T) {
	const count = 400
	// cost is what a selection allocates for so many changed files, in a package
	// whose test file holds as many declarations as count says.
	cost := func(changed int, decl func(at int) string) float64 {
		body := "package kit\n\nimport (\n\t\"embed\"\n\t\"testing\"\n)\n"
		for at := range count {
			body += "\n" + decl(at) + "\n"
		}
		in := seenInput(fixtureConfig(t), seenPackage(map[string]string{"kit/kit_test.go": body}), "golden.txt", 'M')
		for at := 1; at < changed; at++ {
			in.Changes = append(in.Changes, testimpact.Change{Path: fmt.Sprintf("libs/kit/golden%d.txt", at), Status: 'M'})
		}
		// With its levels named, selectPlan selects once.
		in.Levels = widestByName
		asked := map[string]int{}
		in.Source = countedSource{source: in.Source.(source), asked: asked}
		selectSeen(t, in)
		if n := asked["new libs/kit/kit_test.go"]; n != 1 {
			t.Errorf("a selection reads the test file %d times, want once", n)
		}
		return testing.AllocsPerRun(1, func() { selectSeen(t, in) })
	}
	// read declares a variable of its own below the directive, and a test of it.
	read := func(at int, directive string) string {
		return fmt.Sprintf("//%s\nvar text%d embed.FS\n\nfunc TestText%d(t *testing.T) { _ = text%d }", directive, at, at, at)
	}
	rest := func(directive func(at int) string) func(at int) string {
		return func(at int) string {
			if at == 0 {
				return read(at, "go:embed golden*.txt")
			}
			return read(at, directive(at))
		}
	}
	helpers := func(at int) string {
		if at == 0 {
			return read(at, "go:embed golden*.txt")
		}
		return fmt.Sprintf("func helper%d() embed.FS { return text0 }", at)
	}
	one := cost(1, rest(func(int) string { return " none" }))
	for _, c := range []struct {
		name string
		// got is held against twice than.
		got, than float64
	}{
		{"other directives take other files", cost(1, rest(func(at int) string { return fmt.Sprintf("go:embed other%d.txt", at) })), one},
		{"other directives take the file too", cost(1, rest(func(int) string { return "go:embed golden.txt" })), one},
		{"more files of one directive change", cost(40, helpers), cost(1, helpers)},
	} {
		if c.got > 2*c.than {
			t.Errorf("%s: a selection makes %.0f allocations, want at most twice %.0f", c.name, c.got, c.than)
		}
	}
}
