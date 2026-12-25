// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"cmp"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// The check of a registry whose entries act on call (refusedOnCall). It reads
// the registry's package by its text: what is not known to only store an entry,
// or to only make a value, does more, and the setting is refused. So a writer
// it takes is one of a few shapes: it holds a mutex, looks at what is there,
// panics where a key is taken, and appends the entry or sets it under a key.
//
// What is there may only have it panic. Where it returned, or did not store,
// the first of two entries of one name would stay and nothing would fail: the
// packages' order says which is the first, and that may be the new one.

// storeCode is the package of a registry, but for its test files.
type storeCode struct {
	registry Registry
	// kind is the named type of the registry's variable, or of what it
	// points to; "" where the text shows none.
	kind string
	// fields are those of the variable's struct, each with whether it is a
	// mutex; nil where the text shows no struct.
	fields map[string]bool
	// names are the package-level names by the token of their declaration,
	// and mutexes the variables among them that are one.
	names   map[string]token.Token
	mutexes map[string]bool
	// funcs are the functions of every build, by their names (funcName).
	funcs map[string][]storeFunc
	// into are the parts of the registry that the writers store into: the
	// names of fields, "" for the variable itself. They are all known once
	// known is set.
	into  map[string]bool
	known bool
	// stored and touched keep the answers of stores and touches, puts are the
	// functions that store an entry, themselves or by another, and giving those
	// that hand on what they read (findGiving).
	stored                map[string]string
	touched, puts, giving map[string]bool
}

// storeFunc is a function of the package with the file that declares it, and
// the receiver of a method of the registry's type.
type storeFunc struct {
	file     parsedFile
	decl     *ast.FuncDecl
	receiver *ast.Object
}

// readStore reads the files of a registry's package that are no test files. It
// returns why they do not show what comes to the registry, "" where they do.
func readStore(r Registry, files []parsedFile) (*storeCode, string) {
	c := &storeCode{
		registry: r, names: map[string]token.Token{}, mutexes: map[string]bool{}, funcs: map[string][]storeFunc{},
		into: map[string]bool{}, stored: map[string]string{}, touched: map[string]bool{}, puts: map[string]bool{}, giving: map[string]bool{},
	}
	var shape, value ast.Expr
	var of parsedFile
	declared := 0
	for _, f := range files {
		if f.file == nil {
			return c, f.path + " of its package does not parse"
		}
		if why := linkedAside(f); why != "" {
			return c, why
		}
		for _, spec := range variables(f.file) {
			for at, name := range spec.Names {
				if name.Name != r.Var {
					continue
				}
				of, shape = f, spec.Type
				declared++
				if len(spec.Values) == len(spec.Names) {
					value = spec.Values[at]
				}
			}
		}
	}
	if declared != 1 {
		return c, "its package declares the variable " + strconv.Itoa(declared) + " times"
	}
	structs := map[string][]map[string]bool{}
	for _, f := range files {
		if f.file.Name.Name != of.file.Name.Name {
			// A program that no build of the package takes.
			continue
		}
		for _, spec := range variables(f.file) {
			if slices.ContainsFunc(spec.Values, func(e ast.Expr) bool { return c.comes(storeFunc{file: f}, e) }) {
				return c, "the initialiser of " + spec.Names[0].Name + " in " + f.path + " names the variable"
			}
		}
		for _, decl := range f.file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					c.names[d.Name.Name] = token.FUNC
				}
				c.funcs[funcName(d)] = append(c.funcs[funcName(d)], storeFunc{file: f, decl: d})
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch x := spec.(type) {
					case *ast.TypeSpec:
						c.names[x.Name.Name] = token.TYPE
						if fields := structFields(x.Type, f.file.Imports); fields != nil {
							structs[x.Name.Name] = append(structs[x.Name.Name], fields)
						}
					case *ast.ValueSpec:
						for _, name := range x.Names {
							c.names[name.Name] = d.Tok
							c.mutexes[name.Name] = isMutex(x.Type, f.file.Imports)
						}
					}
				}
			}
		}
	}
	if value != nil {
		if other := c.otherName(storeFunc{file: of}, value, map[string]bool{}); other != "" {
			return c, "its initialiser names " + other + ", by which code may come to the entries as well"
		}
	}
	if shape == nil {
		shape = c.made(value)
	}
	c.fields = structFields(shape, of.file.Imports)
	if name := typeName(shape); c.names[name] == token.TYPE {
		c.kind = name
		if len(structs[name]) == 1 {
			c.fields = structs[name][0]
		}
		for method, list := range c.funcs {
			for at, fn := range list {
				if strings.HasPrefix(method, name+".") && len(fn.decl.Recv.List[0].Names) > 0 {
					list[at].receiver = fn.decl.Recv.List[0].Names[0].Obj
				}
			}
		}
	}
	return c, ""
}

