// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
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
	at    codeAt
	// scope is the scope of the file, and dir the directory of a package of
	// the workspace by its import path.
	scope *types.Scope
	dir   func(importPath string) (string, bool)
	// results are the types of the results of the function whose body is read.
	results []types.Type
	// over are the function literals in code that the checker passed over.
	over map[*ast.FuncLit]bool
	// system are the functions that start a program, where one is called with
	// the name of a program of the system.
	system map[ast.Expr]bool
	// names are the names that nothing declares; bases are those by which the
	// file selects something: there is one for each package from outside that
	// it imports without a name. dots says that it imports one with a dot.
	names *undeclared
	bases map[string]*ast.Ident
	dots  bool
}

// file reads the declarations of a file.
func (r *codeReader) file(file *ast.File) {
	r.names.reads[r.at.file]++
	r.scope = r.pkg.Scope().Innermost(file.Name.Pos())
	unnamed, parts := 0, map[string]bool{}
	for _, spec := range file.Imports {
		importPath := importOf(spec)
		if _, inner := r.dir(importPath); inner || outsideTypes[importPath] != "" || importPath == "C" || importPath == "unsafe" {
			continue
		}
		if spec.Name != nil {
			r.dots = r.dots || spec.Name.Name == "."
			continue
		}
		unnamed++
		for _, part := range strings.FieldsFunc(importPath, func(c rune) bool { return c == '/' || c == '.' || c == '-' }) {
			parts[part] = true
		}
	}
	for _, decl := range file.Decls {
		r.decl(decl)
	}
	if len(r.bases) > unnamed {
		// More names than packages: something of the workspace is not there.
		for name, id := range r.bases {
			if !parts[name] {
				r.missing(id, path.Dir(r.at.file))
			}
		}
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
		r.facts.standsFor(params.At(at), of.At(at), r.at.file)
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
	r.code(of)
	r.code(body)
	r.results = outer
}

// code reads a declaration, or a part of a function.
func (r *codeReader) code(node ast.Node) {
	ast.Inspect(node, func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok {
			_ = r.of(e)
		}
		switch e := n.(type) {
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
			r.comparedOutside(e)
			r.name(e)
		case *ast.BasicLit:
			r.text(e.Value)
		case *ast.IndexExpr:
			r.index(e.X, e.Index)
		case *ast.IndexListExpr:
			r.index(e.X, e.Indices...)
		case *ast.ArrayType:
			if r.of(e) == nil {
				r.doubt(e.Elt)
			}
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
				if to != nil && !isBlank(to) && e.Tok == token.ASSIGN {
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
	return valid(t)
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

// core is madeOf, and for a type parameter what every type is made of that it
// may stand for, nil where that is not one type.
func core(t types.Type) types.Type {
	param, ok := types.Unalias(t).(*types.TypeParam)
	if !ok {
		return madeOf(t)
	}
	var made types.Type
	constraint, _ := param.Constraint().Underlying().(*types.Interface)
	if constraint == nil || constraint.NumEmbeddeds() != 1 {
		return nil
	}
	terms, ok := types.Unalias(constraint.EmbeddedType(0)).(*types.Union)
	if !ok {
		return madeOf(constraint.EmbeddedType(0))
	}
	for term := range terms.Terms() {
		of := madeOf(term.Type())
		if of == nil || made != nil && !types.Identical(made, of) {
			return nil
		}
		made = of
	}
	return made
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
// it may go on: who gets that is noted there. Two are no such interfaces: one
// from outside (stored) may be the key of a map, and all of a key is read but
// of a pointer; and one that a map from outside goes as gives what the map
// holds away as any value.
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
	if is, ok := madeOf(from).(*types.Signature); ok {
		// Code from outside calls it with what it stored.
		if wanted, ok := madeOf(to).(*types.Signature); ok {
			for at := range min(is.Params().Len(), wanted.Params().Len()) {
				if stored := wanted.Params().At(at).Type(); outside(stored) {
					r.give(stored, is.Params().At(at).Type())
				}
			}
		}
	}
	named, _ := types.Unalias(to).(*types.Named)
	param, _ := types.Unalias(to).(*types.TypeParam)
	_, pointer := madeOf(from).(*types.Pointer)
	switch {
	case madeOf(to) == nil:
		r.facts.give(from, r.at)
	case param != nil:
		r.facts.params[param.Obj().Pos()] = true
		r.facts.lead(from, param.Obj().Pos(), r.at, true)
	case !isInterface(to):
	case named == nil, named.Obj().Pkg() == nil, outside(from), outside(to) && !pointer:
		r.facts.give(from, r.at)
	default:
		r.facts.lead(from, named.Obj().Pos(), r.at, true)
	}
}

// put notes that the value of an expression goes where one of the type to is
// wanted, nil where that is not known.
func (r *codeReader) put(value ast.Expr, to types.Type) {
	from := r.of(value)
	if _, param := types.Unalias(to).(*types.TypeParam); from == nil && (param || madeOf(to) == nil || isInterface(to)) {
		r.doubt(value)
		return
	}
	r.give(from, to)
}

// each puts the values of a list of expressions, or the results of the one
// call it is, where to says: at one of n places each.
func (r *codeReader) each(from []ast.Expr, n int, to func(at int) types.Type) {
	if len(from) == 1 && n > 1 {
		switch of := r.of(from[0]).(type) {
		case nil:
			r.doubt(from[0])
			return
		case *types.Tuple:
			for at := range of.Len() {
				r.give(valid(of.At(at).Type()), to(at))
			}
			return
		}
	}
	for at, value := range from {
		r.put(value, to(at))
	}
}

// doubt gives away code that goes where no type is known: a value, or a type
// that something from outside is made with. Code that has no type itself, for
// a part of it is from outside, counts as what of it is known: the types that
// a type is made of, and what a function returns that such a part is given
// to. What is taken of a value that is known, a field say, is from outside.
func (r *codeReader) doubt(parts ...ast.Expr) {
	for _, part := range parts {
		if of := r.of(part); of != nil {
			r.give(of, nil)
			continue
		}
		switch e := part.(type) {
		case *ast.CallExpr:
			if is, ok := core(r.of(e.Fun)).(*types.Signature); ok {
				r.give(is.Results(), nil)
			} else {
				r.doubtWithin(e.Fun)
			}
		case *ast.ParenExpr:
			r.doubt(e.X)
		case *ast.SelectorExpr:
			r.doubtWithin(e.X)
		case *ast.IndexExpr:
			r.doubtWithin(e.X)
		case *ast.SliceExpr:
			r.doubtWithin(e.X)
		case *ast.StarExpr:
			r.doubtWithin(e.X)
		case *ast.UnaryExpr:
			r.doubtWithin(e.X)
		case *ast.ArrayType, *ast.ChanType, *ast.FuncType, *ast.InterfaceType, *ast.MapType, *ast.StructType:
			ast.Inspect(e, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.Field:
					r.doubt(n.Type)
					return false
				case ast.Expr:
					if n != part {
						r.doubt(n)
						return false
					}
				}
				return true
			})
		}
	}
}

// doubtWithin is doubt of a value of which code takes a part, where that value
// is not known either.
func (r *codeReader) doubtWithin(e ast.Expr) {
	if r.of(e) == nil {
		r.doubt(e)
	}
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
		r.facts.ask(part, r.at.file)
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
	switch is := madeOf(of).(type) {
	case *types.Interface:
		r.facts.methods[declared.Pos()] = methodsOf(is)
	case *types.Struct:
		for field := range is.Fields() {
			if takesRoom(field.Type()) {
				add(r.facts.room, declared.Pos(), field.Name())
			}
		}
	}
}

// takesRoom reports whether a value of a type takes room in memory, false
// where that is not known.
func takesRoom(t types.Type) bool {
	if _, param := types.Unalias(t).(*types.TypeParam); param {
		return false
	}
	switch is := madeOf(t).(type) {
	case nil:
		return false
	case *types.Array:
		return is.Len() > 0 && takesRoom(is.Elem())
	case *types.Struct:
		return slices.ContainsFunc(slices.Collect(is.Fields()), func(field *types.Var) bool { return takesRoom(field.Type()) })
	}
	return true
}

// text reads a text of the code: one that holds the flag by which a test
// starts others in a child process.
func (r *codeReader) text(text string) {
	if startFlagIn.MatchString(text) {
		r.facts.wide[r.at] = true
	}
}

// startFlagIn finds startFlag in a text, and no longer name that begins with
// it.
var startFlagIn = regexp.MustCompile(`\b` + regexp.QuoteMeta(startFlag) + `\b`)

// binary reads an operator of two values, and reports whether what they are
// made of is to be read too.
func (r *codeReader) binary(e *ast.BinaryExpr) bool {
	if joined := r.info.Types[e].Value; joined != nil && joined.Kind() == constant.String {
		r.text(constant.StringVal(joined))
	}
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
	if r.measuresMemory(e) || r.startsProgram(e) && !r.system[e] {
		r.facts.wide[r.at] = true
	}
	if base, ok := e.X.(*ast.Ident); ok {
		is := r.means(base)
		if pkg, ok := is.(*types.PkgName); ok {
			if dir, inner := r.dir(pkg.Imported().Path()); inner && pkg.Imported().Scope().Lookup(e.Sel.Name) == nil {
				r.missing(e.Sel, dir)
			}
			return
		}
		if is == nil && !r.seen(base) {
			r.bases[base.Name] = base
			return
		}
	}
	of := r.of(e.X)
	r.selects(of, e.Sel.Name)
	if of != nil && r.info.Selections[e] == nil && !r.seen(e.Sel) {
		switch {
		case outside(of):
			// It is not written down what this does.
			r.give(of, nil)
		case !embedsUnknown(of, nil):
			// A method that no file declares.
			dir := path.Dir(r.at.file)
			if named, ok := types.Unalias(deref(of)).(*types.Named); ok && named.Obj().Pkg() != nil {
				if of, inner := r.dir(named.Obj().Pkg().Path()); inner {
					dir = of
				}
			}
			r.missing(e.Sel, dir)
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

// startsProgram reports whether a selector names a function by which another
// program starts. It may be one of the workspace, built before, and no
// recording holds what that executes.
func (r *codeReader) startsProgram(e *ast.SelectorExpr) bool {
	switch r.from(e) + "." + e.Sel.Name {
	case "os.StartProcess", "os/exec.Command", "os/exec.CommandContext", "plugin.Open", "syscall.Exec", "syscall.ForkExec", "syscall.StartProcess":
		return true
	}
	return false
}

// ofTheSystem reports whether one of a call's arguments names a program that
// is none of the workspace: a constant without a path, which is looked for
// where the system has its programs, and no shell, which runs what it is told.
func (r *codeReader) ofTheSystem(args []ast.Expr) bool {
	for _, arg := range args {
		if value := r.info.Types[arg].Value; value != nil && value.Kind() == constant.String {
			name := constant.StringVal(value)
			return name != "" && !strings.ContainsAny(name, `/\`) && !slices.Contains([]string{"bash", "cmd", "dash", "env", "make", "powershell", "pwsh", "sh", "zsh"}, name)
		}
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
	if e, ok := e.Type.(*ast.SelectorExpr); ok && r.from(e)+"."+e.Sel.Name == "os/exec.Cmd" {
		r.facts.wide[r.at] = true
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
				} else {
					r.doubt(value)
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
	if fun, ok := e.Fun.(*ast.SelectorExpr); ok && r.startsProgram(fun) {
		r.system[fun] = r.ofTheSystem(e.Args)
	}
	callee := r.info.Types[e.Fun]
	switch {
	case callee.IsBuiltin():
		r.builtin(e)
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
	places := last + 1
	if sig.Variadic() {
		places++
	}
	r.each(e.Args, places, func(at int) types.Type {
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
	for _, t := range []types.Type{from, to} {
		if basic, ok := madeOf(t).(*types.Basic); ok && basic.Kind() == types.UnsafePointer || from == nil && !isInterface(t) {
			r.give(from, nil)
			r.give(to, nil)
			return
		}
	}
	r.give(from, to)
}

func (r *codeReader) builtin(e *ast.CallExpr) {
	name := ""
	switch fun := ast.Unparen(e.Fun).(type) {
	case *ast.Ident:
		name = fun.Name
	case *ast.SelectorExpr:
		name = fun.Sel.Name
	}
	switch name {
	case "clear", "close", "complex", "copy", "imag", "len", "make", "max", "min", "new", "print", "println", "real", "recover":
		// They tell nothing of a value, or take none but a basic one.
	case "append":
		if r.of(e) == nil {
			// The checker gives the list no type that it returns.
			r.doubt(e.Args...)
			return
		}
		if e.Ellipsis.IsValid() {
			return
		}
		if to, ok := core(r.of(e.Args[0])).(*types.Slice); ok {
			for _, arg := range e.Args[1:] {
				r.put(arg, valid(to.Elem()))
			}
		} else {
			r.doubt(e.Args[1:]...)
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

// undeclared are the names in the source of a package that nothing declares:
// what does is code that the tree does not hold. A file that several builds
// hold is read in each, and a name counts that none of them declares.
type undeclared struct {
	// reads says how often each file was read, and missing how often nothing
	// declared a name, with the directory of the package that should.
	reads   map[string]int
	missing map[*ast.Ident]undeclaredName
}

type undeclaredName struct {
	file, dir string
	times     int
}

// name reads a name that stands for itself.
func (r *codeReader) name(id *ast.Ident) {
	if id.Name != "_" && !r.seen(id) && r.means(id) == nil && !(r.dots && id.IsExported()) {
		r.missing(id, path.Dir(r.at.file))
	}
}

func (r *codeReader) missing(id *ast.Ident, dir string) {
	r.names.missing[id] = undeclaredName{file: r.at.file, dir: dir, times: r.names.missing[id].times + 1}
}
