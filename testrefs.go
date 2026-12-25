// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// The tests a test file's declarations reach. A recording cannot say which
// test executed a helper of a test file: coverage counts no code of a test
// file. So a test file whose change lies outside its test functions reached
// every test of its package, and a helper added for one test ran them all.
//
// Where the package's test files show it, such a change now reaches only
// the tests that name a changed declaration, directly or through the other
// declarations of the package's test files: a test that calls helper h, h
// calling the changed g, is reached. A changed declaration is one of the
// changed file's functions, methods, types, variables and constants whose
// text (its tokens, comments left out) differs between the trees, or that
// came or went. The search goes by name, over the test files of both the
// package and its external test package, and errs wide:
//
//   - a name is a use wherever it stands: a call, a function value handed
//     on or put in a table, a selector, a field, a key, a local of the same
//     name;
//   - a string literal is a use of the tests whose names it holds, for a test
//     may start another one so, in a child process
//     (exec.Command(os.Args[0], "-test.run=^TestHelper$")). One that is only
//     compared starts none: switch t.Name() { case "TestA": }. Nor is one a
//     use of anything else: a program finds no function, variable, constant
//     or type by a text, and a method only on a value it holds;
//   - a method of a type the test files define is named by the type's name
//     alone, as a field of it is: code that calls it, by its name, through
//     an interface or a type that embeds its own, or by reflection, holds a
//     value of the type, and a value comes from code that names the type,
//     or a declaration that leads to it. The method's own name may be that
//     of any other method, or of any function of a package. A value of a
//     type of the package's non-test code may come from any code, and one of
//     the type an alias stands for from code that does not name the alias:
//     where a method that a test file declares on such a type, or on what is
//     an alias in one of the trees, reaches a changed declaration, every test
//     of the package runs (lent);
//   - every declaration of a name counts, whichever package of the two
//     declares it, so an external test package that reads a helper of the
//     package through export_test.go, or through a dot import, finds it;
//   - a test whose function the package's test files lack runs.
//
// Every test of the package runs, as before, where that cannot be told
// (testRefs.why and changedTestDecls name the cause): a version of it, or
// another test file of the package, does not parse; its package clause, a
// //go: directive or a build constraint changed; a dot import came or went; an
// import went whose path leaves the test binary (no other file of the package
// imports it, and the testing package does not link it), or that the file's
// package waits for no more (testLeft); one came that the file's package did
// not wait for, and what it links anew may run something as the test binary
// starts, or its packages may start in another order (testImport); one came
// that may take a name another went with; a new declaration takes a
// predeclared name; init or TestMain changed; a changed variable's initialiser
// calls or receives, which runs as every test's process starts, and is not
// pure; a changed method belongs to a type the package's non-test code
// declares, which that code may call through an interface, or to an alias,
// whose methods are those of the type it stands for; what runs as the process
// starts (TestMain, an init function, an initialiser that calls or receives
// and is not pure) names a changed declaration, directly or through others; a
// file of the package has a //go:linkname directive or imports "C".
//
// A pure initialiser (pure.go) does no more than one that neither calls nor
// receives: it makes the variable's value, and the tests that name the
// variable read it. Both versions of a changed one are judged, each by the
// names of its own tree, and one that only names what changed in the tree
// under test, as in the package's other code. But a call of a function of the
// package itself is not pure here (testResolver).
//
// An initialiser can fail all the same as the process starts: var third =
// sizes.All[2] does where the list is shorter, and regexp.MustCompile where
// the pattern does not compile. Where such an initialiser of the package's
// test files changed, or names a declaration that did, every test of the
// binary fails alike, so one runs: the cheapest of the package, where the file
// reaches none by name.
//
// A test file that came or went is a change from, or to, a file of its
// package clause alone (testFileDecls): every declaration of it came or
// went, and is judged as above.

// testDecl is one top-level declaration of a package's test files.
type testDecl struct {
	// key is the declaration's name; a method's is "Type.Method", and the
	// init functions of a file share "init".
	key  string
	file string
	// pkg is the name in the file's package clause: the package's own, or
	// that of its external test package.
	pkg string
	// names are the names code reaches it by: its own, and a method's
	// receiver type's too (testRefs.uses says which of the two counts).
	names []string
	// refs are the names its text holds, its own name left out, and those of
	// tests that its string literals hand on (namesIn).
	refs map[string]bool
	// start marks what runs as the test process starts: an init function,
	// TestMain, a variable whose initialiser calls or receives. fails marks
	// a variable whose initialiser may fail there, though it may do neither
	// (inertStrict).
	start, fails bool
	// pure judges the initialiser of a variable that start marks (pureInit);
	// nil for any other declaration.
	pure func() (impure string, fails bool)
	// test marks a function that may be a test of the package.
	test bool
}

// testRefs is what the test files of one package directory of the tree
// under test declare and name.
type testRefs struct {
	decls []testDecl
	// byName are the declarations by each of their names, and byRef those by
	// each name their text holds (naming), nil until it is asked for.
	byName, byRef map[string][]int
	// own holds true for each type, "<pkg>.<name>", that the test files
	// define and no other code can have defined, and aliases for each name
	// that is an alias in one of the two trees (ownTypes).
	own, aliases map[string]bool
	// why says why the package's test files cannot be judged; "" when they
	// can.
	why string
}