// otherName returns a package-level variable that the initialiser of the
// registry names, itself or in a function of the package that it calls, or that
// one calls: what the registry holds may be known by that name too. "" for none.
func (c *storeCode) otherName(fn storeFunc, node ast.Node, read map[string]bool) string {
	other := c.namesVariable(fn, node)
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return other == ""
		}
		if made, ok := generic(call.Fun).(*ast.Ident); ok && !read[made.Name] {
			read[made.Name] = true
			for _, of := range c.funcs[made.Name] {
				if of.decl.Body != nil {
					other = cmp.Or(other, c.otherName(of, of.decl.Body, read))
				}
			}
		}
		return other == ""
	})
	return other
}

// namesVariable returns the first package-level variable that a node of a
// function names, "" for none.
func (c *storeCode) namesVariable(fn storeFunc, node ast.Node) string {
	first, selected := "", map[*ast.Ident]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			selected[x.Sel] = true
		case *ast.KeyValueExpr:
			if field, ok := x.Key.(*ast.Ident); ok {
				selected[field] = true
			}
		case *ast.Ident:
			if !selected[x] && c.names[x.Name] == token.VAR && ofPackage(fn, x) {
				first = x.Name
			}
		}
		return first == ""
	})
	return first
}

// variables returns the specifications of a file's package-level variables.
func variables(file *ast.File) []*ast.ValueSpec {
	var specs []*ast.ValueSpec
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.GenDecl); ok && d.Tok == token.VAR {
			for _, spec := range d.Specs {
				specs = append(specs, spec.(*ast.ValueSpec))
			}
		}
	}
	return specs
}

// made is the type of what an initialiser makes where the text says it: T{},
// &T{}, new(T), or a call of a function of the package that returns one.
func (c *storeCode) made(e ast.Expr) ast.Expr {
	switch x := ast.Unparen(e).(type) {
	case *ast.CompositeLit:
		return x.Type
	case *ast.UnaryExpr:
		return c.made(x.X)
	case *ast.CallExpr:
		fun, ok := x.Fun.(*ast.Ident)
		if !ok {
			return nil
		}
		if fun.Name == "new" && len(x.Args) == 1 {
			return x.Args[0]
		}
		for _, fn := range c.funcs[fun.Name] {
			if results := fn.decl.Type.Results; results != nil && len(results.List) == 1 {
				return results.List[0].Type
			}
		}
	}
	return nil
}

// structFields returns the names of the fields of a struct type, an embedded
// one by its type's name, each with whether it is a mutex; nil for any other
// type.
func structFields(t ast.Expr, imports []*ast.ImportSpec) map[string]bool {
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	shape, ok := t.(*ast.StructType)
	if !ok {
		return nil
	}
	fields := map[string]bool{}
	for _, field := range shape.Fields.List {
		mutex := isMutex(field.Type, imports)
		for _, name := range field.Names {
			fields[name.Name] = mutex
		}
		if len(field.Names) == 0 && mutex {
			// Of any other type that it embeds, the methods and the fields
			// are not read: a selector of one is not known.
			fields[""] = true
		}
	}
	return fields
}

