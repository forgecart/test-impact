// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// The objects of the database that the statements of a test's code name.
//
// The server's counts (dbuse.go) hold what a statement scanned or wrote. A
// statement can also hang on a table it never scans: the inner side of a
// join whose outer side is empty, a branch of a plan that is not run, a
// join the planner removes. A change to that table can still break the
// statement. So a test also counts as a user of every object named in the
// text its statements are built from: the string constants of the functions
// it executed, of the package-level constants and variables those functions
// name (in their own package or, as pkg.Name, in another of the workspace,
// and so on through what those name), and, since a test binary's own test
// files are not in its coverage, of the test function, of what every test of
// its package runs first, and of what these reach in the package's test files
// (testText).
//
// A string constant counts when it reads as SQL (it holds one of sqlWords)
// or is one name on its own (a table's name handed to a statement that is
// built). Every word of it that is the name of a table, a view, a sequence,
// a type or an index, and every word before an opening parenthesis that is
// the name of a function, is taken; quoting is not read, so a word inside a
// string constant of the statement counts too. This takes too much rather
// than too little.
//
// What a TRUNCATE names is kept apart (DBUse.Truncates), and so is what a
// DROP drops and an ALTER alters (DBUse.Alters): PostgreSQL refuses to drop an
// object to which another refers, and to alter some of it, and no count shows
// either statement. Both are read in the text that holds the word (altering): a
// name joined to it from another string constant ("DROP TABLE " + name) is one
// the code names, and no more is said of it.
//
// What it cannot see: a statement whose text is not a Go string constant
// reachable this way (read from a file the test did not open, sent by
// another process, built from a struct tag). The counts still hold what
// such a statement scanned or wrote. And where the kit hands over the
// statements the test sent (UseLine.Statements), what those name is added
// (statement): a test's names are those of its code and of its statements
// together, so a statement it sent can add a name and never take one away.

// sqlWords are the words one of which a string constant must hold to be
// read as SQL.
var sqlWords = map[string]bool{
	"select": true, "insert": true, "update": true, "delete": true, "truncate": true, "copy": true, "lock": true,
	"call": true, "with": true, "nextval": true, "merge": true, "alter": true, "create": true, "drop": true,
	"from": true, "join": true, "where": true, "into": true, "set": true, "values": true, "returning": true,
	"table": true, "references": true, "using": true,
}

// textUnit is the text of one function or package-level declaration: its
// string constants and the names it mentions.
type textUnit struct {
	file     *textFile
	literals []string
	// idents are the names it mentions by themselves, which may be those of
	// declarations of its package; pairs the pairs x.Name, whose Name may be
	// that of a declaration of the package the file imports as x.
	idents []string
	pairs  [][2]string
	// selected are the names it selects, those of the fields and the methods
	// of a value among them, and names all the names in its text, which only a
	// unit of a test file has. The unit of a type has its idents alone.
	selected, names []string
}

// textFile is one Go file, taken apart for its text.
type textFile struct {
	dir string
	// pkg is the name in its package clause.
	pkg string
	// imports are the directories of the workspace's packages the file
	// imports, by the name it knows them by; dots those it imports with a
	// dot.
	imports map[string]string
	dots    []string
	// funcs are its functions by name (funcName); decls its package-level
	// constants and variables.
	funcs, decls map[string]*textUnit
	// types are the types of a test file by name, and aliases the type that
	// each alias among them stands for, where a method may be declared on it
	// (carriesMethods). made are its variables whose initialisers call or
	// receive (inert).
	types   map[string]*textUnit
	aliases map[string]string
	made    []*textUnit
	// whole stands for a file that does not parse: all its text.
	whole *textUnit
}

