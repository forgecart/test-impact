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
	// that is not as it was when the map was recorded. changed is set for one that
	// the change itself made or changed, or that names or embeds a file of it
	// (codeIndex.before).
	setup, test, came, changed bool
	// applies is set for a function that reads or applies the embedded files of a
	// database (codeIndex.applies).
	applies bool
	// mentions are the names it names, until they are resolved; next is what
	// they stand for, runs those of them it calls itself and hands those it
	// hands to code outside the workspace.
	mentions          []mention
	next, runs, hands []*codeUnit
	// embedded are the patterns of a variable that embeds files, from its package.
	embedded []string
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
	// methods are those of each type, by the type's name, and aliases the types
	// of the package that its other names stand for, by those.
	methods map[string][]*codeUnit
	aliases map[string]string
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
	clauses map[string][]string
	kept    map[string][]byte
	units   []*codeUnit
	// opening are the units with a text by which they may open a file.
	opening []*codeUnit
	// each, where it is set, is told of every declaration as it is read.
	each func(f *codeFile, u *codeUnit, node ast.Node)
	// queries are the typed queries by name, outs the query files of each
	// package sqlc generates, by its directory.
	queries map[string][]*codeUnit
	outs    map[string][]string
	// applies are the functions that read or apply the embedded files of a
	// database (FilesMap), by key, and trees the directories of their
	// packages.
	applies, trees map[string]bool
	// kit are the functions of the code that sets a database up, by
	// directory and name, the methods under ".", kitUnits its declarations by
	// key, and does what each function of it does (kitDoes). landed are the
	// files that differ from the map's commit.
	kit      map[string]map[string][]kitFunc
	kitUnits map[string][]*codeUnit
	does     map[string]*kitWork
	landed   map[string]bool
	// asked are the names of the methods that an interface of any other code
	// asks for: by one of these a package can call the code that sets a database
	// up without knowing it. fields are the names of the fields of the structs:
	// what is selected by one of these and not called is taken for the field.
	asked, fields map[string]bool
	// generated returns a file of a package that the tree does not hold
	// (selection.generated).
	generated func(dir string) string
	// before are the files of the change as they were before it, but for those of a
	// database, and changedData the names of those of them that hold no Go code and
	// lie with a package (owner).
	before      map[string][]byte
	changedData []string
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
// where an exported declaration gives the type out, and a variable that holds
// one. params are what its parameters can tell it; where rest is set the last
// takes every argument from there on. generic is set where it has type parameters.
type kitFunc struct {
	key           string
	params        []told
	rest, generic bool
}

// told is what a value can tell the function that it is handed to of the table
// that is meant. names is set where the value may name one: a text, or a value of
// a type with methods or of another package. typed is set where only its type may,
// for who looks at that (any), and picks where the value may choose one, as a
// number does too.
type told struct{ names, typed, picks bool }

func (t told) plus(u told) told {
	return told{t.names || u.names, t.typed || u.typed, t.picks || u.picks}
}

// kitCall is a call of one: of the package in dir, or by the name of a method
// alone, where dir is ".". told is what the arguments can tell it, of those that
// stand written out in the call only which table they choose, and texts are the
// constants of these. value is set where the function is named and not called
// there: it may be handed on, and get any.
type kitCall struct {
	dir, key string
	told     told
	texts    []string
	value    bool
}

// kitWork is what a function of the code that sets a database up does with one,
// itself or by one of that code that it calls: whether it may send a statement;
// whether one is not all there or not read, so that what it is handed may name the
// table; whether it looks at the types of values; and whether it is not as it was
// when the map was recorded. alone are the names that it holds as a text of their
// own.
type kitWork struct {
	sends, open, looks, came bool
	alone                    map[string]bool
}

// kitReader reads the functions of the code that sets a database up. types are
// the types that it declares, by directory and name, and from the packages that
// its files import, by file and name.
type kitReader struct {
	ix    *codeIndex
	types map[string]kitType
	from  map[string]string
}

// kitType is a type as the file that declares it writes it.
type kitType struct {
	file string
	expr ast.Expr
}

