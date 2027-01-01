// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/mod/modfile"

	"github.com/forgecart/test-impact/internal/protofile"
	"github.com/forgecart/test-impact/internal/workspace"
)

// A type that gains an exported method. No code that was there calls the
// method, but what a program does can hang on which methods a type has: so a
// new method was a change of its type, and it picked every test that
// executed code which names the type, for a type used everywhere nearly all
// of them. What was there may see the method in one of these ways, and the
// rule looks for each:
//
//   - by an interface type that has a method of its name: a type assertion,
//     a type switch, errors.As, or a library that asks a value for a
//     Stringer or a Marshaler, may find that the type satisfies it now;
//   - by embedding: the method hides one that the type had from a type it
//     embeds, and a type that embeds it gains the method, or loses one of
//     that name that it had from another. An interface sees that as above,
//     and code that selects a member of the name on a value means another
//     by it now;
//   - by reflection, which finds a method by its name, or all of them, or
//     asks whether there is any; a template does the first with the names in
//     its text;
//   - by the compiler, which may refuse it.
//
// So the method stays a change of its type where an interface type has a
// method of its name, where a lookup by reflection names it, where the type
// may have had a member of its name from another and code selects one, and
// where it may decide whether the type, or one that embeds it, has a method
// at all (readGain). Everywhere else it is Gained, and picks the tests that
// may see it all the same, those that may list the methods of a type or
// render a template that names it, as any change of the type does
// (methodReaders), those of its users whose record is older than their code
// and does not say whether they do (stale), and the cheapest test that
// compiles it (gained).
//
// Who asks for a method by name is read in the tree under test for the
// packages of the workspace. The packages outside it, the standard library
// among them, and the code a generator writes at every build are in no tree
// the selection reads: the recording reads them, from the files the test
// binaries are built from, and the map holds what they ask for (Methods).
// Where the map does not, or where that code may be another now
// (askedOutside), the method is a change of its type.
//
// An interface, or a lookup, that the change itself brings to a Go file of
// the workspace does not count: the function that asks by it, or the
// interface type that was there and has the name now, changed too, and picks
// its own tests.
//
// What the rule does not see: a template whose text the program puts
// together, or reads from a database, from another machine or from a file
// that git does not track; reflect's Method or Methods taken as a value (at :=
// v.Method) by code outside the workspace, or in a file that does not import
// reflect; what the code generated from a file that the
// config does not name as a source (Config.GeneratedFrom) asks for since that
// file changed; a test that executes since a landing what its record does not
// hold, as in every rule; and a package that no longer compiles though the
// type's own does, as one whose tests import the type's package once that
// imports it (go vet ./... names it).

// Methods is what the code that a module's test binaries hold beside the Go
// files of the repository asks of the methods of a type: the packages
// outside the workspace, the standard library's among them, and the files
// git does not track, which a generator wrote.
type Methods struct {
	// Version is that of the reader (MethodsVersion).
	Version int `json:"version"`
	// Names are the methods it may ask a value for by name, sorted: those
	// of its interface types, those it looks up by reflection, and those the
	// texts of its templates name; and every name that code of it selects
	// which may know a type of the repository (MethodReader.Add).
	Names []string `json:"names"`
	// Listers are the import paths of its packages that may find the
	// methods of a type without naming one (readMethodAsks), sorted.
	Listers []string `json:"listers,omitempty"`
	// Shares are the names of the types that code of it which may know one
	// of the repository embeds in a struct or gives another name, sorted.
	Shares []string `json:"shares,omitempty"`
	// Declares are the exported methods, each "Type.Method", that code of it
	// gives a type which it does not declare itself, as generated code gives
	// one to a type of the repository, sorted.
	Declares []string `json:"declares,omitempty"`
}

// MethodsVersion is the version of what a recording reads of that code
// (MethodReader), which this selector writes and trusts. It goes up when the
// reader finds what it passed over before: a map that another reader made may
// lack a name, and says no more than one that holds no Methods.
const MethodsVersion = 1

// asked returns what the map says that code asks for, nil where it does not
// say or another version of the reader read it.
func (m *Map) asked() *Methods {
	if m.Methods == nil || m.Methods.Version != MethodsVersion {
		return nil
	}
	return m.Methods
}

// MethodReader reads Methods, package by package.
type MethodReader struct{ names, listers, shares, declares map[string]bool }

// Add reads the package at an import path: its Go files, and the files it
// embeds. knows says that they may know a type of the repository: a
// generator wrote them there, or the package depends on one of the
// repository's.
func (r *MethodReader) Add(importPath string, files, embedded [][]byte, knows bool) error {
	r.note(&Methods{})
	exported := func(names map[string]bool) {
		for name := range names {
			if ast.IsExported(name) {
				r.names[name] = true
			}
		}
	}
	var read []methodAsks
	var texts []string
	delims := false
	for _, src := range files {
		file, err := parser.ParseFile(token.NewFileSet(), "", src, 0)
		if err != nil {
			return fmt.Errorf("a Go file of the package %s does not parse: %w", importPath, err)
		}
		asks := readMethodAsks(file, nil)
		read, texts, delims = append(read, asks), append(texts, asks.texts...), delims || holdsWord(src, "Delims")
		exported(asks.names)
		if knows {
			exported(asks.selected)
			for _, by := range asks.sharers {
				for _, name := range by.types {
					r.shares[strings.TrimPrefix(name, ".")] = true
				}
			}
		}
	}
	for _, text := range embedded {
		texts = append(texts, string(text))
	}
	for _, text := range texts {
		// The messages of a library name thousands of names of its own after
		// a dot: only a text with a template's action counts, and every text
		// of a package that may write an action by other signs.
		if delims || strings.Contains(text, "{{") {
			wordsAfterDots([]byte(text), func(word []byte) {
				if name := string(word); ast.IsExported(name) {
					r.names[name] = true
				}
			})
		}
	}
	anyFile := func(is func(methodAsks) bool) bool { return slices.ContainsFunc(read, is) }
	reflects := anyFile(func(a methodAsks) bool { return a.imports["reflect"] != "" })
	for _, asks := range read {
		for _, l := range asks.listers {
			// A package that imports reflect nowhere, and has a method of
			// the name itself, means its own.
			if !noLister[importPath] && (reflects || !anyFile(func(a methodAsks) bool { return a.has(l.by) })) {
				r.listers[importPath] = true
			}
		}
		for receiver, methods := range asks.methods {
			if !knows || anyFile(func(a methodAsks) bool { return a.types[receiver] != nil }) {
				continue
			}
			for name := range methods {
				if ast.IsExported(name) {
					r.declares[receiver+"."+name] = true
				}
			}
		}
	}
	return nil
}

// note adds what was read before.
func (r *MethodReader) note(m *Methods) {
	if r.names == nil {
		r.names, r.listers, r.shares, r.declares = map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	}
	for _, list := range []struct {
		to   map[string]bool
		from []string
	}{{r.names, m.Names}, {r.listers, m.Listers}, {r.shares, m.Shares}, {r.declares, m.Declares}} {
		for _, name := range list.from {
			list.to[name] = true
		}
	}
}

