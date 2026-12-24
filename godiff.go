// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"maps"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// GoChange is what differs between two versions of a Go file, in the terms
// a recording knows: functions by name, declarations by name. Comments
// (but for //go: directives and build constraints), blank lines and where a
// declaration stands in the file do not count.
type GoChange struct {
	// Package is the name in the file's package clause.
	Package string
	// Funcs are the functions whose text changed and those the new version
	// no longer has: the tests that executed one are reached.
	Funcs []string
	// Added are the functions only the new version has.
	Added []string
	// NewInit is true when the new version has an init function the old one
	// had not: every process that links the package runs it.
	NewInit bool
	// InitChanged is true when the text of the file's init functions, all
	// of them in the order of the file, differs between the versions: an
	// init function came, changed or went. Unlike "init" among Funcs it is
	// never set only because File lists every function the file had.
	InitChanged bool
	// HasInit is true when either version has an init function.
	HasInit bool
	// Names are the package-level names whose declaration changed or went:
	// a type whose fields, methods or their order changed or that got a new
	// method (an unexported method that came, went or changed its signature
	// only where an interface type of its package may have a method of its
	// name), a variable whose declaration changed, a constant whose value
	// changed. A constant of a block is what the block makes it: the
	// expression it repeats and, where that counts with iota, its place.
	Names []string
	// Fields are those of Names that are struct types and only gained fields
	// or lost some (fieldsMoved), each with the names of these fields: nothing
	// that was there names one, and who reads a value of the type whole can
	// tell (wholes.go).
	Fields map[string][]string
	// Members are the fields of structs and the methods that changed, went
	// or came: code may read one on a value without naming its type.
	Members []string
	// Gone are those that went with their type (typeWent). Code that stayed
	// reads none on a value of it: a value comes from code that names the
	// type, all of that changed when the name went, and a test's record
	// holds what of it the test executed. Where the record is older than
	// the code, only their names can tell (selection.stale).
	Gone []string
	// Vars are the package-level variables whose declaration changed, went
	// or came, and every one of the file where an import gave a name of it
	// another meaning (File): what kept its text may make another value then.
	Vars []string
	// Live is true when one of Vars has, in either version, an initialiser
	// that calls or receives (inert): it runs in every process that links
	// the package, whatever the process executes after.
	Live bool
	// Impure says why one of Vars that is Live has, in one version, an
	// initialiser that is not pure (pureInit); "" when every such one is
	// pure in both. Probe is true when a pure one may still fail when the
	// process starts. A Live change whose initialisers are pure reaches,
	// at start, one test of each binary that links the package (Probe) or
	// none. FromProto is true when a proto file showed a pure one to be so,
	// for generated code the tree does not hold: the tests that can see
	// what the proto files gained are reached too (protoinit.go).
	Impure    string
	Probe     bool
	FromProto bool
	// LiveStrict is true when one of Vars has, in either version, an
	// initialiser that may run code or fail by the stricter judgement of
	// inertStrict. Only a rule that narrows reads it (registryOnly): the
	// rule Live keeps its own judgement, so that the narrowing widens no
	// selection it made.
	LiveStrict bool
	// Imports are the import paths the new version has and the old had not:
	// a path new to the package brings its initialisation into every
	// process that links the package.
	Imports []string
	// File is true when the file as a whole changed its meaning: an import
	// changed what a name of the file stands for (importRebinds), a //go:
	// directive or a build constraint changed (Directives, Constraints), or
	// a version does not parse. Every function and every declaration of the
	// file then counts as changed. Go refuses a file that imports a package
	// it does not use, and a use of a package the file does not import: an
	// import that went took its uses along, and one that came brings only
	// new ones, all in functions and declarations that changed themselves.
	// So an import that came changes no function that was there, unless
	// importTakes says it does; and one that went none, unless importRebinds
	// says so.
	File bool
	// Directives is true when a //go: directive changed or acts on
	// something else (sameDirectives): the file may have joined or left the
	// build, embed other files or into another variable, or not compile.
	Directives bool
	// Constraints is true when an old build constraint (// +build) changed,
	// came or went, or go vet began or ceased to refuse a comment that
	// names one (sameConstraints): the file may have joined or left the
	// build, or the package's tests not run.
	Constraints bool
	// Unreadable is true when a version does not parse.
	Unreadable bool
}

// Empty reports whether the two versions differ in nothing that counts.
func (c GoChange) Empty() bool {
	return !c.Unreadable && !c.File && len(c.Funcs)+len(c.Added)+len(c.Names)+len(c.Members)+len(c.Vars)+len(c.Imports) == 0
}

// goFile is one version of a Go file, taken apart.
type goFile struct {
	pkg string
	// funcs are the functions' texts by name; receivers the type of each
	// method by the function's name.
	funcs      map[string]string
	receivers  map[string]string
	signatures map[string]string
	// decls are the texts of the package-level constants, variables and
	// types by name; vars marks the variables, live those whose
	// initialiser calls or receives (inert), strict those whose initialiser
	// may run code or fail (inertStrict). impure says, of a live one, why
	// its initialiser is not pure, "" when it is, probe marks a pure one
	// that may still fail (pureInit), and proto lists those that a proto
	// file showed to be pure (protoVar).
	decls  map[string]string
	vars   map[string]bool
	live   map[string]bool
	strict map[string]bool
	impure map[string]string
	probe  map[string]bool
	// valued marks the variables with a value where they are declared.
	valued map[string]bool
	proto  []string
	// imports are the import specs, "name path"; directives the //go:
	// comment lines, and actsOn those that act on what they stand before,
	// by what that is (readDirectives).
	imports    []string
	directives []string
	actsOn     map[string]string
	// constraints are the old build constraints, and refused is true where
	// go vet stops the package's tests for a comment that names one
	// elsewhere (oldConstraints).
	constraints []string
	refused     bool
	// idents are the names the file's declarations hold, used or
	// declared, but for those that follow a selector's dot and those of
	// its imports: the names that may stand for an import.
	idents map[string]bool
	// blanks counts the blank variables read so far (blankKey).
	blanks int
}

// blankKey is the key in goFile.decls of a file's blank variable number n,
// in the order of the file. No code names a blank variable, so it is no
// name to follow; and a file may hold many (a package may register by
// them, beside assertions that only make a value), so each one is compared
// with the one at its place, not only the last of the file with the last.
func blankKey(n int) string { return "_#" + strconv.Itoa(n) }

// blank reports whether a key of goFile.decls is no name any code can use:
// a blank variable, constant or type.
func blank(key string) bool { return key == "_" || strings.HasPrefix(key, "_#") }

