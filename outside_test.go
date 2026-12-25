// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"cmp"
	"go/build"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// beyond is a source that reads packages outside the workspace too: those that
// have a Go file in the tree under test, under a slash and their import path.
type beyond struct{ source }

func (b beyond) Outside(importPaths ...string) ([]string, bool) {
	linked := map[string]bool{}
	for queue := slices.Clone(importPaths); len(queue) > 0; queue = queue[1:] {
		if linked[queue[0]] || queue[0] == "C" || queue[0] == "unsafe" {
			continue
		}
		linked[queue[0]] = true
		files := b.GoFiles("/" + queue[0])
		if len(files) == 0 {
			return nil, false
		}
		for _, file := range files {
			tree, err := parser.ParseFile(token.NewFileSet(), "", b.New(file), parser.ImportsOnly)
			if err != nil {
				return nil, false
			}
			for _, spec := range tree.Imports {
				importPath, _ := strconv.Unquote(spec.Path.Value)
				queue = append(queue, importPath)
			}
		}
	}
	return slices.Sorted(maps.Keys(linked)), true
}

// outsideInput is what a plan is made of for a change that makes libs/i/a.go
// import the package outside, which lies outside the workspace: over
// startupTree and the files of extra, of which those that start with a slash
// are outside it and the others in both trees. Both binaries of startupMap link
// what startupLinked names, and libs/user, which imports libs/i.
func outsideInput(t *testing.T, outside string, extra map[string]string) testimpact.Input {
	t.Helper()
	src, changes := firstImport(nil, outside)
	src.old["libs/user/user.go"] = "package user\n\nimport \"example.com/repo/libs/i\"\n\nfunc User() int { return i.I() }\n"
	src.updated["libs/user/user.go"] = src.old["libs/user/user.go"]
	for file, text := range extra {
		if src.updated[file] = text; !strings.HasPrefix(file, "/") {
			src.old[file] = text
		}
	}
	m := startupMap(append([]string{mp + "libs/user"}, startupLinked...))
	m.Packages = map[string]testimpact.Package{"libs/user": {Imports: []string{"libs/i"}}, "libs/i": {Imports: []string{"libs/k", "libs/q"}}}
	return testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: map[string][]string{"e2e/a": {"TestA", "TestB"}, "e2e/b": {"TestC"}}, Source: beyond{src}, Changes: changes}
}

// planOutside plans in beside a new test (besideNew) and returns its picks, each
// "<package> <test>", and the first reason.
func planOutside(t *testing.T, in testimpact.Input) (picks []string, reason string, plan testimpact.Plan) {
	t.Helper()
	plan = besideNew(t, in)
	if plan.Mode == testimpact.ModeFull {
		t.Fatalf("the plan runs every test: %q", plan.Full)
	}
	for _, pick := range plan.Picks {
		picks = append(picks, pick.Package+" "+pick.Name)
	}
	if len(picks) > 0 {
		reason = plan.Picks[0].Reason
	}
	return picks, reason, plan
}

const outsideReason = "its binary links the package libs/i, which imports example.org/fresh for the first time in libs/i/a.go"

