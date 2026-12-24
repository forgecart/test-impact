// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
)

// codeReader reads the facts of one checked file: which values its code gives
// away, and to what (typereader.go says why, and what becomes of code that it
// cannot judge).
type codeReader struct {
	facts *typeFacts
	fset  *token.FileSet
	info  *types.Info
	pkg   *types.Package
	// under is the package under test with its test files, while a file of its
	// external test package is read.
	under *workPackage
	at    codeAt
	// scope is the scope of the file, and dir the directory of a package of
	// the workspace by its import path.
	scope *types.Scope
	dir   func(importPath string) (string, bool)
	// results are the types of the results of the function whose body is read,
	// and constant is set while a declaration of constants is.
	results  []types.Type
	constant bool
	// over are the function literals in code that the checker passed over.
	over map[*ast.FuncLit]bool
	// bases are the names that nothing declares by which the file selects
	// something: there is one for each package from outside that it imports
	// without a name. dots says that it imports one with a dot.
	bases map[string]bool
	dots  bool
}

// file reads the declarations of a file.
func (r *codeReader) file(file *ast.File) {
	r.scope = r.pkg.Scope().Innermost(file.Name.Pos())
	dir, unnamed := path.Dir(r.at.file), 0
	for _, spec := range file.Imports {
		importPath := importOf(spec)
		if _, inner := r.dir(importPath); inner || importPath == "C" || importPath == "unsafe" {
			continue
		}
		dot := spec.Name != nil && spec.Name.Name == "."
		switch {
		case outsideTypes[importPath] != "":
			if dot {
				// What it does is asked for by the name of the package.
				r.facts.unread[dir] = r.at.file + " imports " + importPath + " with a dot"
			}
		case dot:
			r.dots = true
		case spec.Name == nil:
			unnamed++
		}
	}
	for _, decl := range file.Decls {
		r.decl(decl)
	}
	if len(r.bases) > unnamed {
		// More names than packages: something of the workspace is not there.
		r.missing(strings.Join(slices.Sorted(maps.Keys(r.bases)), " or "), dir)
	}
}

// decl reads a declaration at package level.
func (r *codeReader) decl(decl ast.Decl) {
	d, isFunc := decl.(*ast.FuncDecl)
	if !isFunc {
		if decl.(*ast.GenDecl).Tok != token.IMPORT {
			r.code(decl)
		}
		return
	}
	if fn, ok := r.info.Defs[d.Name].(*types.Func); ok {
		r.method(fn)
		if d.Body == nil {
			// Its code is no Go code, and no recording names who executes it.
			r.give(fn.Signature(), nil)
		}
	}
	if d.Recv != nil {
		ast.Inspect(d.Recv, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				r.name(id)
			}
			return true
		})
	}
	if d.Body != nil {
		r.at.fn = funcName(d)
		r.function(d.Type, d.Body)
		r.at.fn = ""
	}
}

// method notes what the receiver of a method stands for.
func (r *codeReader) method(fn *types.Func) {
	receiver := fn.Signature().Recv()
	if receiver == nil {
		return
	}
	named, ok := types.Unalias(deref(receiver.Type())).(*types.Named)
	if !ok {
		return
	}
	params, of := fn.Signature().RecvTypeParams(), named.Origin().TypeParams()
	for at := range min(params.Len(), of.Len()) {
		r.facts.lead(of.At(at), params.At(at).Obj().Pos(), codeAt{file: r.at.file}, false)
	}
	// Who gets a value may call its exported methods by reflection, as a
	// template does, and read what they return whole.
	if fn.Exported() {
		r.facts.lead(fn.Signature(), named.Obj().Pos(), r.at, false)
	}
}

// function reads the code of a function.
func (r *codeReader) function(of *ast.FuncType, body *ast.BlockStmt) {
	outer := r.results
	r.results = nil
	if of.Results != nil {
		for _, field := range of.Results.List {
			for range max(len(field.Names), 1) {
				r.results = append(r.results, r.of(field.Type))
			}
		}
	}
	r.signature(of)
	r.code(body)
	r.results = outer
}

