// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

//go:build linux

package main

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// A landing after the recording changed code, data and tests, each with what
// rests on it. A change that takes one of them back reads there as the map's
// commit does: held against that commit alone it did nothing, and the test
// that the landing had come to rest on what is gone fails.
func TestWhatAChangeTakesBackOfALandingPicksTheTestsItBreaks(t *testing.T) {
	t.Parallel()
	const lib = fixturePrefix + "libs/"
	// source is a Go file of the package clause given, with its imports.
	source := func(clause, body string, paths ...string) string {
		text := "package " + clause + "\n\nimport (\n"
		for _, path := range paths {
			text += "\t\"" + path + "\"\n"
		}
		return text + ")\n" + body
	}
	// equal is a test file with one test, that holds got to want.
	equal := func(clause, test, got, want string, paths ...string) string {
		return source(clause, "\nfunc "+test+"(t *testing.T) {\n\tif got := "+got+"; got != "+want+" {\n\t\tt.Fatal(got)\n\t}\n}\n", append([]string{"testing"}, paths...)...)
	}
	kind := func(method string) string {
		return source("code", "\ntype Kind int\n"+method+"\nfunc Name(k Kind) string { return fmt.Sprint(k) }\n", "fmt")
	}
	steps := func(first, second string) string {
		return "package code\n\nfunc Steps(n int) int {\n\tif n == 1 {\n\t\treturn " + first + "\n\t}\n\treturn " + second + "\n}\n"
	}
	entries := func(dir string) string { return "len(entries(\"testdata/" + dir + "\"))" }
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		"libs/rate/rate.go":      "package rate\n\nfunc Rate() int { return 1 }\n\nfunc Fee() int { return 1 }\n",
		"libs/rate/rate_test.go": equal("rate", "TestFee", "Fee()", "1"),
		// Total asked for the rate when it was recorded, Sum did not.
		"libs/total/total.go":       source("total", "\nfunc Total() int { return 10 * rate.Rate() }\n", lib+"rate"),
		"libs/total/total_test.go":  source("total", "\nfunc TestTotal(t *testing.T) {\n\tif Total() == 0 {\n\t\tt.Fatal()\n\t}\n}\n", "testing"),
		"libs/sum/sum.go":           "package sum\n\nfunc Sum() int { return 3 }\n",
		"libs/sum/sum_test.go":      equal("sum", "TestSum", "Sum()", "3"),
		"libs/hook/hook.go":         source("hook", "\nfunc init() { reg.Add(\"a\") }\n", lib+"reg"),
		"libs/hook/hook_test.go":    equal("hook", "TestHook", "reg.Names()[0]", `"a"`, lib+"reg"),
		"libs/code/half.go":         "package code\n\nfunc Half() int { return 1 }\n",
		"libs/code/half_test.go":    equal("code", "TestHalf", "Half()", "1"),
		"libs/code/limit.go":        "package code\n\nconst limit = 1\n\nfunc Max() int { return limit }\n",
		"libs/code/limit_test.go":   equal("code", "TestMax", "Max()", "1"),
		"libs/code/kind.go":         kind(""),
		"libs/code/kind_test.go":    equal("code", "TestName", "Name(1)", `"1"`),
		"libs/code/get.go":          "package code\n\nfunc Get() int { return 1 }\n",
		"libs/code/get_test.go":     equal("code", "TestGet", "Get()", "want()"),
		"libs/code/want_test.go":    "package code\n\nfunc want() int { return 1 }\n",
		"libs/code/show_test.go":    source("code", "\nfunc ExampleGet() {\n\tfmt.Println(Get())\n\t// Output: 1\n}\n", "fmt"),
		"libs/code/steps.go":        steps("1", "2"),
		"libs/code/first_test.go":   equal("code", "TestFirst", "Steps(1)", "1"),
		"libs/code/second_test.go":  equal("code", "TestSecond", "Steps(2)", "2"),
		"libs/code/top.go":          "package code\n\nfunc Top() int { return 1 }\n",
		"libs/code/top_test.go":     equal("code", "TestTop", "Top()", "1"),
		"libs/code/plain.go":        "package code\n\n// Plain is one.\nfunc Plain() int { return 1 }\n",
		"libs/code/plain_test.go":   equal("code", "TestPlain", "Plain()", "1"),
		"libs/data/data.go":         "package data\n\nimport (\n\t_ \"embed\"\n\t\"os\"\n)\n\n//go:embed text.txt\nvar text string\n\nfunc Text() string { return text }\n\nfunc entries(dir string) []os.DirEntry {\n\tlist, _ := os.ReadDir(dir)\n\treturn list\n}\n\nfunc read(file string) string {\n\tbody, _ := os.ReadFile(file)\n\treturn string(body)\n}\n",
		"libs/data/text.txt":        "a",
		"libs/data/text_test.go":    equal("data", "TestText", "Text()", `"a"`),
		"libs/data/testdata/in":     "a",
		"libs/data/in_test.go":      equal("data", "TestIn", "read(\"testdata/in\")", `"a"`),
		"libs/data/testdata/came/1": "1", "libs/data/testdata/went/1": "1", "libs/data/testdata/went/2": "2",
		"libs/data/came_test.go": equal("data", "TestCame", entries("came"), "1"),
		"libs/data/went_test.go": equal("data", "TestWent", entries("went"), "2"),
	})
	w := newRealWorkspace(t, files)
	recorded := maps.Clone(files)
	file := w.record()
	landed := map[string]string{
		"libs/rate/rate.go":         "package rate\n\nfunc Rate() int { return 2 }\n\nfunc Fee() int { return 1 }\n",
		"libs/total/total.go":       source("total", "\nfunc Total() int { return 10 / (rate.Rate() - 1) }\n", lib+"rate"),
		"libs/sum/sum.go":           source("sum", "\nfunc Sum() int { return 3 / (rate.Rate() - 1) }\n", lib+"rate"),
		"libs/hook/hook.go":         source("hook", "\nfunc init() { reg.Add(\"b\") }\n", lib+"reg"),
		"libs/hook/hook_test.go":    equal("hook", "TestHook", "reg.Names()[0]", `"b"`, lib+"reg"),
		"libs/code/half.go":         "package code\n\nfunc Half() int { return 2 }\n",
		"libs/code/half_test.go":    equal("code", "TestHalf", "Half()", "2"),
		"libs/code/limit.go":        "package code\n\nconst limit = 2\n\nfunc Max() int { return limit }\n",
		"libs/code/limit_test.go":   equal("code", "TestMax", "Max()", "2"),
		"libs/code/kind.go":         kind("\nfunc (Kind) String() string { return \"one\" }\n"),
		"libs/code/kind_test.go":    equal("code", "TestName", "Name(1)", `"one"`),
		"libs/code/get.go":          "package code\n\nfunc Get() int { return 2 }\n",
		"libs/code/want_test.go":    "package code\n\nfunc want() int { return 2 }\n",
		"libs/code/show_test.go":    strings.Replace(files["libs/code/show_test.go"], "Output: 1", "Output: 2", 1),
		"libs/code/steps.go":        steps("10", "20"),
		"libs/code/first_test.go":   equal("code", "TestFirst", "Steps(1)", "10"),
		"libs/code/second_test.go":  equal("code", "TestSecond", "Steps(2)", "20"),
		"libs/code/top.go":          "package code\n\nconst top = 2\n\nfunc Top() int { return top }\n",
		"libs/code/top_test.go":     equal("code", "TestTop", "Top()", "2"),
		"libs/code/plain.go":        "package code\n\n// Plain is one and stays one.\nfunc Plain() int { return 1 }\n",
		"libs/data/text.txt":        "b",
		"libs/data/text_test.go":    equal("data", "TestText", "Text()", `"b"`),
		"libs/data/testdata/in":     "b",
		"libs/data/in_test.go":      equal("data", "TestIn", "read(\"testdata/in\")", `"b"`),
		"libs/data/testdata/came/2": "2", "libs/data/testdata/went/2": "",
		"libs/data/came_test.go": equal("data", "TestCame", entries("came"), "2"),
		"libs/data/went_test.go": equal("data", "TestWent", entries("went"), "1"),
	}
	base := w.commit(landed)
	before := w.results()
	// back is a change that takes files back to the map's commit: "" for one
	// that the landing brought.
	back := func(names ...string) map[string]string {
		change := map[string]string{}
		for _, name := range names {
			change[name] = recorded[name]
		}
		return change
	}
	// reached are the tests that the landing reached: their records are older
	// than the code they run.
	reached := []string{
		"libs/code ExampleGet", "libs/code TestFirst", "libs/code TestGet", "libs/code TestHalf", "libs/code TestMax", "libs/code TestName", "libs/code TestSecond", "libs/code TestTop",
		"libs/data TestCame", "libs/data TestIn", "libs/data TestText", "libs/data TestWent", "libs/hook TestHook", "libs/sum TestSum", "libs/total TestTotal",
	}
	w.holds("a function that others came to rest on", back("libs/rate/rate.go"), before, file, base, []string{"libs/sum TestSum", "libs/total TestTotal"}, reached)
	w.holds("what the landing changed, and not its tests",
		back("libs/code/half.go", "libs/code/limit.go", "libs/code/kind.go", "libs/hook/hook.go", "libs/data/text.txt", "libs/data/testdata/in", "libs/data/testdata/came/2", "libs/data/testdata/went/2"),
		before, file, base,
		[]string{"libs/code TestHalf", "libs/code TestMax", "libs/code TestName", "libs/data TestCame", "libs/data TestIn", "libs/data TestText", "libs/data TestWent", "libs/hook TestHook"}, reached)
	w.holds("the tests, and not what the landing changed", back("libs/code/half_test.go", "libs/code/want_test.go", "libs/code/show_test.go"), before, file, base,
		[]string{"libs/code ExampleGet", "libs/code TestGet", "libs/code TestHalf"}, []string{"libs/code ExampleGet", "libs/code TestGet", "libs/code TestHalf"})
	w.holds("one part of a function, and another changed", map[string]string{"libs/code/steps.go": steps("1", "30")}, before, file, base,
		[]string{"libs/code TestFirst", "libs/code TestSecond"}, reached)
	// The tree is the recorded one again, so no record is older than its code.
	// Of the tests reached, the last two are left out: the change holds nothing
	// of their packages but code that they executed.
	w.holds("the landing as a whole", back(slices.Collect(maps.Keys(landed))...), before, file, base, nil, reached[:len(reached)-2])
	// Nothing of the landing is gone, but for a comment: the records are
	// trusted, and code that names what it brought is followed by name.
	w.holds("what the landing left alone, and what it brought", map[string]string{
		"libs/rate/rate.go":  "package rate\n\nfunc Rate() int { return 2 }\n\nfunc Fee() int { return 3 }\n",
		"libs/code/top.go":   "package code\n\nconst top = 3\n\nfunc Top() int { return top }\n",
		"libs/code/plain.go": recorded["libs/code/plain.go"],
	}, before, file, base, []string{"libs/code TestTop", "libs/rate TestFee"}, []string{"libs/code TestTop", "libs/rate TestFee"})
}