// testRefsOf reads the test files of a package directory, those of the
// tree under test, and checks its other Go files for what no reading by
// name can follow. Read once per directory.
func (s *selection) testRefsOf(dir string) *testRefs {
	if refs, ok := s.testDecls[dir]; ok {
		return refs
	}
	if s.testDecls == nil {
		s.testDecls = map[string]*testRefs{}
	}
	others, tests := s.parsedFiles(dir)
	was := map[string][]byte{}
	for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
		if path.Dir(c.Path) == dir && strings.HasSuffix(c.Path, ".go") {
			was[c.Path] = s.in.Source.Old(c.Path)
		}
	}
	refs := readTestRefs(tests, others, was, s.testResolver(dir, false))
	s.testDecls[dir] = refs
	return refs
}

// testResolver is the resolver of the package in dir, in the map's commit when
// old is true, else in the tree under test, by which the initialisers of its
// test files' variables are judged. It knows no function of the package
// itself, by its bare name or by an external test file's import: one that a
// test file declares is in no record, so that nothing but its name says that
// it changed, and it may have acted before it did. A function of another
// package is in the record of every test whose binary called it at start.
func (s *selection) testResolver(dir string, old bool) *typeResolver {
	known := s.resolver(dir, old)
	known.funcs = nil
	known.inTurn = func(names []string) bool { return s.inTurn(dir, old, true, names) }
	importedFuncs := known.importedFuncs
	known.importedFuncs = func(importPath, name string) (pureFunc, bool) {
		if inner, ok := known.dirOf(importPath); ok && inner == dir {
			return pureFunc{}, false
		}
		return importedFuncs(importPath, name)
	}
	return known
}

// testPlaced reports whether the package of a test file of dir keeps its place
// in the order the packages of the test binary start in, whatever values its
// test files have made at start: it surely has one by what else it runs or
// waits for (surelyTests), as each that waits for the testing package does.
// The external test package needs none: the main program of go test alone
// waits for it, and starts last.
func (s *selection) testPlaced(dir string, external bool) bool {
	if external || s.surelyTests(dir, "", false, false).placed {
		return true
	}
	s.outsideAtHand(dir)
	return s.surelyTests(dir, "", false, true).placed
}

// readTestRefs reads the declarations of a package's test files, and the
// package's other Go files for a //go:linkname directive or cgo. was are the
// files of both kinds that differ, as the map's commit has them. known knows
// the package, test files included; nil knows nothing of it.
func readTestRefs(tests, others []parsedFile, was map[string][]byte, known *typeResolver) *testRefs {
	refs := newTestRefs()
	for _, f := range others {
		if why := linkedAside(f); why != "" {
			refs.why = why
			return refs
		}
	}
	refs.own, refs.aliases = ownTypes(tests, others, was, known.files())
	for _, f := range tests {
		if f.src == nil {
			continue
		}
		if f.file == nil {
			refs.why = "the test file " + f.path + " of the package does not parse"
			return refs
		}
		if why := linkedAside(f); why != "" {
			refs.why = why
			return refs
		}
		scope := newInitScope(f.file.Imports, known, nilConversions{isStruct: known.structTypes(), bare: true})
		for _, decl := range f.file.Decls {
			refs.add(f.path, decl, scope)
		}
		for at := len(refs.decls) - 1; at >= 0 && refs.decls[at].file == f.path; at-- {
			refs.decls[at].pkg = f.file.Name.Name
		}
	}
	refs.index()
	return refs
}

func newTestRefs() *testRefs {
	return &testRefs{byName: map[string][]int{}}
}

// index fills in byName, once every declaration is added.
func (r *testRefs) index() {
	for at, d := range r.decls {
		for _, name := range d.names {
			r.byName[name] = append(r.byName[name], at)
		}
	}
}

// ownTypes returns true for the types, each "<pkg>.<name>", that the test
// files of a package directory define and nothing else can, so that a method
// declared on one is theirs. The test files are of two packages, and a type
// one of them defines says nothing of the other's type of that name: that
// may be of the directory's other Go files, though none is there to define
// it, as with generated code no commit holds. No type is theirs where one of
// those files does not parse.
//
// An alias is none of these, and is listed apart (aliases): a method declared
// on it is one of the type it stands for, and code that holds a value of that
// type need not name the alias. So is a name that was an alias at the map's
// commit: that code had its methods then, and may have lost them. was are the
// files of both kinds that differ, as the map's commit has them.
func ownTypes(tests, others []parsedFile, was map[string][]byte, syntax *syntaxes) (own, aliases map[string]bool) {
	own, aliases = map[string]bool{}, map[string]bool{}
	for _, f := range tests {
		pkg, types := typesOf(f.file)
		for name, defined := range types {
			own[pkg+"."+name] = true
			if !defined {
				aliases[pkg+"."+name] = true
			}
		}
	}
	for _, src := range was {
		pkg, types := packageTypes(src, syntax)
		for name, defined := range types {
			if !defined {
				aliases[pkg+"."+name] = true
			}
		}
	}
	for _, f := range others {
		pkg, types := typesOf(f.file)
		if types == nil {
			return nil, aliases
		}
		for name := range types {
			own[pkg+"."+name] = false
		}
	}
	for name := range aliases {
		own[name] = false
	}
	return own, aliases
}