// isMutex reports whether a type is written as a mutex of the package sync,
// or as a pointer to one.
func isMutex(t ast.Expr, imports []*ast.ImportSpec) bool {
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	sel, ok := t.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Mutex" && sel.Sel.Name != "RWMutex" {
		return false
	}
	q, ok := sel.X.(*ast.Ident)
	return ok && importNamed(imports, q.Name) == "sync"
}

// refused says what of the package the setting does not say, "" for nothing:
// each writer only stores, and every function that comes to the entries and
// does more than store is listed. The variable of a registry may hold more
// than its entries: what comes to that alone is none of its business.
func (c *storeCode) refused() string {
	for _, writer := range c.registry.Writers {
		if len(c.funcs[writer]) == 0 {
			return "its package does not declare its writer " + writer
		}
		if why := c.stores(writer); why != "" {
			return "its writer " + writer + " does more than store what it is handed: it " + why
		}
	}
	c.known = true
	c.findGiving()
	var unlisted []string
	for name, list := range c.funcs {
		for _, fn := range list {
			key := FuncKey(fn.file.path, name)
			if !slices.Contains(c.registry.Readers, key) && !slices.Contains(c.registry.Enumerators, key) && c.touching(fn) && c.storing(fn) != "" {
				unlisted = append(unlisted, show(key))
			}
		}
	}
	if len(unlisted) > 0 {
		slices.Sort(unlisted)
		return "its entries are read by " + strings.Join(unlisted, ", ") + ", which it lists neither as a reader nor as an enumerator"
	}
	return ""
}

// ofPackage reports whether a name in a function stands for one of the package
// or a predeclared one, by the parser's scopes: the function declares none so.
func ofPackage(fn storeFunc, id *ast.Ident) bool {
	return id.Obj == nil || fn.file.file.Scope.Lookup(id.Name) == id.Obj
}

// stands reports whether a name in a function stands for the registry: its
// variable, or the receiver of a method of its type.
func (c *storeCode) stands(fn storeFunc, id *ast.Ident) bool {
	return id.Name == c.registry.Var && ofPackage(fn, id) || id.Obj != nil && id.Obj == fn.receiver
}

// root reports whether an expression is the registry itself, by its name, its
// address or what it points to.
func (c *storeCode) root(fn storeFunc, e ast.Expr) bool {
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		return c.stands(fn, x)
	case *ast.StarExpr:
		return c.root(fn, x.X)
	case *ast.UnaryExpr:
		return x.Op == token.AND && c.root(fn, x.X)
	}
	return false
}

// comes reports whether a node of a function names the registry.
func (c *storeCode) comes(fn storeFunc, node ast.Node) bool {
	found, selected := false, map[*ast.Ident]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			selected[x.Sel] = true
		case *ast.Ident:
			found = found || !selected[x] && c.stands(fn, x)
		}
		return !found
	})
	return found
}

// touches reports whether a function of the package, by its name, comes to
// what the writers store into (touching).
func (c *storeCode) touches(name string) bool {
	answer, ok := c.touched[name]
	if !ok {
		// One that comes back to itself counts as one that does.
		c.touched[name] = true
		answer = slices.ContainsFunc(c.funcs[name], c.touching)
		c.touched[name] = answer
	}
	return answer
}

