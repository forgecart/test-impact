// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact_test

import (
	"cmp"
	"go/build"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/forgecart/test-impact"
)

// gainFixture: a type, and who uses it, in the module libs.
//
//	libs/h TestIdle   the cheapest; executed Idle, which names nothing of the type
//	libs/h TestNew    executed NewHandler
//	libs/h TestServe  executed NewHandler and Handler.Serve
//	libs/u TestUse    executed Use, which calls NewHandler, NewHandler and List
//	libs/u TestNone   executed None and Count, which name nothing of the type, and List
//	libs/w TestAlone  executed Alone; its binary does not link the type
//
// Only the binary of libs/u links the templates and net/rpc. The files
// libs/u/list.go and the like are a case's own to write.
func gainFixture() (*testimpact.Map, map[string][]string, map[string]string) {
	rec := func(pkg, name string, millis int64, funcs ...string) testimpact.Recorded {
		return testimpact.Recorded{Test: testimpact.Test{Package: pkg, Name: name, Passed: true, Millis: millis}, Funcs: funcs}
	}
	m := testimpact.Build("c0", "libs", []string{"libs/u/list.go#Never"}, []testimpact.Recorded{
		rec("libs/h", "TestIdle", 1, "libs/h/h.go#Idle"),
		rec("libs/h", "TestNew", 5, "libs/h/h.go#NewHandler"),
		rec("libs/h", "TestServe", 9, "libs/h/h.go#NewHandler", "libs/h/h.go#Handler.Serve"),
		rec("libs/u", "TestUse", 9, "libs/h/h.go#NewHandler", "libs/u/u.go#Use", "libs/u/list.go#List"),
		rec("libs/u", "TestNone", 3, "libs/u/u.go#None", "libs/u/list.go#List", "libs/u/list.go#Count"),
		rec("libs/w", "TestAlone", 2, "libs/w/w.go#Alone"),
	}, map[string]testimpact.Package{"libs/h": {}, "libs/u": {Imports: []string{"libs/h"}}, "libs/w": {}})
	const at = testimpact.FixturePrefix
	m.SetLinked(map[string][]string{
		"libs/h": {at + "libs/h", "errors", "testing"},
		"libs/u": {at + "libs/h", at + "libs/u", "errors", "net/rpc", "reflect", "testing", "text/template"},
		"libs/w": {at + "libs/w", "testing"},
	})
	m.Methods = &testimpact.Methods{Version: testimpact.MethodsVersion, Names: []string{"Render_All", "String"}}
	tests := map[string][]string{"libs/h": {"TestIdle", "TestNew", "TestServe"}, "libs/u": {"TestNone", "TestUse"}, "libs/w": {"TestAlone"}}
	tree := map[string]string{
		"libs/h/h.go": "package h\n\ntype Handler struct{ n int }\n\nfunc NewHandler() *Handler { return &Handler{} }\n\n" +
			"func (x *Handler) Serve() int { return x.n }\n\nfunc Idle() {}\n",
		"libs/h/h_test.go": "package h\n\nimport \"testing\"\n\nfunc TestIdle(t *testing.T) { Idle() }\n\nfunc TestNew(t *testing.T) { NewHandler() }\n\n" +
			"func TestServe(t *testing.T) { NewHandler().Serve() }\n",
		"libs/u/u.go": "package u\n\nimport \"example.com/repo/libs/h\"\n\nfunc Use() { h.NewHandler() }\n\nfunc None() {}\n",
		"libs/u/u_test.go": "package u\n\nimport \"testing\"\n\nfunc TestUse(t *testing.T) { Use(); List(1) }\n\n" +
			"func TestNone(t *testing.T) { None(); List(2); Count() }\n",
		"libs/w/w.go":      "package w\n\nfunc Alone() {}\n",
		"libs/w/w_test.go": "package w\n\nimport \"testing\"\n\nfunc TestAlone(t *testing.T) { Alone() }\n",
	}
	return m, tests, tree
}