// signature reads what a function or a method takes and returns. The checker
// notes no type for that of a declaration.
func (r *codeReader) signature(of *ast.FuncType) {
	for _, fields := range []*ast.FieldList{of.TypeParams, of.Params, of.Results} {
		if fields != nil {
			r.code(fields)
		}
	}
}

// code reads a declaration, or a part of a function.
func (r *codeReader) code(node ast.Node) {
	ast.Inspect(node, func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok {
			if _ = r.of(e); !r.constant && r.startsTests(e) {
				r.facts.wide[r.at] = true
			}
		}
		switch e := n.(type) {
		case *ast.GenDecl:
			// A constant does nothing: who uses it does.
			if e.Tok == token.CONST && !r.constant {
				r.constant = true
				r.code(e)
				r.constant = false
				return false
			}
		case *ast.FuncLit:
			if _, seen := r.info.Types[e]; !seen || r.over[e] {
				r.facts.wide[r.at] = true
				return false
			}
			r.function(e.Type, e.Body)
			return false
		case *ast.TypeSpec:
			r.declares(e)
		case *ast.Field:
			// Its names are declared here.
			r.code(e.Type)
			return false
		case *ast.Ident:
			r.name(e)
		case *ast.IndexExpr:
			r.index(e.X, e.Index)
		case *ast.IndexListExpr:
			r.index(e.X, e.Indices...)
		case *ast.ArrayType, *ast.ChanType, *ast.FuncType, *ast.MapType, *ast.StructType:
			if r.of(n.(ast.Expr)) == nil {
				r.unknown(n)
			}
		case *ast.InterfaceType:
			for _, field := range e.Methods.List {
				if method, ok := field.Type.(*ast.FuncType); ok {
					r.signature(method)
				} else {
					r.code(field.Type)
				}
			}
			return false
		case *ast.StarExpr:
			// Who has a pointer to a program did not make it.
			program, ok := e.X.(*ast.SelectorExpr)
			return !ok || r.from(program)+"."+program.Sel.Name != "os/exec.Cmd"
		case *ast.ValueSpec:
			r.each(e.Values, len(e.Names), func(at int) types.Type {
				switch {
				case at < len(e.Names) && isBlank(e.Names[at]):
					return nowhere
				case e.Type != nil:
					return r.of(e.Type)
				case at < len(e.Names):
					return r.of(e.Names[at])
				}
				return nil
			})
		case *ast.AssignStmt:
			r.each(e.Rhs, len(e.Lhs), func(at int) types.Type {
				switch {
				case at >= len(e.Lhs):
					return nil
				case isBlank(e.Lhs[at]):
					return nowhere
				}
				return r.of(e.Lhs[at])
			})
		case *ast.RangeStmt:
			for _, to := range []ast.Expr{e.Key, e.Value} {
				if to != nil && e.Tok == token.ASSIGN {
					r.put(e.X, r.of(to))
				}
			}
		case *ast.ReturnStmt:
			r.each(e.Results, len(r.results), func(at int) types.Type {
				if at < len(r.results) {
					return r.results[at]
				}
				return nil
			})
		case *ast.SendStmt:
			if channel, ok := core(r.of(e.Chan)).(*types.Chan); ok {
				r.put(e.Value, valid(channel.Elem()))
			} else {
				r.doubt(e.Value)
			}
		case *ast.TypeAssertExpr:
			if e.Type != nil {
				r.put(e.X, r.of(e.Type))
			}
		case *ast.TypeSwitchStmt:
			r.typeSwitch(e)
		case *ast.SwitchStmt:
			if e.Tag != nil {
				r.compared(r.of(e.Tag))
				for _, clause := range e.Body.List {
					for _, value := range clause.(*ast.CaseClause).List {
						r.compared(r.of(value))
					}
				}
			}
		case *ast.BinaryExpr:
			return r.binary(e)
		case *ast.CallExpr:
			r.call(e)
		case *ast.CompositeLit:
			r.literal(e)
			return false
		case *ast.SelectorExpr:
			r.selector(e)
			return false
		}
		return true
	})
}