// uses reports whether code that holds the name reaches the declaration by
// it: a method of a type the test files alone define (own) by the type's
// name, and any other declaration, a method whose type is not known to be
// theirs among them, by each of its names.
func (r *testRefs) uses(name string, d testDecl) bool {
	receiver, _, method := strings.Cut(d.key, ".")
	return !method || name == receiver || !r.own[d.pkg+"."+receiver]
}

// linkedAside says why a Go file holds what a reading by name cannot
// follow: a //go:linkname directive, which may bind a name to any symbol,
// or an import of "C"; "" when it holds neither. A file that does not parse
// holds one where its text has one.
func linkedAside(f parsedFile) string {
	if f.file == nil {
		if bytes.Contains(f.src, []byte("//go:linkname")) {
			return f.path + " of the package has a //go:linkname directive"
		}
		return ""
	}
	for _, group := range f.file.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:linkname ") {
				return f.path + " of the package has a //go:linkname directive"
			}
		}
	}
	for _, spec := range f.file.Imports {
		if spec.Path.Value == `"C"` {
			return f.path + " of the package uses cgo"
		}
	}
	return ""
}

// add reads one top-level declaration of a test file, whose initialisers
// stand in scope.
func (r *testRefs) add(file string, decl ast.Decl, scope initScope) {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		item := testDecl{key: funcName(d), file: file, refs: map[string]bool{}}
		item.names = []string{d.Name.Name}
		if d.Recv != nil && len(d.Recv.List) > 0 {
			item.names = append(item.names, typeName(d.Recv.List[0].Type))
			namesIn(d.Recv, item.refs)
		} else {
			item.start = d.Name.Name == "init" || d.Name.Name == "TestMain"
			item.test = true
		}
		namesIn(d.Type, item.refs)
		if d.Body != nil {
			namesIn(d.Body, item.refs)
		}
		r.decls = append(r.decls, item)
	case *ast.GenDecl:
		var governing *ast.ValueSpec
		for _, spec := range d.Specs {
			switch s := spec.(type) {
			case *ast.TypeSpec:
				item := testDecl{key: s.Name.Name, file: file, names: []string{s.Name.Name}, refs: map[string]bool{}}
				if s.TypeParams != nil {
					namesIn(s.TypeParams, item.refs)
				}
				namesIn(s.Type, item.refs)
				r.decls = append(r.decls, item)
			case *ast.ValueSpec:
				// A constant without a value repeats the one before.
				read := s
				if d.Tok == token.CONST {
					if governing == nil || s.Type != nil || len(s.Values) > 0 {
						governing = s
					}
					read = governing
				}
				names := map[string]bool{}
				if read.Type != nil {
					namesIn(read.Type, names)
				}
				for _, value := range read.Values {
					namesIn(value, names)
				}
				start := d.Tok == token.VAR && !inert(s, nilConversions{})
				fails := d.Tok == token.VAR && !inertStrict(s, scope)
				var pure func() (string, bool)
				if start {
					pure = sync.OnceValues(func() (string, bool) { return pureInit(s, scope) })
				}
				for _, name := range s.Names {
					// A blank variable is named by no code; one whose
					// initialiser runs code still runs it at start, and one
					// that may fail does so there.
					item := testDecl{key: name.Name, file: file, names: []string{name.Name}, refs: names, start: start, fails: fails, pure: pure}
					if name.Name == "_" {
						if !start && !fails {
							continue
						}
						item.names = nil
					}
					r.decls = append(r.decls, item)
				}
			}
		}
	}
}

// atStart says what a declaration may do as the test process starts: act, as
// an init function, TestMain or an initialiser that is not pure may, and, a
// variable's initialiser, fail.
func (d testDecl) atStart() (acts, fails bool) {
	if d.pure == nil {
		return d.start, d.fails
	}
	impure, fails := d.pure()
	return impure != "", fails
}

// startFlag is the flag by which a test binary runs some of its tests, and so
// the one a test starts another by, in a child process.
const startFlag = "test.run"

// namesIn adds to names every identifier under node, and the names of tests
// that its string literals hand on: those that are not only compared.
func namesIn(node ast.Node, names map[string]bool) {
	compared := map[ast.Expr]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.Ident:
			names[e.Name] = true
		case *ast.CaseClause:
			for _, value := range e.List {
				compared[ast.Unparen(value)] = true
			}
		case *ast.BinaryExpr:
			if e.Op == token.EQL || e.Op == token.NEQ {
				compared[ast.Unparen(e.X)], compared[ast.Unparen(e.Y)] = true, true
			}
		case *ast.BasicLit:
			if text, err := strconv.Unquote(e.Value); err == nil && !compared[e] {
				testNames(text, names)
			}
		}
		return true
	})
}

