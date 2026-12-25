// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"cmp"
	"container/heap"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
)

// The order that the packages of a test binary start in, worked out as the
// linker does it (startorder.go says how) for the tree before the change and
// for the one after it. Most of what waits for a package with another import
// starts after the same packages as before, though movers counts all of it.
// Where the packages that act at start do so in one order in both trees, no
// test can tell the trees apart by it (inOrder).
//
// Only a package whose imports or whose place changed, and what waits for it,
// can change places, with each other or with another package. All others wait
// for the same as before, and among them the linker picks as it did. So
// what a package does at start is asked only of those that changed places
// against another (turned).
//
// A package has a place in the order where something of its own runs at start,
// or where one that it imports has a place (cmd/compile/internal/pkginit).
// Of a value the source does not always show whether the compiler lays it out
// or makes it at start. A package with such a value alone may have a place
// (mayPlace), and the order is worked out with all of these in it. Without one
// of them, a package that waits for it is ready at the same point where another
// is the last that it waits for. Where one of them is that last, the package
// may start earlier than worked out, and so may what waits for it last in turn:
// these are in doubt. All others start in the order worked out, whichever of
// the first have no place, for each is ready once another of them has started,
// and what is in doubt can only have started sooner. So the order is told where
// nothing in doubt acts at start.
//
// What a generated package imports is known in part where something that it is
// generated from changed: what it surely does, and what it may import beside
// (generatedstart.go). The order is worked out by the first alone, and holds
// whichever of the others it imports, as long as each of these that has a place
// starts before the package there (maySettle). For give the package one more
// import, of one that starts before it. It is ready later than it was, but by the
// step at which it was taken it is ready, for the new import has started by then,
// and in no step before that was it the one taken, ready or not. So each step
// takes the package that it took, and what was asked still holds for the next
// import and for the next package. One that is in doubt may start earlier than
// that step, and then nothing is told.
//
// Such a package may bring another to the binary by what the change made of its
// sources, or be all that linked it. No file of the tree shows that, so that no
// rule judges what that one does at start. Where it acts, nothing is told either
// (madeOtherwise).
//
// The order is not told, and movers judges the change, where nothing shows what a
// package imports: a file does not parse, the source reads nothing outside the
// workspace or has a package of another module not at hand, or the package is
// generated code of which the map does not say it (generatedStarter). Nor is it
// where the map does not say what the binary links: it has no list, or that of
// another program, or a landing since may have moved the versions of modules
// (decidesLinks). What a landing had a package import is read in the tree
// (linkedIn).
//
// The map names the packages of the standard library that the Go of the
// recording linked. The Go at hand, which builds the tests that a plan picks,
// may be another release that has none of one of them: that one is left out in
// both trees (otherRelease), and what the others import is read there as it is.
//
// A workspace has many test binaries that link mostly the same packages. So
// what a tree holds of a package is looked up and read once, whatever the number
// of binaries that link it (startOf, packageAt).
//
// What the runtime waits for starts before everything else, by a list of its
// own, so that none of it changes places with another package.

// placing says whether a package has a place in the order the packages start
// in.
type placing int8

const (
	unplaced placing = iota
	mayPlace
	placed
)

// testBuild is one way in which the tests may be built.
type testBuild struct {
	tags []string
	cgo  bool
}

// testBuilds returns the ways in which the tests may be built (Config.testBuilds),
// worked out once for the plan.
func (s *selection) testBuilds() []testBuild {
	if s.start.builds == nil {
		s.start.builds = s.in.Config.testBuilds()
	}
	return s.start.builds
}

// testBuilds returns the ways in which the tests may be built for the system
// they run on: each pass, with the race detector and without it, and with cgo
// and without it where the config does not say (OutsideSource).
func (c *Config) testBuilds() []testBuild {
	plain, passes := c.Build.Tags, [][]string{nil}
	if c.variant != "" {
		// Build.Tags hold that variant's too.
		plain = c.plain
	}
	for _, v := range c.Variants {
		passes = append(passes, v.Tags)
	}
	cgo := []bool{false, true}
	if c.Build.Constraints == ConstraintsGate {
		cgo = []bool{c.Build.Cgo}
	}
	var builds []testBuild
	for _, pass := range passes {
		for _, race := range [][]string{nil, {"race"}} {
			for _, on := range cgo {
				builds = append(builds, testBuild{tags: slices.Concat(plain, pass, race), cgo: on})
			}
		}
	}
	return builds
}

// testPart says which files of a directory make a package of a test binary: the
// package's own, those with the test files of the package under test, or the
// ones of its external test package.
type testPart int8

const (
	ownFiles testPart = iota
	withTests
	externalTests
)

// starterKey names a package of a test binary in one tree (starterOf).
type starterKey struct {
	tree, dir string
	part      testPart
}