// A first import of a package outside the workspace is judged by what the
// package's own source, and that of all it brings, does when a process starts.
func TestAFirstImportOfAnOutsidePackageIsJudgedByItsSource(t *testing.T) {
	t.Parallel()
	const quiet = "package fresh\n\nimport \"errors\"\n\nvar Err = errors.New(\"fresh\")\n\nvar table = map[string]int{\"a\": 1}\n\nfunc Fresh() int { return table[\"a\"] }\n"
	const stdErrors = "package errors\n\ntype text struct{ s string }\n\nfunc New(s string) error { return nil }\n"
	cheapest := []string{"e2e/a TestB", "e2e/b TestC"}
	cases := []struct {
		name  string
		files map[string]string
		// want are the picks, and why what the reason of every linker's says
		// beyond the import.
		want []string
		why  string
	}{
		{"it only makes values", map[string]string{"/example.org/fresh/fresh.go": quiet, "/errors/errors.go": stdErrors}, nil, ""},
		{"it has an init function", map[string]string{"/example.org/fresh/fresh.go": quiet + "\nfunc init() {}\n", "/errors/errors.go": stdErrors}, every, "/example.org/fresh/fresh.go has an init function"},
		{"an initialiser of it calls", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nvar V = made()\n\nfunc made() int { return 1 }\n"}, every, "the initialiser of V in /example.org/fresh/fresh.go can run code or fail at start"},
		{"it uses cgo", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nimport \"C\"\n"}, every, "/example.org/fresh/fresh.go uses cgo"},
		{"it has assembly", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nfunc F()\n", "/example.org/fresh/f_amd64.s": "TEXT ·F(SB),$0\n"}, every, "/example.org/fresh holds /example.org/fresh/f_amd64.s, which is linked but not Go"},
		{"its source is not at hand", nil, every, "example.org/fresh is no package of the workspace, and the binary does not link it yet"},
		{"what it brings has an init function", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nimport _ \"example.org/low\"\n", "/example.org/low/low.go": "package low\n\nfunc init() {}\n"}, every, "/example.org/low/low.go has an init function"},
		{"what it brings by another has an init function", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nimport _ \"example.org/low\"\n", "/example.org/low/low.go": "package low\n\nimport _ \"example.org/under\"\n", "/example.org/under/under.go": "package under\n\nfunc init() {}\n"}, every, "/example.org/under/under.go has an init function"},
		{"the source of what it brings is not at hand", map[string]string{"/example.org/fresh/fresh.go": quiet}, every, "example.org/fresh is no package of the workspace, and the binary does not link it yet"},
		{"it lets others name what it declares", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nimport _ \"unsafe\"\n\n//go:linkname list\nvar list []string\n"}, nil, ""},
		{"it borrows a function", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nimport _ \"unsafe\"\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n"}, nil, ""},
		{"it calls a function it borrows", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nimport _ \"unsafe\"\n\nvar start = now()\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n"}, every, "the initialiser of start in /example.org/fresh/fresh.go can run code or fail at start"},
		{"it lends a function to another package", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nimport _ \"unsafe\"\n\n//go:linkname now example.org/other.now\nfunc now() int64 { return 1 }\n"}, every, "/example.org/fresh/fresh.go has a //go:linkname directive"},
		{"it lends a function beside one that it borrows", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nimport _ \"unsafe\"\n\n//go:linkname now runtime.nanotime\nfunc now() int64\n\n//go:linkname one example.org/other.one\nfunc one() int64 { return 1 }\n"}, every, "/example.org/fresh/fresh.go has a //go:linkname directive"},
		{"it lends a variable", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nimport _ \"unsafe\"\n\n//go:linkname on example.org/other.on\nvar on = true\n"}, every, "/example.org/fresh/fresh.go has a //go:linkname directive"},
		{"it has a directive of cgo", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\n//go:cgo_import_static made\n\nfunc F() int { return 1 }\n"}, every, "/example.org/fresh/fresh.go has a //go:cgo_import_static directive"},
		{"it compiles a pattern", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nimport \"regexp\"\n\nvar re = regexp.MustCompile(\"a\")\n", "/regexp/regexp.go": "package regexp\n\nfunc MustCompile(string) int { return 1 }\n"}, cheapest, ""},
		{"what it brings compiles one", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nimport _ \"example.org/low\"\n", "/example.org/low/low.go": "package low\n\nimport \"regexp\"\n\nvar re = regexp.MustCompile(\"a\")\n", "/regexp/regexp.go": "package regexp\n\nfunc MustCompile(string) int { return 1 }\n"}, cheapest, ""},
		{"a value that go/build alone may make", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nvar Default = defaultContext()\n\nfunc defaultContext() int { return 1 }\n"}, every, "the initialiser of Default in /example.org/fresh/fresh.go can run code or fail at start"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got, reason, plan := planOutside(t, outsideInput(t, "example.org/fresh", c.files))
			if !slices.Equal(got, c.want) {
				t.Fatalf("picked %q (%q), want %q", got, reasonsOf(plan), c.want)
			}
			if c.why != "" && reason != outsideReason+": "+c.why {
				t.Errorf("reason %q, want %q", reason, outsideReason+": "+c.why)
			}
			if note := "libs/i/a.go imports example.org/fresh for the first time: what that links anew does nothing when a process starts (no init function, no initialiser that can act or fail, no link directive, no cgo, no file but Go), and no package starts in another order that matters (what starts later for it only makes values of its own then): no test is picked for it in 2 of the 2 binaries that link libs/i"; c.want == nil && !slices.Equal(plan.Notes, []string{note}) {
				t.Errorf("notes = %q, want %q", plan.Notes, note)
			}
		})
	}
}