// testNames adds to names those in a text that the go command could run a
// function by. A text with a blank is a sentence, unless it holds the flag
// that picks tests: " -test.run=^TestHelper$" is a part of a command line.
func testNames(text string, names map[string]bool) {
	if strings.ContainsFunc(text, unicode.IsSpace) && !strings.Contains(text, startFlag) {
		return
	}
	for _, name := range strings.FieldsFunc(text, func(r rune) bool { return r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if isTestName(name) || strings.HasPrefix(name, "Benchmark") {
			names[name] = true
		}
	}
}

// changedDecl is a declaration of a test file that changed, came or went.
type changedDecl struct {
	// key is as testDecl's; triggers the names whose use reaches it: its
	// own, and of a method its receiver type's instead, a type the test
	// files define (judgeTestFile).
	key      string
	triggers []string
	method   bool
	receiver string
	// pkg is as testDecl's.
	pkg string
	// came marks one only the updated version declares, went one only the
	// old version does.
	came, went bool
}

// state says what became of a changed declaration: "changed", "is new"
// or "is gone".
func (d changedDecl) state() string {
	switch {
	case d.came:
		return "is new"
	case d.went:
		return "is gone"
	}
	return "changed"
}

// testChange is a changed test file, and what its change is held against.
type testChange struct {
	file string
	// old and updated are its two versions, both there.
	old, updated []byte
	// files are the package's Go files of the tree under test, test files
	// among them, by path.
	files map[string][]byte
	// came judges an import that is new to the file, and left one that went
	// and that the test binary still links: why it may reach every test of
	// the package by what runs, or by the order the packages start in, when
	// the binary starts; "" when it does not (testImport, testLeft). linked
	// says that the binary linked the package before.
	came func(importPath string) (why string, linked bool)
	left func(importPath string) string
	// clause returns the name in the package clause of a package of the
	// workspace, "" where its files do not say; ok is false for any other
	// package.
	clause func(importPath string) (name string, ok bool)
	// was and is know the package in the trees of old and updated
	// (testResolver); nil knows nothing of it.
	was, is *typeResolver
	// placed reports whether a value that is made at start leaves the file's
	// package in its place among those that start (testPlaced); nil where that
	// is not asked.
	placed func() bool
}

// changedTestDecls returns the top-level declarations of a test file that
// differ between its two versions, and why the change cannot be held to
// them ("" when it can).
func changedTestDecls(c testChange) ([]changedDecl, string) {
	before, ok := readGo(c.old, c.was)
	if !ok {
		return nil, "its version before the change does not parse"
	}
	after, ok := readGo(c.updated, c.is)
	if !ok {
		return nil, "it does not parse"
	}
	if before.pkg != after.pkg {
		return nil, "its package clause changed"
	}
	if !sameDirectives(before, after) {
		return nil, "a //go: directive of it changed"
	}
	if !sameConstraints(before, after) {
		return nil, "a build constraint of it, or a comment that names one, changed"
	}
	if why := importsChange(c); why != "" {
		return nil, why
	}
	keys := map[string]bool{}
	for name, body := range before.funcs {
		if after.funcs[name] != body {
			keys[name] = true
		}
	}
	for name := range after.funcs {
		if _, had := before.funcs[name]; !had {
			keys[name] = true
		}
	}
	for name, body := range before.decls {
		if now, kept := after.decls[name]; !kept || now != body {
			keys[name] = true
		}
	}
	for name := range after.decls {
		if _, had := before.decls[name]; !had {
			keys[name] = true
		}
	}
	var changed []changedDecl
	for _, key := range sortedKeys(keys) {
		switch {
		case key == "init":
			return nil, "an init function of it changed, which runs as every test's process starts"
		case key == "TestMain":
			return nil, "its TestMain changed, which runs every test"
		case before.impure[key] != "" || after.impure[key] != "":
			why := "the initialiser of " + varName(key) + " calls or receives, and runs as every test's process starts: "
			if after.impure[key] == "" {
				return nil, why + "before the change, " + before.impure[key]
			}
			return nil, why + after.impure[key]
		case (before.live[key] || after.live[key]) && c.placed != nil && !c.placed():
			return nil, moved + "the initialiser of " + varName(key) + " runs as every test's process starts, and may be all that the package has to run then"
		case blank(key) && !after.strict[key]:
			// A blank variable that only makes a value: no code names
			// it, and it runs nothing and cannot fail.
			continue
		}
		_, funcBefore := before.funcs[key]
		_, declBefore := before.decls[key]
		_, funcAfter := after.funcs[key]
		_, declAfter := after.decls[key]
		item := changedDecl{key: key, pkg: after.pkg, came: !funcBefore && !declBefore, went: !funcAfter && !declAfter}
		if receiver, method := before.receivers[key]; method {
			item.method, item.receiver = true, receiver
		}
		if receiver, method := after.receivers[key]; method {
			item.method, item.receiver = true, receiver
		}
		if item.method {
			item.triggers = []string{item.receiver}
		} else {
			item.triggers = []string{key}
			if types.Universe.Lookup(key) != nil {
				return nil, key + " takes a predeclared name"
			}
		}
		changed = append(changed, item)
	}
	return changed, ""
}

// testBinaryStd are the standard packages the testing package itself
// links into every test binary: an import of one that comes or goes
// starts nothing new and stops nothing. What waits for the testing package
// starts after each of them (testWalk): that package waits for them all but,
// on some systems, for bufio, which sorts before it and waits for nothing
// that it does not.
var testBinaryStd = map[string]bool{
	"bufio": true, "bytes": true, "cmp": true, "context": true, "encoding": true, "errors": true, "flag": true,
	"fmt": true, "io": true, "io/fs": true, "iter": true, "math": true, "math/bits": true, "math/rand": true,
	"os": true, "path": true, "path/filepath": true, "reflect": true, "runtime": true, "runtime/debug": true,
	"runtime/trace": true, "slices": true, "strconv": true, "strings": true, "sync": true, "sync/atomic": true,
	"syscall": true, "testing": true, "time": true, "unicode": true, "unicode/utf8": true, "unsafe": true,
}

// importsChange says why the imports of a test file changed in a way no
// declaration answers for; "" when they did not. An import that came or
// went is the business of the declarations that name it, which changed
// with it, unless it is a dot import (it names anything), its path leaves
// the test binary (what its packages ran at start) or enters it with
// something to run at start, the packages of the binary may start in
// another order (testChange.came, testChange.left), or a path that came may
// take the name of one that went (code that did not change would name
// another package).
func importsChange(c testChange) string {
	was, wasOK := importSpecs(c.old)
	is, isOK := importSpecs(c.updated)
	if !wasOK || !isOK {
		return "its imports cannot be read"
	}
	var came, went []importSpec
	for _, spec := range is {
		if !slices.Contains(was, spec) {
			came = append(came, spec)
		}
	}
	for _, spec := range was {
		if !slices.Contains(is, spec) {
			went = append(went, spec)
		}
	}
	if len(came)+len(went) == 0 {
		return ""
	}
	elsewhere := importedElsewhere(c.file, c.files)
	for _, spec := range came {
		switch {
		case spec.name == ".":
			return "a dot import of " + spec.path + " came"
		case spec.name != "" && spec.name != "_" && types.Universe.Lookup(spec.name) != nil:
			return "the import of " + spec.path + " takes a predeclared name"
		case !importsPath(was, spec.path):
			if why := c.enters(spec.path, elsewhere[spec.path]); why != "" {
				return why
			}
		}
		for _, gone := range went {
			if gone.path != spec.path && c.mayShare(spec, gone) {
				return "the import of " + spec.path + " came and that of " + gone.path + " went, and the one may take the other's name"
			}
		}
	}
	for _, spec := range went {
		switch {
		case spec.name == ".":
			return "a dot import of " + spec.path + " went"
		case importsPath(is, spec.path):
		case !testBinaryStd[spec.path] && !elsewhere[spec.path]:
			return "the import of " + spec.path + " went, and no other file of the package imports it: what it ran at start is gone from every test"
		default:
			if why := c.left(spec.path); why != "" {
				return "the import of " + spec.path + " went: " + why
			}
		}
	}
	return ""
}

// enters says why an import that is new to a test file reaches every test
// of the package, "" where it does not; others says that another file of
// the package has it in the tree under test: one that gained it too, or one
// of the other of the package's two (its own and the external test package).
func (c testChange) enters(importPath string, others bool) string {
	why, linked := c.came(importPath)
	switch {
	case why == "":
		return ""
	case linked:
		return "the import of " + importPath + " came, a package that the test binary links already: " + why
	case others:
		return "the import of " + importPath + " came, and the file's package did not have it: what it runs at start is new to every test (" + why + ")"
	}
	return "the import of " + importPath + " came, and no other file of the package imports it: what it runs at start is new to every test (" + why + ")"
}

// importSpec is an import of a file: the name it is given ("" for none)
// and its path.
type importSpec struct{ name, path string }

func importSpecs(src []byte) ([]importSpec, bool) {
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly)
	if err != nil {
		return nil, false
	}
	var specs []importSpec
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, false
		}
		name := ""
		if spec.Name != nil {
			name = spec.Name.Name
		}
		specs = append(specs, importSpec{name: name, path: importPath})
	}
	return specs, true
}

