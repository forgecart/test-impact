// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
	"github.com/forgecart/test-impact/internal/fail"
)

func TestDiffGoNamesWhatChangedAndNothingElse(t *testing.T) {
	t.Parallel()
	const old = `package p

import "fmt"

// Limit bounds it.
const Limit = 5

const (
	First = iota
	Second
)

var table = []int{1, 2}

var made = fmt.Sprint(1)

type Row struct {
	ID   int
	Name string ` + "`json:\"name\"`" + `
}

type Reader interface {
	Read() int
}

func init() { fmt.Println("a") }

func Keep(r Row) int { return r.ID }

func Edit() int {
	return Limit
}

func (r *Row) Gone() {}
`
	type want = testimpact.GoChange
	all := []string{"Edit", "Keep", "Row.Gone", "init"}
	names := []string{"First", "Limit", "Reader", "Row", "Second", "made", "table"}
	cases := []struct {
		name    string
		updated string
		want    want
	}{
		{
			"comments and layout", strings.Replace(strings.Replace(old, "// Limit bounds it.", "// Limit is the bound.", 1),
				"func Keep(r Row) int { return r.ID }\n", "\n\nfunc Keep(r Row) int {\n\t// the id\n\treturn r.ID\n}\n", 1),
			want{},
		},
		{"a function's body", strings.Replace(old, "return Limit", "return Limit + 1", 1), want{Funcs: []string{"Edit"}}},
		{
			"a removed method changes its type", strings.Replace(old, "func (r *Row) Gone() {}", "", 1),
			want{Funcs: []string{"Row.Gone"}, Names: []string{"Row"}, Members: []string{"Gone"}},
		},
		{
			"a new method changes its type", old + "\nfunc (r Row) String() string { return \"\" }\n",
			want{Added: []string{"Row.String"}, Names: []string{"Row"}, Members: []string{"String"}},
		},
		{
			"a method's signature changes its type", strings.Replace(old, "func (r *Row) Gone() {}", "func (r *Row) Gone() int { return 0 }", 1),
			want{Funcs: []string{"Row.Gone"}, Names: []string{"Row"}, Members: []string{"Gone"}},
		},
		{"a new function reaches nothing by itself", old + "\nfunc Added() {}\n", want{Added: []string{"Added"}}},
		{"a new function under a predeclared name", old + "\nfunc min() {}\n", want{Added: []string{"min"}, Names: []string{"min"}}},
		{"a new init function", old + "\nfunc init() {}\n", want{Funcs: []string{"init"}, InitChanged: true}},
		{"a constant's value", strings.Replace(old, "Limit = 5", "Limit = 6", 1), want{Names: []string{"Limit"}}},
		{
			"a constant put before another of an iota block", strings.Replace(old, "First = iota", "Zero = iota\n\tFirst", 1),
			want{Names: []string{"First", "Second"}},
		},
		{"the base of an iota block", strings.Replace(old, "First = iota", "First = iota + 1", 1), want{Names: []string{"First", "Second"}}},
		{"the last constant of an iota block", strings.Replace(old, "\tSecond\n", "\tSecond = 9\n", 1), want{Names: []string{"Second"}}},
		{"a constant after the last of an iota block", strings.Replace(old, "\tSecond\n", "\tSecond\n\tThird\n", 1), want{}},
		{"a variable's value", strings.Replace(old, "{1, 2}", "{1, 2, 3}", 1), want{Names: []string{"table"}, Vars: []string{"table"}}},
		{"a new variable that only holds a value", old + "\nvar added = 1\n", want{Vars: []string{"added"}}},
		{"a new variable whose initialiser calls", old + "\nvar added = fmt.Sprint(1)\n", want{Vars: []string{"added"}, Live: true, LiveStrict: true, Impure: "the initialiser of added is not pure: it calls fmt.Sprint, which is not known to act on its arguments alone"}},
		{
			"a variable whose initialiser stops calling", strings.Replace(old, "var made = fmt.Sprint(1)", "var made = \"1\"", 1),
			want{Names: []string{"made"}, Vars: []string{"made"}, Live: true, LiveStrict: true, Impure: "the old initialiser of made is not pure: it calls fmt.Sprint, which is not known to act on its arguments alone"},
		},
		{"a field's tag", strings.Replace(old, `json:"name"`, `json:"title"`, 1), want{Names: []string{"Row"}, Members: []string{"Name"}}},
		{
			"a new field changes the type", strings.Replace(old, "ID   int", "ID   int\n\tAge  int", 1),
			want{Names: []string{"Row"}},
		},
		{
			"a new type with a method is no change to a type", old + "\ntype Fresh struct{}\n\nfunc (Fresh) Do() {}\n",
			want{Added: []string{"Fresh.Do"}},
		},
		{
			"fields in another order", strings.Replace(strings.Replace(old, "\tID   int\n", "", 1), "`\n}", "`\n\tID   int\n}", 1),
			want{Names: []string{"Row"}, Members: []string{"ID", "Name"}},
		},
		{"a removed interface method", strings.Replace(old, "Read() int", "", 1), want{Names: []string{"Reader"}}},
		{"a changed interface method", strings.Replace(old, "Read() int", "Read() int64", 1), want{Names: []string{"Reader"}, Members: []string{"Read"}}},
		{"a new import", strings.Replace(old, `import "fmt"`, "import (\n\t\"fmt\"\n\t\"os\"\n)", 1), want{Imports: []string{"os"}}},
		{
			"a new blank import", strings.Replace(old, `import "fmt"`, "import (\n\t\"fmt\"\n\t_ \"example.com/driver\"\n)", 1),
			want{Imports: []string{"example.com/driver"}},
		},
		{
			// Every variable of the file is made anew as a process starts, of
			// what the names of its text stand for now.
			"a new import under a predeclared name", strings.Replace(old, `import "fmt"`, "import (\n\t\"fmt\"\n\tstring \"os\"\n)", 1),
			want{Imports: []string{"os"}, File: true, Funcs: all, Names: names, Vars: []string{"made", "table"}, Live: true, LiveStrict: true, Impure: "the initialiser of made is not pure: it calls fmt.Sprint, which is not known to act on its arguments alone"},
		},
		{
			// made is fmt.Sprint(1) in both versions, and another package's
			// Sprint makes it now.
			"an import path swapped under the same name", strings.Replace(old, `import "fmt"`, `import fmt "example.com/fmt"`, 1),
			want{Imports: []string{"example.com/fmt"}, File: true, Funcs: all, Names: names, Vars: []string{"made", "table"}, Live: true, LiveStrict: true, Impure: "the initialiser of made is not pure: it calls fmt.Sprint, which is not known to act on its arguments alone"},
		},
		{
			"a build constraint", "//go:build linux\n\n" + old,
			want{File: true, Directives: true, Funcs: all, Names: names},
		},
		{"a file that does not parse", "package p\nfunc {", want{Unreadable: true, File: true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := testimpact.DiffGo([]byte(old), []byte(c.updated))
			if !c.want.Unreadable {
				// The old version has an init function.
				c.want.Package, c.want.HasInit = "p", true
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("DiffGo = %+v, want %+v", got, c.want)
			}
			if got.NewInit {
				t.Errorf("NewInit = true for a file that had an init function")
			}
		})
	}
}

