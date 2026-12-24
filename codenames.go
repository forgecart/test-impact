// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// The Go code of the tree under test by what it names, for the tests whose
// record is older than the code they run (olduse.go): what such a test
// executes now no record says, so it is taken to execute everything its code
// can come to by name.
//
// A declaration comes to every declaration that it names: of its own package,
// and of the workspace's packages it imports. A type comes to its exported
// methods, for whoever holds a value of it may call them, by an interface or
// by reflection too, and every value's type is named by the code that makes
// the value. An unexported method is called only where its own package selects
// its name. Local names are not told from those of the package: that takes
// too much rather than too little.
//
// Start code, an init function or a variable whose initialiser calls, runs
// before every test of a binary that links it, and most of what it names it
// only puts away: the entries of a registry. What it puts away lies in the
// package-level variables that it, or what it calls, names, and only code that
// names one of those can take it out again. So such a variable comes to
// all that the start code names, and the start code of a linked package by
// itself to nothing, unless it opens a database or hands what it names to
// code outside the workspace, which may call it at any time.
//
// What a declaration says of a database is read off its texts (codeText): its
// string constants, those put together from constants and other values, the
// files a //go:embed directive takes, and the typed queries it calls.

// codeUnit is a declaration: a function, a method, a type, or one line of a
// constant or a variable declaration. A typed query is one too.
type codeUnit struct {
	id         int
	dir        string
	file, name string
	kind       byte
	// setup is set for the code that sets every test's database up alike
	// (Config.setupCode), test for a declaration of a test file, and came for one
	// of the first that is not as it was when the map was recorded.
	setup, test, came bool
	// mentions are the names it names, until they are resolved; next is what
	// they stand for, runs those of them it calls itself and hands those it
	// hands to code outside the workspace.
	mentions          []mention
	next, runs, hands []*codeUnit
	// calls are those of the code that sets a database up, and names is set
	// where it names a declaration of that code or calls it, so that a name it
	// holds may go there. pkg is its package.
	calls []kitCall
	names bool
	pkg   *codePkg
	text  codeText
}

// The kinds of a codeUnit.
const (
	unitFunc  = 'f'
	unitType  = 't'
	unitConst = 'c'
	unitVar   = 'v'
	unitQuery = 'q'
)

// mention is a name in a declaration: of the package in dir, of its own
// package where dir is "", or selected of a value where dir is ".". called is
// set where the declaration calls it itself, and handed where it is handed to
// a function outside the workspace.
type mention struct {
	dir, name      string
	called, handed bool
}

// codePkg are the declarations of the Go files of one package, or of its test
// files, those of its external test package among them.
type codePkg struct {
	dir   string
	units []*codeUnit
	decls map[string][]*codeUnit
	// methods are those of each type, by the type's name.
	methods map[string][]*codeUnit
	// starts is its start code, imports the workspace's packages it imports.
	starts  []*codeUnit
	imports map[string]bool
	// kit is 1 where it holds the code that sets a database up, -1 where not,
	// 0 before it was asked (holdsKit).
	kit int
	// unread says why what it does cannot be read; "" where it can.
	unread string
}

// codeIndex is the code that the tests asked about link, read once.
type codeIndex struct {
	cfg  *Config
	src  Source
	want *sought
	// dirs are the files of the tree under test, by directory.
	dirs map[string][]string
	// pkgs are the packages read, by directory, and tests their test files.
	pkgs    map[string]*codePkg
	tests   map[string]*codePkg
	clauses map[string]string
	kept    map[string][]byte
	units   []*codeUnit
	// queries are the typed queries by name, outs the query files of each
	// package sqlc generates, by its directory.
	queries map[string][]*codeUnit
	outs    map[string][]string
	// applies are the functions that read or apply the embedded files of a
	// database (FilesMap), by key, and trees the directories of their
	// packages.
	applies, trees map[string]bool
	// kit are the functions of the code that sets a database up, by
	// directory and name, the methods under ".", kitTypes its types and
	// kitUnits its declarations by key, and does what each function of it does
	// (kitDoes). landed are the files that differ from the map's commit.
	kit      map[string]map[string][]kitFunc
	kitTypes map[string]ast.Expr
	kitUnits map[string][]*codeUnit
	does     map[string]*kitWork
	landed   map[string]bool
	// linked are the packages each test binary links, begun what each unit of
	// start code does (startOf), and startRoots what of it counts as run by
	// every test of a binary (started).
	linked     map[string]map[string]bool
	begun      map[*codeUnit]*codeStart
	startRoots map[string][]*codeUnit
	// named are the units each unit is named by (link turned round).
	named [][]*codeUnit
}

// kitFunc is a function of the code that sets a database up that other
// packages can call: a method too, but of a type that is not exported only
// where an exported declaration gives the type out. params are the types of its
// parameters; where rest is set the last takes every argument from there on.
type kitFunc struct {
	key    string
	params []ast.Expr
	rest   bool
}

// kitCall is a call of one: of the package in dir, or by the name of a method
// alone, where dir is ".". open is set where it hands it a text that does not
// stand written out in the call, and steers where it hands it a text, a number or
// the like.
type kitCall struct {
	dir, key     string
	open, steers bool
}

