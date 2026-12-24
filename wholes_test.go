// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// A struct type whose declaration differs in fields that came or went, and in
// nothing else, is told apart from any other change of a type.
func TestAStructThatOnlyGainedOrLostFieldsIsTold(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		old, new string
		// want are the fields that came or went, "" for a change of the type.
		want string
	}{
		{"a field at the end", "type T struct { A int }", "type T struct { A int; B string }", "B"},
		{"a field at the start", "type T struct { A int }", "type T struct { B string; A int }", "B"},
		{"a field on the line of another", "type T struct { A, C int }", "type T struct { A, B, C int }", "B"},
		{"a field that went", "type T struct { A int; B string }", "type T struct { A int }", "B"},
		{"one that went and one that came", "type T struct { A int; B string }", "type T struct { A int; C bool }", "B C"},
		{"one that is not exported", "type T struct { A int }", "type T struct { A int; b string }", "b"},
		{"one with a tag", "type T struct { A int }", "type T struct { A int; B string `json:\"b\"` }", "B"},
		{"one of a type with parameters", "type T[E any] struct { A E }", "type T[E any] struct { A E; B int }", "B"},
		{"one of a type in a group", "type (\n\tS struct{}\n\tT struct { A int }\n)", "type (\n\tS struct{}\n\tT struct { A int; B int }\n)", "B"},
		{"one beside a type that is embedded", "type T struct { S; A int }", "type T struct { S; A, B int }", "B"},
		{"one beside a blank one", "type T struct { _ int; A int }", "type T struct { _ int; A, B int }", "B"},
		{"one and a comment", "type T struct { A int }", "type T struct {\n\t// A is one.\n\tA int\n\tB int\n}", "B"},

		{"the first field", "type T struct{}", "type T struct { A int }", ""},
		{"the last field", "type T struct { A int }", "type T struct{}", ""},
		{"every field", "type T struct { A int }", "type T struct { B int }", ""},
		{"a field that changed its type", "type T struct { A int; B int }", "type T struct { A int; B string }", ""},
		{"a field that changed its tag", "type T struct { A int; B int }", "type T struct { A int; B int `json:\"b\"` }", ""},
		{"a tag that changed beside a field that came", "type T struct { A int; B int }", "type T struct { A int; B int `json:\"b\"`; C int }", ""},
		{"one that changed its type beside one that came", "type T struct { A int; B int }", "type T struct { A int; B string; C int }", ""},
		{"an order that changed", "type T struct { A int; B int }", "type T struct { B int; A int }", ""},
		{"an order that changed beside a field that came", "type T struct { A int; B int }", "type T struct { B int; A int; C int }", ""},
		{"a field that takes the place of another", "type T struct { A, B, C int }", "type T struct { A, D, C int }", "B D"},
		{"two fields that take the places of two", "type T struct { A, B, C int }", "type T struct { D, B, E int }", "A C D E"},
		{"two fields that take the place of one", "type T struct { A, B, C int }", "type T struct { D, E, B, C int }", "A D E"},
		{"as many that came as went, where those that stayed move up", "type T struct { A, B, C int }", "type T struct { B, C, D int }", ""},
		{"as many that came as went, where those that stayed move down", "type T struct { A, B, C int }", "type T struct { D, A, B int }", ""},
		{"as many that came as went, where one that stayed moves", "type T struct { A, B, C, D int }", "type T struct { A, C, E, D int }", ""},
		{"a type that is embedded", "type T struct { A int }", "type T struct { A int; S }", ""},
		{"a type that is embedded no more", "type T struct { A int; S }", "type T struct { A int }", ""},
		{"a blank field", "type T struct { A int }", "type T struct { A int; _ [0]func() }", ""},
		{"a second blank field", "type T struct { A int; _ int }", "type T struct { A int; _ int; _ int }", ""},
		{"a parameter that changed", "type T[E any] struct { A E }", "type T[E comparable] struct { A E; B int }", ""},
		{"an alias", "type T = struct { A int }", "type T = struct { A int; B int }", ""},
		{"a type that was no struct", "type T int", "type T struct { A int }", ""},
		{"an interface type", "type T interface { A() }", "type T interface { A(); B() }", ""},
		{"a method of its own beside it", "type T struct { A int }", "type T struct { A int; B int }\n\nfunc (T) String() string { return \"\" }", ""},
		{"a type of another name", "type T struct { A int }\n\ntype S struct { A int }", "type T struct { A string }\n\ntype S struct { A int; B int }", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			change := testimpact.DiffGo([]byte("package p\n\n"+c.old+"\n"), []byte("package p\n\n"+c.new+"\n"))
			got := change.Fields["T"]
			if strings.Join(slices.Sorted(slices.Values(got)), " ") != c.want || c.want == "" && got != nil {
				t.Errorf("the fields that came or went are %q, want %q", got, c.want)
			}
			if !slices.Contains(change.Names, "T") {
				t.Errorf("the change does not name the type: %q", change.Names)
			}
		})
	}
	file := func(imports string) []byte {
		return []byte("package p\n\nimport (\n" + imports + ")\n\ntype T struct { A strings.Builder")
	}
	renamed := testimpact.DiffGo(append(file("\t\"strings\"\n"), " }\n"...), append(file("\tstrings \"example.com/strings\"\n"), "; B int }\n"...))
	if len(renamed.Fields) > 0 {
		t.Errorf("in a file whose imports give its names another meaning only fields came or went: %v", renamed.Fields)
	}
}

// wholeTree is a workspace around the type Box of libs/box, which gains the
// field Size, or has it already:
//
//	libs/box     the package of Box
//	libs/show    a package that knows nothing of Box, and reads what it gets
//	libs/see     the code of the case
//	e2e/x        TestNames, TestUses, TestSee and TestOther
func wholeTree(see string, grown bool, more map[string]string) map[string]string {
	box := "package box\n\ntype Lid struct{ Size []int }\n\ntype Box struct {\n\tName string\n}\n\nfunc (b Box) Label() string { return b.Name }\n\nfunc (b Box) Error() string { return b.Name }\n"
	if grown {
		box = strings.Replace(box, "\tName string\n", "\tName string\n\tSize []int\n", 1)
	}
	tree := map[string]string{
		"libs/box/box.go":   box,
		"libs/show/show.go": "package show\n\nimport \"fmt\"\n\ntype Labeled interface{ Label() string }\n\ntype Sized interface{ Size() int }\n\nfunc Text(v any) string { return fmt.Sprint(v) }\n\nfunc Whole(l Labeled) string { return fmt.Sprint(l) }\n\nfunc Label(l Labeled) string { return l.Label() }\n\nfunc Print[E any](e E) string { return fmt.Sprint(e) }\n\nfunc Count[E any](list []E) int { return len(list) }\n\ntype Pair[E any] struct{ A, B E }\n\nfunc (p Pair[E]) Text() string { return fmt.Sprint(p.A) }\n\nfunc (p Pair[E]) First() E { return p.A }\n",
		"libs/see/see.go":   withImports("see", see+"\nfunc Names(b box.Box) string { return b.Name }\n"),
		"e2e/x/x_test.go":   "package x\n\nimport \"testing\"\n\nfunc TestNames(t *testing.T) {}\n\nfunc TestUses(t *testing.T) {}\n\nfunc TestSee(t *testing.T) {}\n\nfunc TestOther(t *testing.T) {}\n",
	}
	maps.Copy(tree, more)
	return tree
}

// withImports is a Go file of a package with an import for each package that
// its code names.
func withImports(pkg, code string) string {
	paths := []string{
		"context", "database/sql/driver", "encoding/json", "errors", "fmt", "maps", "os", "os/exec", "reflect", "runtime", "slices", "sort", "sync", "sync/atomic", "testing", "text/template", "unsafe",
		"example.com/repo/libs/box", "example.com/repo/libs/gen", "example.com/repo/libs/show", "example.com/repo/libs/see", "example.org/lib/lru",
	}
	text := "package " + pkg + "\n\n"
	for _, importPath := range paths {
		if name := importPath[strings.LastIndexByte(importPath, '/')+1:]; strings.Contains(strings.ReplaceAll(code, "\n", " "), name+".") {
			text += "import \"" + importPath + "\"\n"
		}
	}
	return text + "\n" + code
}

// functionsOf returns the functions that Go files of a tree declare, but
// those left out, as a recording names them.
func functionsOf(t *testing.T, tree map[string]string, left []string, files ...string) []string {
	t.Helper()
	var funcs []string
	for _, file := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, tree[file], parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("the case does not parse: %v\n%s", err, tree[file])
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			name := fn.Name.Name
			if fn.Recv != nil {
				of := fn.Recv.List[0].Type
				if pointer, ok := of.(*ast.StarExpr); ok {
					of = pointer.X
				}
				switch instance := of.(type) {
				case *ast.IndexExpr:
					of = instance.X
				case *ast.IndexListExpr:
					of = instance.X
				}
				receiver, ok := of.(*ast.Ident)
				if !ok {
					continue
				}
				name = receiver.Name + "." + name
			}
			if !slices.Contains(left, name) {
				funcs = append(funcs, file+"#"+name)
			}
		}
	}
	return funcs
}

// wholeInput is the selection for Box's new field over a tree of the case:
// TestNames and TestUses executed code that names Box and reads no value of
// it whole, TestSee every function of libs/see and libs/show but those left
// out, TestOther nothing of these. TestNames is the cheapest. As a map does,
// it holds each function that a test could have executed.
func wholeInput(t *testing.T, see string, more map[string]string, left ...string) testimpact.Input {
	t.Helper()
	old, updated := wholeTree(see, false, more), wholeTree(see, true, more)
	rec := func(name string, millis int64, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: "e2e/x", Name: name, Passed: true, Millis: millis}, Funcs: funcs}
	}
	packages := map[string]testimpact.Package{
		"e2e/x":     {Imports: []string{"libs/see"}},
		"libs/see":  {Imports: []string{"libs/box", "libs/show"}},
		"libs/show": {},
		"libs/box":  {},
	}
	files, code := []string{"libs/see/see.go", "libs/show/show.go"}, []string{"libs/see/see.go", "libs/show/show.go", "libs/box/box.go"}
	for file := range more {
		if !strings.HasSuffix(file, "_test.go") {
			code = append(code, file)
			if strings.HasPrefix(file, "libs/") {
				files = append(files, file)
			}
		}
	}
	return testimpact.Input{
		Config: fixtureConfig(t),
		Map: mapOf(functionsOf(t, updated, nil, code...), []testimpact.Recorded{
			rec("TestNames", 1, "libs/see/see.go#Names"),
			rec("TestUses", 50, "libs/see/see.go#Names"),
			rec("TestSee", 50, functionsOf(t, updated, append(left, "Names"), files...)...),
			rec("TestOther", 1),
		}, packages),
		Tests:   map[string][]string{"e2e/x": {"TestNames", "TestUses", "TestSee", "TestOther"}},
		Source:  source{old: old, updated: updated},
		Changes: []testimpact.Change{{Path: "libs/box/box.go", Status: 'M'}},
	}
}

// mapOf is the map of a recording that saw no code from outside import the
// workspace.
func mapOf(funcs []string, tests []testimpact.Recorded, packages map[string]testimpact.Package) *testimpact.Map {
	m := testimpact.Build("c0", "e2e", funcs, tests, packages)
	m.Outside = []string{}
	return m
}

// wholePicks are the tests that wholeInput picks, with the plan.
func wholePicks(t *testing.T, in testimpact.Input) ([]string, testimpact.Plan) {
	t.Helper()
	plan := selectPlan(t, in)
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	got, _ := picked(plan)
	return got, plan
}

