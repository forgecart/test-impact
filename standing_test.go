// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/forgecart/test-impact"
)

// How a file writes a name is read off its bytes, past its comments and into
// its strings, however they are written.
func TestHowAGoFileWritesAName(t *testing.T) {
	t.Parallel()
	const long = "ANameThatIsLongerThanTheSixtyThreeLettersByWhichALengthIsToldApart"
	for _, c := range []struct {
		name, src string
		want      []string
	}{
		{"a method of an interface type", "type T interface {\n\tHalf() int\n}", []string{"code", "head"}},
		{"one of an interface type on one line", "type T interface{ Half() int }", []string{"code", "head"}},
		{"the second there", "type T interface{ Whole(); Half() int }", []string{"code", "head"}},
		{"one behind a comment", "type T interface{ /* the half */ Half() int }", []string{"code", "head"}},
		{"one with a comment before what it takes", "type T interface{ Half /* of it */ () int }", []string{"code", "head"}},
		{"one below a comment", "type T interface{ // T.\n\tHalf\t() int }", []string{"code", "head"}},
		{"one below a comment of two lines", "type T interface{ int /* the\n half */ Half() int }", []string{"code", "head"}},
		{"one whose line starts with a comment", "type T interface {\n\tint\n\t/* the half */ Half() int\n}", []string{"code", "head"}},
		{"a call that starts a line", "Half(1)", []string{"code", "head"}},
		{"a call within one", "f(Half(1))", []string{"code"}},
		{"a line of a list", "Half,", []string{"code"}},
		{"a field", "Half int", []string{"code"}},
		{"a key", "{Half: 1}", []string{"code"}},
		{"a method", "func (x T) Half() {}", []string{"code"}},
		{"a selector", "x.Half + 1", []string{"code", "member"}},
		{"a call of one", "x.Half()", []string{"code", "member", "call"}},
		{"a call of one over two lines", "x.\n\tHalf (1)", []string{"code", "member", "call"}},
		{"a call of one with a comment in it", "x. /* the */ // half\n\tHalf /* of it */ ()", []string{"code", "member", "call"}},
		{"a call of one with nothing, and a dot", "x.Half().Name", []string{"code", "member"}},
		{"a call of one with something, and a dot", "x.Half(1).Name", []string{"code", "member", "call"}},
		{"a selector that is divided", "x.Half / 2", []string{"code", "member"}},
		{"a conversion, which looks like a call", "[]x.Half(nil)", []string{"code", "member", "call"}},
		{"a selector before a comment, which may stand before what a call takes", "f(x.Half /* of it */, 1)", []string{"code", "member", "call"}},
		{"the type of a parameter that takes many", "func f(x ...Half) {}", []string{"code"}},
		{"a selector of what an index gives", "x[1:].Half", []string{"code", "member"}},
		{"after a number", "x := 1.5 + Half", []string{"code"}},
		{"a comment", "// x.Half()\nx() // Half", nil},
		{"a comment between signs", "/* x.Half() \" */ x()", nil},
		{"a comment that ends nowhere", "/* x.Half()", nil},
		{"a line that ends nowhere", "// x.Half()", nil},
		{"a string", "x(\"{{.Half}}\")", []string{"text"}},
		{"a string without the dot", "x(\"Half\")", nil},
		{"a string between backquotes", "x(`a \\` + `\" {{range .All}}\n{{.Half}}`)", []string{"text"}},
		{"a string that ends the file", "x(`{{.Half", []string{"text"}},
		{"a string that ends nowhere, and a selector below", "x(\"{{\nx.Half", []string{"code", "member"}},
		{"a string that ends nowhere, and a method below", "x(\"{{\nHalf()", []string{"code", "head"}},
		{"a string that ends with a backslash", "x(\"a\\", nil},
		{"after a string with quotes in it", "x(\"a\\\"b\\\\\") + Half", []string{"code"}},
		{"in a string after one", "x(\"a\\\"{{.Half}}\")", []string{"text"}},
		{"after a rune that is a quote", "x('\"', Half, '\"')", []string{"code"}},
		{"after one that is an apostrophe", "x('\\'', Half, '`')", []string{"code"}},
		{"a division", "x / Half", []string{"code"}},
		{"a longer name", "Halfway(HalfLife, _Half, x.Half2, \"{{.Half_}}{{.Halfé}}\", Halfé, éHalf)", nil},
		{"a string with a letter that is none of the name's", "\"{{.Half—}}\"", []string{"text"}},
		{"several", "{ Half() }\nx.Half(\".Half\")", []string{"code", "head", "member", "call", "text"}},
		{"a longer name than a length is noted for", "x." + long + "z(" + long + ")", nil},
	} {
		got := testimpact.WritersOf([]byte(c.src), "Half", "Quarter")
		if !slices.Equal(got["Half"], c.want) || len(got["Quarter"]) > 0 {
			t.Errorf("%s: %q writes it as %q, want %q", c.name, c.src, got["Half"], c.want)
		}
	}
	if got := testimpact.WritersOf([]byte("x."+long+"z("+long+")"), long); !slices.Equal(got[long], []string{"code"}) {
		t.Errorf("a long name is written as %q, want code", got[long])
	}
}