// kitWork is what a function of the code that sets a database up does with one,
// itself or by one of that code that it calls: whether it may send a statement,
// whether a statement of its own is not all there, so that a text that it is
// handed may be the name of a relation, and whether it is not as it was when the
// map was recorded. alone are the names that it holds as a text of their own.
type kitWork struct {
	sends, open, came bool
	alone             map[string]bool
}

// readKit reads the functions of the code that sets a database up.
func (ix *codeIndex) readKit() {
	hidden, given := map[string][]*ast.FuncDecl{}, map[string]bool{}
	of := func(dir string) map[string][]kitFunc {
		if ix.kit[dir] == nil {
			ix.kit[dir] = map[string][]kitFunc{}
		}
		return ix.kit[dir]
	}
	take := func(dir, file string, fn *ast.FuncDecl) {
		k := kitFunc{key: file + "#" + funcName(fn)}
		for _, field := range fn.Type.Params.List {
			typ := field.Type
			if t, ok := typ.(*ast.Ellipsis); ok {
				typ, k.rest = t.Elt, true
			}
			for range max(1, len(field.Names)) {
				k.params = append(k.params, typ)
			}
		}
		if fn.Recv != nil {
			dir = "."
		}
		of(dir)[fn.Name.Name] = append(of(dir)[fn.Name.Name], k)
	}
	gives := func(dir string, n ast.Node) {
		ast.Inspect(n, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				given[dir+"#"+id.Name] = true
			}
			return true
		})
	}
	for dir, files := range ix.dirs {
		for _, file := range files {
			if !ix.cfg.setupCode(file) {
				continue
			}
			// Another file than one of Go holds no declaration.
			parsed, _ := parser.ParseFile(token.NewFileSet(), "", ix.read(file, true), parser.SkipObjectResolution)
			of(dir)
			for _, decl := range parsed.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if !d.Name.IsExported() {
						continue
					}
					if typ, _, _ := strings.Cut(funcName(d), "."); !ast.IsExported(typ) {
						hidden[file+"#"+typ] = append(hidden[file+"#"+typ], d)
						continue
					}
					take(dir, file, d)
					if d.Type.Results != nil {
						gives(dir, d.Type.Results)
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						switch spec := spec.(type) {
						case *ast.TypeSpec:
							ix.kitTypes[dir+"#"+spec.Name.Name] = spec.Type
							if spec.Name.IsExported() {
								gives(dir, spec.Type)
							}
						case *ast.ValueSpec:
							if slices.ContainsFunc(spec.Names, (*ast.Ident).IsExported) {
								gives(dir, spec)
							}
						}
					}
				}
			}
		}
	}
	for at, methods := range hidden {
		file, typ := splitKey(at)
		if given[path.Dir(file)+"#"+typ] {
			for _, fn := range methods {
				take(path.Dir(file), file, fn)
			}
		}
	}
}

// carries reports whether a value of a type that the code in dir writes can hold
// a text, or with values set a number or the like too: such a value itself, or a
// list, a map or a struct of that code with one. A function and what comes from
// elsewhere hold none.
func (ix *codeIndex) carries(dir string, typ ast.Expr, values bool, seen map[string]bool) bool {
	switch t := typ.(type) {
	case *ast.Ident:
		at := dir + "#" + t.Name
		if of, ok := ix.kitTypes[at]; ok {
			was := seen[at]
			seen[at] = true
			return !was && ix.carries(dir, of, values, seen)
		}
		return t.Name == "string" || values
	case *ast.StarExpr:
		return ix.carries(dir, t.X, values, seen)
	case *ast.ArrayType:
		return ix.carries(dir, t.Elt, values, seen)
	case *ast.MapType:
		return ix.carries(dir, t.Key, values, seen) || ix.carries(dir, t.Value, values, seen)
	case *ast.StructType:
		return slices.ContainsFunc(t.Fields.List, func(f *ast.Field) bool { return ix.carries(dir, f.Type, values, seen) })
	}
	return false
}

// written reports whether an argument stands written out, with every text that
// it holds.
func written(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.BasicLit:
		return true
	case *ast.Ident:
		return x.Name == "true" || x.Name == "false" || x.Name == "nil"
	case *ast.UnaryExpr:
		return written(x.X)
	case *ast.CompositeLit:
		_, keys := x.Type.(*ast.MapType)
		return !slices.ContainsFunc(x.Elts, func(e ast.Expr) bool {
			if pair, ok := e.(*ast.KeyValueExpr); ok {
				return keys && !written(pair.Key) || !written(pair.Value)
			}
			return !written(e)
		})
	}
	return false
}

// kitDoes says what a function of the code that sets a database up does with
// one.
func (ix *codeIndex) kitDoes(key string) *kitWork {
	if does, ok := ix.does[key]; ok {
		return does
	}
	does := &kitWork{alone: map[string]bool{}}
	ix.does[key] = does
	seen := map[string]bool{key: true}
	for queue := []string{key}; len(queue) > 0; queue = queue[1:] {
		for _, u := range ix.kitUnits[queue[0]] {
			does.sends = does.sends || u.text.sends || u.text.blind != ""
			does.open = does.open || u.text.unmade() != ""
			does.came = does.came || u.came
			maps.Copy(does.alone, u.text.alone)
			var calls []string
			for _, v := range u.next {
				if v.kind != unitType {
					calls = append(calls, v.file+"#"+v.name)
				}
			}
			for _, m := range u.mentions {
				for _, k := range ix.kit["."][m.name] {
					calls = append(calls, k.key)
				}
			}
			for _, k := range calls {
				if !seen[k] {
					seen[k] = true
					queue = append(queue, k)
				}
			}
		}
	}
	return does
}