// touching is touches for one declaration: it names the registry as a whole,
// or a part of it that the writers store into or that is not known, or calls a
// method that comes there, or a function that hands on what it reads there
// (findGiving). A method that it names without a call, to hand it on, answers
// for itself.
func (c *storeCode) touching(fn storeFunc) bool {
	if fn.decl.Body == nil {
		return false
	}
	answer := false
	called, selected := map[ast.Expr]bool{}, map[*ast.Ident]bool{}
	ast.Inspect(fn.decl.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			called[ast.Unparen(x.Fun)] = true
			name, ok := generic(x.Fun).(*ast.Ident)
			answer = answer || ok && ofPackage(fn, name) && c.giving[name.Name]
		case *ast.SelectorExpr:
			selected[x.Sel] = true
			if !c.root(fn, x.X) {
				break
			}
			method := c.kind + "." + x.Sel.Name
			_, field := c.fields[x.Sel.Name]
			switch {
			case len(c.funcs[method]) > 0:
				answer = answer || called[x] && c.touches(method)
			case field && !c.into[x.Sel.Name], lockCalls[x.Sel.Name] && c.fields[""]:
				// Another part of the variable, or the mutex it embeds.
			default:
				answer = true
			}
			return false
		case *ast.Ident:
			answer = answer || !selected[x] && c.stands(fn, x)
		}
		return !answer
	})
	return answer
}

// findGiving finds the functions of the package that are no method and may
// hand entries to who calls them: each is listed as a reader, comes to them
// (touching), and has a result that is no error or takes what it could hand
// something on by. Whoever calls one comes to them as by a method of the
// registry, and may be such a function in its turn. The tests that executed an
// enumerator are picked whoever calls it.
func (c *storeCode) findGiving() {
	for grown := true; grown; {
		grown = false
		for name, list := range c.funcs {
			if !c.giving[name] && slices.ContainsFunc(list, c.gives) {
				c.giving[name], grown = true, true
				// Who calls it comes to the entries now.
				clear(c.touched)
			}
		}
	}
}

// gives is findGiving for one declaration.
func (c *storeCode) gives(fn storeFunc) bool {
	return fn.decl.Recv == nil && slices.Contains(c.registry.Readers, FuncKey(fn.file.path, fn.decl.Name.Name)) &&
		(returnsMore(fn.decl.Type) || takesMore(fn.decl.Type)) && c.touching(fn)
}

// stores says what a function of the package, by its name, does beside storing
// into the registry (storing), "" for nothing.
func (c *storeCode) stores(name string) string {
	why, ok := c.stored[name]
	if !ok {
		c.stored[name] = "calls itself"
		why = ""
		for _, fn := range c.funcs[name] {
			why = cmp.Or(why, c.storing(fn))
		}
		c.stored[name] = why
	}
	return why
}

// storing is stores for one declaration: it may append to the registry, set a
// key of a map of it that it looked up and found free, hold a mutex, read what
// is there, make values, call functions of the package that do no more than
// that, and end, by a return or a panic. What it saw of the registry stays
// within it: it returns nothing, and stores neither that nor, for that, less.
func (c *storeCode) storing(fn storeFunc) string {
	if fn.decl.Body == nil {
		return "has no Go body"
	}
	if fn.decl.Type.Results != nil && c.comes(fn, fn.decl.Body) {
		return "returns a value, which may say what " + c.registry.Var + " holds"
	}
	w := &storeWalk{code: c, fn: fn, free: map[string]ast.Expr{}, looked: map[string]ast.Expr{}, saw: map[string]bool{}}
	why := w.block(fn.decl.Body.List)
	name := funcName(fn.decl)
	c.puts[name] = c.puts[name] || w.puts
	return why
}

// storeWalk is the reading of one function's body (stores).
type storeWalk struct {
	code *storeCode
	fn   storeFunc
	// free are the entries of a map of the registry that the function ended
	// for where they were taken, by their text, "m[key]"; and looked those a
	// variable says it of, by the variable's name.
	free, looked map[string]ast.Expr
	// saw are the variables of the function whose value may depend on what the
	// registry holds. asked is set within a statement that runs or not by what
	// it holds, and over within a loop that goes over that. puts is set once the
	// function stores.
	saw               map[string]bool
	asked, over, puts bool
}

// asks reports whether a value may depend on what the registry holds.
func (w *storeWalk) asks(e ast.Expr) bool {
	return e != nil && (w.code.comes(w.fn, e) || names(e, w.saw))
}

