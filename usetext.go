// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"sort"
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
// files are not in its coverage, of the test function and what it names in
// its package's test files (functions and methods by name, and so on).
//
// A string constant counts when it reads as SQL (it holds one of sqlWords)
// or is one name on its own (a table's name handed to a statement that is
// built). Every word of it that is the name of a table, a view, a sequence,
// a type or an index, and every word before an opening parenthesis that is
// the name of a function, is taken; quoting is not read, so a word inside a
// string constant of the statement counts too. This takes too much rather
// than too little.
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
	// idents are the plain names it mentions; selected the pairs x.Name.
	idents   []string
	selected [][2]string
}

// textFile is one Go file, taken apart for its text.
type textFile struct {
	dir string
	// imports are the directories of the workspace's packages the file
	// imports, by the name it gives them.
	imports map[string]string
	// funcs are its functions by name (funcName); decls its package-level
	// constants and variables.
	funcs, decls map[string]*textUnit
	// named are its functions by each name a mention finds them by: a
	// function by its name, a method by its name alone and as Type.Name;
	// made once, when first asked (calledBy).
	named map[string][]*textUnit
	// whole stands for a file that does not parse: all its text.
	whole *textUnit
}

// calledBy returns the functions of the file that a mention of name finds:
// the function of that name and every method of that name. A test file's
// mentions are looked up in every test file of its package, once for each
// mention, so the file keeps them by name rather than going through all
// its functions each time.
func (f *textFile) calledBy(name string) []*textUnit {
	if f.named == nil {
		f.named = map[string][]*textUnit{}
		names := make([]string, 0, len(f.funcs))
		for fn := range f.funcs {
			names = append(names, fn)
		}
		sort.Strings(names)
		for _, fn := range names {
			unit := f.funcs[fn]
			f.named[fn] = append(f.named[fn], unit)
			if at := strings.LastIndex(fn, "."); at >= 0 {
				f.named[fn[at+1:]] = append(f.named[fn[at+1:]], unit)
			}
		}
	}
	return f.named[name]
}

// readText reads a Go file of the package in dir: its imports of the
// workspace's packages (those cfg has a directory of), its units and what
// each names.
func readText(dir string, src []byte, cfg *Config) *textFile {
	f := &textFile{dir: dir, imports: map[string]string{}, funcs: map[string]*textUnit{}, decls: map[string]*textUnit{}}
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
	if err != nil || file == nil {
		f.whole = &textUnit{file: f, literals: []string{string(src)}}
		return f
	}
	for _, imp := range file.Imports {
		target, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		inner, inWorkspace := cfg.PackageDir(target)
		if !inWorkspace {
			continue
		}
		name := path.Base(target)
		if imp.Name != nil {
			name = imp.Name.Name
		}
		f.imports[name] = inner
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			unit := f.unit(d)
			if old, ok := f.funcs[funcName(d)]; ok {
				// Two init functions of one file share the name.
				unit.literals = append(unit.literals, old.literals...)
				unit.idents = append(unit.idents, old.idents...)
				unit.selected = append(unit.selected, old.selected...)
			}
			f.funcs[funcName(d)] = unit
		case *ast.GenDecl:
			if d.Tok != token.CONST && d.Tok != token.VAR {
				continue
			}
			for _, spec := range d.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				unit := f.unit(value)
				for _, name := range value.Names {
					f.decls[name.Name] = unit
				}
			}
		}
	}
	return f
}