// holdsKit reports whether a package's files can hold a value of a type of
// the code that sets a database up: it imports that code, itself or through
// others.
func (ix *codeIndex) holdsKit(p *codePkg) bool {
	if p.kit == 0 {
		p.kit = -1
		for dir := range p.imports {
			if ix.kit[dir] != nil || ix.holdsKit(ix.pkg(dir)) {
				p.kit = 1
				break
			}
		}
	}
	return p.kit > 0
}

func newCodeIndex(cfg *Config, src Source, files []string, want *sought) *codeIndex {
	ix := &codeIndex{
		cfg: cfg, src: src, want: want, dirs: map[string][]string{}, pkgs: map[string]*codePkg{}, tests: map[string]*codePkg{},
		clauses: map[string]string{}, kept: map[string][]byte{}, queries: map[string][]*codeUnit{}, outs: map[string][]string{}, applies: map[string]bool{}, trees: map[string]bool{},
		kit: map[string]map[string][]kitFunc{}, kitTypes: map[string]ast.Expr{}, kitUnits: map[string][]*codeUnit{}, does: map[string]*kitWork{}, landed: map[string]bool{},
		linked: map[string]map[string]bool{}, begun: map[*codeUnit]*codeStart{}, startRoots: map[string][]*codeUnit{},
	}
	for _, file := range files {
		ix.dirs[path.Dir(file)] = append(ix.dirs[path.Dir(file)], file)
	}
	ix.readKit()
	return ix
}

func (ix *codeIndex) newPkg(dir string) *codePkg {
	return &codePkg{dir: dir, decls: map[string][]*codeUnit{}, methods: map[string][]*codeUnit{}, imports: map[string]bool{}}
}

func (ix *codeIndex) add(p *codePkg, u *codeUnit) *codeUnit {
	u.id, u.dir, u.pkg = len(ix.units), p.dir, p
	ix.units, p.units = append(ix.units, u), append(p.units, u)
	return u
}

// read returns a file of the tree under test, and keeps it where it is read
// again.
func (ix *codeIndex) read(file string, again bool) []byte {
	src, ok := ix.kept[file]
	if !ok {
		src = ix.src.New(file)
	}
	delete(ix.kept, file)
	if again {
		ix.kept[file] = src
	}
	return src
}

// clause returns the name of the package in dir: that of its first Go file
// that has one, else the last element of the directory.
func (ix *codeIndex) clause(dir string) string {
	if name, ok := ix.clauses[dir]; ok {
		return name
	}
	name := path.Base(dir)
	for _, file := range ix.dirs[dir] {
		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			continue
		}
		if parsed, err := parser.ParseFile(token.NewFileSet(), "", ix.read(file, true), parser.PackageClauseOnly); err == nil {
			name = parsed.Name.Name
			break
		}
	}
	ix.clauses[dir] = name
	return name
}

// pkg reads the package in dir, its test files left out. The code generated
// from proto files is not read: it sends no statement. Nor is that generated
// by sqlc, whose queries are read instead.
func (ix *codeIndex) pkg(dir string) *codePkg {
	if p, ok := ix.pkgs[dir]; ok {
		return p
	}
	p := ix.newPkg(dir)
	ix.pkgs[dir] = p
	// A package that the tree does not hold is one generated from proto files
	// or from typed queries.
	found := ix.outs[dir] != nil || ix.cfg.GeneratedDir(dir) && ix.cfg.Generated.Proto.Root != ""
	for _, file := range ix.dirs[dir] {
		switch {
		case strings.HasSuffix(file, ".s") || strings.HasSuffix(file, ".syso"):
			p.unread = first(p.unread, file+" is no Go code")
		case !strings.HasSuffix(file, ".go"):
		case strings.HasSuffix(file, "_test.go"):
			found = true
		case bytes.Contains(ix.read(file, true), []byte("// Code generated by protoc-gen")),
			ix.outs[dir] != nil && bytes.Contains(ix.read(file, true), []byte("// Code generated by sqlc")):
			found = true
			delete(ix.kept, file)
		default:
			found = true
			ix.file(p, file)
		}
	}
	if !found {
		p.unread = "the tree under test holds no Go file of the package " + dir
	}
	ix.settle(p, p)
	for _, file := range ix.outs[dir] {
		queries := Queries(ix.src.New(file))
		for _, name := range slices.Sorted(maps.Keys(queries)) {
			u := ix.add(p, &codeUnit{file: file, name: name, kind: unitQuery})
			ix.want.text(&u.text, queries[name])
			ix.queries[name] = append(ix.queries[name], u)
		}
	}
	return p
}

// testPkg reads the test files of the package in dir. Those of its external test
// package are not told apart: a name of one may be one of the package itself.
func (ix *codeIndex) testPkg(dir string) *codePkg {
	if p, ok := ix.tests[dir]; ok {
		return p
	}
	own, p := ix.pkg(dir), ix.newPkg(dir)
	ix.tests[dir] = p
	for _, file := range ix.dirs[dir] {
		if strings.HasSuffix(file, "_test.go") {
			ix.file(p, file)
		}
	}
	ix.settle(p, p, own)
	return p
}