// An exported method that a type gains is a change of the type, which
// reaches whatever names it, only where code that was there can tell the
// type by it. Otherwise it reaches the tests of the type's users that may
// list its methods, and the cheapest test that compiles its package. Each
// case is a way in which code can see a method that it does not call, or
// one that looks like it.
func TestAnExportedMethodATypeGainsReachesWhoCanSeeIt(t *testing.T) {
	t.Parallel()
	const half = "func (x *Handler) Half() int { return x.n / 2 }\n"
	var (
		compiled = []string{"libs/h TestIdle"}
		users    = []string{"libs/h TestNew", "libs/h TestServe", "libs/u TestUse"}
		seen     = []string{"libs/h TestIdle", "libs/u TestUse"}
		every    = []string{"libs/h TestIdle", "libs/h TestNew", "libs/h TestServe", "libs/u TestUse"}
	)
	// handler is libs/h/h.go with its type and its method Serve declared
	// so; in is a file of libs/u that imports libs/h and holds a text.
	handler := func(typ, serve string) map[string]string {
		_, _, tree := gainFixture()
		text := strings.Replace(tree["libs/h/h.go"], "type Handler struct{ n int }", typ, 1)
		return map[string]string{"libs/h/h.go": strings.Replace(text, "func (x *Handler) Serve() int { return x.n }", serve, 1)}
	}
	const (
		serve   = "func (x *Handler) Serve() int { return 0 }"
		ofValue = "func (x Handler) Serve() int { return 0 }"
	)
	uses := func(text string) map[string]string {
		return map[string]string{"libs/u/more.go": "package u\n\nimport \"example.com/repo/libs/h\"\n\n" + text + "\n"}
	}
	list := func(text string) map[string]string {
		return map[string]string{"libs/u/list.go": "package u\n\nimport \"reflect\"\n\n" + text + "\n"}
	}
	// listing is list in a file with more imports, each as it is written.
	listing := func(text string, imports ...string) map[string]string {
		return map[string]string{"libs/u/list.go": "package u\n\nimport (\n\t" + strings.Join(append(imports, `"reflect"`), "\n\t") + "\n)\n\n" + text + "\n"}
	}
	const (
		zone    = "package h\n\ntype Zone struct{}\n\nfunc (Zone) Serve() {}\n"
		quarter = "\nfunc (z Zone) Quarter() int { return 0 }\n"
	)
	const (
		other = "type other struct{}\n\nfunc (other) Half() int { return 1 }\n\n"
		both  = other + "type Both struct {\n\t*h.Handler\n\tother\n}\n\n"
		alone = "type Alone struct {\n\t*h.Handler\n\tn int\n}\n\n"
	)
	names := func(at string) func(*testimpact.Map) {
		return func(m *testimpact.Map) { m.Methods.Names = append(m.Methods.Names, at) }
	}
	executed := func(test, fn string) func(*testimpact.Map) {
		return func(m *testimpact.Map) {
			at := slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == test })
			m.Tests[at].Executed = append(m.Tests[at].Executed, len(m.Funcs))
			m.Funcs = append(m.Funcs, fn)
		}
	}
	shares := func(at string) func(*testimpact.Map) {
		return func(m *testimpact.Map) { m.Methods.Shares = []string{"A", at} }
	}
	reads := func(test string, files ...string) func(*testimpact.Map) {
		return func(m *testimpact.Map) {
			at := slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == test })
			m.Tests[at].Read = files
		}
	}
	generatedFrom := func(from string) func(*testimpact.Config) {
		return func(cfg *testimpact.Config) { cfg.Generated.From = []string{from} }
	}
	// kept is a module outside the workspace that lies in the repository, in
	// third_party/dep, or in vendor, and links has the binary of libs/u link
	// a package of it.
	kept := map[string]string{"third_party/dep/go.mod": "module example.org/dep // kept here\n", "libs/go.mod": "module example.com/repo/libs\n"}
	// fork is such a module whose go.mod says a path of its own.
	fork := map[string]string{"third_party/dep/go.mod": "module example.net/fork\n", "libs/go.mod": "module example.com/repo/libs\n\nreplace example.org/dep => ../third_party/dep\n"}
	const at = testimpact.FixturePrefix
	links := func(importPath string) func(*testimpact.Map) {
		return func(m *testimpact.Map) {
			m.SetLinked(map[string][]string{"libs/h": {at + "libs/h"}, "libs/u": {at + "libs/h", at + "libs/u", importPath}, "libs/w": {at + "libs/w"}})
		}
	}
	const asking = "package dep\n\ntype halver interface{ Half() int }\n"
	full := func(cfg *testimpact.Config) {
		cfg.OtherFiles = testimpact.OtherFilesFull
		cfg.Quiet, cfg.Tooling = []string{"docs/"}, []testimpact.Tool{{Path: "tools/db.txt", Package: "libs/w"}}
	}
	const proto = "syntax = \"proto3\";\npackage x.v1;\noption go_package = \"example.com/repo/gen/x/v1;xv1\";\n"
	cases := []struct {
		name string
		// both are files that every tree holds, beside the fixture's or in
		// place of them, and old those that the change edits or takes away;
		// landed came with a landing after the map's commit, and changed with
		// the change: "" is a file that went.
		both, old, landed, changed map[string]string
		// method is what the change adds to libs/h/h.go: half where empty.
		method string
		// with makes the map the case's own, and config the config. moved are
		// the modules whose version the change moves, and proven another run
		// of the change.
		with   func(*testimpact.Map)
		config func(*testimpact.Config)
		moved  []testimpact.Moved
		proven *testimpact.Proven
		want   []string
	}{
		{name: "no code asks for it", want: compiled},
		{name: "the method is not exported", method: "func (x *Handler) half() int { return x.n / 2 }\n", want: nil},
		{name: "a cheaper test of another package links it", with: func(m *testimpact.Map) {
			m.Tests[slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == "TestNone" })].Millis = 0
		}, want: compiled},
		{name: "the change gives a field of the type another type too, in a file after", both: beside(handler("", serve), beside(map[string]string{"libs/h/type.go": "package h\n\ntype Handler struct{ n int }\n"}, list("func List(v any) int { return reflect.TypeOf(v).NumMethod() }"))),
			changed: map[string]string{"libs/h/type.go": "package h\n\ntype Handler struct{ n int64 }\n"}, want: every},

		// An interface, or a lookup by reflection, that has its name.
		{name: "an interface type of its package has a method of its name", both: map[string]string{"libs/h/port.go": "package h\n\ntype halver interface{ Half() int }\n"}, want: users},
		{name: "one of another package does", both: map[string]string{"libs/w/port.go": "package w\n\ntype Halver interface{ Half() int }\n"}, want: users},
		{name: "one written in a type assertion does", both: uses("func Halve(v any) bool { _, ok := v.(interface{ Half() int }); return ok }"), want: users},
		{name: "one written in a type switch does", both: uses("func Halve(v any) bool {\n\tswitch v.(type) {\n\tcase interface{ Half() int }:\n\t\treturn true\n\t}\n\treturn false\n}"), want: users},
		{name: "one does, and its file calls the method", both: uses("type halver interface{ Half() int }\n\nfunc Halve(v any) bool { x, ok := v.(halver); return ok && x.Half() > 0 }"), want: users},
		{name: "one of a test file does", both: map[string]string{"libs/w/port_test.go": "package w\n\ntype halver interface{ Half() int }\n"}, want: users},
		{name: "one of another shape does", both: map[string]string{"libs/w/port.go": "package w\n\ntype Halver interface{ Half(by int) (int, error) }\n"}, want: users},
		{name: "one does in a file after another that calls a function of the name", both: map[string]string{"libs/u/more.go": "package u\n\nfunc Half() {}\n\nfunc Call() {\n\tHalf()\n}\n", "libs/w/port.go": "package w\n\ntype Halver interface{ Half() int }\n"}, want: users},
		{name: "one has a method of a longer name", both: map[string]string{"libs/w/port.go": "package w\n\ntype Halver interface{ HalfLife() int }\n"}, want: compiled},
		{name: "one of a package that no binary links does", both: map[string]string{"tools/x/port.go": "package x\n\ntype Halver interface{ Half() int }\n"}, want: compiled},
		{name: "one of a test file that no binary of the module holds does", both: map[string]string{"tools/x/port_test.go": "package x\n\ntype Halver interface{ Half() int }\n"}, want: compiled},
		{name: "code outside the repository asks for a method of its name", with: names("Half"), want: users},
		{name: "generated code may, whose source writes the name otherwise", method: "func (x *Handler) RenderAll() {}\n", want: users},
		{name: "the predeclared error does, which no file declares", method: "func (x *Handler) Error() string { return \"\" }\n", want: users},
		{name: "a method is looked up by its name", both: beside(list("func Count(v any) { reflect.ValueOf(v).MethodByName(\"Whole\") }"), map[string]string{"libs/w/more.go": "package w\n\nimport \"reflect\"\n\nfunc Count(v any) { reflect.ValueOf(v).MethodByName(\"Half\") }\n"}), want: users},
		{name: "a method of another name is looked up", both: list("func List(v any) { reflect.ValueOf(v).MethodByName(\"Whole\") }"), want: compiled},
		{name: "the change brings the interface", changed: map[string]string{"libs/h/port.go": "package h\n\ntype halver interface{ Half() int }\n"}, want: compiled},
		{name: "the change gives an interface the method, which reaches who names that", old: list("type halver interface{ Serve() int }\n\nfunc List(v any) bool { _, ok := v.(halver); return ok }"),
			changed: list("type halver interface{ Serve() int; Half() int }\n\nfunc List(v any) bool { _, ok := v.(halver); return ok }"), want: []string{"libs/h TestIdle", "libs/u TestNone", "libs/u TestUse"}},
		{name: "the change takes the interface away", old: map[string]string{"libs/w/port.go": "package w\n\ntype Halver interface{ Half() int }\n"}, changed: map[string]string{"libs/w/port.go": ""}, want: users},

		// What the map cannot say.
		{name: "the map does not say what the code outside asks for", with: func(m *testimpact.Map) { m.Methods = nil }, want: users},
		{name: "an older reader said it", with: func(m *testimpact.Map) { m.Methods.Version-- }, want: users},
		{name: "a newer reader said it", with: func(m *testimpact.Map) { m.Methods.Version++ }, want: users},
		{name: "a landing brought the interface", landed: map[string]string{"libs/w/port.go": "package w\n\ntype Halver interface{ Half() int }\n"}, want: users},
		{name: "a landing brought it to a file that the change takes it from", old: map[string]string{"libs/w/port.go": "package w\n"},
			landed:  map[string]string{"libs/w/port.go": "package w\n\ntype Halver interface{ Half() int }\n"},
			changed: map[string]string{"libs/w/port.go": "package w\n\ntype Halver interface{ Whole() int }\n"}, want: users},
		{name: "a landing changed a module's versions", landed: map[string]string{"libs/go.mod": "module example.com/repo/libs\n"}, want: users},
		{name: "the change moves one that no binary links, which may be a generator's", changed: map[string]string{"libs/go.mod": "module example.com/repo/libs\n"}, moved: []testimpact.Moved{{Path: "example.org/gen", From: "v1.0.0", To: "v1.1.0"}}, want: users},
		{name: "the change edits a file of every test that another run answers for", config: func(cfg *testimpact.Config) {
			cfg.FullRun = append(cfg.FullRun, testimpact.Rule{Pattern: "tools/flags.txt", Why: "how the tests are built", Once: true})
		}, changed: map[string]string{"tools/flags.txt": "-v\n"}, proven: &testimpact.Proven{Later: true}, want: users},
		{name: "a landing changed a file that no rule lists", config: full, landed: map[string]string{"tools/gen.txt": "v2\n"}, want: users},
		{name: "a landing changed a quiet file, and one behind a package", config: full, landed: map[string]string{"docs/notes.md": "Half\n", "tools/db.txt": "v2\n"}, want: compiled},
		{name: "a landing changed a file that a config which reaches such files does not list", landed: map[string]string{"tools/gen.txt": "v2\n"}, want: compiled},
		{name: "a landing changed a command that generates code", old: map[string]string{"libs/w/gen.go": "package w\n\n//go:generate mockgen -out x.go\n"}, landed: map[string]string{"libs/w/gen.go": "package w\n\n//go:generate mockgen -out x.go -all\n"}, want: users},
		{name: "the change adds one", changed: map[string]string{"libs/w/gen.go": "package w\n\n//go:generate mockgen -out x.go\n"}, want: users},
		{name: "the change moves one, and edits the line below", old: map[string]string{"libs/w/gen.go": "package w\n\n//go:generate mockgen -out x.go\n\nvar one = 1\n"}, changed: map[string]string{"libs/w/gen.go": "package w\n\nvar one = 2\n\n//go:generate mockgen -out x.go"}, want: compiled},
		{name: "the change adds one to a file that is no Go file", changed: map[string]string{"docs/gen.md": "//go:generate mockgen\n"}, want: compiled},

		// Code outside the workspace that the repository keeps.
		{name: "the change edits a package that the repository keeps", both: kept, with: links("example.org/dep"), changed: map[string]string{"third_party/dep/dep.go": asking}, want: users},
		{name: "a landing did", both: kept, with: links("example.org/dep"), landed: map[string]string{"third_party/dep/dep.go": asking}, want: users},
		{name: "the change edits a file below one, which it may embed", both: kept, with: links("example.org/dep"), changed: map[string]string{"third_party/dep/pages/page.tmpl": "{{.Half}}"}, want: users},
		{name: "the change edits a package of it that lies deeper", both: kept, with: links("example.org/dep/sub"), changed: map[string]string{"third_party/dep/sub/dep.go": asking}, want: users},
		{name: "the change edits a vendored package", both: kept, with: links("example.org/dep"), changed: map[string]string{"libs/vendor/example.org/dep/dep.go": asking}, want: users},
		{name: "the change edits one that a test binary links by a path of the workspace", both: map[string]string{"third_party/dep/go.mod": "module example.com/repo/dep\n"}, with: links("example.com/repo/dep"), changed: map[string]string{"third_party/dep/dep.go": asking}, want: users},
		{name: "the change edits one whose go.mod says another path, as a fork's may, which the go.mod of a module of the workspace takes in", both: fork, with: links("example.org/dep"), changed: map[string]string{"third_party/dep/dep.go": asking}, want: users},
		{name: "a landing edited a package of such a one that lies deeper", both: fork, with: links("example.org/dep/sub"), landed: map[string]string{"third_party/dep/sub/dep.go": asking}, want: users},
		{name: "the change edits such a one that go.work takes in", both: beside(fork, map[string]string{"go.work": "go 1.27\n\nuse ./libs\n\nreplace example.org/other => ./third_party/dep\n"}), with: links("example.org/other"), changed: map[string]string{"third_party/dep/dep.go": asking}, want: users},
		{name: "the change edits such a one that no replace names", both: beside(fork, map[string]string{"libs/go.mod": "module example.com/repo/libs\n"}), with: links("example.org/dep"), changed: map[string]string{"third_party/dep/dep.go": asking}, want: compiled},
		{name: "the change edits a module beside, and a replace names a path outside the repository", both: beside(fork, map[string]string{"libs/go.mod": "module example.com/repo/libs\n\nreplace example.org/dep => ../../dep\n"}), with: links("example.org/dep"), changed: map[string]string{"third_party/dep/dep.go": asking}, want: users},
		{name: "the change edits a file of a module of the workspace, and a replace names such a path", both: map[string]string{"libs/go.mod": "module example.com/repo/libs\n\nreplace example.org/dep => ../../dep\n"}, changed: map[string]string{"libs/x/notes.txt": "Half"}, want: compiled},
		{name: "the change edits a file below a module of the workspace, which a replace puts in the place of another too", both: map[string]string{
			"libs/dep/go.mod": "module example.com/repo/libs/dep\n", "libs/go.mod": "module example.com/repo/libs\n\nreplace example.org/dep => ./dep\n",
		}, with: func(m *testimpact.Map) {
			m.SetLinked(map[string][]string{"libs/h": {at + "libs/h"}, "libs/u": {at + "libs/dep", at + "libs/h", at + "libs/u", "example.org/dep"}, "libs/w": {at + "libs/w"}})
		}, changed: map[string]string{"libs/dep/pages/page.tmpl": "{{.Half}}"}, want: users},
		{name: "the change edits a package of it that no binary links", both: kept, with: links("example.org/dep/sub"), changed: map[string]string{"third_party/dep/dep.go": asking}, want: compiled},
		{name: "the change edits a vendored package that no binary links", both: kept, with: links("example.org/dep"), changed: map[string]string{"libs/vendor/example.org/other/dep.go": asking}, want: compiled},
		{name: "the change edits a test file of one", both: kept, with: links("example.org/dep"), changed: map[string]string{"third_party/dep/dep_test.go": asking}, want: compiled},
		{name: "the change adds a file to a package of the workspace, and a document", both: kept, with: links("example.org/dep"), changed: map[string]string{"libs/w/more.go": "package w\n", "libs/docs/notes.md": "Half\n"}, want: compiled},
		{name: "the change adds a file below one, which its tests may read", both: kept, with: links("example.org/dep"), changed: map[string]string{"libs/w/testdata/page.tmpl": "{{.Half}}"}, want: []string{"libs/h TestIdle", "libs/w TestAlone"}},
		{name: "a landing took the interface away", old: map[string]string{"libs/w/port.go": "package w\n\ntype Halver interface{ Half() int }\n"}, landed: map[string]string{"libs/w/port.go": "package w\n"}, want: compiled},
		{name: "a landing took the file of the interface away, which a generator may write now", old: map[string]string{"libs/w/port.go": "package w\n\ntype Halver interface{ Half() int }\n"}, landed: map[string]string{"libs/w/port.go": ""}, want: users},
		{name: "a landing took a file away", old: map[string]string{"libs/w/port.go": "package w\n"}, landed: map[string]string{"libs/w/port.go": ""}, want: compiled},
		{name: "a landing imports a package outside that no binary links", landed: map[string]string{"libs/w/more.go": "package w\n\nimport _ \"example.org/new\"\n"}, want: users},
		{name: "a landing imports a package outside that a binary links", landed: map[string]string{"libs/w/more.go": "package w\n\nimport _ \"errors\"\n"}, want: compiled},
		{name: "a landing of another module imports a package outside", landed: map[string]string{"tools/x/more.go": "package x\n\nimport _ \"example.org/new\"\n"}, want: compiled},
		{name: "a landing's test file imports one, in a package without tests of the module", landed: map[string]string{"tools/x/more_test.go": "package x\n\nimport _ \"example.org/new\"\n"}, want: compiled},
		{name: "a landing links packages, one of which links one that has the interface", both: map[string]string{"libs/x/x.go": "package x\n\nimport _ \"example.com/repo/libs/y\"\n", "libs/y/y.go": "package y\n\ntype Halver interface{ Half() int }\n", "libs/a/a.go": "package a\n", "libs/z/z.go": "package z\n"},
			landed: map[string]string{"libs/h/more.go": "package h\n", "libs/w/rest.go": "package w\n", "libs/w/more.go": "package w\n\nimport (\n\t_ \"errors\"\n\n\t_ \"example.com/repo/libs/a\"\n\t_ \"example.com/repo/libs/x\"\n\t_ \"example.com/repo/libs/z\"\n)\n"}, want: users},
		{name: "a landing links a package that does not", both: map[string]string{"libs/x/x.go": "package x\n"},
			landed: map[string]string{"libs/w/more.go": "package w\n\nimport _ \"example.com/repo/libs/x\"\n"}, want: compiled},
		{name: "a landing links generated code, which no tree holds", landed: map[string]string{"libs/w/more.go": "package w\n\nimport _ \"example.com/repo/libs/gen\"\n"}, want: users},
		{name: "a landing's file does not parse", landed: map[string]string{"libs/w/more.go": "package w\n\nimport (\n"}, want: users},
		{name: "a file that names the type does not parse", both: uses("func Broken(x *h.Handler {"), want: users},
		{name: "a file that may ask for it does not parse", both: map[string]string{"libs/w/more.go": "package w\n\ntype Halver interface {\n\tHalf(\n"}, want: users},
		{name: "a file that names it otherwise does not parse", both: map[string]string{"libs/w/more.go": "package w\n\nfunc Half(\n"}, want: compiled},
		{name: "a file that does not name it does not parse", both: map[string]string{"libs/w/more.go": "package w\n\nfunc PreHalf(HalfLife\n"}, want: compiled},
		{name: "a landing changed a source of generated code that names it", old: map[string]string{"proto/x.proto": proto}, landed: map[string]string{"proto/x.proto": proto + "service X { rpc half(A) returns (B); }\n"}, want: users},
		{name: "a landing changed one that does not", old: map[string]string{"proto/x.proto": proto}, landed: map[string]string{"proto/x.proto": proto + "service X { rpc Whole(A) returns (B); }\n"}, want: compiled},
		{name: "a landing put it into one, and the change takes it out again", old: map[string]string{"proto/x.proto": proto}, landed: map[string]string{"proto/x.proto": proto + "service X { rpc Half(A) returns (B); }\n"}, changed: map[string]string{"proto/x.proto": proto}, want: users},
		{name: "a landing changed one that does not, to which the change adds it", old: map[string]string{"proto/x.proto": proto}, landed: map[string]string{"proto/x.proto": proto + "service X { rpc Whole(A) returns (B); }\n"}, changed: map[string]string{"proto/x.proto": proto + "service X { rpc Whole(A) returns (B); rpc Half(A) returns (B); }\n"}, want: compiled},
		{name: "a landing changed a generator", config: generatedFrom("tools/gen/"), landed: map[string]string{"tools/gen/main.go": "package main\n"}, want: users},
		{name: "the change edits a generator", config: generatedFrom("tools/gen/"), changed: map[string]string{"tools/gen/main.go": "package main\n"}, want: users},
		{name: "a landing changed typed queries, one of its name", landed: map[string]string{"libs/u/queries/x.sql": "-- name: Half :one\nSELECT 1;\n"}, want: users},
		{name: "the change adds its name to a source of generated code", old: map[string]string{"proto/x.proto": proto}, changed: map[string]string{"proto/x.proto": proto + "service X { rpc Half(A) returns (B); }\n"}, want: compiled},
		{name: "the change edits a source that names it already", old: map[string]string{"proto/x.proto": proto + "// Half.\n"}, changed: map[string]string{"proto/x.proto": proto + "// Half.\nmessage A {}\n"}, want: compiled},
		{name: "the change puts it in place of another there", old: map[string]string{"proto/x.proto": proto + "service X { rpc Whole(A) returns (B); }\n"}, changed: map[string]string{"proto/x.proto": proto + "service X { rpc Half(A) returns (B); }\n"}, want: users},

		{name: "the change renames an rpc whose name another service keeps", old: map[string]string{"proto/x.proto": proto + "service X { rpc Whole(A) returns (B); }\nservice Y { rpc Whole(A) returns (B); }\n"},
			changed: map[string]string{"proto/x.proto": proto + "service X { rpc Half(A) returns (B); }\nservice Y { rpc Whole(A) returns (B); }\n"}, want: users},
		{name: "the change moves an rpc to a new service, line for line", old: map[string]string{"proto/x.proto": proto + "service X {\nrpc One(A) returns (B);\nrpc Whole(A) returns (B);\n}\n"},
			changed: map[string]string{"proto/x.proto": proto + "service X {\nrpc One(A) returns (B);\nrpc Half(A) returns (B);\n}\nservice Y {\nrpc Whole(A) returns (B);\n}\n"}, want: users},
		{name: "the change adds its name beside an import, a message and a comment", old: map[string]string{"proto/x.proto": proto + "message A {}\nservice X { rpc Whole(A) returns (B); }\n"},
			changed: map[string]string{"proto/x.proto": proto + "import \"proto/y.proto\";\n// A is one.\nmessage A { string a = 1; }\nmessage B {}\nservice X { rpc Half(A) returns (B); rpc Whole(A) returns (B); }\n"}, want: compiled},
		{name: "the change adds its name to a source that does not parse", old: map[string]string{"proto/x.proto": proto + "service X {\n"}, changed: map[string]string{"proto/x.proto": proto + "service X { rpc Half(A) returns (B);\n"}, want: users},
		{name: "the change mends one that did not parse, and adds its name", old: map[string]string{"proto/x.proto": proto + "service X {\n"}, changed: map[string]string{"proto/x.proto": proto + "service X { rpc Half(A) returns (B); }\n"}, want: users},
		{name: "a landing brought one that does not parse, and the change adds its name to another", landed: map[string]string{"proto/x.proto": proto + "service X {\n"},
			changed: map[string]string{"db/x.sql": "-- name: Half :one\nSELECT 1;\n"}, want: compiled},
		{name: "the change adds a query of its name, one more, a comment and a line before them", old: map[string]string{"db/x.sql": "-- name: Whole :one\nSELECT 1;\n"},
			changed: map[string]string{"db/x.sql": "SET search_path TO a;\n-- Half is another.\n-- name: Half :one\nSELECT 2;\n\n-- name: Whole :one\n\t-- It is one.\nSELECT 1;\n\n-- name: Third :one\nSELECT 3;\n"}, want: compiled},
		{name: "the change renames a query whose name another part keeps", old: map[string]string{"db/x.sql": "-- name: Whole :one\nSELECT 1;\n\n-- name: Other :one\nSELECT 2 AS Whole;\n"},
			changed: map[string]string{"db/x.sql": "-- name: Half :one\nSELECT 1;\n\n-- name: Other :one\nSELECT 2 AS Whole;\n"}, want: users},
		{name: "the change takes a query's text for the one it adds", old: map[string]string{"db/x.sql": "-- name: Whole :one\nSELECT 1;\n"},
			changed: map[string]string{"db/x.sql": "-- name: Whole :one\n-- name: Half :one\nSELECT 1;\n"}, want: users},
		{name: "the change takes a source away, and adds its name to another", old: map[string]string{"proto/x.proto": proto + "service X { rpc Whole(A) returns (B); }\n"},
			changed: map[string]string{"proto/x.proto": "", "db/x.sql": "-- name: Half :one\nSELECT 1;\n"}, want: users},
		{name: "the change takes a name from one source and adds its name to another", old: map[string]string{"proto/x.proto": proto + "service X { rpc Whole(A) returns (B); }\n", "proto/y.proto": proto},
			changed: map[string]string{"proto/x.proto": proto, "proto/y.proto": proto + "service Y { rpc Half(A) returns (B); }\n"}, want: users},
		{name: "the change takes a name from a source, and no source has its name", old: map[string]string{"proto/x.proto": proto + "service X { rpc Whole(A) returns (B); }\n"}, changed: map[string]string{"proto/x.proto": proto}, want: compiled},

		// A name that code selects, which may be another's member now.
		{name: "a type that embeds it has the name from another", both: uses(both + "func HalfOf(b Both) int { return b.Half() }"), want: users},
		{name: "a type embeds it after another that has the name", both: uses(other + "type Both struct {\n\tother\n\t*h.Handler\n}\n\nfunc HalfOf(b Both) int { return b.Half() }"), want: users},
		{name: "one does by a local type", both: uses(other + "func HalfOf() int {\n\ttype Both struct {\n\t\th.Handler\n\t\tother\n\t}\n\treturn Both{}.Half()\n}"), want: users},
		{name: "one does by an alias", both: uses(other + "type Named = h.Handler\n\ntype Both struct {\n\tNamed\n\tother\n}\n\nfunc HalfOf(b Both) int { return b.Half() }"), want: users},
		{name: "one does through an import of another name", both: map[string]string{"libs/u/more.go": "package u\n\nimport web \"example.com/repo/libs/h\"\n\n" + strings.ReplaceAll(both, "h.Handler", "web.Handler") + "func HalfOf(b Both) int { return b.Half() }\n"}, want: users},
		{name: "one does through a dot import", both: map[string]string{"libs/u/more.go": "package u\n\nimport . \"example.com/repo/libs/h\"\n\n" + strings.ReplaceAll(both, "h.Handler", "Handler") + "func HalfOf(b Both) int { return b.Half() }\n"}, want: users},
		{name: "one does through a dot import beside another of the same package", both: map[string]string{"libs/u/more.go": "package u\n\nimport (\n\t. \"example.com/repo/libs/h\"\n\tweb \"example.com/repo/libs/h\"\n)\n\nvar one web.Handler\n\n" + strings.ReplaceAll(both, "h.Handler", "Handler") + "func HalfOf(b Both) int { return b.Half() }\n"}, want: users},
		{name: "one of its own package does", both: map[string]string{"libs/h/more.go": "package h\n\n" + strings.ReplaceAll(both, "h.Handler", "Handler") + "func HalfOf(b Both) int { return b.Half() }\n"}, want: users},
		{name: "a type embeds it, and nothing selects the name", both: uses(alone), want: compiled},
		{name: "a type of its package has the name of one that it embeds from another", both: beside(uses(other+"func HalfOf(o other) int { return o.Half() }"), map[string]string{"libs/h/more.go": "package h\n\nimport \"example.org/web\"\n\ntype wrapped struct{ web.Handler }\n"}), want: compiled},
		{name: "a type embeds it alone, and something selects the name on another", both: uses(alone + other + "func HalfOf(o other) int { return o.Half() }"), want: compiled},
		{name: "a file has a method of no receiver, which no compiler takes", both: uses("func () Stop(x *h.Handler) {}"), want: compiled},
		{name: "something selects the name, and nothing embeds the type", both: uses(other + "func HalfOf(o other) int { return o.Half() }"), want: compiled},
		{name: "an alias of its pointer, which no type can embed", both: uses(other + "type Named = *h.Handler\n\nfunc HalfOf(o other) int { return o.Half() }"), want: compiled},
		{name: "a type embeds another of its name", both: map[string]string{
			"libs/w/h.go":    "package w\n\ntype Handler struct{}\n",
			"libs/u/more.go": "package u\n\nimport \"example.com/repo/libs/w\"\n\n" + strings.ReplaceAll(both, "h.Handler", "w.Handler") + "func HalfOf(b Both) int { return b.Half() }\n",
		}, want: compiled},
		{name: "a type embeds another of its name in a file that can name both", both: map[string]string{
			"libs/w/h.go":    "package w\n\ntype Handler struct{}\n",
			"libs/u/more.go": "package u\n\nimport (\n\t\"example.com/repo/libs/h\"\n\t\"example.com/repo/libs/w\"\n)\n\nvar one h.Handler\n\n" + strings.ReplaceAll(both, "h.Handler", "w.Handler") + "func HalfOf(b Both) int { return b.Half() }\n",
		}, want: users},
		{name: "a type embeds another of its name, which its own package declares", both: uses("var one h.Handler\n\ntype Handler struct{}\n\n" + strings.ReplaceAll(both, "h.Handler", "Handler") + "func HalfOf(b Both) int { return b.Half() }"), want: compiled},
		{name: "a type embeds two others in a file that names it", both: uses("var one h.Handler\n\ntype more struct{}\n\n" + other + "type Both struct {\n\tmore\n\tother\n}\n\nfunc HalfOf(b Both) int { return b.Half() }"), want: compiled},
		{name: "generated code embeds it", both: uses(other + "func HalfOf(o other) int { return o.Half() }"), with: shares("Handler"), want: users},
		{name: "generated code embeds it, and nothing selects the name", with: shares("Handler"), want: users},
		{name: "generated code gives it a method of the name", with: func(m *testimpact.Map) { m.Methods.Declares = []string{"Alone.Half", "Handler.Half", "Handler.Whole"} }, want: users},
		{name: "generated code gives it a method of another name, and another type one of the name", with: func(m *testimpact.Map) { m.Methods.Declares = []string{"Handler.Whole", "Port.Half"} }, want: compiled},
		{name: "generated code embeds another", both: uses(other + "func HalfOf(o other) int { return o.Half() }"), with: shares("Port"), want: compiled},
		{name: "the type has the name from one it embeds", both: beside(handler("type inner struct{}\n\nfunc (inner) Half() int { return 1 }\n\ntype Handler struct{ inner; n int }", ofValue), uses("func HalfOf(x *h.Handler) int { return x.Half() }")), want: users},
		{name: "the type has it so, and only a file before its own selects the name", both: beside(handler("type inner struct{}\n\nfunc (inner) Half() int { return 1 }\n\ntype Handler struct{ inner; n int }", ofValue), map[string]string{"libs/h/a.go": "package h\n\nfunc HalfOf(x *Handler) int { return x.Half() }\n"}), want: users},
		{name: "the type has it so in a file of another build, before its own", both: beside(handler("type Handler struct{ n int }", ofValue), beside(map[string]string{"libs/h/a.go": "//go:build ignore\n\npackage h\n\ntype inner struct{}\n\nfunc (inner) Half() int { return 1 }\n\ntype Handler struct{ inner; n int }\n"}, uses("func HalfOf(x *h.Handler) int { return x.Half() }"))), want: users},
		{name: "the type embeds another, and nothing selects the name", both: handler("type inner struct{}\n\ntype Handler struct{ inner; n int }", ofValue), want: compiled},
		{name: "the type embeds another, and a function has the name, called where a line starts", both: beside(handler("type inner struct{}\n\ntype Handler struct{ inner; n int }", ofValue), uses("func Half() {}\n\nfunc Call() {\n\tHalf()\n}")), want: compiled},
		{name: "the type has a field of the name", both: beside(handler("type Handler struct{ n int; m, Half int }", ofValue), uses("func HalfOf(x *h.Handler) int { return x.Half }")), want: users},
		{name: "the type is defined by another", both: beside(handler("type inner struct{ n int }\n\ntype Handler inner", ofValue), uses(other+"func HalfOf(o other) int { return o.Half() }")), want: users},
		{name: "the type is defined by a type of the package that takes a predeclared name", both: beside(handler("type string struct{ n int }\n\ntype Handler string", ofValue), uses(other+"func HalfOf(o other) int { return o.Half() }")), want: users},
		{name: "the type is defined by one of a dot import", both: beside(handler("type Handler Named", ofValue), uses(other+"func HalfOf(o other) int { return o.Half() }")), want: users},
		{name: "the type is defined by another, and nothing selects the name", both: handler("type inner struct{ n int }\n\ntype Handler inner", ofValue), want: compiled},
		{name: "the type is a predeclared one", both: beside(handler("type Handler int", serve), uses(other+"func HalfOf(o other) int { return o.Half() }")), want: compiled},
		{name: "the type is declared in a group, after another", both: handler("type (\n\tinner struct{}\n\n\tHandler struct{ n int }\n)", serve), want: compiled},
		{name: "the type is a map", both: beside(handler("type Handler map[string]int", serve), uses(other+"func HalfOf(o other) int { return o.Half() }")), want: compiled},
		{name: "the type is declared as an alias", both: handler("type inner struct{ n int }\n\ntype Handler = inner", ofValue), want: users},

		// What the type had before.
		{name: "a test file of the package declares it already", both: map[string]string{"libs/h/export_test.go": "package h\n\n" + half}, want: every},
		{name: "the type had no exported method", both: handler("type Handler struct{ n int }", "func (x *Handler) serve() int { return x.n }"), want: users},
		{name: "it had one alone, with type parameters of its own, which no program finds on a value", both: handler("type Handler struct{ n int }", "func (x *Handler) Serve[T any](v T) T { return v }"), want: users},
		{name: "it has type parameters", both: handler("type Handler[K comparable, V any] struct{ n int }", "func (x *Handler[K, V]) Serve() int { return x.n }"), method: "func (x *Handler[K, V]) Half() int { return x.n / 2 }\n", want: compiled},
		{name: "it has them, and a struct embeds it beside another type", both: beside(handler("type Handler[T any] struct{ n int }", "func (x *Handler[T]) Serve() int { return x.n }"), uses(other+"type Both struct {\n\t*h.Handler[int]\n\tother\n}")), method: "func (x *Handler[T]) Half() int { return x.n / 2 }\n", want: users},
		{name: "it has them, and an interface type has a method of that name", both: beside(handler("type Handler[T any] struct{ n int }", "func (x *Handler[T]) Serve() int { return x.n }"), uses("type halver interface{ Half() int }")), method: "func (x *Handler[T]) Half() int { return x.n / 2 }\n", want: users},
		{name: "it had such a one beside another", both: handler("type Handler struct{ n int }", "func (x *Handler) As[T any](v T) T { return v }\n\nfunc (x *Handler) Serve() int { return x.n }"), want: compiled},
		{name: "another type of its package had a method of that name with type parameters", both: map[string]string{"libs/h/more.go": "package h\n\ntype Port int\n\nfunc (Port) Serve[T any](v T) T { return v }\n"}, want: compiled},
		{name: "it had one in a test file alone", both: beside(handler("type Handler struct{ n int }", "func (x *Handler) serve() int { return x.n }"), map[string]string{"libs/h/export_test.go": "package h\n\nfunc (x *Handler) Serve() int { return x.serve() }\n"}), want: every},
		{name: "it had one in a file that the build leaves out", both: beside(handler("type Handler struct{ n int }", "func (x *Handler) serve() int { return x.n }"), map[string]string{"libs/h/more.go": "//go:build ignore\n\npackage h\n\nfunc (x *Handler) Serve() int { return x.serve() }\n"}), want: users},
		{name: "it had one in a file that only a build without cgo holds", both: beside(handler("type Handler struct{ n int }", "func (x *Handler) serve() int { return x.n }"), map[string]string{"libs/h/more.go": "//go:build !cgo\n\npackage h\n\nfunc (x *Handler) Serve() int { return x.serve() }\n"}), want: users},
		{name: "it had one in a file that only a build with cgo holds", config: func(cfg *testimpact.Config) { cfg.Build.Cgo = true }, both: beside(handler("type Handler struct{ n int }", "func (x *Handler) serve() int { return x.n }"), map[string]string{"libs/h/more.go": "//go:build cgo\n\npackage h\n\nfunc (x *Handler) Serve() int { return x.serve() }\n"}), want: users},
		{name: "it had one in a file that a build with a flag of go test leaves out", both: beside(handler("type Handler struct{ n int }", "func (x *Handler) serve() int { return x.n }"), map[string]string{"libs/h/more.go": "//go:build !race\n\npackage h\n\nfunc (x *Handler) Serve() int { return x.serve() }\n"}), want: users},
		{name: "it had one in a file that a variant's build leaves out", config: func(cfg *testimpact.Config) {
			cfg.Variants = []testimpact.Variant{{Name: "slim", Tags: []string{"slim"}}}
		}, both: beside(handler("type Handler struct{ n int }", "func (x *Handler) serve() int { return x.n }"), map[string]string{"libs/h/more.go": "//go:build !slim\n\npackage h\n\nfunc (x *Handler) Serve() int { return x.serve() }\n"}), want: users},
		{name: "it had one in a file that every build holds", both: beside(handler("type Handler struct{ n int }", "func (x *Handler) serve() int { return x.n }"), map[string]string{"libs/h/more.go": "//go:build !slim\n\npackage h\n\nfunc (x *Handler) Serve() int { return x.serve() }\n"}), want: compiled},
		{name: "it had one in a file of the build's tags", config: func(cfg *testimpact.Config) { cfg.Build.Tags = []string{"fancy"} }, both: beside(handler("type Handler struct{ n int }", "func (x *Handler) serve() int { return x.n }"), map[string]string{"libs/h/more.go": "//go:build fancy\n\npackage h\n\nfunc (x *Handler) Serve() int { return x.serve() }\n"}), want: compiled},
		{name: "it had one that a landing took away", both: handler("type Handler struct{ n int }", "func (x *Handler) serve() int { return x.n }"),
			old: map[string]string{"libs/h/more.go": "package h\n\nfunc (x *Handler) Serve() int { return x.serve() }\n"}, landed: map[string]string{"libs/h/more.go": ""}, want: users},
		{name: "a landing brought it one, and with it the records are older than the code", both: handler("type Handler struct{ n int }", "func (x *Handler) serve() int { return x.n }"),
			landed: map[string]string{"libs/h/more.go": "package h\n\nfunc (x *Handler) Serve() int { return x.serve() }\n"}, want: every},
		{name: "a value of the type had none", method: "func (x Handler) Half() int { return x.n / 2 }\n", want: users},
		{name: "a value of the type had none, and a file of another build gives its pointer the method", method: "func (x Handler) Half() int { return x.n / 2 }\n",
			changed: map[string]string{"libs/h/more.go": "//go:build ignore\n\npackage h\n\nfunc (x *Handler) Half() int { return 0 }\n"}, want: every},
		{name: "a value of the type had none, and a pointer in parentheses one", both: handler("type Handler struct{ n int }", "func (x (*Handler)) Serve() int { return x.n }"), method: "func (x Handler) Half() int { return x.n / 2 }\n", want: users},
		{name: "a value of the type had one", both: handler("type Handler struct{ n int }", "func (x Handler) Serve() int { return x.n }"), method: "func (x Handler) Half() int { return x.n / 2 }\n", want: compiled},
		{name: "it has an unexported one beside", both: map[string]string{"libs/h/more.go": "package h\n\nfunc (x *Handler) stop() {}\n"}, want: compiled},
		{name: "another type of its package has one, and it has none", both: beside(handler("type Handler struct{ n int }", "func (x *Handler) serve() int { return x.n }"), map[string]string{"libs/h/more.go": "package h\n\ntype Port int\n\nfunc (Port) Serve() {}\n"}), want: users},
		{name: "another type of its package has the method", both: map[string]string{"libs/h/more.go": "package h\n\ntype Port int\n\nfunc (Port) Half() int { return 1 }\n"}, want: compiled},
		{name: "a type of its name in another package has the method", both: map[string]string{"libs/w/h.go": "package w\n\ntype Handler int\n\nfunc (Handler) Half() int { return 1 }\n"}, want: compiled},
		{name: "generated code declares the type", both: handler("", serve), want: users},
		{name: "generated code declares it, and the external test package another of its name", both: beside(handler("", ofValue), map[string]string{"libs/h/x_test.go": "package h_test\n\ntype Handler struct{}\n"}), want: users},
		{name: "generated code declares it, and a program in its directory another of its name", both: beside(handler("", ofValue), map[string]string{"libs/h/gen.go": "//go:build ignore\n\npackage main\n\ntype Handler struct{}\n"}), want: users},
		{name: "a program in its directory declares another of its name", both: map[string]string{"libs/h/x.go": "//go:build ignore\n\npackage main\n\ntype Handler struct{}\n"}, want: compiled},
		{name: "nothing declares the type", method: "func (x *Ghost) Half() int { return 0 }\n", want: nil},

		// Whether a type that shares its methods has any, before and after.
		{name: "a value of the type may have had the name alone, which the pointer's hides", both: handler("type inner struct{}\n\ntype Handler struct{ inner; n int }", serve), want: users},
		{name: "a struct embeds the type beside another", both: uses(both), want: users},
		{name: "a struct type in place embeds it alone, and a file that names neither does not parse", both: beside(uses("var one struct{ *h.Handler }"), map[string]string{"libs/w/more.go": "package w\n\nfunc Pre(\n"}), want: compiled},
		{name: "a struct embeds the type alone, and so does a struct type in place", both: uses(alone + "var one struct{ *h.Handler }"), want: compiled},
		{name: "one embeds it beside another", both: uses(other + "var one struct {\n\th.Handler\n\tother\n}"), want: users},
		{name: "a struct embeds it and has a field of the name of its only method", both: uses("type Alone struct {\n\t*h.Handler\n\tn, Serve, m int\n}"), want: users},
		{name: "one of two does, the first", both: uses("type Hiding struct {\n\t*h.Handler\n\tServe int\n}\n\n" + alone), want: users},
		{name: "one of two does, the second", both: uses(alone + "type Hiding struct {\n\t*h.Handler\n\tServe int\n}"), want: users},
		{name: "one has a method of that name", both: beside(uses(alone), map[string]string{"libs/u/serve.go": "package u\n\nfunc (a *Alone) Serve() int { return 1 }\n"}), want: users},
		{name: "one has a method of that name with type parameters of its own", both: beside(uses(alone), map[string]string{"libs/u/serve.go": "package u\n\nfunc (a *Alone) Serve[T any](v T) T { return v }\n"}), want: users},
		{name: "one has a method of that name in a test file", both: beside(uses(alone), map[string]string{"libs/u/serve_test.go": "package u\n\nfunc (a *Alone) Serve() int { return 1 }\n"}), want: []string{"libs/h TestNew", "libs/h TestServe", "libs/u TestNone", "libs/u TestUse"}},
		{name: "one has a method of that name in generated code", both: uses(alone), with: func(m *testimpact.Map) { m.Methods.Declares = []string{"Alone.Serve"} }, want: users},
		{name: "one has another method in generated code, and another type one of that name", both: uses(alone), with: func(m *testimpact.Map) { m.Methods.Declares = []string{"Alone.Stop", "Other.Serve"} }, want: compiled},
		{name: "a type of its name in another package has", both: beside(uses(alone), map[string]string{"libs/w/more.go": "package w\n\nimport _ \"example.com/repo/libs/u\"\n\ntype Alone int\n\nfunc (a *Alone) Serve() int { return 1 }\n"}), want: compiled},
		{name: "one has a method of the name of one of two", both: beside(handler("type Handler struct{ n int }\n\nfunc (x *Handler) Stop() {}", serve), uses(alone+"func (a *Alone) Serve() int { return 1 }")), want: compiled},
		{name: "one has methods of the names of both", both: beside(handler("type Handler struct{ n int }\n\nfunc (x *Handler) Stop() {}", serve), uses(alone+"func (a *Alone) Serve() int { return 1 }\n\nfunc (a *Alone) Stop() {}")), want: users},
		{name: "the only method has the type's name, which the embedded field takes", both: beside(handler("type Handler struct{ n int }", "func (x *Handler) Handler() int { return 0 }"), uses(alone)), want: users},
		{name: "another struct embeds the one that embeds it", both: uses(alone + "type More struct{ Alone }"), want: users},
		{name: "one of another package does", both: beside(uses(alone), map[string]string{"libs/w/more.go": "package w\n\nimport \"example.com/repo/libs/u\"\n\ntype More struct{ *u.Alone }\n"}), want: users},
		{name: "one of another package embeds another of its name", both: beside(uses(alone), map[string]string{"libs/w/more.go": "package w\n\ntype Alone struct{}\n\ntype More struct{ *Alone }\n"}), want: compiled},
		{name: "a type is defined by the one that embeds it", both: uses(alone + "type Less int\n\ntype More Alone\n\ntype Most int"), want: users},
		{name: "a type is defined by the type itself, whose methods it does not have", both: uses("type More h.Handler"), want: compiled},
		{name: "generated code embeds the one that embeds it", both: uses(alone), with: shares("Alone"), want: users},
		{name: "a file that may name the one that embeds it does not parse", both: beside(uses(alone), map[string]string{"libs/u/broken.go": "package u\n\nfunc Alone(\n"}), want: users},
		{name: "a file of another package that writes its name does not parse", both: beside(uses(alone), map[string]string{"libs/w/more.go": "package w\n\nfunc Alone(\n"}), want: compiled},
		{name: "a file whose imports do not parse writes it", both: beside(uses(alone), map[string]string{"libs/w/more.go": "package w\n\nimport u \"libs/u\n\nvar a u.Alone\n"}), want: users},
		{name: "a package gives the type its name again", both: map[string]string{"libs/w/h.go": "package w\n\nimport \"example.com/repo/libs/h\"\n\ntype Handler = h.Handler\n"}, want: compiled},
		{name: "a struct embeds the type by its other name", both: uses(other + "type Named = h.Handler\n\ntype Both struct {\n\t*Named\n\tother\n}"), want: users},

		// The tests that may list the methods of a type.
		{name: "a function lists methods by their number", both: list("func List(v any) {\n\tfor i := range reflect.TypeOf(v).NumMethod() {\n\t\tprintln(i)\n\t}\n}"), want: seen},
		{name: "one asks whether there is any", both: list("func List(v any) bool { return reflect.TypeOf(v).NumMethod() == 0 || 0 < reflect.TypeOf(v).NumMethod() }"), want: compiled},
		{name: "one asks whether there is one alone", both: list("func List(v any) bool { return reflect.TypeOf(v).NumMethod() == 1 }"), want: seen},
		{name: "one ranges over them", both: list("func List(v any) {\n\tfor m := range reflect.TypeOf(v).Methods() {\n\t\tprintln(m.Name)\n\t}\n}"), want: seen},
		{name: "one takes the first", both: list("func List(v any) string { return reflect.TypeOf(v).Method(0).Name }"), want: seen},
		{name: "one looks a method up by a name it is given", both: list("func List(v any, name string) { reflect.ValueOf(v).MethodByName(name) }"), want: seen},
		{name: "one makes a type that embeds others", both: list("func List(f []reflect.StructField) reflect.Type { return reflect.StructOf(f) }"), want: seen},
		{name: "one hands the lookup on", both: list("func List(v any) func(string) reflect.Value { return reflect.ValueOf(v).MethodByName }"), want: seen},
		{name: "one asks a descriptor for its methods", both: list("func List(d Descriptor) any { return reflect.ValueOf(d.Methods().Get(0)) }"), want: compiled},
		{name: "one takes the second in a file without reflect", both: map[string]string{"libs/u/list.go": "package u\n\nfunc List(v any) string { return typeOf(v).Method(1).Name }\n"}, want: seen},
		{name: "one takes one whose place has a name", both: list("const last = 3\n\nfunc List(v any) string { return reflect.TypeOf(v).Method(last).Name }"), want: seen},
		{name: "one loops over them by their number, having asked whether there is any", both: list("func List(v any) {\n\tt := reflect.TypeOf(v)\n\tfor i := 0; i < t.NumMethod(); i++ {\n\t\tprintln(t.Method(i).Name)\n\t}\n\tif t.NumMethod() == 0 {\n\t\tprintln(route.Method(\"GET\"), route.Methods(\"GET\"))\n\t}\n}"), want: seen},
		{name: "one takes a type that embeds others from reflect by a dot import", both: map[string]string{"libs/u/list.go": "package u\n\nimport . \"reflect\"\n\nfunc List(f []StructField) Type { return StructOf(f) }\n"}, want: seen},
		{name: "one ranges over them in a file that reads the types of a source too", both: map[string]string{"libs/u/list.go": "package u\n\nimport \"go/types\"\n\nfunc List(v any) {\n\tif _, ok := v.(types.Type); ok {\n\t\treturn\n\t}\n\tfor range typeOf(v).Methods() {\n\t\tprintln()\n\t}\n}\n"}, want: seen},
		{name: "one ranges over those of a variable that has the name an import seems to have", both: map[string]string{"libs/u/list.go": "package u\n\nimport \"example.org/kind\"\n\nfunc List(v any) {\n\tfor range kind.Methods() {\n\t\tprintln(kinds.None)\n\t}\n}\n"}, want: seen},
		{name: "one ranges over them in a file without reflect", both: map[string]string{"libs/u/list.go": "package u\n\nfunc List(v any) {\n\tfor range typeOf(v).Methods() {\n\t\tprintln()\n\t}\n}\n"}, want: seen},
		{name: "one keeps them in a variable first", both: list("func List(v any) {\n\tall := reflect.TypeOf(v).Methods()\n\tfor m := range all {\n\t\tprintln(m.Name)\n\t}\n}"), want: seen},
		{name: "one keeps them in a variable of another file", both: list("func List(v any) { all = reflect.TypeOf(v).Methods() }"), want: seen},
		{name: "one keeps them in a field", both: list("func List(v any, to *struct{ all any }) { to.all = reflect.TypeOf(v).Methods() }"), want: seen},
		{name: "one keeps what takes them", both: list("func List(v any) {\n\tat := reflect.ValueOf(v).Method\n\tprintln(at(0))\n}"), want: seen},
		{name: "one keeps what takes them, of a variable that has the name of reflect", both: list("func List(reflect reflect.Value) {\n\tat := reflect.Method\n\tprintln(at(0))\n}"), want: seen},
		{name: "one hands on what ranges over them", both: list("func List(v reflect.Value, to func(any)) { to(v.Methods) }"), want: seen},
		{name: "one takes the first by what stands in parentheses", both: list("func List(v any) string { return (reflect.TypeOf(v).Method)(0).Name }"), want: seen},
		{name: "one asks whether there is what takes them", both: list("func List(v reflect.Value) bool { return nil != v.Method }"), want: seen},
		{name: "one takes the first by a method of reflect's type", both: list("func List(v any) string { return reflect.Type.Method(reflect.TypeOf(v), 0).Name }"), want: seen},
		{name: "one ranges over them by one", both: list("func List(v any) {\n\tfor m := range (reflect.Type).Methods(reflect.TypeOf(v)) {\n\t\tprintln(m.Name)\n\t}\n}"), want: seen},
		{name: "one takes them by one of a pointer", both: list("func List(v reflect.Value) any { return (*reflect.Value).Method(&v, 0) }"), want: seen},
		{name: "one does by another name of reflect", both: map[string]string{"libs/u/list.go": "package u\n\nimport of \"reflect\"\n\nfunc List(v any) any { return of.Value.Method(of.ValueOf(v), 0) }\n"}, want: seen},
		{name: "one does by a dot import", both: map[string]string{"libs/u/list.go": "package u\n\nimport . \"reflect\"\n\nfunc List(v any) any { return Value.Method(ValueOf(v), 0) }\n"}, want: seen},
		{name: "one names the type of a method", both: list("func List(m reflect.Method) string { return m.Name }"), want: compiled},
		{name: "one takes a method of two by a type of its own", both: list("type Type struct{ of reflect.Type }\n\nfunc (Type) Method(a, b int) {}\n\nfunc List(v Type, w box) { Type.Method(v, 1, 2); w.Type.Method(1, 2) }"), want: compiled},
		{name: "one compares a request's", both: list("func List(r *Request) bool { return r.Method == \"GET\" || reflect.TypeOf(r) == nil }"), want: compiled},
		{name: "one tells requests apart by it", both: list("func List(r *Request) any {\n\tswitch r.Method {\n\tcase \"GET\":\n\t\treturn nil\n\t}\n\treturn reflect.TypeOf(r)\n}"), want: compiled},
		{name: "one sets it", both: list("func List(r *Request) any {\n\tr.n, r.Method = 1, \"GET\"\n\treturn reflect.TypeOf(r)\n}"), want: compiled},
		{name: "one reads it in a file without reflect", both: map[string]string{"libs/u/list.go": "package u\n\nfunc List(r *Request) { println(r.Method) }\n"}, want: compiled},
		{name: "one reads it in a file that only speaks of reflect", both: map[string]string{"libs/u/list.go": "package u\n\n// List needs no reflect.\nfunc List(r *Request) { println(r.Method) }\n"}, want: compiled},
		{name: "one takes a method by a type of its package that has the name of one of reflect's", both: map[string]string{"libs/u/list.go": "package u\n\nfunc List(v Value) { Value.Method(v, 1, 2) }\n"}, want: compiled},
		{name: "one keeps a descriptor's in a variable", both: list("func List(d Descriptor) {\n\tall := d.Methods()\n\tfor i := range all.Len() {\n\t\tprintln(all.Get(i))\n\t}\n}"), want: compiled},
		{name: "one does both, by variables of one name", both: list("func List(v any, d Descriptor) {\n\tif all := d.Methods(); all.Len() == 0 {\n\t\treturn\n\t}\n\tall := reflect.TypeOf(v).Methods()\n\tfor m := range all {\n\t\tprintln(m.Name)\n\t}\n}"), want: seen},
		{name: "a file without reflect asks for methods", both: map[string]string{"libs/u/list.go": "package u\n\nfunc List(d Descriptor) { println(d.Methods()) }\n"}, want: seen},
		{name: "a route takes methods", both: list("func List(r Route) any { return reflect.TypeOf(r.Methods(\"GET\")) }"), want: compiled},
		{name: "a request has a method", both: list("func List(r Request) any { return reflect.TypeOf(r.Method(\"GET\")) }"), want: compiled},
		{name: "one is asked for its method, and one for that of two", both: list("func List(r Request, m Mock) any { return reflect.TypeOf(r.Method() == m.Method(1, 2)) }"), want: compiled},
		{name: "one hands on that of a request of net/http", both: listing("func List(r *http.Request, to func(any)) { to(reflect.TypeOf(r)); to(r.Method) }", `"net/http"`), want: compiled},
		{name: "one does of a request in a variable, by another name of net/http", both: listing("func List(to func(any)) {\n\tvar r web.Request\n\tto(reflect.TypeOf(r))\n\tto(r.Method)\n}", `web "net/http"`), want: compiled},
		{name: "one does of a request, and hands on what takes them", both: listing("func List(r *http.Request, v reflect.Value, to func(any)) { to(r.Method); to(v.Method) }", `"net/http"`), want: seen},
		{name: "one does of what another package calls a request", both: listing("func List(r *web.Request, to func(any)) { to(reflect.TypeOf(r)); to(r.Method) }", `web "example.org/web"`), want: seen},
		{name: "one does of a request of its own, which may be more", both: listing("type Request struct{ reflect.Value }\n\nfunc List(r *Request, to func(any)) { to(r.Method) }", `"net/http"`), want: seen},
		{name: "one does of another type of net/http", both: listing("func List(r *http.Client, to func(any)) { to(reflect.TypeOf(r)); to(r.Method) }", `"net/http"`), want: seen},
		{name: "one makes a request with it", both: listing("func List(r Call) any {\n\tr.On, _ = http.NewRequestWithContext(r.Context, r.Method, r.URL, nil)\n\treturn reflect.TypeOf(r)\n}", `"net/http"`), want: compiled},
		{name: "one makes a request of a test with it", both: listing("func List(r Call) any { return reflect.TypeOf(httptest.NewRequest(r.Method, r.URL, nil)) }", `"net/http/httptest"`), want: compiled},
		{name: "one gives what takes them to what another package calls so", both: listing("func List(v reflect.Value) { http.NewRequest(v.Method) }", `http "example.org/web"`), want: seen},
		{name: "one gives it to a method of a variable called so", both: listing("var _ http.Client\n\nfunc List(http client, v reflect.Value) { http.NewRequest(v.Method) }", `"net/http"`), want: seen},
		{name: "one selects something of it", both: list("func List(act Act) any { return reflect.TypeOf(act.Method.Name()) }"), want: compiled},
		{name: "one appends to it", both: list("func List(s *Service, m any) any {\n\ts.Method = append(s.Method, m)\n\treturn reflect.TypeOf(s)\n}"), want: compiled},
		{name: "one appends what takes them", both: list("func List(v reflect.Value, all []any) any { return append(all, v.Method) }"), want: seen},
		{name: "one writes a literal of a type of the name", both: listing("func List() any { return reflect.TypeOf(rpc.Method{Name: \"Place\"}) }", `"example.org/rpc"`), want: compiled},
		{name: "one calls a function of a package of the workspace", both: beside(listing("func List() any { return reflect.TypeOf(verbs.Methods()) }", `"example.com/repo/libs/verb"`), map[string]string{"libs/verb/verb.go": "package verbs\n\nfunc Methods() []string { return nil }\n"}), want: compiled},
		{name: "one hands one on", both: beside(listing("func List(to func(any)) { to(reflect.TypeOf(verbs.Methods)); to(verbs.Method) }", `"example.com/repo/libs/verb"`), map[string]string{"libs/verb/verb.go": "package verbs\n\nfunc Methods() []string { return nil }\n\nvar Method = 1\n"}), want: compiled},
		{name: "one calls one of a package outside that the file names", both: listing("func List() any { return reflect.TypeOf(verbs.Methods()) }", `verbs "example.org/verb"`), want: compiled},
		{name: "one ranges over those of a variable called so", both: listing("func List(v any) {\n\tprintln(verbs.All)\n\tverbs := reflect.TypeOf(v)\n\tfor m := range verbs.Methods() {\n\t\tprintln(m.Name)\n\t}\n}", `verbs "example.org/verb"`), want: seen},
		{name: "one does of a variable that has the name of a package's directory", both: beside(listing("func List(v any) {\n\tprintln(verbs.All)\n\tfor m := range verb.Methods() {\n\t\tprintln(m.Name)\n\t}\n}", `"example.com/repo/libs/verb"`), map[string]string{
			"libs/verb/verb.go": "package verbs\n\nconst All = 1\n", "libs/u/verb.go": "package u\n\nimport \"reflect\"\n\nvar verb reflect.Type\n",
		}), want: seen},
		{name: "one ranges over those that a package keeps", both: map[string]string{
			"libs/h/keep.go": "package h\n\nimport \"reflect\"\n\nvar Methods = reflect.TypeOf(1).Methods\n",
			"libs/u/list.go": "package u\n\nimport \"example.com/repo/libs/h\"\n\nfunc List(v any) {\n\tfor range h.Methods() {\n\t\tprintln()\n\t}\n}\n",
		}, want: every},
		{name: "a function that only a test that names nothing of the type executed lists them", both: list("func Count(v any) int { return reflect.TypeOf(v).NumMethod() }"), want: compiled},
		{name: "one that a test executes only in some runs does", both: list("func Count(v any) int { return reflect.TypeOf(v).NumMethod() }"), with: func(m *testimpact.Map) {
			m.Sometimes = []int{slices.Index(m.Funcs, "libs/u/list.go#Count")}
		}, want: seen},
		{name: "one does that another test was seen to execute, and the test one of its package that went", both: list("func Count(v any) int { return reflect.TypeOf(v).NumMethod() }"), with: func(m *testimpact.Map) {
			m.Tests[slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == "TestUse" })].Lost = []string{"libs/u"}
		}, want: seen},
		{name: "one does, and the test executed one of another package that went", both: list("func Count(v any) int { return reflect.TypeOf(v).NumMethod() }"), with: func(m *testimpact.Map) {
			m.Tests[slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == "TestUse" })].Lost = []string{"libs/w"}
		}, want: compiled},
		{name: "one that only the holder of its package executed does", both: list("func Never(v any) int { return reflect.TypeOf(v).NumMethod() }"), with: func(m *testimpact.Map) {
			m.Holders = []testimpact.Holder{{Version: testimpact.HolderVersion, Package: "libs/h"}, {Version: testimpact.HolderVersion, Package: "libs/u", Executed: []int{slices.Index(m.Funcs, "libs/u/list.go#Never")}}}
		}, want: seen},
		{name: "one does, and the holder of its package executed one that went", both: list("func Never(v any) int { return reflect.TypeOf(v).NumMethod() }"), with: func(m *testimpact.Map) {
			m.Holders = []testimpact.Holder{{Version: testimpact.HolderVersion, Package: "libs/h", Lost: []string{"libs/h"}}, {Version: testimpact.HolderVersion, Package: "libs/u", Lost: []string{"libs/u"}}}
		}, want: seen},
		{name: "one does beside another that no test executed", both: list("func Never(v any) int { return reflect.TypeOf(v).NumMethod() }\n\nfunc List(v any) int { return reflect.TypeOf(v).NumMethod() }"), want: seen},
		{name: "one does in a file after another whose function no test executed", both: beside(list("func Never(v any) int { return reflect.TypeOf(v).NumMethod() }"), map[string]string{
			"libs/u/u.go": "package u\n\nimport (\n\t\"reflect\"\n\n\t\"example.com/repo/libs/h\"\n)\n\nfunc Use() int { return reflect.TypeOf(h.NewHandler()).NumMethod() }\n\nfunc None() {}\n",
		}), want: seen},
		{name: "one that no test executed does", both: list("func Never(v any) int { return reflect.TypeOf(v).NumMethod() }"), want: compiled},
		{name: "one that a landing brought does", landed: list("func Fresh(v any) int { return reflect.TypeOf(v).NumMethod() }"), want: seen},
		{name: "one of a package that a landing linked does", both: map[string]string{"libs/x/x.go": "package x\n\nimport \"reflect\"\n\nfunc List(v any) int { return reflect.TypeOf(v).NumMethod() }\n"},
			landed: map[string]string{"libs/u/more.go": "package u\n\nimport _ \"example.com/repo/libs/x\"\n"}, want: every},
		{name: "a file that lists them does not parse", both: map[string]string{"libs/u/list.go": "package u\n\nfunc List(v any) { v.NumMethod(\n"}, want: seen},
		{name: "an init function does that another test alone was seen to execute", both: list("func init() { println(reflect.TypeOf(1).NumMethod()) }"),
			with: executed("TestNone", "libs/u/list.go#init"), want: seen},
		{name: "an init function does", both: list("func init() { println(reflect.TypeOf(1).NumMethod()) }"), want: seen},
		{name: "an initialiser does", both: list("var count = reflect.TypeOf(1).NumMethod()"), want: seen},
		{name: "one does beside a function that another test alone executed", both: list("var count = reflect.TypeOf(1).NumMethod()\n\nvar list = func() {}"),
			with: executed("TestNone", "libs/u/list.go#"+testimpact.VarsFunc), want: seen},
		{name: "a test that uses the type does", both: map[string]string{"libs/u/list_test.go": "package u\n\nimport \"reflect\"\n\nfunc TestUse(t *testing.T) { Use(); println(reflect.TypeOf(1).NumMethod()) }\n", "libs/u/u_test.go": "package u\n\nfunc TestNone(t *testing.T) { None() }\n"}, want: seen},
		{name: "a test that does not does", both: map[string]string{"libs/u/list_test.go": "package u\n\nimport \"reflect\"\n\nfunc TestNone(t *testing.T) { println(reflect.TypeOf(1).NumMethod()) }\n", "libs/u/u_test.go": "package u\n\nfunc TestUse(t *testing.T) { Use() }\n"}, want: compiled},
		{name: "a helper of the tests does", both: map[string]string{"libs/u/list_test.go": "package u\n\nimport \"reflect\"\n\nfunc count(v any) int { return reflect.TypeOf(v).NumMethod() }\n"}, want: seen},
		{name: "one of the tests of a package that others link does", both: map[string]string{"libs/h/list_test.go": "package h\n\nimport \"reflect\"\n\nfunc count(v any) int { return reflect.TypeOf(v).NumMethod() }\n"}, want: []string{"libs/h TestIdle", "libs/h TestNew", "libs/h TestServe"}},
		{name: "a package outside that a binary links does", with: func(m *testimpact.Map) { m.Methods.Listers = []string{"net/rpc"} }, want: seen},
		{name: "one that no binary links does", with: func(m *testimpact.Map) { m.Methods.Listers = []string{"example.org/lister"} }, want: compiled},
		{name: "the map does not say what a binary links", with: func(m *testimpact.Map) { delete(m.Linked, "libs/u") }, want: seen},
		{name: "a test does that made a value of the type before a landing took that from its binary", both: list("func List(v any) int { return reflect.TypeOf(v).NumMethod() }"),
			with: func(m *testimpact.Map) {
				m.SetLinked(map[string][]string{"libs/h": {at + "libs/h"}, "libs/u": {at + "libs/u"}, "libs/w": {at + "libs/w"}})
			}, want: seen},
		{name: "one does that ran code of a package between then", both: map[string]string{
			"libs/u/more.go": "package u\n\nimport (\n\t\"reflect\"\n\n\t\"example.com/repo/libs/h\"\n)\n\ntype Wrap struct{ *h.Handler }\n\nfunc Far(v any) int { return reflect.TypeOf(v).NumMethod() }\n\nfunc Own() { println(new(Wrap)) }\n",
		}, with: func(m *testimpact.Map) {
			executed("TestAlone", "libs/u/more.go#Far")(m)
			executed("TestAlone", "libs/u/more.go#Own")(m)
		}, want: []string{"libs/h TestIdle", "libs/w TestAlone"}},
		{name: "one does that ran code of a package then which uses a variable of the type", both: map[string]string{
			"libs/u/more.go": "package u\n\nimport \"example.com/repo/libs/h\"\n\nvar First = new(h.Handler)\n",
			"libs/x/x.go":    "package x\n\nimport (\n\t\"reflect\"\n\n\t\"example.com/repo/libs/u\"\n)\n\nfunc Far(v any) int { return reflect.TypeOf(v).NumMethod() }\n\nfunc Own() { println(u.First) }\n",
		}, with: func(m *testimpact.Map) {
			m.Packages["libs/x"] = testimpact.Package{Imports: []string{"libs/u"}}
			executed("TestAlone", "libs/x/x.go#Far")(m)
			executed("TestAlone", "libs/x/x.go#Own")(m)
		}, want: []string{"libs/h TestIdle", "libs/w TestAlone"}},

		// The tests that may render a template that names it.
		{name: "a template of a package names it", both: uses("const page = \"{{.HalfLife}}{{range .Items}}{{$.Page.Half}}{{end}}\""), want: seen},
		{name: "one names a method that another type of the file gains", both: map[string]string{
			"libs/h/zone.go": zone,
			"libs/u/list.go": "package u\n\nimport \"example.com/repo/libs/h\"\n\nconst page = \"{{.Quarter}}\"\n\nfunc List(z h.Zone) {}\n",
		}, method: half + quarter, want: []string{"libs/h TestIdle", "libs/u TestNone", "libs/u TestUse"}},
		{name: "one names it, declared as gofmt writes no method", both: uses("const page = \"{{.Half}}\""), method: "var _ int; " + half, want: seen},
		{name: "one names a longer name", both: uses("const page = \"{{.HalfLife}} {{.Half_}} {{.Half2}} Half\""), want: compiled},
		{name: "one of a package that a binary without the templates links names it too", both: map[string]string{"libs/h/page.go": "package h\n\nconst page = \"{{.Half}}\"\n"}, want: seen},
		{name: "one names it, between two that no binary with the templates holds", both: beside(uses("const page = \"{{.Half}}\""), map[string]string{"libs/h/page_test.go": "package h\n\nconst page = \"{{.Half}}\"\n", "libs/w/page.go": "package w\n\nconst page = \"{{.Half}}\"\n"}), want: seen},
		{name: "one of the tests names it, between two that no binary with the templates holds", both: map[string]string{"libs/h/page_test.go": "package h\n\nconst page = \"{{.Half}}\"\n", "libs/u/page_test.go": "package u\n\nconst page = \"{{.Half}}\"\n", "libs/w/page_test.go": "package w\n\nconst page = \"{{.Half}}\"\n"}, want: seen},
		{name: "one of the tests of another package names it", both: map[string]string{"libs/w/page_test.go": "package w\n\nconst page = \"{{.Half}}\"\n"}, want: compiled},
		{name: "one of the tests of a package that a binary with the templates links names it", both: map[string]string{"libs/h/page_test.go": "package h\n\nconst page = \"{{.Half}}\"\n"}, want: compiled},
		{name: "a file that a package embeds names it, which binaries with and without the templates link", both: map[string]string{"libs/h/page.tmpl": "<b>{{.Half}}</b>"}, with: func(m *testimpact.Map) {
			m.Packages["libs/h"] = testimpact.Package{Embeds: []string{"libs/h/page.tmpl"}}
		}, want: seen},
		{name: "a file that a package embeds names it", both: map[string]string{"libs/u/page.tmpl": "<b>{{.Half}}</b>"}, with: func(m *testimpact.Map) {
			m.Packages["libs/u"] = testimpact.Package{Imports: []string{"libs/h"}, Embeds: []string{"libs/u/page.tmpl"}}
		}, want: seen},
		{name: "files that three packages embed name it", both: map[string]string{"libs/h/page.tmpl": "{{.Half}}", "libs/u/page.tmpl": "{{.Half}}", "libs/w/page.tmpl": "{{.Half}}"}, with: func(m *testimpact.Map) {
			m.SetLinked(map[string][]string{"libs/h": {at + "libs/h", "text/template"}, "libs/u": {at + "libs/h", at + "libs/u", "text/template"}, "libs/w": {at + "libs/w", "text/template"}})
			for dir, pkg := range m.Packages {
				pkg.Embeds = []string{dir + "/page.tmpl"}
				m.Packages[dir] = pkg
			}
		}, want: every},
		{name: "a file that a test opened names it, after one that does not", both: map[string]string{"libs/u/testdata/a.tmpl": "{{.Whole}}", "libs/u/testdata/page.tmpl": "{{.Half}}"}, with: reads("TestUse", "libs/u/testdata/a.tmpl", "libs/u/testdata/page.tmpl"), want: seen},
		{name: "a file that one test opened names it, and more that another did", both: map[string]string{"libs/u/testdata/page.tmpl": "{{.Half}}", "libs/u/testdata/a.tmpl": "{{.Half}}", "libs/u/testdata/b.tmpl": "{{.Half}}", "libs/u/testdata/c.tmpl": "{{.Half}}"}, with: func(m *testimpact.Map) {
			reads("TestUse", "libs/u/testdata/page.tmpl")(m)
			m.Tests[slices.IndexFunc(m.Tests, func(t testimpact.Test) bool { return t.Name == "TestNone" })].Read = []string{"libs/u/testdata/a.tmpl", "libs/u/testdata/b.tmpl", "libs/u/testdata/c.tmpl"}
		}, want: seen},
		{name: "a file that a test opened names it and one that another file gives", both: map[string]string{"libs/h/zone.go": zone, "libs/u/testdata/page.tmpl": "{{.Half}} {{.Quarter}}"},
			changed: map[string]string{"libs/h/zone.go": zone + quarter}, with: reads("TestUse", "libs/u/testdata/page.tmpl"), want: seen},
		{name: "a file that a test opened names a method that another type of the file gains", both: map[string]string{
			"libs/h/zone.go": zone, "libs/u/list.go": "package u\n\nimport \"example.com/repo/libs/h\"\n\nfunc List(z h.Zone) {}\n", "libs/u/testdata/page.tmpl": "{{.Quarter}}",
		}, method: half + quarter, with: reads("TestUse", "libs/u/testdata/page.tmpl"), want: seen},
		{name: "a file that a test of no template opened names it", both: map[string]string{"libs/h/testdata/page.tmpl": "{{.Half}}"}, with: reads("TestNew", "libs/h/testdata/page.tmpl"), want: compiled},
		{name: "a file that a test of no template opened names it, and none that one of templates did", both: map[string]string{"libs/h/testdata/page.tmpl": "{{.Half}}", "libs/u/testdata/page.tmpl": "{{.Whole}}"}, with: func(m *testimpact.Map) {
			reads("TestNew", "libs/h/testdata/page.tmpl")(m)
			reads("TestUse", "libs/u/testdata/page.tmpl")(m)
		}, want: compiled},
		{name: "a directory that a test listed", both: map[string]string{"libs/u/testdata/": "page.Half"}, with: reads("TestUse", "libs/u/testdata/"), want: compiled},
		{name: "a Go file that a test opened selects it", both: uses(other + "func HalfOf(o other) int { return o.Half() }"), with: reads("TestUse", "libs/u/more.go"), want: compiled},
		{name: "a Go file of no package that a test opened names it", both: map[string]string{"libs/u/testdata/page.go": "package {{.Name}}\n\nconst half = {{.Half}}\n"}, with: reads("TestUse", "libs/u/testdata/page.go"), want: seen},
		{name: "one that a package embeds does", both: map[string]string{"libs/u/_page/main.go": "package {{.Name}}\n\nconst half = {{.Half}}\n"}, with: func(m *testimpact.Map) {
			m.Packages["libs/u"] = testimpact.Package{Imports: []string{"libs/h"}, Embeds: []string{"libs/u/_page/main.go"}}
		}, want: seen},
		{name: "a file that landed names it, after one that does not", landed: map[string]string{"libs/w/a.tmpl": "{{.Whole}}", "libs/w/page.tmpl": "{{.Half}}"}, want: seen},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := gainFixture()
			if c.with != nil {
				c.with(m)
			}
			cfg := fixtureConfig(t)
			if c.config != nil {
				c.config(cfg)
			}
			maps.Copy(tree, c.both)
			old := maps.Clone(tree)
			maps.Copy(old, c.old)
			var since, changes []testimpact.Change
			// next is a tree with files edited in it, each noted as from the
			// map's commit.
			next := func(tree, files map[string]string, noted *[]testimpact.Change) map[string]string {
				tree = maps.Clone(tree)
				for _, file := range slices.Sorted(maps.Keys(files)) {
					status, body := byte('M'), files[file]
					if _, had := old[file]; !had {
						status = 'A'
					}
					tree[file] = body
					if body == "" {
						status = 'D'
						delete(tree, file)
					}
					*noted = append(*noted, testimpact.Change{Path: file, Status: status})
				}
				return tree
			}
			base := next(old, c.landed, &since)
			updated := next(base, c.changed, &changes)
			method := c.method
			if method == "" {
				method = half
			}
			updated["libs/h/h.go"] += "\n" + method
			changes = append(changes, testimpact.Change{Path: "libs/h/h.go", Status: 'M'})
			in := testimpact.Input{Config: cfg, Map: m, Tests: tests, Proven: c.proven,
				Source: baseSource{source: source{old: old, updated: updated}, base: base}, Since: since, Changes: changes,
			}
			if c.moved != nil {
				in.BuildList = &testimpact.BuildList{Moved: c.moved}
			}
			plan := selectPlan(t, in)
			got := slices.Sorted(maps.Keys(pickedIDs(plan)))
			if plan.Mode == testimpact.ModeFull {
				got = []string{"every test"}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q; notes %q", got, c.want, plan.Notes)
			}
		})
	}
}