// readKit reads the functions of the code that sets a database up.
func (ix *codeIndex) readKit() {
	r := &kitReader{ix: ix, types: map[string]kitType{}, from: map[string]string{}}
	// given are the types that an exported declaration gives out.
	given := map[string]bool{}
	gives := func(file string, n ast.Node) {
		ast.Inspect(n, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				given[path.Dir(file)+"#"+id.Name] = true
			}
			return true
		})
	}
	var files []string
	parsed := map[string]*ast.File{}
	for _, dir := range sortedKeys(mapKeys(ix.dirs)) {
		for _, file := range ix.dirs[dir] {
			if !ix.cfg.setupCode(file) {
				continue
			}
			ix.kit[dir] = map[string][]kitFunc{}
			// Another file than one of Go holds no declaration.
			f, _ := parser.ParseFile(token.NewFileSet(), "", ix.read(file, true), parser.SkipObjectResolution)
			files, parsed[file] = append(files, file), f
			for _, imp := range f.Imports {
				target, _ := strconv.Unquote(imp.Path.Value)
				for _, name := range ix.importNames(imp, target) {
					r.from[file+"#"+name] = target
				}
			}
			for _, decl := range f.Decls {
				switch d := decl.(type) {
				case *ast.FuncDecl:
					if typ, _, _ := strings.Cut(funcName(d), "."); ast.IsExported(typ) && d.Name.IsExported() && d.Type.Results != nil {
						gives(file, d.Type.Results)
					}
				case *ast.GenDecl:
					for _, spec := range d.Specs {
						switch spec := spec.(type) {
						case *ast.TypeSpec:
							r.types[dir+"#"+spec.Name.Name] = kitType{file, spec.Type}
							if spec.Name.IsExported() {
								gives(file, spec.Type)
							}
						case *ast.ValueSpec:
							if slices.ContainsFunc(spec.Names, (*ast.Ident).IsExported) {
								gives(file, spec)
							}
						}
					}
				}
			}
		}
	}
	for _, file := range files {
		for _, decl := range parsed[file].Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				typ, _, _ := strings.Cut(funcName(d), ".")
				if d.Name.IsExported() && (ast.IsExported(typ) || given[path.Dir(file)+"#"+typ]) {
					r.takes(file, funcName(d), d.Name.Name, d.Recv != nil, d.Type)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if spec, ok := spec.(*ast.ValueSpec); ok {
						for i, value := range spec.Values {
							if fn, ok := value.(*ast.FuncLit); ok {
								r.takes(file, spec.Names[0].Name, spec.Names[i].Name, false, fn.Type)
							}
						}
					}
				}
			}
		}
	}
}

// takes notes a function of a file by the name of its unit and its own.
func (r *kitReader) takes(file, unit, name string, method bool, typ *ast.FuncType) {
	k, dir := kitFunc{key: file + "#" + unit, generic: typ.TypeParams != nil}, path.Dir(file)
	for _, field := range typ.Params.List {
		typ := field.Type
		if t, ok := typ.(*ast.Ellipsis); ok {
			typ, k.rest = t.Elt, true
		}
		for range max(1, len(field.Names)) {
			k.params = append(k.params, r.tells(file, typ, map[string]bool{}))
		}
	}
	if method {
		dir = "."
	}
	if r.ix.kit[dir] == nil {
		r.ix.kit[dir] = map[string][]kitFunc{}
	}
	r.ix.kit[dir][name] = append(r.ix.kit[dir][name], k)
}

// tells returns what a value of a type that a file of that code writes can tell
// it: a type of its own by its parts. A function and most of what comes from outside
// the workspace tell nothing.
func (r *kitReader) tells(file string, typ ast.Expr, seen map[string]bool) told {
	var all told
	parts := func(file string, types ...ast.Expr) told {
		for _, typ := range types {
			all = all.plus(r.tells(file, typ, seen))
		}
		return all
	}
	switch t := typ.(type) {
	case *ast.Ident:
		at := path.Dir(file) + "#" + t.Name
		if of, ok := r.types[at]; ok {
			if !seen[at] {
				seen[at] = true
				parts(of.file, of.expr)
			}
			return all
		}
		// A text, or a parameter of the function's that stands for a type, where it is
		// neither any nor a number.
		return told{names: t.Name != "any" && !numbers[t.Name], typed: t.Name == "any", picks: true}
	case *ast.InterfaceType:
		return told{names: len(t.Methods.List) > 0, typed: true, picks: true}
	case *ast.SelectorExpr:
		if id, ok := t.X.(*ast.Ident); ok && quiet(r.from[file+"#"+id.Name], t.Sel.Name) {
			return told{}
		}
	case *ast.StructType:
		for _, field := range t.Fields.List {
			parts(file, field.Type)
		}
		return all
	case *ast.StarExpr:
		return parts(file, t.X)
	case *ast.ArrayType:
		return parts(file, t.Elt)
	case *ast.MapType:
		return parts(file, t.Key, t.Value)
	case *ast.FuncType, *ast.ChanType:
		return told{}
	}
	return told{names: true, typed: true, picks: true}
}