// settle resolves what the units of p name of their own package, whose
// declarations are those of in, and has each type come to its exported
// methods.
func (ix *codeIndex) settle(p *codePkg, in ...*codePkg) {
	hidden := map[string][]*codeUnit{}
	for _, q := range in {
		for _, methods := range q.methods {
			for _, m := range methods {
				if _, name, _ := strings.Cut(m.name, "."); !ast.IsExported(name) {
					hidden[name] = append(hidden[name], m)
				}
			}
		}
	}
	for _, u := range p.units {
		kept := u.mentions[:0]
		for _, m := range u.mentions {
			switch m.dir {
			case "":
				for _, q := range in {
					u.comes(q.decls[m.name], m)
				}
			case ".":
				u.comes(hidden[m.name], m)
				kept = append(kept, m)
			default:
				kept = append(kept, m)
			}
		}
		u.mentions = kept
	}
	for typ, methods := range p.methods {
		for _, q := range in {
			for _, t := range q.decls[typ] {
				for _, m := range methods {
					if _, name, _ := strings.Cut(m.name, "."); ast.IsExported(name) {
						t.next = append(t.next, m)
					}
				}
			}
		}
	}
}

// comes notes that u names the units, as the mention says.
func (u *codeUnit) comes(to []*codeUnit, m mention) {
	for _, v := range to {
		u.next = append(u.next, v)
		if m.called {
			u.runs = append(u.runs, v)
		}
		if m.handed {
			u.hands = append(u.hands, v)
		}
	}
}

// file reads one Go file into p.
func (ix *codeIndex) file(p *codePkg, name string) {
	src := ix.read(name, false)
	mode := parser.SkipObjectResolution
	if bytes.Contains(src, []byte("//go:")) {
		mode |= parser.ParseComments
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", src, mode)
	if err != nil {
		p.unread = first(p.unread, name+" does not parse")
		return
	}
	f := &codeFile{ix: ix, pkg: p, name: name, src: src, setup: ix.cfg.setupCode(name), imports: map[string]string{}, outside: map[string]string{}}
	if f.setup && ix.landed[name] {
		f.was = declTexts(ix.src.Old(name))
	}
	for _, imp := range file.Imports {
		target, _ := strconv.Unquote(imp.Path.Value)
		if target == "C" {
			p.unread = first(p.unread, name+" holds C code")
			continue
		}
		local := ""
		if imp.Name != nil {
			local = imp.Name.Name
		}
		dir, inner := ix.cfg.PackageDir(target)
		if !inner {
			if local == "" {
				if local = path.Base(target); majorVersion(local) {
					local = path.Base(path.Dir(target))
				}
			}
			f.outside[local] = target
			continue
		}
		p.imports[dir] = true
		switch local {
		case "":
			f.imports[ix.clause(dir)] = dir
		case ".":
			f.dots = append(f.dots, dir)
		case "_":
		default:
			f.imports[local] = dir
		}
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			u := f.unit(d, funcName(d), unitFunc)
			switch {
			case d.Recv != nil:
				typ, _, _ := strings.Cut(u.name, ".")
				p.methods[typ] = append(p.methods[typ], u)
			case u.name == "init":
				p.starts = append(p.starts, u)
			default:
				p.decls[u.name] = append(p.decls[u.name], u)
			}
		case *ast.GenDecl:
			f.declares(d)
		}
	}
	if file.Comments != nil {
		for _, d := range embedDirectives(file) {
			for _, u := range p.decls[d.name] {
				f.embeds(u, d.patterns)
			}
		}
		if to := f.linkname(file); to != "" {
			p.unread = first(p.unread, name+" ties a function to one of "+to+" (go:linkname)")
		}
	}
}

// codeFile is a Go file while it is read: the workspace's packages it
// imports, by the name it gives them, those outside, and those it imports
// with a dot.
type codeFile struct {
	ix               *codeIndex
	pkg              *codePkg
	name             string
	src              []byte
	setup            bool
	imports, outside map[string]string
	dots             []string
	// was are the texts of the declarations that a file of the code that sets a
	// database up held when the map was recorded; nil where it is as it was.
	was map[string]bool
}

// declTexts returns the texts of the declarations of a Go file, by which a
// codeUnit is told to be as it was.
func declTexts(src []byte) map[string]bool {
	out := map[string]bool{}
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
	if err != nil {
		return out
	}
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.GenDecl); ok {
			for _, spec := range d.Specs {
				out[nodeText(src, spec)] = true
			}
			continue
		}
		out[nodeText(src, decl)] = true
	}
	return out
}

// nodeText returns the text of a node of a file that is parsed by itself.
func nodeText(src []byte, n ast.Node) string {
	return string(src[n.Pos()-1 : n.End()-1])
}

// declares reads the types, the constants and the variables of a
// declaration.
func (f *codeFile) declares(d *ast.GenDecl) {
	var last *codeUnit
	for _, spec := range d.Specs {
		switch spec := spec.(type) {
		case *ast.TypeSpec:
			u := f.unit(spec, spec.Name.Name, unitType)
			f.pkg.decls[u.name] = append(f.pkg.decls[u.name], u)
		case *ast.ValueSpec:
			kind := byte(unitVar)
			if d.Tok == token.CONST {
				kind = unitConst
			}
			u := f.unit(spec, spec.Names[0].Name, kind)
			if kind == unitConst && len(spec.Values) == 0 {
				// The line repeats the expression above it.
				u.next = append(u.next, last)
			} else {
				last = u
			}
			for _, id := range spec.Names {
				if id.Name != "_" {
					f.pkg.decls[id.Name] = append(f.pkg.decls[id.Name], u)
				}
			}
			if slices.ContainsFunc(spec.Values, runsAtStart) {
				f.pkg.starts = append(f.pkg.starts, u)
			}
		}
	}
}