// keepingSource is a countedSource that keeps what it read, and counts how
// often it is told to forget a file, "drop <file>".
type keepingSource struct{ countedSource }

func (s keepingSource) Drop(file string) { s.asked["drop "+file]++ }

// A test may open every file of a repository. Whether what it opened is a
// template that names the method is read only of a test that the change
// reaches, and once for all the types that gain one; and the source need not
// keep it.
func TestWhatATestOpenedIsReadOnceAChangeReachesTheTest(t *testing.T) {
	t.Parallel()
	const page, every = "libs/u/testdata/page.tmpl", "libs/u/testdata/every.tmpl"
	both := []string{every, page}
	for _, c := range []struct {
		name string
		// half is what the type Handler gains, which TestUse uses, and zone
		// what Zone does, which both tests of libs/u use. TestUse opened the
		// page, and TestNone these files.
		half, zone  string
		none        []string
		page, every int
		want        []string
	}{
		{"one reaches one of the tests", "Half", "", both, 1, 0, []string{"libs/h TestIdle", "libs/u TestUse"}},
		{"another reaches both", "Half", "Whole", both, 1, 1, []string{"libs/h TestIdle", "libs/u TestNone", "libs/u TestUse"}},
		{"another reaches both, and none of the files names it", "Half", "Quarter", both, 1, 1, []string{"libs/h TestIdle", "libs/u TestUse"}},
		{"one reaches both, and what one of them opened names it", "", "Whole", []string{every}, 1, 1, []string{"libs/h TestIdle", "libs/u TestNone"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := gainFixture()
			for at := range m.Tests {
				switch m.Tests[at].Name {
				case "TestUse":
					m.Tests[at].Read = []string{page}
				case "TestNone":
					m.Tests[at].Read = c.none
				}
			}
			tree[page], tree[every] = "{{.Half}}", "{{.Half}} {{.Whole}}"
			tree["libs/h/zone.go"] = "package h\n\ntype Zone struct{}\n\nfunc (Zone) Serve() {}\n"
			tree["libs/u/list.go"] = "package u\n\nimport \"example.com/repo/libs/h\"\n\nfunc List(z h.Zone) {}\n"
			updated := maps.Clone(tree)
			var changes []testimpact.Change
			for _, gains := range [][3]string{{"libs/h/h.go", "*Handler", c.half}, {"libs/h/zone.go", "Zone", c.zone}} {
				if file, receiver, method := gains[0], gains[1], gains[2]; method != "" {
					updated[file] += "\nfunc (x " + receiver + ") " + method + "() int { return 1 }\n"
					changes = append(changes, testimpact.Change{Path: file, Status: 'M'})
				}
			}
			from := keepingSource{countedSource{source: source{old: tree, updated: updated}, asked: map[string]int{}}}
			// With levels, selectPlan selects once.
			plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Source: from, Changes: changes, Levels: widestByName})
			if got := slices.Sorted(maps.Keys(pickedIDs(plan))); !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q; notes %q", got, c.want, plan.Notes)
			}
			for _, what := range []string{"new ", "drop "} {
				if ofPage, ofEvery := from.asked[what+page], from.asked[what+every]; ofPage != c.page || ofEvery != c.every {
					t.Errorf("%s: asked %d and %d times of the files that the tests opened, want %d and %d", what, ofPage, ofEvery, c.page, c.every)
				}
			}
			if from.asked["drop libs/u/u.go"] > 0 {
				t.Error("a Go file is to be forgotten, for which other rules may ask")
			}
		})
	}
}