// One scan of the code that was there finds who writes any of the methods
// that the changed files gave to types, or those of a landing where that is
// judged, and one more who writes the types: a plan of hundreds of them reads
// it as often as one of a single method.
func TestOneScanLooksForEveryMethodThatCame(t *testing.T) {
	t.Parallel()
	m, tests, old := gainFixture()
	base := maps.Clone(old)
	base["libs/w/land.go"] = "package w\n\ntype Land[K any] struct{}\n\nfunc (l *Land[K]) Landed() {}\n"
	base["libs/h/h.go"] += "\nfunc (x *Handler) Came() {}\n"
	updated := maps.Clone(base)
	updated["libs/h/h.go"] += "\nfunc (x *Handler) Half() int { return x.n / 2 }\n\nfunc (Handler) Whole() {}\n\nfunc (x *Handler) third() {}\n\nfunc Idler() {}\n"
	updated["libs/h/notes.txt"] = "func (x *Note) Taken() {}\n"
	in := testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests,
		Source:  baseSource{source: source{old: old, updated: updated}, base: base},
		Since:   []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}, {Path: "libs/w/land.go", Status: 'A'}},
		Changes: []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}, {Path: "libs/h/notes.txt", Status: 'A'}},
	}
	for sinceBase, want := range map[bool][][]string{
		false: {
			{"Half", "Whole"}, nil,
			{"Handler", "Method", "MethodByName", "Methods", "NumMethod", "StructOf"}, nil, nil,
			{"Other"},
		},
		true: {
			{"Came", "Half", "Landed", "Whole"}, nil,
			{"Handler", "Land", "Method", "MethodByName", "Methods", "NumMethod", "StructOf"}, nil, nil,
			{"Other"},
		},
	} {
		got := testimpact.LookedForAtOnce(in, sinceBase, "Whole", "Half", "MethodByName", "Handler", "Methods", "Other")
		if !slices.EqualFunc(got, want, slices.Equal) {
			t.Errorf("with the landings judged (%v), the scans look for %q, want %q", sinceBase, got, want)
		}
	}
}

// The selections at the levels of a plan ask once, all of them together, what
// the code that was there says of a method that came with the change or with a
// landing: who writes its name, who lists methods, what a test opened, and
// whether another module tests the package.
func TestTheLevelsOfAPlanAskOnceWhatWasThere(t *testing.T) {
	t.Parallel()
	const page = "libs/u/testdata/page.tmpl"
	m, tests, old := gainFixture()
	m.Module = "e2e"
	m.Tests = slices.DeleteFunc(m.Tests, func(t testimpact.Test) bool { return t.Package == "libs/h" })
	delete(tests, "libs/h")
	m.Tests[slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == "TestUse" })].Read = []string{page}
	old[page] = "{{.Half}}"
	base := maps.Clone(old)
	base["libs/h/h.go"] += "\nfunc (x *Handler) Whole() int { return x.n }\n"
	updated := maps.Clone(base)
	updated["libs/h/h.go"] += "\nfunc (x *Handler) Half() int { return x.n / 2 }\n"
	asked := map[string]int{}
	in := withTrust(testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests,
		Source:  countedSource{source: source{old: old, updated: updated}, base: base, asked: asked},
		Since:   []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}},
		Changes: []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}},
	}, map[testimpact.RuleID][]string{testimpact.RuleSometimes: {"package", "function"}})
	widest := testimpact.SelectAfter(testimpact.Plan{}, in)
	first := maps.Clone(asked)
	for _, what := range []string{"new " + page, "new libs/u/u.go", "new libs/h/h_test.go"} {
		if first[what] == 0 {
			t.Errorf("the first selection does not ask for %s", what)
		}
	}
	levels, err := testimpact.ParseLevels("sometimes=function")
	if err != nil {
		t.Fatalf("levels: %v", err)
	}
	if _, selections := testimpact.ShadowLevels(in, widest, levels, "", nil); selections < 2 {
		t.Fatalf("%d further selections, want one for each rule", selections)
	}
	for what, times := range asked {
		if again := times - first[what]; again > 0 {
			t.Errorf("%s: asked %d times by the first selection and %d times more by the others", what, first[what], again)
		}
	}
}

