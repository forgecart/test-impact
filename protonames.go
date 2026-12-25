// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strings"
)

// Which names of Go code stand for a descriptor (protoseers.go).
//
// There are no types to ask: the code the workspace generates is not there,
// and what imports it does not build. A name stands for a descriptor by what
// its declaration says: the type it is given, or what it is set to. A
// registry of descriptors counts as one, and so do a list of them, a function
// that returns one, and a value one of whose fields the same declaration sets
// to one. A field and a method, whose value the text does not show the type
// of, stand for one where a type of the file's package or of one it imports
// has one of that name that does.

// descriptorCode is what the declarations of the workspace's packages say of
// descriptors.
type descriptorCode struct {
	// kept are the variables of each package that stand for a descriptor and
	// its functions that return one, and members the fields and the methods
	// of its types that do, by the package's directory.
	kept, members map[string]map[string]bool
	// shown are the exported ones of both, and takers the methods that take a
	// descriptor, of every package.
	shown, takers map[string]bool
}

// descriptorGetters are the methods that return a descriptor and whose names
// do not say so (namesDescriptor).
var descriptorGetters = map[string]bool{"ByName": true, "FindDescriptorByName": true, "FindFileByPath": true, "Parent": true, "ParentFile": true}

// descriptorWords are parts of what makes a name stand for a descriptor
// (namesDescriptor, descriptorGetters): a file without one declares none.
var descriptorWords = []string{"Descriptor", "File_", "ServiceDesc", "GlobalFiles", "GlobalTypes", "protoregistry", "ByName(", "FindFileByPath(", "Parent()", "ParentFile()"}

// namesDescriptor reports whether a name is that of a descriptor the
// generated code declares, of a registry that holds all of them, or of a type
// of descriptors, gRPC's own of a service (ServiceDesc) among them.
func namesDescriptor(name string) bool {
	return strings.HasPrefix(name, "File_") || strings.HasSuffix(name, "ServiceDesc") || strings.HasSuffix(strings.TrimSuffix(name, "s"), "Descriptor") || name == "GlobalFiles" || name == "GlobalTypes"
}

// readDescriptorCode reads what the packages of the workspace declare in the
// tree under test into p, their test files too where tests says so.
func (s *selection) readDescriptorCode(p *protoSources, tests func(dir string) bool) {
	code := descriptorCode{kept: map[string]map[string]bool{}, members: map[string]map[string]bool{}, shown: map[string]bool{}, takers: map[string]bool{}}
	p.newcomers.code = code
	// vars are the declarations of variables, with the imports of their files.
	type fileVars struct {
		imports descriptorImports
		decl    *ast.GenDecl
	}
	var vars []fileVars
	for dir := range s.in.Map.Packages {
		code.kept[dir], code.members[dir] = map[string]bool{}, map[string]bool{}
		files := s.in.Source.GoFiles(dir)
		if tests(dir) {
			files = append(files, s.in.Source.TestFiles(dir)...)
		}
		for _, name := range files {
			// What a build left in the working tree is not in it.
			src := s.in.Source.New(name)
			if !p.tree[name] || !slices.ContainsFunc(descriptorWords, func(word string) bool { return bytes.Contains(src, []byte(word)) }) {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
			if err != nil {
				// It is judged where it is asked (sightings).
				continue
			}
			imports := p.newcomers.importsOf(dir, file)
			for _, decl := range file.Decls {
				if d, ok := decl.(*ast.GenDecl); ok && d.Tok == token.VAR {
					vars = append(vars, fileVars{imports, d})
					continue
				}
				code.read(dir, decl)
			}
		}
	}
	// A variable may be set to one that is declared below it, in another file
	// or in another package.
	for grew := true; grew; {
		grew = false
		for _, v := range vars {
			names, kept := v.imports.bindings().of(v.decl), code.kept[v.imports.dir]
			for name := range packageNames(&ast.File{Decls: []ast.Decl{v.decl}}) {
				if names.held[name] && !kept[name] {
					kept[name], grew = true, true
				}
			}
		}
	}
	for _, every := range []map[string]map[string]bool{code.kept, code.members} {
		for _, names := range every {
			for name := range names {
				if ast.IsExported(name) {
					code.shown[name] = true
				}
			}
		}
	}
}

// read notes what a function or the types of the package in dir say.
func (c descriptorCode) read(dir string, decl ast.Decl) {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		switch returns := typed(d.Type.Results); {
		case returns && d.Recv == nil:
			c.kept[dir][d.Name.Name] = true
		case returns:
			c.members[dir][d.Name.Name] = true
		}
		if d.Recv != nil && typed(d.Type.Params) {
			c.takers[d.Name.Name] = true
		}
	case *ast.GenDecl:
		ast.Inspect(d, func(node ast.Node) bool {
			if field, ok := node.(*ast.Field); ok && typed(field.Type) {
				for _, name := range field.Names {
					c.members[dir][name.Name] = true
				}
			}
			return true
		})
	}
}

