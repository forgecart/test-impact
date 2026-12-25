// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"cmp"
	"go/ast"
	"go/types"
	"slices"
	"strconv"
)

// An entry may be a function that the program calls as it starts, to add what
// the entry stands for: all commands of one context, say. That call runs in
// every test that starts the program, and of a new entry no record says what it
// does there. entryWalk reads the function for what could reach a test that
// names nothing of what it adds:
//
//   - it names a variable of its package, which other code may read;
//   - it starts a goroutine, or sends to a channel;
//   - it calls a function that it is handed or holds, by its name or as a field
//     of a struct (deps.Go), which may do either;
//   - it sets a field of what it is handed, which the program may hand to every
//     entry, or takes something out of it. What it appends to a field, or puts
//     under a key, is what it adds.
//
// A function that it calls or names is read as well where it is of the same
// package, and by its name every method that it calls: it may run at once, as
// each function literal may. Those that stand in a composite literal do not
// count: a function in a field runs when what the entry adds is called, by the
// word of the config, and so does one in a field of the entry itself.
type entryWalk struct {
	s *selection
	// seen are the functions, the methods and the variables read.
	seen map[string]bool
}

// entryCode is a package as entryWalk reads it, for a plan once.
type entryCode struct {
	// funcs are its functions by name, and the methods of all its types by
	// theirs, after a dot.
	funcs map[string][]storeFunc
	// vars are its package-level variables, and fields the names of the fields
	// of its struct types.
	vars   map[string][]entryVar
	fields map[string]map[string]bool
}

// entryVar is a declaration of a package-level variable: the file it stands in
// and its initialiser, nil for none or one that makes several variables.
type entryVar struct {
	file  *ast.File
	value ast.Expr
}

// goFilesOf returns the Go files of the package in dir as parsed, its test files
// left out. A plan asks for a package many times, and reads it once.
func (s *selection) goFilesOf(dir string) []parsedFile {
	files, ok := s.start.files[dir]
	if !ok {
		for _, name := range s.in.Source.GoFiles(dir) {
			f, _ := parseForEmbeds(name, s.in.Source.New(name))
			files = append(files, f)
		}
		s.start.files[dir] = files
	}
	return files
}

// entryCodeOf reads the package in dir. A file that does not parse is left out:
// the package is not built, and no test of it runs.
func (s *selection) entryCodeOf(dir string) *entryCode {
	if code := s.start.code[dir]; code != nil {
		return code
	}
	code := &entryCode{funcs: map[string][]storeFunc{}, vars: map[string][]entryVar{}, fields: map[string]map[string]bool{}}
	for _, f := range s.goFilesOf(dir) {
		if f.file == nil {
			continue
		}
		for _, decl := range f.file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				name := d.Name.Name
				if d.Recv != nil {
					name = "." + name
				}
				code.funcs[name] = append(code.funcs[name], storeFunc{file: f, decl: d})
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if x, ok := spec.(*ast.TypeSpec); ok {
						for field := range structFields(x.Type, f.file.Imports) {
							if code.fields[x.Name.Name] == nil {
								code.fields[x.Name.Name] = map[string]bool{}
							}
							code.fields[x.Name.Name][field] = true
						}
					}
				}
			}
		}
		for _, spec := range variables(f.file) {
			for at, name := range spec.Names {
				v := entryVar{file: f.file}
				if len(spec.Values) == len(spec.Names) {
					v.value = spec.Values[at]
				}
				if name.Name != "_" {
					code.vars[name.Name] = append(code.vars[name.Name], v)
				}
			}
		}
	}
	s.start.code[dir] = code
	return code
}

// startsMore says what a function that a statement hands to a writer may do
// beside adding what the entry stands for (entryWalk), "" for nothing. The
// statement stands in an init function of file, of the package in dir, and
// writes a registry (registryCall).
func (s *selection) startsMore(dir string, file *ast.File, stmt ast.Stmt) string {
	w := entryWalk{s: s, seen: map[string]bool{}}
	why := ""
	for _, arg := range stmt.(*ast.ExprStmt).X.(*ast.CallExpr).Args {
		why = cmp.Or(why, w.value(dir, file, arg, ""))
	}
	return why
}