// Go refuses a file that imports a package it does not use, and a use of a
// package the file does not import. An import that went took every use of
// it along, and one that came brings only new uses: the functions and
// declarations that hold them changed, and nothing else of the file reads
// otherwise. The file as a whole changes its meaning only where a name now
// stands for something else: a path swapped under one name, a name of an
// import that went still named in the file, a blank, dot or cgo import.
func TestDiffGoCountsTheFileWholeOnlyWhereAnImportChangesWhatANameMeans(t *testing.T) {
	t.Parallel()
	const base = `package p

import (
	"errors"
	"fmt"
)

const Code = 1

func Open() error { return errors.New("x") }

func Keep() int { return Code }
`
	// went is base without the errors import, Open using fmt instead.
	went := strings.Replace(strings.Replace(base, "\t\"errors\"\n", "", 1), `errors.New("x")`, `fmt.Errorf("x")`, 1)
	aliased := strings.Replace(strings.Replace(base, "\t\"errors\"\n", "\tstderrors \"errors\"\n", 1), "errors.New", "stderrors.New", 1)
	type want = testimpact.GoChange
	all, names := []string{"Keep", "Open"}, []string{"Code"}
	cases := []struct {
		name     string
		old, new string
		want     want
	}{
		{"an import that went with its uses", base, went, want{Funcs: []string{"Open"}}},
		{"an aliased import that went with its uses", aliased, went, want{Funcs: []string{"Open"}}},
		{"an import that came with its uses", went, base, want{Funcs: []string{"Open"}, Imports: []string{"errors"}}},
		{"an aliased import that came with its uses", went, aliased, want{Funcs: []string{"Open"}, Imports: []string{"errors"}}},
		{"an import spelled with its own name", base, strings.Replace(base, "\t\"errors\"\n", "\terrors \"errors\"\n", 1), want{}},
		{
			"an alias renamed with its uses", aliased, strings.Replace(aliased, "stderrors", "errs", 2),
			want{Funcs: []string{"Open"}},
		},
		{
			"an import path swapped under the same name", base, strings.Replace(base, "\t\"errors\"\n", "\terrors \"example.com/errors\"\n", 1),
			want{File: true, Funcs: all, Names: names, Imports: []string{"example.com/errors"}},
		},
		{
			"an import path swapped under the name an initialiser calls",
			base + "\nvar errGone = errors.New(\"gone\")\n",
			strings.Replace(base, "\t\"errors\"\n", "\terrors \"example.com/errors\"\n", 1) + "\nvar errGone = errors.New(\"gone\")\n",
			want{
				File: true, Funcs: all, Names: []string{"Code", "errGone"}, Imports: []string{"example.com/errors"}, Vars: []string{"errGone"}, Live: true, LiveStrict: true,
				Impure: "the initialiser of errGone is not pure: it calls errors.New, which is not known to act on its arguments alone",
			},
		},
		{
			// Go lets no file import a package under a name the package
			// declares: the variable limits went, and Fits reads the import.
			"an import that takes the name of a variable that went, beside another that came",
			base + "\nvar limits = struct{ Max int }{4}\n\nfunc Fits(n int) bool { return n <= limits.Max }\n",
			strings.Replace(base, "import (\n", "import (\n\t\"example.com/limits\"\n\t\"os\"\n", 1) + "\nfunc Fits(n int) bool { return n <= limits.Max }\n",
			want{File: true, Funcs: []string{"Fits", "Keep", "Open"}, Names: []string{"Code", "limits"}, Imports: []string{"example.com/limits", "os"}, Vars: []string{"limits"}},
		},
		{
			"an import that takes the name of a parameter of a function that changed",
			base + "\nfunc Fits(n int, limits struct{ Max int }) bool { return n <= limits.Max }\n",
			strings.Replace(base, "import (\n", "import (\n\t\"example.com/limits\"\n", 1) + "\nfunc Fits(n int) bool { return n <= limits.Max }\n",
			want{Funcs: []string{"Fits"}, Imports: []string{"example.com/limits"}},
		},
		{
			"aliases swapped between two paths",
			strings.Replace(strings.Replace(base, "\t\"errors\"\n\t\"fmt\"\n", "\te \"errors\"\n\tf \"fmt\"\n", 1), "errors.New", "e.New", 1),
			strings.Replace(strings.Replace(base, "\t\"errors\"\n\t\"fmt\"\n", "\tf \"errors\"\n\te \"fmt\"\n", 1), "errors.New", "e.New", 1),
			want{File: true, Funcs: all, Names: names},
		},
		{
			// The name of the import that went is still named, and now
			// stands for a declaration of the package, in this file or
			// in another: Open reads otherwise with no change of its own.
			"an import that went whose name the file still names", base, strings.Replace(base, "\t\"errors\"\n", "", 1),
			want{File: true, Funcs: all, Names: names},
		},
		{
			"an import that went while a declaration took its name", base,
			strings.Replace(base, "\t\"errors\"\n", "", 1) + "\ntype errs struct{}\n\nfunc (errs) New(string) error { return nil }\n\nvar errors errs\n",
			want{File: true, Funcs: all, Names: []string{"Code", "errors", "errs"}, Added: []string{"errs.New"}, Vars: []string{"errors"}},
		},
		{
			// A path whose last element is a major version names its
			// package by the element before.
			"an import of a major version that went whose name the file still names",
			strings.Replace(base, "\t\"errors\"\n", "\t\"example.com/errors/v2\"\n", 1),
			strings.Replace(base, "\t\"errors\"\n", "", 1),
			want{File: true, Funcs: all, Names: names},
		},
		{
			"a blank import that went", strings.Replace(base, "\t\"fmt\"\n", "\t\"fmt\"\n\t_ \"example.com/driver\"\n", 1), base,
			want{File: true, Funcs: all, Names: names},
		},
		{
			"a blank import that came, as before: its initialisation alone", base, strings.Replace(base, "\t\"fmt\"\n", "\t\"fmt\"\n\t_ \"example.com/driver\"\n", 1),
			want{Imports: []string{"example.com/driver"}},
		},
		{
			"a dot import that went", strings.Replace(strings.Replace(base, "\t\"fmt\"\n", "\t\"fmt\"\n\t. \"strings\"\n", 1), "return Code", "return Code + len(ToUpper(\"\"))", 1),
			base,
			want{File: true, Funcs: all, Names: names},
		},
		{
			"a dot import that came", base, strings.Replace(strings.Replace(base, "\t\"fmt\"\n", "\t\"fmt\"\n\t. \"strings\"\n", 1), "return Code", "return Code + len(ToUpper(\"\"))", 1),
			want{File: true, Funcs: all, Names: names, Imports: []string{"strings"}},
		},
		{
			"a cgo import that went", strings.Replace(base, "import (", "// #include <stdio.h>\nimport \"C\"\n\nimport (", 1), base,
			want{File: true, Funcs: all, Names: names},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := testimpact.DiffGo([]byte(c.old), []byte(c.new))
			c.want.Package = "p"
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("DiffGo = %+v, want %+v", got, c.want)
			}
		})
	}
}

