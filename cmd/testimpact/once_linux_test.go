// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"maps"
	"strings"
	"testing"
)

// A package's first import of one whose variable is a function that runs at its
// first call reaches the tests of the code that uses it, and so does a change
// of what the function does, whether it is a literal or a declared one by its name.
// A variable that is made of what a call returns runs that call as every process
// starts, and reaches every test that links it.
func TestAFunctionThatRunsAtItsFirstCallReachesTheTestsThatCallIt(t *testing.T) {
	t.Parallel()
	rows := func(first, start string) string {
		return "package rows\n\nimport (\n\t\"errors\"\n\t\"sync\"\n\n\t\"" + fixturePrefix + "libs/reg\"\n)\n\nvar releaseRows = sync.OnceValues(func() (int, error) {\n\tif " + first + " == 0 {\n\t\treturn 0, errors.New(\"no rows\")\n\t}\n\treturn " + first + ", nil\n})\n\n" +
			"var closing = sync.OnceFunc(" + start + ")\n\nfunc hook() func() {\n\treg.Add(\"rows\")\n\treturn nil\n}\n\nfunc Rows() int {\n\tn, _ := releaseRows()\n\treturn n\n}\n\nfunc Close() { closing() }\n"
	}
	const quiet = "func() { reg.Add(\"rows\") }"
	shop := func(imports, count string) string {
		// shop starts after all that rows waits for, so the import moves no package.
		return "package shop\n\nimport (\n\t\"errors\"\n\t\"sync\"\n\n" + libsImport("reg") + imports + ")\n\nvar ErrNone = errors.New(\"none\")\n\nvar Held sync.Mutex\n\nfunc init() { reg.Add(\"shop\") }\n\nfunc Count() int { return " + count + " }\n\nfunc Name() string { return \"shop\" }\n"
	}
	imports := libsImport("rows")
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/shop/shop.go":       shop("", "1"),
		"libs/shop/shop_test.go":  calls("shop", "", "TestCount", "Count()", "1"),
		"libs/shop/name_test.go":  calls("shop", "", "TestName", "Name()", "\"shop\""),
		"libs/desk/desk_test.go":  calls("desk", libsImport("reg")+libsImport("shop"), "TestDesk", "len(reg.Names()) + len(shop.Name())", "5"),
		"libs/rows/rows.go":       rows("1", quiet),
		"libs/rows/rows_test.go":  calls("rows", "", "TestRows", "Rows()", "1"),
		"libs/rows/other_test.go": calls("rows", "", "TestOther", "1", "1"),
	})
	w := newRealWorkspace(t, files)
	base, before, recorded := w.git("rev-parse", "HEAD"), w.results(), w.record()
	count, both := []string{"libs/shop TestCount"}, []string{"libs/rows TestRows", "libs/shop TestCount"}
	w.holds("a first import, and the function does what the test does not want",
		map[string]string{"libs/shop/shop.go": shop(imports, "rows.Rows() + 1")}, before, recorded, base, count, count)
	w.holds("a first import, and the function changed too",
		map[string]string{"libs/shop/shop.go": shop(imports, "rows.Rows()"), "libs/rows/rows.go": rows("2", quiet)}, before, recorded, base, both, both)
	w.holds("the function changed alone",
		map[string]string{"libs/rows/rows.go": rows("0", quiet)}, before, recorded, base, []string{"libs/rows TestRows"}, []string{"libs/rows TestRows"})
	every := []string{"libs/desk TestDesk", "libs/rows TestOther", "libs/rows TestRows", "libs/shop TestCount", "libs/shop TestName"}
	w.holds("a call that registers makes the function",
		map[string]string{"libs/shop/shop.go": shop(imports, "rows.Rows()"), "libs/rows/rows.go": rows("1", "hook()")}, before, recorded, base, []string{"libs/desk TestDesk"}, every)

	// adding is a file of rows whose variable holds a declared function that registers.
	adding := func(more string) string {
		return "package rows\n\nimport (\n" + libsImport("reg") + "\t\"sync\"\n)\n\nvar adding = sync.OnceValue(register)\n\nfunc register() int { return reg.Add(\"rows\") }\n" + more
	}
	w.holds("a declared function, which no test calls",
		map[string]string{"libs/shop/shop.go": shop(imports, "rows.Rows()"), "libs/rows/adding.go": adding("")}, before, recorded, base, nil, count)
	w.holds("a declared function that another variable calls as every process starts",
		map[string]string{"libs/shop/shop.go": shop(imports, "rows.Rows()"), "libs/rows/adding.go": adding("\nvar added = adding()\n")}, before, recorded, base, []string{"libs/desk TestDesk"},
		every)
	w.holds("a declared function in the place of the literal",
		map[string]string{"libs/rows/rows.go": strings.Replace(rows("1", quiet), "= sync.OnceValues(func()", "= sync.OnceValues(none)\n\nfunc none() (int, error) { return 0, nil }\n\nvar _ = sync.OnceValues(func()", 1)}, before, recorded, base,
		[]string{"libs/rows TestRows"}, []string{"libs/rows TestRows"})
}
