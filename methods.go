// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A type that gains an exported method. No code that was there calls the
// method, but what a program does can hang on which methods a type has: so a
// new method was a change of its type, and it picked every test that
// executed code which names the type, for a type used everywhere nearly all
// of them. What was there sees the method only in these ways:
//
//   - by an interface type that has a method of its name: a type assertion,
//     a type switch, errors.As, or a library that asks a value for a
//     Stringer or a Marshaler, may find that the type satisfies it now;
//   - by embedding: the method hides one that the type had from a type it
//     embeds, and a type that embeds it gains the method, or loses one of
//     that name that it had from another. An interface sees that as above,
//     and code that selects a member of the name on a value means another
//     by it now;
//   - by reflection, which finds a method by its name, or all of them, or
//     asks whether there is any; a template does the first with the names in
//     its text;
//   - by the compiler, which may refuse it.
//
// So the method stays a change of its type where an interface type has a
// method of its name, where a lookup by reflection names it, where the type
// may have had a member of its name from another and code selects one, and
// where it may decide whether the type, or one that embeds it, has a method
// at all (readGain). Everywhere else it is Gained, and picks the tests that
// may see it all the same, those that may list the methods of a type or
// render a template that names it, as any change of the type does
// (methodReaders), and the cheapest test that compiles it (gained).
//
// Who asks for a method by name is read in the tree under test for the
// packages of the workspace. The packages outside it, the standard library
// among them, and the code a generator writes at every build are in no tree
// the selection reads: the recording reads them, from the files the test
// binaries are built from, and the map holds what they ask for (Methods).
// Where the map does not, or where that code may be another now, the method
// is a change of its type.
//
// An interface, or a lookup, that the change itself brings does not count:
// the code it lies in, and the code that names it, changed with it, and are
// followed as every change is.

// Methods is what the code that a module's test binaries hold beside the Go
// files of the repository asks of the methods of a type: the packages
// outside the workspace, the standard library's among them, and the files
// git does not track, which a generator wrote.
type Methods struct {
	// Names are the methods it may ask a value for by name, sorted: those
	// of its interface types, those it looks up by reflection, and those the
	// texts of its templates name; and every name that code of it selects
	// which may know a type of the repository (MethodReader.Add).
	Names []string `json:"names"`
	// Listers are the import paths of its packages that may find the
	// methods of a type without naming one (readMethodAsks), sorted.
	Listers []string `json:"listers,omitempty"`
	// Shares are the names of the types that code of it which may know one
	// of the repository embeds in a struct or gives another name, sorted.
	Shares []string `json:"shares,omitempty"`
}

// MethodReader reads Methods, package by package.
type MethodReader struct{ names, listers, shares map[string]bool }

// Add reads the Go files of the package at an import path. knows says that
// they may know a type of the repository: a generator wrote them there, or
// the package depends on one of the repository's.
func (r *MethodReader) Add(importPath string, files [][]byte, knows bool) error {
	r.note(&Methods{})
	for _, src := range files {
		file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("a Go file of the package %s does not parse: %w", importPath, err)
		}
		asks := readMethodAsks(file)
		if knows {
			maps.Copy(asks.names, asks.selected)
			for _, by := range asks.sharers {
				for _, name := range by.types {
					r.shares[strings.TrimPrefix(name, ".")] = true
				}
			}
		}
		for name := range asks.names {
			if ast.IsExported(name) {
				r.names[name] = true
			}
		}
		for _, text := range asks.texts {
			r.AddText(text)
		}
		if len(asks.listers) > 0 && !noLister[importPath] {
			r.listers[importPath] = true
		}
	}
	return nil
}

// AddText reads a text that such a package holds or embeds, which may be one
// of a template. The messages of a library name thousands of names of its own
// after a dot: only a text with a template's action counts.
func (r *MethodReader) AddText(text string) {
	r.note(&Methods{})
	if strings.Contains(text, "{{") {
		namesAfterDots(text, r.names)
	}
}

// note adds what was read before.
func (r *MethodReader) note(m *Methods) {
	if r.names == nil {
		r.names, r.listers, r.shares = map[string]bool{}, map[string]bool{}, map[string]bool{}
	}
	for _, name := range m.Names {
		r.names[name] = true
	}
	for _, importPath := range m.Listers {
		r.listers[importPath] = true
	}
	for _, name := range m.Shares {
		r.shares[name] = true
	}
}

// Methods returns what was read.
func (r *MethodReader) Methods() *Methods {
	return &Methods{Names: slices.Sorted(maps.Keys(r.names)), Listers: slices.Sorted(maps.Keys(r.listers)), Shares: slices.Sorted(maps.Keys(r.shares))}
}