// importsPath reports whether one of the imports is of the path.
func importsPath(specs []importSpec, importPath string) bool {
	return slices.ContainsFunc(specs, func(spec importSpec) bool { return spec.path == importPath })
}

// names returns the names an import may give its package in the file;
// nil when it gives none or cannot be told (any name).
func (c testChange) names(i importSpec) (names []string, known bool) {
	switch i.name {
	case "_":
		return nil, true
	case "":
	default:
		return []string{i.name}, true
	}
	// Without a name, the package's clause decides. A package of the
	// workspace says it; of any other its path's last element is the usual
	// name, the one before a major version, and a name without the dots and
	// dashes it may carry.
	if clause, ok := c.clause(i.path); ok {
		return []string{clause}, clause != ""
	}
	last := path.Base(i.path)
	if len(last) > 1 && last[0] == 'v' && strings.Trim(last[1:], "0123456789") == "" {
		last = path.Base(path.Dir(i.path))
	}
	if token.IsIdentifier(last) {
		return []string{last}, true
	}
	return nil, false
}

// mayShare reports whether two imports may give their packages one name.
func (c testChange) mayShare(i, other importSpec) bool {
	mine, known := c.names(i)
	theirs, knownToo := c.names(other)
	if !known || !knownToo {
		return i.name != "_" && other.name != "_"
	}
	for _, name := range mine {
		if slices.Contains(theirs, name) {
			return true
		}
	}
	return false
}

// importedElsewhere returns the import paths of the package's Go files but
// one, those every build compiles: no build constraint and no name of an
// operating system or an architecture.
func importedElsewhere(file string, others map[string][]byte) map[string]bool {
	paths := map[string]bool{}
	for name, src := range others {
		if name == file || src == nil || !unconstrained(name, src) {
			continue
		}
		specs, ok := importSpecs(src)
		if !ok {
			continue
		}
		for _, spec := range specs {
			paths[spec.path] = true
		}
	}
	return paths
}

