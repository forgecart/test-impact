// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/sumdb/dirhash"
)

// Four causes for which tests ran that a change could not break, each as a
// workspace held against the go command (realWorkspace): the plan picks the
// tests that fail, and none beside those that may.

// calls is a test file of a package with one test, which wants what a call
// returns.
func calls(pkg, imports, name, call, want string) string {
	return "package " + pkg + "\n\nimport (\n" + imports + "\t\"testing\"\n)\n\nfunc " + name + "(t *testing.T) {\n\tif got := " + call + "; got != " + want + " {\n\t\tt.Fatal(got)\n\t}\n}\n"
}

// libsImport is an import line of a package of the module libs.
func libsImport(pkg string) string { return "\t\"" + fixturePrefix + "libs/" + pkg + "\"\n" }

// A test file that lands in a folder of test files brings no package, so an
// older record of a test elsewhere holds for a change below that folder. The
// first file that another package can call does, whatever lay there before: a
// test whose code a landing had call it executes it now, and no record says so.
func TestAFolderOfTestFilesIsNoPackageThatCame(t *testing.T) {
	t.Parallel()
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/shop/shop.go":        "package shop\n\nfunc Price() int { return 1 }\n",
		"libs/shop/shop_test.go":   calls("shop", "", "TestShop", "Price()", "1"),
		"libs/check/check_test.go": calls("check", "", "TestCheck", "1", "1"),
		// Another job runs these with a tag of their own: the map holds none.
		"libs/whole/whole_test.go":      "//go:build whole\n\n" + calls("whole", "", "TestWhole", "1", "1"),
		"libs/whole/testdata/README.md": "a\n",
		"libs/tool/gen.go":              "//go:build ignore\n\npackage main\n\nfunc main() {}\n",
		"libs/other/other_windows.go":   "package other\n\nfunc One() int { return 1 }\n",
	})
	w := newRealWorkspace(t, files)
	first := w.git("rev-parse", "HEAD")
	recorded := w.record()
	// Every landing changes the code that TestShop executed.
	calling := func(pkg string) string {
		return "package shop\n\nimport \"" + fixturePrefix + "libs/" + pkg + "\"\n\nfunc Price() int { return " + pkg + ".One() }\n"
	}
	one := func(pkg, value string) string {
		return "package " + pkg + "\n\nfunc One() int { return " + value + " }\n"
	}
	for _, c := range []struct {
		name           string
		landed, change map[string]string
		breaks         []string
	}{
		{
			"a test file lands in a folder of test files, and the change is to their data",
			map[string]string{"libs/whole/more_test.go": "//go:build whole\n\npackage whole\n\nconst more = 1\n", "libs/shop/shop.go": "package shop\n\nfunc Price() int { return 2 - 1 }\n"},
			map[string]string{"libs/whole/testdata/README.md": "b\n"},
			nil,
		},
		{
			"a folder of test files gets its first other file, which a landing calls",
			map[string]string{"libs/check/one.go": one("check", "1"), "libs/shop/shop.go": calling("check")},
			map[string]string{"libs/check/one.go": one("check", "2")},
			[]string{"libs/shop TestShop"},
		},
		{
			"a folder that held a program that no build takes does",
			map[string]string{"libs/tool/one.go": one("tool", "1"), "libs/shop/shop.go": calling("tool")},
			map[string]string{"libs/tool/one.go": one("tool", "2")},
			[]string{"libs/shop TestShop"},
		},
		{
			"the program is made a package by an edit",
			map[string]string{"libs/tool/gen.go": one("tool", "1"), "libs/shop/shop.go": calling("tool")},
			map[string]string{"libs/tool/gen.go": one("tool", "2")},
			[]string{"libs/shop TestShop"},
		},
		{
			"the program is edited and stays one, beside a landing elsewhere",
			map[string]string{"libs/tool/gen.go": "//go:build ignore\n\npackage main\n\nfunc main() { println() }\n", "libs/shop/shop.go": "package shop\n\nfunc Price() int { return 3 - 2 }\n"},
			map[string]string{"libs/tool/gen.go": "//go:build ignore\n\npackage main\n\nfunc main() { print() }\n"},
			nil,
		},
		{
			"a folder that held a file for another system does",
			map[string]string{"libs/other/one_linux.go": one("other", "1"), "libs/shop/shop.go": calling("other")},
			map[string]string{"libs/other/one_linux.go": one("other", "2")},
			[]string{"libs/shop TestShop"},
		},
	} {
		w.git("reset", "-q", "--hard", first)
		base := w.commit(c.landed)
		w.holds(c.name, c.change, w.results(), recorded, base, c.breaks, c.breaks)
	}
}