// A package that no test binary links reaches no test, whatever its types
// gain: no other file is read for it.
func TestNoOtherFileIsReadForAPackageThatNoBinaryLinks(t *testing.T) {
	t.Parallel()
	const file = "libs/lone/l.go"
	m, tests, tree := gainFixture()
	tree[file] = "package lone\n\ntype Lone struct{}\n\nfunc (Lone) Serve() {}\n"
	updated := maps.Clone(tree)
	updated[file] += "\nfunc (Lone) Half() {}\n"
	from := countedSource{source: source{old: tree, updated: updated}, asked: map[string]int{}}
	plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Source: from, Changes: []testimpact.Change{{Path: file, Status: 'M'}}})
	if len(plan.Picks) > 0 || !slices.Equal(plan.Unreached, []string{file}) {
		t.Errorf("picked %v, unreached %q; want none and %q", plan.Picks, plan.Unreached, file)
	}
	for what := range from.asked {
		if !strings.Contains(what, "libs/lone") {
			t.Errorf("%s was asked for", what)
		}
	}
}

// beside is a copy of files with more beside them.
func beside(files, more map[string]string) map[string]string {
	files = maps.Clone(files)
	maps.Copy(files, more)
	return files
}

// A package is compiled for a test of its own; where the module has none of
// it, or the change takes them away, for the cheapest whose binary links it.
// Another module leaves that to the package's own, unless the package has no
// test there either.
func TestAPackageThatGainsAMethodIsCompiledByOneTest(t *testing.T) {
	t.Parallel()
	linking := []string{"libs/u TestNone"}
	const (
		// A test of the package, one behind a tag that the build does not set,
		// and a test file without a test.
		tested = "package h\n\nimport \"testing\"\n\nfunc TestIdle(t *testing.T) { Idle() }\n"
		tagged = "//go:build slow\n\n" + tested
		helped = "package h\n\nfunc help() {}\n"
	)
	for _, c := range []struct {
		name, module string
		// recorded says that the map holds tests of the package, and file is
		// its test file.
		recorded bool
		file     string
		want     []string
	}{
		{"a package without tests, in its module", "libs", false, "", linking},
		{"a package whose tests the map does not hold, in its module", "libs", false, tested, linking},
		{"a package whose tests the change takes away", "libs", true, "", linking},
		{"a package without tests, in another module", "e2e", false, "", linking},
		{"a package with tests, in another module", "e2e", false, tested, nil},
		{"a package with a test file that holds no test, in another module", "e2e", false, helped, linking},
		{"a package whose tests no build of the gate holds, in another module", "e2e", false, tagged, linking},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, tree := gainFixture()
			m.Module = c.module
			if !c.recorded {
				m.Tests = slices.DeleteFunc(m.Tests, func(t testimpact.Test) bool { return t.Package == "libs/h" })
				delete(m.Linked, "libs/h")
			}
			delete(tests, "libs/h")
			// What a test file asks for no binary of this module holds.
			tree["libs/h/port_test.go"], tree["libs/h/h_test.go"] = "package h\n\ntype halver interface{ Half() int }\n", c.file
			if c.file == "" {
				delete(tree, "libs/h/h_test.go")
				delete(tree, "libs/h/port_test.go")
			}
			updated := maps.Clone(tree)
			updated["libs/h/h.go"] += "\nfunc (x *Handler) Half() int { return x.n / 2 }\n"
			plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests,
				Source: source{old: tree, updated: updated}, Changes: []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}},
			})
			if got := slices.Sorted(maps.Keys(pickedIDs(plan))); !slices.Equal(got, c.want) || (len(plan.Unreached) > 0) != (c.want == nil) {
				t.Errorf("picked %q, want %q; files that reach none %q", got, c.want, plan.Unreached)
			}
		})
	}
}

