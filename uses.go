// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"strconv"
)

// Uses is where a Go file names a changed declaration of a package.
type Uses struct {
	// Package is the name in the file's package clause.
	Package string
	// Funcs are the functions that name one, as a recording names them.
	Funcs []string
	// Decls are the package-level constants, variables and types whose
	// declaration names one: they changed with it.
	Decls []string
	// Vars is true when one of Decls is a variable; Live when the
	// initialiser of one calls or receives.
	Vars, Live bool
	// Impure says why the initialiser of a Live one is not pure (pureInit),
	// "" when each is; Probe is true when a pure one may still fail when
	// the process starts, and FromProto when a proto file showed one to be
	// pure (protoVar).
	Impure    string
	Probe     bool
	FromProto bool
}

// FindUses reads a Go file for the places that name a changed declaration
// of the package importPath, whose package clause says pkg. names are the
// package-level names: a file of the package itself (same) names them bare,
// another file through its import of the package. members are fields and
// methods: any file may read one on a value it was handed, whether or not
// it imports the package, so a selector or a literal's key of that name
// counts wherever it stands. The search goes by name, not by type: a local
// name that only looks the same counts too, never the other way round. A
// selector on the name of an import names that package's declaration, never
// one of the file's own package, and no field or method of a value: it
// counts for a member only where the name may stand for something else
// (importNames, hides).
func FindUses(src []byte, importPath, pkg string, same bool, names, members map[string]bool) (Uses, bool) {
	return findUses(src, importPath, pkg, same, names, members, nil, nil)
}

// findUses is FindUses that also knows which names are struct types the
// package importPath declares (structTypes), asked only of a nil converted
// to a pointer to one of them in an initialiser, which runs nothing (inert).
// A nil isStruct knows none. known knows the file's own package in the
// tree under test, which pureInit asks of a Live initialiser; nil knows
// nothing of it.
func findUses(src []byte, importPath, pkg string, same bool, names, members map[string]bool, isStruct func(string) bool, known *typeResolver) (Uses, bool) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return Uses{}, false
	}
	uses := Uses{Package: file.Name.Name}
	own := same && file.Name.Name == pkg
	bare := own
	qualifiers := map[string]bool{}
	// imported are the names the file gives its imports: a selector on one
	// names that package's declaration, never one of the file's own package
	// (the language declares no name in both the file block and the
	// package block). An import whose package clause is not the last
	// element of its path is not known by that name here. given are the
	// names that are certain: the file writes it, or the import is a
	// package of the workspace whose clause is known. assumed are those an
	// import may have where neither is so (importNames).
	imported, given, assumed := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, spec := range file.Imports {
		at, err := strconv.Unquote(spec.Path.Value)
		switch {
		case err != nil:
		case spec.Name == nil:
			imported[path.Base(at)] = true
			if known != nil && known.clause != nil && known.clause(at) != "" {
				given[known.clause(at)] = true
			} else {
				for _, name := range importNames("", at, known) {
					assumed[name] = true
				}
			}
		case spec.Name.Name != "." && spec.Name.Name != "_":
			imported[spec.Name.Name], given[spec.Name.Name] = true, true
		}
		if err != nil || at != importPath {
			continue
		}
		switch {
		case spec.Name == nil:
			qualifiers[pkg] = true
		case spec.Name.Name == ".":
			bare = true
		case spec.Name.Name != "_":
			qualifiers[spec.Name.Name] = true
		}
	}
	if len(names) > 0 && !bare && len(qualifiers) == 0 && len(members) == 0 {
		return uses, true
	}
	scope := newInitScope(file.Imports, known, nilConversions{isStruct: known.structTypes(), bare: true})
	// isImport reports whether the name a selector within decl stands on can
	// only be an import's: a certain one (given), or one an import may have
	// where nothing else can be meant (packageName), and in either case one
	// decl does not declare again.
	isImport := func(name string, decl ast.Node) bool {
		return (given[name] || assumed[name] && scope.packageName(name)) && !hides(decl, name)
	}
	// named reports whether node, a part of the declaration decl, names one.
	named := func(decl, node ast.Node) bool {
		found := false
		ast.Inspect(node, func(n ast.Node) bool {
			switch e := n.(type) {
			case *ast.SelectorExpr:
				x, ok := e.X.(*ast.Ident)
				if ok && qualifiers[x.Name] && names[e.Sel.Name] {
					found = true
				}
				if members[e.Sel.Name] && !(ok && isImport(x.Name, decl)) {
					found = true
				}
				if ok && imported[x.Name] {
					// Neither the import's name nor its package's Sel is
					// a name of the file's own package, but for a name
					// that package declared before and the import took, or
					// one that only the import's path has.
					found = found || bare && names[x.Name]
					return false
				}
			case *ast.KeyValueExpr:
				if key, ok := e.Key.(*ast.Ident); ok && members[key.Name] {
					found = true
				}
			case *ast.Ident:
				if bare && names[e.Name] {
					found = true
				}
			}
			return !found
		})
		return found
	}
	conversions := nilConversions{isStruct: isStruct, bare: own, qualifiers: qualifiers}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			// The function's own name is no use of it.
			hit := d.Body != nil && named(d, d.Body) || named(d, d.Type)
			if d.Recv != nil {
				hit = hit || named(d, d.Recv)
			}
			if hit {
				uses.Funcs = append(uses.Funcs, funcName(d))
			}
		case *ast.GenDecl:
			// A constant without a value repeats the one above it.
			var governing *ast.ValueSpec
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					if named(s, s.Type) {
						uses.Decls = append(uses.Decls, s.Name.Name)
					}
				case *ast.ValueSpec:
					if governing == nil || d.Tok == token.VAR || s.Type != nil || len(s.Values) > 0 {
						governing = s
					}
					hit := governing.Type != nil && named(governing, governing.Type)
					for _, value := range governing.Values {
						hit = hit || named(governing, value)
					}
					if !hit {
						continue
					}
					for _, name := range s.Names {
						uses.Decls = append(uses.Decls, name.Name)
					}
					if d.Tok != token.VAR {
						continue
					}
					uses.Vars = true
					if inert(s, conversions) {
						continue
					}
					uses.Live = true
					answered := known.answered()
					why, probe := pureInit(s, scope)
					switch {
					case why != "" && uses.Impure == "":
						uses.Impure = "the initialiser of " + s.Names[0].Name + " is not pure: " + why
					case why == "":
						uses.Probe = uses.Probe || probe
						uses.FromProto = uses.FromProto || known.answered() > answered
					}
				}
			}
		}
	}
	return uses, true
}