// noLister are the packages that hold what finds a type's methods and list
// none of a type of the workspace of their own accord: reflect and what it
// stands on, which do it for the code that calls them, where that code is what
// is judged; the templates, for the names in their texts; and a printer of
// protobuf descriptors, whose services have methods too.
var noLister = map[string]bool{
	"reflect": true, "internal/reflectlite": true, "internal/abi": true, templatePackage: true,
	"google.golang.org/protobuf/internal/descfmt": true,
}

// templatePackage is the package that renders every template of the
// standard library, those of html/template too, which stands on it.
const templatePackage = "text/template"

// MethodsAfter returns what Methods are at the commit of a landing of which
// nothing was recorded, so that nobody read the code outside the repository
// again: those of the map before, with every name in a source of generated
// code that the landing changed, before and after. They are nil, not known,
// where it changed what else decides which code is generated, or where a Go
// file it changed imports a package that the map does not know.
func (m *Map) MethodsAfter(cfg *Config, changes []Change, src Source) *Methods {
	if m.Methods == nil {
		return nil
	}
	var r MethodReader
	r.note(m.Methods)
	for _, c := range changes {
		switch source, named := cfg.CodeSource(c.Path); {
		case source && !named:
			return nil
		case source:
			maps.Copy(r.names, words(src.Old(c.Path)))
			maps.Copy(r.names, words(src.New(c.Path)))
		}
		if _, linked := m.Packages[path.Dir(c.Path)]; !linked || !strings.HasSuffix(c.Path, ".go") {
			continue
		}
		if updated := src.New(c.Path); updated != nil {
			if unknown, ok := m.unknownImports(cfg, updated); !ok || len(unknown) > 0 {
				return nil
			}
		}
	}
	return r.Methods()
}

// unknownImports returns the packages that a Go file imports and no binary
// of the recording links; ok is false where the file does not parse.
func (m *Map) unknownImports(cfg *Config, src []byte) (unknown []string, ok bool) {
	specs, ok := importSpecs(src)
	for _, spec := range specs {
		dir, inside := cfg.PackageDir(spec.path)
		_, linked := m.Packages[dir]
		if inside && !linked || !inside && spec.path != "C" && !slices.Contains(m.Paths, spec.path) {
			unknown = append(unknown, spec.path)
		}
	}
	return unknown, ok
}

// asksFor reports whether that code may ask for a method by its name. The
// name of a method that a generator made of a name in its source may differ
// from it in the case of its letters and in its underscores. The interface
// type error, which any code may use, is declared in no file.
func (m *Methods) asksFor(name string) bool {
	return name == "Error" || slices.ContainsFunc(m.Names, func(asked string) bool { return folded(asked) == folded(name) })
}

// joinMethods returns what the code of several recordings of one commit
// asks for, nil where one of them does not say.
func joinMethods(shards []*Map) *Methods {
	var r MethodReader
	for _, shard := range shards {
		if shard.Methods == nil {
			return nil
		}
		r.note(shard.Methods)
	}
	return r.Methods()
}

// folded is a name without its underscores and the case of its letters.
func folded(name string) string { return strings.ToLower(strings.ReplaceAll(name, "_", "")) }

// words returns the names a text holds: its longest runs of letters, digits
// and underscores.
func words(src []byte) map[string]bool {
	out := map[string]bool{}
	for _, word := range bytes.FieldsFunc(src, func(r rune) bool { return !nameRune(r) }) {
		out[string(word)] = true
	}
	return out
}

// nameRune reports whether a rune can stand in a name.
func nameRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// holdsWord reports whether a text holds a name, or a dot and a name, as a
// word of its own.
func holdsWord(src []byte, word string) bool {
	first, _ := utf8.DecodeRuneInString(word)
	for from := 0; ; from++ {
		at := bytes.Index(src[from:], []byte(word))
		if at < 0 {
			return false
		}
		from += at
		before, _ := utf8.DecodeLastRune(src[:from])
		after, _ := utf8.DecodeRune(src[from+len(word):])
		if !(nameRune(first) && nameRune(before)) && !nameRune(after) {
			return true
		}
	}
}

// namesAfterDots adds to names every exported name that stands right after
// a dot in a text, as a method's does in the text of a template.
func namesAfterDots(text string, names map[string]bool) {
	for _, part := range strings.Split(text, ".")[1:] {
		if end := strings.IndexFunc(part, func(r rune) bool { return !nameRune(r) }); end >= 0 {
			part = part[:end]
		}
		if ast.IsExported(part) {
			names[part] = true
		}
	}
}

