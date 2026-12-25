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
	"strings"
)

// Steady code does the same in every run that hands it the same: it starts no
// goroutine and waits for none, and goes over no map, whose order changes. It
// names no variable of a package, which other code may set, but one that is
// fixed (steadyName). And of the packages outside the workspace it names only
// steadyPackages and steadyNames, which ask neither the system nor the clock nor
// chance and hold nothing that other code sets; nor does it name a field or a
// type of the workspace that holds a value of any other (known). A function of
// the workspace that it calls is judged by itself: the record of a test holds
// each that it executed. So a test of which all this is steady, its own code
// too, executes in every run what it did in the one recorded (Rewritten).
//
// What a name stands for, and whether a range goes over a map, the type checker
// of the standard library says. It reads the packages of the workspace alone:
// what it does not know of any other counts as not steady.
var (
	steadyPackages = []string{
		"bufio", "bytes", "cmp", "container/heap", "container/list", "embed", "encoding", "encoding/base64", "encoding/binary", "encoding/hex", "encoding/json",
		"errors", "fmt", "io", "io/fs", "math", "math/bits", "path", "regexp", "slices", "sort", "strconv", "strings", "testing/fstest", "unicode", "unicode/utf16", "unicode/utf8",
	}
	steadyNames = map[string][]string{
		"context": {"Context"},
		"maps":    {"Clone", "Copy", "Equal"},
		"runtime": {"Caller", "Callers", "CallersFrames", "Frame", "FuncForPC", "GOARCH", "GOOS"},
		"testing": {"F", "M", "T", "TB"},
		"time":    {"Date", "Duration", "Hour", "Microsecond", "Millisecond", "Minute", "Month", "Nanosecond", "Second", "Time", "UTC", "Weekday"},
	}
	// Methods of these types, which an interface of the workspace may have
	// too, that ask for the time left, the zone of the system or a directory
	// of this run alone.
	unsteadyMethods = []string{"ArtifactDir", "Deadline", "Local", "TempDir"}
)

// steadyOutside reports whether steady code may name what a package outside the
// workspace declares.
func steadyOutside(importPath, name string) bool {
	return slices.Contains(steadyPackages, importPath) || slices.Contains(steadyNames[importPath], name)
}

// steadyFunc reports whether a function of one of the two trees is steady.
func (r *rewrites) steadyFunc(key string, old bool) bool {
	steady, known := r.same[treeOf(old, key)]
	if !known {
		p, decl := r.declared(key, old)
		steady = decl != nil && r.steady(p, decl, old)
		r.same[treeOf(old, key)] = steady
	}
	return steady
}

// steady reports whether a function of a package is steady (steadyPackages).
func (r *rewrites) steady(p *typedPackage, decl *ast.FuncDecl, old bool) bool {
	steady := true
	var visit func(ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.GoStmt, *ast.SelectStmt, *ast.SendStmt:
			steady = false
		case *ast.UnaryExpr:
			steady = steady && n.Op != token.ARROW
		case *ast.RangeStmt:
			steady = steady && p.inOrder(n.X)
		case *ast.CallExpr:
			// Sorted, the keys of a map come in one order.
			if in, name := p.of(n.Fun); in == "slices" && strings.HasPrefix(name, "Sorted") && len(n.Args) > 0 {
				if of, ok := n.Args[0].(*ast.CallExpr); ok {
					if in, name := p.of(of.Fun); in == "maps" && (name == "Keys" || name == "Values") {
						for _, arg := range slices.Concat(of.Args, n.Args[1:]) {
							ast.Inspect(arg, visit)
						}
						return false
					}
				}
			}
		case *ast.SelectorExpr:
			in, name := p.of(n)
			_, inner := r.in.Config.PackageDir(in)
			switch of := p.info.Uses[n.Sel]; {
			case in != "" && !inner:
				steady = steady && steadyOutside(in, name)
			case in == "" && slices.Contains(unsteadyMethods, n.Sel.Name):
				steady = false
			case in == "" && of == nil:
				// A member of a value whose type is not known here.
				steady = steady && !r.loose[treeOf(old, n.Sel.Name)]
			default:
				steady = steady && r.steadyName(p, of, old)
			}
			if in == "" {
				ast.Inspect(n.X, visit)
			}
			return false
		case *ast.KeyValueExpr:
			// The field of a type that is not known here.
			if key, ok := n.Key.(*ast.Ident); ok && p.info.ObjectOf(key) == nil && p.types.Scope().Lookup(key.Name) == nil {
				ast.Inspect(n.Value, visit)
				return false
			}
		case *ast.Ident:
			of := p.info.Uses[n]
			if of == nil {
				// It stands beside a value of a type that is not known here.
				_, of = p.types.Scope().LookupParent(n.Name, token.NoPos)
			}
			if _, declares := p.info.Defs[n]; !declares {
				steady = steady && r.steadyName(p, of, old)
			}
		}
		return steady
	}
	if decl.Recv != nil {
		ast.Inspect(decl.Recv, visit)
	}
	ast.Inspect(decl.Type, visit)
	ast.Inspect(decl.Body, visit)
	return steady
}