// What landed since the map's commit makes a record older than its code by
// the same rule: a method that a type gained there makes older only the
// records of the tests that may see it, and none for having compiled it.
// What was there before a landing is the map's commit. And a file that a
// landing and the change both touched is read as the base has it, or as the
// tree under test has it where the source reads no base.
func TestWhatWasThereBeforeAMethodCame(t *testing.T) {
	t.Parallel()
	const half = "\nfunc (x *Handler) Half() int { return x.n / 2 }\n"
	pick := func(t *testing.T, in testimpact.Input) []string {
		return slices.Sorted(maps.Keys(pickedIDs(selectPlan(t, in))))
	}
	t.Run("a landing gave the type the method", func(t *testing.T) {
		t.Parallel()
		m, tests, old := gainFixture()
		base := maps.Clone(old)
		base["libs/h/h.go"] += half
		base["libs/x/x.go"] = "package x\n\nfunc X() {}\n"
		updated := maps.Clone(base)
		updated["libs/x/x.go"] = "package x\n\nfunc X() { println() }\n"
		got := pick(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests,
			Source: baseSource{source: source{old: old, updated: updated}, base: base},
			Since:  []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}, {Path: "libs/x/x.go", Status: 'A'}}, Changes: []testimpact.Change{{Path: "libs/x/x.go", Status: 'A'}},
		})
		if len(got) > 0 {
			t.Errorf("picked %q, want none", got)
		}
	})
	t.Run("a landing gave the type the method, and a test may list its methods", func(t *testing.T) {
		t.Parallel()
		m, tests, old := gainFixture()
		old["libs/u/list.go"] = "package u\n\nimport \"reflect\"\n\nfunc List(v any) int { return reflect.TypeOf(v).NumMethod() }\n"
		base := maps.Clone(old)
		base["libs/h/h.go"] += half
		base["libs/x/x.go"] = "package x\n\nfunc X() {}\n"
		updated := maps.Clone(base)
		updated["libs/x/x.go"] = "package x\n\nfunc X() { println() }\n"
		got := pick(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests,
			Source: baseSource{source: source{old: old, updated: updated}, base: base},
			Since:  []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}, {Path: "libs/x/x.go", Status: 'A'}}, Changes: []testimpact.Change{{Path: "libs/x/x.go", Status: 'A'}},
		})
		if want := []string{"libs/u TestUse"}; !slices.Equal(got, want) {
			t.Errorf("picked %q, want %q", got, want)
		}
	})
	t.Run("a landing gave the type the method, and took away the file that asked for it", func(t *testing.T) {
		t.Parallel()
		m, tests, old := gainFixture()
		old["libs/w/port.go"] = "package w\n\ntype Halver interface{ Half() int }\n"
		base := maps.Clone(old)
		base["libs/h/h.go"] += half
		base["libs/x/x.go"] = "package x\n\nfunc X() {}\n"
		delete(base, "libs/w/port.go")
		updated := maps.Clone(base)
		updated["libs/x/x.go"] = "package x\n\nfunc X() { println() }\n"
		got := pick(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests,
			Source: baseSource{source: source{old: old, updated: updated}, base: base},
			Since:  []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}, {Path: "libs/w/port.go", Status: 'D'}, {Path: "libs/x/x.go", Status: 'A'}}, Changes: []testimpact.Change{{Path: "libs/x/x.go", Status: 'A'}},
		})
		if want := []string{"libs/h TestNew", "libs/h TestServe", "libs/u TestUse"}; !slices.Equal(got, want) {
			t.Errorf("picked %q, want %q", got, want)
		}
	})
	t.Run("a landing brought the type, and a test uses it since", func(t *testing.T) {
		t.Parallel()
		m, tests, old := gainFixture()
		base := maps.Clone(old)
		base["libs/h/zone.go"] = "package h\n\ntype Zone struct{}\n\nfunc (Zone) Serve() {}\n"
		base["libs/u/u.go"] = strings.Replace(old["libs/u/u.go"], "{ h.NewHandler() }", "{ h.NewHandler(); println(h.Zone{}) }", 1)
		for _, file := range []string{"libs/h/zone.go", "libs/h/more.go"} {
			updated := maps.Clone(base)
			updated[file] = cmp.Or(base[file], "package h\n") + "\nfunc (Zone) Quarter() {}\n"
			got := pick(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests,
				Source: baseSource{source: source{old: old, updated: updated}, base: base},
				Since:  []testimpact.Change{{Path: "libs/h/zone.go", Status: 'A'}, {Path: "libs/u/u.go", Status: 'M'}}, Changes: []testimpact.Change{{Path: file, Status: 'A'}},
			})
			if want := []string{"libs/u TestUse"}; !slices.Equal(got, want) {
				t.Errorf("picked %q for a method in %s, want %q", got, file, want)
			}
		}
	})
	t.Run("a landing changed the file of the type", func(t *testing.T) {
		t.Parallel()
		m, tests, old := gainFixture()
		base := maps.Clone(old)
		base["libs/h/h.go"] = strings.Replace(old["libs/h/h.go"], "return &Handler{}", "return &Handler{n: 1}", 1)
		updated := maps.Clone(base)
		updated["libs/h/h.go"] += half
		got := pick(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests,
			Source: baseSource{source: source{old: old, updated: updated}, base: base},
			Since:  []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}}, Changes: []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}},
		})
		// The landing made the records of all that call NewHandler older than
		// their code: they do not say whether that lists methods by now.
		if want := []string{"libs/h TestIdle", "libs/h TestNew", "libs/h TestServe", "libs/u TestUse"}; !slices.Equal(got, want) {
			t.Errorf("picked %q, want %q", got, want)
		}
	})
	t.Run("a landing had a test see the methods of a type", func(t *testing.T) {
		t.Parallel()
		for what, use := range map[string]string{
			"list them by a function that was there": "func Use() { Count(h.NewHandler()) }",
			"render a template that names one":       "func Use() { template.New(\"{{.Half}}\").Execute(nil, h.NewHandler()) }",
		} {
			m, tests, old := gainFixture()
			// No record of the test says that it lists methods, nor that its
			// binary links the templates, which another's does.
			for at, linked := range m.Linked {
				m.Linked[at] = slices.DeleteFunc(slices.Clone(linked), func(n int) bool { return at == "libs/u" && m.Paths[n] == "text/template" })
			}
			old["libs/u/list.go"] = "package u\n\nimport \"reflect\"\n\nfunc Count(v any) int { return reflect.TypeOf(v).NumMethod() }\n"
			base := maps.Clone(old)
			base["libs/u/u.go"] = strings.Replace(strings.Replace(old["libs/u/u.go"], "func Use() { h.NewHandler() }", use, 1), "import ", "import \"text/template\"\n\nimport ", 1)
			updated := maps.Clone(base)
			updated["libs/h/h.go"] += half
			got := pick(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests,
				Source: baseSource{source: source{old: old, updated: updated}, base: base},
				Since:  []testimpact.Change{{Path: "libs/u/u.go", Status: 'M'}}, Changes: []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}},
			})
			if want := []string{"libs/h TestIdle", "libs/u TestUse"}; !slices.Equal(got, want) {
				t.Errorf("%s: picked %q, want %q", what, got, want)
			}
		}
	})
	t.Run("a source that reads no base, which may lack the only method the type had", func(t *testing.T) {
		t.Parallel()
		m, tests, old := gainFixture()
		old["libs/h/h.go"] = strings.Replace(old["libs/h/h.go"], "Serve()", "serve()", 1)
		old["libs/h/more.go"] = "package h\n\nfunc (x *Handler) Serve() int { return x.serve() }\n"
		updated := maps.Clone(old)
		updated["libs/h/h.go"] += half
		got := pick(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Source: source{old: old, updated: updated},
			Since:   []testimpact.Change{{Path: "libs/h/more.go", Status: 'M'}},
			Changes: []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}, {Path: "libs/h/more.go", Status: 'M'}},
		})
		if want := []string{"libs/h TestNew", "libs/h TestServe", "libs/u TestUse"}; !slices.Equal(got, want) {
			t.Errorf("picked %q, want %q", got, want)
		}
	})
	t.Run("a source that reads no base", func(t *testing.T) {
		t.Parallel()
		const halver, rpc = "package w\n\ntype Halver interface{ Half() int }\n", "service X { rpc Half(A) returns (B); }\n"
		users, seen := []string{"libs/h TestNew", "libs/h TestServe", "libs/u TestUse"}, []string{"libs/h TestIdle", "libs/u TestUse"}
		for _, c := range []struct {
			file, old, updated string
			want               []string
		}{
			{"libs/w/port.go", "package w\n", halver, users}, {"libs/w/port.go", halver, "package w\n", users},
			{"proto/x.proto", "", rpc, users}, {"proto/x.proto", rpc, "", users},
			{"libs/page.tmpl", "Half", "{{.Half}}", seen}, {"libs/page.tmpl", "{{.Half}}", "Half", seen},
		} {
			m, tests, old := gainFixture()
			old[c.file] = c.old
			updated := maps.Clone(old)
			updated["libs/h/h.go"] += half
			updated[c.file] = c.updated
			got := pick(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Source: source{old: old, updated: updated},
				Since:   []testimpact.Change{{Path: c.file, Status: 'M'}},
				Changes: []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}, {Path: c.file, Status: 'M'}},
			})
			if !slices.Equal(got, c.want) {
				t.Errorf("picked %q, want %q, %s from %q to %q", got, c.want, c.file, c.old, c.updated)
			}
		}
	})
	t.Run("a landing gave the type the method, and the change links a package by its file", func(t *testing.T) {
		t.Parallel()
		// Whether the packages start in another order is read off all that the
		// importer's files differ in since the map's commit, once for the change
		// and for what landed. The method is no matter of the change there.
		m, tests, old := gainFixture()
		old["libs/x/x.go"] = "package x\n\nconst One = 1\n"
		base := maps.Clone(old)
		base["libs/h/h.go"] += half
		updated := maps.Clone(base)
		updated["libs/h/h.go"] = strings.NewReplacer("package h\n", "package h\n\nimport \"example.com/repo/libs/x\"\n", "func Idle() {}", "func Idle() { println(x.One) }").Replace(base["libs/h/h.go"])
		plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests,
			Source: baseSource{source: source{old: old, updated: updated}, base: base},
			Since:  []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}}, Changes: []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}},
		})
		if got := slices.Sorted(maps.Keys(pickedIDs(plan))); !slices.Contains(got, "libs/h TestIdle") {
			t.Errorf("picked %q, want the test of the function that changed among them", got)
		}
		for _, note := range plan.Notes {
			if strings.Contains(note, "gained the method") {
				t.Errorf("the plan says of what landed: %s", note)
			}
		}
	})
	t.Run("a file that no commit holds", func(t *testing.T) {
		t.Parallel()
		m, tests, old := gainFixture()
		updated := maps.Clone(old)
		updated["libs/h/h.go"] += half
		updated["libs/w/port.gen.go"] = "package w\n\ntype Halver interface{ Half() int }\n"
		got := pick(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests, Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}}})
		if want := []string{"libs/h TestNew", "libs/h TestServe", "libs/u TestUse"}; !slices.Equal(got, want) {
			t.Errorf("picked %q, want %q", got, want)
		}
	})
}