// gives reports whether the file declares with a value a variable that
// GoChange.Vars gives by name (varName).
func (f *goFile) gives(name string) bool {
	if name != "_" {
		return f.valued[name]
	}
	for key, valued := range f.valued {
		if valued && blank(key) {
			return true
		}
	}
	return false
}

// varName is a variable's name as GoChange.Vars gives it.
func varName(key string) string {
	if blank(key) {
		return "_"
	}
	return key
}

// readGo takes a Go file apart: the text of each function and of each
// package-level declaration, as its tokens. known knows the file's package
// in the file's tree; nil knows nothing of it.
func readGo(src []byte, known *typeResolver) (*goFile, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil {
		return nil, false
	}
	tokens := scanTokens(src)
	text := func(node ast.Node) string {
		return tokens.between(fset.Position(node.Pos()).Offset, fset.Position(node.End()).Offset)
	}
	out := &goFile{
		pkg: file.Name.Name, funcs: map[string]string{}, receivers: map[string]string{}, signatures: map[string]string{},
		decls: map[string]string{}, vars: map[string]bool{}, live: map[string]bool{}, strict: map[string]bool{},
		impure: map[string]string{}, probe: map[string]bool{}, valued: map[string]bool{}, idents: map[string]bool{}, actsOn: map[string]string{},
	}
	out.readDirectives(src, file, tokens)
	out.constraints, out.refused = oldConstraints(src, file)
	for _, spec := range file.Imports {
		name := ""
		if spec.Name != nil {
			name = spec.Name.Name
		}
		out.imports = append(out.imports, name+" "+spec.Path.Value)
	}
	sort.Strings(out.imports)
	var names func(ast.Node) bool
	names = func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.ImportSpec:
			return false
		case *ast.SelectorExpr:
			ast.Inspect(e.X, names)
			return false
		case *ast.Ident:
			out.idents[e.Name] = true
		}
		return true
	}
	for _, decl := range file.Decls {
		ast.Inspect(decl, names)
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			name := funcName(d)
			// Two init functions of one file share the name: their texts add up.
			out.funcs[name] += text(d)
			if d.Recv != nil && len(d.Recv.List) > 0 {
				out.receivers[name] = typeName(d.Recv.List[0].Type)
				out.signatures[name] = text(d.Type)
			}
		case *ast.GenDecl:
			readGenDecl(out, d, text, newInitScope(file.Imports, known, nilConversions{isStruct: known.structTypes(), bare: true}))
		}
	}
	return out, true
}

// What a //go: directive may act on beside a declaration (goFile.actsOn):
// the file, right before its package clause; and nothing, which the
// compiler refuses.
const (
	onFile    = "package"
	onNothing = ""
)

// readDirectives reads the //go: directives of a file. Most act on what they
// stand right before alone: the package clause, a function, or the one name
// of a variable's declaration, by itself or within a group. One that shares
// its line with code, or stands before anything else (a group, an import, a
// type, a statement, the end of the file) acts on nothing. A generator's
// call and a link name act wherever they stand on a line of their own.
func (f *goFile) readDirectives(src []byte, file *ast.File, tokens tokens) {
	offset := func(pos token.Pos) int { return int(pos - file.FileStart) }
	on := map[int]string{offset(file.Package): onFile}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			on[offset(d.Pos())] = funcName(d)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				start := d.Pos()
				if d.Lparen.IsValid() {
					start = spec.Pos()
				}
				if s, ok := spec.(*ast.ValueSpec); ok && len(s.Names) == 1 {
					on[offset(start)] = s.Names[0].Name
				}
			}
		}
	}
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if !strings.HasPrefix(comment.Text, "//go:") {
				continue
			}
			text, at := strings.TrimSpace(comment.Text), offset(comment.Pos())
			f.directives = append(f.directives, text)
			target := onNothing
			if placeOf(src, at) != afterCode {
				switch strings.Fields(text)[0] {
				case "//go:generate", "//go:linkname":
					continue
				}
				if next := sort.SearchInts(tokens.offsets, at); next < len(tokens.offsets) {
					target = on[tokens.offsets[next]]
				}
			}
			f.actsOn[target] += text + "\n"
		}
	}
}

// declares reports whether a file has what a directive may act on
// (readDirectives): every file has a package clause, and room for one that
// acts on nothing.
func (f *goFile) declares(target string) bool {
	_, fn := f.funcs[target]
	_, decl := f.decls[target]
	return fn || decl || target == onFile || target == onNothing
}

// sameDirectives reports whether two versions of a file, was and is, hold
// the same //go: directives, by their text and by what each acts on. One
// before a declaration that only one version has came, went or was renamed
// with it, and the declaration answers for both.
func sameDirectives(was, is *goFile) bool {
	if !slices.Equal(was.directives, is.directives) {
		return false
	}
	for _, targets := range []map[string]string{was.actsOn, is.actsOn} {
		for target := range targets {
			if was.actsOn[target] != is.actsOn[target] && was.declares(target) && is.declares(target) {
				return false
			}
		}
	}
	return true
}

// sameConstraints reports whether the old build constraints of two versions
// of a file, was and is, come to the same, for the go command and for go
// vet. Beside a //go:build line the go command reads none of them, and go
// vet asks alone that both say the same: those that went from there change
// nothing.
func sameConstraints(was, is *goFile) bool {
	spare := len(is.constraints) == 0 && strings.Contains(is.actsOn[onFile], "//go:build")
	return was.refused == is.refused && (spare || slices.Equal(was.constraints, is.constraints))
}

func readGenDecl(out *goFile, d *ast.GenDecl, text func(ast.Node) string, scope initScope) {
	// governing is the constant specification the ones without a value
	// repeat.
	var governing *ast.ValueSpec
	for at, spec := range d.Specs {
		switch s := spec.(type) {
		case *ast.TypeSpec:
			out.decls[s.Name.Name] = text(s)
		case *ast.ValueSpec:
			if d.Tok == token.VAR {
				body := text(s)
				for _, name := range s.Names {
					key := name.Name
					if key == "_" {
						key = blankKey(out.blanks)
						out.blanks++
					}
					out.decls[key] = body
					out.vars[key] = true
					out.valued[key] = len(s.Values) > 0
					out.live[key] = !inert(s, scope.conversions)
					out.strict[key] = !inertStrict(s, scope)
					if out.live[key] {
						answered := scope.types.answered()
						out.impure[key], out.probe[key] = pureInit(s, scope)
						if scope.types.answered() > answered {
							out.proto = append(out.proto, key)
						}
					}
				}
				continue
			}
			if governing == nil || s.Type != nil || len(s.Values) > 0 {
				governing = s
			}
			for i, name := range s.Names {
				body := "const"
				if governing.Type != nil {
					body += " " + text(governing.Type)
				}
				if i < len(governing.Values) {
					body += " = " + text(governing.Values[i])
				}
				if strings.Contains(body, "iota") {
					body = strconv.Itoa(at) + ": " + body
				}
				out.decls[name.Name] = body
			}
		}
	}
}

