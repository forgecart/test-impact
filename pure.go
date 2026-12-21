// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strconv"
)

// A pure initialiser. The initialiser of a package-level variable runs in
// every process that links its package, before any test, so that one that
// changed reaches every test of every such binary where it may act beyond
// the value it makes: register itself somewhere, write another variable,
// start something. One that is pure can do none of that. It is built only
// from literals, names (a constant, a variable or a function: reading one
// acts on nothing), the names of an imported package, the operators that
// cannot fail (and any operator between two constants, which the compiler
// evaluates), function literals (made, never called), composite literals
// of such values whose keys cannot fail to hash, the address of one,
// conversions that cannot fail (a nil pointer of a declared type among
// them), calls of pureCalls with constant arguments, the names of a type
// that pureTypeReads reads, and calls of a function of the workspace that
// returns such a value (below). No function value, no method, no value of
// a variable reaches a call of the standard library it makes, and a
// function of the workspace it calls does nothing with its arguments but
// make the value it returns of them, so it can register nothing and change
// no state that a test reads elsewhere: what changed is the variable's
// value alone, which the tests read that executed a function that names it
// (the rule of changed declarations). A call of pureCalls may still panic
// (a pattern that does not compile), alike in every test of a binary,
// since its arguments are constants, and so may a function of the
// workspace whose result makes such a call: the cheapest test of each
// binary that links the package sees it (pickCheapest). A pure initialiser
// without such a call cannot fail at all: a blank assertion,
// var _ I = (*T)(nil), is checked by the compiler alone and picks no test.
//
// A function of the workspace is one that a package of the workspace
// declares once, in files that all parse: the initialiser's own package,
// whose functions it calls by their bare names, or a package its file
// imports, whose functions it calls through the import. It is no method,
// not generic, has one result without a name and no parameter that is
// variadic or of a function type, and its body is one return statement of
// one expression (workspaceCall). A call of it is pure where its arguments
// are pure and that expression is, judged by the rules above in the scope
// of the function's own file, each parameter a pure value that is no
// constant: errors.New(msg) there is not pure, for msg is no constant. The
// expression reads no name but a parameter, a constant and the predeclared
// nil, never a variable or a function's value: what a variable holds when
// the call runs is whatever its package's initialisers and init functions
// made of it, which the text does not show, and the value the call returns
// could share it with that package. A call of a function the judgement is
// already within (a recursive one) is not pure, and neither is one more
// than pureDepth calls deep.
//
// The judgement is pureInit's, made of both versions of the variable, each
// with the functions of the workspace of its own tree: an old initialiser
// that was not pure may have registered something the recorded tests saw,
// so it keeps the rule of every binary that links the package. So does
// anything the judgement cannot tell: a call of anything else, a selector
// on a value, an index, a slice, a type assertion, a dereference, a
// receive, an operator that can fail between operands that are not
// constants, a key that may fail to hash, a conversion to a type the
// source of the package does not show to be one a conversion to cannot
// fail (an array type, a type named after another, a package outside the
// workspace), a function of the workspace of any other shape; and every
// name of a package whose files do not parse. A variable whose initialiser
// did not change but names a declaration that did (FindUses) is judged in
// the tree under test alone: a function of the workspace it calls whose
// body changed is a changed function, which reaches every test that
// executed it, and every test of a binary whose initialiser calls it
// executed it as the binary started.

// pureCalls are the functions of the standard library, by import path and
// name, that a pure initialiser may call with constant arguments, each with
// whether it may panic. Each reads its string argument and nothing else,
// returns a new value, writes no package-level state, takes no function and
// calls no method of a value: regexp.MustCompile and MustCompilePOSIX panic
// on a pattern that does not compile; errors.New does not fail.
var pureCalls = map[string]map[string]bool{
	"regexp": {"MustCompile": true, "MustCompilePOSIX": true},
	"errors": {"New": false},
}

// pureTypeReads are the methods of the reflect.Type that the standard
// library's reflect.TypeFor[T]() returns, T a type, that a pure
// initialiser may call on it: TypeFor takes no argument and makes the Type
// of T from what the compiler and the linker built, and PkgPath, Name and
// String read its names from it, take no argument, write no state and
// cannot fail, whatever the kind of T. No other method is listed: Elem,
// Key, Len, Field, In and Out panic for a type of another kind, and the
// others go beyond the type's names.
var pureTypeReads = map[string]bool{"PkgPath": true, "Name": true, "String": true}