// Methods returns what was read.
func (r *MethodReader) Methods() *Methods {
	return &Methods{Version: MethodsVersion, Names: sortedKeys(r.names), Listers: sortedKeys(r.listers), Shares: sortedKeys(r.shares), Declares: sortedKeys(r.declares)}
}

// noLister are the packages that hold what finds a type's methods and list
// none of a type of the workspace of their own accord: reflect and what it
// and every binary stands on, which do it for the code that calls them, where
// that code is what is judged; the templates, for the names in their texts;
// and a printer of protobuf descriptors, whose services have methods too.
var noLister = map[string]bool{
	"reflect": true, "internal/reflectlite": true, templatePackage: true, "google.golang.org/protobuf/internal/descfmt": true,
}

// templatePackage is the package that renders every template of the
// standard library, those of html/template too, which stands on it.
const templatePackage = "text/template"

// MethodsAfter returns what Methods are at the commit of a landing of which
// nothing was recorded, so that nobody read the code outside the repository
// again: those of the map before, with every name in a source of generated
// code that the landing changed, before and after, and in a Go file of a
// package the map knows that it took away, which a generator may write from
// now on. They are nil, not known, where it changed what else decides what
// that code asks for (unsettles), or where a Go file it changed imports a
// package that the map does not know.
func (m *Map) MethodsAfter(cfg *Config, changes []Change, src Source) *Methods {
	asked := m.asked()
	if asked == nil {
		return nil
	}
	var r MethodReader
	r.note(asked)
	tree := &keptCode{m: m, cfg: cfg, src: src}
	for _, c := range changes {
		if tree.unsettles(c.Path) != "" {
			return nil
		}
		if source, _ := cfg.CodeSource(c.Path); source {
			maps.Copy(r.names, words(src.Old(c.Path)))
			maps.Copy(r.names, words(src.New(c.Path)))
		}
		if _, linked := m.Packages[path.Dir(c.Path)]; !linked || !strings.HasSuffix(c.Path, ".go") {
			continue
		}
		updated := src.New(c.Path)
		if updated == nil {
			maps.Copy(r.names, words(src.Old(c.Path)))
			continue
		}
		if unknown, ok := m.unknownImports(cfg, updated); !ok || len(unknown) > 0 {
			return nil
		}
	}
	return r.Methods()
}

// keptCode says of the files of a tree which are of a package outside the
// workspace that the tree keeps (keeps). built and known are what the go.work
// and the go.mod files say of the modules it is built from (workspace.Built),
// read at the first question that needs them.
type keptCode struct {
	m     *Map
	cfg   *Config
	src   Source
	built map[string][]string
	known bool
}

// unsettles says why a change to a file may have the code outside the
// repository, or the code a generator writes, ask for methods that no name
// in the file tells; "" where it cannot. The file decides how every test
// runs (Config.FullRule), as a go.mod does, which holds the versions of the
// generators too; or what code is generated, without naming what that asks
// for; or it holds a command that generates code, which it did not before;
// or it is of a package outside the workspace (keeps).
func (k *keptCode) unsettles(file string) string {
	cfg, src := k.cfg, k.src
	if rule, full := cfg.FullRule(file); full {
		return rule.Why
	}
	if source, named := cfg.CodeSource(file); source && !named {
		return "it decides what code is generated"
	}
	if why := k.keeps(file); why != "" {
		return why
	}
	if !strings.HasSuffix(file, ".go") {
		return ""
	}
	if commands := generates(src.New(file)); len(commands) > 0 {
		had := generates(src.Old(file))
		if slices.ContainsFunc(commands, func(command string) bool { return !slices.Contains(had, command) }) {
			return "it holds another command that generates code"
		}
	}
	return ""
}

// generates returns the commands by which a Go file has code generated
// (go generate).
func generates(src []byte) (commands []string) {
	if !bytes.Contains(src, []byte("//go:generate")) {
		return nil
	}
	for line := range bytes.Lines(src) {
		if bytes.HasPrefix(line, []byte("//go:generate")) {
			commands = append(commands, string(bytes.TrimSpace(line)))
		}
	}
	return commands
}

// keeps says of a file that it lies in, or below, a package outside the
// workspace which a test binary links, where the repository keeps that code
// itself; "" for any other file. It does in a vendor directory, and in the
// directory of a module by which a go.work or a go.mod replaces another and
// which the workspace does not use. Its test files are in no binary of the
// workspace's.
func (k *keptCode) keeps(file string) string {
	dir := path.Dir(file)
	if _, known := k.m.Packages[dir]; known || strings.HasSuffix(file, "_test.go") {
		return ""
	}
	paths, known := k.importPathsOf(dir)
	if !known {
		return "it is a file of a module that may stand in the place of another, by a replace that cannot be followed"
	}
	for _, importPath := range paths {
		for in := dir; importPath != "."; in, importPath = path.Dir(in), path.Dir(importPath) {
			if _, linked := slices.BinarySearch(k.m.Paths, importPath); linked {
				if own, inside := k.cfg.PackageDir(importPath); inside && own == in {
					break
				}
				return "it is a file of " + importPath + ", a package outside the workspace that the repository keeps"
			}
		}
	}
	return ""
}

// importPathsOf returns the import paths by which the go command may find the
// package in a directory of the tree under test: its path below the nearest
// vendor directory above it, or below the module of the nearest go.mod; none
// where there is neither. That module's path is the one its go.mod says, and
// each that a replace puts the directory in the place of: the go command asks
// of such a directory for no go.mod that says the same. known is false where
// nothing tells which directories the replaces name.
func (k *keptCode) importPathsOf(dir string) (paths []string, known bool) {
	below := ""
	for ; ; dir, below = path.Dir(dir), path.Join(path.Base(dir), below) {
		if path.Base(dir) == "vendor" {
			return []string{below}, true
		}
		if module := k.src.New(path.Join(dir, "go.mod")); module != nil {
			if k.built == nil {
				k.built, k.known = workspace.Built(k.src.New, k.m.Module)
			}
			if _, built := k.built[dir]; !built && !k.known {
				return nil, false
			}
			for _, at := range append([]string{modfile.ModulePath(module)}, k.built[dir]...) {
				paths = append(paths, path.Join(at, below))
			}
			return paths, true
		}
		if dir == "." {
			return nil, true
		}
	}
}

// unknownImports returns the packages that a Go file imports and no binary
// of the recording links; ok is false where the file does not parse.
func (m *Map) unknownImports(cfg *Config, src []byte) (unknown []string, ok bool) {
	specs, ok := importSpecs(src)
	for _, spec := range specs {
		dir, inside := cfg.PackageDir(spec.path)
		_, linked := m.Packages[dir]
		if inside && !linked || !inside && spec.path != "C" && !slices.Contains(m.Paths, spec.path) {
			unknown = append(unknown, spec.path)
		}
	}
	return unknown, ok
}