// of returns the type of an expression, nil for one that is not known. What
// the checker passed over, for it gave up on the code around it, is read by
// itself.
func (r *codeReader) of(e ast.Expr) types.Type {
	t := r.info.TypeOf(e)
	if t == nil && r.passedOver(e) {
		err := types.CheckExpr(r.fset, r.pkg, e.Pos(), e, r.info)
		ast.Inspect(e, func(n ast.Node) bool {
			if literal, ok := n.(*ast.FuncLit); ok {
				// It stops at the first name from outside.
				r.over[literal] = err != nil
			}
			return true
		})
		t = r.info.TypeOf(e)
	}
	if t == nil {
		return r.written(e)
	}
	return valid(t)
}

// written returns the type of code that the checker stopped in, for a name in
// it is from outside, where the rest of it tells.
func (r *codeReader) written(e ast.Expr) types.Type {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return r.of(e.X)
	case *ast.CompositeLit:
		if e.Type != nil {
			return r.of(e.Type)
		}
	case *ast.SelectorExpr:
		if is := r.member(r.of(e.X), e.Sel.Name); is != nil {
			return valid(is.Type())
		}
	case *ast.IndexExpr:
		if of, ok := core(deref(r.of(e.X))).(interface{ Elem() types.Type }); ok {
			return valid(of.Elem())
		}
	case *ast.SliceExpr:
		return r.of(e.X)
	case *ast.StarExpr:
		if of, ok := core(r.of(e.X)).(*types.Pointer); ok {
			return valid(of.Elem())
		}
	case *ast.UnaryExpr:
		of := r.of(e.X)
		if channel, ok := core(of).(*types.Chan); ok && e.Op == token.ARROW {
			return valid(channel.Elem())
		}
		if of != nil && e.Op == token.AND {
			return types.NewPointer(of)
		}
	case *ast.CallExpr:
		callee := r.info.Types[e.Fun]
		is, _ := core(r.of(e.Fun)).(*types.Signature)
		switch {
		case callee.IsType():
			return valid(callee.Type)
		case callee.IsBuiltin():
			if nameOf(e.Fun) == "make" && len(e.Args) > 0 {
				return r.of(e.Args[0])
			}
		case is == nil || is.TypeParams().Len() > 0:
		case is.Results().Len() == 1:
			return valid(is.Results().At(0).Type())
		default:
			return is.Results()
		}
	}
	return nil
}

// nameOf returns the name that an expression ends in, "" for one that ends in
// none.
func nameOf(e ast.Expr) string {
	switch e := ast.Unparen(e).(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	}
	return ""
}

// member returns a field or a method of a type, nil for one that the type is
// not known to have.
func (r *codeReader) member(of types.Type, name string) types.Object {
	if of == nil {
		return nil
	}
	is, _, _ := types.LookupFieldOrMethod(of, true, r.pkg, name)
	return is
}

// added returns a method that the test files of the package under test add to
// one of its types: a package between gives a value of the type without them.
func (r *codeReader) added(of types.Type, name string) types.Object {
	named, ok := types.Unalias(deref(of)).(*types.Named)
	if !ok || r.under == nil || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != r.under.base.Path() {
		return nil
	}
	if is := r.under.base.Scope().Lookup(named.Obj().Name()); is != nil {
		return r.member(is.Type(), name)
	}
	return nil
}

// valid returns a type, nil for one that is not known.
func valid(t types.Type) types.Type {
	if t == nil || types.Unalias(t) == types.Typ[types.Invalid] {
		return nil
	}
	return t
}

// passedOver reports whether the checker read nothing of an expression: else
// it would have noted what the first name in it stands for that nothing in it
// declares.
func (r *codeReader) passedOver(e ast.Expr) bool {
	var first *ast.Ident
	declares := map[*ast.Ident]bool{}
	ast.Inspect(e, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Field:
			for _, name := range n.Names {
				declares[name] = true
			}
		case *ast.Ident:
			if first == nil && !declares[n] {
				first = n
			}
		}
		return first == nil
	})
	return first != nil && !r.seen(first) && r.means(first) != nil
}

// seen reports whether the checker noted what a name stands for.
func (r *codeReader) seen(id *ast.Ident) bool {
	_, declares := r.info.Defs[id]
	return declares || r.info.Uses[id] != nil
}