// steadyName reports whether steady code may name what p does: what is known,
// but no function whose body may stand elsewhere (aside), no field and no type
// that holds what is not known (known), and no variable of a package, unless
// that is fixed. Fixed is an embedded file system, and an error of errors.New or a
// pattern of regexp.MustCompile.
func (r *rewrites) steadyName(p *typedPackage, of types.Object, old bool) bool {
	switch of := of.(type) {
	case nil:
		return false
	case *types.Func:
		return of.Pkg() == nil || !r.aside(r.dirOf(p, of))
	case *types.TypeName:
		return r.known(of.Type(), map[types.Type]bool{})
	case *types.Var:
		if of.IsField() {
			return r.known(of.Type(), map[types.Type]bool{})
		}
		if of.Pkg() == nil || of.Parent() != of.Pkg().Scope() {
			return true
		}
	default:
		return true
	}
	v, ok := r.pureVarIn(r.dirOf(p, of), old, of.Name())
	if !ok || v.assigned {
		return false
	}
	made := v.spec.Type
	if v.index < len(v.spec.Values) {
		if call, ok := v.spec.Values[v.index].(*ast.CallExpr); ok {
			made = call.Fun
		}
	}
	if selector, ok := made.(*ast.SelectorExpr); ok {
		if q, ok := selector.X.(*ast.Ident); ok {
			// No argument is asked here: strconv.Itoa(os.Getpid()) is another
			// text in every run.
			switch v.scope.stdImport(q.Name) + "." + selector.Sel.Name {
			case "errors.New", "regexp.MustCompile", "regexp.MustCompilePOSIX":
				return true
			}
			return made == v.spec.Type && q.Name == "embed" && selector.Sel.Name == "FS"
		}
	}
	return false
}

// known reports whether a value of a type holds none of a type outside the
// workspace but those that steadyOutside says. The fields of a type that the
// workspace declares are asked where code names them, but for the embedded ones,
// whose methods are the type's own. seen are the types asked already.
func (r *rewrites) known(t types.Type, seen map[types.Type]bool) bool {
	if t = types.Unalias(t); seen[t] {
		return true
	}
	seen[t] = true
	switch t := t.(type) {
	case *types.Named:
		if in := t.Obj().Pkg(); in != nil {
			if _, inner := r.in.Config.PackageDir(in.Path()); !inner {
				return steadyOutside(in.Path(), t.Obj().Name())
			}
		}
		for arg := range t.TypeArgs().Types() {
			if !r.known(arg, seen) {
				return false
			}
		}
		fields, ok := t.Underlying().(*types.Struct)
		if !ok {
			return r.known(t.Underlying(), seen)
		}
		for field := range fields.Fields() {
			if field.Embedded() && !r.known(field.Type(), seen) {
				return false
			}
		}
	case *types.Struct:
		for field := range t.Fields() {
			if !r.known(field.Type(), seen) {
				return false
			}
		}
	case *types.Signature:
		for made := range t.Results().Variables() {
			if !r.known(made.Type(), seen) {
				return false
			}
		}
	case *types.Map:
		return r.known(t.Key(), seen) && r.known(t.Elem(), seen)
	case interface{ Elem() types.Type }:
		return r.known(t.Elem(), seen)
	case *types.Basic:
		return t.Kind() != types.Invalid
	}
	return true
}