// joinMethods returns what the code of several recordings asks for, nil where
// one of them does not say. One that recorded no test, but ran its part of the
// rest alone, listed no package and says nothing of its own: the others of its
// pass (Map.Variant) read that code. Where a pass has no other, nobody did.
func joinMethods(shards []*Map) *Methods {
	var r MethodReader
	read := map[string]bool{}
	for _, shard := range shards {
		listed := len(shard.Packages) > 0
		read[shard.Variant] = read[shard.Variant] || listed
		if !listed {
			continue
		}
		asked := shard.asked()
		if asked == nil {
			return nil
		}
		r.note(asked)
	}
	for _, pass := range read {
		if !pass {
			return nil
		}
	}
	return r.Methods()
}

// folded is a name without its underscores and the case of its letters.
func folded(name string) string { return strings.ToLower(strings.ReplaceAll(name, "_", "")) }

// words returns the names a text holds: its longest runs of letters, digits
// and underscores.
func words(src []byte) map[string]bool {
	out := map[string]bool{}
	for len(src) > 0 {
		end := wordEnd(src)
		if end == 0 {
			_, size := utf8.DecodeRune(src)
			src = src[size:]
			continue
		}
		if !out[string(src[:end])] {
			out[string(src[:end])] = true
		}
		src = src[end:]
	}
	return out
}

// nameRune reports whether a rune can stand in a name.
func nameRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// holdsWord reports whether a text holds a name as a word of its own.
func holdsWord(src []byte, name string) bool {
	for from := 0; ; from++ {
		at := bytes.Index(src[from:], []byte(name))
		if at < 0 {
			return false
		}
		from += at
		before, _ := utf8.DecodeLastRune(src[:from])
		after, _ := utf8.DecodeRune(src[from+len(name):])
		if !nameRune(before) && !nameRune(after) {
			return true
		}
	}
}

// methodAsks is what a Go file asks of the methods of a type, and what it
// declares of types and their methods.
type methodAsks struct {
	// names are the methods it may ask a value for by name: those of its
	// interface types, and those it looks up by reflection by a name that is
	// written there. An interface that embeds another adds no name of its
	// own: the other is one of these in the file that declares it.
	names map[string]bool
	// texts are its string literals.
	texts []string
	// listers are where it may find the methods of a type by reflection
	// without naming one.
	listers []lister
	// selected are the names it selects on anything.
	selected map[string]bool
	// imports are the paths it imports, each with the name it gives it, "."
	// where one import of it does.
	imports map[string]string
	// types are the types it declares, by name, and aliases those that are
	// another name of one; methods those it declares of each type, by the
	// type's name, and whether each is one of its pointer. generic are those,
	// each "Type.Method", that have type parameters of their own: no program
	// finds one on a value, by an interface type or by reflection.
	types   map[string]ast.Expr
	aliases map[string]bool
	methods map[string]map[string]bool
	generic map[string]bool
	// sharers are its types that have the methods of others, and bases the
	// types that it defines another by, named as those of a sharer are.
	sharers []sharer
	bases   []string
}

// lister is a function, as a recording names it, that may find the methods
// of a type by reflection, "" for code outside every function, which runs
// when a process starts; and the name by which it does.
type lister struct{ fn, by string }

// sharer is a type that has the methods of others: a struct type that
// embeds them, or an alias, by which another struct may embed the type it
// names. No struct can embed an alias of a type's pointer.
type sharer struct {
	// name is that of the type declared so, "" for a struct type in place,
	// and dir the package that holds it.
	name, dir string
	// types are the names of the types it embeds, or of the one it is an
	// alias of, each with a dot before it where a package's name stands there.
	types []string
	// fields are the names of its other fields.
	fields []string
}