// starter is what the linker's order asks of one version of a package, and why
// that cannot be told, "" where it can.
type starter struct {
	starterKey
	old bool
	// builds are what each build of testBuilds has of it, or what they all have
	// alike.
	builds []*builtStarter
	why    string
	// sources are the files that a package of generated code is made from and that
	// are others in the tree than at the map's commit (madeCode).
	sources []string
}

// builtStarter is a package as one build has it: its files, what they import,
// and whether what they hold themselves gives it a place, read at the first
// question. maybe is what one of generated code may import beside.
type builtStarter struct {
	files, imports []string
	maybe          []string
	own            placing
	read           bool
}

// in returns the package as the build at place at has it.
func (p *starter) in(at int) *builtStarter {
	if len(p.builds) == 1 {
		at = 0
	}
	return p.builds[at]
}

// starterOf reads the package of the files part of dir, in the tree before the
// change where old is set.
func (s *selection) starterOf(dir string, part testPart, old bool) *starter {
	// What generated code imports hangs on files that are no Go files.
	old = old && (s.goChanged(dir) || s.in.Config.GeneratedDir(dir))
	key := starterKey{tree: s.treeName(old), dir: dir, part: part}
	if p, ok := s.start.starters[key]; ok {
		return p
	}
	p := s.readStarter(key, old)
	s.start.starters[key] = p
	return p
}

// readStarter is starterOf's reading.
func (s *selection) readStarter(key starterKey, old bool) *starter {
	p := &starter{starterKey: key, old: old, builds: []*builtStarter{{}}}
	if s.in.Config.GeneratedDir(key.dir) {
		s.generatedStarter(p)
		return p
	}
	var files []string
	if key.part != externalTests {
		files = s.filesAtMap(key.dir, false)
	}
	if key.part != ownFiles {
		files = append(files, s.testFilesOf(key.dir, key.part == externalTests, old)...)
	}
	builds, read := s.testBuilds(), s.reader(old)
	held, imports := make([][]string, len(builds)), map[string][]string{}
	alike := true
	for _, file := range files {
		src := read(file)
		if src == nil {
			continue
		}
		specs, ok := importSpecs(src)
		name := path.Base(strings.TrimSuffix(file, "_test.go"))
		everywhere := ok && !importsPath(specs, "C") && !strings.Contains(name, "_") && !strings.HasPrefix(name, ".") && !bytes.Contains(src, []byte("+build")) && !bytes.Contains(src, []byte("go:build"))
		some := false
		for at, build := range builds {
			if everywhere || buildHolds(file, src, build.cgo, build.tags) {
				held[at], some = append(held[at], file), true
			}
		}
		if some && !ok {
			p.why = file + " does not parse"
			return p
		}
		imports[file] = importedBy(key.dir, specs)
	}
	for _, files := range held[1:] {
		alike = alike && slices.Equal(files, held[0])
	}
	if alike {
		held = held[:1]
	}
	p.builds = p.builds[:0]
	for _, files := range held {
		all := map[string]bool{}
		for _, file := range files {
			for _, importPath := range imports[file] {
				all[importPath] = true
			}
		}
		p.builds = append(p.builds, &builtStarter{files: files, imports: sortedKeys(all)})
	}
	return p
}

// importedBy returns the import paths that a file of the package in dir has its
// package wait for. unsafe holds no code. The standard library has copies of its
// own of other modules' packages. A file that uses cgo is compiled with one that
// imports what the calls need, but for the packages that these are made of.
func importedBy(dir string, specs []importSpec) []string {
	var paths []string
	std := outsidePath(dir) && !domain(dir[1:])
	for _, spec := range specs {
		switch {
		case spec.path == "unsafe":
		case spec.path == "C":
			if !std || !strings.HasPrefix(dir, "/runtime/") {
				paths = append(paths, "runtime/cgo", "syscall")
			}
		case std && domain(spec.path):
			paths = append(paths, "vendor/"+spec.path)
		default:
			paths = append(paths, spec.path)
		}
	}
	return paths
}

// ownPlace says whether what the files of a package hold gives it a place in
// one build, whatever it imports.
func (s *selection) ownPlace(p *starter, at int) placing {
	built := p.in(at)
	if !built.read {
		built.own, built.read = s.readPlace(p, built.files), true
	}
	return built.own
}