// methodAsks is what a Go file asks of the methods of a type, and what it
// declares of types and their methods.
type methodAsks struct {
	// names are the methods it may ask a value for by name: those of its
	// interface types, and those it looks up by reflection by a name that is
	// written there. An interface that embeds another adds no name of its
	// own: the other is one of these in the file that declares it.
	names map[string]bool
	// texts are its string literals.
	texts []string
	// listers are its functions, as a recording names them, that may find
	// the methods of a type by reflection without naming one; "" is code
	// outside every function, which runs when a process starts.
	listers []string
	// selected are the names it selects on anything.
	selected map[string]bool
	// imports are the paths it imports, each with the name it gives it, "."
	// where one import of it does.
	imports map[string]string
	// types are the types it declares, by name; methods those it declares of
	// each type, by the type's name, and whether each is one of its pointer.
	types   map[string]ast.Expr
	methods map[string]map[string]bool
	// sharers are its types that have the methods of others, and bases the
	// types that it defines another by, named as those of a sharer are.
	sharers []sharer
	bases   []string
}

// sharer is a type that has the methods of others: a struct type that
// embeds them, or an alias, by which another struct may embed the type it
// names. No struct can embed an alias of a type's pointer.
type sharer struct {
	// name is that of the type declared so, "" for a struct type in place,
	// and dir the package that holds it.
	name, dir string
	// types are the names of the types it embeds, or of the one it is an
	// alias of, each with a dot before it where a package's name stands there.
	types []string
	// fields are the names of its other fields.
	fields []string
}

// readMethodAsks reads a Go file for what it asks of the methods of a type.
//
// What finds methods without naming one is reflect's NumMethod, without which
// no loop over Method ends, its Methods, its Method at a place written there,
// its MethodByName with a name made as the program runs, and its StructOf,
// which takes the methods of the types it embeds. They are found by their
// names, on a value of whatever type; Methods, by which others list their own
// things, only in a file that imports reflect, and not where something is
// selected of what it returns: reflect's returns a function. A NumMethod
// compared with 0 asks whether a type has a method at all, as code does before
// it asserts an interface: readGain sees to it that the answer stays.
func readMethodAsks(file *ast.File) methodAsks {
	asks := methodAsks{
		names: map[string]bool{}, selected: map[string]bool{}, imports: map[string]string{},
		types: map[string]ast.Expr{}, methods: map[string]map[string]bool{},
	}
	for _, spec := range file.Imports {
		if at, err := strconv.Unquote(spec.Path.Value); err == nil && asks.imports[at] != "." {
			asks.imports[at] = spec.Name.String()
		}
	}
	_, reflects := asks.imports["reflect"]
	for _, decl := range file.Decls {
		asks.declare(decl)
		lists := false
		// other are the selectors that the expression around them shows to be
		// none of reflect's, or to ask nothing of what a new method changes.
		other := map[*ast.SelectorExpr]bool{}
		// declared are the struct types that a type declaration names.
		declared := map[*ast.StructType]string{}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch e := n.(type) {
			case *ast.InterfaceType:
				for _, field := range e.Methods.List {
					for _, name := range field.Names {
						asks.names[name.Name] = true
					}
				}
			case *ast.BasicLit:
				if text, err := strconv.Unquote(e.Value); err == nil {
					asks.texts = append(asks.texts, text)
				}
			case *ast.BinaryExpr:
				for _, sides := range [][2]ast.Expr{{e.X, e.Y}, {e.Y, e.X}} {
					if zero, ok := sides[1].(*ast.BasicLit); ok && zero.Value == "0" {
						other[selectorOf(sides[0], "NumMethod")] = true
					}
				}
			case *ast.CallExpr:
				sel, ok := e.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "MethodByName":
					if arg := firstLiteral(e.Args, token.STRING); arg != nil {
						name, _ := strconv.Unquote(arg.Value)
						asks.names[name], other[sel] = true, true
					}
				case "Method":
					lists = lists || firstLiteral(e.Args, token.INT) != nil
				case "Methods":
					lists = lists || reflects && len(e.Args) == 0 && !other[sel]
				}
			case *ast.TypeSpec:
				of := ast.Unparen(e.Type)
				_, pointer := of.(*ast.StarExpr)
				if fields, ok := of.(*ast.StructType); ok {
					declared[fields] = e.Name.Name
				} else if name := embeddedName(of); name != "?" && !pointer {
					if e.Assign.IsValid() {
						asks.sharers = append(asks.sharers, sharer{name: e.Name.Name, types: []string{name}})
					} else {
						asks.bases = append(asks.bases, name)
					}
				}
			case *ast.StructType:
				by := sharer{name: declared[e]}
				for _, field := range e.Fields.List {
					if len(field.Names) == 0 {
						by.types = append(by.types, embeddedName(field.Type))
					}
					for _, name := range field.Names {
						by.fields = append(by.fields, name.Name)
					}
				}
				if len(by.types) > 0 {
					asks.sharers = append(asks.sharers, by)
				}
			case *ast.SelectorExpr:
				asks.selected[e.Sel.Name] = true
				other[selectorOf(e.X, "Methods")] = true
				switch e.Sel.Name {
				case "NumMethod", "MethodByName", "StructOf":
					lists = lists || !other[e]
				}
			}
			return true
		})
		if lists {
			name := ""
			if fn, ok := decl.(*ast.FuncDecl); ok {
				name = funcName(fn)
			}
			asks.listers = append(asks.listers, name)
		}
	}
	return asks
}