// readMethodAsks reads a Go file for what it asks of the methods of a type.
// clause returns the name of a package of the workspace, "" for any other, and
// is nil for a file outside the workspace.
//
// What finds methods without naming one is reflect's NumMethod, its Method at
// a place and its Methods, its MethodByName with a name made as the program
// runs, and its StructOf, which takes the methods of the types it embeds. They
// are found by their names, on a value of whatever type, in a file that may
// not import reflect at all: but a Method or a Methods that is not called
// where it is selected (at := v.Method) only on reflect's Type or Value, and
// on anything in a file of the workspace that imports reflect. Elsewhere it is
// most often a field, as a request has. None of them is
//
//   - what is compared with anything but nil, assigned to, appended to or
//     switched on, and what something is selected of: no function is. Nor is
//     the type of a literal (rpc.Method{}), nor what goes to a function of
//     net/http or of its httptest: none takes one of reflect's;
//   - the Method of what the file declares as a request of net/http: a text;
//   - a Method of a text: reflect's takes a number;
//   - a Methods of whose result something is selected, at once or through the
//     variable that holds it: reflect's returns a function, which has no
//     member;
//   - what a package has (verbs.Methods()): whether it lists methods, its own
//     code says. In a file of the workspace the name of an import counts for
//     this where it is no guess: the file gives it, or the package is one of
//     the workspace, whose clause does;
//   - in the code outside the workspace, what the name of an import seems to
//     stand before, and what a file has that imports go/types and not reflect,
//     whose types have methods of these names too. What an import is named and
//     what a value comes from is a guess there, for one file says neither. In
//     a file of the workspace nothing is guessed: a function that lists methods
//     counts there only for the tests that executed it, not for all that link
//     its package.
//
// A NumMethod compared with 0 asks whether a type has a method at all, as code
// does before it asserts an interface: readGain sees to it that the answer
// stays. The file is parsed with its local names resolved.
func readMethodAsks(file *ast.File, clause func(importPath string) string) methodAsks {
	asks := methodAsks{
		names: map[string]bool{}, selected: map[string]bool{}, imports: map[string]string{},
		types: map[string]ast.Expr{}, aliases: map[string]bool{}, methods: map[string]map[string]bool{}, generic: map[string]bool{},
	}
	// packages are the names by which the file means what it imports, and
	// reflects those by which it means reflect, "." where it imports all of
	// its names. certain are those that are no guess, in a file of the
	// workspace, each with the import path.
	packages, reflects, certain := map[string]bool{}, map[string]bool{}, map[string]string{}
	workspace := clause != nil
	for _, spec := range file.Imports {
		at, _ := strconv.Unquote(spec.Path.Value)
		if asks.imports[at] != "." {
			asks.imports[at] = spec.Name.String()
		}
		local := ""
		if spec.Name != nil {
			local = spec.Name.Name
		}
		if workspace {
			certain[cmp.Or(local, clause(at), certainNames[at])] = at
		}
		for _, name := range importNames(local, at, nil) {
			packages[name] = true
			if at == "reflect" {
				reflects[name] = true
			}
		}
	}
	_, ofSource := asks.imports["go/types"]
	// packageOf returns the import path of the package that an expression
	// certainly names, "" for any other.
	packageOf := func(e ast.Expr) string {
		if x, named := e.(*ast.Ident); named && x.Obj == nil {
			return certain[x.Name]
		}
		return ""
	}
	// reflected reports whether an expression may be a type or a value as
	// reflect has them: no package is, nor what the file declares as a request
	// of net/http; and in the code outside the workspace nothing is in a file
	// that may only mean a type of go/types.
	reflected := func(e ast.Expr) bool {
		if !workspace {
			x, named := e.(*ast.Ident)
			return (len(reflects) > 0 || !ofSource) && !(named && x.Obj == nil && packages[x.Name])
		}
		of, qualified := declaredType(e).(*ast.SelectorExpr)
		return packageOf(e) == "" && !(qualified && of.Sel.Name == "Request" && packageOf(of.X) == "net/http")
	}
	// isReflect reports whether an expression is the name reflect has in the
	// file, and ofReflect whether one is its Type or its Value, or a pointer of
	// it: a method that is selected on these is reflect's, and where it is
	// called so, its first argument is what it lists.
	isReflect := func(e ast.Expr) bool {
		x, named := e.(*ast.Ident)
		return named && x.Obj == nil && reflects[x.Name]
	}
	ofReflect := func(e ast.Expr) bool {
		if of, pointer := ast.Unparen(e).(*ast.StarExpr); pointer {
			e = of.X
		}
		name := ""
		switch t := ast.Unparen(e).(type) {
		case *ast.Ident:
			if reflects["."] {
				name = t.Name
			}
		case *ast.SelectorExpr:
			if isReflect(t.X) {
				name = t.Sel.Name
			}
		}
		return name == "Type" || name == "Value"
	}
	for _, decl := range file.Decls {
		asks.declare(decl)
		// lists are the places where the declaration may find methods without
		// naming one, each with the name that does, but for those of other:
		// the expression around these shows them to be none of reflect's, or
		// to ask nothing of what a new method changes.
		lists, other := map[ast.Node]string{}, map[ast.Node]bool{}
		// held are the variables that hold what a Methods returned, and
		// members those of which something is selected. taken are the
		// expressions that are called, or that no function can stand for.
		held, members, taken := map[*ast.Object]ast.Node{}, map[*ast.Object]bool{}, map[ast.Expr]bool{}
		// declared are the struct types that a type declaration names.
		declared := map[*ast.StructType]string{}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch e := n.(type) {
			case *ast.InterfaceType:
				for _, field := range e.Methods.List {
					for _, name := range field.Names {
						asks.names[name.Name] = true
					}
				}
			case *ast.BasicLit:
				if text, err := strconv.Unquote(e.Value); err == nil {
					asks.texts = append(asks.texts, text)
				}
			case *ast.BinaryExpr:
				for _, sides := range [][2]ast.Expr{{e.X, e.Y}, {e.Y, e.X}} {
					if zero, ok := sides[1].(*ast.BasicLit); ok && zero.Value == "0" {
						other[selectorOf(sides[0], "NumMethod")] = true
					}
					with, named := sides[1].(*ast.Ident)
					taken[sides[0]] = !named || with.Name != "nil"
				}
			case *ast.SwitchStmt:
				taken[e.Tag] = true
			case *ast.AssignStmt:
				for _, to := range e.Lhs {
					taken[to] = true
				}
				for i, value := range e.Rhs[:min(len(e.Rhs), len(e.Lhs))] {
					if to, ok := e.Lhs[i].(*ast.Ident); ok && to.Obj != nil {
						held[to.Obj] = selectorOf(value, "Methods")
					}
				}
			case *ast.CallExpr:
				taken[e.Fun] = true
				switch fun := e.Fun.(type) {
				case *ast.Ident:
					// Of reflect, where the file imports all its names.
					if fun.Name == "StructOf" {
						lists[fun] = fun.Name
					}
					if fun.Name == "append" && len(e.Args) > 0 {
						taken[e.Args[0]] = true
					}
				case *ast.SelectorExpr:
					if at := packageOf(fun.X); at == "net/http" || at == "net/http/httptest" {
						for _, arg := range e.Args {
							taken[arg] = true
						}
					}
					switch fun.Sel.Name {
					case "MethodByName":
						if len(e.Args) > 0 {
							if text, ok := e.Args[0].(*ast.BasicLit); ok {
								name, _ := strconv.Unquote(text.Value)
								asks.names[name], other[fun] = true, true
							}
						}
					case "Method":
						if len(e.Args) == 1 && !isText(e.Args[0]) && reflected(fun.X) || ofReflect(fun.X) {
							lists[fun] = fun.Sel.Name
						}
					case "Methods":
						if len(e.Args) == 0 && reflected(fun.X) || ofReflect(fun.X) {
							lists[fun] = fun.Sel.Name
						}
					}
				}
			case *ast.TypeSpec:
				of := ast.Unparen(e.Type)
				_, pointer := of.(*ast.StarExpr)
				if fields, ok := of.(*ast.StructType); ok {
					declared[fields] = e.Name.Name
				} else if name := embeddedName(of); name != "?" && !pointer {
					if e.Assign.IsValid() {
						asks.sharers = append(asks.sharers, sharer{name: e.Name.Name, types: []string{name}})
					} else {
						asks.bases = append(asks.bases, name)
					}
				}
			case *ast.StructType:
				by := sharer{name: declared[e]}
				for _, field := range e.Fields.List {
					if len(field.Names) == 0 {
						by.types = append(by.types, embeddedName(field.Type))
					}
					for _, name := range field.Names {
						by.fields = append(by.fields, name.Name)
					}
				}
				if len(by.types) > 0 {
					asks.sharers = append(asks.sharers, by)
				}
			case *ast.CompositeLit:
				taken[e.Type] = true
			case *ast.SelectorExpr:
				taken[e.X] = true
				asks.selected[e.Sel.Name] = true
				other[selectorOf(e.X, "Methods")] = true
				if of, ok := e.X.(*ast.Ident); ok {
					members[of.Obj] = true
				}
				switch e.Sel.Name {
				case "NumMethod", "MethodByName", "StructOf":
					lists[e] = e.Sel.Name
				case "Method", "Methods":
					// Taken as a value. reflect.Method is a type.
					if !taken[e] && (ofReflect(e.X) || workspace && len(reflects) > 0 && reflected(e.X)) {
						lists[e] = e.Sel.Name
					}
				}
			}
			return true
		})
		for variable, call := range held {
			if members[variable] {
				other[call] = true
			}
		}
		by := map[string]bool{}
		for place, name := range lists {
			by[name] = by[name] || !other[place]
		}
		in := ""
		if fn, ok := decl.(*ast.FuncDecl); ok {
			in = funcName(fn)
		}
		for name, does := range by {
			if does {
				asks.listers = append(asks.listers, lister{in, name})
			}
		}
	}
	return asks
}

// certainNames are the names of the packages of the standard library that
// readMethodAsks asks for.
var certainNames = map[string]string{"net/http": "http", "net/http/httptest": "httptest", "reflect": "reflect"}

// has reports whether the file declares a method of a name, on whatever type.
func (a *methodAsks) has(method string) bool {
	for _, methods := range a.methods {
		if _, declared := methods[method]; declared {
			return true
		}
	}
	return a.names[method]
}