// readPlace is ownPlace's reading: an init function that the compiler keeps
// (keptInit, keeps) gives a package its place, and so does a variable whose value
// is always made at start (made). The runtime always has one.
func (s *selection) readPlace(p *starter, files []string) placing {
	if p.dir == "/runtime" {
		return placed
	}
	place, names := unplaced, s.laidIn(p.dir, p.old)
	for _, file := range files {
		tree, err := s.read.syntax.parse(s.reader(p.old)(file))
		if err != nil {
			return mayPlace
		}
		scope := laidScope{s: s, old: p.old, names: names, imports: tree.Imports}
		for _, spec := range tree.Imports {
			if spec.Path.Value == `"C"` {
				place = mayPlace
			}
		}
		for _, decl := range tree.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || fn.Name.Name != "init" {
				continue
			}
			if keptInit(fn) || scope.keeps(fn) {
				return placed
			}
			if fn.Body == nil || len(fn.Body.List) > 0 {
				place = mayPlace
			}
		}
		for _, value := range valued(tree) {
			for i, e := range value.Values {
				blank := i < len(value.Names) && value.Names[i].Name == "_"
				if !blank && scope.made(e) {
					return placed
				}
				// The code of FIPS 140 holds no address that the linker fills in.
				if strings.HasPrefix(p.dir, "/crypto/internal/fips140") || !scope.laid(e, laidType{}) && !(blank && scope.dropped(e)) {
					place = mayPlace
				}
			}
		}
	}
	return place
}

// laidKind says what a name of a package is to a value that holds it: a
// constant, a function, a type, a variable, or another name. One that the files
// of the package declare as more than one of them is another.
type laidKind int8

const (
	laidNone laidKind = iota
	laidConstant
	laidFunction
	laidNamed
	laidVariable
	laidOther
)

// laidNames are the names that the files of a package declare, of any build,
// each with its kind, and the types that one of them alone declares.
type laidNames struct {
	kinds map[string]laidKind
	types map[string]ast.Expr
}

// laidIn returns the laidNames of the package in dir, in the tree before the
// change where old is set.
func (s *selection) laidIn(dir string, old bool) *laidNames {
	old = old && s.goChanged(dir)
	key := s.treeName(old) + " " + dir
	if names, ok := s.start.laid[key]; ok {
		return names
	}
	names := &laidNames{kinds: map[string]laidKind{}, types: map[string]ast.Expr{}}
	for _, file := range slices.Concat(s.filesAtMap(dir, false), s.filesAtMap(dir, true)) {
		if src := s.reader(old)(file); src != nil {
			if tree, err := s.read.syntax.parse(src); err == nil {
				names.add(tree)
			}
		}
	}
	s.start.laid[key] = names
	return names
}

// add adds what a file declares.
func (n *laidNames) add(file *ast.File) {
	note := func(name string, kind laidKind) {
		if was := n.kinds[name]; was != laidNone && (was != kind || kind == laidNamed) {
			kind = laidOther
		}
		n.kinds[name] = kind
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			switch {
			case d.Recv != nil:
			case d.Type.TypeParams != nil:
				note(d.Name.Name, laidOther)
			default:
				note(d.Name.Name, laidFunction)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					n.types[spec.Name.Name] = spec.Type
					if spec.TypeParams != nil {
						note(spec.Name.Name, laidOther)
						continue
					}
					note(spec.Name.Name, laidNamed)
				case *ast.ValueSpec:
					kind := laidVariable
					if d.Tok == token.CONST {
						kind = laidConstant
					}
					for _, name := range spec.Names {
						note(name.Name, kind)
					}
				}
			}
		}
	}
}

// laidScope is where the names of an expression are looked up: a file of a
// package, in the tree before the change where old is set.
type laidScope struct {
	s       *selection
	old     bool
	names   *laidNames
	imports []*ast.ImportSpec
}

// laidType is a type as the source of a package writes it.
type laidType struct {
	of ast.Expr
	in *laidNames
}

// laid reports whether the compiler surely lays out a value in the binary's
// data, as laidOut does, but that it knows the names of the packages: what is
// made of constants, of functions, and of arrays, slices and structs that hold
// nothing else, and the address of one
// (cmd/compile/internal/staticinit, StaticAssign). of is the type that a
// composite literal without one has.
func (c laidScope) laid(e ast.Expr, of laidType) bool {
	if c.constant(e) || c.isNil(e) || c.kindOf(e) == laidFunction {
		return true
	}
	switch x := e.(type) {
	case *ast.FuncLit:
		return true
	case *ast.ParenExpr:
		return c.laid(x.X, of)
	case *ast.UnaryExpr:
		_, literal := x.X.(*ast.CompositeLit)
		return x.Op == token.AND && literal && c.laid(x.X, laidType{})
	case *ast.CallExpr:
		// (*T)(nil), as a check that *T has the methods of an interface.
		held, ok := x.Fun.(*ast.ParenExpr)
		if !ok || len(x.Args) != 1 {
			return false
		}
		_, pointer := held.X.(*ast.StarExpr)
		return pointer && c.isNil(x.Args[0])
	case *ast.CompositeLit:
		if x.Type != nil {
			of = laidType{of: x.Type, in: c.names}
			if selector, ok := x.Type.(*ast.SelectorExpr); ok {
				of = laidType{of: selector.Sel, in: c.imported(selector)}
			}
		}
		return c.laidLiteral(x, of)
	}
	return false
}