// The importer, and what waits for it, start after more packages than they
// did. That matters where one of them acts then, or reads what another package
// may have changed by then.
func TestAFirstImportOfAnOutsidePackagePicksWhereWhatStartsLaterCanTell(t *testing.T) {
	t.Parallel()
	const user = "package user\n\nimport \"example.com/repo/libs/i\"\n\nfunc User() int { return i.I() }\n"
	// i.go with a declaration more, and one more import.
	importer := func(imported, more string) string {
		text := startupTree()["libs/i/i.go"] + "\n" + more + "\n"
		if imported != "" {
			text = strings.Replace(text, "import (\n", "import (\n\t"+imported+"\n", 1)
		}
		return text
	}
	conf := map[string]string{"libs/q/conf.go": "package q\n\ntype Mode string\n\nconst Loud Mode = \"loud\"\n\nvar Now = Loud\n\nfunc Set() {}\n"}
	cases := []struct {
		name   string
		files  map[string]string
		linked []string
		// waits is a package that imports the importer, by the map.
		waits string
		since []testimpact.Change
		// why is what the reason says beyond the order, "" for no pick.
		why string
	}{
		{name: "none of them does anything then"},
		{name: "the importer has an init function", files: map[string]string{"libs/i/i.go": importer("", "func init() { println() }")}, why: "libs/i starts later, and libs/i/i.go has an init function"},
		{name: "what imports the importer has an init function", files: map[string]string{"libs/user/user.go": user + "\nfunc init() { println() }\n"}, why: "libs/user starts later, and libs/user/user.go has an init function"},
		{name: "what imports the importer by a landing has an init function", files: map[string]string{"libs/k/k.go": "package k\n\nimport _ \"example.com/repo/libs/i\"\n\nconst K = 1\n\nfunc init() { println() }\n"}, since: []testimpact.Change{{Path: "libs/k/k.go", Status: 'M'}}, why: "libs/k starts later, and libs/k/k.go has an init function"},
		{name: "what imports the importer is generated code that the tree does not hold", waits: "libs/made", linked: []string{mp + "libs/made"}, why: "libs/made starts later, and libs/made has no Go file in the tree under test"},
		{name: "a package with an init function that landed and does not import the importer", since: []testimpact.Change{{Path: "libs/k/k.go", Status: 'M'}}},
		{name: "a test file of the package under test has an init function", files: map[string]string{"e2e/a/a_test.go": "package a\n\nfunc init() { println() }\n"}, why: "the test files of e2e/a start later, and e2e/a/a_test.go has an init function"},
		{name: "an initialiser of a test file calls a function of the workspace", files: map[string]string{"e2e/a/a_test.go": "package a\n\nimport \"example.com/repo/libs/q\"\n\nvar two = q.Two()\n", "libs/q/two.go": "package q\n\nfunc Two() int { return 2 }\n"}, why: ""},
		{name: "an initialiser of a test file calls a function of the workspace that acts", files: map[string]string{"e2e/a/a_test.go": "package a\n\nimport \"example.com/repo/libs/q\"\n\nvar two = q.Two()\n", "libs/q/two.go": "package q\n\nfunc Two() Mode {\n\tNow = \"two\"\n\treturn Now\n}\n"}, why: "the test files of e2e/a start later, and the initialiser of two in e2e/a/a_test.go is not pure: it calls q.Two, which is not known to act on its arguments alone"},
		{name: "an initialiser of a test file calls a function that reads a variable of its own package", files: map[string]string{"e2e/a/a_test.go": "package a\n\nimport \"example.com/repo/libs/q\"\n\nvar two = q.Two()\n", "libs/q/two.go": "package q\n\nfunc Two() Mode { return Now + \"!\" }\n"}, why: "the test files of e2e/a start later, and the initialiser of two in e2e/a/a_test.go makes its value of q.Now, which another package may have changed by then"},
		{name: "the package under test has an init function, and may wait for the importer by a test file", files: map[string]string{"e2e/a/a.go": "package a\n\nfunc init() { println() }\n"}, why: "e2e/a starts later, and e2e/a/a.go has an init function"},
		{name: "a test file does not parse", files: map[string]string{"e2e/a/a_test.go": "package a\n\nfunc {\n"}, why: "e2e/a/a_test.go does not parse"},
		{name: "an initialiser of the importer reads a variable of another package", files: map[string]string{"libs/i/i.go": importer("", "var mode = q.Now")}, why: "libs/i/i.go starts later, and an initialiser of it reads q.Now, which another package may have changed by then"},
		{name: "an initialiser of a test file does", files: map[string]string{"e2e/a/a_test.go": "package a\n\nimport \"example.com/repo/libs/q\"\n\nvar mode = q.Now\n"}, why: "e2e/a/a_test.go starts later, and an initialiser of it reads q.Now, which another package may have changed by then"},
		{name: "an initialiser reads by a dot import", files: map[string]string{"libs/i/i.go": importer(". \"example.com/repo/libs/dot\"", "var mode = Now"), "libs/dot/dot.go": "package dot\n\nvar Now = 1\n"}, why: "libs/i/i.go starts later, and an initialiser of it reads what a dot import may name, which another package may have changed by then"},
		{name: "an initialiser reads a constant, a type and a function", files: map[string]string{"libs/i/i.go": importer("", "var mode, set, none = q.Loud, q.Set, []q.Mode{q.Mode(\"a\")}")}},
		{name: "a function literal reads the variable when it is called", files: map[string]string{"libs/i/i.go": importer("", "var mode = func() q.Mode { return q.Now }")}},
		{name: "an initialiser reads a constant of a package outside the workspace", files: map[string]string{"libs/i/i.go": importer("clock \"time\"", "var wait = 5 * clock.Second"), "/time/time.go": "package time\n\nconst Second = 1000\n\nvar Local = 1\n"}, linked: []string{"time"}},
		{name: "an initialiser reads a variable of a package outside the workspace", files: map[string]string{"libs/i/i.go": importer("\"time\"", "var zone = time.Local"), "/time/time.go": "package time\n\nconst Second = 1000\n\nvar Local = 1\n"}, linked: []string{"time"}, why: "libs/i/i.go starts later, and an initialiser of it reads time.Local, which another package may have changed by then"},
		{name: "an initialiser makes a time in UTC", files: map[string]string{"libs/i/i.go": importer("\"time\"", "var at = time.Date(2020, 3, 1, 12, 0, 0, 0, time.UTC)"), "/time/time.go": "package time\n\nvar UTC, Local = 0, 1\n\nfunc Date() {}\n"}, linked: []string{"time"}},
		{name: "an initialiser makes a time in the zone of the system", files: map[string]string{"libs/i/i.go": importer("\"time\"", "var at = time.Unix(0, 0)")}, linked: []string{"time"}, why: "libs/i starts later, and the initialiser of at in libs/i/i.go makes its value of time.Local, which another package may have changed by then"},
		{name: "a function that an initialiser calls reads a constant of another module", files: map[string]string{"libs/i/i.go": importer("", "var two = q.Two()"), "libs/q/two.go": "package q\n\nimport \"example.org/sdk\"\n\nfunc Two() Mode { return sdk.Name + Loud }\n", "/example.org/sdk/sdk.go": "package sdk\n\nconst Name = \"sdk\"\n\nvar Now = \"now\"\n"}, linked: []string{"example.org/sdk"}},
		{name: "it reads a variable of one", files: map[string]string{"libs/i/i.go": importer("", "var two = q.Two()"), "libs/q/two.go": "package q\n\nimport \"example.org/sdk\"\n\nfunc Two() Mode { return Loud + Mode(sdk.Now) }\n", "/example.org/sdk/sdk.go": "package sdk\n\nconst Name = \"sdk\"\n\nvar Now = \"now\"\n"}, linked: []string{"example.org/sdk"}, why: "libs/i starts later, and the initialiser of two in libs/i/i.go makes its value of sdk.Now, which another package may have changed by then"},
		{name: "what a package of another module waits for cannot be told", linked: []string{"example.org/sdk"}, why: "what the packages of other modules wait for that the binary links cannot be told"},
		{name: "a package of another module waits for none of the workspace", files: map[string]string{"/example.org/sdk/sdk.go": "package sdk\n"}, linked: []string{"example.org/sdk"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			files := maps.Clone(conf)
			files["/example.org/fresh/fresh.go"] = "package fresh\n\nconst Fresh = 1\n"
			files["/math/math.go"] = "package math\n\nconst Pi = 3\n"
			maps.Copy(files, c.files)
			in := outsideInput(t, "example.org/fresh", files)
			if in.Since = c.since; c.waits != "" {
				in.Map.Packages[c.waits] = testimpact.Package{Imports: []string{"libs/i"}}
			}
			linked := slices.Concat([]string{mp + "libs/user", mp + "libs/dot"}, startupLinked, c.linked)
			in.Map.SetLinked(map[string][]string{"e2e/a": linked, "e2e/b": linked})
			got, reason, plan := planOutside(t, in)
			if c.why == "" {
				if len(got) != 0 {
					t.Errorf("picked %q (%q), want none", got, reasonsOf(plan))
				}
				return
			}
			// The test files of e2e/a are in no other binary.
			want := every
			if strings.Contains(c.why, "e2e/a") {
				want = every[:2]
			}
			if !slices.Equal(got, want) || reason != outsideReason+": the packages may start in another order: "+c.why {
				t.Errorf("picked %q for %q, want %q for %q", got, reason, want, outsideReason+": the packages may start in another order: "+c.why)
			}
		})
	}
}