// pureDepth is how many calls of functions of the workspace deep, one
// within the result of another, the judgement follows; a call deeper is
// not known.
const pureDepth = 8

// pureFunc is a function of the workspace that a pure initialiser may call
// (workspaceCall): its declaration, the scope of its file, and its
// package's directory and its name, by which the judgement knows it is
// within it already.
type pureFunc struct {
	decl  *ast.FuncDecl
	scope initScope
	key   string
}

// pureInit judges the initialisers of a variable specification: why is ""
// when they are pure, else what keeps one from being so; fails is set when
// a pure one may still panic when the process starts.
func pureInit(spec *ast.ValueSpec, scope initScope) (why string, fails bool) {
	for _, value := range spec.Values {
		w, f := scope.pure(value, nil)
		if w != "" && scope.types != nil && scope.types.declares != nil && scope.types.declares("") {
			// declaredIn's empty name: a file of the package does not
			// parse, and may declare any name.
			return "a file of its package does not parse, so what its names are cannot be told", false
		}
		if w != "" {
			return w, false
		}
		fails = fails || f
	}
	return "", fails
}

// pure is pureInit for one expression. elided is the type a composite
// literal without one takes from the literal around it; nil where there is
// none.
func (sc initScope) pure(e ast.Expr, elided ast.Expr) (why string, fails bool) {
	switch x := e.(type) {
	case *ast.BasicLit, *ast.FuncLit:
		return "", false
	case *ast.Ident:
		return sc.pureName(x), false
	case *ast.SelectorExpr:
		if name, ok := x.X.(*ast.Ident); ok && sc.packageName(name.Name) {
			return sc.pureName(x), false
		}
		return "it selects " + types.ExprString(x) + " on a value", false
	case *ast.ParenExpr:
		return sc.pure(x.X, nil)
	case *ast.UnaryExpr:
		if x.Op == token.ARROW {
			return "it receives from a channel", false
		}
		if inertUnary[x.Op] {
			return sc.pure(x.X, nil)
		}
	case *ast.BinaryExpr:
		if inertBinary[x.Op] {
			why, fails := sc.pure(x.X, nil)
			if why != "" {
				return why, false
			}
			why, more := sc.pure(x.Y, nil)
			return why, why == "" && (fails || more)
		}
		if sc.constant(x.X) && sc.constant(x.Y) {
			return "", false
		}
	case *ast.CompositeLit:
		return sc.pureLiteral(x, elided)
	case *ast.CallExpr:
		return sc.pureCall(x)
	}
	return "it evaluates " + types.ExprString(e) + ", which may fail or act at run time", false
}

// pureLiteral: a composite literal is pure when its elements are, and each
// key cannot fail to hash (inertKey).
func (sc initScope) pureLiteral(lit *ast.CompositeLit, elided ast.Expr) (why string, fails bool) {
	typ := lit.Type
	if typ == nil {
		typ = elided
	}
	keys, elem := sc.literalKeys(typ)
	for _, element := range lit.Elts {
		value := element
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if !sc.inertKey(pair.Key, keys) {
				return "a key of its literal, " + types.ExprString(pair.Key) + ", may fail to hash", false
			}
			value = pair.Value
		}
		why, more := sc.pure(value, elem)
		if why != "" {
			return why, false
		}
		fails = fails || more
	}
	return "", fails
}

// pureName judges a name that is read, bare or through an import's name:
// outside a function of the workspace, reading any name acts on nothing.
// Within one (workspaceCall), only a parameter, a constant and the
// predeclared nil are read.
func (sc initScope) pureName(e ast.Expr) string {
	if len(sc.calls) == 0 {
		return ""
	}
	if name, ok := e.(*ast.Ident); ok && (sc.params[name.Name] || name.Name == "nil" && !sc.types.declares("nil")) {
		return ""
	}
	if sc.constant(e) {
		return ""
	}
	return "it reads " + types.ExprString(e) + ", which is not known to be a parameter or a constant"
}