// dropped reports whether the compiler surely drops a value that no variable
// holds: a literal of whatever type, or its address, of what it lays out.
func (c laidScope) dropped(e ast.Expr) bool {
	if address, ok := e.(*ast.UnaryExpr); ok && address.Op == token.AND {
		e = address.X
	}
	literal, ok := e.(*ast.CompositeLit)
	return ok && !slices.ContainsFunc(literal.Elts, func(e ast.Expr) bool {
		if at, ok := e.(*ast.KeyValueExpr); ok {
			e = at.Value
		}
		return !c.laid(e, laidType{})
	})
}

// made reports whether the compiler surely makes a value at start: a map, and
// what reads a variable of another package, which staticinit copies in no case.
func (c laidScope) made(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.CompositeLit:
		_, held := x.Type.(*ast.MapType)
		return held
	case *ast.SelectorExpr:
		return c.kindOf(x) == laidVariable || c.made(x.X)
	case *ast.ParenExpr:
		return c.made(x.X)
	case *ast.UnaryExpr:
		return x.Op != token.AND && c.made(x.X)
	case *ast.BinaryExpr:
		return c.made(x.X) && c.made(x.Y)
	}
	return false
}

// keeps reports whether an init function starts with a condition that is made
// at start and that decides about what keptInit counts: the compiler can cut
// neither.
func (c laidScope) keeps(fn *ast.FuncDecl) bool {
	if fn.Body == nil || len(fn.Body.List) == 0 {
		return false
	}
	first, ok := fn.Body.List[0].(*ast.IfStmt)
	return ok && first.Init == nil && c.made(first.Cond) && keptInit(&ast.FuncDecl{Body: first.Body})
}

// laidLiteral is laid for a composite literal of a type.
func (c laidScope) laidLiteral(literal *ast.CompositeLit, of laidType) bool {
	if star, ok := of.of.(*ast.StarExpr); ok {
		// An element of a slice of pointers, written without its &T.
		of.of = star.X
	}
	of = of.under()
	var element laidType
	switch t := of.of.(type) {
	case *ast.StructType:
	case *ast.ArrayType:
		element = laidType{of: t.Elt, in: of.in}
	default:
		return false
	}
	return !slices.ContainsFunc(literal.Elts, func(e ast.Expr) bool {
		if at, ok := e.(*ast.KeyValueExpr); ok {
			e = at.Value
		}
		return !c.laid(e, element)
	})
}

// under returns the type that a named one stands for in its own package, the
// zero laidType where that cannot be told.
func (t laidType) under() laidType {
	// A type that stands for itself does not compile.
	for range 10 {
		name, ok := t.of.(*ast.Ident)
		if !ok {
			return t
		}
		if t.in == nil || t.in.kinds[name.Name] != laidNamed {
			return laidType{}
		}
		t.of = t.in.types[name.Name]
	}
	return laidType{}
}

// constant reports whether an expression is a constant: a literal, the name of
// one, what operators make of these, and a conversion of one to a string, a
// number or a boolean.
func (c laidScope) constant(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		return c.kindOf(x) == laidConstant || c.names.kinds[x.Name] == laidNone && (x.Name == "true" || x.Name == "false")
	case *ast.SelectorExpr:
		return c.kindOf(x) == laidConstant
	case *ast.ParenExpr:
		return c.constant(x.X)
	case *ast.UnaryExpr:
		return x.Op != token.AND && x.Op != token.ARROW && c.constant(x.X)
	case *ast.BinaryExpr:
		return c.constant(x.X) && c.constant(x.Y)
	case *ast.CallExpr:
		return len(x.Args) == 1 && c.basic(x.Fun) && c.constant(x.Args[0])
	}
	return false
}

// isNil reports whether an expression is the language's nil.
func (c laidScope) isNil(e ast.Expr) bool {
	name, ok := e.(*ast.Ident)
	return ok && name.Name == "nil" && c.names.kinds["nil"] == laidNone
}

// basic reports whether an expression names one of the language's own strings,
// numbers and booleans, or a type of the package that stands for one.
func (c laidScope) basic(e ast.Expr) bool {
	for range 10 {
		name, ok := e.(*ast.Ident)
		if !ok {
			return false
		}
		switch c.names.kinds[name.Name] {
		case laidNone:
			return basicType(name)
		case laidNamed:
			e = c.names.types[name.Name]
		default:
			return false
		}
	}
	return false
}

// kindOf returns the kind of a name of the package, or of another that the file
// imports; undeclared for any other expression, and where it cannot be told.
func (c laidScope) kindOf(e ast.Expr) laidKind {
	switch x := e.(type) {
	case *ast.Ident:
		return c.names.kinds[x.Name]
	case *ast.SelectorExpr:
		if names := c.imported(x); names != nil {
			return names.kinds[x.Sel.Name]
		}
	}
	return laidNone
}