// declare notes the types and the method that a declaration declares.
func (a *methodAsks) declare(decl ast.Decl) {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		if d.Recv == nil || len(d.Recv.List) == 0 {
			return
		}
		receiver := typeName(d.Recv.List[0].Type)
		if a.methods[receiver] == nil {
			a.methods[receiver] = map[string]bool{}
		}
		_, a.methods[receiver][d.Name.Name] = ast.Unparen(d.Recv.List[0].Type).(*ast.StarExpr)
		if d.Type.TypeParams != nil {
			a.generic[receiver+"."+d.Name.Name] = true
		}
	case *ast.GenDecl:
		for _, spec := range d.Specs {
			if t, ok := spec.(*ast.TypeSpec); ok {
				a.types[t.Name.Name] = t.Type
				if t.Assign.IsValid() {
					a.aliases[t.Name.Name] = true
				}
			}
		}
	}
}

// embeddedName is the name of a type as a struct embeds it or an alias names
// it, without its pointer and its type arguments, and with a dot in place of
// its package's name; "?" for a type that is written out (typeName).
func embeddedName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return embeddedName(t.X)
	case *ast.IndexExpr:
		return embeddedName(t.X)
	case *ast.IndexListExpr:
		return embeddedName(t.X)
	case *ast.SelectorExpr:
		return "." + t.Sel.Name
	}
	return typeName(expr)
}

// selectorOf returns the selector of a call x.name(...), nil for any other
// expression.
func selectorOf(e ast.Expr, name string) *ast.SelectorExpr {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return nil
	}
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
		return sel
	}
	return nil
}

// isText reports whether an expression is known to be a text by what the file
// says of it: a string literal, a conversion to a string, or a name that is
// declared of that type or by such an expression.
func isText(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.BasicLit:
		return x.Kind == token.STRING
	case *ast.CallExpr:
		return isText(x.Fun)
	case *ast.Ident:
		if x.Obj == nil {
			return x.Name == "string"
		}
		switch by := x.Obj.Decl.(type) {
		case *ast.Field:
			return isText(by.Type)
		case *ast.ValueSpec:
			at := slices.IndexFunc(by.Names, func(n *ast.Ident) bool { return n.Obj == x.Obj })
			return isText(by.Type) || at < len(by.Values) && isText(by.Values[at])
		}
	}
	return false
}

// declaredType returns the type with which the file declares the parameter or
// the variable that an expression names, without its pointer; nil where it says
// none, and for any other expression.
func declaredType(e ast.Expr) (of ast.Expr) {
	if x, ok := e.(*ast.Ident); ok && x.Obj != nil {
		switch by := x.Obj.Decl.(type) {
		case *ast.Field:
			of = by.Type
		case *ast.ValueSpec:
			of = by.Type
		}
	}
	if pointer, ok := of.(*ast.StarExpr); ok {
		return pointer.X
	}
	return of
}

// onlyGained reports whether a method, "Type.Method", that only the new
// version of a file has is an exported one that is no change of its type
// (gain); a resolver that is nil or has no gain cannot tell, and says it is
// not. pointer tells a method of the type's pointer.
func (r *typeResolver) onlyGained(method string, pointer bool) bool {
	receiver, name, _ := strings.Cut(method, ".")
	return r != nil && r.gain != nil && ast.IsExported(name) && r.gain(receiver, name, pointer) == ""
}

// methodGain says why an exported method that a type of the package in dir
// gained is a change of the type; "" where it is none. pointer tells a
// method of the type's pointer. Of a package that no test binary links it is
// one, which reaches no test: nothing is read for it. The plan notes the
// reason, but for a type that the map's commit does not have: that did not
// gain its methods, it came with them.
func (s *selection) methodGain(dir, receiver, method string, pointer bool) string {
	if len(s.ix.linkers[dir]) == 0 {
		return "no test binary links the package"
	}
	st := s.standing()
	key := fmt.Sprint(dir, " ", receiver, ".", method, " ", pointer)
	why, known := st.whys[key]
	if !known {
		why = s.readGain(dir, receiver, method, pointer)
		st.whys[key] = why
	}
	if why != "" && s.in.Map.asked() != nil && s.declaredIn(dir, true)(receiver) {
		s.note("the type " + receiver + " of " + dir + " gained the method " + method + ", which is a change of the type: " + why)
	}
	return why
}

// readGain is methodGain, read anew. It is none where nothing asks for a
// method of that name; where code that selects a member of that name, if
// there is any, means the one it meant, since neither the type nor one that
// embeds it can have had it from a third; and where code that asks whether a
// type has any exported method gets the answer it got, since the type, and
// each that embeds it, had one that the new one leaves it. Of a type that
// only a landing brought it is one: whoever uses that does so since, and what
// else such a test does by now, as to list its methods, no record says.
func (s *selection) readGain(dir, receiver, method string, pointer bool) string {
	outside := s.askedOutside()
	switch {
	case outside.why != "":
		return outside.why
	case outside.names[folded(method)] != "":
		return outside.names[folded(method)]
	case outside.shares[receiver]:
		return "code outside the repository embeds a type of that name or gives it another"
	case outside.declares[receiver][method]:
		return "code outside the repository declared a method of that name already"
	}
	if _, why := s.standingFiles(); why != "" {
		return why
	}
	if why := s.askedFor(method); why != "" {
		return why
	}
	selects := slices.ContainsFunc(s.writersOf(method), func(w writer) bool { return w.how&asMember != 0 })
	g := s.gainerOf(dir, receiver)
	if g.why != "" {
		return g.why
	}
	if file := g.methods[method]; file != "" {
		return file + " declared a method of that name already"
	}
	plain := !slices.ContainsFunc(g.types, func(of ast.Expr) bool { return !s.plainType(of, dir, method) })
	// The new method of a pointer hides one that a value of the type had
	// from a type it embeds, and gives the value none.
	kept := &g.ofValue
	if pointer && plain {
		kept = &g.ofPointer
	}
	switch {
	case !g.declared:
		return "no Go file that was there and that the package is built from declares the type"
	case !s.sinceBase && slices.ContainsFunc(s.in.Since, func(c Change) bool { return path.Dir(c.Path) == dir }) && !s.declaredIn(dir, true)(receiver):
		return "a landing since the map's commit brought the type"
	case len(kept.names) == 0:
		return "the type had no exported method that a value of its kind has, and code may ask whether it has one"
	case selects && !plain:
		return "the type has members of others, and code that was there selects one of that name"
	}
	if !kept.read {
		kept.read = true
		for _, by := range g.sharers {
			if why := s.emptied(by, kept.names); why != "" {
				kept.why = why + ", and code may ask whether that has a method"
				break
			}
		}
	}
	return kept.why
}