// unconstrained reports whether every build compiles a Go file: its name is
// none the go command leaves out and ends in no operating system or
// architecture, and it has no build constraint.
func unconstrained(name string, src []byte) bool {
	base := strings.TrimSuffix(strings.TrimSuffix(path.Base(name), ".go"), "_test")
	if strings.HasPrefix(base, "_") || strings.HasPrefix(base, ".") {
		return false
	}
	parts := strings.Split(base, "_")
	for _, part := range parts[1:] {
		if knownOS[part] || knownArch[part] {
			return false
		}
	}
	file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.PackageClauseOnly|parser.ParseComments)
	if err != nil {
		return false
	}
	for _, group := range file.Comments {
		if group.Pos() > file.Package {
			break
		}
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "//go:build") || strings.HasPrefix(comment.Text, "// +build") {
				return false
			}
		}
	}
	return true
}

var knownOS = nameSet("aix", "android", "darwin", "dragonfly", "freebsd", "hurd", "illumos", "ios", "js", "linux", "nacl", "netbsd", "openbsd", "plan9", "solaris", "wasip1", "windows", "zos")

var knownArch = nameSet("386", "amd64", "amd64p32", "arm", "armbe", "arm64", "arm64be", "loong64", "mips", "mipsle", "mips64", "mips64le", "mips64p32", "mips64p32le", "ppc", "ppc64", "ppc64le", "riscv", "riscv64", "s390", "s390x", "sparc", "sparc64", "wasm")

func nameSet(values ...string) map[string]bool {
	set := map[string]bool{}
	for _, v := range values {
		set[v] = true
	}
	return set
}

// naming returns the declarations whose text holds the name, by their places,
// in order. Every declaration's names are read once for all of them: a search
// costs what it reaches, however many declarations there are.
func (r *testRefs) naming(name string) []int {
	if r.byRef == nil {
		r.byRef = map[string][]int{}
		for at, d := range r.decls {
			for name := range d.refs {
				r.byRef[name] = append(r.byRef[name], at)
			}
		}
	}
	return r.byRef[name]
}

// testReach is, for each declaration of the package's test files that
// reaches a changed one, how: the next declaration on the way (-1 where it
// names the changed one itself) and the changed one.
type testReach struct {
	next    map[int]int
	changed map[int]changedDecl
}

// reach finds the declarations that name a changed one, directly or
// through others, by a search back from those that name one.
func (r *testRefs) reach(changed []changedDecl) testReach {
	out := testReach{next: map[int]int{}, changed: map[int]changedDecl{}}
	var queue []int
	for _, c := range changed {
		for _, name := range c.triggers {
			for _, at := range r.naming(name) {
				if d := r.decls[at]; d.key == c.key && d.pkg != c.pkg+"_test" {
					// The changed declaration itself: what names it is
					// found by its name below. One of the same name in the
					// external test package is another, which may name it;
					// the package's own can name none of that package.
					continue
				}
				if _, seen := out.next[at]; !seen {
					out.next[at], out.changed[at] = -1, c
					queue = append(queue, at)
				}
			}
		}
	}
	slices.Sort(queue)
	return r.follow(out, queue)
}

// follow adds to out the declarations that name one of queue, which out
// holds, directly or through others.
func (r *testRefs) follow(out testReach, queue []int) testReach {
	for len(queue) > 0 {
		at := queue[0]
		queue = queue[1:]
		for _, name := range r.decls[at].names {
			if !r.uses(name, r.decls[at]) {
				continue
			}
			for _, user := range r.naming(name) {
				if _, seen := out.next[user]; !seen {
					out.next[user], out.changed[user] = at, out.changed[at]
					queue = append(queue, user)
				}
			}
		}
	}
	return out
}

// lent says which method that reaches a changed declaration belongs to a
// type the test files do not define alone (own), "" for none. What it hands
// out, the package's other code may hand on to a test that names nothing of
// it.
func (r *testRefs) lent(reach testReach) string {
	for at, d := range r.decls {
		receiver, _, method := strings.Cut(d.key, ".")
		if _, ok := reach.next[at]; ok && method && !r.own[d.pkg+"."+receiver] {
			return d.key + r.lentMethod(d.pkg, receiver) + ", and " + r.way(reach, at) + " of the changed file"
		}
	}
	return ""
}

// how says how the declaration at reaches a changed declaration of file:
// "references h, which references g of <file>, which changed".
func (r *testRefs) how(reach testReach, at int, file string) string {
	return r.way(reach, at) + " of " + file + ", which " + reach.changed[at].state()
}

// way is the start of how: "references h, which references g".
func (r *testRefs) way(reach testReach, at int) string {
	var via []string
	for next := reach.next[at]; next >= 0; next = reach.next[next] {
		via = append(via, r.decls[next].key)
	}
	text := "references "
	for _, key := range via {
		text += key + ", which references "
	}
	return text + reach.changed[at].key
}