// bindings are the names a declaration uses, as far as the text shows what
// they are: held those of a descriptor or of what holds one, members the
// fields and the methods that are one, and own the names the declaration
// binds itself, each with the name of the imported package its type is of
// (origin), "" where that does not show. packages are the packages the names
// of its file's imports stand for, by their directory in the workspace, and
// kept what those keep.
type bindings struct {
	held, members map[string]bool
	own           map[string]string
	packages      map[string]string
	kept          map[string]map[string]bool
}

// bindings returns the names a file has outside its declarations: those its
// package keeps, and the fields and the methods of the types of its package
// and of those it imports.
func (d descriptorImports) bindings() bindings {
	names := bindings{held: d.code.kept[d.dir], members: map[string]bool{}, packages: d.packages, kept: d.code.kept}
	maps.Copy(names.members, d.code.members[d.dir])
	for _, dir := range d.packages {
		for name := range d.code.members[dir] {
			if ast.IsExported(name) {
				names.members[name] = true
			}
		}
	}
	return names
}

// of returns the names of a declaration of the file: those outside it, and
// those it binds.
func (b bindings) of(decl ast.Decl) bindings {
	names := bindings{own: map[string]string{}, held: map[string]bool{}, members: map[string]bool{}, packages: b.packages, kept: b.kept}
	maps.Copy(names.held, b.held)
	maps.Copy(names.members, b.members)
	names.gather(decl)
	return names
}

// gather binds the names a declaration binds, by their type or by what they
// are set to.
func (b bindings) gather(decl ast.Decl) {
	ast.Inspect(decl, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.Field:
			for _, name := range x.Names {
				b.bind(name, typed(x.Type), b.origin(x.Type))
				b.members[name.Name] = b.members[name.Name] || typed(x.Type)
			}
		case *ast.ValueSpec:
			for i, name := range x.Names {
				value := x.Type
				if i < len(x.Values) {
					value = x.Values[i]
				}
				b.bind(name, typed(x.Type) || b.descriptor(value), cmp.Or(b.origin(x.Type), b.origin(value)))
			}
		case *ast.AssignStmt:
			for i, name := range x.Lhs {
				// Of several values of one call, the first is the descriptor.
				value := x.Rhs[min(i, len(x.Rhs)-1)]
				b.bind(name, i < len(x.Rhs) && b.descriptor(value), b.origin(value))
			}
		case *ast.RangeStmt:
			// What a sequence yields comes first.
			b.bind(x.Key, b.descriptor(x.X), "")
			b.bind(x.Value, b.descriptor(x.X), "")
		}
		return true
	})
}

// bind notes that a name is the declaration's own, whether it is that of a
// descriptor, and the package its type is of. What a field or an element is
// set to, the value it is one of holds.
func (b bindings) bind(name ast.Expr, descriptor bool, origin string) {
	switch x := name.(type) {
	case *ast.Ident:
		b.held[x.Name] = b.held[x.Name] || descriptor
		if was, had := b.own[x.Name]; had && was != origin {
			// It is bound twice, and not alike.
			origin = ""
		}
		b.own[x.Name] = origin
	case *ast.SelectorExpr:
		if q, ok := x.X.(*ast.Ident); ok && descriptor {
			b.held[q.Name], b.members[x.Sel.Name] = true, true
		}
	case *ast.IndexExpr:
		if q, ok := x.X.(*ast.Ident); ok && descriptor {
			b.held[q.Name] = true
		}
	}
}