// A package of another module adds that module to the list that a binary holds
// of those it is built from. Code of the binary may ask for it.
func TestAFirstImportOfAnotherModulePicksWhereTheBinaryReadsItsModules(t *testing.T) {
	t.Parallel()
	const reads = "\n\nimport \"runtime/debug\"\n\nfunc Modules() any {\n\tinfo, _ := debug.ReadBuildInfo()\n\treturn info.Deps\n}\n"
	const may = " may read which modules the binary is built from"
	cases := []struct {
		name, outside string
		files         map[string]string
		linked        []string
		want          []string
		why           string
	}{
		{name: "nothing does", outside: "example.org/fresh"},
		{name: "a package does that the binary does not link", outside: "example.org/fresh", files: map[string]string{"libs/z/z.go": "package z" + reads}},
		{name: "a package that it links does", outside: "example.org/fresh", files: map[string]string{"libs/k/k.go": "package k" + reads}, want: every, why: "libs/k/k.go" + may},
		{name: "a package of another module that it links does", outside: "example.org/fresh", files: map[string]string{"/example.org/sdk/sdk.go": "package sdk" + reads}, linked: []string{"example.org/sdk"}, want: every, why: "/example.org/sdk/sdk.go" + may},
		{name: "a test file does by the file of the binary", outside: "example.org/fresh", files: map[string]string{"e2e/a/a_test.go": "package a\n\nimport \"debug/buildinfo\"\n\nfunc modules(file string) any {\n\tinfo, _ := buildinfo.ReadFile(file)\n\treturn info.Deps\n}\n"}, want: every[:2], why: "e2e/a/a_test.go" + may},
		{name: "the standard library, which is of no module", outside: "fresh", files: map[string]string{"libs/k/k.go": "package k" + reads}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{"/" + c.outside + "/fresh.go": "package fresh\n\nconst Fresh = 1\n", "/math/math.go": "package math\n\nconst Pi = 3\n", "/runtime/debug/mod.go": "package debug\n"}
			maps.Copy(files, c.files)
			in := outsideInput(t, c.outside, files)
			linked := slices.Concat([]string{mp + "libs/user", "runtime/debug"}, startupLinked, c.linked)
			in.Map.SetLinked(map[string][]string{"e2e/a": linked, "e2e/b": linked})
			got, reason, plan := planOutside(t, in)
			if !slices.Equal(got, c.want) || !strings.HasSuffix(reason, c.why) {
				t.Errorf("picked %q (%q), want %q for %q", got, reasonsOf(plan), c.want, c.why)
			}
		})
	}
}