// The plan says, of each exported method a type gained, whether it is a
// change of the type and why. It says nothing where every method is one, for
// the map does not say what the code outside asks for, and nothing of a
// package that no binary links.
func TestThePlanSaysWhatAGainedMethodIs(t *testing.T) {
	t.Parallel()
	const (
		halver = "package w\n\ntype Halver interface{ Half() int }\n"
		none   = "no code that was there can ask for it by its name, so what names the type is picked for it only where a test may list the type's methods"
		asked  = ", which is a change of the type: libs/w/port.go asks for a method of that name, by an interface type or by reflection"
	)
	for _, c := range []struct {
		name string
		// port and landed are the text of a file of libs/w, which was there
		// and which came with a landing after the map's commit; at is the
		// file whose type gains the method, method its text where it is not
		// Half; and beside the text of another file that the change adds.
		port, landed, at, method, beside string
		with                             func(*testimpact.Map)
		want                             []string
	}{
		{name: "no change of the type", want: []string{"libs/h/h.go adds the method Handler.Half: " + none}},
		{name: "no change of the type, several methods", method: "\nfunc (x *Handler) Quarter() int { return x.n / 4 }\n\nfunc (x *Handler) Fifth() int { return x.n / 5 }\n\nfunc (x *Handler) Eighth() int { return x.n / 8 }\n\nfunc (x *Handler) Tenth() int { return x.n / 10 }\n", want: []string{
			"libs/h/h.go adds the method Handler.Eighth: " + none, "libs/h/h.go adds the method Handler.Fifth: " + none,
			"libs/h/h.go adds the method Handler.Quarter: " + none, "libs/h/h.go adds the method Handler.Tenth: " + none,
		}},
		{name: "no change of the type, beside an initialiser that names it", port: "package w\n\nimport (\n\t\"reflect\"\n\n\t\"example.com/repo/libs/h\"\n)\n\nvar name = reflect.TypeFor[h.Handler]().Name()\n\nvar count = reflect.TypeFor[int]().NumMethod()\n",
			with: func(m *testimpact.Map) {
				m.Packages["libs/w"] = testimpact.Package{Imports: []string{"libs/h"}}
				m.Linked["libs/w"] = m.Linked["libs/h"]
			}, want: []string{"libs/h/h.go adds the method Handler.Half: " + none}},
		{name: "a change of the type", port: halver, want: []string{"the type Handler of libs/h gained the method Half" + asked}},
		{name: "a change of the type, several methods", port: "package w\n\ntype Parts interface {\n\tHalf() int\n\tQuarter() int\n\tFifth() int\n\tEighth() int\n\tTenth() int\n}\n",
			method: "\nfunc (x *Handler) Quarter() int { return x.n / 4 }\n\nfunc (x *Handler) Fifth() int { return x.n / 5 }\n\nfunc (x *Handler) Eighth() int { return x.n / 8 }\n\nfunc (x *Handler) Tenth() int { return x.n / 10 }\n",
			want: []string{
				"the type Handler of libs/h gained the method Eighth" + asked, "the type Handler of libs/h gained the method Fifth" + asked,
				"the type Handler of libs/h gained the method Quarter" + asked, "the type Handler of libs/h gained the method Tenth" + asked,
			}},
		{name: "a type that came with its methods, which are in another file", method: "\nfunc (z Zone) Half() int { return 0 }\n\nfunc (z Zone) Quarter() int { return 0 }\n", beside: "package h\n\ntype Zone struct{}\n"},
		{name: "the code that was there cannot be told", landed: "package w\n\nimport (\n", want: []string{"the type Handler of libs/h gained the method Half, which is a change of the type: libs/w/port.go does not parse"}},
		{name: "a landing had more code generated", landed: "package w\n\n//go:generate mockgen\n", want: []string{"the type Handler of libs/h gained the method Half, which is a change of the type: libs/w/port.go changed since the map's commit: it holds another command that generates code"}},
		{name: "the change has", method: "\n//go:generate mockgen\n\nfunc (x *Handler) Half() int { return x.n / 2 }\n", want: []string{"the type Handler of libs/h gained the method Half, which is a change of the type: libs/h/h.go changed: it holds another command that generates code"}},
		{name: "the map does not say what the code outside asks for", with: func(m *testimpact.Map) { m.Methods = nil }},
		{name: "a package that no binary links", port: halver, at: "tools/x/h.go"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, old := gainFixture()
			if c.with != nil {
				c.with(m)
			}
			if c.port != "" {
				old["libs/w/port.go"] = c.port
			}
			at := "libs/h/h.go"
			if c.at != "" {
				at = c.at
				old[at] = old["libs/h/h.go"]
			}
			base := maps.Clone(old)
			var since []testimpact.Change
			if c.landed != "" {
				base["libs/w/port.go"] = c.landed
				since = []testimpact.Change{{Path: "libs/w/port.go", Status: 'A'}}
			}
			method := c.method
			if method == "" {
				method = "\nfunc (x *Handler) Half() int { return x.n / 2 }\n"
			}
			updated := maps.Clone(base)
			updated[at] += method
			changes := []testimpact.Change{{Path: at, Status: 'M'}}
			if c.beside != "" {
				updated["libs/h/more.go"] = c.beside
				changes = append(changes, testimpact.Change{Path: "libs/h/more.go", Status: 'A'})
			}
			plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests,
				Source: baseSource{source: source{old: old, updated: updated}, base: base}, Since: since, Changes: changes,
			})
			if !slices.Equal(plan.Notes, c.want) {
				t.Errorf("notes %q, want %q", plan.Notes, c.want)
			}
		})
	}
}