// means returns what a name stands for where it is written, nil for one that
// nothing declares.
func (r *codeReader) means(id *ast.Ident) types.Object {
	if noted := r.info.Uses[id]; noted != nil {
		return noted
	}
	scope := r.scope
	if scope == nil {
		scope = r.pkg.Scope()
	} else if inner := scope.Innermost(id.Pos()); inner != nil {
		scope = inner
	}
	_, found := scope.LookupParent(id.Name, id.Pos())
	return found
}

// madeOf is the type that a type is made of, nil for one that is not known.
func madeOf(t types.Type) types.Type {
	if t == nil || t.Underlying() == types.Typ[types.Invalid] {
		return nil
	}
	return t.Underlying()
}

// core is madeOf, and for a type parameter what the types are made of that its
// constraint names: code that takes them apart needs them to be alike in that.
func core(t types.Type) types.Type {
	param, ok := types.Unalias(t).(*types.TypeParam)
	if !ok {
		return madeOf(t)
	}
	constraint, _ := param.Constraint().Underlying().(*types.Interface)
	if constraint == nil || constraint.NumEmbeddeds() != 1 {
		return nil
	}
	of := constraint.EmbeddedType(0)
	if terms, ok := types.Unalias(of).(*types.Union); ok {
		of = terms.Term(0).Type()
	}
	return madeOf(of)
}

func deref(t types.Type) types.Type {
	if pointer, ok := types.Unalias(t).(*types.Pointer); ok {
		return pointer.Elem()
	}
	return t
}

// outside reports whether a type, or what it points to, is one of
// outsideTypes.
func outside(t types.Type) bool {
	named, ok := types.Unalias(deref(t)).(*types.Named)
	return ok && named.Obj().Pkg() != nil && outsideTypes[named.Obj().Pkg().Path()] != ""
}

// isInterface reports whether a value of the type is an interface; one of a
// type parameter is of the type that this stands for.
func isInterface(t types.Type) bool {
	_, param := types.Unalias(t).(*types.TypeParam)
	_, is := madeOf(t).(*types.Interface)
	return is && !param
}

// methodsOf returns the names of the methods of an interface type, anyMethod
// among them where a type that it embeds is not known.
func methodsOf(is *types.Interface) map[string]bool {
	names := map[string]bool{}
	for method := range is.Methods() {
		names[method.Name()] = true
	}
	if embedsUnknown(is, nil) {
		names[anyMethod] = true
	}
	return names
}

// embedsUnknown reports whether a type has fields or methods of a type that is
// not known: it embeds one, or a type that does. A name selected on it may be
// one of these.
func embedsUnknown(t types.Type, within []types.Type) bool {
	t = deref(t)
	if slices.Contains(within, t) {
		return false
	}
	within = append(within, t)
	if param, ok := types.Unalias(t).(*types.TypeParam); ok {
		return embedsUnknown(param.Constraint(), within)
	}
	switch is := madeOf(t).(type) {
	case nil:
		return true
	case *types.Struct:
		for field := range is.Fields() {
			if field.Embedded() && embedsUnknown(field.Type(), within) {
				return true
			}
		}
	case *types.Interface:
		for embedded := range is.EmbeddedTypes() {
			if embedsUnknown(embedded, within) {
				return true
			}
		}
	}
	return false
}

// give notes that a value of the type from goes where one of the type to is
// wanted; either is nil where it is not known. Who gets it as an interface
// that has no name, or as an error, may read it whole. As any other interface
// it may go on: who gets that is noted there.
func (r *codeReader) give(from, to types.Type) {
	if from == nil {
		// A generic function from outside becomes one of the type that it is
		// taken for.
		if is, ok := core(to).(*types.Signature); ok {
			r.facts.give(is, r.at)
		}
		return
	}
	if to != nil && types.Identical(from, to) {
		return
	}
	named, _ := types.Unalias(to).(*types.Named)
	param, _ := types.Unalias(to).(*types.TypeParam)
	switch {
	case madeOf(to) == nil:
		r.facts.give(from, r.at)
	case param != nil:
		// What it stands for may be an interface type with any method.
		add(r.facts.methods, param.Obj().Pos(), anyMethod)
		r.facts.lead(from, param.Obj().Pos(), r.at, true)
	case !isInterface(to):
	case named == nil, named.Obj().Pkg() == nil, outside(from):
		r.facts.give(from, r.at)
	default:
		r.facts.lead(from, named.Obj().Pos(), r.at, true)
	}
}