// An import that the importer lost may take a package out of the binaries, with
// what it ran at start: that is no matter of the order.
func TestAFirstImportOfAnOutsidePackagePicksWhereAnotherImportWent(t *testing.T) {
	t.Parallel()
	in := outsideInput(t, "example.org/fresh", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n", "/math/math.go": "package math\n\nconst Pi = 3\n"})
	src := in.Source.(beyond)
	src.old["libs/i/a.go"] = "package i\n\nimport _ \"example.com/repo/libs/gone\"\n\nfunc A() int { return 1 }\n"
	src.old["libs/gone/gone.go"] = "package gone\n\nfunc init() { println() }\n"
	src.updated["libs/gone/gone.go"] = src.old["libs/gone/gone.go"]
	got, reason, _ := planOutside(t, in)
	if want := outsideReason + ": libs/i/a.go no longer imports " + mp + "libs/gone, which libs/i may then no longer wait for: it may start at another point, or a binary may no longer link " + mp + "libs/gone"; !slices.Equal(got, every) || reason != want {
		t.Errorf("picked %q for %q, want %q for %q", got, reason, every, want)
	}
}

// A landing may have changed what the binaries link, which the map does not
// say: the packages that wait for the importer are then not known.
func TestAFirstImportOfAnOutsidePackagePicksWhereTheMapDoesNotSayWhatIsLinked(t *testing.T) {
	t.Parallel()
	in := outsideInput(t, "example.org/fresh", map[string]string{"/example.org/fresh/fresh.go": "package fresh\n", "/math/math.go": "package math\n\nconst Pi = 3\n"})
	in.Since = []testimpact.Change{{Path: "libs/go.mod", Status: 'M'}}
	got, reason, _ := planOutside(t, in)
	if want := outsideReason + ": the map does not say what the test binary of e2e/a links since a landing after the map's commit changed libs/go.mod"; !slices.Equal(got, every) || reason != want {
		t.Errorf("picked %q for %q, want %q for %q", got, reason, every, want)
	}
}

// The import of a test file is judged the same way. What a test file of the
// package brings, the package itself waits for; no package waits for the
// external test package.
func TestATestFilesFirstImportOfAnOutsidePackageIsJudgedByItsSource(t *testing.T) {
	t.Parallel()
	external := func(text string) string { return strings.Replace(text, "package shop\n", "package shop_test\n", 1) }
	quiet := map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nconst Fresh = 1\n"}
	acting := "package shop\n\nimport \"example.com/repo/libs/store\"\n\ntype Store struct{}\n\nfunc (s *Store) Name() string { return store.Name }\n\nfunc init() { println() }\n"
	gained := func(brings string) string {
		return edit(t, gaining(t, shopTest, strconv.Quote(brings)), "func TestFive(t *testing.T) {}", "func TestFive(t *testing.T) { _ = "+path.Base(brings)+".Fresh }")
	}
	const why = "e2e/shop starts later, and e2e/shop/shop.go has an init function"
	cases := []struct {
		name string
		// brings is the package that the test file imports, example.org/fresh
		// where it is not given.
		brings string
		shop   string
		test   func(string) string
		files  map[string]string
		// linked are further packages that the test binary links.
		linked []string
		want   []string
		why    string
	}{
		{name: "it does nothing, and nor does the package", files: quiet, want: []string{"TestFive"}},
		{name: "it is go/build, whose start may fail", brings: "go/build", files: map[string]string{"/go/build/build.go": "package build\n\nconst Fresh = 1\n\nvar Default = defaultContext()\n\nfunc defaultContext() int { return 1 }\n"}, want: []string{"TestFive", "TestFour"}},
		{name: "it has an init function", files: map[string]string{"/example.org/fresh/fresh.go": "package fresh\n\nconst Fresh = 1\n\nfunc init() {}\n"}, want: everyShopTest, why: "/example.org/fresh/fresh.go has an init function"},
		{name: "the package has an init function", shop: acting, files: quiet, want: everyShopTest, why: why},
		{name: "the package has an init function and the file is of the external test package", shop: acting, test: external, files: quiet, want: []string{"TestFive"}},
		{name: "the binary links a package of another module whose source is not at hand", test: external, files: quiet, linked: []string{"example.org/sdk"}, want: everyShopTest, why: "whether a package of another module reads which modules the binary is built from cannot be told"},
		{name: "a test file of the package itself has an init function, and the import is of the external test package", test: external, files: map[string]string{"/example.org/fresh/fresh.go": quiet["/example.org/fresh/fresh.go"], "e2e/shop/own_test.go": "package shop\n\nfunc init() { println() }\n"}, want: []string{"TestFive"}},
		{name: "an initialiser of the external test package reads a variable of another package", test: external, files: map[string]string{"/example.org/fresh/fresh.go": quiet["/example.org/fresh/fresh.go"], "libs/store/mode.go": "package store\n\nvar Mode = 1\n", "e2e/shop/own_test.go": "package shop_test\n\nimport \"example.com/repo/libs/store\"\n\nvar mode = store.Mode\n"}, want: everyShopTest, why: "e2e/shop/own_test.go starts later, and an initialiser of it reads store.Mode, which another package may have changed by then"},
		{name: "the package reads which modules the binary is built from", shop: "package shop\n\nimport \"example.com/repo/libs/store\"\n\ntype Store struct{}\n\nfunc (s *Store) Name() string { return store.Name }\n\nfunc modules() any { return debug.ReadBuildInfo }\n", test: external, files: quiet, want: everyShopTest, why: "e2e/shop/shop.go may read which modules the binary is built from"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			old, updated := shopTree(), shopTree()
			for _, tree := range []map[string]string{old, updated} {
				if c.shop != "" {
					tree["e2e/shop/shop.go"] = c.shop
				}
			}
			brings := cmp.Or(c.brings, "example.org/fresh")
			if updated["e2e/shop/shop_test.go"] = gained(brings); c.test != nil {
				old["e2e/shop/shop_test.go"], updated["e2e/shop/shop_test.go"] = c.test(shopTest), c.test(gained(brings))
			}
			for file, text := range c.files {
				if updated[file] = text; !strings.HasPrefix(file, "/") {
					old[file] = text
				}
			}
			for _, std := range bareLinked[1:] {
				updated["/"+std+"/x.go"] = "package " + path.Base(std) + "\n"
			}
			in := shopInput(t, slices.Concat([]string{mp + "e2e/shop_test"}, shopLinked, c.linked), old, updated)
			in.Source = beyond{in.Source.(source)}
			in.Changes = slices.DeleteFunc(in.Changes, func(c testimpact.Change) bool { return strings.HasPrefix(c.Path, "/") })
			got, reasons, plan := shopPicks(t, in)
			if !slices.Equal(got, c.want) || !strings.Contains(reasons["TestOne"], c.why) {
				t.Errorf("picked %q (%q), want %q for %q", got, reasons, c.want, c.why)
			}
			if notes := importNotes(plan); c.why == "" && (len(notes) != 1 || !strings.Contains(notes[0], "what that links anew ("+brings+") only makes values")) {
				t.Errorf("notes = %q, want one that names %s", notes, brings)
			}
		})
	}
}