// A file whose new methods reach no test is said to reach none, though a
// package with tests names the type in its test files: none of them lists
// methods. One of several that reaches a test is enough.
func TestAGainedMethodMayReachNoTest(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, page string
		// limit is what the change makes of a constant that no code reads.
		limit                 string
		picked, wantUnreached []string
	}{
		{name: "none of them", wantUnreached: []string{"libs/h/h.go"}},
		{name: "one that a template names", page: "package u\n\nconst page = \"{{.Half}}\"\n", picked: []string{"libs/u TestNone", "libs/u TestUse"}},
		{name: "one that a template names, beside a constant that reaches no test", page: "package u\n\nconst page = \"{{.Half}}\"\n", limit: "2", picked: []string{"libs/u TestNone", "libs/u TestUse"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, tests, old := gainFixture()
			m.Module = "e2e"
			m.Tests = slices.DeleteFunc(m.Tests, func(t testimpact.Test) bool { return t.Package == "libs/h" })
			delete(tests, "libs/h")
			// The binary of libs/w links the type, and lists methods as it
			// starts.
			const at = testimpact.FixturePrefix
			m.SetLinked(map[string][]string{"libs/u": {at + "libs/h", at + "libs/u", "text/template"}, "libs/w": {at + "libs/h", at + "libs/u", at + "libs/w"}})
			old["libs/w/w.go"] = "package w\n\nimport \"reflect\"\n\nvar count = reflect.TypeOf(1).NumMethod()\n\nfunc Alone() {}\n"
			old["libs/u/help_test.go"] = "package u\n\nimport \"example.com/repo/libs/h\"\n\nfunc help() *h.Handler { return nil }\n"
			if c.page != "" {
				old["libs/u/page.go"] = c.page
			}
			old["libs/h/h.go"] += "\nconst limit = 1\n"
			updated := maps.Clone(old)
			if c.limit != "" {
				updated["libs/h/h.go"] = strings.Replace(old["libs/h/h.go"], "limit = 1", "limit = "+c.limit, 1)
			}
			updated["libs/h/h.go"] += "\nfunc (x *Handler) Half() int { return x.n / 2 }\n\nfunc (x *Handler) Quarter() int { return x.n / 4 }\n"
			plan := selectPlan(t, testimpact.Input{Config: fixtureConfig(t), Map: m, Tests: tests,
				Source: source{old: old, updated: updated}, Changes: []testimpact.Change{{Path: "libs/h/h.go", Status: 'M'}},
			})
			if got := slices.Sorted(maps.Keys(pickedIDs(plan))); !slices.Equal(got, c.picked) || !slices.Equal(plan.Unreached, c.wantUnreached) {
				t.Errorf("picked %q, unreached %q; want %q and %q", got, plan.Unreached, c.picked, c.wantUnreached)
			}
		})
	}
}