// gainer is a type of a package that gains exported methods, as the standing
// files that may name it have it.
type gainer struct {
	// why says why any method that the type gains is a change of it.
	why string
	// methods are those that a file declared of it, with the file.
	methods map[string]string
	// types are how files declare it; declared says that one does which every
	// binary holds that links the package.
	types    []ast.Expr
	declared bool
	// ofValue are the exported methods that such files declare of a value of
	// it, and ofPointer those and the ones of its pointer.
	ofValue, ofPointer keptMethods
	// sharers are the types that embed it, and the others that are aliases.
	sharers []sharer
}

// keptMethods are exported methods that a type had and keeps when it gains
// another; why, once read, says why a type that embeds it may have had none of
// them or may have none now (emptied).
type keptMethods struct {
	names []string
	read  bool
	why   string
}

// gainerOf returns what the standing files say of a type of the package in
// dir, read at the first question.
func (s *selection) gainerOf(dir, receiver string) *gainer {
	st := s.standing()
	key := dir + " " + receiver
	if g, read := st.gainers[key]; read {
		return g
	}
	g := &gainer{methods: map[string]string{}}
	st.gainers[key] = g
	for _, f := range s.naming(dir, receiver) {
		asks, ok := f.asks()
		if !ok {
			g.why = f.path + " does not parse"
			return g
		}
		for _, by := range asks.sharers {
			if s.mayMean(f, by.types, dir, receiver) {
				by.dir = f.dir
				g.sharers = append(g.sharers, by)
			}
		}
		if f.dir != dir {
			continue
		}
		if asks.aliases[receiver] {
			g.why = "it is an alias, and code need not name it to hold a value of the type it stands for"
			return g
		}
		// An external test package, or a program that the build leaves out,
		// may declare another type of the name.
		everywhere := s.everywhere(f)
		if of, declares := asks.types[receiver]; declares {
			g.types, g.declared = append(g.types, of), g.declared || everywhere
		}
		for name, ofPointer := range asks.methods[receiver] {
			g.methods[name] = f.path
			if ast.IsExported(name) && everywhere && !asks.generic[receiver+"."+name] {
				g.ofPointer.names = append(g.ofPointer.names, name)
				if !ofPointer {
					g.ofValue.names = append(g.ofValue.names, name)
				}
			}
		}
	}
	return g
}

// mayMean reports whether one of the types that a file writes so (sharer)
// may mean the type that the package in dir declares under a name.
func (s *selection) mayMean(f *standingFile, types []string, dir, name string) bool {
	asks, _ := f.asks()
	as, imported := asks.imports[s.in.Config.ImportPath(dir)]
	return slices.Contains(types, name) && (f.dir == dir || as == ".") || slices.Contains(types, "."+name) && imported
}

// emptied says why a type that embeds the one that gained a method may have
// had no exported method, or may have none now; "" where it had one of had,
// which the embedded type keeps, and has it still. It has, where it embeds
// no other type, which could have a member of the same name, and does not
// hide them all by its own. A type that embeds it in turn, or is defined by
// it, is not followed. Nor can code have selected the name of the new method
// on such a type, but where it embeds a second one.
func (s *selection) emptied(by sharer, had []string) string {
	if len(by.types) > 1 {
		return "a struct embeds it beside another type"
	}
	hidden := map[string]bool{strings.TrimPrefix(by.types[0], "."): true}
	for _, field := range by.fields {
		hidden[field] = true
	}
	if by.name != "" {
		k := s.kinOf(by.dir, by.name)
		if k.why != "" {
			return k.why
		}
		maps.Copy(hidden, k.methods)
	}
	if !slices.ContainsFunc(had, func(name string) bool { return !hidden[name] }) {
		return "a struct embeds it and hides every exported method it had"
	}
	return ""
}

// kin is a type that embeds one which gains a method, and no other, or is
// another name of it: why says that a type is made of it in turn, and methods
// are those it declares itself.
type kin struct {
	why     string
	methods map[string]bool
}

// kinOf returns what the standing files and the code outside the repository
// say of such a type of the package in dir, read at the first question.
func (s *selection) kinOf(dir, name string) *kin {
	st := s.standing()
	key := dir + " " + name
	if k, read := st.kin[key]; read {
		return k
	}
	k := &kin{methods: map[string]bool{}}
	st.kin[key] = k
	outside := s.askedOutside()
	if outside.shares[name] {
		k.why = "code outside the repository embeds a type of the name " + name + ", which embeds it"
		return k
	}
	maps.Copy(k.methods, outside.declares[name])
	if !st.lookedFor(name) {
		// All that embed one of the types which seem to gain a method are
		// looked for in one scan.
		names := []string{name}
		for _, g := range st.gains {
			for _, by := range s.gainerOf(g.dir, g.receiver).sharers {
				names = append(names, by.name)
			}
		}
		st.look(names)
	}
	for _, f := range s.naming(dir, name) {
		asks, ok := f.asks()
		if !ok {
			k.why = f.path + " does not parse"
			return k
		}
		if s.mayMean(f, asks.bases, dir, name) || slices.ContainsFunc(asks.sharers, func(other sharer) bool { return s.mayMean(f, other.types, dir, name) }) {
			k.why = f.path + " makes a type of " + name + ", which embeds it or is another name of it"
			return k
		}
		if f.dir == dir {
			for method := range asks.methods[name] {
				k.methods[method] = true
			}
		}
	}
	return k
}

// everywhere reports whether every binary that linked the package of a file
// when the change came held it: one of a test file is in that of its own
// package alone, and a build constraint may leave a file out of all.
func (s *selection) everywhere(f *standingFile) bool {
	return f.known && !strings.HasSuffix(f.path, "_test.go") && s.in.Config.everyBuild(f.path, f.src)
}

// plainType reports whether a type declared so has no field, and can have no
// method, of a name but those it is declared with: it is a struct that embeds
// nothing and has no field of that name, or an array, a slice, a map, a
// channel, a function or a predeclared type, which have none. A type defined
// by another has the fields of that, and those may have methods.
func (s *selection) plainType(of ast.Expr, dir, name string) bool {
	switch t := ast.Unparen(of).(type) {
	case *ast.StructType:
		for _, field := range t.Fields.List {
			if len(field.Names) == 0 || slices.ContainsFunc(field.Names, func(n *ast.Ident) bool { return n.Name == name }) {
				return false
			}
		}
		return true
	case *ast.ArrayType, *ast.MapType, *ast.ChanType, *ast.FuncType:
		return true
	case *ast.Ident:
		return basicKeys[t.Name] && !s.declaredIn(dir, false)(t.Name)
	}
	return false
}

// outsideAsks is what the code outside the repository, and the code a
// generator writes, may ask of the methods of a type.
type outsideAsks struct {
	// why says why it may ask for any; "" where it may not.
	why string
	// names say of each method it may ask for by name, folded, why it may.
	names map[string]string
	// shares and declares are Methods.Shares and Methods.Declares, the
	// second by the type.
	shares   map[string]bool
	declares map[string]map[string]bool
}