// imported returns the names of the package that a selector names one of; nil
// where that cannot be told.
func (c laidScope) imported(x *ast.SelectorExpr) *laidNames {
	q, ok := x.X.(*ast.Ident)
	if !ok || c.names.kinds[q.Name] != laidNone {
		return nil
	}
	for _, spec := range c.imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || spec.Name != nil && spec.Name.Name != q.Name {
			continue
		}
		dir, ok := c.s.packageAt(importPath)
		if ok && (spec.Name != nil || c.s.clauseOf(dir, false) == q.Name) {
			return c.s.laidIn(dir, c.old)
		}
	}
	return nil
}

// linkedPackages are the packages of a test binary in one tree, by their import
// paths, and why they cannot be told, "" where they can.
type linkedPackages struct {
	packages map[string]*starter
	why      string
	// broken are the builds, by their places in testBuilds, that no pass of the
	// tests was recorded in: a package that the binary linked then, and that no
	// landing touched, imports in one what the binary did not link.
	broken []bool
}

// startAt is what a tree holds of a package that test binaries link, whichever
// binary it is: the starter, or why that cannot be told; neither where the tree
// has none of the package, so that no build links it.
type startAt struct {
	*starter
	why string
}

// startOf returns the startAt of the package at an import path, in the tree
// before the change where old is set. What the test files of a package make of
// it is for its own binary to ask (linkedIn).
func (s *selection) startOf(importPath string, old bool) startAt {
	key := s.treeName(old) + " " + importPath
	at, ok := s.start.starts[key]
	if !ok {
		at = s.readStartOf(importPath, old)
		s.start.starts[key] = at
	}
	return at
}

// readStartOf is startOf's reading.
func (s *selection) readStartOf(importPath string, old bool) startAt {
	dir, ok := s.packageAt(importPath)
	// A build without cgo makes nothing of runtime/cgo, so that a source which
	// also has one with it cannot tell what that package links in each. The files
	// say what it imports.
	if !ok && (dir == "" || !s.hasGo(dir)) {
		if s.otherRelease(importPath) {
			return startAt{}
		}
		return startAt{why: "what " + importPath + " imports cannot be told"}
	}
	p := s.starterOf(dir, ownFiles, old)
	switch {
	case p.why != "":
		return startAt{why: p.why}
	case p.held():
		return startAt{starter: p}
	case s.goChanged(dir) || s.otherRelease(importPath):
		return startAt{}
	}
	return startAt{why: dir + " has no Go file in the tree"}
}

// otherRelease reports whether a package that is not at hand is one of the
// standard library that the Go at hand does not have: that Go answers for the
// testing package, which waits for most of its library.
func (s *selection) otherRelease(importPath string) bool {
	if _, ok := s.in.Config.PackageDir(importPath); ok || domain(importPath) {
		return false
	}
	dir, ok := s.packageAt("testing")
	return ok && s.hasGo(dir)
}

// held reports whether some build has a file of the package.
func (p *starter) held() bool {
	return slices.ContainsFunc(p.builds, func(b *builtStarter) bool { return len(b.files) > 0 })
}

// linkedIn returns the packages that the test binary of the package binary
// links in the tree before the change or, where was holds those, in the one
// after it: what the map lists, and what these import. What the binary links no
// more does no harm there, for nothing in it waits for that.
//
// Before the change a package may import what the list does not hold. A landing
// since the map's commit had it do so where it changed a Go file of the package,
// or a source that it is generated from, or where the package is not on the list
// itself, for a landing brought it. The binary then links what it imports. Any
// other package does so in a build that nobody recorded (broken).
func (s *selection) linkedIn(binary string, was *linkedPackages) linkedPackages {
	own, listed, old := s.in.Config.ImportPath(binary), s.ix.linked[binary], was == nil
	out := linkedPackages{packages: map[string]*starter{}, broken: make([]bool, len(s.testBuilds()))}
	queue := []string{own, own + "_test"}
	if old {
		queue = append(queue, sortedKeys(listed)...)
	} else {
		copy(out.broken, was.broken)
		queue = append(queue, sortedKeys(mapKeys(was.packages))...)
	}
	seen := map[string]bool{"unsafe": true}
	for ; len(queue) > 0; queue = queue[1:] {
		importPath := queue[0]
		if seen[importPath] {
			continue
		}
		seen[importPath] = true
		var p *starter
		tested := importPath == own || importPath == own+"_test"
		if tested {
			part := withTests
			if importPath != own {
				part = externalTests
			}
			if p = s.starterOf(binary, part, old); p.why != "" {
				out.why = p.why
				return out
			}
			if !p.held() {
				continue
			}
		} else {
			at := s.startOf(importPath, old)
			if at.why != "" {
				out.why = at.why
				return out
			}
			if p = at.starter; p == nil {
				continue
			}
		}
		out.packages[importPath] = p
		follows := !old || outsidePath(p.dir) || !tested && !listed[importPath] || len(p.sources) > 0 || s.landedGo(p.dir, tested)
		for at, built := range p.builds {
			for _, imported := range built.imports {
				if !follows && !listed[imported] {
					out.breaks(p, at)
				} else if !seen[imported] {
					queue = append(queue, imported)
				}
			}
		}
	}
	return out
}