// A member that comes to a type that embeds another may take the name of a
// member the embedded type promoted: code that read the promoted one now
// reads the new one, with no change of its own.
func TestANewMemberOfATypeThatEmbedsAnotherCounts(t *testing.T) {
	t.Parallel()
	const old = "package p\n\ntype B struct{ Y int }\n\ntype A struct {\n\tB\n\tX int\n}\n\ntype Plain struct{ X int }\n"
	embedding := testimpact.DiffGo([]byte(old), []byte(strings.Replace(old, "\tB\n\tX int\n", "\tB\n\tX int\n\tY int\n", 1)))
	if !slices.Equal(embedding.Names, []string{"A"}) || !slices.Equal(embedding.Members, []string{"Y"}) {
		t.Errorf("a new field of a type that embeds another: %+v, want the type A and the member Y", embedding)
	}
	plain := testimpact.DiffGo([]byte(old), []byte(strings.Replace(old, "Plain struct{ X int }", "Plain struct{ X, Y int }", 1)))
	if !slices.Equal(plain.Names, []string{"Plain"}) || len(plain.Members) != 0 {
		t.Errorf("a new field of a type that embeds none: %+v, want the type Plain and no member: nothing that was there reads it", plain)
	}
	pointer := testimpact.DiffGo([]byte(old), []byte(strings.Replace(old, "\tB\n", "\t*B\n", 1)))
	if !slices.Equal(pointer.Names, []string{"A"}) || !slices.Equal(pointer.Members, []string{"B"}) {
		t.Errorf("a type that embeds another's pointer in its place: %+v, want the type A and the member B", pointer)
	}
}