func (f *textFile) unit(node ast.Node) *textUnit {
	unit := &textUnit{file: f}
	ast.Inspect(node, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if text, err := strconv.Unquote(x.Value); err == nil && text != "" {
					unit.literals = append(unit.literals, text)
				}
			}
		case *ast.SelectorExpr:
			if pkg, ok := x.X.(*ast.Ident); ok {
				unit.selected = append(unit.selected, [2]string{pkg.Name, x.Sel.Name})
			}
			unit.idents = append(unit.idents, x.Sel.Name)
		case *ast.Ident:
			unit.idents = append(unit.idents, x.Name)
		}
		return true
	})
	return unit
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
	// files are the files read, by path; dirs the files of each directory.
	files map[string]*textFile
	dirs  map[string][]*textFile
	// tests are the test files of each directory.
	tests map[string][]*textFile
	// names are the names already found for a unit; testNames for a unit
	// of a test file, whose mentions are looked up in its package's test
	// files too (of with tests set). Each unit's text is walked once for
	// each of the two: every test of a package takes what its package's
	// TestMain and init functions name, and a walk from a test file can
	// reach most of the package's test files.
	names, testNames map[*textUnit]*textNames
	// literals are what each unit's own string constants name; edges the
	// units each names, without and with its package's test files.
	literals map[*textUnit]*textNames
	edges    [2]map[*textUnit][]*textUnit
	// sent are what each statement a test sent names (statement), read once
	// for every test that sent it.
	sent map[string]*textNames
	// walks counts the walks of made, at most one for each unit with and
	// one without its package's test files; this package's tests hold it
	// to that.
	walks int
}

// textNames are the objects a unit's text names, with those a TRUNCATE
// names.
type textNames struct {
	named, truncated map[string]bool
	// catalog says what of the system catalogs the text reads; empty when
	// nothing.
	catalog string
}

func (ix *textIndex) dir(dir string) []*textFile {
	if files, ok := ix.dirs[dir]; ok {
		return files
	}
	ix.dirs[dir] = nil
	for _, file := range ix.src.GoFilesOf(dir) {
		src := ix.src.Read(file)
		if src == nil {
			continue
		}
		f := readText(dir, src, ix.config)
		ix.files[file] = f
		if strings.HasSuffix(file, "_test.go") {
			ix.tests[dir] = append(ix.tests[dir], f)
		} else {
			ix.dirs[dir] = append(ix.dirs[dir], f)
		}
	}
	return ix.dirs[dir]
}

// decl finds a package-level constant or variable of a directory's
// package; with tests set, in its test files too.
func (ix *textIndex) decl(dir, name string, tests bool) []*textUnit {
	var out []*textUnit
	for _, f := range ix.dir(dir) {
		if unit, ok := f.decls[name]; ok {
			out = append(out, unit)
		}
	}
	if tests {
		for _, f := range ix.tests[dir] {
			if unit, ok := f.decls[name]; ok {
				out = append(out, unit)
			}
			// A function by its name, a method by its name alone.
			out = append(out, f.calledBy(name)...)
		}
	}
	return out
}