// value reads what is handed to a writer in a file of the package in dir, where
// it is a function: a literal, or by its name one of the package or of another of
// the workspace. A variable stands for its initialiser, and holds any function
// where that is a call, an element or nothing. held is the variable that e is the
// initialiser of, "" for what is handed itself.
func (w entryWalk) value(dir string, file *ast.File, e ast.Expr, held string) string {
	name, gives := "", "what "+types.ExprString(e)+" gives"
	of, by := "its function ", " "
	if held != "" {
		gives = "the variable " + held + " holds " + gives
		of, by = "the function that the variable "+held+" holds ", ", which the variable "+held+" holds, "
	}
	switch x := ast.Unparen(e).(type) {
	case *ast.FuncLit:
		if does := w.body(dir, file, x.Body); does != "" {
			return of + does
		}
	case *ast.Ident:
		name = x.Name
	case *ast.SelectorExpr:
		q, ok := x.X.(*ast.Ident)
		if !ok {
			return gives
		}
		if inner, ok := w.imported(dir, file, q.Name); ok {
			dir, name = inner, x.Sel.Name
		} else if importNamed(file.Imports, q.Name) == "" {
			return gives
		}
	case *ast.CallExpr, *ast.IndexExpr, *ast.StarExpr, *ast.TypeAssertExpr:
		return gives
	}
	if name == "" {
		return ""
	}
	why := w.function(dir, name, by)
	if key := dir + " var " + name; !w.seen[key] {
		w.seen[key] = true
		for _, v := range w.s.entryCodeOf(dir).vars[name] {
			if v.value == nil {
				why = cmp.Or(why, "the variable "+name+" holds what other code gives it")
				continue
			}
			why = cmp.Or(why, w.value(dir, v.file, v.value, name))
		}
	}
	return why
}

// imported returns the directory of the package of the workspace that a file of
// the package in dir knows by a name.
func (w entryWalk) imported(dir string, file *ast.File, name string) (string, bool) {
	for _, spec := range file.Imports {
		local := ""
		if spec.Name != nil {
			local = spec.Name.Name
		}
		importPath, _ := strconv.Unquote(spec.Path.Value)
		if inner, in := w.s.in.Config.PackageDir(importPath); in && slices.Contains(importNames(local, importPath, w.s.resolver(dir, false)), name) {
			return inner, true
		}
	}
	return "", false
}

// function reads the function of a name of the package in dir, or for a name
// after a dot every method, and says of the first that does more what it does,
// after its name and by.
func (w entryWalk) function(dir, name, by string) string {
	key := dir + " " + name
	if w.seen[key] {
		return ""
	}
	w.seen[key] = true
	for _, fn := range w.s.entryCodeOf(dir).funcs[name] {
		if fn.decl.Body == nil {
			continue
		}
		if why := w.body(dir, fn.file.file, fn.decl.Body); why != "" {
			return funcName(fn.decl) + by + why
		}
	}
	return ""
}