// put notes that the value of an expression goes where one of the type to is
// wanted, nil where that is not known.
func (r *codeReader) put(value ast.Expr, to types.Type) { r.give(r.of(value), to) }

// each puts the values of a list of expressions where to says, or the results
// of the one call that it is: at one of n places each.
func (r *codeReader) each(from []ast.Expr, n int, to func(at int) types.Type) {
	if len(from) == 1 {
		of := r.of(from[0])
		if results, ok := of.(*types.Tuple); ok {
			for at := range results.Len() {
				r.give(valid(results.At(at).Type()), to(at))
			}
			return
		}
		if e, ok := ast.Unparen(from[0]).(*ast.TypeAssertExpr); ok && of == nil && n > 1 && !isInterface(r.of(e.Type)) {
			// Of a value that is none of the type an empty one comes back, and
			// nobody gave that away.
			r.doubt(e.Type)
			return
		}
	}
	for at, value := range from {
		r.put(value, to(at))
	}
}

// doubt gives away what stands in code that has no type, for something in it
// is from outside: values, and types.
func (r *codeReader) doubt(parts ...ast.Expr) {
	for _, part := range parts {
		r.give(r.of(part), nil)
	}
}

// unknown gives away the types that a type is made of which is not known, for
// one of them is from outside.
func (r *codeReader) unknown(of ast.Node) {
	ast.Inspect(of, func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok && n != of {
			r.doubt(e)
			return false
		}
		return true
	})
}

// infers gives away what a value of the type t may lead code of the workspace
// to that the checker could give no type, for something from outside stands
// beside it: what the types that t is made of are instances for, and what
// their methods take and return.
func (r *codeReader) infers(t types.Type) {
	if t == nil {
		return
	}
	parts(t, func(part types.Type) {
		of := part
		if named, ok := part.(*types.Named); ok {
			for arg := range named.TypeArgs().Types() {
				r.give(arg, nil)
			}
			if !types.IsInterface(named) {
				of = types.NewPointer(named)
			}
		}
		for method := range types.NewMethodSet(of).Methods() {
			r.give(method.Type(), nil)
		}
	})
}

func isBlank(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "_"
}

// nowhere stands for the type of a blank name: nobody reads what is assigned
// to one.
var nowhere types.Type = types.Typ[types.Int]

// declares reads a type that the source declares, in a function too.
func (r *codeReader) declares(e *ast.TypeSpec) {
	declared := r.info.Defs[e.Name]
	if declared == nil {
		return
	}
	if r.at.fn == "" {
		r.facts.declared[codeAt{file: r.at.file, fn: e.Name.Name}] = declared.Pos()
	}
	of := r.of(e.Type)
	if of == nil {
		return
	}
	r.facts.lead(of, declared.Pos(), codeAt{file: r.at.file}, false)
	if is, ok := madeOf(of).(*types.Interface); ok {
		r.facts.methods[declared.Pos()] = methodsOf(is)
	}
}

// startsTests reports whether an expression is a constant text that holds the
// flag by which a test starts others in a child process (startFlag), and no
// longer name that begins with it.
func (r *codeReader) startsTests(e ast.Expr) bool {
	text := ""
	if value := r.info.Types[e].Value; value != nil && value.Kind() == constant.String {
		text = constant.StringVal(value)
	} else if literal, ok := e.(*ast.BasicLit); ok {
		text = literal.Value
	}
	return strings.Contains(text, startFlag) && regexp.MustCompile(`\b`+regexp.QuoteMeta(startFlag)+`\b`).MatchString(text)
}