// of returns the objects that the text of a unit, and of what it names,
// names. tests says whether the unit is of a test file: its names are then
// looked up in the package's test files too, functions included.
func (ix *textIndex) of(start *textUnit, tests bool) *textNames {
	done := ix.names
	if tests {
		done = ix.testNames
	}
	if found, ok := done[start]; ok {
		return found
	}
	ix.walks++
	out := &textNames{named: map[string]bool{}, truncated: map[string]bool{}}
	seen := map[*textUnit]bool{start: true}
	queue := []*textUnit{start}
	for len(queue) > 0 {
		unit := queue[0]
		queue = queue[1:]
		own := ix.own(unit)
		for k := range own.named {
			out.named[k] = true
		}
		for k := range own.truncated {
			out.truncated[k] = true
		}
		out.catalog = first(out.catalog, own.catalog)
		for _, next := range ix.next(unit, tests && unit.file.dir == start.file.dir) {
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	done[start] = out
	return out
}

// own returns the objects the string constants of a unit itself name, read
// once.
func (ix *textIndex) own(unit *textUnit) *textNames {
	if found, ok := ix.literals[unit]; ok {
		return found
	}
	found := &textNames{named: map[string]bool{}, truncated: map[string]bool{}}
	for _, literal := range unit.literals {
		ix.literal(literal, found)
	}
	ix.literals[unit] = found
	return found
}

// next returns the units a unit names, each once, in the order it names
// them, found once: its plain names in its own package, in the package's
// test files too when tests is set, and its pkg.Name pairs in the package
// they name.
func (ix *textIndex) next(unit *textUnit, tests bool) []*textUnit {
	edges := ix.edges[0]
	if tests {
		edges = ix.edges[1]
	}
	if found, ok := edges[unit]; ok {
		return found
	}
	var found []*textUnit
	listed := map[*textUnit]bool{}
	add := func(units []*textUnit) {
		for _, next := range units {
			if !listed[next] {
				listed[next] = true
				found = append(found, next)
			}
		}
	}
	asked := map[string]bool{}
	for _, name := range unit.idents {
		if !asked[name] {
			asked[name] = true
			add(ix.decl(unit.file.dir, name, tests))
		}
	}
	for _, pair := range unit.selected {
		if dir, ok := unit.file.imports[pair[0]]; ok && !asked[dir+"\x00"+pair[1]] {
			asked[dir+"\x00"+pair[1]] = true
			add(ix.decl(dir, pair[1], false))
		}
	}
	edges[unit] = found
	return found
}

// literal adds the objects one string constant names.
func (ix *textIndex) literal(text string, out *textNames) {
	var words []string
	var before []bool // whether the word stands before an opening parenthesis
	for i := 0; i < len(text); {
		if !wordStart(text[i]) {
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
		call := k < len(text) && text[k] == '('
		words, before = append(words, whole), append(before, call)
		if strings.Contains(whole, ".") {
			for _, part := range strings.Split(whole, ".") {
				words, before = append(words, part), append(before, call)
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
			out.catalog = "a statement of its code reads the catalog (" + word + ")"
		}
	}
	if !sql && !identifierLike(strings.TrimSpace(text)) {
		return
	}
	g := ix.graph
	for i, word := range words {
		if before[i] {
			if k, ok := g.functions[word]; ok {
				out.named[k] = true
				if why := g.walks[k]; why != "" && out.catalog == "" {
					out.catalog = "a statement of its code calls the " + k + ", which " + why
				}
			}
		}
		for _, names := range []map[string]string{g.relations, g.types, g.indexes} {
			if k, ok := names[word]; ok && k != "" {
				out.named[k] = true
				if truncate {
					out.truncated[k] = true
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
// parenthesis. A TRUNCATE truncates the tables it names. The text reads
// the catalogs where it names one of catalogWords, calls a function that
// reads them or builds its statements, or runs code that a string held,
// which the mask hid (hidesCode).
func (ix *textIndex) statement(text string) *textNames {
	if found, ok := ix.sent[text]; ok {
		return found
	}
	found := &textNames{named: map[string]bool{}, truncated: map[string]bool{}}
	walks := func(why string) {
		if found.catalog == "" {
			found.catalog = why
		}
	}
	// The text is the reader's own (maskStatement): it reads to its end.
	tokens, _ := scanSQL(text)
	for _, st := range splitStatements(tokens) {
		if what := hidesCode(st); what != "" {
			walks("a statement it sent runs code that its text masks (" + what + ")")
		}
		truncate := st[0].is("truncate")
		for i, tok := range st {
			if tok.name() && catalogWords[tok.text] {
				walks("a statement it sent reads the catalog (" + tok.text + ")")
			}
			for _, k := range ix.graph.namedBy(st, i) {
				found.named[k] = true
				if why := ix.graph.walks[k]; why != "" {
					walks("a statement it sent calls the " + k + ", which " + why)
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
// objects the statements of its code name (DBUse.Named, DBUse.Truncates),
// and those of the statements the kit saw it send (UseLine.Statements),
// reading the code by cfg's module prefix, setup code and default schema.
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
		config: cfg,
		src:    src, graph: newDBGraph(&Map{Catalog: m.Catalog}, false, cfg.schema()), files: map[string]*textFile{}, dirs: map[string][]*textFile{},
		tests: map[string][]*textFile{}, names: map[*textUnit]*textNames{}, testNames: map[*textUnit]*textNames{},
		literals: map[*textUnit]*textNames{}, edges: [2]map[*textUnit][]*textUnit{{}, {}}, sent: map[string]*textNames{},
	}
	// The names of each function of the map, found once.
	perFunc := make([]*textNames, len(m.Funcs))
	lookup := func(at int) *textNames {
		if perFunc[at] != nil {
			return perFunc[at]
		}
		perFunc[at] = &textNames{}
		file, fn := splitKey(m.Funcs[at])
		ix.dir(path.Dir(file))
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
		merged := &textNames{named: map[string]bool{}, truncated: map[string]bool{}}
		for _, unit := range units {
			found := ix.of(unit, false)
			merged.catalog = first(merged.catalog, found.catalog)
			for k := range found.named {
				merged.named[k] = true
			}
			for k := range found.truncated {
				merged.truncated[k] = true
			}
		}
		perFunc[at] = merged
		return merged
	}
	setup := map[string]bool{}
	for at, fnKey := range m.Funcs {
		if file, _ := splitKey(fnKey); cfg.setupCode(file) && lookup(at).catalog != "" {
			setup[fnKey] = true
		}
	}
	m.Catalog.SetupReads = sortedKeys(setup)
	for at := range m.Tests {
		t := &m.Tests[at]
		if t.DB == nil {
			continue
		}
		named, truncated := map[string]bool{}, map[string]bool{}
		catalog := ""
		take := func(found *textNames) {
			for k := range found.named {
				named[k] = true
			}
			for k := range found.truncated {
				truncated[k] = true
			}
			catalog = first(catalog, found.catalog)
		}
		for _, fn := range t.Executed {
			// The statements of the setup every test does alike are not
			// what tells this test from another, as the kit's Seed is not:
			// what they name counts, that they read the catalogs does not
			// (Catalog.SetupReads answers for that).
			file, _ := splitKey(m.Funcs[fn])
			if cfg.setupCode(file) {
				found := lookup(fn)
				take(&textNames{named: found.named, truncated: found.truncated})
				continue
			}
			take(lookup(fn))
		}
		// The SQL files it opened itself, which it may have run. A file it
		// was only handed because it was opened while the test ran beside
		// other tests (Test.ReadBeside) may be another test's, or its own:
		// the record cannot tell. What such a file names is taken wherever
		// a name can only add to what runs the test, which is everywhere
		// but one place: a test on the shared database whose record names
		// nothing runs for every migration, and names it may not owe to its
		// own code would have it judged by them alone. There the handed
		// names are added to names of the test's own, and never stand in
		// their place.
		var handed []*textNames
		for _, file := range t.Read {
			if strings.HasSuffix(file, ".sql") {
				if text := src.Read(file); text != nil {
					found := &textNames{named: map[string]bool{}, truncated: map[string]bool{}}
					ix.literal(string(text), found)
					if slices.Contains(t.ReadBeside, file) {
						handed = append(handed, found)
						continue
					}
					take(found)
				}
			}
		}
		// The test's own function, in a test file of its package.
		ix.dir(t.Package)
		for _, f := range ix.tests[t.Package] {
			if f.whole != nil {
				take(ix.of(f.whole, true))
			}
			if unit, ok := f.funcs[t.Name]; ok {
				take(ix.of(unit, true))
			}
			// What every test of the package runs first.
			for _, always := range []string{"TestMain", "init"} {
				if unit, ok := f.funcs[always]; ok {
					take(ix.of(unit, true))
				}
			}
		}
		// The statements the kit saw it send: their names are its own, as
		// those of its code are.
		for _, text := range t.DB.statements {
			take(ix.statement(text))
		}
		if len(named) > 0 || !strings.HasPrefix(t.DB.Unsure, sharedUse) {
			for _, found := range handed {
				take(found)
			}
		}
		t.DB.Named, t.DB.Truncates, t.DB.Catalog = sortedKeys(named), sortedKeys(truncated), catalog
	}
	return ix
}