// declare notes the types and the method that a declaration declares.
func (a *methodAsks) declare(decl ast.Decl) {
	switch d := decl.(type) {
	case *ast.FuncDecl:
		if d.Recv == nil || len(d.Recv.List) == 0 {
			return
		}
		receiver := typeName(d.Recv.List[0].Type)
		if a.methods[receiver] == nil {
			a.methods[receiver] = map[string]bool{}
		}
		_, a.methods[receiver][d.Name.Name] = ast.Unparen(d.Recv.List[0].Type).(*ast.StarExpr)
	case *ast.GenDecl:
		for _, spec := range d.Specs {
			if t, ok := spec.(*ast.TypeSpec); ok {
				a.types[t.Name.Name] = t.Type
			}
		}
	}
}

// embeddedName is the name of a type as a struct embeds it or an alias names
// it, without its pointer and its type arguments, and with a dot in place of
// its package's name; "?" for a type that is written out (typeName).
func embeddedName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return embeddedName(t.X)
	case *ast.IndexExpr:
		return embeddedName(t.X)
	case *ast.IndexListExpr:
		return embeddedName(t.X)
	case *ast.SelectorExpr:
		return "." + t.Sel.Name
	}
	return typeName(expr)
}

// selectorOf returns the selector of a call x.name(...), nil for any other
// expression.
func selectorOf(e ast.Expr, name string) *ast.SelectorExpr {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return nil
	}
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
		return sel
	}
	return nil
}

// firstLiteral returns the first argument of a call where it is a literal
// of a kind, else nil.
func firstLiteral(args []ast.Expr, kind token.Token) *ast.BasicLit {
	if len(args) > 0 {
		if lit, ok := args[0].(*ast.BasicLit); ok && lit.Kind == kind {
			return lit
		}
	}
	return nil
}

// onlyGained reports whether a method, "Type.Method", that only the new
// version of a file has is an exported one that is no change of its type
// (gain); a nil resolver cannot tell, and says it is not. pointer tells a
// method of the type's pointer.
func (r *typeResolver) onlyGained(method string, pointer bool) bool {
	receiver, name, _ := strings.Cut(method, ".")
	return r != nil && ast.IsExported(name) && r.gain(receiver, name, pointer) == ""
}

// methodGain says why an exported method that a type of the package in dir
// gained is a change of the type; "" where it is none. pointer tells a
// method of the type's pointer.
func (s *selection) methodGain(dir, receiver, method string, pointer bool) string {
	key := fmt.Sprint(dir, " ", receiver, ".", method, " ", pointer)
	why, known := s.gains[key]
	if !known {
		why = s.readGain(dir, receiver, method, pointer)
		if s.gains == nil {
			s.gains = map[string]string{}
		}
		s.gains[key] = why
		if _, linked := s.in.Map.Packages[dir]; linked && why != "" && s.in.Map.Methods != nil {
			s.notes = append(s.notes, "the type "+receiver+" of "+dir+" gained the method "+method+", which is a change of the type: "+why)
		}
	}
	return why
}