// firstStays says what comes of a writer that does not store by what is there.
const firstStays = ": of two entries of one name the first stays, and that may be the new one"

// part returns the field of the registry that an expression stands for, ""
// for the registry itself, and false for anything else.
func (w *storeWalk) part(e ast.Expr) (string, bool) {
	if w.code.root(w.fn, e) {
		return "", true
	}
	if sel, ok := ast.Unparen(e).(*ast.SelectorExpr); ok && w.code.root(w.fn, sel.X) {
		return sel.Sel.Name, true
	}
	return "", false
}

// block reads statements in their order. What one of them finds free holds
// within the block alone, which another may not run.
func (w *storeWalk) block(list []ast.Stmt) string {
	before := maps.Clone(w.free)
	defer maps.DeleteFunc(w.free, func(entry string, _ ast.Expr) bool { return before[entry] == nil })
	for _, stmt := range list {
		if why := w.stmt(stmt); why != "" {
			return why
		}
	}
	return ""
}

func (w *storeWalk) stmt(s ast.Stmt) string {
	switch x := s.(type) {
	case nil, *ast.EmptyStmt:
		return ""
	case *ast.ExprStmt:
		return w.values(x.X)
	case *ast.BlockStmt:
		return w.block(x.List)
	case *ast.GoStmt:
		return "starts a goroutine"
	case *ast.SendStmt:
		return "sends to a channel"
	case *ast.DeferStmt:
		if w.locks(x.Call) {
			return ""
		}
		return "defers a call of " + types.ExprString(x.Call.Fun)
	case *ast.ReturnStmt:
		if w.asked {
			return "returns, and does not fail, by what " + w.code.registry.Var + " holds" + firstStays
		}
		return w.values(x.Results...)
	case *ast.DeclStmt:
		for _, spec := range x.Decl.(*ast.GenDecl).Specs {
			if value, ok := spec.(*ast.ValueSpec); ok {
				if why := w.values(value.Values...); why != "" {
					return why
				}
				w.takes(value.Values, value.Names...)
			}
		}
		return ""
	case *ast.BranchStmt:
		if w.asked && !w.over {
			return "goes on, and does not fail, by what " + w.code.registry.Var + " holds" + firstStays
		}
		if x.Tok != token.GOTO {
			return ""
		}
	case *ast.AssignStmt:
		return w.assign(x)
	case *ast.IfStmt:
		if why := cmp.Or(w.stmt(x.Init), w.values(x.Cond)); why != "" {
			return why
		}
		asked := w.asked
		w.asked = asked || w.asks(x.Cond)
		why := cmp.Or(w.block(x.Body.List), w.stmt(x.Else))
		w.asked = asked
		if why != "" {
			return why
		}
		if x.Else == nil && w.panics(x.Body) {
			w.foundFree(x.Cond)
		}
		return ""
	case *ast.RangeStmt:
		if why := w.ranges(x.X); why != "" {
			return why
		}
		asked, over := w.asked, w.over
		w.over = w.asks(x.X)
		w.asked = asked || w.over
		// Twice: what one run of the body sees counts in the next.
		why := cmp.Or(w.writes(x.Key), w.writes(x.Value), w.block(x.Body.List), w.block(x.Body.List))
		w.asked, w.over = asked, over
		return why
	}
	return "holds a statement that is not known to do no more"
}

// ranges says why a range over an expression may do more than read it: what
// the registry holds, and a slice, an array or a map that the function is
// handed, are seen to be neither a function nor a channel.
func (w *storeWalk) ranges(e ast.Expr) string {
	if _, ok := w.part(e); ok {
		return ""
	}
	if name, ok := ast.Unparen(e).(*ast.Ident); ok && name.Obj != nil {
		if field, ok := name.Obj.Decl.(*ast.Field); ok {
			switch field.Type.(type) {
			case *ast.ArrayType, *ast.MapType, *ast.Ellipsis:
				return ""
			}
		}
	}
	return "ranges over " + types.ExprString(e) + ", which may be a function or a channel"
}