// inert reports whether the initialisers of a variable specification do
// nothing but make a value: no call, no receive. A conversion reads as a
// call and counts as one, but for a nil converted to a pointer to one of the
// struct types conversions names, which executes nothing.
func inert(spec *ast.ValueSpec, conversions nilConversions) bool {
	quiet := true
	for _, value := range spec.Values {
		ast.Inspect(value, func(n ast.Node) bool {
			switch e := n.(type) {
			case *ast.CallExpr:
				if conversions.runsNothing(e) {
					return false
				}
				quiet = false
			case *ast.UnaryExpr:
				if e.Op == token.ARROW {
					quiet = false
				}
			case *ast.FuncLit:
				// A function that is only made runs nothing.
				return false
			}
			return quiet
		})
	}
	return quiet
}

// typeResolver answers, for the files of one package in one tree, what an
// initialiser's text alone does not say (inertStrict): the names the
// package declares, its struct types, and the package clause and the
// struct types of each workspace package it imports, all read from the
// same tree as the file.
type typeResolver struct {
	// dirOf returns the directory of a workspace package's import path,
	// and false for the path of a package outside the workspace
	// (Config.PackageDir).
	dirOf func(importPath string) (string, bool)
	// declares reports whether the package declares a name at package
	// level in some file of some build, its test files among them.
	declares func(name string) bool
	// structs reports whether the package declares a name as a struct type
	// (structTypes).
	structs func(name string) bool
	// clause returns the name in the package clause of the workspace
	// package at an import path, "" when that cannot be told.
	clause func(importPath string) string
	// importedStructs reports whether the workspace package at an import
	// path declares a name as a struct type.
	importedStructs func(importPath, name string) bool
	// interfaces reports whether an interface type of the package has a
	// method of a name (interfaceMethods).
	interfaces func(name string) bool
	// went reports whether the package defined a name as a type in the
	// map's commit and declares it nowhere in the tree under test
	// (selection.wentFrom).
	went func(name string) bool
	// constants, convertible and typeNames report whether the package
	// declares a name as a constant, as a type a conversion to cannot
	// fail, or as a type of any kind; the
	// imported ones ask the same of the workspace package at an import path
	// (pureNames). A pure initialiser asks them (pureInit).
	constants, convertible, typeNames                         func(name string) bool
	importedConstants, importedConvertible, importedTypeNames func(importPath, name string) bool
	// funcs returns a function the package declares, and importedFuncs one
	// the workspace package at an import path declares, each with the
	// scope of its file in the same tree (pureFunc); false for a name the
	// package does not declare once as a function, and for every name of a
	// package whose files do not parse (pureNames).
	funcs         func(name string) (pureFunc, bool)
	importedFuncs func(importPath, name string) (pureFunc, bool)
	// carries is set for the tree under test of a plan that carries tests
	// (Input.Carries): no call of such a function is pure (workspaceCall).
	carries bool
	// vars and importedVars return a variable so, of a package's name
	// that only one of its files declares, as a variable (pureVar).
	vars         func(name string) (pureVar, bool)
	importedVars func(importPath, name string) (pureVar, bool)
	// protos counts the variables a proto file answered for, where proto
	// files are asked for generated code that is not in the tree
	// (resolverWithProtos); nil where they are not.
	protos *protoAnswers
	// syntax keeps the Go files parsed last (files).
	syntax *syntaxes
}

// files are the resolver's Go files parsed last; nil, which keeps none, for a
// nil resolver.
func (r *typeResolver) files() *syntaxes {
	if r == nil {
		return nil
	}
	return r.syntax
}

// structTypes is the resolver's struct types of the package; nil for a nil
// resolver, which knows none.
func (r *typeResolver) structTypes() func(string) bool {
	if r == nil {
		return nil
	}
	return r.structs
}

// interfaceMethod reports whether an interface type of the package may have
// a method of that name. A nil resolver, or one that cannot tell, says it
// may.
func (r *typeResolver) interfaceMethod(name string) bool {
	return r == nil || r.interfaces == nil || r.interfaces(name)
}

// typeWent reports whether a type went from the package with the change. One
// of a predeclared name did not, for code may name that still. A nil
// resolver, or one that cannot tell, says it did not.
func (r *typeResolver) typeWent(name string) bool {
	return r != nil && r.went != nil && types.Universe.Lookup(name) == nil && r.went(name)
}

// interfaceMethods returns the names of the methods the interface types of
// one package's Go files have: every interface type literal of the files,
// declared as a type or written in place (a parameter, a type assertion, a
// constraint), and false when a file does not parse, which may hold any.
// An embedded interface adds no name of its own: one of the package that
// has the name is itself one of these literals, and one of another package
// has no unexported method of this package, which can be named nowhere
// else (a package that this one imports cannot import it back).
func interfaceMethods(files [][]byte, syntax *syntaxes) (map[string]bool, bool) {
	names := map[string]bool{}
	for _, src := range files {
		if src == nil {
			continue
		}
		file, err := syntax.parse(src)
		if err != nil {
			return nil, false
		}
		ast.Inspect(file, func(n ast.Node) bool {
			iface, ok := n.(*ast.InterfaceType)
			if !ok || iface.Methods == nil {
				return true
			}
			for _, field := range iface.Methods.List {
				for _, name := range field.Names {
					names[name.Name] = true
				}
			}
			return true
		})
	}
	return names, true
}

// initScope is what inertStrict reads beside an initialiser: the imports of
// its file, whether one of them is a dot import, what the resolver knows of
// its package, and the nil conversions that run nothing. Within the result
// of a function of the workspace that a pure initialiser calls
// (workspaceCall), params are the function's parameters and calls the
// functions the judgement is within, outermost first (pureFunc.key); both
// are empty outside one.
type initScope struct {
	types       *typeResolver
	imports     []*ast.ImportSpec
	dot         bool
	conversions nilConversions
	params      map[string]bool
	calls       []string
}

// newInitScope is the scope of a file with the imports given.
func newInitScope(imports []*ast.ImportSpec, known *typeResolver, conversions nilConversions) initScope {
	scope := initScope{types: known, imports: imports, conversions: conversions}
	for _, spec := range imports {
		scope.dot = scope.dot || (spec.Name != nil && spec.Name.Name == ".")
	}
	return scope
}