// A first external test package is itself new to the binary: nothing waited for
// it, and nothing starts later for what it brings.
func TestAFirstImportOfAnOutsidePackageByANewTestPackageMovesNothing(t *testing.T) {
	t.Parallel()
	old, updated := shopTree(), shopTree()
	old["libs/store/mode.go"], updated["libs/store/mode.go"] = "package store\n\nvar Mode = 1\n", "package store\n\nvar Mode = 1\n"
	updated["e2e/shop/out_test.go"] = "package shop_test\n\nimport (\n\t\"testing\"\n\n\t\"example.com/repo/libs/store\"\n\t\"example.org/fresh\"\n)\n\nvar mode = store.Mode\n\nfunc TestOut(t *testing.T) { _ = fresh.Fresh }\n"
	updated["/example.org/fresh/fresh.go"] = "package fresh\n\nconst Fresh = 1\n"
	in := shopInput(t, shopLinked, old, updated)
	in.Source = beyond{in.Source.(source)}
	in.Changes = slices.DeleteFunc(in.Changes, func(c testimpact.Change) bool { return strings.HasPrefix(c.Path, "/") })
	if got, reasons, _ := shopPicks(t, in); slices.ContainsFunc(got, func(name string) bool { return slices.Contains(everyShopTest, name) }) {
		t.Errorf("picked %q (%q), want no test that was there", got, reasons)
	}
}

