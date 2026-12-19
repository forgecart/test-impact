// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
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
// them), and calls of pureCalls with constant arguments. No function value, no method, no value of another package's
// variable reaches a call it makes, so it can register nothing and change
// no state that a test reads elsewhere: what changed is the variable's value
// alone, which the tests read that executed a function that names it (the
// rule of changed declarations). A call of pureCalls may still panic (a
// pattern that does not compile), alike in every test of a binary, since
// its arguments are constants: the cheapest test of each binary that links
// the package sees it (pickCheapest). A pure initialiser without such a call
// cannot fail at all: a blank assertion, var _ I = (*T)(nil), is checked by
// the compiler alone and picks no test.
//
// The judgement is pureInit's, made of both versions of the variable: an
// old initialiser that was not pure may have registered something the
// recorded tests saw, so it keeps the rule of every binary that links the
// package. So does anything the judgement cannot tell: a call of anything
// else, a selector on a value, an index, a slice, a type assertion, a
// dereference, a receive, an operator that can fail between operands that
// are not constants, a key that may fail to hash, a conversion to a type
// the source of the package does not show to be one a conversion to cannot
// fail (an array type, a type named after another, a package outside the
// workspace); and every name of a package whose files do not parse.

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
	case *ast.BasicLit, *ast.Ident, *ast.FuncLit:
		return "", false
	case *ast.SelectorExpr:
		if name, ok := x.X.(*ast.Ident); ok && sc.packageName(name.Name) {
			return "", false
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

// pureCall: a conversion that cannot fail of a pure value, or a call of
// pureCalls with constant arguments.
func (sc initScope) pureCall(call *ast.CallExpr) (why string, fails bool) {
	if sc.conversions.runsNothing(call) || sc.nilPointer(call) {
		return "", false
	}
	if len(call.Args) == 1 && !call.Ellipsis.IsValid() && sc.convertible(call.Fun) {
		return sc.pure(call.Args[0], nil)
	}
	name := types.ExprString(call.Fun)
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		if q, ok := sel.X.(*ast.Ident); ok && sc.packageName(q.Name) {
			if panics, known := pureCalls[sc.stdImport(q.Name)][sel.Sel.Name]; known {
				for _, arg := range call.Args {
					if !sc.constant(arg) {
						return "it calls " + name + " with " + types.ExprString(arg) + ", which is no constant", false
					}
				}
				return "", panics
			}
		}
	}
	return "it calls " + name + ", which is not known to act on its arguments alone", false
}

// nilPointer reports whether call converts the predeclared nil to a
// pointer to a type that the package, or a workspace package the file
// imports, declares (any type, an alias among them): a nil pointer of any
// type is made without running code or failing. The nil is the predeclared
// one where the package declares no nil of its own; and a name that is a
// type there, *T can be no dereference of a function's pointer.
func (sc initScope) nilPointer(call *ast.CallExpr) bool {
	if len(call.Args) != 1 || call.Ellipsis.IsValid() || sc.types == nil || sc.types.declares("nil") {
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
		return sc.types.typeNames != nil && sc.types.typeNames(t.Name)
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

// stdImport returns the path of the standard library package the file
// imports under a name; "" for any other name.
func (sc initScope) stdImport(name string) string {
	for _, spec := range sc.imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || pureCalls[importPath] == nil {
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
		if sc.types == nil {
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
// imports (pureDecls), or an operator on constants.
func (sc initScope) constant(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		if sc.types == nil {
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
}

// pureNames reads the constants and the convertible types of one package:
// a type, not generic, declared as a struct, slice, map, channel, function,
// interface or pointer type literal, or as a predeclared type that the
// package does not declare anew. A name some file declares as anything else
// (another build of the package may) is neither, and a file that does not
// parse leaves the package with none.
func pureNames(files [][]byte) pureDecls {
	constants, convertible, other := map[string]bool{}, map[string]bool{}, map[string]bool{}
	typeNames, values := map[string]bool{}, map[string]bool{}
	declared := map[string]bool{}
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
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
				other[fn.Name.Name] = true
				values[fn.Name.Name] = true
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
	return pureDecls{constants: constants, convertible: convertible, typeNames: typeNames}
}