// The operators inertStrict allows on operands it allows: none of them
// calls or can fail, whatever values its operands hold. Division, the
// remainder, the shifts and the comparisons can fail at run time (a zero
// divisor, a negative shift count, interfaces that hold values that cannot
// be compared), and are allowed only between two literals, which the
// compiler evaluates.
var (
	inertUnary    = map[token.Token]bool{token.AND: true, token.SUB: true, token.ADD: true, token.XOR: true, token.NOT: true}
	inertBinary   = map[token.Token]bool{token.ADD: true, token.SUB: true, token.MUL: true, token.AND: true, token.OR: true, token.XOR: true, token.AND_NOT: true, token.LAND: true, token.LOR: true}
	literalBinary = map[token.Token]bool{
		token.QUO: true, token.REM: true, token.SHL: true, token.SHR: true,
		token.EQL: true, token.NEQ: true, token.LSS: true, token.LEQ: true, token.GTR: true, token.GEQ: true,
	}
)

// basicKeys are the predeclared types a map can be keyed by without a key
// that fails to hash: no interface among them.
var basicKeys = map[string]bool{
	"string": true, "bool": true, "byte": true, "rune": true, "uintptr": true,
	"int": true, "int8": true, "int16": true, "int32": true, "int64": true,
	"uint": true, "uint8": true, "uint16": true, "uint32": true, "uint64": true,
	"float32": true, "float64": true, "complex64": true, "complex128": true,
}

// inertStrict reports whether the initialisers of a variable specification
// only make a value and cannot fail when the process starts. It is a list of
// what is allowed, every other node counting as work: a literal; a name (a
// constant, a variable, a function: copying any of them cannot fail); a
// name of a package of the file and one of its names; parentheses; the
// unary operators & - + ^ !; the binary + - * & | ^ &^ && ||, and the
// other binary operators between two literals; a function literal, whose
// body is not entered; a nil converted to a pointer to a struct type
// (nilConversions); and a composite literal of allowed elements, whose keys
// are literals, field names of a struct type, indices, or keys of a map
// keyed by a predeclared type that hashing cannot fail on. A field or a
// method selected on a value (a nil pointer, a nil interface), a call, a
// receive, an index, a slice, a type assertion and a dereference count as
// work.
func inertStrict(spec *ast.ValueSpec, scope initScope) bool {
	for _, value := range spec.Values {
		if !scope.inert(value, nil) {
			return false
		}
	}
	return true
}

// inert is inertStrict for one expression. elided is the type a composite
// literal without one takes from the literal around it; nil where there is
// none.
func (sc initScope) inert(e ast.Expr, elided ast.Expr) bool {
	switch x := e.(type) {
	case *ast.BasicLit, *ast.Ident, *ast.FuncLit:
		return true
	case *ast.SelectorExpr:
		name, ok := x.X.(*ast.Ident)
		return ok && sc.packageName(name.Name)
	case *ast.ParenExpr:
		return sc.inert(x.X, nil)
	case *ast.UnaryExpr:
		return inertUnary[x.Op] && sc.inert(x.X, nil)
	case *ast.BinaryExpr:
		if inertBinary[x.Op] {
			return sc.inert(x.X, nil) && sc.inert(x.Y, nil)
		}
		_, left := x.X.(*ast.BasicLit)
		_, right := x.Y.(*ast.BasicLit)
		return literalBinary[x.Op] && left && right
	case *ast.CallExpr:
		return sc.conversions.runsNothing(x)
	case *ast.CompositeLit:
		return sc.inertLiteral(x, elided)
	}
	return false
}

// packageName reports whether a name that a selector stands on can only be
// a package the file imports: the package declares no such name in any
// file, it is no predeclared name, and no dot import can have brought it
// into the file (an exported name). In a file that compiles, a name at the
// package level that is neither the package's nor predeclared is the
// file's own: an import. A nil resolver knows none of the package's names,
// and a parameter of the function whose result is judged hides an import
// of its name.
func (sc initScope) packageName(name string) bool {
	return sc.types != nil && !sc.params[name] && !sc.types.declares(name) && types.Universe.Lookup(name) == nil && (!ast.IsExported(name) || !sc.dot)
}

// The ways a composite literal's keys are read.
const (
	keysUnknown = iota
	keysFields
	keysIndices
	keysBasic
)

// inertLiteral: a composite literal is inert when its elements are, and
// each key is a literal or is read as the literal's type says.
func (sc initScope) inertLiteral(lit *ast.CompositeLit, elided ast.Expr) bool {
	typ := lit.Type
	if typ == nil {
		typ = elided
	}
	keys, elem := sc.literalKeys(typ)
	for _, element := range lit.Elts {
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok {
			if !sc.inert(element, elem) {
				return false
			}
			continue
		}
		if !sc.inertKey(pair.Key, keys) || !sc.inert(pair.Value, elem) {
			return false
		}
	}
	return true
}

// inertKey reports whether evaluating a key of a composite literal can
// fail: a literal never does; a field's name is no value; an index is a
// constant; a key of a map keyed by a predeclared type that is no interface
// hashes whatever it holds. A key of a literal whose type is not known may
// be an interface holding a value that cannot be hashed.
func (sc initScope) inertKey(key ast.Expr, keys int) bool {
	if _, ok := key.(*ast.BasicLit); ok {
		return true
	}
	switch keys {
	case keysFields:
		_, ok := key.(*ast.Ident)
		return ok
	case keysIndices, keysBasic:
		return sc.inert(key, nil)
	}
	return false
}

// literalKeys says how the keys of a composite literal of the type typ are
// read, and the type an element or a value without one takes. A type is
// resolved by its text: a struct type the package or a workspace package it
// imports declares, a struct, array, slice or map type literal.
func (sc initScope) literalKeys(typ ast.Expr) (keys int, elem ast.Expr) {
	switch t := typ.(type) {
	case *ast.ParenExpr:
		return sc.literalKeys(t.X)
	case *ast.StarExpr:
		// The &T an element of []*T may leave out.
		return sc.literalKeys(t.X)
	case *ast.StructType:
		return keysFields, nil
	case *ast.ArrayType:
		return keysIndices, t.Elt
	case *ast.MapType:
		if key, ok := t.Key.(*ast.Ident); ok && basicKeys[key.Name] && sc.types != nil && !sc.types.declares(key.Name) {
			return keysBasic, t.Value
		}
		return keysUnknown, t.Value
	case *ast.Ident:
		if sc.types != nil && sc.types.structs != nil && sc.types.structs(t.Name) {
			return keysFields, nil
		}
	case *ast.SelectorExpr:
		if q, ok := t.X.(*ast.Ident); ok && sc.types != nil {
			if importPath := sc.importOf(q.Name); importPath != "" && sc.types.importedStructs(importPath, t.Sel.Name) {
				return keysFields, nil
			}
		}
	}
	return keysUnknown, nil
}