// runsAtStart reports whether an initialiser calls a function when it runs.
// A conversion to a type written out, as in the lines that hold a type to an
// interface, is no call.
func runsAtStart(value ast.Expr) bool {
	calls := false
	ast.Inspect(value, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			switch ast.Unparen(x.Fun).(type) {
			case *ast.StarExpr, *ast.ArrayType, *ast.MapType, *ast.InterfaceType, *ast.ChanType, *ast.FuncType, *ast.StructType:
				return true
			}
			calls = true
		}
		return !calls
	})
	return calls
}

// linkname returns the package of the workspace that a //go:linkname directive
// of a file names, by which a function runs that no name in the code shows; ""
// for none.
func (f *codeFile) linkname(file *ast.File) string {
	for _, group := range file.Comments {
		for _, comment := range group.List {
			args, ok := strings.CutPrefix(comment.Text, "//go:linkname ")
			if names := strings.Fields(args); ok && len(names) == 2 {
				slash := strings.LastIndex(names[1], "/") + 1
				path, _, _ := strings.Cut(names[1][slash:], ".")
				if dir, ok := f.ix.cfg.PackageDir(names[1][:slash] + path); ok {
					return dir
				}
			}
		}
	}
	return ""
}

// embeds reads the files a //go:embed directive takes as texts of the
// variable: those that may hold a statement. A migration, a fixture and a
// roles file are left out: who reads the embedded ones the config says
// (FilesMap).
func (f *codeFile) embeds(u *codeUnit, patterns []string) {
	for dir, files := range f.ix.dirs {
		if dir != f.pkg.dir && !strings.HasPrefix(dir, f.pkg.dir+"/") {
			continue
		}
		for _, file := range files {
			if f.ix.cfg.dbKind(file) != "" || slices.Contains(notStatements, path.Ext(file)) {
				continue
			}
			rel := strings.TrimPrefix(file, f.pkg.dir+"/")
			if slices.ContainsFunc(patterns, func(p string) bool { return patternTakes(p, rel) }) {
				f.ix.want.text(&u.text, string(f.ix.src.New(file)))
			}
		}
	}
}

// notStatements are the extensions of the files that hold no statement of
// SQL.
var notStatements = []string{".js", ".mjs", ".css", ".map", ".svg", ".png", ".jpg", ".jpeg", ".gif", ".ico", ".webp", ".woff", ".woff2", ".ttf", ".wasm", ".gz", ".zip", ".pb"}

// unit reads a declaration.
func (f *codeFile) unit(node ast.Node, name string, kind byte) *codeUnit {
	u := f.ix.add(f.pkg, &codeUnit{file: f.name, name: name, kind: kind, setup: f.setup, test: strings.HasSuffix(f.name, "_test.go"), came: f.was != nil && !f.was[nodeText(f.src, node)]})
	if f.setup {
		f.ix.kitUnits[f.name+"#"+name] = append(f.ix.kitUnits[f.name+"#"+name], u)
	}
	r := &unitReader{codeFile: f, u: u, seen: map[mention]bool{}, parts: map[ast.Node]bool{}, foreign: f.foreign(node)}
	ast.Walk(r, node)
	return u
}

// foreign returns the names of the parameters in a declaration whose types
// come from outside the workspace, such as t *testing.T, where the name stands
// for nothing else in it.
func (f *codeFile) foreign(node ast.Node) map[string]bool {
	out := map[string]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncType:
			for _, field := range x.Params.List {
				typ := field.Type
				if star, ok := typ.(*ast.StarExpr); ok {
					typ = star.X
				}
				outside := false
				if sel, ok := typ.(*ast.SelectorExpr); ok {
					outside = f.outside[sel.X.(*ast.Ident).Name] != ""
				}
				for _, id := range field.Names {
					was, known := out[id.Name]
					out[id.Name] = outside && (was || !known)
				}
			}
		case *ast.AssignStmt:
			for _, e := range x.Lhs {
				if id, ok := e.(*ast.Ident); ok {
					out[id.Name] = false
				}
			}
		case *ast.ValueSpec:
			for _, id := range x.Names {
				out[id.Name] = false
			}
		case *ast.RangeStmt:
			for _, e := range []ast.Expr{x.Key, x.Value} {
				if id, ok := e.(*ast.Ident); ok {
					out[id.Name] = false
				}
			}
		}
		return true
	})
	return out
}

// unitReader walks a declaration.
type unitReader struct {
	*codeFile
	u    *codeUnit
	seen map[mention]bool
	// parts are the expressions read already as a part of a longer text.
	parts map[ast.Node]bool
	// foreign are the parameters whose types are none of the workspace's.
	foreign map[string]bool
	// stored is set inside a function literal that is not called where it
	// stands, handed inside the arguments of a call out of the workspace.
	stored, handed bool
}

func (r *unitReader) mention(dir, name string, called bool) {
	m := mention{dir: dir, name: name, called: called && !r.stored, handed: r.handed}
	if !r.seen[m] {
		r.seen[m] = true
		r.u.mentions = append(r.u.mentions, m)
	}
}