// readGain is methodGain, read anew. It is none where nothing asks for a
// method of that name; where code that selects a member of that name, if
// there is any, means the one it meant, since neither the type nor one that
// embeds it can have had it from a third; and where code that asks whether a
// type has any exported method gets the answer it got, since the type, and
// each that embeds it, had one that the new one leaves it.
func (s *selection) readGain(dir, receiver, method string, pointer bool) string {
	switch asked := s.in.Map.Methods; {
	case asked == nil:
		return "the map does not say which methods the code outside the repository asks for"
	case asked.asksFor(method):
		return "code outside the repository may ask for a method of that name"
	case slices.Contains(asked.Shares, receiver):
		return "code outside the repository embeds a type of that name or gives it another"
	}
	if why := s.outsideMoved(method); why != "" {
		return why
	}
	files, why := s.standingFiles()
	if why != "" {
		return why
	}
	declared, plain, selected := false, true, false
	// had are the exported methods the type had, those of its pointer among
	// them, and ofValue those a value of the type has.
	var had, ofValue []string
	var sharers []sharer
	for _, f := range files {
		if !holdsWord(f.src, method) && !holdsWord(f.src, receiver) {
			continue
		}
		asks, ok := f.asks()
		if !ok {
			return f.path + " does not parse"
		}
		if asks.names[method] {
			return f.path + " asks for a method of that name, by an interface type or by reflection"
		}
		selected = selected || asks.selected[method]
		for _, by := range asks.sharers {
			if s.mayMean(f, by.types, dir, receiver) {
				by.dir = f.dir
				sharers = append(sharers, by)
			}
		}
		if f.dir != dir {
			continue
		}
		for name, ofPointer := range asks.methods[receiver] {
			if name == method {
				return f.path + " declared a method of that name already"
			}
			if ast.IsExported(name) && s.everywhere(f) {
				had = append(had, name)
				if !ofPointer {
					ofValue = append(ofValue, name)
				}
			}
		}
		// An external test package, or a program that the build leaves out,
		// may declare another type of the name.
		if of, ok := asks.types[receiver]; ok {
			declared, plain = declared || s.everywhere(f), plain && s.plainType(of, dir, method)
		}
	}
	// The new method of a pointer hides one that a value of the type had
	// from a type it embeds, and gives the value none.
	if !pointer || !plain {
		had = ofValue
	}
	switch {
	case !declared:
		return "no Go file that was there and that the package is built from declares the type"
	case len(had) == 0:
		return "the type had no exported method that a value of its kind has, and code may ask whether it has one"
	case selected && !plain:
		return "the type has members of others, and code that was there selects one of that name"
	}
	for _, by := range sharers {
		if why := s.emptied(by, had); why != "" {
			return why + ", and code may ask whether that has a method"
		}
	}
	return ""
}

// mayMean reports whether one of the types that a file writes so (sharer)
// may mean the type that the package in dir declares under a name.
func (s *selection) mayMean(f *standingFile, types []string, dir, name string) bool {
	asks, _ := f.asks()
	as, imported := asks.imports[s.in.Config.ImportPath(dir)]
	return slices.Contains(types, name) && (f.dir == dir || as == ".") || slices.Contains(types, "."+name) && imported
}

// emptied says why a type that embeds the one that gained a method may have
// had no exported method, or may have none now; "" where it had one of had,
// which the embedded type keeps, and has it still. It has, where it embeds
// no other type, which could have a member of the same name, and does not
// hide them all by its own. A type that embeds it in turn, or is defined by
// it, is not followed. Nor can code have selected the name of the new method
// on such a type, but where it embeds a second one.
func (s *selection) emptied(by sharer, had []string) string {
	if len(by.types) > 1 {
		return "a struct embeds it beside another type"
	}
	hidden := append(slices.Clone(by.fields), strings.TrimPrefix(by.types[0], "."))
	if by.name != "" {
		if slices.Contains(s.in.Map.Methods.Shares, by.name) {
			return "code outside the repository embeds a type of the name " + by.name + ", which embeds it"
		}
		files, _ := s.standingFiles()
		for _, f := range files {
			if !holdsWord(f.src, by.name) {
				continue
			}
			asks, ok := f.asks()
			if !ok {
				return f.path + " does not parse"
			}
			if s.mayMean(f, asks.bases, by.dir, by.name) || slices.ContainsFunc(asks.sharers, func(other sharer) bool { return s.mayMean(f, other.types, by.dir, by.name) }) {
				return f.path + " makes a type of " + by.name + ", which embeds it or is another name of it"
			}
			if f.dir == by.dir {
				hidden = slices.AppendSeq(hidden, maps.Keys(asks.methods[by.name]))
			}
		}
	}
	if !slices.ContainsFunc(had, func(name string) bool { return !slices.Contains(hidden, name) }) {
		return "a struct embeds it and hides every exported method it had"
	}
	return ""
}