// askedOutside returns what that code may ask for before the change and with
// it, read at the first question. The map says it of the map's commit. A
// landing since, or the change, may have changed a file by which it asks for
// more (keptCode.unsettles), or one that no rule of the config lists (unlisted);
// or a landing has named the method in the source of generated code. That
// the change itself names it in such a source counts only where a name went
// from one (named): a type that satisfies an interface of the generated code
// now, and needs the new method for it, satisfied the interface before the
// method came to both, unless the interface lost another.
func (s *selection) askedOutside() *outsideAsks {
	st := s.standing()
	if st.outside != nil {
		return st.outside
	}
	out := &outsideAsks{
		// The interface type error, which any code may use, is declared in no
		// file.
		names:  map[string]string{folded("Error"): "the interface type error has a method of that name"},
		shares: map[string]bool{}, declares: map[string]map[string]bool{},
	}
	st.outside = out
	cfg, asked := s.in.Config, s.in.Map.asked()
	if asked == nil {
		out.why = "the map does not say which methods the code outside the repository asks for"
		return out
	}
	for _, name := range asked.Names {
		out.names[folded(name)] = "code outside the repository may ask for a method of that name"
	}
	for _, name := range asked.Shares {
		out.shares[name] = true
	}
	for _, method := range asked.Declares {
		receiver, name, _ := strings.Cut(method, ".")
		if out.declares[receiver] == nil {
			out.declares[receiver] = map[string]bool{}
		}
		out.declares[receiver][name] = true
	}
	note := func(file string, text []byte) {
		for word := range words(text) {
			if word = folded(word); out.names[word] == "" {
				out.names[word] = file + ", from which code is generated, names it"
			}
		}
	}
	went := false
	var sources []string
	tree := &keptCode{m: s.in.Map, cfg: cfg, src: s.in.Source}
	for _, c := range slices.Concat(s.in.Since, s.in.Changes) {
		why := tree.unsettles(c.Path)
		if _, tool := cfg.toolOf(c.Path); why == "" && !tool && s.unlisted(c.Path) {
			why = "no rule of the config says what it reaches"
		}
		if why != "" {
			when := " changed: "
			if !st.changed[c.Path] {
				when = " changed since the map's commit: "
			}
			out.why = c.Path + when + why
			return out
		}
		if source, _ := cfg.CodeSource(c.Path); !source {
			continue
		}
		sources = append(sources, c.Path)
		texts, _ := s.found(c.Path)
		for _, text := range texts {
			if st.landed[c.Path] {
				note(c.Path, text)
			}
			went = went || !named(c.Path, text, s.in.Source.New(c.Path))
		}
	}
	if went {
		for _, file := range sources {
			note(file, s.in.Source.New(file))
		}
	}
	return out
}

// named reports whether all that a source of generated code named before is
// named there still, so that no interface type of the generated code lost a
// method: every statement of a .proto file stands in it, in its order and
// with its body, or every named query of an .sql file with its text, beside
// others that came.
func named(file string, before, after []byte) bool {
	if bytes.Equal(before, after) {
		return true
	}
	if strings.HasSuffix(file, ".proto") {
		// Of one that does not parse no statement is known.
		old, ok := protofile.Parse(before)
		updated, _ := protofile.Parse(after)
		return ok && stand(old.Statements, updated.Statements)
	}
	now := queries(after)
	for query := range queries(before) {
		if !now[query] {
			return false
		}
	}
	return true
}

// stand reports whether each of the statements of a .proto file stands among
// updated ones, in their order and each with its body, which may have more.
func stand(statements, updated []protofile.Statement) bool {
	for _, s := range updated {
		if len(statements) > 0 && slices.Equal(statements[0].Tokens, s.Tokens) && stand(statements[0].Body, s.Body) {
			statements = statements[1:]
		}
	}
	return len(statements) == 0
}

// queries returns the parts of an .sql file, each from the comment that names
// a query (sqlc) to the next, without its other comments and blank lines; the
// text before the first is one, and so is the whole file where none does.
func queries(src []byte) map[string]bool {
	parts := [][]string{nil}
	for line := range strings.Lines(string(src)) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "-- name:") {
			parts = append(parts, nil)
		} else if line == "" || strings.HasPrefix(line, "--") {
			continue
		}
		parts[len(parts)-1] = append(parts[len(parts)-1], line)
	}
	out := map[string]bool{}
	for _, part := range parts {
		if len(part) > 0 {
			out[strings.Join(part, "\n")] = true
		}
	}
	return out
}

// CodeSource reports whether file decides what a generator writes, and
// whether it names what that writes: a .proto and an .sql file do, any other
// file that the config says code is generated from (GeneratedFrom), or a
// config of sqlc, may not.
func (c *Config) CodeSource(file string) (source, named bool) {
	if strings.HasSuffix(file, ".proto") || strings.HasSuffix(file, ".sql") {
		return true, true
	}
	_, fixed := c.sqlcConfig(file)
	return fixed || c.sqlcFile(file) || c.GeneratedFrom(file), false
}

// gained picks the tests that the exported methods, each "Type.Method",
// which types of the package in dir gained in the file origin and which are
// no change of the types (methodGain) may reach: those that may see one all
// the same (methodReaders), as a change of the types reaches them, and one
// that compiles the package with them. That is the cheapest test of the
// package; where it has none, the cheapest whose binary links it. A package
// of another module that has tests is compiled where that one is tested. Of a
// landing (sinceBase) nobody need compile it again: the question is whose
// record is older than its code, and a method that a test cannot see leaves
// its record as good as it was. A test whose record is older than its code may
// see one by now though its record says nothing of it: the types reach those
// tests as a changed type does, once it is known which they are (stale).
func (s *selection) gained(dir, pkg string, methods []string, origin string) bool {
	if len(methods) == 0 {
		return false
	}
	var types, names []string
	for _, method := range methods {
		receiver, name, _ := strings.Cut(method, ".")
		types, names = append(types, receiver), append(names, name)
		s.note(origin + " adds the method " + method + ": no code that was there can ask for it by its name, so what names the type is picked for it only where a test may list the type's methods")
	}
	if !s.sinceBase {
		s.gainers = append(s.gainers, changedNames{dir: dir, pkg: pkg, file: origin, names: types})
	}
	reached := s.usersWhoList(dir, pkg, types, names, origin+" (a new method, for a test that may list the methods of a type or render a template that names it)")
	if s.sinceBase {
		return reached
	}
	at := s.cheapest(s.testsIn(dir))
	if at < 0 && (strings.HasPrefix(dir+"/", s.in.Map.Module+"/") || !s.testedThere(dir)) {
		at = s.cheapest(s.ix.linkers[dir])
	}
	if at < 0 {
		return reached
	}
	return s.pick(at, "the cheapest test that compiles the package "+dir+", to which "+origin+" adds "+strings.Join(methods, ", "))
}

// usersWhoList picks those of the users of some types of the package in dir that
// may see methods of the given names on them though nothing asks for one of that
// name (methodReaders): all of the users where nobody can tell which may.
func (s *selection) usersWhoList(dir, pkg string, types, methods []string, origin string) (reached bool) {
	why := s.askedOutside().why
	if why == "" {
		_, why = s.standingFiles()
	}
	if why != "" {
		return s.users(dir, pkg, types, nil, origin+": "+why)
	}
	if readers := s.methodReaders(methods); readers != nil {
		spread, notes := s.spread, s.notes
		s.spread, s.within = map[string]bool{}, readers
		reached = s.users(dir, pkg, types, nil, origin)
		s.spread, s.within, s.notes = spread, nil, notes
	}
	return reached
}