// numbers are the types of Go whose values hold no text.
var numbers = map[string]bool{
	"bool": true, "error": true, "int": true, "int8": true, "int16": true, "int32": true, "int64": true, "uint": true, "uint8": true, "uint16": true, "uint32": true,
	"uint64": true, "uintptr": true, "float32": true, "float64": true, "complex64": true, "complex128": true,
}

// quiet reports whether a value of a type from outside the workspace names no
// table: what a test and its database's library are handed everywhere.
func quiet(from, name string) bool {
	return slices.Contains([]string{"testing", "context", "time", "sync", "log", "log/slog"}, from) || databaseLibrary(from) && name != "Identifier"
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
			does.open = does.open || u.text.unmade() != "" || u.text.blind != ""
			does.looks = does.looks || u.text.looks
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
		clauses: map[string][]string{}, kept: map[string][]byte{}, queries: map[string][]*codeUnit{}, outs: map[string][]string{}, applies: map[string]bool{}, trees: map[string]bool{},
		kit: map[string]map[string][]kitFunc{}, kitUnits: map[string][]*codeUnit{}, does: map[string]*kitWork{}, landed: map[string]bool{}, asked: map[string]bool{}, fields: map[string]bool{}, before: map[string][]byte{},
		linked: map[string]map[string]bool{}, begun: map[*codeUnit]*codeStart{}, startRoots: map[string][]*codeUnit{},
	}
	for _, file := range files {
		ix.dirs[path.Dir(file)] = append(ix.dirs[path.Dir(file)], file)
	}
	ix.readKit()
	return ix
}

func (ix *codeIndex) newPkg(dir string) *codePkg {
	return &codePkg{dir: dir, decls: map[string][]*codeUnit{}, methods: map[string][]*codeUnit{}, aliases: map[string]string{}, imports: map[string]bool{}}
}

func (ix *codeIndex) add(p *codePkg, u *codeUnit) *codeUnit {
	u.id, u.dir, u.pkg = len(ix.units), p.dir, p
	ix.units, p.units = append(ix.units, u), append(p.units, u)
	return u
}

// owner returns the package that a file lies with: the nearest folder above it
// that holds Go files; "" for none.
func (ix *codeIndex) owner(file string) string {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if slices.ContainsFunc(ix.dirs[dir], func(file string) bool { return strings.HasSuffix(file, ".go") }) {
			return dir
		}
		if dir == "." {
			return ""
		}
	}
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