// name notes the name an expression gives, called or not, and reports
// whether the expression is one: a plain name, or one selected.
func (r *unitReader) name(e ast.Expr, called bool) bool {
	switch x := e.(type) {
	case *ast.Ident:
		r.mention("", x.Name, called)
		for _, dir := range r.dots {
			r.mention(dir, x.Name, called)
		}
		return true
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			if dir, ok := r.imports[id.Name]; ok {
				r.mention(dir, x.Sel.Name, called)
				return true
			}
			if from, ok := r.outside[id.Name]; ok {
				r.ix.want.outside(&r.u.text, from, x.Sel.Name)
				return true
			}
		}
		r.mention(".", x.Sel.Name, called)
		ast.Walk(r, x.X)
		return true
	}
	return false
}

func (r *unitReader) Visit(n ast.Node) ast.Visitor {
	switch x := n.(type) {
	case *ast.Ident:
		r.name(x, false)
	case *ast.SelectorExpr:
		r.name(x, false)
		return nil
	case *ast.Field:
		// The names of fields and of parameters name nothing.
		if x.Type != nil {
			ast.Walk(r, x.Type)
		}
		return nil
	case *ast.FuncLit:
		inner := *r
		inner.stored = true
		ast.Walk(&inner, x.Type)
		ast.Walk(&inner, x.Body)
		return nil
	case *ast.CallExpr:
		r.call(x)
		return nil
	case *ast.BinaryExpr:
		if !r.parts[x] {
			r.ix.want.text(&r.u.text, joined(x, r.parts))
		}
	case *ast.BasicLit:
		text, _ := constant(x)
		if strings.Contains(text, "%") {
			r.ix.want.text(&r.u.text, verbs(text))
		}
		if !r.parts[x] {
			r.ix.want.text(&r.u.text, text)
		}
		r.ix.want.opened(&r.u.text, r.pkg.dir, text)
		if strings.Contains(text, "/") {
			r.ix.want.path(&r.u.text, text)
		}
	case *ast.CompositeLit:
		// pgx.Identifier{"schema", "table"}: a relation by its names.
		if sel, ok := x.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Identifier" {
			for _, e := range x.Elts {
				r.relation(e)
			}
		}
	}
	return r
}

// relation reads an expression that names a relation without a statement.
func (r *unitReader) relation(e ast.Expr) {
	if name, ok := constant(e); ok {
		r.ix.want.text(&r.u.text, "from "+name)
	} else {
		r.u.text.open = first(r.u.text.open, "a name it hands on")
	}
}

// constant returns the value of a string constant that stands written out.
func constant(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok {
		return "", false
	}
	text, err := strconv.Unquote(lit.Value)
	return text, err == nil
}

// call reads a call: what it calls, and what it hands to it.
func (r *unitReader) call(x *ast.CallExpr) {
	r.puts(x)
	fun := ast.Unparen(x.Fun)
	switch index := fun.(type) {
	case *ast.IndexExpr:
		fun = index.X
		ast.Walk(r, index.Index)
	case *ast.IndexListExpr:
		fun = index.X
		for _, e := range index.Indices {
			ast.Walk(r, e)
		}
	}
	args := *r
	kit := ""
	switch f := fun.(type) {
	case *ast.FuncLit:
		// Called where it stands: its body runs with the declaration.
		ast.Walk(r, f.Type)
		ast.Walk(r, f.Body)
	case *ast.SelectorExpr:
		id, _ := f.X.(*ast.Ident)
		switch {
		case id != nil && r.imports[id.Name] != "":
			kit = r.imports[id.Name]
		case id != nil && (r.outside[id.Name] != "" || r.foreign[id.Name]):
			args.handed = true
		default:
			args.handed, kit = true, "."
			r.u.text.sends = r.u.text.sends || slices.Contains(sendingMethods, f.Sel.Name)
		}
		if !r.setup {
			r.kitCalls(kit, f.Sel.Name, x.Args)
		}
		for _, arg := range x.Args {
			switch {
			case id != nil && slices.Contains([]string{"os", "path", "path/filepath", "io/fs"}, r.outside[id.Name]):
				text, _ := constant(arg)
				r.ix.want.path(&r.u.text, text)
			case strings.HasPrefix(f.Sel.Name, "CopyIn"):
				// pq.CopyIn("table", "column"): a relation by its name.
				r.relation(arg)
			}
		}
		r.name(f, true)
	case *ast.Ident:
		for _, dir := range r.dots {
			r.kitCalls(dir, f.Name, x.Args)
		}
		r.name(f, true)
	default:
		ast.Walk(r, fun)
	}
	for _, arg := range x.Args {
		if r.ix.kit[kit] != nil && kit != "." && r.tree(arg) {
			// The files of a database that a test hands to the code that sets
			// it up: that code reads them, for every test alike.
			continue
		}
		ast.Walk(&args, arg)
	}
}

// kitCalls notes a call of a function of the code that sets a database up, for
// each that it can be of.
func (r *unitReader) kitCalls(dir, name string, args []ast.Expr) {
	for _, k := range r.ix.kit[dir][name] {
		if dir == "." && len(args) != len(k.params) && !(k.rest && len(args) >= len(k.params)-1) {
			continue
		}
		call, file := kitCall{dir: dir, key: k.key}, strings.SplitN(k.key, "#", 2)[0]
		for i, arg := range args {
			typ := k.params[min(i, len(k.params)-1)]
			call.open = call.open || !written(arg) && r.ix.carries(path.Dir(file), typ, false, map[string]bool{})
			call.steers = call.steers || r.ix.carries(path.Dir(file), typ, true, map[string]bool{})
		}
		r.u.calls = append(r.u.calls, call)
	}
}