// breaks notes that no pass was recorded in the build at place at of those that
// a package differs in, or in any where they have it alike.
func (l *linkedPackages) breaks(p *starter, at int) {
	for build := range l.broken {
		l.broken[build] = l.broken[build] || build == at || len(p.builds) == 1
	}
}

// node is a package in the order of one build of a binary.
type node struct {
	*starter
	importPath, key string
	// waits are the packages it imports, once the order is worked out those
	// that have a place or may, and users those that import it.
	waits, users []*node
	place        placing
	// rank is its place by the key, left how many it still waits for, and at
	// its place in the order.
	rank, left, at int
	// doubt says that it may start earlier than there.
	doubt bool
}

// schedule returns the packages of a binary in the order that the linker starts
// them in for the build at place at, but for those without a place. ok is false
// where a package imports one that the build has no file of.
func (s *selection) schedule(linked linkedPackages, at int) (order []*node, ok bool) {
	byPath, nodes := map[string]*node{}, []*node{}
	for importPath, p := range linked.packages {
		if len(p.in(at).files) > 0 {
			n := &node{starter: p, importPath: importPath, key: s.keyOf(importPath)}
			byPath[importPath], nodes = n, append(nodes, n)
		}
	}
	slices.SortFunc(nodes, func(a, b *node) int { return strings.Compare(a.key, b.key) })
	var sorted []*node
	for rank, n := range nodes {
		n.rank = rank
		for _, imported := range n.in(at).imports {
			on := byPath[imported]
			if on == nil {
				return nil, false
			}
			n.waits, on.users = append(n.waits, on), append(on.users, n)
		}
		if n.left = len(n.waits); n.left == 0 {
			sorted = append(sorted, n)
		}
	}
	started := func(n *node, ready func(*node)) {
		for _, user := range n.users {
			if user.left--; user.left == 0 {
				ready(user)
			}
		}
	}
	// Whether a package has a place hangs on what it imports, so that is told
	// of all first.
	for i := 0; i < len(sorted); i++ {
		n := sorted[i]
		for _, on := range n.waits {
			n.place = max(n.place, on.place)
		}
		if n.place != placed {
			n.place = max(n.place, s.ownPlace(n.starter, at))
		}
		started(n, func(user *node) { sorted = append(sorted, user) })
	}
	if len(sorted) < len(nodes) {
		// Packages that import each other do not compile.
		return nil, false
	}
	ready := &readyNodes{}
	for _, n := range nodes {
		n.waits = slices.DeleteFunc(n.waits, func(on *node) bool { return on.place == unplaced })
		if n.left = len(n.waits); n.left == 0 && n.place != unplaced {
			*ready = append(*ready, n)
		}
	}
	// They are sorted, and so a heap.
	for ready.Len() > 0 {
		n := heap.Pop(ready).(*node)
		n.at, order = len(order), append(order, n)
		if len(n.waits) > 0 {
			last := slices.MaxFunc(n.waits, func(a, b *node) int { return a.at - b.at })
			n.doubt = last.doubt || last.place == mayPlace
		}
		started(n, func(user *node) { heap.Push(ready, user) })
	}
	return order, true
}

// maySettle reports whether the order of the packages of a binary in the build at
// place at stays as worked out whichever of the packages that generated code may
// import it does: each that has a place starts before that code there, and the
// binary links every one of them.
func maySettle(linked linkedPackages, order []*node, at int) bool {
	var starts map[string]*node
	for _, n := range order {
		maybe := n.in(at).maybe
		if len(maybe) > 0 && starts == nil {
			starts = map[string]*node{}
			for _, other := range order {
				starts[other.importPath] = other
			}
		}
		for _, importPath := range maybe {
			p, on := linked.packages[importPath], starts[importPath]
			if p == nil || len(p.in(at).files) == 0 || on != nil && (n.doubt || on.at > n.at) {
				return false
			}
		}
	}
	return true
}

// madeOtherwise reports whether a package that acts at start may be in the test
// binary of the package binary in one of the trees before the change (was) and
// after it (is) alone, in the build at place at, by what the change made of the
// sources of generated code that both link: that code may import it in the one
// tree, and nothing is sure to link it in the other.
func (s *selection) madeOtherwise(was, is linkedPackages, binary string, at int) bool {
	trees := [2]linkedPackages{was, is}
	var links [2]map[string]bool
	for importPath, after := range is.packages {
		before := was.packages[importPath]
		if before == nil || !s.changedByIt(slices.Concat(before.sources, after.sources)) {
			continue
		}
		if links[0] == nil {
			for i, linked := range trees {
				links[i] = linked.linksIn(at, s.in.Config.ImportPath(binary))
			}
		}
		for i, p := range []*starter{before, after} {
			if s.actsBeyond(trees[i], p, links[1-i], at) {
				return true
			}
		}
	}
	return false
}