// What the code outside the repository asks of methods, as the recording
// reads it: the exported names of its interface types, of its lookups by
// reflection and of the texts of its templates, and which of its packages
// list the methods of a type. The packages by which other code does either
// are none that do it. Of code that may know a type of the repository, every
// name it selects counts, and the types it shares their members with.
func TestMethodsAreReadFromTheCodeOutside(t *testing.T) {
	t.Parallel()
	const (
		lists  = "package x\n\nimport \"reflect\"\n\nfunc List(v any) int { return reflect.TypeOf(v).NumMethod() }\n"
		ranges = "package x\n\nfunc F(v any) {\n\tfor range typeOf(v).Methods() {\n\t}\n}\n"
		knows  = "package x\n\ntype T struct {\n\t*h.Handler\n\tPort\n\tBox[int]\n\th.Kind[int]\n\t*h.Pair[int, string]\n\tn Named\n}\n\ntype Again = (h.Other)\n\ntype Pointer = *h.Kept\n\ntype Table = map[string]int\n\ntype Own h.Defined\n\nfunc F(t T) { t.Render(); t.hidden() }\n"
	)
	cases := []struct {
		name, path      string
		files, embedded []string
		knows           bool
		want            testimpact.Methods
	}{
		{name: "interface types, of a declaration and in place", path: "example.org/x",
			files: []string{"package x\n\ntype T interface {\n\tinner\n\tB()\n}\n\ntype inner interface{ A(); hidden() }\n", "package x\n\nfunc F(v any) { _, _ = v.(interface{ C() }) }\n"},
			want:  testimpact.Methods{Names: []string{"A", "B", "C"}}},
		{name: "a lookup by a literal", path: "example.org/x", files: []string{"package x\n\nfunc F(v V) { v.MethodByName(\"Data\") }\n"}, want: testimpact.Methods{Names: []string{"Data"}}},
		{name: "the text of a template", path: "example.org/x", files: []string{"package x\n\nconst page = `Dear {{.Title}} {{$x.Body.Text | printf \"%q\"}} {{.note}}`\n\nconst said = \"sent\"\n"}, want: testimpact.Methods{Names: []string{"Body", "Text", "Title"}}},
		{name: "a message", path: "example.org/x", files: []string{"package x\n\nconst said = \"x.Open: x.Close was called\"\n"}},
		{name: "a template with signs of its own", path: "example.org/x", files: []string{"package x\n\nvar t = template.New(\"\").Delims(\"<<\", \">>\")\n", "package x\n\nconst page = \"<<.Title>>\"\n"}, embedded: []string{"<<.note>>", "<<.Body>>"}, want: testimpact.Methods{Names: []string{"Body", "Title"}}},
		{name: "a file it embeds that is no template", path: "example.org/x", embedded: []string{"See x.Open."}},
		{name: "a package that lists methods", path: "example.org/x", files: []string{lists}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one that ranges over them without the import of reflect", path: "example.org/x", files: []string{ranges}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one that ranges over what a handler of its own has", path: "example.org/x", files: []string{ranges, "package x\n\ntype handler struct{}\n\nfunc (handler) Methods() map[string]bool { return nil }\n"}},
		{name: "one that does by an interface type of its own", path: "example.org/x", files: []string{"package x\n\ntype handler interface{ Methods() map[string]bool }\n", ranges}, want: testimpact.Methods{Names: []string{"Methods"}}},
		{name: "one that does and imports reflect", path: "example.org/x", files: []string{ranges, "package x\n\nimport _ \"reflect\"\n\ntype handler struct{}\n\nfunc (handler) Methods() map[string]bool { return nil }\n"}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one that a generator wrote", path: "example.org/x", files: []string{ranges}, knows: true, want: testimpact.Methods{Names: []string{"Methods"}, Listers: []string{"example.org/x"}}},
		{name: "one that has another method of its own", path: "example.org/x", files: []string{ranges, "package x\n\ntype handler struct{}\n\nfunc (handler) Method() string { return \"\" }\n"}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one that has one of two, and takes the other's", path: "example.org/x", files: []string{ranges + "\ntype handler struct{}\n\nfunc (handler) Methods() map[string]bool { return typeOf(1).Method(0) }\n"}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one that reads the types of a source", path: "example.org/x", files: []string{"package x\n\nimport \"go/types\"\n\nfunc F(t *types.Named) {\n\tfor range t.Methods() {\n\t\tprintln(t.Method(0))\n\t}\n}\n"}},
		{name: "one that does, with reflect", path: "example.org/x", files: []string{"package x\n\nimport (\n\t\"go/types\"\n\t\"reflect\"\n)\n\nfunc F(t *types.Named) {\n\tfor range reflect.TypeOf(t).Methods() {\n\t}\n}\n"}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one that loops over a descriptor's by their number", path: "example.org/x", files: []string{"package x\n\nfunc F(d Descriptor) {\n\tfor i, all := 0, d.Methods(); i < all.Len(); i++ {\n\t\tprintln(all.Get(i))\n\t}\n}\n"}},
		{name: "one that selects something of a descriptor's at once", path: "example.org/x", files: []string{"package x\n\nfunc F(d Descriptor) any { return d.Methods().Get(0) }\n"}},
		{name: "one that names methods by texts", path: "example.org/x", files: []string{"package x\n\nconst get, put = \"GET\", \"PUT\"\n\nvar verb string\n\nfunc F(r Route, of string, v any) {\n\tr.Method(get).Method(verb).Method(of).Method(\"POST\").Method(string(v))\n}\n"}},
		{name: "one that takes one by a number that has a name", path: "example.org/x", files: []string{"package x\n\nconst name, at = \"GET\", 1\n\nfunc F(v any) any { return typeOf(v).Method(at) }\n"}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one that takes one by a variable", path: "example.org/x", files: []string{"package x\n\nfunc F(v any) any {\n\tvar at int\n\treturn typeOf(v).Method(at)\n}\n"}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one that takes one by a parameter", path: "example.org/x", files: []string{"package x\n\nfunc F(v any, at int) any { return typeOf(v).Method(at) }\n"}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one that calls functions of a package", path: "example.org/x", files: []string{"package x\n\nimport (\n\t\"example.org/trace/v2\"\n\tother \"example.org/route\"\n)\n\nfunc F(v any) { println(trace.Method(v), other.Methods()) }\n"}},
		{name: "one whose variable has the name of a package", path: "example.org/x", files: []string{"package x\n\nimport \"example.org/trace\"\n\nvar _ = trace.On\n\nfunc F(v any) {\n\ttrace := typeOf(v)\n\tprintln(trace.Method(0))\n}\n"}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one whose variable another file declares", path: "example.org/x", files: []string{"package x\n\nimport \"example.org/trace\"\n\nvar _ = trace.On\n\nfunc F() any { return typ.Method(0) }\n", "package x\n\nvar typ = typeOf(1)\n"}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one that names reflect's by its type", path: "example.org/x", files: []string{"package x\n\nimport \"reflect\"\n\nfunc F(v any) any { return reflect.Value.Method(reflect.ValueOf(v), 0) }\n"}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one that keeps reflect's, by its type", path: "example.org/x", files: []string{"package x\n\nimport \"reflect\"\n\nvar at = reflect.Value.Method\n"}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "one that takes the method of a request, which is a field", path: "example.org/x", files: []string{"package x\n\nimport \"reflect\"\n\nfunc F(r Request, v any) { println(reflect.TypeOf(v).Name(), r.Method, r.Methods) }\n"}},
		{name: "one that no compiler takes", path: "example.org/x", files: []string{"package x\n\nfunc F(d Descriptor) {\n\ta := 1, d.Methods()\n\td.MethodByName()\n}\n"}, want: testimpact.Methods{Listers: []string{"example.org/x"}}},
		{name: "reflect", path: "reflect", files: []string{lists}},
		{name: "what every binary stands on", path: "internal/reflectlite", files: []string{lists}},
		{name: "the templates", path: "text/template", files: []string{lists}},
		{name: "a printer of descriptors", path: "google.golang.org/protobuf/internal/descfmt", files: []string{lists}},
		{name: "code that knows no type of the repository", path: "example.org/x", files: []string{knows}},
		{name: "code that may know one", path: "example.org/x", files: []string{knows}, knows: true,
			want: testimpact.Methods{Names: []string{"Defined", "Handler", "Kept", "Kind", "Other", "Pair", "Render"}, Shares: []string{"Box", "Handler", "Kind", "Other", "Pair", "Port"}}},
		{name: "code that gives methods to a type of another file", path: "example.org/x", files: []string{"package x\n\nfunc (*Kept) Open() {}\n\nfunc (Own) Close() {}\n\nfunc (Kept) hidden() {}\n\nfunc (Port) Close() {}\n", "package x\n\ntype Own struct{}\n\nfunc (*Kept) Shut() {}\n"}, knows: true, want: testimpact.Methods{Declares: []string{"Kept.Open", "Kept.Shut", "Port.Close"}}},
		{name: "code that does and knows no type of the repository", path: "example.org/x", files: []string{"package x\n\nfunc (*Kept) Open() {}\n"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var files, embedded [][]byte
			for _, src := range c.files {
				files = append(files, []byte(src))
			}
			for _, text := range c.embedded {
				embedded = append(embedded, []byte(text))
			}
			var r testimpact.MethodReader
			if err := r.Add(c.path, files, embedded, c.knows); err != nil {
				t.Fatalf("read %s: %v", c.path, err)
			}
			c.want.Version = testimpact.MethodsVersion
			if got := r.Methods(); !sameMethods(got, &c.want) {
				t.Errorf("read %+v, want %+v", *got, c.want)
			}
		})
	}
	var r testimpact.MethodReader
	if err := r.Add("example.org/x", nil, [][]byte{[]byte("{{.Page}}")}, false); err != nil || !slices.Equal(r.Methods().Names, []string{"Page"}) {
		t.Errorf("a package that only embeds a text names %q (%v), want Page", r.Methods().Names, err)
	}
	if err := r.Add("example.org/x", [][]byte{[]byte("package x\n\nfunc (\n")}, nil, false); err == nil || !strings.Contains(err.Error(), "example.org/x") {
		t.Errorf("a file that does not parse: %v, want an error that names its package", err)
	}
}

// What nearly every test binary links lists no methods. A package of it that
// were taken for one that does would make each test one that may see every
// method, and the rule would save nothing.
func TestWhatEveryBinaryLinksListsNoMethods(t *testing.T) {
	t.Parallel()
	var r testimpact.MethodReader
	read := map[string]bool{"C": true, "unsafe": true}
	for queue := []string{"testing", "encoding/json", "net/http/httptest", "text/template"}; len(queue) > 0; queue = queue[1:] {
		importPath := queue[0]
		if host, _, _ := strings.Cut(importPath, "/"); strings.Contains(host, ".") {
			importPath = "vendor/" + importPath
		}
		if read[importPath] {
			continue
		}
		read[importPath] = true
		pkg, err := build.Import(importPath, filepath.Join(build.Default.GOROOT, "src"), 0)
		if err != nil {
			t.Fatalf("the package %s of Go's library: %v", importPath, err)
		}
		queue = append(queue, pkg.Imports...)
		var files [][]byte
		for _, name := range pkg.GoFiles {
			src, err := os.ReadFile(filepath.Join(pkg.Dir, name))
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			files = append(files, src)
		}
		if err := r.Add(importPath, files, nil, false); err != nil {
			t.Fatalf("read %s: %v", importPath, err)
		}
	}
	got := r.Methods()
	if len(got.Listers) > 0 {
		t.Errorf("%q list methods, want none of the %d packages", got.Listers, len(read)-2)
	}
	for _, name := range []string{"Is", "MarshalJSON", "ServeHTTP", "String", "Unwrap"} {
		if !slices.Contains(got.Names, name) {
			t.Errorf("none asks for %s", name)
		}
	}
}

// sameMethods reports whether two maps say the same of the code outside.
func sameMethods(a, b *testimpact.Methods) bool {
	return a.Version == b.Version && slices.Equal(a.Names, b.Names) && slices.Equal(a.Listers, b.Listers) && slices.Equal(a.Shares, b.Shares) && slices.Equal(a.Declares, b.Declares)
}

// The map of a recording holds what the code outside asks for in every
// shard, and nothing where a shard could not read it, or was read by another
// version of the reader. A shard that recorded no test, as one that only runs
// its part of the rest of a plan, read nothing, and the others of its pass say
// it. The map of a landing holds the recording's; where nothing was recorded,
// that of the map before, and both where the recording is without the pass of
// a variant that the map before holds.
func TestMergeAndCarryKeepWhatTheCodeOutsideAsksFor(t *testing.T) {
	t.Parallel()
	packages := map[string]testimpact.Package{"libs/h": {}}
	shard := func(packages map[string]testimpact.Package, methods *testimpact.Methods) *testimpact.Map {
		m := testimpact.Build("c1", "libs", nil, nil, packages)
		m.Methods = methods
		return m
	}
	a := &testimpact.Methods{Version: testimpact.MethodsVersion, Names: []string{"A", "C"}, Listers: []string{"net/rpc"}, Shares: []string{"Handler"}, Declares: []string{"Handler.Open"}}
	b := &testimpact.Methods{Version: testimpact.MethodsVersion, Names: []string{"B", "C"}, Listers: []string{"example.org/x"}, Shares: []string{"Port"}, Declares: []string{"Port.Open"}}
	older := &testimpact.Methods{Version: testimpact.MethodsVersion - 1, Names: []string{"A"}}
	merged, err := testimpact.Merge([]*testimpact.Map{shard(packages, a), shard(packages, b)})
	if err != nil {
		t.Fatalf("merge: %v", err)
	}
	both := testimpact.Methods{Version: testimpact.MethodsVersion, Names: []string{"A", "B", "C"}, Listers: []string{"example.org/x", "net/rpc"}, Shares: []string{"Handler", "Port"}, Declares: []string{"Handler.Open", "Port.Open"}}
	if got := merged.Methods; got == nil || !sameMethods(got, &both) {
		t.Errorf("two shards make %+v, want what both hold", got)
	}
	for said, methods := range map[string]*testimpact.Methods{"could not say": nil, "an older reader read": older} {
		if merged, err = testimpact.Merge([]*testimpact.Map{shard(packages, a), shard(packages, methods)}); err != nil || merged.Methods != nil {
			t.Errorf("a shard that %s makes %+v (%v), want none", said, merged.Methods, err)
		}
	}
	same := func(got, want *testimpact.Methods) bool {
		return got == nil && want == nil || got != nil && want != nil && sameMethods(got, want)
	}
	proxy := func(m *testimpact.Map) *testimpact.Map {
		m.Variant = "proxy"
		return m
	}
	for _, c := range []struct {
		name   string
		shards []*testimpact.Map
		want   *testimpact.Methods
	}{
		{"one that recorded nothing, before one that read it", []*testimpact.Map{shard(nil, nil), shard(packages, a)}, a},
		{"one that recorded nothing, between two", []*testimpact.Map{shard(packages, a), shard(nil, nil), shard(packages, b)}, &both},
		{"none that recorded anything", []*testimpact.Map{shard(nil, nil), shard(nil, nil)}, nil},
		{"none of a variant's pass that did", []*testimpact.Map{shard(packages, a), proxy(shard(nil, nil))}, nil},
		{"one of a variant's pass that did", []*testimpact.Map{shard(packages, a), proxy(shard(packages, b)), proxy(shard(nil, nil))}, &both},
	} {
		if merged, err = testimpact.Merge(c.shards); err != nil || !same(merged.Methods, c.want) {
			t.Errorf("%s: the shards make %+v (%v), want %+v", c.name, merged.Methods, err, c.want)
		}
	}
	passes := func(m *testimpact.Map, variants ...string) *testimpact.Map {
		m.Variants = variants
		return m
	}
	for _, c := range []struct {
		name            string
		previous, fresh *testimpact.Map
		all             bool
		want            *testimpact.Methods
	}{
		{name: "a recording that read it", previous: shard(packages, a), fresh: shard(packages, b), want: b},
		{name: "a recording that could not", previous: shard(packages, a), fresh: shard(packages, nil)},
		{name: "a recording of nothing", previous: shard(packages, a), fresh: shard(nil, nil), want: a},
		{name: "a recording of nothing, after a map of an older reader", previous: shard(packages, older), fresh: shard(nil, nil)},
		{name: "one of the plain pass alone, after a map of two", previous: passes(shard(packages, a), "proxy"), fresh: shard(packages, b)},
		{name: "one of the plain pass alone, of every test", previous: passes(shard(packages, a), "proxy"), fresh: shard(packages, b), all: true},
		{name: "one of another variant's pass, after a map of three", previous: passes(shard(packages, a), "bare", "proxy"), fresh: passes(shard(packages, b), "bare")},
		{name: "one of both passes", previous: passes(shard(packages, a), "proxy"), fresh: passes(shard(packages, b), "bare", "proxy"), want: b},
		{name: "one of the plain pass, after a map without the variant's", previous: shard(packages, a), fresh: shard(packages, b), want: b},
		{name: "one without the pass of a variant that the config has no more", previous: passes(shard(packages, a), "went"), fresh: shard(packages, b), want: b},
	} {
		cfg := fixtureConfig(t)
		cfg.Variants = []testimpact.Variant{{Name: "bare"}, {Name: "proxy"}}
		carried, err := testimpact.Carry(cfg, c.previous, c.fresh, c.all, nil, func(string) bool { return false }, nil)
		if err != nil {
			t.Fatalf("%s: carry: %v", c.name, err)
		}
		if !same(carried.Methods, c.want) {
			t.Errorf("%s: carried %+v, want %+v", c.name, carried.Methods, c.want)
		}
	}
}

// A landing of which nothing was recorded had nobody read the code outside
// the repository again. What the map before says of it holds, with the names
// in the sources of generated code that the landing changed, unless it may
// have brought code of which the map knows nothing.
func TestMethodsAfterALandingThatNobodyRecorded(t *testing.T) {
	t.Parallel()
	const at = "example.com/repo/"
	for _, c := range []struct {
		name         string
		file         string
		old, updated string
		want         []string
	}{
		{name: "a document", file: "docs/notes.md", updated: "Half", want: []string{"Close"}},
		{name: "a proto file", file: "proto/x.proto", old: "rpc Whole();", updated: "rpc Half();", want: []string{"Close", "Half", "Whole", "rpc"}},
		{name: "typed queries", file: "libs/u/queries/x.sql", old: "-- name: Whole", want: []string{"Close", "Whole", "name"}},
		{name: "a generator's config", file: "db/sqlc/x.yaml", updated: "version: \"2\""},
		{name: "a config of sqlc", file: "libs/u/sqlc.yaml", updated: "version: \"2\""},
		{name: "a generator", file: "tools/protolint/main.go", updated: "package main\n"},
		{name: "a module's versions, a generator's among them", file: "libs/go.mod", updated: "module example.com/repo/libs\n"},
		{name: "a command that generates code, beside another", file: "libs/u/u.go", old: "package u\n\n//go:generate stringer\n", updated: "package u\n\n//go:generate mockgen\n//go:generate stringer\n"},
		{name: "a package that the repository keeps", file: "vendor/net/rpc/server.go", updated: "package rpc\n"},
		{name: "a package that imports one the map knows", file: "libs/u/u.go", updated: "package u\n\nimport (\n\t\"C\"\n\t\"errors\"\n\t\"" + at + "libs/h\"\n)\n", want: []string{"Close"}},
		{name: "a package that imports one of the workspace the map does not know", file: "libs/u/u.go", updated: "package u\n\nimport \"" + at + "libs/x\"\n"},
		{name: "a package that imports one outside it that no binary links", file: "libs/u/u.go", updated: "package u\n\nimport \"example.org/new\"\n"},
		{name: "a package the map does not know imports such a one", file: "tools/x/x.go", updated: "package x\n\nimport \"example.org/new\"\n", want: []string{"Close"}},
		{name: "a file of a known package that is no Go file", file: "libs/u/u.txt", updated: "package u\n\nimport \"example.org/new\"\n", want: []string{"Close"}},
		{name: "a Go file that went, which a generator may write now", file: "libs/u/u.go", old: "package u\n\ntype T interface{ Half() }\n", want: []string{"Close", "Half", "T", "interface", "package", "type", "u"}},
		{name: "one of a package the map does not know went", file: "tools/x/x.go", old: "package x\n\ntype T interface{ Half() }\n", want: []string{"Close"}},
		{name: "a Go file that does not parse", file: "libs/u/u.go", updated: "package u\n\nimport (\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m, _, _ := gainFixture()
			m.Methods = &testimpact.Methods{Version: testimpact.MethodsVersion, Names: []string{"Close"}, Listers: []string{"net/rpc"}, Shares: []string{"Handler"}}
			cfg := exampleConfig(t)
			cfg.ModulePrefix = at
			// The landing changed another file too, which says nothing.
			const before = "libs/h/h.go"
			tree := func(text string) map[string]string {
				if text == "" {
					return map[string]string{before: "package h\n"}
				}
				return map[string]string{before: "package h\n", c.file: text}
			}
			got := m.MethodsAfter(cfg, []testimpact.Change{{Path: before, Status: 'M'}, {Path: c.file, Status: 'M'}}, source{old: tree(c.old), updated: tree(c.updated)})
			switch {
			case c.want == nil && got != nil:
				t.Errorf("the map says %+v, want that it does not know", *got)
			case c.want != nil && (got == nil || !slices.Equal(got.Names, c.want) || !slices.Equal(got.Listers, m.Methods.Listers) || !slices.Equal(got.Shares, m.Methods.Shares)):
				t.Errorf("the map says %+v, want the methods %q beside what it said", got, c.want)
			}
		})
	}
	m, _, _ := gainFixture()
	for _, methods := range []*testimpact.Methods{nil, {Version: testimpact.MethodsVersion - 1}} {
		m.Methods = methods
		if got := m.MethodsAfter(fixtureConfig(t), nil, source{}); got != nil {
			t.Errorf("a map that said %+v says %+v now, want nothing", methods, *got)
		}
	}
}

// What decides which code a generator writes: the sources that name it, and
// the generators' own configs and code, which do not.
func TestWhatCodeIsGeneratedFrom(t *testing.T) {
	t.Parallel()
	cfg := fixtureConfig(t)
	cfg.Generated.From = []string{"tools/gen/"}
	cfg.Generated.Sqlc = &testimpact.Sqlc{ConfigFiles: []string{"**/sqlc.yaml"}, Configs: "db/sqlc", ConfigOut: "libs/{name}/gen"}
	for file, want := range map[string][2]bool{
		"proto/x.proto": {true, true}, "tools/gen/x.proto": {true, true}, "libs/u/queries/x.sql": {true, true},
		"tools/gen/main.go": {true, false}, "libs/u/sqlc.yaml": {true, false}, "db/sqlc/orders.yaml": {true, false},
		"libs/u/u.go": {}, "libs/u/config.yaml": {}, "docs/notes.md": {},
	} {
		if source, named := cfg.CodeSource(file); source != want[0] || named != want[1] {
			t.Errorf("%s: a source %t, naming what is generated %t; want %v", file, source, named, want)
		}
	}
}