// typedPackage is a package of one of the two trees, or its external test
// package, as the type checker of the standard library reads it. Of the packages
// that it imports it knows what those of the workspace declare, and of any other
// only the path and the names of types (declare). funcs are its functions by
// their keys.
type typedPackage struct {
	dir   string
	types *types.Package
	info  types.Info
	funcs map[string]*ast.FuncDecl
}

// dirOf returns the directory of the package that declares what p names.
func (r *rewrites) dirOf(p *typedPackage, of types.Object) string {
	if of.Pkg() == nil || of.Pkg() == p.types {
		return p.dir
	}
	dir, _ := r.in.Config.PackageDir(of.Pkg().Path())
	return dir
}

// declared returns a function of one of the two trees and its package, nil
// where the tree does not hold its body.
func (r *rewrites) declared(key string, old bool) (*typedPackage, *ast.FuncDecl) {
	file, _ := splitKey(key)
	for _, external := range []bool{false, true} {
		if p := r.typedIn(path.Dir(file), external, old); p.funcs[key] != nil {
			return p, p.funcs[key]
		}
	}
	return nil, nil
}

// typedIn has the type checker read the package in dir with its test files, or
// its external test package.
func (r *rewrites) typedIn(dir string, external, old bool) *typedPackage {
	at := treeOf(old, dir) + " " + strconv.FormatBool(external)
	if p, ok := r.typed[at]; ok {
		return p
	}
	p := &typedPackage{dir: dir, funcs: map[string]*ast.FuncDecl{}, info: types.Info{
		Types: map[ast.Expr]types.TypeAndValue{}, Defs: map[*ast.Ident]types.Object{}, Uses: map[*ast.Ident]types.Object{},
	}}
	r.typed[at] = p
	importPath := r.in.Config.ImportPath(dir)
	if external {
		importPath += "_test"
	}
	var files []string
	for _, file := range slices.Concat(r.filesAtMap(dir, false), r.filesAtMap(dir, true)) {
		if src := r.reader(old)(file); src != nil && external == (strings.HasSuffix(file, "_test.go") && r.externalTest(dir, src)) {
			files = append(files, file)
		}
	}
	p.types = r.check(importPath, files, old, p)
	return p
}

// check has the type checker read files of one of the two trees as a package.
// Where p is given it fills in what it finds there, else it leaves out the
// bodies of the functions. What it says is wrong is what the packages hold that
// it does not know.
func (r *rewrites) check(importPath string, files []string, old bool, p *typedPackage) *types.Package {
	var info *types.Info
	fset, parsed := token.NewFileSet(), []*ast.File{}
	for _, file := range files {
		src := r.reader(old)(file)
		tree, err := parser.ParseFile(fset, file, src, parser.SkipObjectResolution)
		if err != nil || !r.in.Config.somePass(file, src) {
			continue
		}
		r.declare(tree, old)
		parsed = append(parsed, tree)
		for _, decl := range tree.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil && p != nil {
				key := FuncKey(file, funcName(fn))
				if _, twice := p.funcs[key]; twice {
					// Two init functions have one key: no answer is of both.
					fn = nil
				}
				p.funcs[key] = fn
			}
		}
	}
	if p != nil {
		info = &p.info
	}
	checks := types.Config{Error: func(error) {}, FakeImportC: true, IgnoreFuncBodies: p == nil, Importer: importer(func(importPath string) *types.Package { return r.imports(importPath, old) })}
	checked, _ := checks.Check(importPath, fset, parsed, info)
	checked.MarkComplete()
	for _, name := range checked.Scope().Names() {
		if of, ok := checked.Scope().Lookup(name).(*types.TypeName); ok {
			if t, ok := of.Type().Underlying().(*types.Struct); ok {
				for field := range t.Fields() {
					if !r.known(field.Type(), map[types.Type]bool{}) {
						r.loose[treeOf(old, field.Name())] = true
					}
				}
			}
		}
	}
	return checked
}