// actsBeyond reports whether a package that acts at start is among those that a
// package of a tree may import, directly or through others, without those of but.
func (s *selection) actsBeyond(linked linkedPackages, p *starter, but map[string]bool, at int) bool {
	seen := map[string]bool{}
	for queue := slices.Concat(p.in(at).imports, p.in(at).maybe); len(queue) > 0; queue = queue[1:] {
		q := linked.packages[queue[0]]
		if seen[queue[0]] || but[queue[0]] || q == nil || len(q.in(at).files) == 0 {
			continue
		}
		seen[queue[0]] = true
		if s.ownPlace(q, at) != unplaced && s.actsAtStart(q).why != "" {
			return true
		}
		queue = slices.Concat(queue, q.in(at).imports, q.in(at).maybe)
	}
	return false
}

// readyNodes is the heap of the packages that may start next, the first by its
// key on top.
type readyNodes []*node

func (h readyNodes) Len() int           { return len(h) }
func (h readyNodes) Less(i, j int) bool { return h[i].rank < h[j].rank }
func (h readyNodes) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *readyNodes) Push(x any)        { *h = append(*h, x.(*node)) }
func (h *readyNodes) Pop() any {
	last := (*h)[len(*h)-1]
	*h = (*h)[:len(*h)-1]
	return last
}

// startsTold says whether the order in which the packages of a test binary that
// act at start do so can be told, before the change and after it, and two that
// changed places, by which of them starts later now; nil where none did.
type startsTold struct {
	told           bool
	later, earlier *starter
}

// inOrder is what today says of the order that the packages of the test binary
// of the package binary start in, but where that order can be told: "" where
// those that act at start do so as before the change, and else what two of them
// do that changed places. when says which of the two is named first: the one
// that starts later, or earlier, than it did.
func (s *selection) inOrder(binary, when string, today func() string) string {
	key := s.treeName(true) + " " + binary
	order, ok := s.start.orders[key]
	if !ok {
		order = s.startsTold(binary)
		s.start.orders[key] = order
	}
	switch {
	case !order.told:
		return today()
	case order.later == nil:
		return ""
	}
	mover, other := s.actsAtStart(order.later), s.actsAtStart(order.earlier)
	if when == earlier {
		mover, other = other, mover
	}
	return moved + mover.name + " " + mover.starts + " " + when + " than " + other.name + " now, and " + mover.why + ", and " + other.why
}

// startsTold works out the order for each build of the tests in which the
// binary is another.
func (s *selection) startsTold(binary string) startsTold {
	if !s.listTold(binary) {
		return startsTold{}
	}
	s.outsideAtHand(binary)
	was := s.linkedIn(binary, nil)
	if was.why != "" {
		return startsTold{}
	}
	is := s.linkedIn(binary, &was)
	if is.why != "" {
		return startsTold{}
	}
	out, seen, apart := startsTold{}, map[string]bool{}, buildsApart(was, is)
	for at := range s.testBuilds() {
		held := heldIn(at, apart)
		if was.broken[at] || seen[held] {
			continue
		}
		seen[held] = true
		before, ok := s.schedule(was, at)
		if !ok {
			// No pass of the tests is this build: it does not compile.
			continue
		}
		after, ok := s.schedule(is, at)
		if !ok || !maySettle(was, before, at) || !maySettle(is, after, at) {
			return startsTold{}
		}
		if out = s.turned(before, after, at); !out.told || out.later != nil {
			return out
		}
		if s.madeOtherwise(was, is, binary, at) {
			return startsTold{}
		}
	}
	return out
}

// listTold reports whether the map's list of what the test binary of the package
// binary links can be held against the trees: it is there, of a test binary,
// the source shows what lies outside the workspace, and no landing may have
// moved the versions of modules since (decidesLinks).
func (s *selection) listTold(binary string) bool {
	_, listed := s.ix.linked[binary]
	_, shown := s.in.Source.(OutsideSource)
	if !listed || !shown || s.in.Map.Imported {
		return false
	}
	if s.start.modulesLanded == nil {
		landed := slices.ContainsFunc(s.in.Since, func(c Change) bool { return s.decidesLinks(c.Path) })
		s.start.modulesLanded = &landed
	}
	return !*s.start.modulesLanded
}

// buildsApart returns the packages of both trees that not every build has
// alike.
func buildsApart(trees ...linkedPackages) (apart []*starter) {
	for _, linked := range trees {
		for _, p := range linked.packages {
			if len(p.builds) > 1 {
				apart = append(apart, p)
			}
		}
	}
	return apart
}

// heldIn names what the build at place at has of the packages that not every
// build has alike.
func heldIn(at int, apart []*starter) string {
	var held strings.Builder
	for _, p := range apart {
		like := slices.IndexFunc(p.builds, func(b *builtStarter) bool { return slices.Equal(b.files, p.builds[at].files) })
		held.WriteString(strconv.Itoa(like) + " ")
	}
	return held.String()
}