// binary reads an operator of two values, and reports whether what they are
// made of is to be read too.
func (r *codeReader) binary(e *ast.BinaryExpr) bool {
	// Only == and != take a value that is not basic.
	switch {
	case r.info.Types[e.Y].IsNil():
		// any(v) == nil asks whether there is a value alone.
		if to, ok := ast.Unparen(e.X).(*ast.CallExpr); ok && len(to.Args) == 1 && r.info.Types[to.Fun].IsType() {
			r.code(to.Args[0])
			return false
		}
	case !r.info.Types[e.X].IsNil():
		r.compared(r.of(e.X))
		r.compared(r.of(e.Y))
	}
	return true
}

// selector reads a name that is selected on a value, a type or a package.
func (r *codeReader) selector(e *ast.SelectorExpr) {
	r.comparedOutside(e.Sel)
	if r.measuresMemory(e) || r.startsProgram(e) {
		r.facts.wide[r.at] = true
	}
	if base, ok := e.X.(*ast.Ident); ok {
		is := r.means(base)
		if pkg, ok := is.(*types.PkgName); ok {
			if dir, inner := r.dir(pkg.Imported().Path()); inner && pkg.Imported().Scope().Lookup(e.Sel.Name) == nil {
				r.missing(e.Sel.Name, dir)
			}
			return
		}
		if is == nil && !r.seen(base) {
			r.bases[base.Name] = true
			return
		}
	}
	of := r.of(e.X)
	r.selects(of, e.Sel.Name)
	if of != nil && r.info.Selections[e] == nil && r.member(of, e.Sel.Name) == nil {
		added := r.added(of, e.Sel.Name)
		switch {
		case outside(of):
			// It is not written down what this does.
			r.give(of, nil)
		case added != nil:
			// The checker gives none of its values a type.
			r.lost(added.Type())
		case !embedsUnknown(of, nil):
			// A method that no file declares.
			dir := path.Dir(r.at.file)
			if named, ok := types.Unalias(deref(of)).(*types.Named); ok && named.Obj().Pkg() != nil {
				if of, inner := r.dir(named.Obj().Pkg().Path()); inner {
					dir = of
				}
			}
			r.missing(e.Sel.Name, dir)
		}
	}
	r.code(e.X)
}

// selects notes a name by which code comes to a field or a method of a value,
// where a type that embeds others gives it a meaning: a field of that name may
// hide one that lies deeper, or uncover it as it goes.
func (r *codeReader) selects(of types.Type, name string) {
	if of == nil {
		return
	}
	is, ok := madeOf(deref(of)).(*types.Struct)
	if ok && slices.ContainsFunc(slices.Collect(is.Fields()), (*types.Var).Embedded) {
		parts(of, func(part types.Type) {
			if at := nameAt(part); at.IsValid() {
				add(r.facts.selected, name, selected{of: at, at: r.at})
			}
		})
	}
}

// measuresMemory reports whether a selector is one by which a test measures
// how much memory something takes. Code of the workspace that reads the
// metrics of the runtime to report them measures nothing for a test.
func (r *codeReader) measuresMemory(e *ast.SelectorExpr) bool {
	switch e.Sel.Name {
	case "AllocsPerRun", "AllocsPerOp", "AllocedBytesPerOp", "MemAllocs", "MemBytes", "MemString", "MemStats", "ReadMemStats":
		return true
	}
	return r.from(e) == "runtime/metrics" && strings.HasSuffix(r.at.file, "_test.go")
}

// from returns the import path of the package that a selector names something
// of, "" where it selects on a value.
func (r *codeReader) from(e *ast.SelectorExpr) string {
	if id, ok := e.X.(*ast.Ident); ok {
		if pkg, ok := r.means(id).(*types.PkgName); ok {
			return pkg.Imported().Path()
		}
	}
	return ""
}

// startsProgram reports whether a selector names a function, or a type, by
// which another program starts. It may be one of the workspace, built before,
// and no recording holds what that executes: neither its path tells, nor its
// name.
func (r *codeReader) startsProgram(e *ast.SelectorExpr) bool {
	switch r.from(e) + "." + e.Sel.Name {
	case "os.StartProcess", "os/exec.Cmd", "os/exec.Command", "os/exec.CommandContext", "plugin.Open", "syscall.Exec", "syscall.ForkExec", "syscall.StartProcess":
		return true
	}
	return false
}