// importOf returns the path of the file's import that a name stands for:
// the import of that name, or a workspace package's whose package clause is
// that name; "" when neither, or when a parameter hides the name.
func (sc initScope) importOf(name string) string {
	if sc.params[name] {
		return ""
	}
	for _, spec := range sc.imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		if spec.Name != nil {
			if spec.Name.Name == name {
				return importPath
			}
			continue
		}
		if _, inWorkspace := sc.types.dirOf(importPath); inWorkspace && sc.types.clause(importPath) == name {
			return importPath
		}
	}
	return ""
}

// members returns the names of the fields of a struct type or of the
// methods of an interface type, in order, from the text of its declaration
// parsed again; nil for any other type. An embedded member is named by its
// type.
func members(src []byte, name string, syntax *syntaxes) []string {
	file, err := syntax.parse(src)
	if err != nil {
		return nil
	}
	var names []string
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok || spec.Name.Name != name {
			return true
		}
		var list *ast.FieldList
		switch t := spec.Type.(type) {
		case *ast.StructType:
			list = t.Fields
		case *ast.InterfaceType:
			list = t.Methods
		}
		if list == nil {
			return false
		}
		for _, field := range list.List {
			if len(field.Names) == 0 {
				names = append(names, typeName(field.Type))
			}
			for _, n := range field.Names {
				names = append(names, n.Name)
			}
		}
		return false
	})
	return names
}

// DiffGo compares two versions of a Go file. A nil version is a file that
// is not there: an added file has no old version, a removed one no new.
// Knowing nothing of the file's package, it counts every selector and
// every key of a map in an initialiser as work for LiveStrict (inertStrict).
func DiffGo(old, updated []byte) GoChange {
	return diffGo(old, updated, nil, nil, nil)
}

// diffGo is DiffGo that also knows the file's package in each tree
// (typeResolver), which inertStrict asks of the initialisers.
//
// base, where it is not nil, is the file as the change's base has it, for
// a file a landing changed after the map's commit and the change changes
// again (landedOf): only what the change itself did counts. A function or
// a package-level declaration the change left as the base has it (the
// same text, or none in either: same) landed before the change, whatever
// differs from the map's commit there; so did an import the base holds as
// written, and //go: directives and build constraints the base holds as
// they are. One the change touched is compared from the map's commit, as
// any is: what a landing did to it too counts with the change's own.
func diffGo(old, updated []byte, oldTypes, newTypes *typeResolver, base *goFile) GoChange {
	empty := &goFile{funcs: map[string]string{}, receivers: map[string]string{}, signatures: map[string]string{}, decls: map[string]string{}, vars: map[string]bool{}, live: map[string]bool{}, strict: map[string]bool{}, impure: map[string]string{}, probe: map[string]bool{}, valued: map[string]bool{}}
	before, after := empty, empty
	if old != nil {
		file, ok := readGo(old, oldTypes)
		if !ok {
			return GoChange{Unreadable: true, File: true}
		}
		before = file
	}
	if updated != nil {
		file, ok := readGo(updated, newTypes)
		if !ok {
			return GoChange{Unreadable: true, File: true}
		}
		after = file
	}
	change := GoChange{Package: after.pkg}
	if updated == nil {
		change.Package = before.pkg
	}
	if old == nil && updated == nil {
		return change
	}
	// landedFunc and landedDecl report whether the change left a function
	// or a declaration as the base has it; landedImport whether the base
	// holds an import spec as written.
	landedFunc := func(name string) bool { return base != nil && same(base.funcs, after.funcs, name) }
	landedDecl := func(name string) bool { return base != nil && same(base.decls, after.decls, name) }
	landedImport := func(spec string) bool { return base != nil && slices.Contains(base.imports, spec) }
	_, hadInit := before.funcs["init"]
	_, hasInit := after.funcs["init"]
	change.HasInit = hadInit || hasInit
	change.InitChanged = before.funcs["init"] != after.funcs["init"] && !landedFunc("init")

	names := map[string]bool{}
	fields, gone := map[string]bool{}, map[string]bool{}
	// method notes a method that came, went or changed its signature: code
	// may select it on a value (a member), and it changes what its type can
	// do, the interfaces it satisfies. An unexported method can be named in
	// its own package alone: where no interface type of that package, in
	// either tree, has a method of its name, only a selector of it can tell.
	method := func(receiver, fn string) {
		member := fn[strings.LastIndexByte(fn, '.')+1:]
		fields[member] = true
		if ast.IsExported(member) || oldTypes.interfaceMethod(member) || newTypes.interfaceMethod(member) {
			names[receiver] = true
		}
	}
	for name, body := range before.funcs {
		if after.funcs[name] != body && !landedFunc(name) {
			change.Funcs = append(change.Funcs, name)
			if receiver, isMethod := before.receivers[name]; isMethod {
				_, kept := after.funcs[name]
				switch {
				case !kept && newTypes.typeWent(receiver):
					gone[name[strings.LastIndexByte(name, '.')+1:]] = true
				case !kept || after.signatures[name] != before.signatures[name]:
					method(receiver, name)
				}
			}
		}
	}
	for name := range after.funcs {
		if _, had := before.funcs[name]; had || landedFunc(name) {
			continue
		}
		change.Added = append(change.Added, name)
		if name == "init" {
			change.NewInit = true
		}
		if types.Universe.Lookup(name) != nil {
			names[name] = true
		}
		if receiver, isMethod := after.receivers[name]; isMethod {
			// A new method changes its type: a String, a MarshalJSON, one
			// that shadows a promoted method, one that makes the type
			// satisfy an interface. Not so the method of a type this
			// version of the file declares and the old one did not: the
			// type is new with it, and nothing that was there names it.
			_, declared := after.decls[receiver]
			_, was := before.decls[receiver]
			if !declared || was {
				method(receiver, name)
			}
		}
	}

	had := map[string]bool{}
	for _, spec := range before.imports {
		had[spec[strings.IndexByte(spec, ' ')+1:]] = true
	}
	// landedPath are the import paths the base holds: one new to the file
	// since the map's commit came with a landing.
	landedPath := map[string]bool{}
	if base != nil {
		for _, spec := range base.imports {
			landedPath[spec[strings.IndexByte(spec, ' ')+1:]] = true
		}
	}
	// renamed is set when an import that came or went gave a name of the file
	// another meaning.
	renamed := false
	for _, spec := range after.imports {
		_, importPath, _ := strings.Cut(spec, " ")
		if !had[importPath] && !landedPath[importPath] {
			change.Imports = append(change.Imports, strings.Trim(importPath, `"`))
		}
		if slices.Contains(before.imports, spec) || old == nil || landedImport(spec) {
			continue
		}
		renamed = renamed || importTakes(spec, before, oldTypes, newTypes)
	}
	for _, spec := range before.imports {
		// An import that went, or is written otherwise: with a base, one
		// the base still holds (a landing took the others away).
		if updated != nil && !slices.Contains(after.imports, spec) && (base == nil || landedImport(spec)) {
			renamed = renamed || importRebinds(spec, after, oldTypes, newTypes)
		}
	}
	if old != nil && updated != nil {
		change.Directives = !sameDirectives(before, after) && (base == nil || !sameDirectives(base, after))
		change.Constraints = !sameConstraints(before, after) && (base == nil || !sameConstraints(base, after))
	}
	change.File = renamed || change.Directives || change.Constraints

	pure := pureJudge{change: &change}
	// variable notes one that Vars lists, by what each version of the file
	// makes its value of as a process starts; a version may lack it.
	variable := func(name string) {
		change.Vars = append(change.Vars, varName(name))
		change.Live = change.Live || before.live[name] || after.live[name]
		change.LiveStrict = change.LiveStrict || before.strict[name] || after.strict[name]
		pure.judge(name, "the initialiser", after)
		pure.judge(name, "the old initialiser", before)
	}
	// Each version is parsed once for the members of all its types.
	syntax := &syntaxes{}
	members := func(src []byte, name string) []string { return members(src, name, syntax) }
	embeds := func(src []byte, name string) bool { return embeds(src, name, syntax) }
	memberTexts := func(src []byte, typ string) map[string]string {
		if len(members(src, typ)) == 0 {
			return nil
		}
		return memberTexts(src, typ)
	}
	for name, body := range before.decls {
		now, kept := after.decls[name]
		if (kept && now == body) || landedDecl(name) {
			continue
		}
		if !blank(name) {
			if moved := fieldsMoved(old, updated, name, syntax); moved != nil && !names[name] {
				if change.Fields == nil {
					change.Fields = map[string][]string{}
				}
				change.Fields[name] = moved
			}
			names[name] = true
		}
		if before.vars[name] || after.vars[name] {
			variable(name)
		}
		// The members of a struct or an interface that changed, went or
		// came: all of them when their order changed.
		was, is := members(old, name), members(updated, name)
		wasText, isText := memberTexts(old, name), memberTexts(updated, name)
		common := func(of, in []string) []string {
			return slices.DeleteFunc(slices.Clone(of), func(member string) bool { return !slices.Contains(in, member) })
		}
		reordered := !slices.Equal(common(was, is), common(is, was))
		// A member that came or went is one no code that was there and
		// still is reads on this type: it would not have compiled before,
		// or would not now. But for a type that embeds another: there the
		// name may have been, or now be, the embedded one's member.
		embedding := embeds(old, name) || embeds(updated, name)
		noted := fields
		if newTypes.typeWent(name) {
			noted = gone
		}
		for _, member := range append(append([]string(nil), was...), is...) {
			before, after := wasText[member], isText[member]
			if reordered || (before != after && (embedding || (before != "" && after != ""))) {
				noted[member] = true
			}
		}
	}
	for name := range after.decls {
		if _, had := before.decls[name]; had || landedDecl(name) {
			continue
		}
		// A new declaration reaches nothing a function that was there
		// reads, unless it takes a predeclared name; a new variable is
		// initialised in every process.
		if types.Universe.Lookup(name) != nil {
			names[name] = true
		}
		if after.vars[name] {
			variable(name)
		}
	}
	if change.File {
		// What a type is made of may have another meaning too.
		change.Fields = nil
		for name := range before.decls {
			if !blank(name) {
				names[name] = true
			}
		}
		for name := range after.decls {
			if !blank(name) {
				names[name] = true
			}
		}
		for name := range before.funcs {
			if !slices.Contains(change.Funcs, name) {
				change.Funcs = append(change.Funcs, name)
			}
		}
	}
	if renamed {
		// A variable that kept its text is made anew as a process starts, of
		// what the file's names stand for now. What it was made of before
		// counts as it does for one whose text changed: a test may have seen
		// what that did.
		for name := range after.vars {
			if same(before.decls, after.decls, name) {
				variable(name)
			}
		}
	}
	for name := range names {
		change.Names = append(change.Names, name)
	}
	for name := range fields {
		change.Members = append(change.Members, name)
	}
	for name := range gone {
		change.Gone = append(change.Gone, name)
	}
	sort.Strings(change.Funcs)
	sort.Strings(change.Added)
	sort.Strings(change.Names)
	sort.Strings(change.Members)
	sort.Strings(change.Gone)
	sort.Strings(change.Imports)
	change.Vars = sortedSet(change.Vars)
	change.Impure = pure.first()
	return change
}