// declare makes the types of packages outside the workspace that the type
// declarations of a file name known by these names, and no more of them (known).
func (r *rewrites) declare(file *ast.File, old bool) {
	outside := map[string]*types.Package{}
	for _, spec := range file.Imports {
		importPath, _ := strconv.Unquote(spec.Path.Value)
		if _, inner := r.in.Config.PackageDir(importPath); inner {
			continue
		}
		of := r.imports(importPath, old)
		name := of.Name()
		if spec.Name != nil {
			name = spec.Name.Name
		}
		outside[name] = of
	}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.TYPE {
			continue
		}
		ast.Inspect(gen, func(n ast.Node) bool {
			if selector, ok := n.(*ast.SelectorExpr); ok {
				if q, ok := selector.X.(*ast.Ident); ok && outside[q.Name] != nil && outside[q.Name].Scope().Lookup(selector.Sel.Name) == nil {
					name := types.NewTypeName(token.NoPos, outside[q.Name], selector.Sel.Name, nil)
					types.NewNamed(name, types.NewStruct(nil, nil), nil)
					outside[q.Name].Scope().Insert(name)
				}
			}
			return true
		})
	}
}

// importer is a types.Importer that knows every package.
type importer func(importPath string) *types.Package

func (i importer) Import(importPath string) (*types.Package, error) { return i(importPath), nil }

// imports returns a package as those that import it know it (typedPackage).
func (r *rewrites) imports(importPath string, old bool) *types.Package {
	at := treeOf(old, importPath)
	if p, ok := r.imported[at]; ok {
		return p
	}
	// A package outside the workspace may have another name than its path ends
	// in: what a file names of it is not known then, and not steady.
	r.imported[at] = types.NewPackage(importPath, path.Base(importPath))
	r.imported[at].MarkComplete()
	if dir, inner := r.in.Config.PackageDir(importPath); inner {
		files := slices.DeleteFunc(r.filesAtMap(dir, false), func(file string) bool { return r.reader(old)(file) == nil })
		r.imported[at] = r.check(importPath, files, old, nil)
	}
	return r.imported[at]
}

// of returns the import path and the name of what an expression names of a
// package that its file imports, "" for any other.
func (p *typedPackage) of(e ast.Expr) (importPath, name string) {
	if selector, ok := ast.Unparen(e).(*ast.SelectorExpr); ok {
		if q, ok := selector.X.(*ast.Ident); ok {
			if of, ok := p.info.Uses[q].(*types.PkgName); ok {
				return of.Imported().Path(), selector.Sel.Name
			}
		}
	}
	return "", ""
}

// inOrder reports whether a range over x goes the same way each time: it is not
// known to where x may be a map or a channel.
func (p *typedPackage) inOrder(x ast.Expr) bool {
	if call, ok := x.(*ast.CallExpr); ok {
		// None of these returns a map.
		if in, _ := p.of(call.Fun); in == "bytes" || in == "slices" || in == "strings" {
			return true
		}
	}
	of := p.info.TypeOf(x)
	if of == nil {
		return false
	}
	switch of := of.Underlying().(type) {
	case *types.Array, *types.Pointer, *types.Signature, *types.Slice:
		return true
	case *types.Basic:
		return of.Kind() != types.Invalid
	}
	return false
}