// hides reports whether a top-level declaration may declare name within
// itself, so that a selector on it need not stand on the import of that
// name: a parameter, a receiver, a result, a type parameter, a variable, a
// constant or a type. Whatever declares a name holds it as an identifier of
// its own, and an import is named as the operand of a selector alone. So
// every identifier of the declaration counts, but for the operand of a
// selector and what one selects, a key of a composite literal, all of a
// struct type and of an interface type, and the declared function's own
// name: none of these declares a name for the code around it.
func hides(decl ast.Node, name string) bool {
	hidden := false
	var visit func(ast.Node) bool
	visit = func(n ast.Node) bool {
		switch e := n.(type) {
		case *ast.Ident:
			hidden = hidden || e.Name == name
		case *ast.FuncDecl:
			if e.Recv != nil {
				ast.Inspect(e.Recv, visit)
			}
			ast.Inspect(e.Type, visit)
			if e.Body != nil {
				ast.Inspect(e.Body, visit)
			}
			return false
		case *ast.SelectorExpr:
			if _, operand := e.X.(*ast.Ident); !operand {
				ast.Inspect(e.X, visit)
			}
			return false
		case *ast.KeyValueExpr:
			if _, key := e.Key.(*ast.Ident); !key {
				ast.Inspect(e.Key, visit)
			}
			ast.Inspect(e.Value, visit)
			return false
		case *ast.StructType, *ast.InterfaceType:
			return false
		}
		return !hidden
	}
	ast.Inspect(decl, visit)
	return hidden
}

// nilConversions are the struct types of one package as a file names them:
// bare when the file is of that package, through its qualifiers when the
// file imports it. isStruct answers whether a name is one of them; nil
// answers no for every name.
type nilConversions struct {
	isStruct   func(name string) bool
	bare       bool
	qualifiers map[string]bool
}

// runsNothing reports whether call is (*T)(nil) or (*q.T)(nil) with T one of
// the struct types. Such a conversion executes no code and cannot panic:
// a pointer to a struct type is converted from a pointer, unsafe.Pointer or
// the untyped nil, never from a slice, whatever the identifier nil denotes.
// A pointer to an array type is not so: a package that declares its own nil
// as a slice converts it, and panics when it is too short.
func (k nilConversions) runsNothing(call *ast.CallExpr) bool {
	if len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return false
	}
	if arg, ok := call.Args[0].(*ast.Ident); !ok || arg.Name != "nil" {
		return false
	}
	paren, ok := call.Fun.(*ast.ParenExpr)
	if !ok {
		return false
	}
	star, ok := paren.X.(*ast.StarExpr)
	if !ok {
		return false
	}
	switch t := star.X.(type) {
	case *ast.Ident:
		return k.bare && k.isStruct != nil && k.isStruct(t.Name)
	case *ast.SelectorExpr:
		q, ok := t.X.(*ast.Ident)
		return ok && k.qualifiers[q.Name] && k.isStruct != nil && k.isStruct(t.Sel.Name)
	}
	return false
}

// structTypes returns the names of the types the Go files of one package
// declare as a struct type literal (type T struct{...}, or an alias of one),
// not generic. A name some file declares as any other type (another build
// of the package may) is left out, and a file that does not parse adds
// nothing.
func structTypes(files [][]byte) map[string]bool {
	structs, other := map[string]bool{}, map[string]bool{}
	for _, src := range files {
		if src == nil {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, decl := range file.Decls {
			d, ok := decl.(*ast.GenDecl)
			if !ok || d.Tok != token.TYPE {
				continue
			}
			for _, spec := range d.Specs {
				t, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				if _, literal := t.Type.(*ast.StructType); literal && t.TypeParams == nil {
					structs[t.Name.Name] = true
				} else {
					other[t.Name.Name] = true
				}
			}
		}
	}
	for name := range other {
		delete(structs, name)
	}
	return structs
}