// same reports whether two versions of a file hold a name alike in one of
// their tables (goFile.funcs, goFile.decls): with the same text, or
// neither.
func same(a, b map[string]string, name string) bool {
	was, had := a[name]
	is, has := b[name]
	return had == has && was == is
}

// likeBase returns the names that one table of two versions of a file (same)
// holds in the second as in base's, and in the first otherwise.
func likeBase(before, after, base map[string]string) []string {
	var names []string
	for _, table := range []map[string]string{before, after} {
		for name := range table {
			if !same(before, after, name) && same(base, after, name) {
				names = append(names, name)
			}
		}
	}
	return names
}

// landedOnly names what differs between two versions of a file, old and
// updated, only as the change's base has it (base, see diffGo): the
// functions, the package-level declarations (a blank variable as "_"),
// the imports, each "import <spec>", the //go: directives and the build
// constraints. It is what landed before the base and is no part of the
// change. Sorted; nil where a version does not parse.
func landedOnly(old, updated []byte, base *goFile) []string {
	versions := [2]*goFile{{}, {}}
	for at, src := range [][]byte{old, updated} {
		if src == nil {
			continue
		}
		file, ok := readGo(src, nil)
		if !ok {
			return nil
		}
		versions[at] = file
	}
	before, after := versions[0], versions[1]
	names := map[string]bool{}
	for _, name := range slices.Concat(likeBase(before.funcs, after.funcs, base.funcs), likeBase(before.decls, after.decls, base.decls)) {
		names[varName(name)] = true
	}
	for _, spec := range slices.Concat(before.imports, after.imports) {
		if has := slices.Contains(after.imports, spec); slices.Contains(before.imports, spec) != has && slices.Contains(base.imports, spec) == has {
			names["import "+strings.TrimSpace(spec)] = true
		}
	}
	if !sameDirectives(before, after) && sameDirectives(base, after) {
		names["its //go: directives"] = true
	}
	if !sameConstraints(before, after) && sameConstraints(base, after) {
		names["its build constraints"] = true
	}
	return slices.Sorted(maps.Keys(names))
}