// clause returns the names of the package in dir: those that its Go files give
// it, else the last element of the directory. They are more than one where a file
// is none of the package, such as a generator (package main) that a build
// constraint leaves out: which one is the package's the constraints would say.
func (ix *codeIndex) clause(dir string) []string {
	if names, ok := ix.clauses[dir]; ok {
		return names
	}
	var names []string
	for _, file := range ix.dirs[dir] {
		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			continue
		}
		if parsed, err := parser.ParseFile(token.NewFileSet(), "", ix.read(file, true), parser.PackageClauseOnly); err == nil && !slices.Contains(names, parsed.Name.Name) {
			names = append(names, parsed.Name.Name)
		}
	}
	if len(names) == 0 {
		names = []string{path.Base(dir)}
	}
	ix.clauses[dir] = names
	return names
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
	known := ix.outs[dir] != nil || ix.cfg.GeneratedDir(dir) && ix.cfg.Generated.Proto.Root != ""
	found := known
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
	} else if file := ix.generated(dir); !known && file != "" {
		p.unread = first(p.unread, "the tree under test does not hold "+file+", which is generated")
	}
	ix.settle(p, p)
	for _, file := range ix.outs[dir] {
		queries, before := Queries(ix.src.New(file)), map[string]string{}
		was, changed := ix.before[file]
		if changed {
			before = Queries(was)
		}
		for _, name := range slices.Sorted(maps.Keys(queries)) {
			u := ix.add(p, &codeUnit{file: file, name: name, kind: unitQuery, changed: changed && before[name] != queries[name]})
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
	// The package's own code may hold a value of a type of its test files, by an
	// interface of its own, and call an unexported method of it.
	hidden := hiddenMethods(p)
	for _, u := range own.units {
		for _, m := range u.mentions {
			if m.dir == "." {
				u.comes(hidden[m.name], m)
			}
		}
	}
	return p
}

// hiddenMethods returns the unexported methods that the packages declare, by name.
func hiddenMethods(in ...*codePkg) map[string][]*codeUnit {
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
	return hidden
}

// settle resolves what the units of p name of their own package, whose
// declarations are those of in, and has each type come to its exported
// methods.
func (ix *codeIndex) settle(p *codePkg, in ...*codePkg) {
	hidden := hiddenMethods(in...)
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
	// Who holds a value of a type may call what is declared on another name of it.
	for alias, typ := range p.aliases {
		for _, q := range in {
			for _, t := range q.decls[typ] {
				t.next = append(t.next, p.decls[alias]...)
			}
		}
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

// anew reports whether a declaration, or a constant or a variable that it names,
// is not as it was when the map was recorded.
func (u *codeUnit) anew() bool {
	seen := map[*codeUnit]bool{u: true}
	for queue := []*codeUnit{u}; len(queue) > 0; queue = queue[1:] {
		if queue[0].came {
			return true
		}
		for _, v := range queue[0].next {
			if !seen[v] && (v.kind == unitConst || v.kind == unitVar) {
				seen[v] = true
				queue = append(queue, v)
			}
		}
	}
	return false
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
	if ix.landed[name] {
		f.was = declTexts(ix.src.Old(name))
	}
	if before, ok := ix.before[name]; ok {
		f.before = declTexts(before)
	}
	for _, imp := range file.Imports {
		target, _ := strconv.Unquote(imp.Path.Value)
		if target == "C" {
			p.unread = first(p.unread, name+" holds C code")
			continue
		}
		if target+"/" == ix.cfg.ModulePrefix {
			p.unread = first(p.unread, name+" imports the package at the root of the workspace, which is not read")
			continue
		}
		names := ix.importNames(imp, target)
		dir, inner := ix.cfg.PackageDir(target)
		if !inner {
			f.outside[names[0]] = target
			continue
		}
		p.imports[dir] = true
		switch names[0] {
		case ".":
			f.dots = append(f.dots, dir)
		case "_":
		default:
			for _, name := range names {
				f.imports[name] = dir
			}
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

// importNames returns the names by which a file calls the package that it imports
// from target: each that a Go file of its folder has, a program's too that a build
// constraint leaves out of the package.
func (ix *codeIndex) importNames(imp *ast.ImportSpec, target string) []string {
	if imp.Name != nil {
		return []string{imp.Name.Name}
	}
	if dir, inner := ix.cfg.PackageDir(target); inner {
		return ix.clause(dir)
	}
	name := path.Base(target)
	if majorVersion(name) {
		name = path.Base(path.Dir(target))
	}
	return []string{name}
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
	// was are the texts of the declarations that the file held when the map was
	// recorded, and before those that a file of the change held before it; nil where
	// it is as it was.
	was, before map[string]bool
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
			if spec.Assign.IsValid() {
				f.pkg.aliases[u.name] = typeName(spec.Type)
			}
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
	u.embedded = append(u.embedded, patterns...)
	for file := range f.ix.before {
		rel, below := strings.CutPrefix(file, f.pkg.dir+"/")
		u.changed = u.changed || below && slices.ContainsFunc(patterns, func(p string) bool { return patternTakes(p, rel) })
	}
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
	text := nodeText(f.src, node)
	u := f.ix.add(f.pkg, &codeUnit{
		file: f.name, name: name, kind: kind, setup: f.setup, test: strings.HasSuffix(f.name, "_test.go"),
		came: f.was != nil && !f.was[text], changed: f.before != nil && !f.before[text], applies: f.ix.applies[f.name+"#"+name],
	})
	if f.setup {
		f.ix.kitUnits[f.name+"#"+name] = append(f.ix.kitUnits[f.name+"#"+name], u)
	}
	r := &unitReader{codeFile: f, u: u, seen: map[mention]bool{}, parts: map[ast.Node]bool{}}
	r.local, r.foreign = f.locals(node)
	ast.Walk(r, node)
	if f.ix.each != nil {
		f.ix.each(f, u, node)
	}
	return u
}

// locals returns the names that a declaration gives something in itself, which
// may hide the package of the same name, and of those the parameters whose types
// come from outside the workspace, such as t *testing.T, where the name stands
// for nothing else in it.
func (f *codeFile) locals(node ast.Node) (local, foreign map[string]bool) {
	out, local := map[string]bool{}, map[string]bool{}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Field:
			// The receiver, a parameter or a result.
			for _, id := range x.Names {
				local[id.Name] = true
			}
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
					out[id.Name], local[id.Name] = false, true
				}
			}
		case *ast.ValueSpec:
			for _, id := range x.Names {
				out[id.Name], local[id.Name] = false, true
			}
		case *ast.RangeStmt:
			for _, e := range []ast.Expr{x.Key, x.Value} {
				if id, ok := e.(*ast.Ident); ok {
					out[id.Name], local[id.Name] = false, true
				}
			}
		}
		return true
	})
	return local, out
}

// unitReader walks a declaration.
type unitReader struct {
	*codeFile
	u    *codeUnit
	seen map[mention]bool
	// parts are the expressions read already as a part of a longer text.
	parts map[ast.Node]bool
	// local are the names that the declaration gives something in itself, and
	// foreign the parameters among them whose types are none of the workspace's.
	local, foreign map[string]bool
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

// from returns what a selected name can be of: the directory of a package of the
// workspace, "" for a package from outside, and "." for a value; for a name that
// the declaration gives something else too, a value besides the package.
func (r *unitReader) from(x *ast.SelectorExpr) []string {
	id, ok := x.X.(*ast.Ident)
	if !ok {
		return []string{"."}
	}
	dir, inner := r.imports[id.Name]
	outer := r.outside[id.Name] != ""
	switch {
	case !inner && !outer && r.foreign[id.Name]:
		return []string{""}
	case !inner && !outer:
		return []string{"."}
	case !r.local[id.Name] || r.foreign[id.Name]:
		return []string{dir}
	}
	return []string{dir, "."}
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
			dir, inner := r.imports[id.Name]
			from, outer := r.outside[id.Name]
			if inner {
				r.mention(dir, x.Sel.Name, called)
			} else if outer {
				r.ix.want.outside(&r.u.text, from, x.Sel.Name)
			}
			// One that the declaration gives something else too may be that.
			if (inner || outer) && !r.local[id.Name] {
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
		for _, dir := range r.dots {
			r.kitCalls(dir, x.Name, nil, nil)
		}
	case *ast.SelectorExpr:
		r.name(x, false)
		for _, dir := range r.from(x) {
			r.kitCalls(dir, x.Sel.Name, nil, nil)
		}
		return nil
	case *ast.TypeAssertExpr:
		r.u.text.looks = true
	case *ast.StructType:
		for _, field := range x.Fields.List {
			for _, id := range field.Names {
				r.ix.fields[id.Name] = true
			}
		}
	case *ast.InterfaceType:
		for _, method := range x.Methods.List {
			for _, id := range method.Names {
				r.ix.asked[id.Name] = r.ix.asked[id.Name] || !r.setup
			}
		}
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
			// "../" + name + ".sql": of a folder alone its own text says as much.
			if text := r.path(x); strings.HasSuffix(text, ".sql") || strings.Contains(newOpenPath(text).names, "/") {
				r.leads(text)
			}
		}
	case *ast.BasicLit:
		text, _ := constantText(x)
		if strings.Contains(text, "%") {
			r.ix.want.text(&r.u.text, verbs(text))
			r.u.text.looks = r.u.text.looks || strings.Contains(text, "%T")
		}
		if !r.parts[x] {
			r.ix.want.text(&r.u.text, text)
		}
		r.leads(text)
		r.u.changed = r.u.changed || slices.ContainsFunc(r.ix.changedData, func(name string) bool { return strings.Contains(text, name) })
	case *ast.CompositeLit:
		if len(x.Elts) > 1 {
			r.together(x.Elts)
		}
		// pgx.Identifier{"schema", "table"}: a relation by its names. In a list or
		// a map of them each may leave its type out.
		of := x.Type
		switch t := x.Type.(type) {
		case *ast.ArrayType:
			of = t.Elt
		case *ast.MapType:
			of = t.Value
		}
		if sel, ok := of.(*ast.SelectorExpr); ok && sel.Sel.Name == "Identifier" {
			for _, e := range x.Elts {
				if pair, ok := e.(*ast.KeyValueExpr); ok {
					e = pair.Value
				}
				switch inner, listed := e.(*ast.CompositeLit); {
				case of == x.Type:
					r.relation(e)
				case listed && inner.Type == nil:
					r.names(inner)
				}
			}
		}
	}
	return r
}

// leads reads a text as a path, and where it is a line of words each of those that
// can be one ("psql -f ../seeds/a.sql").
func (r *unitReader) leads(text string) {
	r.ix.want.opened(&r.u.text, text)
	if !strings.Contains(text, "/") {
		return
	}
	r.ix.want.path(&r.u.text, text)
	if words := strings.Fields(text); len(words) > 1 {
		for _, word := range words {
			if word = strings.Trim(word, "\"'`(),;:"); strings.Contains(word, "/") && !strings.Contains(word, "://") {
				r.ix.want.opened(&r.u.text, word)
				r.ix.want.path(&r.u.text, word)
			}
		}
	}
}

// together reads the parts that a call or a list holds side by side as one path, where
// two constants in a row can be folders of it: a function of the workspace may join them
// ("repo.Path("ops", "seeds", name+".sql")").
func (r *unitReader) together(parts []ast.Expr) {
	texts := make([]string, len(parts))
	for i, part := range parts {
		texts[i] = r.path(part)
	}
	text := strings.Join(texts, "/")
	if p := newOpenPath(text); !strings.Contains(p.names, "/") || strings.ContainsAny(p.names, " \t\n") {
		return
	}
	r.ix.want.opened(&r.u.text, text)
	r.ix.want.path(&r.u.text, text)
}

// names reads a list that is the name of one relation, part by part.
func (r *unitReader) names(list *ast.CompositeLit) {
	for _, e := range list.Elts {
		r.relation(e)
	}
}

// relation reads an expression that names a relation without a statement.
func (r *unitReader) relation(e ast.Expr) {
	if name, ok := constantText(e); ok {
		r.ix.want.text(&r.u.text, "from "+name)
	} else {
		r.u.text.open = first(r.u.text.open, "a name it hands on")
	}
}

// constantText returns the value of a string constant that stands written out.
func constantText(e ast.Expr) (string, bool) {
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
	if len(x.Args) > 1 {
		r.together(x.Args)
	}
	fun := ast.Unparen(x.Fun)
	var types []ast.Expr
	switch index := fun.(type) {
	case *ast.IndexExpr:
		fun, types = index.X, []ast.Expr{index.Index}
	case *ast.IndexListExpr:
		fun, types = index.X, index.Indices
	}
	for _, e := range types {
		ast.Walk(r, e)
	}
	args := *r
	kit := "."
	switch f := fun.(type) {
	case *ast.FuncLit:
		// Called where it stands: its body runs with the declaration.
		ast.Walk(r, f.Type)
		ast.Walk(r, f.Body)
	case *ast.SelectorExpr:
		id, _ := f.X.(*ast.Ident)
		// One that the declaration gives something else too may be that (name).
		of := r.from(f)
		kit = of[0]
		args.handed = slices.Contains(of, "") || slices.Contains(of, ".")
		r.u.text.sends = r.u.text.sends || slices.Contains(sendingMethods, f.Sel.Name)
		for _, dir := range of {
			r.kitCalls(dir, f.Sel.Name, x, types)
		}
		from := ""
		if id != nil {
			from = r.outside[id.Name]
		}
		for _, arg := range x.Args {
			switch {
			case slices.Contains([]string{"os", "path", "path/filepath", "io/fs"}, from):
				text, _ := constantText(arg)
				r.ix.want.path(&r.u.text, text)
			case strings.HasPrefix(f.Sel.Name, "CopyIn"):
				// pq.CopyIn("table", "column"): a relation by its name.
				r.relation(arg)
			case f.Sel.Name == "Identifier" && databaseLibrary(from):
				// pgx.Identifier(parts): the name is made elsewhere.
				r.relation(arg)
			}
		}
		if joinsPath(from, f.Sel.Name) {
			r.leads(r.path(x))
		}
		// conn.LoadType(ctx, name): a type of the database by its name.
		r.u.text.types = r.u.text.types || f.Sel.Name == "LoadType" || f.Sel.Name == "LoadTypes"
		if root := r.walked(from, f.Sel.Name, x.Args); root != nil {
			text := r.path(root)
			r.u.text.walks = r.u.text.walks || text != "." && newOpenPath(text).names == ""
		}
		if f.Sel.Name == "CopyFrom" && len(x.Args) == 4 {
			// conn.CopyFrom(ctx, []string{"table"}, columns, rows).
			if list, ok := x.Args[1].(*ast.CompositeLit); ok {
				if _, plain := list.Type.(*ast.ArrayType); plain {
					r.names(list)
				}
			}
		}
		r.name(f, true)
	case *ast.Ident:
		for _, dir := range r.dots {
			r.kitCalls(dir, f.Name, x, types)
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

// joinsPath reports whether the function of a package from outside joins a path of
// its parts.
func joinsPath(from, name string) bool {
	return name == "Join" && (from == "path" || from == "path/filepath")
}

// walked returns the folder that a call of a function from outside walks over, or
// makes a file system of that may be walked over: of filepath.WalkDir and Walk, and of
// os.DirFS; nil for another call.
func (r *unitReader) walked(from, name string, args []ast.Expr) ast.Expr {
	if len(args) > 0 && (from == "path/filepath" && strings.HasPrefix(name, "Walk") || from == "os" && name == "DirFS") {
		return args[0]
	}
	return nil
}

// path returns the path that an expression makes, with "*" for what is no constant.
func (r *unitReader) path(e ast.Expr) string {
	switch x := ast.Unparen(e).(type) {
	case *ast.BasicLit:
		text, _ := constantText(x)
		return text
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			return r.path(x.X) + r.path(x.Y)
		}
	case *ast.CallExpr:
		if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && joinsPath(r.outside[id.Name], sel.Sel.Name) {
				parts := make([]string, len(x.Args))
				for i, arg := range x.Args {
					parts[i] = r.path(arg)
				}
				return strings.Join(parts, "/")
			}
		}
	}
	return "*"
}

// kitCalls notes a call of a function of the code that sets a database up, for
// each that it can be of, but not one by that code itself. call is nil where the
// function is named and not called, and types are the type arguments of the call.
func (r *unitReader) kitCalls(dir, name string, call *ast.CallExpr, types []ast.Expr) {
	if r.setup {
		return
	}
	for _, k := range r.ix.kit[dir][name] {
		found := kitCall{dir: dir, key: k.key, value: call == nil}
		found.told.names = k.generic && call == nil || slices.ContainsFunc(types, func(e ast.Expr) bool { return !r.plain(e) })
		each := call == nil
		if !each && len(call.Args) == 1 && len(k.params) > 1 {
			// "f(g())" hands on all that g returns.
			_, each = call.Args[0].(*ast.CallExpr)
		}
		switch {
		case each:
			for _, t := range k.params {
				found.told = found.told.plus(t)
			}
		case len(call.Args) != len(k.params) && !(k.rest && len(call.Args) >= len(k.params)-1):
			continue
		default:
			for i, arg := range call.Args {
				t := k.params[min(i, len(k.params)-1)]
				if id, ok := arg.(*ast.Ident); ok && id.Name == "nil" || r.tree(arg) {
					// Nothing, or the files of a database, which that code reads
					// for every test alike.
					continue
				}
				if r.written(arg) {
					t = told{picks: t.picks}
					found.texts = append(found.texts, texts(arg)...)
				}
				found.told = found.told.plus(t)
			}
		}
		r.u.calls = append(r.u.calls, found)
	}
}

// texts returns the string constants in an expression.
func texts(e ast.Expr) []string {
	var found []string
	ast.Inspect(e, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			text, _ := constantText(lit)
			found = append(found, text)
		}
		return true
	})
	return found
}