// index reads what stands in brackets behind a value, a function or a type:
// the key of a map, a number, or the types that a generic function or type is
// used with. Where these are not noted as an instance, for one of them or what
// they stand behind is not known, no value of the instance has a type, and the
// code there may make one by itself: here it is given away, with all that code
// of the workspace may take of it. What a declaration at package level holds so
// counts for every test whose binary links the package.
func (r *codeReader) index(of ast.Expr, indices ...ast.Expr) {
	name, _ := ast.Unparen(of).(*ast.Ident)
	if selector, ok := ast.Unparen(of).(*ast.SelectorExpr); ok {
		name = selector.Sel
	}
	if _, ok := r.info.Instances[name]; ok {
		return
	}
	t := r.of(of)
	switch core(deref(t)).(type) {
	case *types.Map:
		r.key(indices[0], t)
	case *types.Slice, *types.Array, *types.Basic:
		// An index is a number.
	default:
		r.lost(t)
		for _, index := range indices {
			r.doubt(index)
			r.infers(r.of(index))
		}
	}
}

// lost gives away a type whose values have no type any more from here on.
func (r *codeReader) lost(t types.Type) {
	if t != nil {
		r.give(t, nil)
		r.infers(t)
	}
}

// compared gives away the interfaces of a value that is compared, or that is
// the key of a map: that fails where one holds a type that cannot be compared
// any more. A field that came is empty on both sides, or somebody gave it a
// value: code that changed, or code that got the value whole. A type that is
// compared itself, and cannot be any more, does not compile.
func (r *codeReader) compared(t types.Type) {
	switch of := madeOf(t).(type) {
	case *types.Interface:
		r.give(t, nil)
	case *types.Struct:
		for field := range of.Fields() {
			r.compared(field.Type())
		}
	case *types.Array:
		r.compared(of.Elem())
	}
}

// key reads a value that a map is given as a key, one of a type that has
// keys of its own type or takes it as an interface.
func (r *codeReader) key(key ast.Expr, of types.Type) {
	if is, ok := core(of).(*types.Map); ok && madeOf(is.Key()) != nil && !isInterface(is.Key()) {
		r.compared(is.Key())
	} else {
		r.doubt(key)
	}
}

// comparedOutside reads the name of a generic function of outsideTypes, whose
// code is not read: it compares the values of a type parameter that has to be
// comparable.
func (r *codeReader) comparedOutside(name *ast.Ident) {
	fn, ok := r.info.Uses[name].(*types.Func)
	if !ok || fn.Pkg() == nil || outsideTypes[fn.Pkg().Path()] == "" {
		return
	}
	params, args := fn.Signature().TypeParams(), r.info.Instances[name].TypeArgs
	for at := range min(params.Len(), args.Len()) {
		if of, ok := params.At(at).Constraint().Underlying().(*types.Interface); ok && of.IsComparable() {
			r.compared(args.At(at))
		}
	}
}

func (r *codeReader) typeSwitch(e *ast.TypeSwitchStmt) {
	var from types.Type
	ast.Inspect(e.Assign, func(n ast.Node) bool {
		if assertion, ok := n.(*ast.TypeAssertExpr); ok {
			from = r.of(assertion.X)
		}
		return from == nil
	})
	for _, clause := range e.Body.List {
		for _, to := range clause.(*ast.CaseClause).List {
			r.give(from, r.of(to))
		}
	}
}