// importRebinds reports whether an import of the old version of a file,
// "name path", that the new version does not have as written changes what
// code of the new version means beside the code that changed. Go refuses a
// file that imports a package it does not use, and a use of a package the
// file does not import: every use of the import went with it, in functions
// and declarations that changed themselves (or the new version imports the
// path under the same name). What does change: a blank import, whose
// initialisation may no longer run in a process; a dot import, whose names
// are used unqualified; cgo's; another path imported under one of its
// names, which every use of the name now stands for; and one of its names
// that the new version still holds, which now stands for something else: a
// declaration of the package, in this file or another, or a predeclared
// name. A name a local declaration holds counts as well, and so does an
// import whose names cannot be told.
func importRebinds(spec string, after *goFile, oldTypes, newTypes *typeResolver) bool {
	local, quoted, _ := strings.Cut(spec, " ")
	importPath := strings.Trim(quoted, `"`)
	if local == "_" || local == "." || importPath == "C" {
		return true
	}
	names := importNames(local, importPath, oldTypes)
	if len(names) == 0 {
		return true
	}
	for _, name := range names {
		bound := false
		for _, other := range after.imports {
			otherLocal, otherQuoted, _ := strings.Cut(other, " ")
			otherPath := strings.Trim(otherQuoted, `"`)
			if !slices.Contains(importNames(otherLocal, otherPath, newTypes), name) {
				continue
			}
			if otherPath != importPath {
				// A path swapped under one name.
				return true
			}
			bound = true
		}
		if !bound && after.idents[name] {
			return true
		}
	}
	return false
}

// importTakes reports whether an import of the new version of a file, "name
// path", that the old version does not have as written changes what code of
// the old version means that kept its text. Go lets no file import a package
// under a name that the package of the file declares, and a name an import
// had is importRebinds' question. What is left is an import that takes the
// name of something predeclared or, with a dot, of anything; and one that
// takes a name the old version of the file holds and its package declared
// then, in this file or another: a declaration that went or was renamed.
// Code that read a field of the variable limits, or called a method of it,
// reads the package limits now, and says the same.
func importTakes(spec string, before *goFile, oldTypes, newTypes *typeResolver) bool {
	local, quoted, _ := strings.Cut(spec, " ")
	importPath := strings.Trim(quoted, `"`)
	named := local
	if named == "" {
		named = path.Base(importPath)
	}
	if named == "." || types.Universe.Lookup(named) != nil {
		return true
	}
	for _, name := range importNames(local, importPath, newTypes) {
		_, declared := before.decls[name]
		if before.idents[name] && (declared || oldTypes != nil && oldTypes.declares(name)) {
			return true
		}
	}
	return false
}

// importNames returns the names an import may bind in its file: its own
// name where it has one; else the name in the package clause of a
// workspace package, and the names a package at the path likely declares:
// the path's last element, or the one before where the last is a major
// version ("v2"), as it is and with a ".vN" suffix, a "go-" prefix and a
// "-go" or ".go" suffix taken off. Only identifiers count.
func importNames(local, importPath string, known *typeResolver) []string {
	if local != "" {
		return []string{local}
	}
	var names []string
	add := func(name string) {
		if token.IsIdentifier(name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if known != nil && known.clause != nil {
		add(known.clause(importPath))
	}
	elems := strings.Split(importPath, "/")
	last := []string{elems[len(elems)-1]}
	if len(elems) > 1 && majorVersion(last[0]) {
		last = append(last, elems[len(elems)-2])
	}
	for _, name := range last {
		add(name)
		if dot := strings.LastIndex(name, ".v"); dot > 0 && majorVersion(name[dot+1:]) {
			name = name[:dot]
			add(name)
		}
		add(strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(name, "go-"), "-go"), ".go"))
	}
	return names
}

// majorVersion reports whether a path element is a major version: "v2".
func majorVersion(elem string) bool {
	if len(elem) < 2 || elem[0] != 'v' {
		return false
	}
	_, err := strconv.ParseUint(elem[1:], 10, 64)
	return err == nil
}

// pureJudge gathers, over the changed variables of a file, what keeps a
// live initialiser from being pure, and whether a pure one may fail.
type pureJudge struct {
	change *GoChange
	// why holds, by variable, what keeps its initialiser from being pure.
	why map[string]string
}

// judge reads the initialiser of the variable key in one version of the
// file, which version names.
func (p *pureJudge) judge(key, version string, file *goFile) {
	if !file.live[key] {
		return
	}
	if why := file.impure[key]; why != "" {
		if p.why == nil {
			p.why = map[string]string{}
		}
		if _, had := p.why[key]; !had {
			p.why[key] = version + " of " + varName(key) + " is not pure: " + why
		}
		return
	}
	p.change.Probe = p.change.Probe || file.probe[key]
	p.change.FromProto = p.change.FromProto || slices.Contains(file.proto, key)
}

// first returns, of the variables in name order, why the first one's
// initialiser is not pure; "" when every one is.
func (p *pureJudge) first() string {
	keys := make([]string, 0, len(p.why))
	for key := range p.why {
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)
	return p.why[keys[0]]
}

// embeds reports whether the struct or interface type of that name in a
// file embeds another type.
func embeds(src []byte, name string, syntax *syntaxes) bool {
	if src == nil {
		return false
	}
	file, err := syntax.parse(src)
	if err != nil {
		return true
	}
	found := false
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok || spec.Name.Name != name {
			return true
		}
		var list *ast.FieldList
		switch t := spec.Type.(type) {
		case *ast.StructType:
			list = t.Fields
		case *ast.InterfaceType:
			list = t.Methods
		}
		if list != nil {
			for _, field := range list.List {
				found = found || len(field.Names) == 0
			}
		}
		return false
	})
	return found
}

// memberTexts returns the tokens of each member of a struct or interface
// type of a file by the member's name, none when the file has no such type.
// The file is parsed once for all of them.
func memberTexts(src []byte, typ string) map[string]string {
	if src == nil {
		return nil
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	tokens := scanTokens(src)
	texts := map[string]string{}
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok || spec.Name.Name != typ {
			return true
		}
		var list *ast.FieldList
		switch t := spec.Type.(type) {
		case *ast.StructType:
			list = t.Fields
		case *ast.InterfaceType:
			list = t.Methods
		}
		if list == nil {
			return false
		}
		for _, field := range list.List {
			// Its type and its tag: the other names of one line of fields
			// are not part of it.
			text := "member " + tokens.between(fset.Position(field.Type.Pos()).Offset, fset.Position(field.End()).Offset)
			if len(field.Names) == 0 {
				texts[typeName(field.Type)] = text
			}
			for _, n := range field.Names {
				texts[n.Name] = text
			}
		}
		return false
	})
	return texts
}