// origin returns the name of the imported package that declares the type of a
// value, or what made it, as far as the text shows: that of a type of it, a
// value of such a type, or a call of a function of it or of a method of such
// a value; "" for any other.
func (b bindings) origin(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return b.own[x.Name]
	case *ast.SelectorExpr:
		if q, ok := b.imported(x.X); ok {
			return q
		}
		return b.origin(x.X)
	case *ast.StarExpr:
		return b.origin(x.X)
	case *ast.ParenExpr:
		return b.origin(x.X)
	case *ast.UnaryExpr:
		return b.origin(x.X)
	case *ast.CompositeLit:
		return b.origin(x.Type)
	case *ast.CallExpr:
		return b.origin(callee(x))
	}
	return ""
}

// imported returns the name of the imported package an expression is, which
// no name of the declaration's own hides.
func (b bindings) imported(x ast.Expr) (name string, ok bool) {
	q, isName := x.(*ast.Ident)
	if !isName {
		return "", false
	}
	if _, hidden := b.own[q.Name]; hidden {
		return "", false
	}
	_, ok = b.packages[q.Name]
	return q.Name, ok
}

// keeps reports whether a selector is a descriptor, a list of them, or a
// function that returns one: of a package of the workspace, or, of any other
// value, a field or a method.
func (b bindings) keeps(x *ast.SelectorExpr) bool {
	if q, ok := b.imported(x.X); ok && !shows(x) {
		return b.kept[b.packages[q]][x.Sel.Name]
	}
	return shows(x) || b.members[x.Sel.Name]
}

// shows reports whether the name of a selector alone says that it is a
// descriptor, a registry, or a type of either.
func shows(x *ast.SelectorExpr) bool {
	q, ok := x.X.(*ast.Ident)
	return namesDescriptor(x.Sel.Name) || ok && q.Name == "protoregistry" && (x.Sel.Name == "Files" || x.Sel.Name == "Types")
}

// typed reports whether a type, or one of a list, is one of descriptors or
// made of one; nil is none.
func typed(t ast.Node) (descriptor bool) {
	if fields, ok := t.(*ast.FieldList); ok && fields == nil || t == nil {
		return false
	}
	ast.Inspect(t, func(node ast.Node) bool {
		x, ok := node.(*ast.SelectorExpr)
		descriptor = descriptor || ok && shows(x)
		return !descriptor
	})
	return descriptor
}

// descriptor reports whether an expression is a descriptor or holds one.
func (b bindings) descriptor(e ast.Expr) bool {
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		return b.held[x.Name]
	case *ast.SelectorExpr:
		return b.keeps(x)
	case *ast.UnaryExpr:
		return b.descriptor(x.X)
	case *ast.StarExpr:
		return b.descriptor(x.X)
	case *ast.IndexExpr:
		return b.descriptor(x.X)
	case *ast.TypeAssertExpr:
		return b.descriptor(x.X) || typed(x.Type)
	case *ast.KeyValueExpr:
		return b.descriptor(x.Value)
	case *ast.CompositeLit:
		return typed(x.Type) || slices.ContainsFunc(x.Elts, b.descriptor)
	case *ast.CallExpr:
		switch fun := callee(x).(type) {
		case *ast.SelectorExpr:
			return b.keeps(fun) || descriptorGetters[fun.Sel.Name]
		case *ast.Ident:
			if fun.Name != "any" && fun.Name != "append" {
				return b.held[fun.Name]
			}
		}
		// A conversion, or a list with one more.
		return slices.ContainsFunc(x.Args, b.descriptor)
	}
	return false
}

// callee is what a call calls, without the types a generic function is given.
func callee(call *ast.CallExpr) ast.Expr {
	switch x := ast.Unparen(call.Fun).(type) {
	case *ast.IndexExpr:
		return x.X
	case *ast.IndexListExpr:
		return x.X
	default:
		return x
	}
}