// pureCall: a conversion that cannot fail of a pure value, a call of
// pureCalls with constant arguments, a read of pureTypeReads, or a call of
// a function of the workspace (workspaceCall): one the package declares,
// by its bare name, or one a workspace package the file imports declares,
// through the import.
func (sc initScope) pureCall(call *ast.CallExpr) (why string, fails bool) {
	if sc.conversions.runsNothing(call) || sc.nilPointer(call) {
		return "", false
	}
	if len(call.Args) == 1 && !call.Ellipsis.IsValid() && sc.convertible(call.Fun) {
		return sc.pure(call.Args[0], nil)
	}
	if sc.typeRead(call) {
		return "", false
	}
	name := types.ExprString(call.Fun)
	switch fun := call.Fun.(type) {
	case *ast.SelectorExpr:
		q, ok := fun.X.(*ast.Ident)
		if !ok || !sc.packageName(q.Name) {
			break
		}
		if panics, known := pureCalls[sc.stdImport(q.Name)][fun.Sel.Name]; known {
			for _, arg := range call.Args {
				if !sc.constant(arg) {
					return "it calls " + name + " with " + types.ExprString(arg) + ", which is no constant", false
				}
			}
			return "", panics
		}
		if importPath := sc.importOf(q.Name); importPath != "" && sc.types.importedFuncs != nil {
			if fn, ok := sc.types.importedFuncs(importPath, fun.Sel.Name); ok {
				return sc.workspaceCall(call, name, fn)
			}
		}
	case *ast.Ident:
		if !sc.params[fun.Name] && sc.types != nil && sc.types.funcs != nil {
			if fn, ok := sc.types.funcs(fun.Name); ok {
				return sc.workspaceCall(call, name, fn)
			}
		}
	}
	return "it calls " + name + ", which is not known to act on its arguments alone", false
}

// workspaceCall judges a call of a function of the workspace, which call
// names name. Its arguments are judged where the call stands, and the
// expression it returns in the scope of its own file, with its parameters
// for names that hold pure values, no constants: what the expression does
// with them, the function does with the arguments. A function of another
// shape (returned), one the judgement is within already and one more than
// pureDepth calls deep are not pure.
func (sc initScope) workspaceCall(call *ast.CallExpr, name string, fn pureFunc) (why string, fails bool) {
	result, params, ok := returned(fn.decl)
	if !ok || call.Ellipsis.IsValid() || len(call.Args) != len(params) || len(sc.calls) >= pureDepth {
		return "it calls " + name + ", which is not known to act on its arguments alone", false
	}
	if slices.Contains(sc.calls, fn.key) {
		return "it calls " + name + ", which is recursive", false
	}
	for _, arg := range call.Args {
		why, more := sc.pure(arg, nil)
		if why != "" {
			return why, false
		}
		fails = fails || more
	}
	within := fn.scope
	within.params = map[string]bool{}
	for _, param := range params {
		within.params[param] = true
	}
	within.calls = append(slices.Clip(sc.calls), fn.key)
	why, more := within.pure(result, nil)
	if why != "" {
		return "it calls " + name + ", whose result is not pure: " + why, false
	}
	return "", fails || more
}

// returned returns the one expression a function of the workspace returns
// and the names of its parameters, one for each ("_" for one without a
// name). ok is false for a method, a generic function, one whose body is
// anything but a return statement of one expression, one without exactly
// one result or with a named one, and one with a parameter that is
// variadic or of a function type.
func returned(fn *ast.FuncDecl) (result ast.Expr, params []string, ok bool) {
	t := fn.Type
	if fn.Recv != nil || t.TypeParams != nil || fn.Body == nil || len(fn.Body.List) != 1 {
		return nil, nil, false
	}
	ret, isReturn := fn.Body.List[0].(*ast.ReturnStmt)
	if !isReturn || len(ret.Results) != 1 || t.Results == nil || len(t.Results.List) != 1 || len(t.Results.List[0].Names) != 0 {
		return nil, nil, false
	}
	for _, field := range t.Params.List {
		switch ast.Unparen(field.Type).(type) {
		case *ast.Ellipsis, *ast.FuncType:
			return nil, nil, false
		}
		if len(field.Names) == 0 {
			params = append(params, "_")
		}
		for _, param := range field.Names {
			params = append(params, param.Name)
		}
	}
	return ret.Results[0], params, true
}