// testFileDecls picks, for a test file whose change lies outside its test
// functions, the tests that name a changed declaration of it, and the
// tests whose function changed. It returns why it could not tell where it
// could not, and picked nothing then.
//
// A file that came is judged as a change from a file that holds its package
// clause alone, and one that went as a change to such a file: each of its
// declarations came, or went. The test files that were there before it came
// were compiled without its declarations, and those there after it went
// compile without them, so what names one is either in it or names another
// thing of that name, which the search by name finds too; and what may
// reach past its names (an init function, TestMain, an initialiser that
// calls or receives and is not pure, a method of a type the non-test code
// declares, an import that may act as the test binary starts, a //go:
// directive, a build constraint, a predeclared name) reaches every test of the
// package, as for any change. With base set, the change is the one from its
// base.
func (s *selection) testFileDecls(c Change, dir string, base bool) (reached bool, why string) {
	read := once(s, fromBase("declarations", base), c, func() testFileRead { return s.readTestFile(c, dir, base) })
	if read.why != "" {
		return false, read.why
	}
	judged := read.judged
	for _, importPath := range sortedKeys(mapKeys(read.anew)) {
		reached = s.quietTestImport(dir, c.Path, importPath, read.anew[importPath]) || reached
	}
	// The tests the map holds of the package; one the map does not hold
	// is picked already.
	var tests []int
	for at, t := range s.in.Map.Tests {
		if t.Package != dir || !s.head[t.ID()] {
			continue
		}
		tests = append(tests, at)
		if reason, ok := judged.reasons[t.Name]; ok {
			reached = s.pick(at, reason) || reached
			continue
		}
		if !judged.funcs[t.Name] {
			reached = s.pick(at, "the test file "+c.Path+" of its package changed outside its test functions, and its test function is in none of the package's test files") || reached
		}
	}
	if judged.fails != "" && !reached {
		if at := s.cheapest(tests); at >= 0 {
			how := " changed"
			switch {
			case c.Status == 'A':
				how = " is new"
			case read.gained != "":
				how = " imports " + read.gained + ", which it did not"
			}
			reached = s.pick(at, "the test file "+c.Path+how+", and the initialiser of "+judged.fails+" may fail when the test binary starts, in every test of it alike: the cheapest test of its binary")
		}
	}
	return reached, ""
}

// testFileRead is what the source says of a changed test file for
// testFileDecls: what its declarations reach (judged), an import that came
// and reaches no test by itself (gained), the imports that link packages
// anew, by their path, and why every test of the package runs instead, ""
// where that cannot be told.
type testFileRead struct {
	judged fileReach
	gained string
	anew   map[string]closureJudgement
	why    string
}

// readTestFile reads a changed test file of the package in dir
// (testFileRead), with base set by the change from its base.
func (s *selection) readTestFile(c Change, dir string, base bool) testFileRead {
	old, updated := s.from(c.Path, base), s.judged(c.Path)
	var status string
	switch c.Status {
	case 'A':
		status = "it is new: "
		if updated == nil {
			return testFileRead{why: "it is new, and it cannot be read"}
		}
		if old = clauseOf(updated); old == nil {
			return testFileRead{why: "it is new, and it does not parse"}
		}
	case 'D':
		status = "it is gone: "
		if old == nil {
			return testFileRead{why: "it is gone, and its version before the change cannot be read"}
		}
		if updated = clauseOf(old); updated == nil {
			return testFileRead{why: "it is gone, and its version before the change does not parse"}
		}
	}
	if old == nil || updated == nil {
		return testFileRead{why: "a version of it cannot be read"}
	}
	external := s.externalTest(dir, updated)
	// The version of the change's base is judged by the names of the tree
	// under test, as for any Go file that a landing changed too (ownChange).
	change := testChange{file: c.Path, old: old, updated: updated, files: map[string][]byte{}, was: s.testResolver(dir, !base), is: s.testResolver(dir, false)}
	for _, file := range slices.Concat(s.in.Source.GoFiles(dir), s.in.Source.TestFiles(dir)) {
		change.files[file] = s.in.Source.New(file)
	}
	read := testFileRead{anew: map[string]closureJudgement{}}
	change.came = func(importPath string) (string, bool) {
		judged := s.testImport(dir, importPath, external)
		if judged.why == "" && len(judged.members) > 0 {
			read.anew[importPath] = judged
		}
		read.gained = importPath
		return judged.why, judged.linked
	}
	change.left = func(importPath string) string { return s.testLeft(dir, importPath, external) }
	change.placed = func() bool { return s.testPlaced(dir, external) }
	change.clause = func(importPath string) (string, bool) {
		inner, ok := s.in.Config.PackageDir(importPath)
		return s.clauseOf(inner, false), ok
	}
	if read.judged, read.why = judgeTestFile(s.testRefsOf(dir), change); read.why != "" {
		read.why = status + read.why
	}
	return read
}

// quietTestImport notes that a test file's new import, by what it links
// anew (testImport), does nothing to the tests that do not name it, and
// picks the cheapest test of the package in dir where a pure initialiser
// of it may still fail when the test binary starts, in every test alike.
func (s *selection) quietTestImport(dir, file, importPath string, anew closureJudgement) bool {
	imports := file + " imports " + importPath + ", which no file of its package did"
	note := imports + ": what that links anew (" + strings.TrimPrefix(strings.ReplaceAll(strings.Join(anew.members, ", "), " /", " "), "/") + ") only makes values when the test binary starts (no init function, no initialiser that is not pure or calls a function of the workspace, no link directive, no cgo, no file but Go), and no package starts in another order: "
	var tests []int
	for at, t := range s.in.Map.Tests {
		if t.Package == dir {
			tests = append(tests, at)
			s.linksAnew(at, file, importPath)
		}
	}
	if !slices.ContainsFunc(anew.members, func(member string) bool { return s.startFacts(member).fails }) {
		s.notes = append(s.notes, note+"no test of "+dir+" is picked for it")
		return false
	}
	s.notes = append(s.notes, note+"the cheapest test of "+dir+" is picked for it, for an initialiser may still fail")
	at := s.cheapest(tests)
	return at >= 0 && s.pick(at, "the test file "+imports+", and a pure initialiser of what that links anew may fail when the test binary starts, in every test of it alike: the cheapest test of its binary")
}