// A field may have the name of the type of another one, and neither stands for
// the other.
func TestAFieldThatHasTheNameOfAnothersTypeCounts(t *testing.T) {
	t.Parallel()
	const old = "package p\n\ntype A struct {\n\tB int\n\tc B\n}\n"
	if got := testimpact.DiffGo([]byte(old), []byte(strings.Replace(old, "B int", "B int64", 1))); !slices.Equal(got.Members, []string{"B"}) {
		t.Errorf("DiffGo = %+v, want the member B: its type changed", got)
	}
	if got := testimpact.DiffGo([]byte(old), []byte(strings.Replace(old, "c B", "c *B", 1))); !slices.Equal(got.Members, []string{"c"}) {
		t.Errorf("DiffGo = %+v, want the member c alone", got)
	}
}

// An embedded member is known by the name of its type, however it is embedded:
// that is how code names it.
func TestAnEmbeddedMemberThatChangedIsNamedByItsType(t *testing.T) {
	t.Parallel()
	const old = "package p\n\ntype B struct{ Y int }\n\ntype A struct {\n\tB\n\tX int\n}\n"
	change := testimpact.DiffGo([]byte(old), []byte(strings.Replace(old, "\tB\n", "\t*B\n", 1)))
	if !slices.Equal(change.Names, []string{"A"}) || !slices.Equal(change.Members, []string{"B"}) {
		t.Errorf("an embedded type that became a pointer to it: %+v, want the type A and the member B", change)
	}
}