const boxed = "box.Box{Name: \"b\"}"

// withheld is a source that lists a file and does not give it.
type withheld struct {
	source
	file string
}

func (w withheld) New(file string) []byte {
	if file == w.file {
		return nil
	}
	return w.source.New(file)
}

// A function that gives a value of the type away, or one that holds it, picks
// the tests that executed it. TestSee executed the case's functions.
func TestAFieldReachesWhoReadsAValueWhole(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, see string
		// left are functions that TestSee did not execute.
		left []string
	}{
		{"an argument of a type that is not known", "func See() string { return fmt.Sprint(" + boxed + ") }\n", nil},
		{"a pointer to one", "func See(b *box.Box) ([]byte, error) { return json.Marshal(b) }\n", nil},
		{"a slice, and the rest of a call's arguments", "func See(list []box.Box) string { return fmt.Sprintln(1, list) }\n", nil},
		{"a map's elements", "func See(m map[string]box.Box) string { return show.Text(m) }\n", nil},
		{"a map's keys", "func See(m map[box.Box]int) string { return show.Text(m) }\n", nil},
		{"an array of pointers", "func See(list [2]*box.Box) string { return show.Text(list) }\n", nil},
		{"a channel", "func See(c chan box.Box) string { return show.Text(c) }\n", nil},
		{"a type that holds one", "type held struct{ n int; box box.Box }\n\nfunc See(h held) string { return show.Text(h) }\n", nil},
		{"a type that embeds one", "type held struct{ *box.Box }\n\nfunc See(h held) string { return show.Text(h) }\n", nil},
		{"a type that holds a type that holds one", "type held struct{ deep []deeper }\n\ntype deeper struct{ box *box.Box }\n\nfunc See(h held) string { return show.Text(h) }\n", nil},
		{"a type defined by it", "type held box.Box\n\nfunc See(b box.Box) string { return show.Text(held(b)) }\n", nil},
		{"another name of it", "type held = box.Box\n\nfunc See(h held) string { return show.Text(h) }\n", nil},
		{"a struct type in place", "func See(b box.Box) string { return show.Text(struct{ box box.Box }{b}) }\n", nil},
		{"a type that holds one behind a type from outside", "type held struct{ last atomic.Pointer[box.Box] }\n\nfunc See(h *held) string { return show.Text(h) }\n", nil},
		{"a type of a function's own", "func See(b box.Box) string {\n\ttype held struct{ box box.Box }\n\treturn show.Text(held{b})\n}\n", nil},
		{"an instance of a generic type", "func See(b box.Box) string { return show.Text(show.Pair[box.Box]{A: b}) }\n", nil},
		{"a type of a package between", "func See() string { return show.Text(crate) }\n\nvar crate = held{}\n\ntype held struct{ box box.Box }\n", nil},

		{"an assignment", "func See(b box.Box) string {\n\tvar v any\n\tv = b\n\treturn fmt.Sprint(v)\n}\n", nil},
		{"a variable", "func See(b box.Box) string {\n\tvar v any = b\n\treturn fmt.Sprint(v)\n}\n", nil},
		{"the second variable of two", "func See(b box.Box) string {\n\tvar n, v any = 1, b\n\treturn fmt.Sprint(n, v)\n}\n", nil},
		{"a conversion", "func See(b box.Box) string { return fmt.Sprint(any(b)) }\n", nil},
		{"a result", "func See(b box.Box) any { return b }\n", nil},
		{"a value given to a call that is compared with nil", "func See(b box.Box) bool { return text(b) == nil }\n\nfunc text(v any) any { return v }\n", nil},
		{"a value that a comparison with nil makes", "func See(b box.Box) bool { return any(text(b)) == nil }\n\nfunc text(v any) any { return v }\n", nil},
		{"a value compared with one that is no nil", "func See(b box.Box, v any) bool { return any(b) == v }\n", nil},
		{"a named result", "func See(b box.Box) (v any) {\n\tv = b\n\treturn v\n}\n", nil},
		{"the second result of a call", "func See() (int, any) { return both() }\n\nfunc both() (int, box.Box) { return 1, " + boxed + " }\n", nil},
		{"results that are arguments", "func See() string { return text(both()) }\n\nfunc both() (int, box.Box) { return 1, " + boxed + " }\n\nfunc text(n int, v any) string { return fmt.Sprint(v) }\n", nil},
		{"results that are assigned", "func See() any {\n\tvar v any\n\t_, v = both()\n\treturn v\n}\n\nfunc both() (int, box.Box) { return 1, " + boxed + " }\n", nil},
		{"a value that is sent", "func See(b box.Box, c chan any) { c <- b }\n", nil},
		{"a value sent to a channel of no known type", "func See(b box.Box) { lru.Events <- b }\n", nil},
		{"a range", "func See(list []box.Box) (v any) {\n\tfor _, v = range list {\n\t}\n\treturn v\n}\n", nil},
		{"an element of a list", "func See(b box.Box) any { return []any{1, b} }\n", nil},
		{"an element with a key", "func See(b box.Box) any { return [...]any{2: b} }\n", nil},
		{"an element of a map", "func See(b box.Box) any { return map[string]any{\"b\": b} }\n", nil},
		{"a field", "type event struct{ payload any }\n\nfunc See(b box.Box) event { return event{payload: b} }\n", nil},
		{"a field without its key", "type event struct{ kind string; payload any }\n\nfunc See(b box.Box) event { return event{\"b\", b} }\n", nil},
		{"a field of an element without its type", "type event struct{ payload any }\n\nfunc See(b box.Box) []*event { return []*event{{payload: b}} }\n", nil},
		{"a field of a type that is not known", "func See(b box.Box) { lru.Put(lru.Entry{Value: b}) }\n", nil},
		{"an element that is appended", "func See(b box.Box) []any { return append([]any{}, 1, b) }\n", nil},
		{"what a test of its own keeps", "type fake struct {\n\ttesting.TB\n\ttext string\n}\n\nfunc (f *fake) Errorf(format string, args ...any) { f.text = fmt.Sprintf(format, args...) }\n\nfunc See(b box.Box) string {\n\tf := &fake{}\n\tcheck(f, b)\n\treturn f.text\n}\n\nfunc check(t testing.TB, b box.Box) { t.Errorf(\"got %v\", b) }\n", nil},
		{"the rest of the arguments", "func See(b box.Box) string { return text(1, b) }\n\nfunc text(list ...any) string { return fmt.Sprint(list...) }\n", nil},
		{"a result after a function literal", "func See(b box.Box) any {\n\tf := func() box.Box { return b }\n\treturn f()\n}\n", nil},
		{"a function literal's result", "func See(b box.Box) any {\n\tf := func() any { return b }\n\treturn f()\n}\n", nil},
		{"a value for a panic", "func See(b box.Box) { panic(b) }\n", nil},
		{"an error", "func See(b box.Box) error { return b }\n", nil},
		{"an iterator that code from outside runs", "func See(list []box.Box) { lru.Put(slices.Values(list)) }\n", nil},
		{"an error that others are compared with", "func See(err error) bool { return errors.Is(err, " + boxed + ") }\n", nil},
		{"an interface that is compared as an error", "type coded interface {\n\terror\n\tLabel() string\n}\n\nfunc See(b box.Box) bool { return same(b) }\n\nfunc same(c coded) bool { return errors.Is(c, errors.ErrUnsupported) }\n", nil},
		{"an interface that is looked through as an error", "type coded interface {\n\terror\n\tLabel() string\n}\n\nfunc See(b box.Box) bool { return found(b) }\n\nfunc found(c coded) bool {\n\tvar sized show.Sized\n\treturn errors.As(c, &sized)\n}\n", nil},
		{"a type that an interface type without a name takes", "func See(b box.Box) string { return text(b) }\n\nfunc text(l interface{ Label() string }) string { return fmt.Sprint(l) }\n", nil},

		{"an interface that is read elsewhere", "func See() string { return show.Whole(" + boxed + ") }\n", []string{"Text", "Label", "Print", "Count", "Pair.First"}},
		{"an interface with a name that takes any value", "type payload interface{}\n\nfunc See(b box.Box) string {\n\tvar p payload = b\n\treturn text(p)\n}\n\nfunc text(p payload) string { return fmt.Sprint(p) }\n", nil},
		{"an interface in a list", "func See() string { return text([]show.Labeled{" + boxed + "}) }\n\nfunc text(list []show.Labeled) string { return fmt.Sprint(list) }\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"an interface of an interface", "type labeled interface{ show.Labeled }\n\nfunc See() string {\n\tvar l labeled = " + boxed + "\n\treturn show.Whole(l)\n}\n", []string{"Text", "Label", "Print", "Count", "Pair.First"}},
		{"an interface that a type switch gives", "type labeled interface{ Label() string }\n\nfunc See(l show.Labeled) string {\n\tl = " + boxed + "\n\tswitch l := l.(type) {\n\tcase nil:\n\tcase labeled:\n\t\treturn text(l)\n\t}\n\treturn \"\"\n}\n\nfunc text(l labeled) string { return fmt.Sprint(l) }\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"an interface that an assertion gives", "type labeled interface{ Label() string }\n\nfunc See(l show.Labeled) string {\n\tl = " + boxed + "\n\treturn text(l.(labeled))\n}\n\nfunc text(l labeled) string { return fmt.Sprint(l) }\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"an interface compared with one that takes any value", "func See(l show.Labeled, v any) bool {\n\tl = " + boxed + "\n\treturn l == v\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"one that takes any value compared with an interface", "func See(l show.Labeled, v any) bool {\n\tl = " + boxed + "\n\treturn v == l\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"a switch over an interface", "func See(l show.Labeled, v any) bool {\n\tl = " + boxed + "\n\tswitch l {\n\tcase v:\n\t\treturn true\n\t}\n\treturn false\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"an interface that a type parameter stands for", "func See() string { return text[any](" + boxed + ") }\n\nfunc text[E any](l show.Labeled) string {\n\te, _ := l.(E)\n\treturn fmt.Sprint(e)\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"interfaces that are compared", "func See(a, b show.Labeled) bool {\n\ta = " + boxed + "\n\treturn a == b\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"an interface as the key of a map", "func See(m map[show.Labeled]int, l show.Labeled) {\n\tl = " + boxed + "\n\tm[l]++\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"a key that a map takes as an interface", "func See(b box.Box) { m := map[any]int{}; m[b]++ }\n", nil},
		{"a key that a literal takes as an interface", "func See(b box.Box) map[any]int { return map[any]int{b: 1} }\n", nil},
		{"a key that is deleted as an interface", "func See(m map[any]int, b box.Box) { delete(m, b) }\n", nil},
		{"a key of a type that is not known", "func See(b box.Box) map[lru.Key]int { return map[lru.Key]int{b: 1} }\n", nil},
		{"an interface as a key in a literal", "func See(l show.Labeled) map[show.Labeled]int {\n\tl = " + boxed + "\n\treturn map[show.Labeled]int{l: 1}\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"a key that holds an interface", "type slot struct{ l show.Labeled }\n\nfunc See(m map[slot]int, l show.Labeled) {\n\tl = " + boxed + "\n\tm[slot{l}]++\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"an interface as a key that is deleted", "func See(m map[show.Labeled]int, l show.Labeled) {\n\tl = " + boxed + "\n\tdelete(m, l)\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"an interface in a switch", "func See(b show.Labeled, a any) bool {\n\tb = " + boxed + "\n\tswitch a {\n\tcase b:\n\t\treturn true\n\t}\n\treturn false\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"a struct that holds an interface, compared", "type slot struct{ l show.Labeled }\n\nfunc See(a, b slot) bool {\n\ta.l = " + boxed + "\n\treturn a != b\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"an array of interfaces, compared", "func See(a, b [2]show.Labeled) bool {\n\ta[0] = " + boxed + "\n\treturn a == b\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"a list of interfaces that is searched", "func See(list []show.Labeled) bool {\n\tlist[0] = " + boxed + "\n\treturn slices.Contains(list, list[0])\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},

		{"a generic function", "func See() string { return show.Print(" + boxed + ") }\n", []string{"Whole", "Text", "Label", "Count", "Pair.First"}},
		{"a generic function of its own with a constraint", "func See(b box.Box) string { return text(b) }\n\nfunc text[L show.Labeled](l L) string { return show.Text(l) }\n", []string{"Whole", "Label", "Print", "Count", "Pair.First"}},
		{"a generic function by its instance", "func See(b box.Box) string {\n\tf := show.Print[box.Box]\n\treturn f(b)\n}\n", []string{"Whole", "Text", "Label", "Count", "Pair.First"}},
		{"a method of a generic type", "func See(b box.Box) string { return show.Pair[box.Box]{A: b}.Text() }\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"a generic type of a generic type", "type wrapped[E any] struct{ pair show.Pair[E] }\n\nfunc See(b box.Box) string { return wrapped[box.Box]{}.pair.Text() }\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"a generic function that is not known", "func See(data []byte) { lru.Decode[box.Box](data) }\n", nil},
		{"a generic type that is not known, with two parameters", "func See() { var c lru.Cache[string, box.Box]; c.Load() }\n", nil},
		{"a type that holds a generic one that is not known", "type held struct{ cache lru.Cache[string, box.Box] }\n\nfunc See(h *held) { h.cache.Load() }\n", nil},
		{"an array of a length that is not known", "func See() { var list [lru.Size]box.Box; lru.Fill(&list) }\n", nil},
		{"a function that returns one", "func See() { lru.Provide(make) }\n\nfunc make() box.Box { return " + boxed + " }\n", nil},
		{"a function that takes one", "func See() { lru.Handle(func(b *box.Box) {}) }\n", nil},
		{"what a context holds", "type key struct{}\n\nfunc See(ctx context.Context, b *box.Box) string {\n\tctx = context.WithValue(ctx, key{}, b)\n\treturn text(ctx.Value(key{}))\n}\n\nfunc text(v any) string { return fmt.Sprint(v) }\n", nil},
		{"the key of a map from outside", "func See(m *sync.Map, b box.Box) { m.Load(b) }\n", nil},
		{"an interface as the key of a map from outside", "func See(m *sync.Map, l show.Labeled) {\n\tl = " + boxed + "\n\tm.Load(l)\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"what an interface gives of a map from outside", "type loader interface{ Load(key any) (value any, ok bool) }\n\nfunc See(m *sync.Map, b *box.Box) string {\n\tm.Store(1, b)\n\treturn text(m)\n}\n\nfunc text(l loader) string {\n\tv, _ := l.Load(1)\n\treturn fmt.Sprint(v)\n}\n", nil},
		{"what a function gets of a map from outside that is embedded", "type held struct{ sync.Map }\n\nfunc See(h *held, b *box.Box) {\n\th.Store(1, b)\n\th.Range(text)\n}\n\nfunc text(_, v any) bool { return fmt.Sprint(v) != \"\" }\n", nil},
		{"what a function gets of a map from outside", "func See(m *sync.Map, b *box.Box) {\n\tm.Store(1, b)\n\tm.Range(func(_, v any) bool { _ = fmt.Sprint(v); return true })\n}\n", nil},

		{"the type in reflection, as a value", "func See() reflect.Type { return reflect.TypeFor[box.Box]() }\n", nil},
		{"the type in reflection", "func See() int { return reflect.TypeFor[box.Box]().NumField() }\n", nil},
		{"its size", "func See(b box.Box) uintptr { return unsafe.Sizeof(b) }\n", nil},
		{"where a field after it lies", "type held struct{ box box.Box; n int }\n\nfunc See(h held) uintptr { return unsafe.Offsetof(h.n) }\n", nil},
		{"an unsafe pointer", "func See(b *box.Box) *int { return (*int)(unsafe.Pointer(b)) }\n", nil},
		{"a value from an unsafe pointer", "func See(p unsafe.Pointer) *box.Box { return (*box.Box)(p) }\n", nil},

		{"a variable that is made as the process starts", "var crate any = " + boxed + "\n\nfunc See() string { return show.Text(crate) }\n", []string{"Text", "Whole", "Label", "Print", "Count", "Pair.Text", "Pair.First"}},
		{"an init function", "var crate show.Labeled\n\nfunc init() { crate = " + boxed + "; show.Text(crate) }\n\nfunc See() string { return crate.Label() }\n", []string{"Text", "Whole", "Label", "Print", "Count", "Pair.Text", "Pair.First"}},
		{"a constant", "const size = unsafe.Sizeof(" + boxed + ")\n\nfunc See() uintptr { return size }\n", []string{"Text", "Whole", "Label", "Print", "Count", "Pair.Text", "Pair.First"}},
		{"a function with no Go code", "func hash(b *box.Box) int\n\nfunc See(b *box.Box) int { return hash(b) }\n", []string{"hash", "Text", "Whole", "Label", "Print", "Count", "Pair.Text", "Pair.First"}},

		{"an exported method that hands it out", "type page struct{}\n\nfunc (page) Items() []box.Box { return nil }\n\nfunc See() { template.Must(nil, nil).Execute(nil, page{}) }\n", nil},
		{"an exported method that takes it", "type page struct{}\n\nfunc (*page) Take(b *box.Box) {}\n\nfunc See() { lru.Serve(&page{}) }\n", nil},

		{"a field that another type embeds deeper", "type low struct{ inner }\n\ntype inner struct{ Size int }\n\ntype mix struct {\n\tbox.Box\n\tlow\n}\n\nfunc See(m mix) int { return m.Size }\n", nil},
		{"a field that another type embeds deeper, by the key of a literal", "type low struct{ inner }\n\ntype inner struct{ Size []int }\n\ntype mix struct {\n\tbox.Box\n\tlow\n}\n\nfunc See() mix { return mix{Size: nil} }\n", nil},
		{"a field that another type embeds deeper, behind a pointer", "type low struct{ inner }\n\ntype inner struct{ Size int }\n\ntype mix struct {\n\tbox.Box\n\tlow\n}\n\nfunc See(m *mix) int { return m.Size }\n", nil},
		{"a method that the field hides, by a type parameter", "type inner struct{}\n\nfunc (inner) Size() int { return 1 }\n\ntype mix struct {\n\tbox.Box\n\tinner\n}\n\nfunc See() bool { return is[show.Sized](mix{}) }\n\nfunc is[E any](l show.Labeled) bool {\n\t_, ok := l.(E)\n\treturn ok\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"an assertion to a type parameter", "func See() string { return as[box.Box](" + boxed + ").Name }\n\nfunc as[E any](l show.Labeled) E {\n\te, _ := l.(E)\n\treturn e\n}\n", []string{"Pair.Text", "Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"a method that the field hides, by an assertion", "type inner struct{}\n\nfunc (inner) Size() int { return 1 }\n\ntype mix struct {\n\tbox.Box\n\tinner\n}\n\nfunc See() bool { return sized(mix{}) }\n\nfunc sized(l show.Labeled) bool {\n\t_, ok := l.(show.Sized)\n\treturn ok\n}\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},

		{"what its memory costs", "func See(b box.Box) float64 { return testing.AllocsPerRun(1, func() { _ = b.Label() }) }\n", nil},
		{"tests in a child process", "func See(b box.Box) string { return \"-test.run=\" + b.Name }\n", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := wholeInput(t, c.see, nil, c.left...)
			got, plan := wholePicks(t, in)
			if !slices.Contains(got, "TestSee") {
				t.Errorf("picked %q, want TestSee among them; the plan says %q", got, plan.Notes)
			}
		})
	}
}

// A field that a type gains hides one of the name that it had from a type that
// it embeds. Code that did not change selects it from then on.
func TestAFieldReachesWhoSelectsTheOneThatItHides(t *testing.T) {
	t.Parallel()
	for _, see := range []string{
		"func See(b box.Box) int { return len(b.Size) }\n",
		"func See(b *box.Box) int { return len(b.Size) }\n",
		"func See() box.Box { return box.Box{Size: []int{1}} }\n",
		"type held struct{ box.Box }\n\nfunc See(h held) int { return len(h.Size) }\n",
	} {
		in := wholeInput(t, see, nil)
		embeds := func(files map[string]string) map[string]string {
			files["libs/box/box.go"] = strings.Replace(files["libs/box/box.go"], "type Box struct {\n", "type Box struct {\n\tLid\n", 1)
			return files
		}
		src := in.Source.(source)
		in.Source = source{old: embeds(src.old), updated: embeds(src.updated)}
		if got, plan := wholePicks(t, in); !slices.Contains(got, "TestSee") {
			t.Errorf("%s: picked %q, want TestSee among them; the plan says %q", see, got, plan.Notes)
		}
	}
}

// Code that names the type, holds a value of it, reads its fields, calls its
// methods or hands it on by its type sees no field that came: neither TestSee
// nor TestUses can tell, and TestNames, the cheapest, compiles the package.
func TestAFieldReachesNobodyWhoOnlyNamesTheType(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, see string
		// left are functions that TestSee did not execute.
		left []string
	}{
		{"a text that only begins as the flag of a child process", "func See(b box.Box) string { return \"test.run_ended \" + b.Name }\n", nil},
		{"a literal with keys", "func See() box.Box { return " + boxed + " }\n", nil},
		{"a literal of a list with no type of its own", "type slot struct{ box *box.Box }\n\nfunc See(b *box.Box) []*slot { return []*slot{{box: b}, {b}} }\n", nil},
		{"a field", "func See(b box.Box) string { return fmt.Sprint(b.Name) }\n", nil},
		{"a method", "func See(b *box.Box) string { return fmt.Sprint(b.Label()) }\n", nil},
		{"a type that holds one", "type held struct{ box box.Box }\n\nfunc See(h held) held { return h }\n", nil},
		{"a generic type", "func See(b box.Box) box.Box { return show.Pair[box.Box]{A: b, B: b}.First() }\n", []string{"Pair.Text", "Whole", "Text", "Label", "Print", "Count"}},
		{"a generic function that does not read it", "func See(list []box.Box) string { return fmt.Sprint(show.Count(list)) }\n", []string{"Pair.Text", "Whole", "Text", "Label", "Print", "Pair.First"}},
		{"an interface that is called", "func See() string { return show.Label(" + boxed + ") }\n", []string{"Pair.Text", "Whole", "Text", "Print", "Count", "Pair.First"}},
		{"an interface that is read by code the test does not run", "func See() string { return show.Label(" + boxed + ") }\n\nfunc never(l show.Labeled) string { return fmt.Sprint(l) }\n", []string{"never", "Pair.Text", "Whole", "Text", "Print", "Count", "Pair.First"}},
		{"an interface with a name that takes any value", "type payload interface{}\n\nfunc See(b box.Box) payload { return b }\n", nil},
		{"another interface that is read", "type named interface{ Named() }\n\nfunc See(n named) string {\n\tvar l show.Labeled = " + boxed + "\n\t_ = l\n\treturn fmt.Sprint(n)\n}\n", []string{"Pair.Text", "Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"another instance that is read", "func See(b box.Box) string { return show.Pair[int]{A: 1}.Text() + b.Name }\n", []string{"Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"a comparison that does not compile any more", "func See(a, b box.Box) bool { return a == b }\n", nil},
		{"a comparison with an interface that does not compile any more", "func See(b box.Box, v any) bool { return v == b }\n", nil},
		{"a comparison of a type that holds one", "type held struct{ box box.Box }\n\nfunc See(a, b held) bool { return a == b }\n", nil},
		{"a comparison of pointers", "func See(a, b *box.Box) bool { return a == b }\n", nil},
		{"a comparison with nil", "func See(b *box.Box) bool { return b == nil || fail(b) != nil }\n\nfunc fail(b *box.Box) error { return nil }\n", nil},
		{"a comparison of an interface with nil", "func See(l show.Labeled) bool {\n\tl = " + boxed + "\n\treturn l == nil\n}\n", []string{"Pair.Text", "Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"nil compared with an interface", "func See(l show.Labeled) bool {\n\tl = " + boxed + "\n\treturn nil == l\n}\n", []string{"Pair.Text", "Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"a value that is there", "func See(b box.Box) bool { return there(b) }\n\nfunc there[E any](e E) bool { return any(e) != nil }\n", nil},
		{"a map of it", "func See(b box.Box) map[string]box.Box {\n\tm := map[string]box.Box{\"b\": b}\n\tm[\"c\"] = m[\"b\"]\n\tdelete(m, \"b\")\n\treturn m\n}\n", nil},
		{"a list that grows", "func See(b box.Box) []box.Box { return append([]box.Box{}, b, b) }\n", nil},
		{"a value that goes nowhere", "func See(b box.Box) { _ = b }\n\nvar _ show.Labeled = box.Box{}\n\nvar _ any = box.Box{}\n", nil},
		{"results that stay what they are", "func See(b box.Box) (n, m int, c box.Box) { return 1, 2, b }\n", nil},
		{"an interface whose methods stay, beside an instance by another", "func See() string {\n\t_ = is[show.Sized](1)\n\treturn show.Label(" + boxed + ")\n}\n\nfunc is[E any](v any) bool {\n\t_, ok := v.(E)\n\treturn ok\n}\n", []string{"Pair.Text", "Whole", "Text", "Print", "Count", "Pair.First"}},
		{"an assertion to it", "func See(v any) bool {\n\tb, ok := v.(box.Box)\n\treturn ok && b.Name != \"\"\n}\n", nil},
		{"a type switch", "func See(v any) string {\n\tswitch v := v.(type) {\n\tcase box.Box:\n\t\treturn v.Name\n\tcase *box.Box:\n\t\treturn v.Label()\n\t}\n\treturn \"\"\n}\n", nil},
		{"a switch over a field", "func See(b box.Box) bool {\n\tswitch b.Name {\n\tcase \"b\":\n\t\treturn true\n\t}\n\treturn false\n}\n", nil},
		{"a list that is sorted", "func See(list []box.Box) {\n\tslices.SortFunc(list, func(a, b box.Box) int { return 0 })\n\tsort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })\n}\n", nil},
		{"a list that is searched", "func See(list []box.Box, b box.Box) bool { return slices.Contains(list, b) || slices.Equal(list, list) }\n", nil},
		{"a list from outside that is searched, beside one of it", "func See(list []box.Box) bool {\n\t_ = slices.ContainsFunc(lru.List(), func(e lru.Entry) bool { return e.Used })\n\treturn slices.ContainsFunc(list, func(b box.Box) bool { return b.Name != \"\" })\n}\n", nil},
		{"a list that is copied", "func See(m map[string]box.Box) int { return len(slices.Clone(slices.Collect(maps.Values(m)))) }\n", nil},
		{"a list of interfaces that is copied", "func See(list []show.Labeled) int {\n\tlist[0] = " + boxed + "\n\treturn len(slices.Clone(list)) + count(list)\n}\n\nfunc count[E comparable](list []E) int { return len(list) }\n", []string{"Pair.Text", "Whole", "Text", "Label", "Print", "Count", "Pair.First"}},
		{"an atomic pointer", "var latest atomic.Pointer[box.Box]\n\nfunc See(b *box.Box) string {\n\tlatest.Store(b)\n\treturn latest.Load().Name\n}\n", nil},
		{"an error that is looked for", "func See(err error) bool {\n\tvar b box.Box\n\treturn errors.As(err, &b)\n}\n", nil},
		{"an error that is looked for by its type", "func See(err error) string {\n\tb, _ := errors.AsType[box.Box](err)\n\treturn b.Name\n}\n", nil},
		{"a value that is made once", "var first = sync.OnceValue(func() box.Box { return " + boxed + " })\n\nfunc See() string { return first().Name }\n", nil},
		{"values that are deeply equal", "func See(a, b box.Box) bool { return reflect.DeepEqual(a, b) }\n", nil},
		{"what a test logs", "func See(t *testing.T, b box.Box) { t.Errorf(\"got %v\", b) }\n\nfunc also(t *testing.B, b *box.Box) { t.Log(b) }\n", nil},
		{"a field of another name that another type embeds", "type inner struct{ Weight int }\n\ntype mix struct {\n\tbox.Box\n\tinner\n}\n\nfunc See(m mix) string { return fmt.Sprint(m.Name, m.Weight) }\n", nil},
		{"a field of the name beside it", "type held struct {\n\tbox  box.Box\n\tSize int\n}\n\nfunc See(h held) int { return h.Size }\n", nil},
		{"a field of the name on another type", "type inner struct{ low }\n\ntype low struct{ Size int }\n\nfunc See(i inner, b box.Box) string { return fmt.Sprint(i.Size, b.Name) }\n", nil},
		{"another type of its file", "func See(b box.Box) string { return fmt.Sprint(b.Name, box.Lid{}) }\n", nil},
		{"a type of its name in another package", "type Box struct{ n int }\n\nfunc See(b box.Box) string { return fmt.Sprint(b.Name, Box{}) }\n", nil},
		{"a method that hands it out, of a type that stays", "type page struct{}\n\nfunc (page) Items() []box.Box { return nil }\n\nfunc See() int { return len(page{}.Items()) }\n", nil},
		{"a method that is not exported", "type page struct{}\n\nfunc (page) items() []box.Box { return nil }\n\nfunc See() int {\n\tlru.Serve(page{})\n\treturn len(page{}.items())\n}\n", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, plan := wholePicks(t, wholeInput(t, c.see, nil, c.left...))
			if !slices.Equal(got, []string{"TestNames"}) {
				t.Errorf("picked %q, want TestNames alone; the plan says %q", got, plan.Notes)
			}
		})
	}
}

// The types that are written down are those of the standard library: each
// function takes and returns the same, but for a value that is read without a
// consequence (int), and each type has every method that it has there.
func TestTheTypesWrittenDownAreThoseOfTheStandardLibrary(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	library := importer.ForCompiler(fset, "source", nil)
	words := regexp.MustCompile(`\b(any|error|int|cmp\.Ordered|slices\.ordered)\b`)
	text := func(of types.Type) string { return words.ReplaceAllString(types.TypeString(of, nil), "value") }
	methods := func(of types.Object) map[string]string {
		all := map[string]string{}
		for method := range types.NewMethodSet(types.NewPointer(of.Type())).Methods() {
			if method.Obj().Exported() {
				all[method.Obj().Name()] = text(method.Type())
			}
		}
		return all
	}
	for importPath, source := range testimpact.OutsideTypes {
		file, err := parser.ParseFile(fset, importPath+".go", source, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		config := types.Config{Importer: library, Error: func(err error) {
			// That a generic function has no body is a soft error.
			if of, ok := err.(types.Error); !ok || !of.Soft {
				t.Errorf("what is written down of %s does not compile: %v", importPath, err)
			}
		}}
		written, _ := config.Check(importPath, fset, []*ast.File{file}, nil)
		there, err := library.Import(importPath)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range written.Scope().Names() {
			is, want := written.Scope().Lookup(name), there.Scope().Lookup(name)
			if !is.Exported() {
				continue
			}
			if want == nil {
				t.Errorf("%s.%s is not in the library", importPath, name)
				continue
			}
			if _, isFunc := is.(*types.Func); isFunc && text(is.Type()) != text(want.Type()) {
				t.Errorf("%s.%s is %s, want %s", importPath, name, is.Type(), want.Type())
			}
			have, wanted := methods(is), methods(want)
			for method, shape := range have {
				if wanted[method] != shape {
					t.Errorf("%s.%s.%s is %s, want %q", importPath, name, method, shape, wanted[method])
				}
			}
			// What a test, a benchmark or a fuzz test does beyond these takes
			// no value.
			if len(have) != len(wanted) && importPath != "testing" {
				t.Errorf("%s.%s has the methods %q, want %q", importPath, name, slices.Sorted(maps.Keys(have)), slices.Sorted(maps.Keys(wanted)))
			}
		}
	}
}

// Code of the test files that reads a value whole reaches the tests that come
// to it by name: a test function itself, those that name a helper, and every
// test of the package where names do not tell.
func TestAFieldReachesTheTestsWhoseFilesReadAValueWhole(t *testing.T) {
	t.Parallel()
	const uses = "func TestNames(t *testing.T) { _ = box.Box{} }\n\nfunc TestUses(t *testing.T) { _ = see.Names(box.Box{}) }\n"
	every := []string{"TestNames", "TestOther", "TestSee", "TestUses"}
	const other = "--- x.go\n"
	cases := []struct {
		name string
		// pkg is the package of the test file, and code what stands in it
		// beside the other tests, then what stands in the package's other file.
		pkg, code string
		want      []string
	}{
		{"the test itself", "x", "func TestSee(t *testing.T) { _ = fmt.Sprint(box.Box{}) }\n", []string{"TestSee"}},
		{"the test itself, in the external test package", "x_test", "func TestSee(t *testing.T) { _ = fmt.Sprint(box.Box{}) }\n", []string{"TestSee"}},
		{"a helper", "x", "func TestSee(t *testing.T) { _ = text(box.Box{}) }\n\nfunc text(b box.Box) string { return fmt.Sprint(b) }\n", []string{"TestSee"}},
		{"a helper of a helper", "x", "func TestSee(t *testing.T) { _ = text(box.Box{}) }\n\nfunc text(b box.Box) string { return line(b) }\n\nfunc line(b box.Box) string { return fmt.Sprint(b) }\n", []string{"TestSee"}},
		{"a method of a type of the test files", "x", "func TestSee(t *testing.T) { _ = own{}.text() }\n\ntype own struct{ box box.Box }\n\nfunc (o own) text() string { return fmt.Sprint(o) }\n", []string{"TestSee"}},
		{"a test that another calls", "x", "func TestSee(t *testing.T) { _ = fmt.Sprint(box.Box{}) }\n\nfunc TestOther(t *testing.T) { TestSee(t); _ = box.Box{} }\n", []string{"TestOther", "TestSee"}},
		{"a helper that nobody names", "x", "func TestSee(t *testing.T) { _ = box.Box{} }\n\nfunc text(b box.Box) string { return fmt.Sprint(b) }\n", []string{"TestNames"}},
		{"what the tests do not read", "x", "func TestSee(t *testing.T) { t.Log(box.Box{}, reflect.DeepEqual(box.Box{}, box.Box{})) }\n", []string{"TestNames"}},
		{"a method of a type of other code", "x", "func TestSee(t *testing.T) { _ = box.Box{} }\n\nfunc (h held) text() string { return fmt.Sprint(h) }\n", every},
		{"a variable", "x", "func TestSee(t *testing.T) { _ = box.Box{} }\n\nvar text = fmt.Sprint(box.Box{})\n", every},
		{"an init function", "x", "func TestSee(t *testing.T) { _ = box.Box{} }\n\nfunc init() { _ = fmt.Sprint(box.Box{}) }\n", every},
		{"the function that runs the tests", "x", "func TestSee(t *testing.T) { _ = box.Box{} }\n\nfunc TestMain(m *testing.M) { _ = fmt.Sprint(box.Box{}); m.Run() }\n", every},
		{"a helper that a method of a type of other code calls", "x", "func TestSee(t *testing.T) { _ = box.Box{} }\n\nfunc (h held) text() string { return line(h.box) }\n\nfunc line(b box.Box) string { return fmt.Sprint(b) }\n", every},
		{"a helper that an init function calls", "x", "func TestSee(t *testing.T) { _ = box.Box{} }\n\nfunc init() { _ = text(box.Box{}) }\n\nfunc text(b box.Box) string { return fmt.Sprint(b) }\n", every},
		{"a helper that a variable calls", "x", "func TestSee(t *testing.T) { _ = box.Box{} }\n\nvar line = text(box.Box{})\n\nfunc text(b box.Box) string { return fmt.Sprint(b) }\n", every},
		{"a helper of files that names do not tell of", "x", "func TestSee(t *testing.T) { _ = box.Box{} }\n\nfunc text(b box.Box) string { return fmt.Sprint(b) }\n\n//go:linkname run runtime.run\nfunc run()\n", every},
		{"a test that another may start by a part of its name", "x", "func TestSee(t *testing.T) { _ = fmt.Sprint(box.Box{}) }\n\nfunc TestOther(t *testing.T) { _ = child(box.Box{}.Name) }\n\nfunc child(name string) string { return \"-test.run=\" + name }\n", []string{"TestOther", "TestSee"}},
		{"a test that any other may start", "x", "func TestSee(t *testing.T) { _ = box.Box{} }\n\nfunc TestOther(t *testing.T) { _ = box.Box{} }\n\nvar child = \"-test.run=See$\"\n", every},
		{"a test that starts another in a child process, whose functions no record holds", "x", "func TestSee(t *testing.T) { _ = whole() }\n\nfunc TestOther(t *testing.T) { _ = \"-test.run=See$\" }\n\nfunc name(b box.Box) string { return b.Name }\n" + other + "func whole() any { return box.Box{} }\n", []string{"TestOther"}},
		{"a helper that a file which is no test file calls", "x", "func TestSee(t *testing.T) { _ = box.Box{} }\n\nfunc TestOther(t *testing.T) { _ = Text(box.Box{}.Name) }\n\nfunc text() string { return fmt.Sprint(box.Box{}) }\n" + other + "func Text(name string) string { return name + text() }\n", every},
		{"what the memory costs", "x", "func TestSee(t *testing.T) { _ = testing.AllocsPerRun(1, func() { _ = box.Box{} }) }\n", []string{"TestSee"}},
		{"what the runtime says of the memory", "x", "func TestSee(t *testing.T) {\n\tmetrics.Read(nil)\n\t_ = box.Box{}\n}\n", []string{"TestSee"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			code, more, _ := strings.Cut(c.code, other)
			in := wholeInput(t, "", map[string]string{
				"e2e/x/x_test.go":  strings.Replace(withImports(c.pkg, code+"\n"+uses), "\n\n", "\n\nimport \"runtime/metrics\"\n", 1),
				"e2e/x/x.go":       "package x\n\nimport \"example.com/repo/libs/box\"\n\ntype held struct{ box box.Box }\n\nfunc (h held) name() string { return h.box.Name }\n\n" + more,
				"libs/see/more.go": "package see\n\nimport \"runtime/metrics\"\n\nfunc Read() { metrics.Read(nil) }\n",
			})
			in.Map.Packages["e2e/x"] = testimpact.Package{Imports: []string{"libs/box", "libs/see"}}
			if got, plan := wholePicks(t, in); !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q; the plan says %q", got, c.want, plan.Notes)
			}
		})
	}
}

// Test files of the package itself and those of its external test package are
// told apart by the clause, as the go command does: where the directory has no
// other file, and where the package's own name ends in _test.
func TestAFieldReachesTheTestsOfEitherPackageOfADirectory(t *testing.T) {
	t.Parallel()
	const others = "func TestNames(t *testing.T) {}\n\nfunc TestUses(t *testing.T) {}\n\nfunc TestOther(t *testing.T) {}\n"
	for name, more := range map[string]map[string]string{
		"no other file": {
			"e2e/x/x_test.go": withImports("x", others),
			"e2e/x/y_test.go": withImports("x_test", "func TestSee(t *testing.T) { _ = fmt.Sprint(box.Box{}) }\n"),
		},
		"a type that a test file lends the external test package": {
			"e2e/x/x_test.go": withImports("x", "type Held struct{ box box.Box }\n\n"+others),
			"e2e/x/y_test.go": "package x_test\n\nimport (\n\t\"fmt\"\n\t\"testing\"\n\n\t\"example.com/repo/e2e/x\"\n)\n\nfunc TestSee(t *testing.T) { _ = fmt.Sprint(x.Held{}) }\n",
		},
		"a method that a test file adds to a type, on a value of a package between": {
			"e2e/x/x.go":        withImports("x", "type Pool struct{ box box.Box }\n"),
			"e2e/x/x_test.go":   withImports("x", "func (p *Pool) Next() *Pool { return p }\n\n"+others),
			"e2e/x/y_test.go":   "package x_test\n\nimport (\n\t\"fmt\"\n\t\"testing\"\n\n\t\"example.com/repo/libs/pool\"\n)\n\nfunc TestSee(t *testing.T) {\n\tp := pool.New().Next()\n\t_ = fmt.Sprint(p)\n}\n",
			"libs/pool/pool.go": "package pool\n\nimport \"example.com/repo/e2e/x\"\n\nfunc New() *x.Pool { return &x.Pool{} }\n",
		},
		"a package whose name ends in _test": {
			"e2e/x/x.go":      withImports("x_test", "type held struct{ box box.Box }\n"),
			"e2e/x/x_test.go": withImports("x_test", others+"\nfunc TestSee(t *testing.T) { _ = fmt.Sprint(held{}) }\n"),
		},
	} {
		in := wholeInput(t, "", more)
		in.Map.Packages["e2e/x"] = testimpact.Package{Imports: []string{"libs/box", "libs/see"}}
		if more["libs/pool/pool.go"] != "" {
			in.Map.Packages["libs/pool"] = testimpact.Package{Imports: []string{"e2e/x"}}
			in.Map.Packages["e2e/x"] = testimpact.Package{Imports: []string{"libs/box", "libs/pool", "libs/see"}}
		}
		if got, plan := wholePicks(t, in); !slices.Equal(got, []string{"TestSee"}) {
			t.Errorf("%s: picked %q, want TestSee; the plan says %q", name, got, plan.Notes)
		}
	}
}

// What runs as a process starts reads a value in every test whose binary
// links the package, what tests execute only sometimes may in every test that
// executed the package, and what stands for a function that went may in every
// test that executed that one: TestNames and TestUses have no such code in
// their record.
func TestAFieldReachesWhoMayRunCodeThatItsRecordDoesNotHold(t *testing.T) {
	t.Parallel()
	const see = "func See(b box.Box) string { return fmt.Sprint(b) }\n"
	for name, c := range map[string]struct {
		start, see      string
		sometimes, lost bool
	}{
		"a variable of a package that a test links":          {start: "var crate = show.Text(" + boxed + ")\n"},
		"an init function of one":                            {start: "func init() { show.Text(" + boxed + ") }\n"},
		"a function that a test executes sometimes":          {see: see, sometimes: true},
		"a function that may be a new name of one that went": {see: see, lost: true},
	} {
		in := wholeInput(t, c.see, map[string]string{"libs/start/start.go": withImports("start", c.start)}, "init")
		in.Map.Packages["e2e/x"] = testimpact.Package{Imports: []string{"libs/see", "libs/start"}}
		in.Map.Packages["libs/start"] = testimpact.Package{Imports: []string{"libs/box", "libs/show"}}
		if c.sometimes {
			in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, "libs/see/see.go#See")}
		}
		if c.lost {
			for at := range in.Map.Tests {
				in.Map.Tests[at].Lost = []string{"libs/see"}
			}
		}
		if got, plan := wholePicks(t, in); !slices.Contains(got, "TestNames") || !slices.Contains(got, "TestUses") {
			t.Errorf("%s: picked %q, want TestNames and TestUses among them; the plan says %q", name, got, plan.Notes)
		}
	}
}

// A function that reads a value whole, and that a test executed in one
// recording and not in another, may run in every test that links it and came
// to where the way to it may turn off: a function that does not always run the
// same blocks, or a package of which a function does not always run. TestNames
// executed libs/turn, which goes on to libs/deep at times, and TestUses libs/see
// alone.
func TestAFieldReachesWhoMayTakeAnotherWayToTheCodeThatReadsAValue(t *testing.T) {
	t.Parallel()
	const see, turn, deep = "libs/see/see.go#Names", "libs/turn/turn.go#Turn", "libs/deep/deep.go#Deep"
	for name, c := range map[string]struct {
		// sometimes are the functions that a test does not always execute, and
		// blocks one of which it does not always execute the same blocks.
		sometimes []string
		blocks    string
		// linked is whether the tests link libs/deep.
		linked bool
		want   []string
	}{
		"code that always runs":                                         {linked: true, want: []string{"TestSee"}},
		"code that runs at times":                                       {sometimes: []string{deep}, linked: true, want: []string{"TestSee"}},
		"beside a function of another package that does so":             {sometimes: []string{deep, "libs/turn/turn.go#Late"}, linked: true, want: []string{"TestNames", "TestSee"}},
		"beside a function that does not always run the same blocks":    {sometimes: []string{deep}, blocks: turn, linked: true, want: []string{"TestNames", "TestSee"}},
		"beside one, where the code always runs":                        {blocks: turn, linked: true, want: []string{"TestSee"}},
		"beside one, of which only the test that ran it links the code": {sometimes: []string{deep}, blocks: turn, want: []string{"TestSee"}},
	} {
		in := wholeInput(t, "", map[string]string{
			"libs/deep/deep.go": withImports("deep", "func Deep(b box.Box) string { return fmt.Sprint(b) }\n"),
			"libs/turn/turn.go": "package turn\n\nfunc Turn() {}\n\nfunc Late() {}\n",
			"e2e/y/y_test.go":   "package y\n\nimport \"testing\"\n\nfunc TestSee(t *testing.T) {}\n",
		})
		packages := maps.Clone(in.Map.Packages)
		packages["libs/turn"], packages["libs/deep"] = testimpact.Package{}, testimpact.Package{Imports: []string{"libs/box"}}
		packages["e2e/x"] = testimpact.Package{Imports: []string{"libs/see", "libs/turn"}}
		packages["e2e/y"] = testimpact.Package{Imports: []string{"libs/deep"}}
		if c.linked {
			packages["e2e/x"] = testimpact.Package{Imports: []string{"libs/deep", "libs/see", "libs/turn"}}
		}
		rec := func(pkg, name string, millis int64, funcs ...string) testimpact.Recorded {
			return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: millis}, Funcs: funcs}
		}
		in.Map = mapOf(in.Map.Funcs, []testimpact.Recorded{
			rec("e2e/x", "TestNames", 50, see, turn), rec("e2e/x", "TestUses", 1, see), rec("e2e/x", "TestOther", 1, turn), rec("e2e/y", "TestSee", 1, deep),
		}, packages)
		in.Tests = map[string][]string{"e2e/x": {"TestNames", "TestUses", "TestOther"}, "e2e/y": {"TestSee"}}
		for _, key := range c.sometimes {
			in.Map.Sometimes = append(in.Map.Sometimes, slices.Index(in.Map.Funcs, key))
		}
		slices.Sort(in.Map.Sometimes)
		if c.blocks != "" {
			in.Map.Blocks = make([]*testimpact.FuncBlocks, len(in.Map.Funcs))
			in.Map.Blocks[slices.Index(in.Map.Funcs, c.blocks)] = &testimpact.FuncBlocks{Sometimes: "80"}
		}
		got, plan := wholePicks(t, in)
		// TestUses is the cheapest of its package, and compiles it.
		got = slices.DeleteFunc(got, func(name string) bool { return name == "TestUses" })
		if slices.Sort(got); !slices.Equal(got, c.want) {
			t.Errorf("%s: picked %q, want %q; the plan says %q", name, got, c.want, plan.Notes)
		}
	}
}

// What a test's own process does not execute may be in another's record, or in
// none: what the holder of its package executed, what one process builds for
// the others, and what no recording can see. TestNames and TestUses executed
// none of libs/fix, which reads a value whole.
func TestAFieldReachesWhomCodeOfAnotherProcessServes(t *testing.T) {
	t.Parallel()
	const fix = "libs/fix/fix.go#Fix"
	every, sees := []string{"TestNames", "TestSee", "TestUses"}, []string{"TestSee"}
	for name, c := range map[string]struct {
		edit func(in *testimpact.Input)
		want []string
	}{
		"no other process": {func(*testimpact.Input) {}, sees},
		"the holder of the package": {func(in *testimpact.Input) {
			in.Map.Holders = []testimpact.Holder{{Version: testimpact.HolderVersion, Package: "e2e/x", Executed: []int{slices.Index(in.Map.Funcs, fix)}}}
		}, every},
		"a holder that executed something else": {func(in *testimpact.Input) {
			in.Map.Holders = []testimpact.Holder{{Version: testimpact.HolderVersion, Package: "e2e/x", Executed: []int{slices.Index(in.Map.Funcs, "libs/show/show.go#Label")}}}
		}, sees},
		"a holder that executed a function which went from the package": {func(in *testimpact.Input) {
			in.Map.Holders = []testimpact.Holder{{Version: testimpact.HolderVersion, Package: "e2e/x", Lost: []string{"libs/fix"}}}
		}, every},
		"a holder whose record cannot be read": {func(in *testimpact.Input) {
			in.Map.Holders = []testimpact.Holder{{Version: testimpact.HolderVersion + 1, Package: "e2e/x"}}
		}, every},
		"the holder of another package": {func(in *testimpact.Input) {
			in.Map.Holders = []testimpact.Holder{{Version: testimpact.HolderVersion, Package: "e2e/y", Executed: []int{slices.Index(in.Map.Funcs, fix)}}}
		}, sees},
		"state that one test builds": {func(in *testimpact.Input) {
			in.Config.Shared = []testimpact.Share{{Package: "libs/see", Entry: "libs/see/see.go#Names", Paths: []string{"libs/fix/"}, Why: "a store"}}
		}, every},
		"state whose entry the map does not hold": {func(in *testimpact.Input) {
			in.Config.Shared = []testimpact.Share{{Package: "libs/see", Entry: "libs/see/see.go#Gone", Paths: []string{"libs/fix/"}, Why: "a store"}}
		}, every},
		"state of other paths": {func(in *testimpact.Input) {
			in.Config.Shared = []testimpact.Share{{Package: "libs/see", Entry: "libs/see/see.go#Names", Paths: []string{"libs/show/"}, Why: "a store"}}
		}, sees},
		"code that no recording could see": {func(in *testimpact.Input) { in.Map = withoutFunctions(in.Map, "libs/fix/fix.go") }, []string{"TestNames", "TestUses"}},
		"code that came with the change": {func(in *testimpact.Input) {
			in.Map = withoutFunctions(in.Map, "libs/fix/fix.go")
			in.Source.(source).old["libs/fix/fix.go"] = withImports("fix", "func Name(b box.Box) string { return fmt.Sprint(b.Name) }\n")
			in.Source.(source).updated["libs/fix/fix.go"] = in.Source.(source).old["libs/fix/fix.go"] + "\nfunc Fix(b box.Box) string { return fmt.Sprint(b) }\n"
			in.Changes = append(in.Changes, testimpact.Change{Path: "libs/fix/fix.go", Status: 'M'})
		}, []string{"TestNames"}},
	} {
		in := wholeInput(t, "", map[string]string{"libs/fix/fix.go": withImports("fix", "func Fix(b box.Box) string { return fmt.Sprint(b) }\n")})
		in.Map.Packages["libs/fix"] = testimpact.Package{Imports: []string{"libs/box"}}
		in.Map.Packages["e2e/x"] = testimpact.Package{Imports: []string{"libs/fix", "libs/see"}}
		c.edit(&in)
		if got, plan := wholePicks(t, in); !slices.Equal(got, c.want) {
			t.Errorf("%s: picked %q, want %q; the plan says %q", name, got, c.want, plan.Notes)
		}
	}
}

// Code from outside that imports a package of the workspace comes to what the
// package exports, and no function of the workspace gave it away: every test
// that links the package may run such code. Nobody else reads a value whole.
func TestAFieldReachesWhoLinksWhatCodeFromOutsideImports(t *testing.T) {
	t.Parallel()
	const hands = "type Hand interface{ Take(b box.Box) string }\n\nfunc Give(h Hand) string { return h.Take(" + boxed + ") }\n"
	for name, c := range map[string]struct {
		gen     string
		outside []string
		every   bool
	}{
		"the type":                                  {"", []string{"libs/box"}, true},
		"an interface type that asks for one":       {hands, []string{"libs/gen"}, true},
		"one, where nobody from outside knows it":   {hands, []string{}, false},
		"one, where somebody knows another":         {hands, []string{"libs/show"}, false},
		"a function that returns one":               {"func Make() (n int, b *box.Box) { return 1, nil }\n", []string{"libs/gen"}, true},
		"a function that calls one with it":         {"func Each(do func(box.Box)) { do(" + boxed + ") }\n", []string{"libs/gen"}, true},
		"a variable of a type that holds one":       {"type row struct{ box box.Box }\n\nvar Last row\n", []string{"libs/gen"}, true},
		"a type with a method that returns one":     {"type Shelf struct{ n int }\n\nfunc (Shelf) Top() box.Box { return " + boxed + " }\n", []string{"libs/gen"}, true},
		"another name of the type":                  {"type Crate = box.Box\n", []string{"libs/gen"}, true},
		"a generic function that stands for one":    {"func Each[E any](list []E, do func(E)) { do(list[0]) }\n\nfunc name() { Each([]box.Box{}, func(b box.Box) { _ = b.Name }) }\n", []string{"libs/gen"}, true},
		"names of which it can use none":            {"type shelf struct{ n int }\n\nfunc (shelf) Top() box.Box { return " + boxed + " }\n\nfunc top() box.Box { return shelf{}.Top() }\n\nvar last = top()\n", []string{"libs/gen"}, false},
		"a function that only takes its name of it": {"func Name(name string) string { return box.Box{Name: name}.Name }\n", []string{"libs/gen"}, false},
	} {
		in := wholeInput(t, "func See(b box.Box) string { return b.Name }\n", map[string]string{"libs/gen/gen.go": withImports("gen", c.gen)})
		in.Map.Packages["libs/gen"] = testimpact.Package{Imports: []string{"libs/box"}}
		in.Map.Packages["libs/see"] = testimpact.Package{Imports: []string{"libs/box", "libs/gen", "libs/show"}}
		in.Map.Outside = c.outside
		want := []string{"TestNames"}
		if c.every {
			want = []string{"TestNames", "TestSee", "TestUses"}
		}
		if got, plan := wholePicks(t, in); !slices.Equal(got, want) {
			t.Errorf("%s: picked %q, want %q; the plan says %q", name, got, want, plan.Notes)
		}
	}
}

// Where the tree does not show all the code that may hold a value of the
// type, every test that a change of it reaches is picked, and the plan says
// why. What does not know the type says nothing of it.
func TestAFieldReachesEveryUserWhereTheSourceDoesNotTell(t *testing.T) {
	t.Parallel()
	const see = "func See() string { return show.Label(" + boxed + ") }\n"
	// generated is a package that no file of the tree belongs to.
	generated := func(in *testimpact.Input, imports ...string) {
		in.Map.Packages["libs/gen"] = testimpact.Package{Imports: imports}
		in.Map.Packages["libs/see"] = testimpact.Package{Imports: []string{"libs/box", "libs/show", "libs/gen"}}
	}
	held := func(in *testimpact.Input, file, text string) {
		in.Source.(source).old[file], in.Source.(source).updated[file] = text, text
	}
	// recorded makes the map anew, with functions that every test executed
	// too, and without those of files that no pass builds.
	recorded := func(in *testimpact.Input, funcs ...string) {
		known := slices.DeleteFunc(slices.Clone(in.Map.Funcs), func(key string) bool {
			file, _, _ := strings.Cut(key, "#")
			return strings.HasPrefix(in.Source.(source).updated[file], "//go:build ignore")
		})
		var tests []testimpact.Recorded
		for _, one := range in.Map.Tests {
			rec := testimpact.Recorded{Test: testimpact.Test{Package: one.Package, Name: one.Name, Passed: true, Millis: one.Millis}, Funcs: slices.Clone(funcs)}
			for _, at := range one.Executed {
				rec.Funcs = append(rec.Funcs, in.Map.Funcs[at])
			}
			tests = append(tests, rec)
		}
		in.Map = mapOf(known, tests, in.Map.Packages)
	}
	cases := []struct {
		name string
		edit func(in *testimpact.Input)
		// why is what the plan says, "" where the source tells.
		why string
	}{
		{"all is there", func(*testimpact.Input) {}, ""},
		{"a generated package that knows the type", func(in *testimpact.Input) { generated(in, "libs/box") }, "the tree does not hold a Go file of libs/gen, which may hold a value of it"},
		{"a generated package that knows an interface it is given as", func(in *testimpact.Input) { generated(in, "libs/show") }, "the tree does not hold a Go file of libs/gen, which may hold a value of it"},
		{"a generated package that knows neither", func(in *testimpact.Input) { generated(in) }, ""},
		{"a generated package that knows one, of a test binary that does not link the type", func(in *testimpact.Input) {
			in.Map.Packages["libs/gen"] = testimpact.Package{Imports: []string{"libs/show"}}
			in.Map.Packages["e2e/z"] = testimpact.Package{Imports: []string{"libs/gen"}}
			in.Map.Tests = append(in.Map.Tests, testimpact.Test{Package: "e2e/z", Name: "TestFar", Passed: true})
			in.Tests["e2e/z"] = []string{"TestFar"}
		}, ""},
		{"a generated package that is there", func(in *testimpact.Input) {
			generated(in, "libs/box")
			held(in, "libs/gen/gen.go", "package gen\n")
		}, ""},
		{"a package of test files alone", func(in *testimpact.Input) {
			generated(in, "libs/box")
			held(in, "libs/gen/gen_test.go", "package gen\n")
		}, ""},
		{"an external test package", func(in *testimpact.Input) {
			const repo = "example.com/repo/"
			in.Map.Packages["e2e/x_test"] = testimpact.Package{Imports: []string{"libs/box"}}
			in.Map.SetLinked(map[string][]string{"e2e/x": {repo + "e2e/x", repo + "e2e/x_test", repo + "libs/box", repo + "libs/see", repo + "libs/show"}})
		}, ""},
		{"a package that a landing took away", func(in *testimpact.Input) {
			generated(in, "libs/box")
			in.Since = append(in.Since, testimpact.Change{Path: "libs/gen/gen.go", Status: 'D'})
		}, ""},
		{"a generated file of its own package", func(in *testimpact.Input) { recorded(in, "libs/box/zz_gen.go#Box.Text") }, "the tree does not hold libs/box/zz_gen.go, which may hold a value of it"},
		{"a generated file of a package that holds one", func(in *testimpact.Input) { recorded(in, "libs/see/zz_gen.go#Row.Text") }, "the tree does not hold libs/see/zz_gen.go, which may hold a value of it"},
		{"a generated package that gets one from a function", func(in *testimpact.Input) {
			held(in, "libs/make/make.go", "package make\n\nimport \"example.com/repo/libs/box\"\n\nfunc New() []*box.Box { return nil }\n")
			in.Map.Packages["libs/make"] = testimpact.Package{Imports: []string{"libs/box"}}
			generated(in, "libs/make")
		}, "the tree does not hold a Go file of libs/gen, which may hold a value of it"},
		{"one that gets another from a variable", func(in *testimpact.Input) {
			held(in, "libs/make/make.go", "package make\n\nimport \"example.com/repo/libs/box\"\n\nvar size = len(box.Box{}.Name)\n\nvar Lid box.Lid\n")
			in.Map.Packages["libs/make"] = testimpact.Package{Imports: []string{"libs/box"}}
			generated(in, "libs/make")
		}, ""},
		{"one that gets one from a variable", func(in *testimpact.Input) {
			held(in, "libs/make/make.go", "package make\n\nimport \"example.com/repo/libs/box\"\n\nvar Last = &box.Box{}\n")
			in.Map.Packages["libs/make"] = testimpact.Package{Imports: []string{"libs/box"}}
			generated(in, "libs/make")
		}, "the tree does not hold a Go file of libs/gen, which may hold a value of it"},
		{"generated types beside code that names them", func(in *testimpact.Input) {
			held(in, "libs/see/row.go", "package see\n\nimport \"example.com/repo/libs/box\"\n\nfunc row(b box.Box) string { return newRow(b).Name }\n")
		}, "the tree does not hold what declares newRow in libs/see, which may hold a value of it"},
		{"a generated type that a function takes", func(in *testimpact.Input) {
			held(in, "libs/see/row.go", "package see\n\nfunc row(r Row) string { return r.Name }\n")
		}, "the tree does not hold what declares Row in libs/see, which may hold a value of it"},
		{"a generated name of another package", func(in *testimpact.Input) {
			held(in, "libs/see/row.go", "package see\n\nimport \"example.com/repo/libs/show\"\n\nfunc row() string { return show.Row{}.Name }\n")
		}, "the tree does not hold what declares Row in libs/show, which may hold a value of it"},
		{"a generated method", func(in *testimpact.Input) {
			held(in, "libs/see/row.go", "package see\n\ntype row struct{ Name string }\n\nfunc text(r row) string { return r.Text() }\n")
		}, "the tree does not hold what declares Text in libs/see, which may hold a value of it"},
		{"a generated method of the type", func(in *testimpact.Input) {
			held(in, "libs/see/row.go", "package see\n\nimport \"example.com/repo/libs/box\"\n\nfunc row(b *box.Box) string { return b.Text() }\n")
		}, "the tree does not hold what declares Text in libs/box, which may hold a value of it"},
		{"a method of a generated type", func(in *testimpact.Input) {
			held(in, "libs/box/kind.go", "package box\n\nfunc (k Kind) Text() string { return \"\" }\n")
		}, "the tree does not hold what declares Kind in libs/box, which may hold a value of it"},
		{"a name that only a test file declares", func(in *testimpact.Input) {
			held(in, "libs/see/row.go", "package see\n\nfunc row() string { return text() }\n")
			held(in, "libs/see/row_test.go", "package see\n\nfunc text() string { return \"\" }\n")
		}, "the tree does not hold what declares text in libs/see, which may hold a value of it"},
		{"generated names of a package that imports the type's since the map", func(in *testimpact.Input) {
			held(in, "libs/far/far.go", "package far\n\nimport \"example.com/repo/libs/box\"\n\nfunc size() int { return len(rows[box.Box{}.Name]) }\n")
			in.Map.Packages["libs/far"] = testimpact.Package{}
			in.Map.Packages["libs/see"] = testimpact.Package{Imports: []string{"libs/box", "libs/far", "libs/show"}}
		}, "the tree does not hold what declares rows in libs/far, which may hold a value of it"},
		{"generated names of a package that knows nothing of it", func(in *testimpact.Input) {
			held(in, "libs/plain/plain.go", "package plain\n\nfunc Text(r Row) string { return r.Text() }\n")
			in.Map.Packages["libs/plain"] = testimpact.Package{}
			in.Map.Packages["libs/see"] = testimpact.Package{Imports: []string{"libs/box", "libs/plain", "libs/show"}}
		}, ""},
		{"names from outside", func(in *testimpact.Input) {
			held(in, "libs/see/row.go", "package see\n\nimport (\n\t\"example.org/go-lib/v2\"\n\t. \"example.org/lib/lru\"\n\talias \"example.org/other\"\n)\n\nfunc row(e Entry) string { return lib.Text(alias.Text(Text(e))) }\n")
		}, ""},
		{"more names of packages than the file imports", func(in *testimpact.Input) {
			held(in, "libs/see/row.go", "package see\n\nimport \"example.org/go-lib/v2\"\n\nfunc row() string { return lib.Text(rows.Last) }\n")
		}, "the tree does not hold what declares lib or rows in libs/see, which may hold a value of it"},
		{"a package of programs that a file imports with a dot", func(in *testimpact.Input) {
			held(in, "libs/see/row.go", "package see\n\nimport . \"os/exec\"\n\nfunc row(name string) error { return Command(name).Run() }\n")
		}, "libs/see/row.go imports os/exec with a dot"},
		{"a file that is not given", func(in *testimpact.Input) {
			in.Source = withheld{in.Source.(source), "libs/show/show.go"}
		}, "libs/show/show.go cannot be read"},
		{"a file of another package beside the others", func(in *testimpact.Input) {
			held(in, "libs/show/zz.go", "package other\n\nfunc other() {}\n")
		}, "libs/show/zz.go is of another package than the files beside it"},
		{"documentation beside the others", func(in *testimpact.Input) {
			held(in, "libs/show/doc.go", "package documentation\n")
		}, ""},
		{"a file that the change took away", func(in *testimpact.Input) {
			recorded(in, "libs/see/zz_gen.go#Row.Text")
			in.Source.(source).old["libs/see/zz_gen.go"] = "package see\n"
			in.Changes = append(in.Changes, testimpact.Change{Path: "libs/see/zz_gen.go", Status: 'D'})
		}, ""},
		{"a file that does not parse", func(in *testimpact.Input) { held(in, "libs/show/broken.go", "package show\n\nfunc {") }, "libs/show/broken.go does not parse"},
		{"a file that does not parse, and that no pass builds", func(in *testimpact.Input) {
			held(in, "libs/show/broken.go", "//go:build ignore\n\npackage show\n\nfunc {")
		}, ""},
		{"a file that no pass builds", func(in *testimpact.Input) {
			in.Source.(source).old["libs/box/box.go"] = "//go:build ignore\n\n" + in.Source.(source).old["libs/box/box.go"]
			in.Source.(source).updated["libs/box/box.go"] = "//go:build ignore\n\n" + in.Source.(source).updated["libs/box/box.go"]
			recorded(in)
		}, "no test binary holds the declaration of Box"},
		{"a map of tests of another kind", func(in *testimpact.Input) { in.Map.Imported = true }, "the map holds no Go tests"},
		{"a map that an older version recorded", func(in *testimpact.Input) { in.Map.Outside = nil }, "the map does not say which packages code from outside the workspace imports"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := wholeInput(t, see, nil, "Text", "Whole", "Print", "Count", "Pair.Text", "Pair.First")
			c.edit(&in)
			got, plan := wholePicks(t, in)
			want := []string{"TestNames"}
			if c.why != "" {
				want = []string{"TestNames", "TestSee", "TestUses"}
			}
			if !slices.Equal(got, want) {
				t.Errorf("picked %q, want %q; the plan says %q", got, want, plan.Notes)
			}
			if said := strings.Join(plan.Notes, "\n"); c.why != "" && !strings.HasSuffix(said, "every test that a change of a type reaches is picked, for "+c.why) {
				t.Errorf("the plan says %q, want why every test is picked: %q", said, c.why)
			}
		})
	}
}

// Where no test reaches the type, the source is not asked, and the plan has
// nothing to say.
func TestAFieldOfATypeThatNoTestReachesPicksNobody(t *testing.T) {
	t.Parallel()
	in := wholeInput(t, "", nil)
	in.Map.Tests = slices.DeleteFunc(in.Map.Tests, func(one testimpact.Test) bool { return one.Name != "TestOther" })
	in.Tests = map[string][]string{"e2e/x": {"TestOther"}}
	in.Map.Outside = nil
	if plan := selectPlan(t, in); plan.Mode != testimpact.ModeEmpty || len(plan.Notes) > 0 || !slices.Equal(plan.Unreached, []string{"libs/box/box.go"}) {
		t.Errorf("the plan is %s, picks %+v, says %q and names %q as what reaches no test, want an empty one that says nothing and names the file", plan.Mode, plan.Picks, plan.Notes, plan.Unreached)
	}
}

// The source is read as the test binaries hold it: a function or a type that
// two builds of a package declare counts by both, a file that a variant alone
// builds counts too, and the name of a package that only its path hints at
// hides nothing.
func TestAFieldReachesWhoReadsAValueWholeInAnyBuild(t *testing.T) {
	t.Parallel()
	const box = "import \"example.com/repo/libs/box\"\n"
	const plain, proxied = "//go:build !viaproxy\n\n", "//go:build viaproxy\n\n"
	cases := []struct {
		name string
		more map[string]string
	}{
		{"a file of a variant", map[string]string{"libs/see/proxy.go": proxied + "package see\n\nimport \"fmt\"\n" + box + "\nfunc text(b box.Box) string { return fmt.Sprint(b) }\n"}},
		{"a function that two builds declare", map[string]string{
			"libs/see/plain.go": plain + "package see\n\n" + box + "\nfunc text(b box.Box) string { return b.Name }\n",
			"libs/see/proxy.go": proxied + "package see\n\nimport \"fmt\"\n" + box + "\nfunc text(b box.Box) string { return fmt.Sprint(b) }\n",
		}},
		{"a result of a function that two builds declare", map[string]string{
			"libs/see/plain.go": plain + "package see\n\n" + box + "\nfunc text(b box.Box) any { return b.Name }\n",
			"libs/see/proxy.go": proxied + "package see\n\n" + box + "\nfunc text(b box.Box) (n int, v any) { return 1, b }\n",
		}},
		{"a type that two builds declare", map[string]string{
			"libs/see/plain.go": plain + "package see\n\ntype held struct{ n int }\n",
			"libs/see/proxy.go": proxied + "package see\n\n" + box + "\ntype held struct{ box box.Box }\n",
			"libs/see/text.go":  "package see\n\nimport \"fmt\"\n\nfunc text(h held) string { return fmt.Sprint(h) }\n",
		}},
		{"a type of a file of a variant that no recording knows", map[string]string{
			"libs/see/plain.go": plain + "package see\n\ntype held struct{ n int }\n",
			"libs/see/fresh.go": proxied + "package see\n\n" + box + "\ntype held struct{ box box.Box }\n\nfunc (held) size() int { return 1 }\n",
			"libs/see/text.go":  "package see\n\nimport \"fmt\"\n\nfunc text(h held) string { return fmt.Sprint(h) }\n",
		}},
		{"an import whose name is not that of its path", map[string]string{
			"libs/see/text.go": "package see\n\nimport (\n\t\"fmt\"\n\n\t\"example.org/lib/crate\"\n)\n\nfunc text() string { return fmt.Sprint(crate(), lru.Size) }\n",
			"libs/see/make.go": "package see\n\n" + box + "\nfunc crate() box.Box { return box.Box{} }\n",
		}},
		{"one that has the name of another import", map[string]string{
			"libs/see/text.go": "package see\n\nimport (\n\t\"fmt\"\n\n\t\"example.org/lib/box\"\n\n\t\"example.com/repo/libs/box\"\n)\n\nfunc text() string { return fmt.Sprint(box.Box{}, lru.Size) }\n",
		}},
		{"one that has a predeclared name", map[string]string{
			"libs/see/text.go": "package see\n\nimport (\n\t\"fmt\"\n\n\t\"example.org/lib/any\"\n\n\t\"example.com/repo/libs/box\"\n)\n\nfunc text(b box.Box) any { return fmt.Sprint(any(b), lru.Size) }\n",
		}},
		{"an instance of a generic type of the workspace and of an unknown one", map[string]string{
			"libs/see/text.go": "package see\n\nimport (\n\t\"fmt\"\n\n\t\"example.org/lib/lru\"\n\n\t\"example.com/repo/libs/box\"\n)\n\ntype both[A, B any] struct{ a A; b B }\n\nfunc text(b both[lru.Key, box.Box]) string { return fmt.Sprint(b) }\n",
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			in := wholeInput(t, "func See(b box.Box) string { return b.Name }\n", c.more)
			in.Config.Variants = []testimpact.Variant{{Name: "proxy", Tags: []string{"viaproxy"}}}
			in.Map = withoutFunctions(in.Map, "libs/see/fresh.go")
			if got, plan := wholePicks(t, in); !slices.Equal(got, []string{"TestSee"}) {
				t.Errorf("picked %q, want TestSee; the plan says %q", got, plan.Notes)
			}
		})
	}
}

// A test whose record is older than the code it runs may read a value whole
// by code that its record does not hold: it is picked as for any change of
// the type, and no other test is, at every level. A landing that only gave
// another type a field makes no record old where nobody reads a value of that
// whole.
func TestAFieldReachesATestWhoseRecordIsOld(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		// see is the code that TestSee executed, in which landed took the
		// place of was.
		see, was, landed string
		want             []string
	}{
		"a landing that changed a function": {
			"func See(b box.Box) string { return b.Name }\n\nfunc Read(b box.Box) string { return b.Name }\n", "b.Name + b.Name }\n\nfunc Names", "b.Name }\n\nfunc Names", []string{"TestNames", "TestSee"},
		},
		"a landing that gave another type a field": {
			"type Crate struct{ Name, Lid string }\n\nfunc Open(c Crate, b box.Box) string { return c.Name + b.Name }\n", "Crate struct{ Name string }", "Crate struct{ Name, Lid string }", []string{"TestNames"},
		},
	} {
		in := wholeInput(t, c.see, nil)
		tree := in.Source.(source)
		base := maps.Clone(tree.old)
		tree.old["libs/see/see.go"] = strings.Replace(base["libs/see/see.go"], c.landed, c.was, 1)
		in.Source = baseSource{source: tree, base: base}
		in.Since = []testimpact.Change{{Path: "libs/see/see.go", Status: 'M'}}
		for _, level := range []string{"db+came", "came"} {
			in.Levels = testimpact.Levels{Stale: level}
			if got, plan := wholePicks(t, in); !slices.Equal(got, c.want) {
				t.Errorf("%s: at the level %s picked %q, want %q; the plan says %q", name, level, got, c.want, plan.Notes)
			}
		}
	}
}

// Of the tests that a new field reaches, and that see nothing of it, one of
// each package runs, for the package may compile no more: the cheapest, but a
// test that may see the field does it too. The reason says so.
func TestAFieldLeavesOneTestOfEachPackageToCompileIt(t *testing.T) {
	t.Parallel()
	in := wholeInput(t, "func See(b box.Box) string { return fmt.Sprint(b) }\n", map[string]string{"e2e/y/y_test.go": "package y\n\nimport \"testing\"\n\nfunc TestLong(t *testing.T) {}\n\nfunc TestShort(t *testing.T) {}\n\nfunc TestFree(t *testing.T) {}\n"})
	names := []string{"libs/see/see.go#Names"}
	rec := func(pkg, name string, millis int64, funcs []string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: millis}, Funcs: funcs}
	}
	in.Map.Packages["e2e/y"] = testimpact.Package{Imports: []string{"libs/see"}}
	in.Map = mapOf(nil, []testimpact.Recorded{
		rec("e2e/x", "TestNames", 1, names), rec("e2e/x", "TestSee", 50, []string{"libs/see/see.go#See"}), rec("e2e/x", "TestOther", 1, nil), rec("e2e/x", "TestUses", 1, names),
		rec("e2e/y", "TestLong", 60, names), rec("e2e/y", "TestShort", 20, names), rec("e2e/y", "TestFree", 1, nil),
	}, in.Map.Packages)
	in.Tests["e2e/y"] = []string{"TestLong", "TestShort", "TestFree"}
	got, plan := wholePicks(t, in)
	if !slices.Equal(got, []string{"TestSee", "TestShort"}) || len(plan.Unreached) > 0 {
		t.Errorf("picked %q, and %q reach no test, want TestSee of e2e/x and TestShort of e2e/y; the plan says %q", got, plan.Unreached, plan.Notes)
	}
	_, reasons := picked(plan)
	for name, want := range map[string]string{
		"TestSee":   "executed libs/see/see.go See, which uses Box, changed in libs/box/box.go",
		"TestShort": "compiles its package, of which a test executed or holds code that uses Box, changed in libs/box/box.go",
	} {
		if reasons[name] != want {
			t.Errorf("the reason of %s is %q, want %q", name, reasons[name], want)
		}
	}
	if want := "libs/box/box.go only gives fields to Box or takes some: of 5 tests that a change of a type reaches, 4 executed no code that may read a value of it whole"; !slices.Contains(plan.Notes, want) {
		t.Errorf("the plan says %q, want %q among it", plan.Notes, want)
	}
}