// everywhere reports whether every binary that linked the package of a file
// when the change came held it: one of a test file is in that of its own
// package alone, and a build constraint may leave a file out of all.
func (s *selection) everywhere(f *standingFile) bool {
	return f.known && !strings.HasSuffix(f.path, "_test.go") && s.in.Config.builds(f.path, f.src, s.in.Config.Build.Tags)
}

// plainType reports whether a type declared so has no field, and can have no
// method, of a name but those it is declared with: it is a struct that embeds
// nothing and has no field of that name, or an array, a slice, a map, a
// channel, a function or a predeclared type, which have none. A type defined
// by another has the fields of that, and those may have methods; an alias
// is of another as well.
func (s *selection) plainType(of ast.Expr, dir, name string) bool {
	switch t := ast.Unparen(of).(type) {
	case *ast.StructType:
		for _, field := range t.Fields.List {
			if len(field.Names) == 0 || slices.ContainsFunc(field.Names, func(n *ast.Ident) bool { return n.Name == name }) {
				return false
			}
		}
		return true
	case *ast.ArrayType, *ast.MapType, *ast.ChanType, *ast.FuncType:
		return true
	case *ast.Ident:
		return basicKeys[t.Name] && !s.declaredIn(dir, false)(t.Name)
	}
	return false
}

// outsideMoved says why the code outside the repository, or the code a
// generator writes, may ask for a method that the map does not name; ""
// where it cannot. A landing since the map's commit may have changed a file
// that decides how every test runs (Config.FullRule), a module's versions
// and the generators among them, or have named the method in the source of
// generated code. That the change itself names it in such a source counts
// only where a name went from one: a type that satisfies an interface of the
// generated code now, and needs the new method for it, satisfied the
// interface before the method came to both, unless the interface lost
// another.
func (s *selection) outsideMoved(method string) string {
	cfg := s.in.Config
	landed := map[string]bool{}
	for _, c := range s.in.Since {
		landed[c.Path] = true
		if rule, full := cfg.FullRule(c.Path); full {
			return c.Path + " changed since the map's commit: " + rule.Why
		}
	}
	const names = ", from which code is generated, names it"
	in, went := "", false
	for _, c := range slices.Concat(s.in.Since, s.in.Changes) {
		switch source, named := cfg.CodeSource(c.Path); {
		case !source:
			continue
		case !named:
			return c.Path + " changed, which decides what code is generated"
		}
		texts, _ := s.found(c.Path)
		was, is := foldedWords(texts...), foldedWords(s.in.Source.New(c.Path))
		if landed[c.Path] && was[folded(method)] {
			return c.Path + names
		}
		if is[folded(method)] {
			in = c.Path
		}
		went = went || slices.ContainsFunc(slices.Collect(maps.Keys(was)), func(word string) bool { return !is[word] })
	}
	if in != "" && went {
		return in + names
	}
	return ""
}

// foldedWords are the words of texts, folded.
func foldedWords(texts ...[]byte) map[string]bool {
	out := map[string]bool{}
	for _, text := range texts {
		for word := range words(text) {
			out[folded(word)] = true
		}
	}
	return out
}

// CodeSource reports whether file decides what a generator writes, and
// whether it names what that writes: a .proto and an .sql file do, any other
// file that the config says code is generated from (GeneratedFrom), or a
// config of sqlc, may not.
func (c *Config) CodeSource(file string) (source, named bool) {
	if strings.HasSuffix(file, ".proto") || strings.HasSuffix(file, ".sql") {
		return true, true
	}
	_, fixed := c.sqlcConfig(file)
	return fixed || c.sqlcFile(file) || c.GeneratedFrom(file), false
}

// standingFile is a Go file of the workspace as code that was there before
// the change has it.
type standingFile struct {
	dir, path string
	src       []byte
	// known says that the change is known to have found the file so (found).
	known bool
	// read is what asks returns, once it has read it; broken says that the
	// file does not parse.
	read   *methodAsks
	broken bool
}

// asks returns what the file asks of the methods of a type; ok is false
// where it does not parse. The files that name a type are read once for all
// the methods that it gains.
func (f *standingFile) asks() (asks *methodAsks, ok bool) {
	if f.read == nil {
		f.read = &methodAsks{}
		file, err := parser.ParseFile(token.NewFileSet(), "", f.src, parser.SkipObjectResolution)
		if f.broken = err != nil; !f.broken {
			*f.read = readMethodAsks(file)
		}
	}
	return f.read, !f.broken
}