func TestANewFileReachesTestsOnlyThroughWhatRunsWhenAProcessStarts(t *testing.T) {
	t.Parallel()
	plain := testimpact.DiffGo(nil, []byte("package p\n\nfunc Added() {}\n"))
	if plain.NewInit || plain.Live || plain.File || len(plain.Funcs)+len(plain.Names)+len(plain.Members)+len(plain.Imports) != 0 {
		t.Errorf("a new file with one function: %+v, want nothing but the added function", plain)
	}
	withInit := testimpact.DiffGo(nil, []byte("package p\n\nfunc init() {}\n"))
	if !withInit.NewInit {
		t.Errorf("a new file with an init function: NewInit = false, want true")
	}
	withImport := testimpact.DiffGo(nil, []byte("package p\n\nimport _ \"example.com/driver\"\n"))
	if !slices.Equal(withImport.Imports, []string{"example.com/driver"}) {
		t.Errorf("a new file with an import: Imports = %q, want the path", withImport.Imports)
	}
	removed := testimpact.DiffGo([]byte("package p\n\nfunc Gone() {}\n"), nil)
	if !slices.Equal(removed.Funcs, []string{"Gone"}) {
		t.Errorf("a removed file: Funcs = %q, want [Gone]", removed.Funcs)
	}
	if same := testimpact.DiffGo([]byte("package p\n"), []byte("package p\n\n// A comment.\n")); !same.Empty() {
		t.Errorf("a comment alone: %+v, want an empty change", same)
	}
}