// readText reads a Go file of the package in dir: its imports of the
// workspace's packages (those the config has a directory of), its units and
// what each names. structs says, for a test file, which names are struct types
// of the test files (structTypes); nil for any other file.
func (ix *textIndex) readText(dir string, parsed parsedFile, structs func(name string) bool) *textFile {
	f := &textFile{dir: dir, imports: map[string]string{}, funcs: map[string]*textUnit{}, decls: map[string]*textUnit{}, types: map[string]*textUnit{}, aliases: map[string]string{}}
	file := parsed.file
	if file == nil {
		f.whole = &textUnit{file: f, literals: []string{string(parsed.src)}}
		return f
	}
	f.pkg = file.Name.Name
	// known are the names that are certain. Any other import's is taken from
	// its path, and the package may have another.
	known := map[string]string{}
	for _, imp := range file.Imports {
		target, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		inner, inWorkspace := ix.config.PackageDir(target)
		switch {
		case !inWorkspace:
		case imp.Name == nil && inner == dir:
			// An external test package: its own name says the package's.
			known[strings.TrimSuffix(f.pkg, "_test")] = inner
		case imp.Name == nil:
			f.imports[path.Base(target)] = inner
		case imp.Name.Name == ".":
			f.dots = append(f.dots, inner)
		default:
			known[imp.Name.Name] = inner
		}
	}
	maps.Copy(f.imports, known)
	test := structs != nil
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			unit := f.unit(d, test)
			if old, ok := f.funcs[funcName(d)]; ok {
				// Two init functions of one file share the name.
				unit.literals = append(unit.literals, old.literals...)
				unit.idents = append(unit.idents, old.idents...)
				unit.pairs = append(unit.pairs, old.pairs...)
				unit.selected = append(unit.selected, old.selected...)
				unit.names = append(unit.names, old.names...)
			}
			f.funcs[funcName(d)] = unit
		case *ast.GenDecl:
			var value *textUnit
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					// A constant without a type and a value repeats those of
					// the one before.
					if value == nil || s.Type != nil || len(s.Values) > 0 {
						value = f.unit(s, test)
					}
					for _, name := range s.Names {
						f.decls[name.Name] = value
					}
					if test && d.Tok == token.VAR && !inert(s, nilConversions{isStruct: structs, bare: true}) {
						f.made = append(f.made, value)
					}
				case *ast.TypeSpec:
					if test {
						// It sends no statement and calls nothing: its string
						// constants are the tags of fields, and of its names
						// those of types lead on, not those of fields.
						unit := &textUnit{file: f, idents: f.unit(s, test).idents}
						f.types[s.Name.Name] = unit
						if s.Assign.IsValid() && carriesMethods(s) {
							// The names it holds are its own and the type's.
							f.aliases[s.Name.Name] = unit.idents[1]
						}
					}
				}
			}
		}
	}
	return f
}

// unit reads one declaration of the file; test says that it is a test file.
func (f *textFile) unit(decl ast.Node, test bool) *textUnit {
	unit := &textUnit{file: f}
	// given are the names that do not stand by themselves: those that a
	// function, a parameter, a field and a method of an interface are declared
	// by, and those that a selector selects.
	given := map[*ast.Ident]bool{}
	ast.Inspect(decl, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if text, err := strconv.Unquote(x.Value); err == nil && text != "" {
					unit.literals = append(unit.literals, text)
				}
			}
		case *ast.FuncDecl:
			given[x.Name] = true
		case *ast.Field:
			for _, name := range x.Names {
				given[name] = true
			}
		case *ast.SelectorExpr:
			// What it selects is a declaration of an import, or a field or a
			// method of a value: it names one of the file's own package only
			// where an external test package imports that.
			given[x.Sel] = true
			if pkg, ok := x.X.(*ast.Ident); ok {
				if dir, ok := f.imports[pkg.Name]; ok && dir == f.dir {
					unit.idents = append(unit.idents, x.Sel.Name)
				} else {
					unit.pairs = append(unit.pairs, [2]string{pkg.Name, x.Sel.Name})
				}
			}
			unit.selected = append(unit.selected, x.Sel.Name)
		case *ast.Ident:
			if test {
				unit.names = append(unit.names, x.Name)
			}
			if !given[x] {
				unit.idents = append(unit.idents, x.Name)
			}
		}
		return true
	})
	return unit
}