// A landing rewrites TestUse, which calls Load now. What it executes for the
// first time is no function that a test executes in one run and not in another,
// so a change to one of them picks the tests that executed it alone. The same
// landing sees the background pass of Tick fire, which TestUse called before and
// which did not fire then: that function keeps its mark, for the test that did
// not see it fire breaks with it too.
func TestAMarkThatOnlyARewrittenTestMadeGoes(t *testing.T) {
	t.Parallel()
	cat := func(check, sweep string) string {
		return "package cat\n\nimport \"os\"\n\nfunc Name() string { return \"cat\" }\n\nfunc Load() int { return check() }\n\nfunc check() int { return " + check + " }\n\n" +
			// The switch lies beside the workspace: no change is to it.
			"func Tick() int {\n\tif _, err := os.Stat(\"../../../fire\"); err != nil {\n\t\treturn 1\n\t}\n\treturn sweep()\n}\n\nfunc sweep() int { return " + sweep + " }\n"
	}
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/cat/cat.go":         cat("1", "1"),
		"libs/cat/cat_test.go":    calls("cat", "", "TestLoad", "Load()", "1"),
		"libs/use/use_test.go":    calls("use", libsImport("cat"), "TestUse", "cat.Tick()", "1"),
		"libs/name/name_test.go":  calls("name", libsImport("cat"), "TestName", "cat.Name()", "\"cat\""),
		"libs/later/pass_test.go": calls("later", libsImport("cat"), "TestPass", "cat.Tick()", "1"),
	})
	w := newRealWorkspace(t, files)
	recorded := w.record()
	fire := filepath.Join(w.dir, "fire")
	if err := os.WriteFile(fire, nil, 0o600); err != nil {
		t.Fatalf("have the pass fire: %v", err)
	}
	next, picks := w.land(map[string]string{"libs/use/use_test.go": calls("use", libsImport("cat"), "TestUse", "cat.Tick()+cat.Load()", "2")}, recorded)
	if want := "libs/use TestUse"; strings.Join(picks, ", ") != want {
		t.Fatalf("the landing records %q, want %q", picks, want)
	}
	before, base := w.results(), w.git("rev-parse", "HEAD")
	loads := []string{"libs/cat TestLoad", "libs/use TestUse"}
	w.holds("a function that the rewritten test calls now", map[string]string{"libs/cat/cat.go": cat("3", "1")}, before, next, base, loads, loads)
	w.holds("the pass that fired in one recording", map[string]string{"libs/cat/cat.go": cat("1", "3")}, before, next, base,
		[]string{"libs/later TestPass", "libs/use TestUse"}, []string{"libs/cat TestLoad", "libs/later TestPass", "libs/name TestName", "libs/use TestUse"})
}