// toolchain is a source that reads the packages of the standard library from
// the toolchain that runs the tests, each once.
type toolchain struct {
	source
	read map[string]*build.Package
}

func (s toolchain) at(importPath string) *build.Package {
	pkg, ok := s.read[importPath]
	if !ok {
		ctx := build.Default
		ctx.CgoEnabled = false
		pkg, _ = ctx.Import(importPath, "", 0)
		s.read[importPath] = pkg
	}
	return pkg
}

func (s toolchain) Outside(importPaths ...string) ([]string, bool) {
	linked := map[string]bool{}
	for queue := slices.Clone(importPaths); len(queue) > 0; queue = queue[1:] {
		if !linked[queue[0]] {
			linked[queue[0]] = true
			queue = append(queue, s.at(queue[0]).Imports...)
		}
	}
	return slices.Sorted(maps.Keys(linked)), true
}

func (s toolchain) GoFiles(dir string) []string {
	if !strings.HasPrefix(dir, "/") {
		return s.source.GoFiles(dir)
	}
	var files []string
	for _, name := range s.at(dir[1:]).GoFiles {
		files = append(files, dir+"/"+name)
	}
	return files
}

func (s toolchain) New(file string) []byte {
	if !strings.HasPrefix(file, "/") {
		return s.source.New(file)
	}
	data, err := os.ReadFile(filepath.Join(s.at(path.Dir(file)[1:]).Dir, path.Base(file)))
	if err != nil {
		return nil
	}
	return data
}