// typeRead reports whether call is reflect.TypeFor[T]() followed by a
// method of pureTypeReads, reflect being the standard library's package
// that the file imports. The compiler takes nothing but a type for T, and
// a type runs no code.
func (sc initScope) typeRead(call *ast.CallExpr) bool {
	method, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || len(call.Args) != 0 || !pureTypeReads[method.Sel.Name] {
		return false
	}
	typeFor, ok := ast.Unparen(method.X).(*ast.CallExpr)
	if !ok || len(typeFor.Args) != 0 {
		return false
	}
	index, ok := typeFor.Fun.(*ast.IndexExpr)
	if !ok {
		return false
	}
	fun, ok := index.X.(*ast.SelectorExpr)
	if !ok || fun.Sel.Name != "TypeFor" {
		return false
	}
	q, ok := fun.X.(*ast.Ident)
	return ok && sc.packageName(q.Name) && sc.stdImport(q.Name) == "reflect"
}

// nilPointer reports whether call converts the predeclared nil to a
// pointer to a type that the package, or a workspace package the file
// imports, declares (any type, an alias among them): a nil pointer of any
// type is made without running code or failing. The nil is the predeclared
// one where the package declares no nil of its own; and a name that is a
// type there, *T can be no dereference of a function's pointer.
func (sc initScope) nilPointer(call *ast.CallExpr) bool {
	if len(call.Args) != 1 || call.Ellipsis.IsValid() || sc.types == nil || sc.types.declares("nil") || sc.params["nil"] {
		return false
	}
	if arg, ok := call.Args[0].(*ast.Ident); !ok || arg.Name != "nil" {
		return false
	}
	fun := call.Fun
	for paren, ok := fun.(*ast.ParenExpr); ok; paren, ok = fun.(*ast.ParenExpr) {
		fun = paren.X
	}
	star, ok := fun.(*ast.StarExpr)
	if !ok {
		return false
	}
	switch t := star.X.(type) {
	case *ast.Ident:
		return !sc.params[t.Name] && sc.types.typeNames != nil && sc.types.typeNames(t.Name)
	case *ast.SelectorExpr:
		q, ok := t.X.(*ast.Ident)
		if !ok || !sc.packageName(q.Name) || sc.types.importedTypeNames == nil {
			return false
		}
		importPath := sc.importOf(q.Name)
		return importPath != "" && sc.types.importedTypeNames(importPath, t.Sel.Name)
	}
	return false
}

// stdImport returns the path of the standard library package of pureCalls,
// or reflect, that the file imports under a name; "" for any other name.
func (sc initScope) stdImport(name string) string {
	for _, spec := range sc.imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || pureCalls[importPath] == nil && importPath != "reflect" {
			continue
		}
		if spec.Name != nil && spec.Name.Name == name || spec.Name == nil && path.Base(importPath) == name {
			return importPath
		}
	}
	return ""
}

// convertible reports whether fun is a type a conversion to cannot fail,
// whatever value is converted: a predeclared type the package does not
// declare anew, a slice, map, channel, function or interface type literal,
// a pointer to such a type, or a type the package or a workspace package it
// imports declares as one (pureDecls); never an array type, which a slice
// converts to only when it is long enough.
func (sc initScope) convertible(fun ast.Expr) bool {
	switch t := fun.(type) {
	case *ast.ParenExpr:
		return sc.convertible(t.X)
	case *ast.StarExpr:
		return sc.convertible(t.X)
	case *ast.ArrayType:
		return t.Len == nil
	case *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType:
		return true
	case *ast.Ident:
		if sc.types == nil || sc.params[t.Name] {
			return false
		}
		if _, isType := types.Universe.Lookup(t.Name).(*types.TypeName); isType && !sc.types.declares(t.Name) {
			return true
		}
		return sc.types.convertible != nil && sc.types.convertible(t.Name)
	case *ast.SelectorExpr:
		q, ok := t.X.(*ast.Ident)
		if !ok || !sc.packageName(q.Name) || sc.types.importedConvertible == nil {
			return false
		}
		importPath := sc.importOf(q.Name)
		return importPath != "" && sc.types.importedConvertible(importPath, t.Sel.Name)
	}
	return false
}