func TestFindUsesFindsWhatNamesADeclaration(t *testing.T) {
	t.Parallel()
	names, members := map[string]bool{"Limit": true, "hidden": true}, map[string]bool{"Name": true}
	const same = `package p

var cached = Limit

var made = build(Limit)

const (
	Twice = Limit * 2
	Again
)

type Rows []Row

func a() int { return Limit }
func b(r Row) string { return r.Name }
func c() {}
func d() Row { return Row{Name: "x"} }
func (r Rows) e() int { return hidden }
`
	got, ok := testimpact.FindUses([]byte(same), "m/p", "p", true, names, members)
	if want := (testimpact.Uses{Package: "p", Funcs: []string{"a", "b", "d", "Rows.e"}, Decls: []string{"cached", "made", "Twice", "Again"}, Vars: true, Live: true, Impure: "the initialiser of made is not pure: it calls build, which is not known to act on its arguments alone"}); !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("uses in the declaring package = %+v, want %+v", got, want)
	}
	const other = `package q

import (
	alias "m/p"
)

type Local struct{ alias.Row }

func a() int { return alias.Limit }
func b() int { return alias.limit() }
func c(v any) string { return v.(alias.Row).Name }
func d() int { return Limit }
`
	got, ok = testimpact.FindUses([]byte(other), "m/p", "p", false, map[string]bool{"Limit": true, "Row": true}, members)
	if want := (testimpact.Uses{Package: "q", Funcs: []string{"a", "c"}, Decls: []string{"Local"}}); !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("uses in an importing package = %+v, want %+v", got, want)
	}
	got, _ = testimpact.FindUses([]byte("package r\n\nfunc a() int { return p.Limit }\n\nfunc b(v T) string { return v.Get().Name }\n"), "m/p", "p", false, names, members)
	if want := []string{"b"}; !slices.Equal(got.Funcs, want) {
		t.Errorf("uses in a file that does not import the package = %q, want %q: a member is read without the import, a name is not", got.Funcs, want)
	}
	got, _ = testimpact.FindUses([]byte("package r\n\nimport . \"m/p\"\n\nfunc a() int { return Limit }\n"), "m/p", "p", false, names, nil)
	if want := []string{"a"}; !slices.Equal(got.Funcs, want) {
		t.Errorf("uses in a file that imports the package's names as its own = %q, want %q", got.Funcs, want)
	}
	if _, ok := testimpact.FindUses([]byte("package r\nfunc {"), "m/p", "p", false, names, nil); ok {
		t.Errorf("a file that does not parse: read, want refused")
	}
}

func TestQueriesAreComparedByNameWithoutComments(t *testing.T) {
	t.Parallel()
	got := testimpact.Queries([]byte("-- A file.\n-- name: GetHold :one\n-- note: reads every row\nSELECT *\n  FROM holds -- every hold\n WHERE id = $1;\n\n-- name: Drop :exec\nDELETE FROM holds;\n"))
	want := map[string]string{"GetHold": ":one SELECT * FROM holds WHERE id = $1;", "Drop": ":exec DELETE FROM holds;"}
	if len(got) != len(want) || got["GetHold"] != want["GetHold"] || got["Drop"] != want["Drop"] {
		t.Errorf("Queries = %q, want %q", got, want)
	}
}

func TestGoPackageDirReadsWhereAProtoFilesCodeLands(t *testing.T) {
	t.Parallel()
	dir, ok := testimpact.GoPackageDir([]byte("syntax = \"proto3\";\noption go_package = \"example.com/repo/libs/host/api/gen/example/hold/v1;hostv1\";\n"), fixtureConfig(t))
	if !ok || dir != "libs/host/api/gen/example/hold/v1" {
		t.Errorf("GoPackageDir = %q, %v, want libs/host/api/gen/example/hold/v1, true", dir, ok)
	}
	if _, ok := testimpact.GoPackageDir([]byte("option go_package = \"example.com/x;x\";\n"), fixtureConfig(t)); ok {
		t.Errorf("a go_package outside the workspace was accepted")
	}
}