// go/build runs code when a process starts: it makes the build context of the
// running system, from the environment. Every such variable of what it links is
// one that was read (ownStart). A toolchain that adds one, or an init function,
// picks every test again, and this one says so: read what it does, and list it
// if it touches nothing but variables of its own package.
func TestAFirstImportOfGoBuildPicksOneTestOfEachBinary(t *testing.T) {
	t.Parallel()
	in := outsideInput(t, "go/build", nil)
	src := toolchain{source: in.Source.(beyond).source, read: map[string]*build.Package{}}
	in.Source = src
	// What the test binaries link of the standard library with testing.
	linked, ok := src.Outside("testing", "testing/internal/testdeps", "math")
	if !ok || slices.Contains(linked, "go/doc") || slices.Contains(linked, "internal/buildcfg") {
		t.Fatalf("testing links %q (%v), want neither go/doc nor internal/buildcfg", linked, ok)
	}
	linked = slices.Concat(linked, startupLinked, []string{mp + "libs/user"})
	in.Map.SetLinked(map[string][]string{"e2e/a": linked, "e2e/b": linked})
	got, reason, plan := planOutside(t, in)
	if want := []string{"e2e/a TestB", "e2e/b TestC"}; !slices.Equal(got, want) || !strings.Contains(reason, "may fail there alike in every test of the binary: the cheapest test of its binary") {
		t.Errorf("picked %q (%q), want %q, the cheapest of each binary", got, reasonsOf(plan), want)
	}
	for importPath, names := range testimpact.OwnStart {
		var declared []string
		for _, file := range src.GoFiles("/" + importPath) {
			for _, name := range names {
				if text := string(src.New(file)); strings.Contains(text, "\nvar "+name+" ") || strings.Contains(text, "\n\t"+name+" ") {
					declared = append(declared, name)
				}
			}
		}
		if slices.Sort(declared); !slices.Equal(slices.Compact(declared), names) {
			t.Errorf("of %q, %s declares %q", names, importPath, declared)
		}
	}
}