// A landing lowers the module's go line and changes a function with it, for a
// variable of a loop is one for all of its rounds then. The go line makes no
// record older. A change that takes the function's file back as a whole breaks
// its test all the same, which passed with that text when it was recorded.
func TestAFileThatIsBackUnderAnotherGoLinePicksTheTestItBreaks(t *testing.T) {
	t.Parallel()
	const file, module, apart = "libs/loop/loop.go", "libs/go.mod", "libs/apart/apart.go"
	sum := func(round string) string {
		return "package loop\n\nfunc Sum() (sum int) {\n\tvar made []func() int\n\tfor i := 0; i < 3; i++ {" + round + "\n\t\tmade = append(made, func() int { return i })\n\t}\n\tfor _, one := range made {\n\t\tsum += one()\n\t}\n\treturn sum\n}\n"
	}
	files := reachedModule("")
	maps.Copy(files, map[string]string{
		file:                       sum(""),
		"libs/loop/loop_test.go":   "package loop\n\nimport \"testing\"\n\nfunc TestSum(t *testing.T) {\n\tif got := Sum(); got != 3 {\n\t\tt.Fatal(got)\n\t}\n}\n",
		apart:                      "package apart\n\nfunc One() int { return 1 }\n",
		"libs/apart/apart_test.go": "package apart\n\nimport \"testing\"\n\nfunc TestOne(t *testing.T) { _ = One() }\n",
	})
	w := newRealWorkspace(t, files)
	recorded := w.record()
	base := w.commit(map[string]string{file: sum("\n\t\ti := i"), module: strings.Replace(files[module], "go 1.27", "go 1.21", 1)})
	w.holds("the function alone", map[string]string{file: files[file]}, w.results(), recorded, base, []string{"libs/loop TestSum"}, []string{"libs/loop TestSum"})
}