// What is read off the bytes of a file is what a parse of it says, for every
// word of this repository's own files: which names it selects, which its strings
// name after a dot, which it writes at all. Of those that it calls, but for a
// call with nothing and a dot behind it, and of the methods of its interface
// types a parse finds none that was not seen. More may be: what is no call and
// looks like one costs a parse.
func TestHowAGoFileWritesItsNamesIsWhatAParseSays(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	more, err := filepath.Glob("*/*/*.go")
	if err != nil {
		t.Fatal(err)
	}
	if files = append(files, more...); len(files) < 100 {
		t.Fatalf("%d Go files, want those of the repository", len(files))
	}
	methods := 0
	for _, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		words := map[string]bool{}
		for _, word := range strings.FieldsFunc(string(src), func(r rune) bool { return r != '_' && !isLetterOrDigit(r) }) {
			if word[0] < '0' || word[0] > '9' {
				words[word] = true
			}
		}
		want := map[string]map[string]bool{"code": {}, "member": {}, "call": {}, "text": {}}
		heads, dotted := map[string]bool{}, map[ast.Expr]bool{}
		ast.Inspect(parsed, func(n ast.Node) bool {
			switch e := n.(type) {
			case *ast.Ident:
				want["code"][e.Name] = true
			case *ast.SelectorExpr:
				want["member"][e.Sel.Name], dotted[e.X] = true, true
			case *ast.TypeAssertExpr:
				dotted[e.X] = true
			case *ast.CallExpr:
				if e.Ellipsis.IsValid() {
					dotted[e.Args[len(e.Args)-1]] = true
				}
				if fun, ok := e.Fun.(*ast.SelectorExpr); ok && !(dotted[e] && len(e.Args) == 0) {
					want["call"][fun.Sel.Name] = true
				}
			case *ast.InterfaceType:
				for _, field := range e.Methods.List {
					for _, name := range field.Names {
						heads[name.Name] = true
					}
				}
			case *ast.BasicLit:
				if e.Kind != token.STRING {
					return true
				}
				for _, part := range strings.Split(e.Value, ".")[1:] {
					if end := strings.IndexFunc(part, func(r rune) bool { return r != '_' && !isLetterOrDigit(r) }); end >= 0 {
						part = part[:end]
					}
					want["text"][part] = true
				}
			}
			return true
		})
		got := map[string]map[string]bool{"code": {}, "member": {}, "call": {}, "text": {}, "head": {}}
		for name, how := range testimpact.WritersOf(src, slices.Collect(maps.Keys(words))...) {
			for _, said := range how {
				got[said][name] = true
			}
		}
		for how, names := range want {
			for name := range names {
				if words[name] && !got[how][name] {
					t.Errorf("%s writes %s as %s, which was not seen", file, name, how)
				}
			}
			for name := range got[how] {
				if how != "call" && !names[name] && !(how == "code" && token.IsKeyword(name)) {
					t.Errorf("%s was seen to write %s as %s, which it does not", file, name, how)
				}
			}
		}
		for name := range heads {
			if methods++; !got["head"][name] {
				t.Errorf("%s declares the method %s of an interface type, which was not seen", file, name)
			}
		}
	}
	if methods < 10 {
		t.Errorf("%d methods of interface types in the repository's files, want more to try", methods)
	}
}

func isLetterOrDigit(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