// written reports whether an argument stands written out with all that it can
// name: a constant that is no path of a file, or a list, a map or a value of the
// code that sets a database up made of such parts.
func (r *unitReader) written(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.BasicLit:
		text, _ := constantText(x)
		return !strings.Contains(text, "/") && !slices.Contains(dataFiles, path.Ext(text))
	case *ast.Ident:
		return x.Name == "true" || x.Name == "false" || x.Name == "nil"
	case *ast.UnaryExpr:
		// A value by its address, a number below zero.
		return r.written(x.X)
	case *ast.CompositeLit:
		_, keys := x.Type.(*ast.MapType)
		return r.plain(x.Type) && !slices.ContainsFunc(x.Elts, func(e ast.Expr) bool {
			if pair, ok := e.(*ast.KeyValueExpr); ok {
				return keys && !r.written(pair.Key) || !r.written(pair.Value)
			}
			return !r.written(e)
		})
	}
	return false
}

// plain reports whether the type of a value that is written out names no table:
// one of Go, or of the code that sets a database up.
func (r *unitReader) plain(typ ast.Expr) bool {
	switch t := typ.(type) {
	case nil:
		return true
	case *ast.Ident:
		return t.Name == "string" || t.Name == "any" || numbers[t.Name]
	case *ast.SelectorExpr:
		return r.ix.kit[r.from(t)[0]] != nil
	case *ast.StarExpr:
		return r.plain(t.X)
	case *ast.ArrayType:
		return r.plain(t.Elt)
	case *ast.MapType:
		return r.plain(t.Key) && r.plain(t.Value)
	}
	return false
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

// puts reads the text that a call of strings.Replace, ReplaceAll, NewReplacer or
// Join makes, with a hole for what is no constant (joined).
func (r *unitReader) puts(x *ast.CallExpr) {
	sel, ok := x.Fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	text := func(e ast.Expr) string {
		if t, ok := constantText(e); ok {
			return t
		}
		return string(hole)
	}
	switch {
	case sel.Sel.Name == "Join" && len(x.Args) == 2:
		if list, ok := x.Args[0].(*ast.CompositeLit); ok {
			parts := make([]string, len(list.Elts))
			for i, e := range list.Elts {
				parts[i] = text(e)
			}
			by := text(x.Args[1])
			if by == string(hole) {
				by = " "
			}
			r.ix.want.text(&r.u.text, strings.Join(parts, by))
		}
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
			t, _ := constantText(x)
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
		// In their order, so that a plan made again reads the same: which of the units
		// that a test comes to a reason names hangs on the order they are read in.
		for _, d := range slices.Sorted(maps.Keys(p.imports)) {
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
		u.calls = slices.DeleteFunc(u.calls, func(call kitCall) bool {
			_, name := splitKey(call.key)
			name = name[strings.LastIndexByte(name, '.')+1:]
			return call.value && call.dir == "." && ix.fields[name] || !ix.holdsKit(u.pkg) && !ix.asked[name]
		})
		for _, call := range u.calls {
			if does := ix.kitDoes(call.key); does.open && (call.told.names || call.told.typed && does.looks) {
				u.text.open = first(u.text.open, "a name it hands to "+show(call.key))
			}
		}
		u.names = len(u.calls) > 0 || slices.ContainsFunc(u.mentions, func(m mention) bool { return m.dir != "." && ix.kit[m.dir] != nil })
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
		if len(u.text.paths) > 0 {
			ix.opening = append(ix.opening, u)
		}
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

// startsAnew returns a unit of start code of the code that sets a database up
// that the test binary of the package in dir links, that may send a statement,
// and that is not as it was when the map was recorded, itself or one that it
// calls: no record says what every test of the binary does by it. nil for none.
func (ix *codeIndex) startsAnew(dir string) *codeUnit {
	for _, d := range sortedKeys(ix.link(dir)) {
		for _, u := range ix.pkg(d).starts {
			if does := ix.kitDoes(u.file + "#" + u.name); does.sends && does.came {
				return u
			}
		}
	}
	return nil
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

// partOf reports whether the test binary of the package in dir, which links the
// packages given, holds the unit.
func (u *codeUnit) partOf(dir string, linked map[string]bool) bool {
	return linked[u.dir] && (!u.test || u.dir == dir)
}

// embeds reports whether a unit is a variable that embeds the file.
func (u *codeUnit) embeds(file string) bool {
	rel, below := strings.CutPrefix(file, u.dir+"/")
	return below && slices.ContainsFunc(u.embedded, func(p string) bool { return patternTakes(p, rel) })
}

// reached returns, by the units' ids, one of the units given that each unit
// can come to in the test binary of the package in dir; nil for none. The
// code that sets every test's database up alike comes to nothing by the
// functions that apply a database's files, and with walled none of the units
// given that is of that code counts. apart is set where that code comes to none of
// them at all.
func (ix *codeIndex) reached(dir string, targets map[*codeUnit]string, walled, apart bool) []*codeUnit {
	to := make([]*codeUnit, len(ix.units))
	if len(targets) == 0 {
		return to
	}
	linked := ix.link(dir)
	var queue []*codeUnit
	add := func(u, target *codeUnit) {
		if to[u.id] == nil && u.partOf(dir, linked) && !(apart && u.setup) {
			to[u.id] = target
			queue = append(queue, u)
		}
	}
	for _, u := range slices.SortedFunc(maps.Keys(targets), func(a, b *codeUnit) int { return a.id - b.id }) {
		if targets[u] != "" && !(walled && u.setup) {
			add(u, u)
		}
	}
	for i := 0; i < len(queue); i++ {
		u := queue[i]
		for _, by := range ix.named[u.id] {
			if !u.applies || !by.setup {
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
// otherwise what it hands to code outside the workspace. ran is the unit itself
// and what it calls.
type codeStart struct {
	keeps, roots, ran []*codeUnit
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
	s.ran = queue
	return s
}