// writes says why an assignment to e may write something else than a variable
// of the function; nil is none.
func (w *storeWalk) writes(e ast.Expr) string {
	if e == nil {
		return ""
	}
	name, ok := ast.Unparen(e).(*ast.Ident)
	if !ok || name.Name != "_" && ofPackage(w.fn, name) {
		return "writes " + types.ExprString(e)
	}
	w.takes(nil, name)
	return ""
}

// takes notes that variables of the function take the values given. They may
// depend on what the registry holds, and what was known by an old value is not
// known by a new one.
func (w *storeWalk) takes(values []ast.Expr, vars ...*ast.Ident) {
	sees := w.asked || slices.ContainsFunc(values, w.asks)
	for _, name := range vars {
		w.saw[name.Name] = w.saw[name.Name] || sees
		of := map[string]bool{name.Name: true}
		maps.DeleteFunc(w.free, func(_ string, entry ast.Expr) bool { return names(entry, of) })
		maps.DeleteFunc(w.looked, func(by string, entry ast.Expr) bool { return by == name.Name || names(entry, of) })
	}
}

// put notes that the function stores by a statement that does what is said, of
// the values given, and says what of it depends on what the registry holds, ""
// for nothing.
func (w *storeWalk) put(does string, values []ast.Expr) string {
	w.puts = true
	switch {
	case w.asked:
		return does + " only where what " + w.code.registry.Var + " holds allows it" + firstStays
	case slices.ContainsFunc(values, w.asks):
		return does + " with what " + w.code.registry.Var + " holds, which a new entry changes for those after it"
	}
	return ""
}

// assign reads an assignment: to variables of the function, or into the
// registry.
func (w *storeWalk) assign(x *ast.AssignStmt) string {
	for at, target := range x.Lhs {
		index, indexed := ast.Unparen(target).(*ast.IndexExpr)
		of := target
		if indexed {
			of = index.X
		}
		part, ok := w.part(of)
		if !ok {
			if why := w.writes(target); why != "" {
				return why
			}
			w.takes(x.Rhs, ast.Unparen(target).(*ast.Ident))
			continue
		}
		into := types.ExprString(target)
		if x.Tok != token.ASSIGN || len(x.Lhs) != len(x.Rhs) {
			return "changes " + into
		}
		call, called := ast.Unparen(x.Rhs[at]).(*ast.CallExpr)
		stored := x.Rhs[at : at+1]
		switch {
		case called && w.builtin(call.Fun) == "append" && appendsTo(target, call):
			stored = call.Args[1:]
		case !indexed:
			return "sets " + into + " to another value"
		case w.free[into] == nil:
			return "sets " + into + " without a look that ends where the key is taken: a new entry may replace one that was there"
		}
		if indexed {
			stored = append([]ast.Expr{index.Index}, stored...)
		}
		if why := w.put("stores into "+into, stored); why != "" {
			return why
		}
		if !w.code.known {
			w.code.into[part] = true
		}
	}
	if why := w.values(x.Rhs...); why != "" {
		return why
	}
	// _, taken := m[key]
	if len(x.Lhs) == 2 && len(x.Rhs) == 1 {
		if name, ok := x.Lhs[1].(*ast.Ident); ok && w.entry(x.Rhs[0]) {
			w.looked[name.Name] = x.Rhs[0]
		}
	}
	return ""
}

// entry reports whether an expression is an entry of the registry under a key.
func (w *storeWalk) entry(e ast.Expr) bool {
	index, ok := ast.Unparen(e).(*ast.IndexExpr)
	if ok {
		_, ok = w.part(index.X)
	}
	return ok
}