// tree reports whether the expression names, or calls, a declaration of a
// package that holds the embedded files of a database.
func (r *unitReader) tree(e ast.Expr) bool {
	if call, ok := e.(*ast.CallExpr); ok && len(call.Args) == 0 {
		e = call.Fun
	}
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && r.ix.trees[r.imports[id.Name]]
}

// puts reads the text that a call of strings.Replace, ReplaceAll or NewReplacer
// makes, with a hole for what is no constant (joined).
func (r *unitReader) puts(x *ast.CallExpr) {
	sel, ok := x.Fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	text := func(e ast.Expr) string {
		if t, ok := constant(e); ok {
			return t
		}
		return string(hole)
	}
	switch {
	case strings.HasPrefix(sel.Sel.Name, "Replace") && len(x.Args) >= 3:
		in, old := text(x.Args[0]), text(x.Args[1])
		if in == string(hole) {
			r.swaps(old, text(x.Args[2]))
		} else {
			r.ix.want.text(&r.u.text, strings.ReplaceAll(in, old, string(hole)))
		}
	case sel.Sel.Name == "NewReplacer":
		for i := 0; i+1 < len(x.Args); i += 2 {
			r.swaps(text(x.Args[i]), text(x.Args[i+1]))
		}
	}
}

// swaps notes that the unit puts something else in the place of a word of a
// text that is not known here. A word in capitals, or one that says it is a
// table's, may be one that stands for a name ("SELECT 1 FROM TABLE_NAME").
func (r *unitReader) swaps(word, by string) {
	letters := strings.Trim(word, "_0123456789")
	if by == string(hole) && len(letters) > 1 && (strings.Trim(word, "ABCDEFGHIJKLMNOPQRSTUVWXYZ_0123456789") == "" || strings.Contains(strings.ToLower(word), "table")) {
		r.u.text.open = first(r.u.text.open, "what it puts in the place of "+word)
	}
}

// joined returns the text an addition of strings makes, a hole for every
// part that is no constant.
func joined(e *ast.BinaryExpr, parts map[ast.Node]bool) string {
	var b strings.Builder
	var walk func(e ast.Expr)
	walk = func(e ast.Expr) {
		parts[e] = true
		switch x := e.(type) {
		case *ast.BinaryExpr:
			walk(x.X)
			walk(x.Y)
		case *ast.BasicLit:
			t, _ := constant(x)
			b.WriteString(verbs(t))
		default:
			b.WriteByte(hole)
		}
	}
	walk(e)
	return b.String()
}

// verbs returns a format with a hole for each of its verbs.
func verbs(t string) string {
	var b strings.Builder
	for i := 0; i < len(t); i++ {
		if t[i] != '%' {
			b.WriteByte(t[i])
			continue
		}
		j := i + 1
		for j < len(t) && strings.IndexByte("+-# 0123456789.[]*", t[j]) >= 0 {
			j++
		}
		b.WriteByte(hole)
		i = j
	}
	return b.String()
}

// link reads every package the test binary of the package in dir links.
func (ix *codeIndex) link(dir string) map[string]bool {
	if linked, ok := ix.linked[dir]; ok {
		return linked
	}
	linked := map[string]bool{dir: true}
	queue := []string{dir}
	add := func(p *codePkg) {
		for d := range p.imports {
			if !linked[d] {
				linked[d] = true
				queue = append(queue, d)
			}
		}
	}
	add(ix.testPkg(dir))
	for i := 0; i < len(queue); i++ {
		add(ix.pkg(queue[i]))
	}
	ix.linked[dir] = linked
	return linked
}

// resolve turns the names of every unit read into the units they stand for,
// has each variable that start code can have left something in come to that
// start code, and turns all of it round.
func (ix *codeIndex) resolve() {
	for _, u := range ix.units {
		for _, m := range u.mentions {
			switch {
			case m.dir == ".":
				u.next = append(u.next, ix.queries[m.name]...)
			case ix.pkgs[m.dir] != nil:
				u.comes(ix.pkgs[m.dir].decls[m.name], m)
				if u.dir == m.dir {
					// The external test package sees what the package's own
					// test files declare.
					u.comes(ix.tests[m.dir].decls[m.name], m)
				}
			}
		}
	}
	for _, u := range ix.units {
		if u.setup {
			continue
		}
		var calls []kitCall
		for _, call := range u.calls {
			if !ix.holdsKit(u.pkg) {
				continue
			}
			calls, u.names = append(calls, call), true
			if call.open && ix.kitDoes(call.key).open {
				u.text.open = first(u.text.open, "a name it hands to "+show(call.key))
			}
		}
		for _, m := range u.mentions {
			if of := ix.kit[m.dir]; of != nil && m.dir != "." {
				u.names = true
				for _, k := range of[m.name] {
					// It may be handed on, and called elsewhere.
					calls = append(calls, kitCall{dir: m.dir, key: k.key})
				}
			}
		}
		u.calls = calls
	}
	for _, starts := range ix.startUnits() {
		for _, u := range starts {
			start := ix.startOf(u)
			for _, v := range start.keeps {
				v.next = append(v.next, u)
			}
		}
	}
	clear(ix.kept)
	ix.named = make([][]*codeUnit, len(ix.units))
	for _, u := range ix.units {
		slices.SortFunc(u.next, func(a, b *codeUnit) int { return a.id - b.id })
		u.next = slices.Compact(u.next)
		for _, v := range u.next {
			ix.named[v.id] = append(ix.named[v.id], u)
		}
	}
}