func TestAProfilesBlocksFindTheirFunctions(t *testing.T) {
	t.Parallel()
	const src = "package p\n\nvar f = func() int {\n\treturn 1\n}\n\nfunc A() int {\n\treturn 2\n}\n\nfunc (r *R[T]) B() {\n\tprintln()\n}\n"
	funcs := testimpact.ParseFuncs([]byte(src))
	const profile = "mode: set\n" +
		"example.com/repo/libs/x/p.go:3.22,5.2 1 1\n" +
		"example.com/repo/libs/x/p.go:7.14,9.2 1 0\n" +
		"example.com/repo/libs/x/p.go:11.20,13.2 1 3\n" +
		"example.com/other/o.go:1.1,2.2 1 1\n"
	var got []string
	err := testimpact.ReadProfile(strings.NewReader(profile), fixtureConfig(t), func(b testimpact.Block) {
		if b.Executed {
			got = append(got, testimpact.FuncKey(b.File, funcs.At(b.Line, b.Column)))
		}
	})
	if err != nil {
		t.Fatalf("ReadProfile: %v", err)
	}
	if want := []string{"libs/x/p.go#(vars)", "libs/x/p.go#R.B"}; !slices.Equal(got, want) {
		t.Errorf("executed functions = %q, want %q", got, want)
	}
	if err := testimpact.ReadProfile(strings.NewReader("mode: set\nnot a block\n"), fixtureConfig(t), func(testimpact.Block) {}); !fail.Has(err, testimpact.CodeProfile) {
		t.Errorf("a line that is no block: %v, want %s", err, testimpact.CodeProfile)
	}
}

func TestAMapSurvivesWritingAndShardsFoldIntoOne(t *testing.T) {
	t.Parallel()
	one := testimpact.Build("c1", "e2e", []string{"a.go#A", "a.go#B"}, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/x", Name: "TestOne", Passed: true, Millis: 5}, Funcs: []string{"a.go#B"}},
	}, map[string]testimpact.Package{"libs/a": {Imports: []string{"libs/b"}}})
	two := testimpact.Build("c1", "e2e", []string{"a.go#A", "c.go#C"}, []testimpact.Recorded{
		{Test: testimpact.Test{Package: "e2e/y", Name: "TestTwo", Passed: true}, Funcs: []string{"a.go#A", "c.go#C"}},
	}, nil)
	var buf bytes.Buffer
	if err := one.Write(&buf); err != nil {
		t.Fatalf("Write: %v", err)
	}
	read, err := testimpact.Read(&buf)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	merged, err := testimpact.Merge([]*testimpact.Map{read, two})
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if want := []string{"a.go#A", "a.go#B", "c.go#C"}; !slices.Equal(merged.Funcs, want) {
		t.Errorf("merged functions = %q, want %q", merged.Funcs, want)
	}
	if got, want := merged.Tests[0].Executed, []int{1}; !slices.Equal(got, want) {
		t.Errorf("TestOne executed %v, want %v", got, want)
	}
	if got, want := merged.Tests[1].Executed, []int{0, 2}; !slices.Equal(got, want) {
		t.Errorf("TestTwo executed %v, want %v", got, want)
	}
	if _, err := testimpact.Merge([]*testimpact.Map{read, read}); !fail.Has(err, testimpact.CodeMap) {
		t.Errorf("a test recorded by two shards: %v, want %s", err, testimpact.CodeMap)
	}
	other := testimpact.Build("c2", "e2e", nil, nil, nil)
	if _, err := testimpact.Merge([]*testimpact.Map{read, other}); !fail.Has(err, testimpact.CodeMap) {
		t.Errorf("shards of two commits: %v, want %s", err, testimpact.CodeMap)
	}
	read.Format = testimpact.Format + 1
	buf.Reset()
	if err := read.Write(&buf); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if _, err := testimpact.Read(&buf); !fail.Has(err, testimpact.CodeMap) {
		t.Errorf("a map of another format: %v, want %s", err, testimpact.CodeMap)
	}
}