// foundFree notes the entries that are free where a condition does not hold:
// the one that a variable says is taken, one that is not nil, and those of
// both sides of an or.
func (w *storeWalk) foundFree(cond ast.Expr) {
	switch x := ast.Unparen(cond).(type) {
	case *ast.Ident:
		if entry := w.looked[x.Name]; entry != nil {
			w.free[types.ExprString(entry)] = entry
		}
	case *ast.BinaryExpr:
		switch {
		case x.Op == token.LOR:
			w.foundFree(x.X)
			w.foundFree(x.Y)
		case x.Op == token.NEQ && types.ExprString(x.Y) == "nil" && w.entry(x.X):
			w.free[types.ExprString(x.X)] = x.X
		}
	}
}

// panics reports whether the last statement of a block is a panic.
func (w *storeWalk) panics(b *ast.BlockStmt) bool {
	if len(b.List) == 0 {
		return false
	}
	last, ok := b.List[len(b.List)-1].(*ast.ExprStmt)
	if !ok {
		return false
	}
	call, ok := last.X.(*ast.CallExpr)
	return ok && w.builtin(call.Fun) == "panic"
}

// values says what the first of the expressions that does more than make a
// value does, "" for none. Making one may fail.
func (w *storeWalk) values(list ...ast.Expr) string {
	why := ""
	var storing []*ast.CallExpr
	for _, e := range list {
		if e == nil {
			continue
		}
		ast.Inspect(e, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.FuncLit:
				why = cmp.Or(why, w.keeps(x))
				return false
			case *ast.UnaryExpr:
				if x.Op == token.ARROW {
					why = cmp.Or(why, "waits for a channel")
				}
			case *ast.CallExpr:
				if w.locks(x) || w.builtin(x.Fun) == "panic" {
					// The program ends at a panic, whatever makes its text.
					return false
				}
				why = cmp.Or(why, w.calls(ast.Unparen(x.Fun)))
				if w.code.puts[w.declared(x.Fun)] {
					storing = append(storing, x)
				}
			}
			return why == ""
		})
	}
	for _, call := range storing {
		why = cmp.Or(why, w.put("calls "+types.ExprString(call.Fun), call.Args))
	}
	return why
}

// declared is the name of the function of the package, or of the method of the
// registry's type, that a call calls, "" for any other.
func (w *storeWalk) declared(fun ast.Expr) string {
	switch f := generic(fun).(type) {
	case *ast.Ident:
		if ofPackage(w.fn, f) && w.code.names[f.Name] == token.FUNC {
			return f.Name
		}
	case *ast.SelectorExpr:
		if method := w.code.kind + "." + f.Sel.Name; w.code.root(w.fn, f.X) && len(w.code.funcs[method]) > 0 {
			return method
		}
	}
	return ""
}

// keeps says what of the registry a function literal may keep, "" for nothing:
// it names the registry, or a variable of the function that it stands in, which
// may hold what is there. It may name what the function is handed.
func (w *storeWalk) keeps(lit *ast.FuncLit) string {
	if w.code.comes(w.fn, lit) {
		return "makes a function that names " + w.code.registry.Var
	}
	kept := ""
	ast.Inspect(lit, func(n ast.Node) bool {
		if name, ok := n.(*ast.Ident); ok && !ofPackage(w.fn, name) && (name.Obj.Pos() < lit.Pos() || name.Obj.Pos() > lit.End()) {
			if _, handed := name.Obj.Decl.(*ast.Field); !handed {
				kept = cmp.Or(kept, name.Name)
			}
		}
		return kept == ""
	})
	if kept != "" {
		return "makes a function that names " + kept + ", a variable of its own"
	}
	return ""
}

// builtin is the name of the predeclared function that a call calls, "" for
// any other.
func (w *storeWalk) builtin(fun ast.Expr) string {
	name, ok := ast.Unparen(fun).(*ast.Ident)
	if !ok || !ofPackage(w.fn, name) || w.code.names[name.Name] != token.ILLEGAL {
		return ""
	}
	if _, ok := types.Universe.Lookup(name.Name).(*types.Builtin); !ok {
		return ""
	}
	return name.Name
}