// A changed text that a package embeds reaches the tests that read it, in the
// version of the package that was recorded or in the one the change makes, also
// where a Go file of the package changed beside it.
func TestAMessageBesideAChangeOfItsPackageReachesItsReaders(t *testing.T) {
	t.Parallel()
	text := func(read, version string) string {
		return "package text\n\nimport \"embed\"\n\n//go:embed texts\nvar texts embed.FS\n\nfunc Text(name string) string {\n\tbody, _ := texts.ReadFile(\"texts/\" + name)\n\treturn string(body)\n}\n\n" + read + "func Version() int { return " + version + " }\n\nfunc Plain() string { return \"plain\" }\n"
	}
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/text/text.go":        text("", "1"),
		"libs/text/texts/a":        "a",
		"libs/text/text_test.go":   calls("text", "", "TestText", "Text(\"a\")", "\"a\""),
		"libs/shop/shop.go":        "package shop\n\nimport \"" + fixturePrefix + "libs/text\"\n\nfunc Title() string { return text.Text(\"a\") }\n\nfunc Kind() string { return text.Plain() }\n",
		"libs/shop/shop_test.go":   calls("shop", "", "TestTitle", "Title()", "\"a\""),
		"libs/shop/kind_test.go":   calls("shop", "", "TestKind", "Kind()", "\"plain\""),
		"libs/text/plain_test.go":  calls("text", "", "TestPlain", "Plain()", "\"plain\""),
		"libs/text/number_test.go": calls("text", "", "TestVersion", "Version()", "1"),
	})
	w := newRealWorkspace(t, files)
	base, before, recorded := w.git("rev-parse", "HEAD"), w.results(), w.record()
	reads := []string{"libs/shop TestTitle", "libs/text TestText"}
	all := []string{"libs/shop TestTitle", "libs/text TestText", "libs/text TestVersion"}
	w.holds("a function beside the reader changed", map[string]string{"libs/text/texts/a": "b", "libs/text/text.go": text("", "2 - 1")}, before, recorded, base, reads, all)
	// Whole reads the texts in the changed version alone, and Plain calls it.
	whole := strings.Replace(text("func whole() string {\n\tbody, _ := texts.ReadFile(\"texts/a\")\n\treturn string(body)\n}\n\n", "1"), "{ return \"plain\" }", "{ return \"plain\"[:4] + map[string]string{\"a\": \"n\", \"b\": \"m\"}[whole()] }", 1)
	w.holds("a reader came with the change", map[string]string{"libs/text/texts/a": "b", "libs/text/text.go": whole}, before, recorded, base,
		[]string{"libs/shop TestKind", "libs/shop TestTitle", "libs/text TestPlain", "libs/text TestText"}, []string{"libs/shop TestKind", "libs/shop TestTitle", "libs/text TestPlain", "libs/text TestText"})
}

// download puts version 1.0.0 of a module into the module cache of the
// workspace, as go mod download leaves it, and returns the lines that a go.sum
// has for it.
func (w *realWorkspace) download(module string, files map[string]string) string {
	w.t.Helper()
	const version = "v1.0.0"
	mod := "module " + module + "\n\ngo 1.27\n"
	cache := filepath.Join(w.dir, "gomodcache")
	dir := filepath.Join(cache, filepath.FromSlash(module)+"@"+version)
	write := func(file, text string) {
		w.t.Helper()
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			w.t.Fatalf("write the module cache: %v", err)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			w.t.Fatalf("write the module cache: %v", err)
		}
	}
	write(filepath.Join(dir, "go.mod"), mod)
	for name, text := range files {
		write(filepath.Join(dir, filepath.FromSlash(name)), text)
	}
	sum, err := dirhash.HashDir(dir, module+"@"+version, dirhash.Hash1)
	if err != nil {
		w.t.Fatalf("sum a module: %v", err)
	}
	modSum, err := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(mod)), nil })
	if err != nil {
		w.t.Fatalf("sum a module file: %v", err)
	}
	download := filepath.Join(cache, "cache", "download", filepath.FromSlash(module), "@v", version)
	write(download+".mod", mod)
	write(download+".info", `{"Version":"`+version+`"}`)
	write(download+".ziphash", sum)
	return fmt.Sprintf("%s %s %s\n%s %s/go.mod %s\n", module, version, sum, module, version, modSum)
}