// Where another rule picks a test of the package, that one compiles it. A level
// that leaves out what the other rule picks takes one of these tests, the
// cheapest, and none beside one that still runs.
func TestAFieldLeavesNoTestToCompileAPackageOfWhichAnotherRuns(t *testing.T) {
	t.Parallel()
	in := wholeInput(t, "", map[string]string{"e2e/y/y_test.go": "package y\n\nimport \"testing\"\n\nfunc TestLong(t *testing.T) {}\n\nfunc TestMid(t *testing.T) {}\n\nfunc TestShort(t *testing.T) {}\n"})
	const names, label, count = "libs/see/see.go#Names", "libs/show/show.go#Label", "libs/show/show.go#Count"
	rec := func(pkg, name string, millis int64, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: millis}, Funcs: funcs}
	}
	in.Map.Packages["e2e/y"] = testimpact.Package{Imports: []string{"libs/see"}}
	in.Map = mapOf(nil, []testimpact.Recorded{
		rec("e2e/x", "TestNames", 1, names, label), rec("e2e/x", "TestUses", 1, names, label), rec("e2e/x", "TestSee", 50, count), rec("e2e/x", "TestOther", 1),
		rec("e2e/y", "TestLong", 60, names, label), rec("e2e/y", "TestMid", 40, names, label), rec("e2e/y", "TestShort", 20, names),
	}, in.Map.Packages)
	in.Tests["e2e/y"] = []string{"TestLong", "TestMid", "TestShort"}
	// A function changes that a test executes in one run and not in another.
	tree := in.Source.(source)
	tree.old["libs/show/show.go"] = strings.Replace(tree.old["libs/show/show.go"], "return len(list)", "return cap(list)", 1)
	in.Changes = append(in.Changes, testimpact.Change{Path: "libs/show/show.go", Status: 'M'})
	in.Map.Sometimes = []int{slices.Index(in.Map.Funcs, count)}
	for level, want := range map[string][]string{"package": {"TestNames", "TestSee", "TestUses", "TestLong", "TestMid"}, "function": {"TestSee", "TestMid"}} {
		in.Levels = testimpact.Levels{}.With(testimpact.RuleSometimes, level)
		if got, plan := wholePicks(t, in); !slices.Equal(got, want) {
			t.Errorf("at the level %s picked %q, want %q; the plan says %q", level, got, want, plan.Notes)
		}
	}
}