// testText is the text of the test files of one package directory, those of
// its external test package among them, by what reaches it. A walk goes from
// a unit to what it names there, and errs wide, as testrefs.go does: a
// function, a constant, a variable and a type are named wherever their name
// stands by itself, whichever of the two packages declares them.
//
// A name that is selected is that of a field or a method of a value, or of a
// declaration of another package. A field may hold a function, a constant or a
// variable of its own name. The text that put it there has that name by
// itself, so the walk comes to it there, unless that text ran before the test:
// a selected name leads to what that has met (startOf). It also leads to a
// constant or a variable of the package's other code, which code anywhere may
// have put into a field.
//
// A method runs on a value of its type. A value of a type that the test files
// alone define (ownTypes) comes from a text of theirs that holds the type's
// name, or that leads to such a text; one that ran before the test counts, and
// a constant without a type has the text of the one it repeats. So a method of
// such a type is reached where the name of the type has been met, and either
//
//   - the text of the walk selects its own name, on anything
//     (textWalk.selects), or
//   - other code may call it (textWalk.lends): a text that ran before and
//     selects its name, or code outside the test files, which may call an
//     exported one, through an interface or by reflection, and one that an
//     interface type of the package's own code has a method of the name of.
//     Nothing says that such code does call it.
//
// A method declared on an alias is one of the type that the alias stands for.
//
// A value of any other type may come from any code. So a method that a test
// file gives such a type counts for every test of the package where code
// outside the test files may call it (startOf), and is otherwise reached by
// its bare name, wherever a text the walk goes through has it. So are all
// methods of a package with a file that does not parse, or that may bind a
// name to any symbol (linkedAside): what its types are, and who makes a value
// of one, is not known. There a selected name leads to every declaration of
// that name.
type testText struct {
	dir string
	// aside is set for such a package.
	aside bool
	// named are the functions, constants, variables and types, by name;
	// funcs the functions among them.
	named, funcs map[string][]*textUnit
	// methods are the methods; byType and byName the same, by the names of
	// their types and by their own.
	methods        []*textMethod
	byType, byName map[string][]*textMethod
	// whole and made are those of the files (textFile).
	whole, made []*textUnit
	// start is the walk over what every test runs before its own function
	// (startOf).
	start *textWalk
}

// textMethod is a method of a test file.
type textMethod struct {
	unit *textUnit
	name string
	// types are the names of its type, where the test files alone define it:
	// more than one for a method declared on an alias. nil for any other.
	types []string
	// called is set where code outside the test files may call it without
	// selecting its name (testText).
	called bool
}

// TextSource reads the Go files of the tree a map was recorded on.
type TextSource interface {
	// GoFilesOf returns every Go file of a package directory, test files
	// included, as paths under the root.
	GoFilesOf(dir string) []string
	// Read returns a file, nil when there is none.
	Read(file string) []byte
}

// textIndex is the text of the workspace's packages, read as asked for.
type textIndex struct {
	// config says the directory of each of the workspace's import paths
	// (Config.PackageDir).
	config *Config
	src    TextSource
	graph  *dbGraph
	// files are the files read that are no test files, by path. decls are
	// their constants and variables, by directory and name; tests the test
	// files of each directory.
	files map[string]*textFile
	decls map[string]map[string][]*textUnit
	tests map[string]*testText
	// names are the names already found for a unit of no test file (of);
	// literals what each unit's own string constants name.
	names, literals map[*textUnit]*textNames
	// sent are what each statement a test sent names (statement), read once
	// for every test that sent it.
	sent map[string]*textNames
	// walks counts the walks made: one from each unit asked for, and one for
	// what every test of a package runs first (startOf); this package's
	// tests hold it to that.
	walks int
}

// textNames are the objects a unit's text names, with those a TRUNCATE
// names and those a DROP or an ALTER names.
type textNames struct {
	named, truncated, altered map[string]bool
	// catalog says what of the system catalogs the text reads; empty when
	// nothing.
	catalog string
}

func newTextNames() *textNames {
	return &textNames{named: map[string]bool{}, truncated: map[string]bool{}, altered: map[string]bool{}}
}

// add adds what other text names.
func (n *textNames) add(other *textNames) {
	for k := range other.named {
		n.named[k] = true
	}
	for k := range other.truncated {
		n.truncated[k] = true
	}
	for k := range other.altered {
		n.altered[k] = true
	}
	n.catalog = first(n.catalog, other.catalog)
}

// goFiles returns the test files of a package directory, or its other Go
// files, parsed, in the order of their paths.
func (ix *textIndex) goFiles(dir string, tests bool) []parsedFile {
	var files []parsedFile
	for _, file := range slices.Sorted(slices.Values(ix.src.GoFilesOf(dir))) {
		if strings.HasSuffix(file, "_test.go") != tests {
			continue
		}
		if src := ix.src.Read(file); src != nil {
			f, _ := parseForEmbeds(file, src)
			files = append(files, f)
		}
	}
	return files
}

// read reads the package in dir but for its test files, and returns its
// constants and variables by name.
func (ix *textIndex) read(dir string) map[string][]*textUnit {
	if decls, ok := ix.decls[dir]; ok {
		return decls
	}
	decls := map[string][]*textUnit{}
	ix.decls[dir] = decls
	for _, file := range ix.goFiles(dir, false) {
		f := ix.readText(dir, file, nil)
		ix.files[file.path] = f
		for name, unit := range f.decls {
			decls[name] = append(decls[name], unit)
		}
	}
	return decls
}