// A first import of a package outside the workspace reaches the tests of a
// binary by what the package, and all it brings, does when a process starts, by
// what starts later for it, and by the module it adds to those of the binary.
func TestAFirstImportOfAnOutsidePackagePicksTheTestsItBreaks(t *testing.T) {
	t.Parallel()
	const (
		quiet = "example.org/quiet"
		loud  = "example.org/loud"
	)
	a := func(importPath, value string) string {
		return "package a\n\nimport \"" + importPath + "\"\n\nfunc A() string { return \"a\" + " + value + " }\n"
	}
	early := func(imports string) string {
		return "package early\n\nimport (\n" + libsImport("conf") + imports + ")\n\nvar mode = conf.Mode\n\nfunc Mode() string { return mode }\n"
	}
	user := calls("user", libsImport("a")+"\t\"os\"\n", "TestUser", "a.B()+os.Getenv(\"LOUD\")", "\"b\"")
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/a/a.go":            "package a\n\nfunc A() string { return \"a\" }\n",
		"libs/a/b.go":            "package a\n\nfunc B() string { return \"b\" }\n",
		"libs/a/a_test.go":       calls("a", "", "TestA", "A()", "\"a\""),
		"libs/user/user_test.go": user,
		"libs/user/slow_test.go": "package user\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlow(t *testing.T) { time.Sleep(time.Second) }\n",
		"libs/mods/mods_test.go": calls("mods", libsImport("a")+"\t\"runtime/debug\"\n", "TestModules", "len(modules())", "0") + "\nfunc modules() []*debug.Module {\n\ta.B()\n\tinfo, _ := debug.ReadBuildInfo()\n\treturn info.Deps\n}\n",
		// libs/z sets conf.Mode when it starts, and libs/early reads it before.
		"libs/conf/conf.go":    "package conf\n\nvar Mode = \"plain\"\n",
		"libs/early/early.go":  early(""),
		"libs/z/z.go":          "package z\n\nimport \"" + fixturePrefix + "libs/conf\"\n\nfunc init() { conf.Mode = \"set\" }\n",
		"libs/order/o_test.go": calls("order", libsImport("early")+strings.Replace(libsImport("z"), "\t", "\t_ ", 1), "TestOrder", "early.Mode()", "\"plain\""),
	})
	w := newRealWorkspace(t, files)
	sums := w.download(quiet, map[string]string{"quiet.go": "package quiet\n\nimport \"errors\"\n\nvar Err = errors.New(\"quiet\")\n\nconst None = \"\"\n\nconst Some = \"some\"\n"}) +
		w.download(loud, map[string]string{"loud.go": "package loud\n\nimport _ \"" + loud + "/low\"\n\nconst None = \"\"\n", "low/low.go": "package low\n\nimport \"os\"\n\nfunc init() { os.Setenv(\"LOUD\", \"loud\") }\n"})
	base := w.commit(map[string]string{"libs/go.mod": files["libs/go.mod"] + "\nrequire (\n\t" + quiet + " v1.0.0\n\t" + loud + " v1.0.0\n)\n", "libs/go.sum": sums})
	before, recorded := w.results(), w.record()
	const testA, testModules, testOrder, testSlow, testUser = "libs/a TestA", "libs/mods TestModules", "libs/order TestOrder", "libs/user TestSlow", "libs/user TestUser"
	for _, c := range []struct {
		name          string
		change        map[string]string
		breaks, picks []string
	}{
		{"a package that does nothing at start", map[string]string{"libs/a/a.go": a(quiet, "quiet.Some")}, []string{testA, testModules}, []string{testA, testModules}},
		{"go/build, which only makes values of its own", map[string]string{"libs/a/a.go": a("go/build", "build.Default.Compiler")}, []string{testA}, []string{testA, testModules, testUser}},
		{"a package that brings one with an init function", map[string]string{"libs/a/a.go": a(loud, "loud.None")}, []string{testModules, testUser}, []string{testA, testModules, testSlow, testUser}},
		{"an importer that reads what another package changes at start", map[string]string{"libs/early/early.go": early("\t_ \"" + quiet + "\"\n")}, []string{testOrder}, []string{testOrder}},
		{"an import of a test file", map[string]string{"libs/user/user_test.go": strings.Replace(user, "\t\"os\"\n", "\t\""+quiet+"\"\n\t\"os\"\n", 1) + "\nfunc TestNew(t *testing.T) { t.Log(quiet.Some) }\n"}, nil, []string{"libs/user TestNew"}},
	} {
		w.holds(c.name, c.change, before, recorded, base, c.breaks, c.picks)
	}
	// The plan may run where the module was not downloaded: then nothing says
	// what the package does.
	w.commit(map[string]string{"libs/a/a.go": a(quiet, "quiet.None")})
	if err := os.RemoveAll(filepath.Join(w.dir, "gomodcache", "example.org", "quiet@v1.0.0")); err != nil {
		t.Fatalf("remove the module: %v", err)
	}
	if got, want := w.picks(recorded, base), []string{testA, testModules, testSlow, testUser}; !slices.Equal(got, want) {
		t.Errorf("without the source: the plan picks %q, want %q", got, want)
	}
}