// body reads the body of a function of file, of the package in dir.
func (w entryWalk) body(dir string, file *ast.File, body *ast.BlockStmt) string {
	code, why := w.s.entryCodeOf(dir), ""
	of := storeFunc{file: parsedFile{file: file}}
	selected, called, kept := map[*ast.Ident]bool{}, map[ast.Expr]bool{}, map[ast.Expr]bool{}
	reads := func(at ast.Expr, name string) {
		if does := w.function(dir, name, ", which "); does != "" {
			how := "names "
			if called[at] {
				how = "calls "
			}
			why = cmp.Or(why, how+does)
		}
	}
	ast.Inspect(body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CompositeLit:
			for _, e := range x.Elts {
				if pair, ok := e.(*ast.KeyValueExpr); ok {
					kept[pair.Key], e = true, pair.Value
				}
				kept[ast.Unparen(e)] = true
			}
		case *ast.FuncLit:
			return !kept[x]
		case *ast.GoStmt:
			why = cmp.Or(why, "starts a goroutine")
		case *ast.SendStmt:
			why = cmp.Or(why, "sends to a channel")
		case *ast.AssignStmt:
			for at, to := range x.Lhs {
				if len(x.Lhs) != len(x.Rhs) || !appendsTo(to, x.Rhs[at]) {
					why = cmp.Or(why, sets(to))
				}
			}
		case *ast.IncDecStmt:
			why = cmp.Or(why, sets(x.X))
		case *ast.CallExpr:
			called[generic(x.Fun)] = true
		case *ast.SelectorExpr:
			selected[x.Sel] = true
			if kept[x] {
				break
			}
			if called[x] && w.isField(dir, file, x) {
				why = cmp.Or(why, "calls "+types.ExprString(x)+", a function that it is handed")
			}
			reads(x, "."+x.Sel.Name)
		case *ast.Ident:
			switch {
			case selected[x]:
			case !ofPackage(of, x):
				if called[x] && x.Obj.Kind != ast.Typ {
					why = cmp.Or(why, "calls "+x.Name+", a function that it is handed or holds")
				}
			case called[x] && takesAway[x.Name] && len(code.funcs[x.Name]) == 0:
				why = cmp.Or(why, "calls "+x.Name)
			case len(code.vars[x.Name]) > 0:
				why = cmp.Or(why, "names "+x.Name+", a variable of its package")
			case !kept[x]:
				reads(x, x.Name)
			}
		}
		return why == ""
	})
	return why
}

// takesAway are the predeclared functions that change what they are handed.
var takesAway = map[string]bool{"clear": true, "close": true, "copy": true, "delete": true}

// isField reports whether a selector takes a field of a value that a function is
// handed, by the struct type that its parameter or its receiver is declared of.
func (w entryWalk) isField(dir string, file *ast.File, sel *ast.SelectorExpr) bool {
	of, ok := sel.X.(*ast.Ident)
	if !ok || of.Obj == nil {
		return false
	}
	param, ok := of.Obj.Decl.(*ast.Field)
	if !ok {
		return false
	}
	t := param.Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	if other, ok := t.(*ast.SelectorExpr); ok {
		if name, ok := other.X.(*ast.Ident); ok {
			if dir, ok = w.imported(dir, file, name.Name); !ok {
				return false
			}
		}
		t = other.Sel
	}
	return w.s.entryCodeOf(dir).fields[typeName(t)][sel.Sel.Name]
}

// sets says which field an assignment sets of what a function is handed, of its
// receiver or of a package, or what one of them points to; "" for a variable of
// its own and for an element of a list or a map.
func sets(to ast.Expr) string {
	of := ast.Unparen(to)
	switch of.(type) {
	case *ast.SelectorExpr, *ast.StarExpr:
	default:
		return ""
	}
	for {
		switch x := of.(type) {
		case *ast.SelectorExpr:
			of = ast.Unparen(x.X)
		case *ast.StarExpr:
			of = ast.Unparen(x.X)
		case *ast.IndexExpr:
			of = ast.Unparen(x.X)
		case *ast.Ident:
			if x.Obj != nil {
				if _, handed := x.Obj.Decl.(*ast.Field); !handed {
					return ""
				}
			}
			return "sets " + types.ExprString(to)
		default:
			return "sets " + types.ExprString(to)
		}
	}
}

// appendsTo reports whether a value is what an expression held with more
// appended to it.
func appendsTo(e, value ast.Expr) bool {
	call, ok := ast.Unparen(value).(*ast.CallExpr)
	return ok && types.ExprString(call.Fun) == "append" && len(call.Args) > 0 && types.ExprString(call.Args[0]) == types.ExprString(e)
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