// storeBuiltins are the predeclared functions that only make a value, and
// valueCalls those of the standard library, by import path and name: each
// makes a value of its arguments, or of the calls that the goroutine stands in,
// and acts on nothing. Those of fmt may call a method of an argument that makes
// its text.
var (
	storeBuiltins = map[string]bool{"append": true, "cap": true, "complex": true, "imag": true, "len": true, "make": true, "max": true, "min": true, "new": true, "real": true}
	valueCalls    = map[string]map[string]bool{
		"errors":        {"New": true, "Join": true},
		"fmt":           {"Errorf": true, "Sprint": true, "Sprintf": true, "Sprintln": true},
		"path":          {"Base": true, "Clean": true, "Dir": true, "Ext": true, "Join": true},
		"path/filepath": {"Base": true, "Clean": true, "Dir": true, "Ext": true, "Join": true, "ToSlash": true},
		"reflect":       {"TypeFor": true, "TypeOf": true},
		"runtime":       {"Caller": true},
		"slices":        {"Clone": true, "Contains": true, "Index": true},
		"strconv":       {"Itoa": true, "Quote": true},
		"strings":       {"Contains": true, "Cut": true, "HasPrefix": true, "HasSuffix": true, "Join": true, "Split": true, "ToLower": true, "ToUpper": true, "TrimPrefix": true, "TrimSpace": true, "TrimSuffix": true},
	}
)

// calls says what a call does by what it calls, "" where that only makes a
// value or stores: a conversion, a function of the package or a method of the
// registry's type that does no more, or one of storeBuiltins and valueCalls.
func (w *storeWalk) calls(fun ast.Expr) string {
	text := types.ExprString(fun)
	if name := w.declared(fun); name != "" {
		if why := w.code.stores(name); why != "" {
			return "calls " + text + ", which " + why
		}
		return ""
	}
	switch f := fun.(type) {
	case *ast.ArrayType, *ast.MapType, *ast.InterfaceType, *ast.FuncType, *ast.ChanType:
		return ""
	case *ast.IndexExpr:
		return w.calls(ast.Unparen(f.X))
	case *ast.IndexListExpr:
		return w.calls(ast.Unparen(f.X))
	case *ast.StarExpr:
		// (*T)(nil), or what a pointer to a function points to.
		return w.calls(ast.Unparen(f.X))
	case *ast.Ident:
		if !ofPackage(w.fn, f) {
			if _, handed := f.Obj.Decl.(*ast.Field); handed {
				return "calls " + text + ", which it is handed"
			}
			return "calls " + text + ", a value it holds"
		}
		_, basic := types.Universe.Lookup(f.Name).(*types.TypeName)
		if declared := w.code.names[f.Name]; declared == token.TYPE || declared == token.ILLEGAL && (basic || storeBuiltins[f.Name]) {
			return ""
		}
	case *ast.SelectorExpr:
		if q, ok := f.X.(*ast.Ident); ok && ofPackage(w.fn, q) && w.code.names[q.Name] == token.ILLEGAL && valueCalls[importNamed(w.fn.file.file.Imports, q.Name)][f.Sel.Name] {
			return ""
		}
	}
	return "calls " + text
}

// lockCalls are the methods of a mutex that take it and let it go.
var lockCalls = map[string]bool{"Lock": true, "Unlock": true, "RLock": true, "RUnlock": true}

// locks reports whether a call takes a mutex or lets it go: one that is a
// field of the registry, that the registry embeds, or that is a variable of the
// package.
func (w *storeWalk) locks(call *ast.CallExpr) bool {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || !lockCalls[sel.Sel.Name] || len(call.Args) > 0 {
		return false
	}
	if part, ok := w.part(sel.X); ok {
		return w.code.fields[part] && (part != "" || len(w.code.funcs[w.code.kind+"."+sel.Sel.Name]) == 0)
	}
	name, ok := ast.Unparen(sel.X).(*ast.Ident)
	return ok && ofPackage(w.fn, name) && w.code.mutexes[name.Name]
}