// constant reports whether an expression is a constant: a literal, true or
// false, a constant of the package or of a workspace package the file
// imports (pureDecls), or an operator on constants. A parameter is none,
// whatever name it hides.
func (sc initScope) constant(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		if sc.types == nil || sc.params[x.Name] {
			return false
		}
		if (x.Name == "true" || x.Name == "false") && !sc.types.declares(x.Name) {
			return true
		}
		return sc.types.constants != nil && sc.types.constants(x.Name)
	case *ast.SelectorExpr:
		q, ok := x.X.(*ast.Ident)
		if !ok || !sc.packageName(q.Name) || sc.types.importedConstants == nil {
			return false
		}
		importPath := sc.importOf(q.Name)
		return importPath != "" && sc.types.importedConstants(importPath, x.Sel.Name)
	case *ast.ParenExpr:
		return sc.constant(x.X)
	case *ast.UnaryExpr:
		return x.Op != token.ARROW && x.Op != token.AND && sc.constant(x.X)
	case *ast.BinaryExpr:
		return sc.constant(x.X) && sc.constant(x.Y)
	}
	return false
}

// pureDecls are what a pure initialiser asks of the names one package
// declares, read from all of its Go files, test files among them, as
// pureNames reads them.
type pureDecls struct {
	// constants are the names every file that declares one declares as a
	// constant; convertible those every file that declares one declares as
	// a type a conversion to cannot fail; typeNames those every such file
	// declares as a type of any kind.
	constants, convertible, typeNames map[string]bool
	// funcs are the functions, no methods, of the names one file of the
	// package declares and no other file declares at all.
	funcs map[string]packageFunc
}

// packageFunc is a function of a package as pureNames reads it: its
// declaration, and the imports of the file that declares it.
type packageFunc struct {
	decl    *ast.FuncDecl
	imports []*ast.ImportSpec
}

// pureNames reads the constants and the convertible types of one package:
// a type, not generic, declared as a struct, slice, map, channel, function,
// interface or pointer type literal, or as a predeclared type that the
// package does not declare anew. A name some file declares as anything else
// (another build of the package may) is neither, and a file that does not
// parse leaves the package with none. It reads the functions of the
// package too, of the names only one of its files declares: one of a name
// two files declare (two builds of the package) is none.
func pureNames(files [][]byte) pureDecls {
	constants, convertible, other := map[string]bool{}, map[string]bool{}, map[string]bool{}
	typeNames, values := map[string]bool{}, map[string]bool{}
	declared := map[string]bool{}
	funcs, times := map[string]packageFunc{}, map[string]int{}
	// renamed are the types declared as a predeclared type's name, judged
	// once every name of the package is known.
	renamed := map[string][]string{}
	for _, src := range files {
		if src == nil {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
		if err != nil {
			return pureDecls{}
		}
		for name := range packageNames(file) {
			declared[name] = true
			times[name]++
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
				other[fn.Name.Name] = true
				values[fn.Name.Name] = true
				funcs[fn.Name.Name] = packageFunc{decl: fn, imports: file.Imports}
			}
			d, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					for _, name := range s.Names {
						values[name.Name] = true
						if d.Tok == token.CONST {
							constants[name.Name] = true
						} else {
							other[name.Name] = true
						}
					}
				case *ast.TypeSpec:
					name := s.Name.Name
					typeNames[name] = true
					switch t := s.Type.(type) {
					case *ast.StructType, *ast.MapType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType, *ast.StarExpr:
						convertible[name] = true
					case *ast.ArrayType:
						convertible[name] = true
						if t.Len != nil {
							other[name] = true
						}
					case *ast.Ident:
						convertible[name] = true
						renamed[name] = append(renamed[name], t.Name)
					default:
						other[name] = true
					}
					if s.TypeParams != nil {
						other[name] = true
					}
				}
			}
		}
	}
	for name, of := range renamed {
		for _, predeclared := range of {
			if _, isType := types.Universe.Lookup(predeclared).(*types.TypeName); !isType || declared[predeclared] {
				other[name] = true
			}
		}
	}
	for name := range convertible {
		if constants[name] {
			other[name] = true
		}
	}
	for name := range other {
		delete(constants, name)
		delete(convertible, name)
	}
	for name := range values {
		delete(typeNames, name)
	}
	for name := range funcs {
		// packageNames counts no init function, which no code can call.
		if times[name] != 1 {
			delete(funcs, name)
		}
	}
	return pureDecls{constants: constants, convertible: convertible, typeNames: typeNames, funcs: funcs}
}