// turned finds two packages that act at start and changed places from the one
// order to the other, each of the build at place at: two of the workspace where
// there are such. A package that came to the binary, or went from it, did not
// change places: what that does at start is judged where it came or went. The
// order is not told where a package that acts is in doubt.
func (s *selection) turned(before, after []*node, at int) startsTold {
	was, first := map[string]*node{}, map[string]bool{}
	for _, order := range [][]*node{before, after} {
		for _, n := range order {
			if n.importPath == "runtime" {
				startsFirst(n, first)
			}
		}
	}
	for _, n := range before {
		was[n.importPath] = n
	}
	// A package that has a place by what it imports alone runs nothing itself.
	acts := func(n *node) bool {
		return !first[n.importPath] && s.ownPlace(n.starter, at) != unplaced && s.actsAtStart(n.starter).why != ""
	}
	// both are the packages with a place in both orders, those of the workspace
	// first.
	var both, outside []*node
	for _, n := range after {
		old := was[n.importPath]
		switch {
		case old == nil:
			continue
		case (n.doubt || old.doubt) && acts(n):
			return startsTold{}
		case outsidePath(n.dir):
			outside = append(outside, n)
		default:
			both = append(both, n)
		}
	}
	both = append(both, outside...)
	moving := movable(before, after)
	for _, n := range both {
		if !moving[n.importPath] {
			continue
		}
		stood := was[n.importPath].at
		for _, other := range both {
			passed := other != n && (n.at < other.at) != (stood < was[other.importPath].at)
			if !passed || !acts(n) || !acts(other) {
				continue
			}
			if n.at < other.at {
				return startsTold{told: true, later: other.starter, earlier: n.starter}
			}
			return startsTold{told: true, later: n.starter, earlier: other.starter}
		}
	}
	return startsTold{told: true}
}

// startsFirst adds a package and all that it waits for to first.
func startsFirst(n *node, first map[string]bool) {
	if first[n.importPath] {
		return
	}
	first[n.importPath] = true
	for _, on := range n.waits {
		startsFirst(on, first)
	}
}

// movable returns the packages that can have changed places from the one order
// to the other: those that have a place, or wait for a package with one, in one
// of the two alone, and what waits for one of these. All others keep their
// order among themselves.
func movable(before, after []*node) map[string]bool {
	waits := map[string][]string{}
	of := func(n *node) []string {
		names := []string{}
		for _, on := range n.waits {
			names = append(names, on.importPath)
		}
		return names
	}
	for _, n := range before {
		waits[n.importPath] = of(n)
	}
	moving := map[string]bool{}
	for _, order := range [][]*node{after, before} {
		for _, n := range order {
			// Those that went are in the order before the change alone.
			held, ok := waits[n.importPath]
			names := of(n)
			if !ok || !slices.Equal(held, names) || slices.ContainsFunc(names, func(name string) bool { return moving[name] }) {
				moving[n.importPath] = true
			}
		}
	}
	return moving
}

// startAct is what a package of a test binary does at start that another may
// tell from it, "" for nothing, and how a reason names what does it.
type startAct struct{ name, starts, why string }

// actsAtStart returns the startAct of a package, as movers asks for it: an init
// function, an initialiser that is not pure, or one that reads a variable of
// another package.
func (s *selection) actsAtStart(p *starter) startAct {
	if act, ok := s.start.acting[p.starterKey]; ok {
		return act
	}
	act := s.readAct(p)
	s.start.acting[p.starterKey] = act
	return act
}

// readAct is actsAtStart's reading.
func (s *selection) readAct(p *starter) startAct {
	reads := func(files []string) string {
		for _, file := range files {
			if read := s.readsOther(file); read != "" {
				return "an initialiser of " + file + " reads " + read + ", which another package may have changed by then"
			}
		}
		return ""
	}
	act := startAct{name: strings.TrimPrefix(p.dir, "/"), starts: "starts"}
	if held := s.in.Source.GoFiles(p.dir); p.part != externalTests && (len(held) > 0 || s.in.Config.GeneratedDir(p.dir)) {
		if act.why = cmp.Or(s.startFacts(p.dir).acts, reads(held)); act.why != "" {
			return act
		}
	}
	if p.part == ownFiles {
		return act
	}
	act = startAct{name: "the test files of " + p.dir, starts: "start"}
	files := s.testFilesOf(p.dir, p.part == externalTests, false)
	known := s.resolver(p.dir, false)
	known.uncalled = true
	for _, file := range files {
		tree, err := parser.ParseFile(token.NewFileSet(), "", s.in.Source.New(file), parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			act.why = file + " does not parse"
			return act
		}
		if _, act.why, _ = fileStartWork(file, tree, known); act.why != "" {
			return act
		}
	}
	act.why = reads(files)
	return act
}