// testedThere reports whether a test file of the package in dir declares a
// test of the build whose tests count (Config.Built).
func (s *selection) testedThere(dir string) bool {
	st := s.standing()
	tested, asked := st.tested[dir]
	if !asked {
		tested = slices.ContainsFunc(s.in.Source.TestFiles(dir), func(file string) bool {
			src := s.in.Source.New(file)
			return s.in.Config.Built(file, src) && len(TestsOf(src)) > 0
		})
		st.tested[dir] = tested
	}
	return tested
}

// testsIn returns the recorded tests of the package in dir.
func (s *selection) testsIn(dir string) []int {
	var tests []int
	for at, t := range s.in.Map.Tests {
		if t.Package == dir {
			tests = append(tests, at)
		}
	}
	return tests
}

// readerSet is a set of tests to which picks are held (selection.within):
// those that may see one of the methods. Others may turn out to be among them
// (openers); links says of a package whether any such test may run code of it,
// once somebody asked (readable). withheld are those that are among them at a
// wider level alone: what would pick one is withheld (pickAs).
type readerSet struct {
	methods  []string
	tests    map[int]bool
	withheld map[int]bool
	links    map[string]bool
}

// readable reports whether a test that the picks are held to, or may be, runs
// code of the package in dir: its binary links it, or its record says so.
func (s *selection) readable(dir string) bool {
	links, asked := s.within.links[dir]
	if !asked {
		openers := s.standing().openers
		may := func(at int) bool { return s.within.tests[at] || s.within.withheld[at] || openers[at] }
		links = slices.ContainsFunc(s.ix.linkers[dir], may) || slices.ContainsFunc(s.ix.pastLinkers(dir), may)
		s.within.links[dir] = links
	}
	return links
}

// methodReaders returns the tests that may see a method of one of the given
// names that a type gains though nothing asks for one of that name: those
// that may list the methods of any type (listers), and those that may render
// a template with a text that names it after a dot (renderers). It is nil
// where there is none, nor any that may turn out to be one.
func (s *selection) methodReaders(methods []string) *readerSet {
	st := s.standing()
	if st.listers == nil {
		st.listers, st.mayList = s.listers()
	}
	r := &readerSet{methods: methods, tests: maps.Clone(st.listers), links: map[string]bool{}}
	if s.narrowed(RuleSometimes, levelFunction) {
		r.withheld = st.mayList
	} else {
		maps.Copy(r.tests, st.mayList)
	}
	for _, method := range methods {
		for _, at := range s.renderers(method) {
			r.tests[at] = true
		}
	}
	if len(r.tests)+len(r.withheld)+len(st.openers) == 0 {
		return nil
	}
	return r
}

// linking returns the tests whose binary may link the package in dir: every
// one for a package the map does not know.
func (s *selection) linking(dir string) []int {
	if _, known := s.in.Map.Packages[dir]; known {
		return s.ix.linkers[dir]
	}
	all := make([]int, len(s.in.Map.Tests))
	for at := range all {
		all[at] = at
	}
	return all
}

// listingNames are the names by which a file finds the methods of a type
// without naming one (readMethodAsks).
var listingNames = []string{"NumMethod", "Method", "Methods", "MethodByName", "StructOf"}

// listers returns the tests that may list the methods of a type: by code of
// the workspace that they, or the holder of their package, executed or may
// have, that runs when their binary starts or that lies in their package's
// test files; or by a package outside it that their binary links. may are others
// that may by a function alone which a test executed only sometimes and that went
// (Test.LostSometimes): they are among them unless the level is
// sometimes=function.
func (s *selection) listers() (tests, may map[int]bool) {
	tests, may = map[int]bool{}, map[int]bool{}
	add := func(more []int) {
		for _, at := range more {
			tests[at] = true
		}
	}
	for at, t := range s.in.Map.Tests {
		paths, known := s.ix.linked[t.Package]
		if !known || slices.ContainsFunc(s.in.Map.Methods.Listers, func(importPath string) bool { return paths[importPath] }) {
			tests[at] = true
		}
	}
	files := map[*standingFile]bool{}
	for _, name := range listingNames {
		for _, w := range s.writersOf(name) {
			how := inCode
			if (name == "Method" || name == "Methods") && !bytes.Contains(w.src, []byte("reflect")) {
				// Many a file has a field of the name.
				how = asCall
			}
			if w.how&how != 0 {
				files[w.standingFile] = true
			}
		}
	}
	for f := range files {
		asks, ok := f.asks()
		if !ok {
			add(s.linking(f.dir))
			continue
		}
		test := strings.HasSuffix(f.path, "_test.go")
		for _, l := range asks.listers {
			at, recorded := s.ix.place[FuncKey(f.path, l.fn)]
			own, isTest := s.place[f.dir+" "+l.fn]
			// It may be what a test executes of the package under another name
			// now (Test.Lost); and what it found in the process that holds the
			// fixture of a package may lie in that (Holder).
			for _, lost := range s.ix.lost[f.dir] {
				if s.in.Map.Tests[lost].lostForSure(f.dir) {
					tests[lost] = true
				} else {
					may[lost] = true
				}
			}
			for _, h := range s.in.Map.Holders {
				if recorded && slices.Contains(h.Executed, at) || slices.Contains(h.Lost, f.dir) {
					add(s.testsIn(h.Package))
				}
			}
			switch {
			case test && isTest:
				tests[own] = true
			case test:
				add(s.testsIn(f.dir))
			case !recorded || l.fn == "init":
				add(s.linking(f.dir))
			case s.ix.sometimes[at]:
				add(s.ix.testsOf(f.dir))
			default:
				add(s.ix.byFunc[at])
			}
		}
	}
	return tests, may
}

// askedFor says which file of the workspace may ask for a method of that name,
// "" where none does.
func (s *selection) askedFor(method string) string {
	const asks = " asks for a method of that name, by an interface type or by reflection"
	for _, w := range s.writersOf(method) {
		if w.how&asHead == 0 {
			continue
		}
		read, ok := w.asks()
		if !ok {
			return w.path + " does not parse"
		}
		if read.names[method] {
			return w.path + asks
		}
	}
	if file := s.lookedUp()[method]; file != "" {
		return file + asks
	}
	return ""
}

// lookedUp returns the methods that a file of the workspace may ask a value
// for by reflection, each with the file.
func (s *selection) lookedUp() map[string]string {
	st := s.standing()
	if st.lookedUp == nil {
		st.lookedUp = map[string]string{}
		for _, w := range s.writersOf("MethodByName") {
			asks, _ := w.asks()
			for name := range asks.names {
				st.lookedUp[name] = w.path
			}
		}
	}
	return st.lookedUp
}