// The test that compiles a package is not picked at a level that leaves out
// every test of the package, nor at one that leaves out this test and keeps
// another one that reads a value whole.
func TestAFieldLeavesNoTestToCompileAPackageWhereALevelNeedsNone(t *testing.T) {
	t.Parallel()
	const see = "var first = " + boxed + "\n\nfunc Far() string { return first.Name }\n\nfunc FarWhole() string { return fmt.Sprint(first) }\n\nfunc Whole(b box.Box) string { return fmt.Sprint(b) }\n"
	in := wholeInput(t, see, map[string]string{
		"e2e/y/y_test.go": "package y\n\nimport \"testing\"\n\nfunc TestLong(t *testing.T) {}\n\nfunc TestShort(t *testing.T) {}\n",
		"e2e/z/z_test.go": "package z\n\nimport \"testing\"\n\nfunc TestFar(t *testing.T) {}\n\nfunc TestNear(t *testing.T) {}\n",
	})
	rec := func(pkg, name string, millis int64, fn string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: millis}, Funcs: []string{"libs/see/see.go#" + fn}}
	}
	in.Map.Packages["e2e/y"] = testimpact.Package{Imports: []string{"libs/see"}}
	in.Map.Packages["e2e/z"] = testimpact.Package{Imports: []string{"libs/see"}}
	in.Map = mapOf(nil, []testimpact.Recorded{
		rec("e2e/x", "TestNames", 1, "Names"), rec("e2e/x", "TestUses", 50, "Far"), rec("e2e/y", "TestLong", 60, "Far"), rec("e2e/y", "TestShort", 20, "Far"),
		rec("e2e/z", "TestNear", 60, "Whole"), rec("e2e/z", "TestFar", 20, "FarWhole"),
	}, in.Map.Packages)
	in.Tests = map[string][]string{"e2e/x": {"TestNames", "TestUses"}, "e2e/y": {"TestLong", "TestShort"}, "e2e/z": {"TestFar", "TestNear"}}
	if got, plan := wholePicks(t, in); !slices.Equal(got, []string{"TestNames", "TestShort", "TestFar", "TestNear"}) {
		t.Errorf("picked %q, want TestNames, TestShort, and both tests of e2e/z; the plan says %q", got, plan.Notes)
	}
	in.Levels = testimpact.Levels{DeclUses: "direct"}
	if got, plan := wholePicks(t, in); !slices.Equal(got, []string{"TestNames", "TestNear"}) {
		t.Errorf("at the level that follows no declaration picked %q, want TestNames and TestNear; the plan says %q", got, plan.Notes)
	}
}