// literal reads a composite literal, and what its elements are made of.
func (r *codeReader) literal(e *ast.CompositeLit) {
	if e.Type != nil {
		r.code(e.Type)
	}
	of := r.of(e)
	is := core(deref(of))
	for at, element := range e.Elts {
		value := element
		pair, _ := element.(*ast.KeyValueExpr)
		if pair != nil {
			value = pair.Value
		}
		switch is := is.(type) {
		case *types.Struct:
			if pair == nil {
				if at < is.NumFields() {
					r.put(value, valid(is.Field(at).Type()))
				}
				break
			}
			// The field may be one of a type that it embeds.
			if name, ok := pair.Key.(*ast.Ident); ok {
				r.selects(of, name.Name)
				if field := r.info.Uses[name]; field != nil {
					r.put(value, valid(field.Type()))
					break
				}
			}
			r.doubt(value)
		case *types.Map:
			r.put(value, valid(is.Elem()))
			if pair != nil {
				r.key(pair.Key, is)
				r.code(pair.Key)
			}
		case interface{ Elem() types.Type }:
			// The key of a list is a number.
			r.put(value, valid(is.Elem()))
		default:
			r.doubt(value)
			if pair != nil {
				// A key, or the name of a field, which nothing declares.
				r.doubt(pair.Key)
				if _, name := pair.Key.(*ast.Ident); !name {
					r.code(pair.Key)
				}
			}
		}
		r.code(value)
	}
}

func (r *codeReader) call(e *ast.CallExpr) {
	callee := r.info.Types[e.Fun]
	switch {
	case callee.IsBuiltin():
		if len(e.Args) > 0 {
			r.builtin(e)
		}
		return
	case callee.IsType() && len(e.Args) == 1:
		r.convert(r.of(e.Args[0]), valid(callee.Type))
		return
	}
	sig, _ := core(r.of(e.Fun)).(*types.Signature)
	if sig == nil || sig.TypeParams().Len() > 0 {
		r.doubt(e.Args...)
		if sig != nil {
			r.lost(sig.Results())
			for _, arg := range e.Args {
				r.infers(r.of(arg))
			}
		}
		return
	}
	last := sig.Params().Len() - 1
	r.each(e.Args, 1, func(at int) types.Type {
		switch {
		case last < 0:
			return nil
		case !sig.Variadic() || at < last || e.Ellipsis.IsValid():
			return valid(sig.Params().At(min(at, last)).Type())
		}
		if rest, ok := madeOf(sig.Params().At(last).Type()).(*types.Slice); ok {
			return valid(rest.Elem())
		}
		return nil
	})
}

// convert reads a conversion. One by unsafe reads a value by where its fields
// lie, and a value from outside may be a pointer to do that with.
func (r *codeReader) convert(from, to types.Type) {
	untyped := func(t types.Type) bool {
		basic, ok := madeOf(t).(*types.Basic)
		return ok && basic.Kind() == types.UnsafePointer
	}
	if from == nil || untyped(from) || untyped(to) {
		r.give(from, nil)
		r.give(to, nil)
		return
	}
	r.give(from, to)
}

func (r *codeReader) builtin(e *ast.CallExpr) {
	switch nameOf(e.Fun) {
	case "clear", "close", "complex", "copy", "imag", "len", "make", "max", "min", "new", "print", "println", "real", "recover":
		// They tell nothing of a value, or take none but a basic one.
	case "append":
		to, ok := core(r.of(e.Args[0])).(*types.Slice)
		switch {
		case !ok || r.of(e) == nil:
			// The list that it returns has no type.
			r.doubt(e.Args...)
		case !e.Ellipsis.IsValid():
			for _, arg := range e.Args[1:] {
				r.put(arg, valid(to.Elem()))
			}
		}
	case "delete":
		if len(e.Args) == 2 {
			r.key(e.Args[1], r.of(e.Args[0]))
		}
	case "Offsetof":
		if field, ok := ast.Unparen(e.Args[0]).(*ast.SelectorExpr); ok {
			r.doubt(field.X)
		}
	default:
		// What unsafe does, panic, and how many elements a list has room for,
		// which hangs on their size.
		r.doubt(e.Args...)
	}
}

// name reads a name that stands for itself.
func (r *codeReader) name(id *ast.Ident) {
	if id.Name != "_" && !r.seen(id) && r.means(id) == nil && !(r.dots && id.IsExported()) {
		r.missing(id.Name, path.Dir(r.at.file))
	}
}

// missing notes a name that nothing declares, and the directory of the
// package that should.
func (r *codeReader) missing(name, dir string) {
	r.facts.undeclared[undeclared{file: r.at.file, name: name, dir: dir}] = true
}