// fieldsMoved returns the names of the fields that a struct type of a file
// gained or lost, where two versions of the file differ in nothing else of its
// declaration, else nil: the fields that stayed, one at least, are written as
// they were, in the same order. A type that is embedded brings more names than
// its own, and a blank field decides how the type is laid out and whether it
// can be compared: where one of these came or went, more changed. More changed
// too where as many came as went, and one that stayed has another place among
// them: a literal without keys still compiles, and gives it another value.
func fieldsMoved(old, updated []byte, name string, syntax *syntaxes) []string {
	params, was := structFields(old, name, syntax)
	now, is := structFields(updated, name, syntax)
	without := func(of, others []structField) (both, only []structField) {
		for _, field := range of {
			if slices.Contains(others, field) {
				both = append(both, field)
			} else {
				only = append(only, field)
			}
		}
		return both, only
	}
	stayed, went := without(was, is)
	stands, came := without(is, was)
	if params != now || len(stayed) == 0 || !slices.Equal(stayed, stands) {
		return nil
	}
	if len(was) == len(is) {
		for at := range was {
			if slices.Contains(is, was[at]) != slices.Contains(was, is[at]) {
				return nil
			}
		}
	}
	var moved []string
	for _, field := range slices.Concat(went, came) {
		if field.name == "" || slices.Contains(moved, field.name) {
			return nil
		}
		moved = append(moved, field.name)
	}
	return moved
}

// structField is a field of a struct type, with the text of its type and its
// tag; name is "" for a blank one and for a type that is embedded.
type structField struct{ name, text string }

// structFields returns the fields of a struct type that a file declares, and
// the text of its type parameters; none where the file does not parse or
// declares no struct type of that name. One that only an alias names is
// written out wherever it is used.
func structFields(src []byte, name string, syntax *syntaxes) (params string, fields []structField) {
	file, err := syntax.parse(src)
	if err != nil {
		return "", nil
	}
	for _, decl := range file.Decls {
		group, isGroup := decl.(*ast.GenDecl)
		if !isGroup || group.Tok != token.TYPE {
			continue
		}
		for _, spec := range group.Specs {
			t := spec.(*ast.TypeSpec)
			of, isStruct := t.Type.(*ast.StructType)
			if t.Name.Name != name || !isStruct || t.Assign.IsValid() {
				continue
			}
			tokens := scanTokens(src)
			text := func(from, to token.Pos) string {
				return tokens.between(int(from-file.FileStart), int(to-file.FileStart))
			}
			for _, field := range of.Fields.List {
				as := text(field.Type.Pos(), field.End())
				if len(field.Names) == 0 {
					fields = append(fields, structField{text: as})
				}
				for _, id := range field.Names {
					if id.Name == "_" {
						fields = append(fields, structField{text: as})
					} else {
						fields = append(fields, structField{name: id.Name, text: as})
					}
				}
			}
			return text(t.Name.End(), of.Pos()), fields
		}
	}
	return "", nil
}

func sortedSet(values []string) []string {
	sort.Strings(values)
	out := values[:0]
	for i, v := range values {
		if i == 0 || v != values[i-1] {
			out = append(out, v)
		}
	}
	return out
}

// tokens are a file's tokens with where each starts, comments left out.
type tokens struct {
	offsets []int
	texts   []string
}

func scanTokens(src []byte) tokens {
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, 0)
	var out tokens
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			return out
		}
		if tok == token.SEMICOLON && lit == "\n" {
			continue
		}
		body := lit
		if body == "" {
			body = tok.String()
		}
		out.offsets = append(out.offsets, file.Offset(pos))
		out.texts = append(out.texts, body)
	}
}

// between joins the tokens that start in [from, to).
func (t tokens) between(from, to int) string {
	first := sort.SearchInts(t.offsets, from)
	last := sort.SearchInts(t.offsets, to)
	return strings.Join(t.texts[first:last], " ")
}

// Queries returns the queries of a sqlc query file by name ("-- name: X
// :one"), each with its text without comments and with single spaces.
func Queries(src []byte) map[string]string {
	queries := map[string]string{}
	name := ""
	var body []string
	flush := func() {
		if name != "" {
			queries[name] = strings.Join(body, " ")
		}
		body = nil
	}
	for line := range strings.Lines(string(src)) {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "-- name:"); ok {
			flush()
			fields := strings.Fields(rest)
			name = ""
			if len(fields) > 0 {
				name = fields[0]
				body = append(body, fields[1:]...)
			}
			continue
		}
		if at := strings.Index(line, "--"); at >= 0 {
			line = strings.TrimSpace(line[:at])
		}
		if line != "" {
			body = append(body, strings.Join(strings.Fields(line), " "))
		}
	}
	flush()
	return queries
}

// GoPackageDir returns the directory a proto file's Go code is generated
// into, from its option go_package, and false when the file names none
// under the workspace, whose import paths are cfg's (Config.PackageDir).
func GoPackageDir(src []byte, cfg *Config) (string, bool) {
	dir, _, ok := goPackage(src, cfg)
	return dir, ok
}

// goPackage reads a proto file's option go_package: the directory its Go
// code is generated into and the name in that code's package clause (what
// follows the semicolon, or the import path's last element), and false when
// the file names no directory under the workspace, whose import paths are
// cfg's.
func goPackage(src []byte, cfg *Config) (dir, name string, ok bool) {
	for line := range strings.Lines(string(src)) {
		line = strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(line, "option go_package")
		if !ok {
			continue
		}
		first := strings.IndexByte(rest, '"')
		last := strings.LastIndexByte(rest, '"')
		if first < 0 || last <= first {
			return "", "", false
		}
		importPath, name, named := strings.Cut(rest[first+1:last], ";")
		if !named {
			name = path.Base(importPath)
		}
		dir, ok := cfg.PackageDir(importPath)
		return path.Clean(dir), name, ok && dir != ""
	}
	return "", "", false
}

// DescriptorVars returns the names the generated Go code of a proto file
// may give the variable that holds the file's descriptor: File_ and the
// file's path as the code generator was given it, every character that is
// no letter or digit an underscore. The generator's root is not read here:
// one name for the path from each of its directories on, of which the
// generated code declares one.
func DescriptorVars(file string) []string {
	parts := strings.Split(file, "/")
	names := make([]string, 0, len(parts))
	for from := range parts {
		name := strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
				return r
			}
			return '_'
		}, strings.Join(parts[from:], "/"))
		names = append(names, "File_"+name)
	}
	return names
}