// testsOf reads the test files of the package in dir.
func (ix *textIndex) testsOf(dir string) *testText {
	if t, ok := ix.tests[dir]; ok {
		return t
	}
	t := &testText{dir: dir, named: map[string][]*textUnit{}, funcs: map[string][]*textUnit{}, byType: map[string][]*textMethod{}, byName: map[string][]*textMethod{}}
	ix.tests[dir] = t
	tests, others := ix.goFiles(dir, true), ix.goFiles(dir, false)
	sources := func(files []parsedFile) (all [][]byte) {
		for _, f := range files {
			all = append(all, f.src)
		}
		return all
	}
	structs := structTypes(sources(tests), nil)
	own, _ := ownTypes(tests, others, nil, nil)
	for _, f := range slices.Concat(tests, others) {
		if linkedAside(f) != "" {
			own = nil
		}
	}
	var files []*textFile
	aliases := map[string][]string{}
	for _, file := range tests {
		f := ix.readText(dir, file, func(name string) bool { return structs[name] })
		files = append(files, f)
		if f.whole != nil {
			t.whole = append(t.whole, f.whole)
			own = nil
		}
		for name, of := range f.aliases {
			aliases[f.pkg+"."+name] = append(aliases[f.pkg+"."+name], of)
		}
	}
	coded := map[string]bool{}
	for _, f := range others {
		_, declared := typesOf(f.file)
		for name := range declared {
			coded[name] = true
		}
	}
	// receivers returns the names of the type that a method declared on name is
	// one of (textMethod.types): an alias may stand for one type in one build
	// and for another in the next, or be a type of the package's code there.
	receivers := func(pkg, name string) []string {
		var types []string
		for queue := []string{name}; len(queue) > 0; queue = queue[1:] {
			name := queue[0]
			of, alias := aliases[pkg+"."+name]
			switch {
			case slices.Contains(types, name):
			case own[pkg+"."+name], alias && !coded[name] && own != nil:
				types, queue = append(types, name), append(queue, of...)
			default:
				return nil
			}
		}
		return types
	}
	t.aside = own == nil
	implied, parsed := interfaceMethods(sources(others), nil)
	for _, f := range files {
		t.made = append(t.made, f.made...)
		for _, units := range []map[string]*textUnit{f.decls, f.types} {
			for name, unit := range units {
				if name != "_" {
					t.named[name] = append(t.named[name], unit)
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(f.funcs)) {
			unit := f.funcs[name]
			receiver, method, isMethod := strings.Cut(name, ".")
			if !isMethod {
				t.named[name] = append(t.named[name], unit)
				t.funcs[name] = append(t.funcs[name], unit)
				continue
			}
			m := &textMethod{unit: unit, name: method, types: receivers(f.pkg, receiver), called: ast.IsExported(method) || implied[method] || !parsed}
			t.methods = append(t.methods, m)
			for _, typ := range m.types {
				t.byType[typ] = append(t.byType[typ], m)
			}
			t.byName[method] = append(t.byName[method], m)
		}
	}
	return t
}

// textWalk is a walk over the text of a package's test files, and the names it
// came by: those it met by themselves, those that were selected, and all.
type textWalk struct {
	// found are the objects named by the text that the walk goes through, and
	// lent those named by what is lent (lends, startOf) and by what that leads
	// to: nothing says that the test runs a statement on them.
	found, lent          *textNames
	met, selected, names map[string]bool
	// before is a walk whose names count as met; nil for none.
	before *textWalk
}

func (w *textWalk) hasMet(name string) bool {
	return w != nil && (w.met[name] || w.before.hasMet(name))
}

func (w *textWalk) hasSelected(name string) bool {
	return w != nil && (w.selected[name] || w.before.hasSelected(name))
}

// selects reports whether the text of the walk itself leads to the method by
// its name (testText).
func (w *textWalk) selects(m *textMethod) bool {
	if m.types == nil {
		return w.names[m.name]
	}
	return w.selected[m.name] && slices.ContainsFunc(m.types, w.hasMet)
}

// lends reports whether other code may call the method on a value that the
// text of the walk makes: code outside the test files, or a text that ran
// before and selects its name (testText).
func (w *textWalk) lends(m *textMethod) bool {
	return (m.called || w.hasSelected(m.name)) && slices.ContainsFunc(m.types, w.hasMet)
}

// walk goes from the units start of a package's test files to what they
// name, and so on, and then from the units lent and the methods that are lent
// on the way. The names that the walk before met, whose text this one does not
// count, are met here as well: a value of a type that one names may run a
// method the other names, and a field may hold what that has put into it.
func (ix *textIndex) walk(t *testText, start, lent []*textUnit, before *textWalk) *textWalk {
	ix.walks++
	w := &textWalk{found: newTextNames(), lent: newTextNames(), met: map[string]bool{}, selected: map[string]bool{}, names: map[string]bool{}, before: before}
	decls := ix.read(t.dir)
	seen := map[*textUnit]bool{}
	var queue []*textUnit
	add := func(units []*textUnit) {
		for _, unit := range units {
			if !seen[unit] {
				seen[unit] = true
				queue = append(queue, unit)
			}
		}
	}
	methods := func(among []*textMethod) {
		for _, m := range among {
			if w.selects(m) {
				add([]*textUnit{m.unit})
			} else if w.lends(m) {
				lent = append(lent, m.unit)
			}
		}
	}
	add(start)
	for into := w.found; ; into = w.lent {
		for ; len(queue) > 0; queue = queue[1:] {
			unit := queue[0]
			into.add(ix.own(unit))
			if unit.file.dir != t.dir {
				// A declaration of another package names nothing here.
				add(ix.next(unit))
				continue
			}
			for _, name := range unit.idents {
				if !w.met[name] {
					w.met[name] = true
					add(decls[name])
					add(t.named[name])
					methods(t.byType[name])
				}
			}
			for _, name := range unit.selected {
				if !w.selected[name] {
					w.selected[name] = true
					add(decls[name])
					if t.aside || before.hasMet(name) {
						add(t.named[name])
					}
					methods(t.byName[name])
				}
			}
			for _, name := range unit.names {
				if !w.names[name] {
					w.names[name] = true
					methods(t.byName[name])
				}
			}
			add(ix.imported(unit))
		}
		if len(lent) == 0 {
			return w
		}
		add(lent)
		lent = nil
	}
}

// startOf returns the walk over what every test of the package runs before
// its own function, or may run whatever its function names:
//
//   - each init function and TestMain;
//   - each initialiser that calls or receives: it may put a function into a
//     field or a variable of any name, where a test calls it;
//   - each method that code outside the test files may call and whose type is
//     not the test files' own: a value of it may come from any code (as
//     testRefs.lent has it).
//
// All but the first are lent. The strings of an initialiser may be the cases
// of a test, which only the tests send that name its variable.
func (ix *textIndex) startOf(t *testText) *textWalk {
	if t.start != nil {
		return t.start
	}
	lent := slices.Clone(t.made)
	for _, m := range t.methods {
		if m.called && m.types == nil {
			lent = append(lent, m.unit)
		}
	}
	t.start = ix.walk(t, slices.Concat(t.whole, t.funcs["TestMain"], t.funcs["init"]), lent, nil)
	return t.start
}

// of returns the objects that the text of a unit of no test file, and of the
// constants and variables it names, names.
func (ix *textIndex) of(start *textUnit) *textNames {
	if found, ok := ix.names[start]; ok {
		return found
	}
	ix.walks++
	out := newTextNames()
	seen := map[*textUnit]bool{start: true}
	for queue := []*textUnit{start}; len(queue) > 0; queue = queue[1:] {
		out.add(ix.own(queue[0]))
		for _, next := range ix.next(queue[0]) {
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	ix.names[start] = out
	return out
}

// own returns the objects the string constants of a unit itself name, read
// once.
func (ix *textIndex) own(unit *textUnit) *textNames {
	if found, ok := ix.literals[unit]; ok {
		return found
	}
	found := newTextNames()
	for _, literal := range unit.literals {
		ix.literal(literal, found)
	}
	ix.literals[unit] = found
	return found
}

// next returns the constants and variables a unit names: those of its own
// package, its test files left out, by their name, and those of others
// (imported). A name that is selected counts too: it may be that of a field
// into which an initialiser has put one, and no recording holds what the
// initialiser of a variable names.
func (ix *textIndex) next(unit *textUnit) []*textUnit {
	var found []*textUnit
	decls := ix.read(unit.file.dir)
	for _, names := range [][]string{unit.idents, unit.selected} {
		for _, name := range names {
			found = append(found, decls[name]...)
		}
	}
	return append(found, ix.imported(unit)...)
}

// imported returns the constants and variables of other packages a unit
// names: as pkg.Name, or by the name alone where it may come by a dot
// import.
func (ix *textIndex) imported(unit *textUnit) []*textUnit {
	var found []*textUnit
	for _, pair := range unit.pairs {
		if dir, ok := unit.file.imports[pair[0]]; ok {
			found = append(found, ix.read(dir)[pair[1]]...)
		}
	}
	for _, dir := range unit.file.dots {
		for _, name := range unit.idents {
			found = append(found, ix.read(dir)[name]...)
		}
	}
	return found
}

// altering follows the words of a statement, and says of each whether it is the
// name of something that a DROP or an ALTER drops or alters.
type altering struct {
	// verb is the DROP or the ALTER that the words follow, "" before one, and kind
	// what it drops or alters, "" before that is said. named is set once an ALTER's
	// object was, and last is the word before.
	verb, kind, last string
	named            bool
}

// alterable are the kinds of object to which another may refer, as an ALTER names
// them, and unreferred what a DROP may drop without any that does: a column lies in a
// table that another statement names, and nothing refers to the others.
var (
	alterable = map[string]bool{
		"table": true, "view": true, "type": true, "domain": true, "sequence": true, "index": true,
		"function": true, "procedure": true, "routine": true, "aggregate": true,
	}
	unreferred = map[string]bool{"column": true, "policy": true, "trigger": true, "rule": true}
)

// word reports whether the next word names such an object. A DROP names nothing
// but what it drops. An ALTER names the one object that it alters, and behind it
// what it adds, takes away or refers to: a column of ALTER TABLE visits ADD COLUMN
// archive is not the table archive. But the table that it attaches or detaches as a
// partition counts, for PostgreSQL refuses one to which a foreign key leads.
//
// Where a kind of object follows the DROP or the ALTER, a statement starts, whatever
// was read before: "-- alter it by hand" stands above a DROP TABLE of its own.
func (a *altering) word(w string) bool {
	last := a.last
	a.last = w
	if (last == "drop" || last == "alter") && (alterable[w] || w == "foreign" || w == "materialized") {
		*a = altering{verb: last, last: w}
	}
	switch {
	case a.verb == "":
		if w == "drop" || w == "alter" {
			a.verb = w
		}
	case a.kind == "":
		if w != "foreign" && w != "materialized" {
			a.kind = w
		}
	case a.verb == "drop":
		return !unreferred[a.kind]
	case !alterable[a.kind]:
	case a.named:
		return last == "partition"
	case w != "if" && w != "exists" && w != "only":
		a.named = true
		return true
	}
	return false
}

// literal adds the objects one string constant names. Those that a DROP or an
// ALTER of it, up to the next semicolon, drops or alters (altering) are kept apart:
// a function among them is named without an opening parenthesis too (DROP FUNCTION
// f).
func (ix *textIndex) literal(text string, out *textNames) {
	var words []string
	var before []bool // whether the word stands before an opening parenthesis
	var after []bool  // whether a DROP or an ALTER drops or alters it
	var alters altering
	joined := false // whether the next word is of the name of the one before: "public"."archive"
	for i := 0; i < len(text); {
		if !wordStart(text[i]) {
			if text[i] == ';' {
				alters = altering{}
			}
			joined = text[i] == '"' && joined || text[i] == '.' && i > 0 && (text[i-1] == '"' || text[i-1] == '}')
			i++
			continue
		}
		j := i + 1
		for j < len(text) && (wordStart(text[j]) || (text[j] >= '0' && text[j] <= '9') || text[j] == '$' || text[j] == '.') {
			j++
		}
		k := j
		for k < len(text) && (text[k] == ' ' || text[k] == '\n' || text[k] == '\t') {
			k++
		}
		// A dotted word counts whole (a name with its schema) and by each
		// of its parts (a column with its table).
		whole := strings.ToLower(strings.Trim(text[i:j], "."))
		call, altered := k < len(text) && text[k] == '(', len(after) > 0 && after[len(after)-1]
		if !joined {
			altered = alters.word(whole)
		}
		joined = text[j-1] == '.'
		words, before, after = append(words, whole), append(before, call), append(after, altered)
		if strings.Contains(whole, ".") {
			for _, part := range strings.Split(whole, ".") {
				words, before, after = append(words, part), append(before, call), append(after, altered)
			}
		}
		i = j
	}
	sql, truncate := false, false
	for _, word := range words {
		sql = sql || sqlWords[word]
		truncate = truncate || word == "truncate"
	}
	for _, word := range words {
		if sql && catalogWords[word] && out.catalog == "" {
			out.catalog = markOfCode + "reads the catalog (" + word + ")"
		}
	}
	if !sql && !identifierLike(strings.TrimSpace(text)) {
		return
	}
	g := ix.graph
	for i, word := range words {
		if before[i] || after[i] {
			if k, ok := g.functions[word]; ok {
				out.named[k] = true
				if after[i] {
					out.altered[k] = true
				}
				if why := g.walks[k]; before[i] && why != "" && out.catalog == "" {
					out.catalog = markOfCode + "calls the " + k + ", which " + why
				}
			}
		}
		for _, names := range []map[string]string{g.relations, g.types, g.indexes} {
			if k, ok := names[word]; ok && k != "" {
				out.named[k] = true
				if truncate {
					out.truncated[k] = true
				}
				if after[i] {
					out.altered[k] = true
				}
			}
		}
	}
}

// statement returns the objects that a statement the test sent names
// (DBUse.statements), read once for every test that sent it. Unlike a
// string constant of the code it is a statement for certain, and it is
// read token by token as a function's body is (dbGraph.namedBy): a
// relation, a type or an index's table by its name, with its schema or
// without and a quoted name as written, and a function before an opening
// parenthesis. A TRUNCATE truncates the tables it names, and one that starts
// with a DROP or an ALTER drops or alters what altering says, a function without
// its arguments among it. The text reads the catalogs where it names one of
// catalogWords, calls a function that reads them or builds its statements, or
// runs code that a string held, which the mask hid (hidesCode).
func (ix *textIndex) statement(text string) *textNames {
	if found, ok := ix.sent[text]; ok {
		return found
	}
	found := newTextNames()
	walks := func(why string) {
		if found.catalog == "" {
			found.catalog = why
		}
	}
	// The text is the reader's own (maskStatement): it reads to its end.
	tokens, _ := scanSQL(text)
	for _, st := range splitStatements(tokens) {
		if what := hidesCode(st); what != "" {
			walks(markOfSent + "runs code that its text masks (" + what + ")")
		}
		truncate, altered := st[0].is("truncate"), alteredBy(st)
		for i, tok := range st {
			if altered[i] {
				for _, k := range ix.graph.mentionedBy(st, i) {
					found.named[k], found.altered[k] = true, true
				}
			}
			if tok.name() && catalogWords[tok.text] {
				walks(markOfSent + "reads the catalog (" + tok.text + ")")
			}
			for _, k := range ix.graph.namedBy(st, i) {
				found.named[k] = true
				if why := ix.graph.walks[k]; why != "" {
					walks(markOfSent + "calls the " + k + ", which " + why)
				}
				if truncate && strings.HasPrefix(k, KindTable+" ") {
					found.truncated[k] = true
				}
			}
		}
	}
	ix.sent[text] = found
	return found
}

// alteredBy reports which tokens of a statement that starts with a DROP or an ALTER
// name something that it drops or alters (altering): a name with its schema as a
// whole. A quoted name is no key word, whatever it spells.
func alteredBy(st []sqlToken) []bool {
	altered := make([]bool, len(st))
	if !st[0].is("drop") && !st[0].is("alter") {
		return altered
	}
	var alters altering
	for i, tok := range st {
		switch {
		case i > 1 && st[i-1].punct("."):
			altered[i] = altered[i-2]
		case tok.kind == tokWord:
			altered[i] = alters.word(tok.text)
		case tok.kind == tokQuoted:
			altered[i] = alters.word("\"" + tok.text)
		}
	}
	return altered
}

// hidesCode returns what of a statement runs code that a string constant
// holds, which the mask hides from the reader: a DO block, or a function
// or procedure it makes; "" for none.
func hidesCode(st []sqlToken) string {
	c := &cursor{t: st}
	switch {
	case c.word("do"):
		return "DO"
	case c.word("create"):
		c.words("or", "replace")
		if c.word("function") || c.word("procedure") {
			return "CREATE " + strings.ToUpper(st[c.i-1].text)
		}
	}
	return ""
}

// NameUse fills, for every test of the map that holds a database, the
// objects the statements of its code name (DBUse.Named, DBUse.Truncates,
// DBUse.Alters), and those of the statements the kit saw it send
// (UseLine.Statements), reading the code by cfg's module prefix, setup code
// and default schema. It also lists the functions of the map whose statements read the system
// catalogs (Catalog.SetupReads, Catalog.CodeReads).
// It reads each database of the map apart (Map.database): the names of a
// test's code against the catalog of each database it holds, for its use
// of that database. A database without its catalog is left as it is.
func NameUse(cfg *Config, m *Map, src TextSource) {
	for _, name := range m.databases() {
		nameUse(cfg.forDatabase(name), m.database(name), src)
	}
}

// nameUse is NameUse, and returns the index it read the text with; nil when
// the map holds no catalog.
func nameUse(cfg *Config, m *Map, src TextSource) *textIndex {
	if m.Catalog == nil {
		return nil
	}
	ix := &textIndex{
		config: cfg, src: src, graph: newDBGraph(&Map{Catalog: m.Catalog}, false, cfg.schema()),
		files: map[string]*textFile{}, decls: map[string]map[string][]*textUnit{}, tests: map[string]*testText{},
		names: map[*textUnit]*textNames{}, literals: map[*textUnit]*textNames{}, sent: map[string]*textNames{},
	}
	// The names of each function of the map, found once.
	perFunc := make([]*textNames, len(m.Funcs))
	lookup := func(at int) *textNames {
		if perFunc[at] != nil {
			return perFunc[at]
		}
		perFunc[at] = newTextNames()
		file, fn := splitKey(m.Funcs[at])
		ix.read(path.Dir(file))
		f, ok := ix.files[file]
		if !ok {
			return perFunc[at]
		}
		var units []*textUnit
		switch {
		case f.whole != nil:
			units = []*textUnit{f.whole}
		case fn == VarsFunc:
			for _, unit := range f.decls {
				units = append(units, unit)
			}
		default:
			if unit, ok := f.funcs[fn]; ok {
				units = []*textUnit{unit}
			}
		}
		for _, unit := range units {
			perFunc[at].add(ix.of(unit))
		}
		return perFunc[at]
	}
	setup, reads := map[string]bool{}, map[string]string{}
	for at, fnKey := range m.Funcs {
		why := lookup(at).catalog
		file, _ := splitKey(fnKey)
		switch {
		case cfg.setupCode(file):
			if why != "" {
				setup[fnKey] = true
			}
		case why != "" || ix.files[file] == nil:
			// "" for a function whose file is not there to read.
			reads[fnKey] = why
		}
	}
	m.Catalog.SetupReads, m.Catalog.CodeReads = sortedKeys(setup), reads
	for at := range m.Tests {
		t := &m.Tests[at]
		if t.DB == nil {
			continue
		}
		use := newTextNames()
		for _, fn := range t.Executed {
			// The statements of the setup every test does alike are not
			// what tells this test from another, as the kit's Seed is not:
			// what they name counts, that they read the catalogs does not
			// (Catalog.SetupReads answers for that).
			file, _ := splitKey(m.Funcs[fn])
			if cfg.setupCode(file) {
				found := lookup(fn)
				use.add(&textNames{named: found.named, truncated: found.truncated, altered: found.altered})
				continue
			}
			use.add(lookup(fn))
		}
		// The SQL files it opened itself, which it may have run. A file it
		// was only handed because it was opened while the test ran beside
		// other tests (Test.ReadBeside) may be another test's, or its own:
		// the record cannot tell. Nor can the text of the package's test
		// files tell whether the test runs what is lent to it (textWalk).
		// What these name is taken wherever a name can only add to what runs
		// the test, which is everywhere but one place: a test on the shared
		// database whose record names nothing runs for every migration, and
		// names it may not owe to its own code would have it judged by them
		// alone. There the handed names are added to names of the test's own,
		// and never stand in their place.
		var handed []*textNames
		for _, file := range t.Read {
			if strings.HasSuffix(file, ".sql") {
				if text := src.Read(file); text != nil {
					found := newTextNames()
					ix.literal(string(text), found)
					if slices.Contains(t.ReadBeside, file) {
						handed = append(handed, found)
						continue
					}
					use.add(found)
				}
			}
		}
		// The test's own function, in a test file of its package, and what
		// every test of the package runs first.
		code := ix.testsOf(t.Package)
		start := ix.startOf(code)
		own := ix.walk(code, code.funcs[t.Name], nil, start)
		use.add(start.found)
		use.add(own.found)
		for _, lent := range []*textNames{start.lent, own.lent} {
			// That it reads the catalogs only adds to what runs the test.
			use.catalog = first(use.catalog, lent.catalog)
			handed = append(handed, lent)
		}
		// The statements the kit saw it send: their names are its own, as
		// those of its code are.
		sent := newTextNames()
		for _, text := range t.DB.statements {
			sent.add(ix.statement(text))
		}
		use.catalog = joinMarks(use.catalog, sent.catalog)
		use.add(sent)
		if len(use.named) > 0 || !strings.HasPrefix(t.DB.Unsure, sharedUse) {
			for _, found := range handed {
				use.add(found)
			}
		}
		t.DB.Named, t.DB.Truncates, t.DB.Alters, t.DB.Catalog = sortedKeys(use.named), sortedKeys(use.truncated), sortedKeys(use.altered), use.catalog
	}
	return ix
}