// standingFiles returns the Go files that a test binary of the module may
// hold, as they were before the change (found): those of the packages the
// map knows, and of the packages that a file which landed since the map's
// commit brought to them by an import; test files where the package holds
// tests of the module. why says why they cannot be told.
func (s *selection) standingFiles() (files []*standingFile, why string) {
	if s.standing == nil {
		files, why = s.readStanding()
		s.standing = &standing{files: files, why: why}
	}
	return s.standing.files, s.standing.why
}

// standing is what standingFiles returns.
type standing struct {
	files []*standingFile
	why   string
}

// readStanding is standingFiles, read anew.
func (s *selection) readStanding() (files []*standingFile, why string) {
	linked := map[string]bool{}
	for dir := range s.in.Map.Packages {
		linked[dir] = true
	}
	built := func(file string) bool {
		return strings.HasSuffix(file, ".go") && linked[path.Dir(file)] && (!strings.HasSuffix(file, "_test.go") || len(s.in.Tests[path.Dir(file)]) > 0)
	}
	var queue []string
	for _, c := range s.in.Since {
		queue = append(queue, c.Path)
	}
	for ; len(queue) > 0; queue = queue[1:] {
		if !built(queue[0]) {
			continue
		}
		texts, _ := s.found(queue[0])
		for _, src := range texts {
			unknown, ok := s.in.Map.unknownImports(s.in.Config, src)
			if !ok {
				return nil, queue[0] + " does not parse"
			}
			for _, importPath := range unknown {
				// One of the workspace is read in the tree, unless it holds
				// no file of it, as of generated code.
				var brought []string
				dir, inside := s.in.Config.PackageDir(importPath)
				if inside {
					brought = s.in.Source.GoFiles(dir)
				}
				if len(brought) == 0 {
					return nil, "the map does not know the package " + importPath + ", which " + queue[0] + " imports"
				}
				if !linked[dir] {
					linked[dir] = true
					queue = append(queue, brought...)
				}
			}
		}
	}
	paths := map[string]bool{}
	for dir := range linked {
		for _, file := range append(s.in.Source.GoFiles(dir), s.in.Source.TestFiles(dir)...) {
			paths[file] = true
		}
	}
	for _, c := range slices.Concat(s.in.Since, s.in.Changes) {
		paths[c.Path] = true
	}
	for _, file := range slices.Sorted(maps.Keys(paths)) {
		if !built(file) {
			continue
		}
		texts, known := s.found(file)
		for _, src := range texts {
			files = append(files, &standingFile{dir: path.Dir(file), path: file, src: src, known: known})
		}
	}
	return files, ""
}

// found returns a file as the change found it (before), none where it was
// not there. Where a landing since the map's commit touched it too and the
// source does not read the base, the text may be the one under test or the
// one at the map's commit, and known is false.
func (s *selection) found(file string) (texts [][]byte, known bool) {
	touched := func(list []Change) bool {
		return slices.ContainsFunc(list, func(c Change) bool { return c.Path == file })
	}
	changed, landed := touched(s.in.Changes), touched(s.in.Since)
	known = !changed || !landed || s.twice[file]
	switch {
	case !changed && !landed:
		texts = [][]byte{s.in.Source.New(file)}
	case known:
		texts = [][]byte{s.before(file)}
	default:
		texts = [][]byte{s.in.Source.New(file), s.in.Source.Old(file)}
	}
	return slices.DeleteFunc(texts, func(src []byte) bool { return src == nil }), known
}

// gained picks the tests that the exported methods, each "Type.Method",
// which types of the package in dir gained in the file origin and which are
// no change of the types (methodGain) may reach: those that may see one all
// the same (methodReaders), as a change of the types reaches them, and one
// that compiles the package with them. That is the cheapest test of the
// package; where it has none, the cheapest whose binary links it. A package
// of another module that has test files is compiled where that one is tested.
func (s *selection) gained(dir, pkg string, methods []string, origin string) bool {
	if len(methods) == 0 {
		return false
	}
	var types, names []string
	for _, method := range methods {
		receiver, name, _ := strings.Cut(method, ".")
		types, names = append(types, receiver), append(names, name)
		s.notes = append(s.notes, origin+" adds the method "+method+": no code that was there can ask for it by its name, so what names the type is picked for it only where a test may list the type's methods")
	}
	reached := false
	if readers := s.methodReaders(names); len(readers) > 0 {
		spread, notes := s.spread, s.notes
		s.spread, s.within = map[string]bool{}, readers
		reached = s.users(dir, pkg, types, nil, origin+" (a new method, for a test that may list the methods of a type or render a template that names it)")
		s.spread, s.within, s.notes = spread, nil, notes
	}
	at := s.cheapest(s.testsIn(dir))
	if at < 0 && (strings.HasPrefix(dir+"/", s.in.Map.Module+"/") || len(s.in.Source.TestFiles(dir)) == 0) {
		at = s.cheapest(s.ix.linkers[dir])
	}
	if at < 0 {
		return reached
	}
	return s.pick(at, "the cheapest test that compiles the package "+dir+", to which "+origin+" adds "+strings.Join(methods, ", "))
}