// clauseOf returns a Go file of the package clause of src alone: the file
// that came, or went, as it is where it is not. nil where src does not
// parse.
func clauseOf(src []byte) []byte {
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.PackageClauseOnly)
	if err != nil {
		return nil
	}
	return []byte("package " + file.Name.Name + "\n")
}

// fileReach is what a test file's change reaches of its package's test
// functions: reasons, by name, holds each one reached and why; funcs are
// the names of every function of the package's test files. fails is a
// variable of them, "<name> in <file>", that changed or names a declaration
// that did, and whose initialiser may fail as the test binary starts
// (testDecl.fails); "" where there is none.
type fileReach struct {
	reasons map[string]string
	funcs   map[string]bool
	fails   string
}

// judgeTestFile holds a test file's change against the package's test
// files, refs, as the tree under test has them. It returns why it cannot
// tell where it cannot.
func judgeTestFile(refs *testRefs, c testChange) (fileReach, string) {
	if refs.why != "" {
		return fileReach{}, refs.why
	}
	changed, why := changedTestDecls(c)
	if why != "" {
		return fileReach{}, why
	}
	// A method of a type no test file alone defines, in either tree: the
	// package's own code may call it through an interface, and any code one
	// declared on an alias.
	oldTypes := declaredTypes(c.old, nil)
	for _, d := range changed {
		if d.method && !refs.own[d.pkg+"."+d.receiver] && !oldTypes[d.receiver] {
			return fileReach{}, d.key + refs.lentMethod(d.pkg, d.receiver)
		}
	}
	reach := refs.reach(changed)
	if why := refs.lent(reach); why != "" {
		return fileReach{}, why
	}
	for at, d := range refs.decls {
		if _, ok := reach.next[at]; !ok {
			continue
		}
		if acts, _ := d.atStart(); acts {
			what := "the initialiser of " + d.key
			switch d.key {
			case "init":
				what = "an init function of " + d.file
			case "TestMain":
				what = "TestMain"
			case "_":
				what = "the initialiser of a blank variable of " + d.file
			}
			return fileReach{}, what + ", which runs as every test's process starts, " + refs.how(reach, at, c.file)
		}
	}
	out := fileReach{reasons: map[string]string{}, funcs: map[string]bool{}}
	differs := map[string]bool{}
	for _, d := range changed {
		differs[varName(d.key)] = true
	}
	for at, d := range refs.decls {
		if _, ok := reach.next[at]; out.fails == "" && (ok || d.file == c.file && differs[d.key]) {
			if _, fails := d.atStart(); fails {
				out.fails = d.key + " in " + d.file
			}
		}
		if !d.test {
			continue
		}
		out.funcs[d.key] = true
		if _, ok := reach.next[at]; ok {
			if _, done := out.reasons[d.key]; !done {
				out.reasons[d.key] = refs.how(reach, at, c.file)
			}
		}
	}
	for _, d := range changed {
		if !d.method && isTestName(d.key) && out.funcs[d.key] {
			out.reasons[d.key] = "its test function changed in " + c.file
			if d.came {
				out.reasons[d.key] = "its test function is new in " + c.file
			}
		}
	}
	return out, ""
}

// lentMethod says of a method what makes it no business of the code that
// names its receiver type alone.
func (r *testRefs) lentMethod(pkg, receiver string) string {
	if r.aliases[pkg+"."+receiver] {
		return " is a method of " + receiver + ", which is or was an alias, and may be called on any value of the type it stands for"
	}
	return " is a method of " + receiver + ", which the package's non-test code declares and may call through an interface"
}

// declaredTypes returns the names a Go file declares as types at the
// package level: true for a type it defines, false for an alias, whose
// methods are those of another type; nil where the file does not parse. An
// alias that no method can be declared on is left out (carriesMethods).
func declaredTypes(src []byte, syntax *syntaxes) map[string]bool {
	_, names := packageTypes(src, syntax)
	return names
}

// packageTypes is declaredTypes with the name in the file's package clause.
func packageTypes(src []byte, syntax *syntaxes) (pkg string, names map[string]bool) {
	file, err := syntax.parse(src)
	if err != nil {
		return "", nil
	}
	return typesOf(file)
}

// typesOf is packageTypes for a file as parsed, nil where it does not parse.
func typesOf(file *ast.File) (pkg string, names map[string]bool) {
	if file == nil {
		return "", nil
	}
	names = map[string]bool{}
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.GenDecl); ok && d.Tok == token.TYPE {
			for _, spec := range d.Specs {
				t := spec.(*ast.TypeSpec)
				if !t.Assign.IsValid() || carriesMethods(t) {
					names[t.Name.Name] = !t.Assign.IsValid()
				}
			}
		}
	}
	return file.Name.Name, names
}

// carriesMethods reports whether a method may be declared on an alias: one
// of a type of its package, or of a pointer to one. The compiler refuses a
// method on an alias with type parameters, and on one of another package's
// type, of an instantiated type or of a type literal.
func carriesMethods(alias *ast.TypeSpec) bool {
	of := ast.Unparen(alias.Type)
	if star, ok := of.(*ast.StarExpr); ok {
		of = ast.Unparen(star.X)
	}
	_, named := of.(*ast.Ident)
	return named && alias.TypeParams == nil
}