// unreadIn says why the code that the test binary of the package in dir
// links cannot be read; "" where it can.
func (ix *codeIndex) unreadIn(dir string) string {
	why := ix.testPkg(dir).unread
	for _, d := range sortedKeys(ix.link(dir)) {
		why = first(why, ix.pkg(d).unread)
	}
	return why
}

// roots returns what every run of the test runs: the test, TestMain, and of
// the start code that its binary links what counts as run (codeStart); ok is
// false where no test file declares the test.
func (ix *codeIndex) roots(dir, test string) (roots []*codeUnit, ok bool) {
	p := ix.testPkg(dir)
	return slices.Concat(p.decls[test], p.decls["TestMain"], ix.started(dir)), len(p.decls[test]) > 0
}

// started returns what counts as run of the start code that the test binary
// of the package in dir links.
func (ix *codeIndex) started(dir string) []*codeUnit {
	if roots, ok := ix.startRoots[dir]; ok {
		return roots
	}
	var roots []*codeUnit
	add := func(p *codePkg) {
		for _, u := range p.starts {
			roots = append(roots, ix.startOf(u).roots...)
		}
	}
	add(ix.testPkg(dir))
	for _, d := range sortedKeys(ix.link(dir)) {
		add(ix.pkg(d))
	}
	ix.startRoots[dir] = roots
	return roots
}

// reached returns, by the units' ids, one of the units given that each unit
// can come to in the test binary of the package in dir; nil for none. The
// code that sets every test's database up alike comes to nothing by the
// functions that apply a database's files, and with walled to nothing at
// all.
func (ix *codeIndex) reached(dir string, targets map[*codeUnit]string, walled bool) []*codeUnit {
	to := make([]*codeUnit, len(ix.units))
	if len(targets) == 0 {
		return to
	}
	linked := ix.link(dir)
	var queue []*codeUnit
	add := func(u, target *codeUnit) {
		if to[u.id] == nil && linked[u.dir] && (!u.test || u.dir == dir) {
			to[u.id] = target
			queue = append(queue, u)
		}
	}
	for _, u := range ix.units {
		if targets[u] != "" {
			add(u, u)
		}
	}
	for i := 0; i < len(queue); i++ {
		u := queue[i]
		if walled && u.setup {
			continue
		}
		applies := ix.applies[u.file+"#"+u.name]
		for _, by := range ix.named[u.id] {
			if !applies || !by.setup {
				add(by, to[u.id])
			}
		}
	}
	return to
}

// startUnits returns the start code of every package read, by directory.
func (ix *codeIndex) startUnits() map[string][]*codeUnit {
	out := map[string][]*codeUnit{}
	for dir, p := range ix.pkgs {
		out[dir] = append(out[dir], p.starts...)
	}
	for dir, p := range ix.tests {
		out[dir] = append(out[dir], p.starts...)
	}
	return out
}

// codeStart is what a unit of start code does when it runs: the variables it
// may leave something in, and the units that count as run by every test of a
// binary that links it: all it names where it opens a database, and
// otherwise what it hands to code outside the workspace.
type codeStart struct {
	keeps, roots []*codeUnit
}

// startOf follows the calls of a unit of start code: of a function by its
// name, of a method by its name in the types that what it follows names.
func (ix *codeIndex) startOf(u *codeUnit) *codeStart {
	if s, ok := ix.begun[u]; ok {
		return s
	}
	s := &codeStart{}
	ix.begun[u] = s
	ran, met, kept := map[*codeUnit]bool{}, map[*codeUnit]bool{}, map[*codeUnit]bool{}
	called := map[string]bool{}
	var queue []*codeUnit
	run := func(v *codeUnit) {
		if !ran[v] {
			ran[v] = true
			queue = append(queue, v)
		}
	}
	// meet has the methods of a type run that something here calls by name.
	meet := func(t *codeUnit) {
		if met[t] {
			return
		}
		met[t] = true
		for _, m := range t.next {
			if _, name, _ := strings.Cut(m.name, "."); called[name] {
				run(m)
			}
		}
	}
	run(u)
	opens := false
	for i := 0; i < len(queue); i++ {
		v := queue[i]
		opens = opens || v.text.opens
		for _, w := range v.runs {
			run(w)
		}
		for _, m := range v.mentions {
			if m.called && !called[m.name] {
				called[m.name] = true
				for t := range maps.Clone(met) {
					delete(met, t)
					meet(t)
				}
			}
		}
		for _, w := range v.next {
			switch w.kind {
			case unitType:
				meet(w)
			case unitVar:
				kept[w] = true
				for _, t := range w.next {
					meet(t)
				}
			}
		}
		s.roots = append(s.roots, v.hands...)
	}
	for v := range kept {
		s.keeps = append(s.keeps, v)
	}
	if opens {
		s.roots = append(s.roots, u)
	}
	return s
}