// testsIn returns the recorded tests of the package in dir.
func (s *selection) testsIn(dir string) []int {
	var tests []int
	for at, t := range s.in.Map.Tests {
		if t.Package == dir {
			tests = append(tests, at)
		}
	}
	return tests
}

// methodReaders returns the tests that may see a method of one of the given
// names that a type gains though nothing asks for one of that name: those
// that may list the methods of a type, by code of the workspace that they
// executed, that runs when their binary starts or that lies in their
// package's test files, or by a package outside it that their binary links;
// and those whose binary links the templates and may hold, or that opened, a
// text that names it after a dot.
func (s *selection) methodReaders(methods []string) map[int]bool {
	readers := map[int]bool{}
	// names reports whether a text names one of them after a dot.
	names := func(text []byte) bool {
		return slices.ContainsFunc(methods, func(method string) bool { return holdsWord(text, "."+method) })
	}
	add := func(tests []int) {
		for _, at := range tests {
			readers[at] = true
		}
	}
	renders := func(tests []int) []int {
		return slices.DeleteFunc(slices.Clone(tests), func(at int) bool {
			return !s.ix.linked[s.in.Map.Tests[at].Package][templatePackage]
		})
	}
	all := make([]int, len(s.in.Map.Tests))
	for at := range all {
		all[at] = at
	}
	// linking are the tests whose binary may link the package in dir: every
	// one for a package the map does not know.
	linking := func(dir string) []int {
		if _, known := s.in.Map.Packages[dir]; known {
			return s.ix.linkers[dir]
		}
		return all
	}
	for at, t := range s.in.Map.Tests {
		paths, known := s.ix.linked[t.Package]
		if !known || slices.ContainsFunc(s.in.Map.Methods.Listers, func(importPath string) bool { return paths[importPath] }) {
			readers[at] = true
		}
	}
	files, _ := s.standingFiles()
	for _, f := range files {
		if !slices.ContainsFunc(listingNames, func(name string) bool { return holdsWord(f.src, name) }) && !names(f.src) {
			continue
		}
		asks, ok := f.asks()
		if !ok {
			add(linking(f.dir))
			continue
		}
		test := strings.HasSuffix(f.path, "_test.go")
		for _, fn := range asks.listers {
			at, recorded := s.ix.place[FuncKey(f.path, fn)]
			own, isTest := s.place[f.dir+" "+fn]
			switch {
			case test && isTest:
				readers[own] = true
			case test:
				add(s.testsIn(f.dir))
			case !recorded || fn == "init":
				add(linking(f.dir))
			case s.ix.sometimes[at]:
				add(s.ix.testsOf(f.dir))
			default:
				add(s.ix.byFunc[at])
			}
		}
		if slices.ContainsFunc(asks.texts, func(text string) bool { return names([]byte(text)) }) {
			if test {
				add(renders(s.testsIn(f.dir)))
			} else {
				add(renders(linking(f.dir)))
			}
		}
	}
	// The files a package embeds and those a test opened, each read once.
	held := map[string]bool{}
	holds := func(file string) bool {
		named, read := held[file]
		if !read {
			texts, _ := s.found(file)
			named = !strings.HasSuffix(file, "/") && !strings.HasSuffix(file, ".go") && slices.ContainsFunc(texts, names)
			held[file] = named
		}
		return named
	}
	for dir, pkg := range s.in.Map.Packages {
		if slices.ContainsFunc(pkg.Embeds, holds) {
			add(renders(linking(dir)))
		}
	}
	for _, at := range renders(all) {
		if !readers[at] && slices.ContainsFunc(s.in.Map.Tests[at].Read, holds) {
			readers[at] = true
		}
	}
	for _, c := range s.in.Since {
		// A file that landed since the map's commit: which test reads it
		// now no record says.
		if holds(c.Path) {
			add(renders(all))
		}
	}
	return readers
}

// listingNames are the names by which a file finds the methods of a type
// without naming one (readMethodAsks).
var listingNames = []string{"NumMethod", "Method", "Methods", "MethodByName", "StructOf"}
