// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"cmp"
	"go/ast"
	"slices"
	"strconv"
)

// An entry may be a function that the program calls as it starts, to add what
// the entry stands for: all commands of one context, say. That call runs in
// every test that starts the program, and of a new entry no record says what it
// does there. entryWalk reads the function for what could reach a test that
// names nothing of what it adds: it, or a function or a method of its package
// that it calls, names a variable of the package, which other code may read, or
// starts a goroutine. What it holds in function literals runs when what it adds
// is called, and so, by the word of the config, does a function that stands in
// a field of the entry.
type entryWalk struct {
	s *selection
	// vars are the package-level variables of a package, by its directory, and
	// seen the functions and methods read.
	vars map[string]map[string]bool
	seen map[string]bool
}

// startsMore says what a function that a statement hands to a writer may do
// beside adding what the entry stands for (entryWalk), "" for nothing. The
// statement stands in an init function of file, of the package in dir, and
// writes a registry (registryCall).
func (s *selection) startsMore(dir string, file *ast.File, stmt ast.Stmt) string {
	w := entryWalk{s: s, vars: map[string]map[string]bool{}, seen: map[string]bool{}}
	why := ""
	for _, arg := range stmt.(*ast.ExprStmt).X.(*ast.CallExpr).Args {
		switch x := ast.Unparen(arg).(type) {
		case *ast.Ident:
			why = cmp.Or(why, w.function(dir, x.Name, false, " "))
		case *ast.FuncLit:
			if does := w.body(dir, file, x.Body); does != "" {
				why = cmp.Or(why, "its function "+does)
			}
		case *ast.SelectorExpr:
			of, ok := x.X.(*ast.Ident)
			for _, spec := range file.Imports {
				name := ""
				if spec.Name != nil {
					name = spec.Name.Name
				}
				importPath, _ := strconv.Unquote(spec.Path.Value)
				if inner, in := s.in.Config.PackageDir(importPath); ok && in && slices.Contains(importNames(name, importPath, s.resolver(dir, false)), of.Name) {
					why = cmp.Or(why, w.function(inner, x.Sel.Name, false, " "))
				}
			}
		}
	}
	return why
}

// function reads the function of a name of the package in dir, or every method
// of that name, and says of the first that does more what it does, after its
// name and by.
func (w entryWalk) function(dir, name string, method bool, by string) string {
	key := dir + " " + name + " " + strconv.FormatBool(method)
	if w.seen[key] {
		return ""
	}
	w.seen[key] = true
	files, _ := w.s.parsedFiles(dir)
	for _, f := range files {
		if f.file == nil {
			// The package is not built: no test of it runs.
			continue
		}
		for _, decl := range f.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != name || (fn.Recv != nil) != method || fn.Body == nil {
				continue
			}
			if why := w.body(dir, f.file, fn.Body); why != "" {
				return funcName(fn) + by + why
			}
		}
	}
	return ""
}

// body reads the body of a function of file, of the package in dir.
func (w entryWalk) body(dir string, file *ast.File, body *ast.BlockStmt) string {
	vars, why, selected := w.variables(dir), "", map[*ast.Ident]bool{}
	of := storeFunc{file: parsedFile{file: file}}
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.GoStmt:
			why = cmp.Or(why, "starts a goroutine")
		case *ast.SelectorExpr:
			selected[x.Sel] = true
		case *ast.CallExpr:
			called := ""
			switch fun := generic(x.Fun).(type) {
			case *ast.Ident:
				if ofPackage(of, fun) {
					called = w.function(dir, fun.Name, false, ", which ")
				}
			case *ast.SelectorExpr:
				called = w.function(dir, fun.Sel.Name, true, ", which ")
			}
			if called != "" {
				why = cmp.Or(why, "calls "+called)
			}
		case *ast.Ident:
			if !selected[x] && vars[x.Name] && ofPackage(of, x) {
				why = cmp.Or(why, "names "+x.Name+", a variable of its package")
			}
		}
		return why == ""
	})
	return why
}

// variables returns the names of the package-level variables of the package in
// dir.
func (w entryWalk) variables(dir string) map[string]bool {
	vars, ok := w.vars[dir]
	if !ok {
		vars = map[string]bool{}
		files, _ := w.s.parsedFiles(dir)
		for _, f := range files {
			if f.file == nil {
				continue
			}
			for _, spec := range variables(f.file) {
				for _, name := range spec.Names {
					vars[name.Name] = name.Name != "_"
				}
			}
		}
		w.vars[dir] = vars
	}
	return vars
}

// generic is what a call calls, without the types it hands a generic function.
func generic(fun ast.Expr) ast.Expr {
	switch x := ast.Unparen(fun).(type) {
	case *ast.IndexExpr:
		return ast.Unparen(x.X)
	case *ast.IndexListExpr:
		return ast.Unparen(x.X)
	default:
		return x
	}
}
