// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
)

// Keyed embedded files. A package that embeds a directory of data often
// embeds many files of one shape: a JSON object whose keys the code names,
// such as the texts of messages by their identifier, one file for each part
// of the program. One reader reads them all (the //go:embed rule), and most
// tests execute it, while a test can only see the value of a key that it
// asks for. Where the config lists the file (KeyedEmbed), a changed value
// reaches, among the tests that executed a reader of the variable, only
// those that may have asked for its key:
//
//   - the tests of the embedding package itself, which hold the files to
//     their rules: a file the reader refuses fails every test that reads
//     it, and these first;
//   - the tests that executed a function whose body names the key: as a
//     string literal, as a Go string constant whose value it is (followed
//     through other constants, the packages the file imports among them), or
//     as a package-level variable whose initialiser names it (followed the
//     same way); a function literal of such a variable is its file's
//     VarsFunc. A function of the tree that the map does not hold stands
//     for every function of its package; an init function, or an
//     initialiser that calls, stands for every test whose binary links the
//     package;
//   - the tests that executed one of KeyedEmbed.Every: the functions that
//     read every key (a list of all of them) or a key named by a text made
//     at run time;
//   - the tests of a package whose test files name the key, the same way.
//
// Every test that executed a reader is picked instead, as the //go:embed
// rule picks, when the file is not a JSON object at the map's commit or in
// the tree under test, gives a key twice, gains or loses a key, or a Go file
// that has to be read does not parse.

// KeyedEmbed is a set of embedded files whose keys the code names
// (keyedEmbeds of the config).
type KeyedEmbed struct {
	// Paths are the patterns of the files.
	Paths []string
	// Every are the keys of the functions that read every key of a file,
	// or a key a text names that no constant holds.
	Every []string
	// Why says what the files are, for the reasons of the picks.
	Why string
}

// keyReach is what a changed keyed file reaches: the tests that may have
// asked for one of its changed keys, each with the first reason found.
type keyReach struct {
	// tests are the places of the tests, with their reason.
	tests map[int]string
	// problem says why the file's keys cannot be followed; "" where they
	// can.
	problem string
}

// keyedOf returns what the changed file c, which the package in dir
// embeds, reaches by its keys; nil where the config lists no such file.
func (s *selection) keyedOf(dir string, c Change) *keyReach {
	if s.in.Config == nil {
		return nil
	}
	var entry *KeyedEmbed
	for i := range s.in.Config.KeyedEmbeds {
		if anyMatches(s.in.Config.KeyedEmbeds[i].Paths, c.Path) {
			entry = &s.in.Config.KeyedEmbeds[i]
			break
		}
	}
	if entry == nil {
		return nil
	}
	if r, ok := s.keyed[c.Path]; ok {
		return r
	}
	if s.keyed == nil {
		s.keyed = map[string]*keyReach{}
	}
	r := s.readKeyReach(dir, c, entry)
	s.keyed[c.Path] = r
	return r
}

// readKeyReach reads the keys whose values changed between the map's commit
// and the tree under test, and the tests that may have asked for them.
func (s *selection) readKeyReach(dir string, c Change, entry *KeyedEmbed) *keyReach {
	before, problem := objectKeys(s.in.Source.Old(c.Path))
	if problem != "" {
		return &keyReach{problem: "it " + problem + " at the map's commit"}
	}
	after, problem := objectKeys(s.in.Source.New(c.Path))
	if problem != "" {
		return &keyReach{problem: "it " + problem + " in the tree under test"}
	}
	if !slices.Equal(slices.Sorted(maps.Keys(before)), slices.Sorted(maps.Keys(after))) {
		return &keyReach{problem: "a key came or went, which the reader's own checks may judge in every test"}
	}
	changed := map[string]bool{}
	for k, v := range before {
		if !bytes.Equal(v, after[k]) {
			changed[k] = true
		}
	}
	r := &keyReach{tests: map[int]string{}}
	mark := func(tests []int, why string) {
		for _, at := range tests {
			if _, ok := r.tests[at]; !ok {
				r.tests[at] = why
			}
		}
	}
	byPackage := map[string][]int{}
	for at, t := range s.in.Map.Tests {
		byPackage[t.Package] = append(byPackage[t.Package], at)
	}
	mark(byPackage[dir], "is a test of "+dir+", which holds the files to its rules")
	if len(changed) == 0 {
		return r
	}
	k := &keyNames{s: s, keys: changed, dirs: map[string]*keyDir{}}
	// The test files of each package with recorded tests.
	for _, p := range slices.Sorted(maps.Keys(byPackage)) {
		d := k.dir(p, true)
		if d.problem != "" {
			return &keyReach{problem: d.problem}
		}
		for _, f := range d.files {
			if !f.test {
				continue
			}
			if key, _, ok := k.namedIn(d, f, f.file); ok {
				mark(byPackage[p], "a test file of its package, "+f.path+", names "+key)
				break
			}
		}
	}
	for _, key := range entry.Every {
		if at, ok := s.ix.place[key]; ok {
			mark(s.ix.byFunc[at], "executed "+show(key)+", which can read every key ("+entry.Why+")")
		}
	}
	// The functions of every package the map holds a function of.
	for _, p := range slices.Sorted(maps.Keys(s.ix.byDir)) {
		d := k.dir(p, false)
		if d.problem != "" {
			return &keyReach{problem: d.problem}
		}
		for _, f := range d.files {
			if f.test {
				continue
			}
			k.namers(d, f, mark)
		}
	}
	if k.problem != "" {
		// A package read for a constant it declares.
		return &keyReach{problem: k.problem}
	}
	return r
}

// namers marks the tests that executed a function of f that names a key.
func (k *keyNames) namers(d *keyDir, f *keyFile, mark func([]int, string)) {
	s := k.s
	byKey := func(key, named string) {
		if at, ok := s.ix.place[key]; ok {
			mark(s.ix.byFunc[at], "executed "+show(key)+", which names "+named)
			return
		}
		mark(s.funcsTests(s.ix.byDir[d.dir]), "executed the package "+d.dir+", whose "+show(key)+", which the map does not hold, names "+named)
	}
	atStart := func(what, named string) {
		mark(s.ix.linkers[d.dir], "links "+d.dir+", whose "+what+" names "+named+" when every process that links the package starts")
	}
	for _, decl := range f.file.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			if decl.Body == nil {
				continue
			}
			named, _, ok := k.namedIn(d, f, decl.Body)
			if !ok {
				continue
			}
			if decl.Recv == nil && decl.Name.Name == "init" {
				atStart("init function in "+f.path, named)
				continue
			}
			byKey(FuncKey(f.path, funcName(decl)), named)
		case *ast.GenDecl:
			if decl.Tok != token.VAR {
				continue
			}
			for _, spec := range decl.Specs {
				for _, value := range spec.(*ast.ValueSpec).Values {
					named, _, ok := k.namedIn(d, f, value)
					if !ok {
						continue
					}
					if callsAtStart(value) {
						atStart("initialiser in "+f.path, named)
					}
					if hasFuncLit(value) {
						byKey(FuncKey(f.path, VarsFunc), named)
					}
				}
			}
		}
	}
}

// funcsTests returns the tests that executed one of the functions.
func (s *selection) funcsTests(funcs []int) []int {
	var tests []int
	for _, f := range funcs {
		tests = append(tests, s.ix.byFunc[f]...)
	}
	return tests
}

// objectKeys returns the members of a JSON object, each value compacted,
// or what keeps them from being read.
func objectKeys(body []byte) (map[string][]byte, string) {
	if body == nil {
		return nil, "is missing"
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, "is no JSON object"
	}
	members := map[string][]byte{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, "is no JSON object"
		}
		key, ok := tok.(string)
		if !ok {
			return nil, "is no JSON object"
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, "is no JSON object"
		}
		if _, twice := members[key]; twice {
			return nil, "gives the key " + strconv.Quote(key) + " twice"
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			return nil, "is no JSON object"
		}
		members[key] = compact.Bytes()
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, "is no JSON object"
	}
	if _, err := dec.Token(); err == nil {
		return nil, "holds more than one JSON value"
	}
	return members, ""
}

// keyNames finds where the Go source of the tree under test names one of
// keys: the packages are read as asked for, each once.
type keyNames struct {
	s    *selection
	keys map[string]bool
	dirs map[string]*keyDir
	// problem is the first problem of a package read.
	problem string
}

// keyDir is the source of one package: its files, its constants and
// variables, and which of them hold a key.
type keyDir struct {
	dir     string
	name    string
	files   []*keyFile
	problem string
	// consts are the package's constants with the file of each and the
	// expression of its value; the constants of its test files in
	// testConsts. values holds those evaluated, "" with ok false for one
	// that is no string.
	consts, testConsts map[string]constSpec
	values             map[string]constValue
	// holders are the package-level variables whose initialisers name a
	// key, with the key; done is set once they are all known.
	holders map[string]string
	done    bool
	tests   bool
}

type keyFile struct {
	path string
	file *ast.File
	test bool
	// imports are the directories of the workspace's packages the file
	// imports, by the name it gives them; dots those it imports with a dot.
	imports  map[string]string
	dots     []string
	resolved bool
}

type constSpec struct {
	f     *keyFile
	value ast.Expr
}

type constValue struct {
	text string
	ok   bool
}

// dir returns the package in p, with its test files where tests is set.
func (k *keyNames) dir(p string, tests bool) *keyDir {
	if d, ok := k.dirs[p]; ok && (d.tests || !tests) {
		return d
	}
	d := &keyDir{dir: p, consts: map[string]constSpec{}, testConsts: map[string]constSpec{}, values: map[string]constValue{}, tests: tests}
	k.dirs[p] = d
	read := func(names []string, test bool) {
		for _, name := range names {
			parsed, ok := parseForEmbeds(name, k.s.in.Source.New(name))
			if !ok {
				d.problem = name + " does not parse"
				if k.problem == "" {
					k.problem = d.problem
				}
				return
			}
			f := &keyFile{path: name, file: parsed.file, test: test, imports: map[string]string{}}
			if !test && d.name == "" {
				d.name = parsed.file.Name.Name
			}
			d.files = append(d.files, f)
		}
	}
	read(k.s.in.Source.GoFiles(p), false)
	if tests && d.problem == "" {
		read(k.s.in.Source.TestFiles(p), true)
	}
	for _, f := range d.files {
		into := d.consts
		if f.test {
			into = d.testConsts
		}
		for _, decl := range f.file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			// A spec without values repeats the values of the one before.
			var last []ast.Expr
			for _, spec := range gen.Specs {
				vs := spec.(*ast.ValueSpec)
				if len(vs.Values) > 0 {
					last = vs.Values
				}
				for i, n := range vs.Names {
					if i < len(last) {
						into[n.Name] = constSpec{f: f, value: last[i]}
					}
				}
			}
		}
	}
	return d
}

// importsOf fills in the imports of f, once the packages it imports are
// known by name.
func (k *keyNames) importsOf(f *keyFile) {
	if f.resolved {
		return
	}
	f.resolved = true
	cfg := k.s.in.Config
	for _, spec := range f.file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		dir, ok := cfg.PackageDir(importPath)
		if !ok {
			continue
		}
		name := ""
		if spec.Name != nil {
			name = spec.Name.Name
		}
		switch name {
		case "_":
			continue
		case ".":
			f.dots = append(f.dots, dir)
			continue
		case "":
			name = k.dir(dir, false).name
			if name == "" {
				name = path.Base(dir)
			}
		}
		f.imports[name] = dir
	}
}

// value returns the string value of the constant name of the package d,
// a test file's constant first where test is set.
func (k *keyNames) value(d *keyDir, name string, test bool, depth int) (string, bool) {
	spec, ok := d.consts[name]
	if test {
		if t, found := d.testConsts[name]; found {
			spec, ok = t, true
		}
	}
	if !ok || depth > 64 {
		return "", false
	}
	if !spec.f.test {
		if v, done := d.values[name]; done {
			return v.text, v.ok
		}
	}
	text, isString := k.eval(d, spec.f, spec.value, depth+1)
	if !spec.f.test {
		d.values[name] = constValue{text: text, ok: isString}
	}
	return text, isString
}

// eval returns the value of a constant expression of a string: a literal,
// a sum of them, a constant, or a conversion of one.
func (k *keyNames) eval(d *keyDir, f *keyFile, e ast.Expr, depth int) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		text, err := strconv.Unquote(e.Value)
		return text, err == nil
	case *ast.ParenExpr:
		return k.eval(d, f, e.X, depth)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		x, ok := k.eval(d, f, e.X, depth)
		if !ok {
			return "", false
		}
		y, ok := k.eval(d, f, e.Y, depth)
		return x + y, ok
	case *ast.CallExpr:
		if len(e.Args) != 1 {
			return "", false
		}
		return k.eval(d, f, e.Args[0], depth)
	case *ast.Ident:
		if text, ok := k.value(d, e.Name, f.test, depth); ok {
			return text, true
		}
		k.importsOf(f)
		for _, dot := range f.dots {
			if text, ok := k.value(k.dir(dot, false), e.Name, false, depth); ok {
				return text, true
			}
		}
	case *ast.SelectorExpr:
		x, ok := e.X.(*ast.Ident)
		if !ok {
			return "", false
		}
		k.importsOf(f)
		if dir, ok := f.imports[x.Name]; ok {
			return k.value(k.dir(dir, false), e.Sel.Name, false, depth)
		}
	}
	return "", false
}

// holdersOf returns the package-level variables of d whose initialisers
// name a key, followed from one to another.
func (k *keyNames) holdersOf(d *keyDir) map[string]string {
	if d.done || d.holders != nil {
		// A package being read already: Go has no cycle of imports, so
		// this is the package asking for its own, which grow below.
		return d.holders
	}
	d.holders = map[string]string{}
	for grew := true; grew; {
		grew = false
		for _, f := range d.files {
			if f.test {
				continue
			}
			for _, decl := range f.file.Decls {
				gen, ok := decl.(*ast.GenDecl)
				if !ok || gen.Tok != token.VAR {
					continue
				}
				for _, spec := range gen.Specs {
					vs := spec.(*ast.ValueSpec)
					for _, value := range vs.Values {
						_, key, ok := k.namedIn(d, f, value)
						if !ok {
							continue
						}
						for _, n := range vs.Names {
							if _, known := d.holders[n.Name]; !known && n.Name != "_" {
								d.holders[n.Name] = key
								grew = true
							}
						}
					}
				}
			}
		}
	}
	d.done = true
	return d.holders
}

// namedIn returns the first key node names, quoted, with how it names it,
// and whether it names one: as a string literal, a constant whose value it
// is, or a variable that holds one.
func (k *keyNames) namedIn(d *keyDir, f *keyFile, node ast.Node) (how, key string, named bool) {
	var visit func(ast.Node) bool
	visit = func(n ast.Node) bool {
		if named {
			return false
		}
		switch n := n.(type) {
		case *ast.BasicLit:
			if n.Kind == token.STRING {
				if text, err := strconv.Unquote(n.Value); err == nil && k.keys[text] {
					key = strconv.Quote(text)
					how, named = key, true
				}
			}
		case *ast.GenDecl:
			// A constant of the function's own.
			if n.Tok != token.CONST {
				return true
			}
			for _, spec := range n.Specs {
				for _, value := range spec.(*ast.ValueSpec).Values {
					if text, ok := k.eval(d, f, value, 0); ok && k.keys[text] {
						key = strconv.Quote(text)
						how, named = key, true
					}
				}
			}
		case *ast.SelectorExpr:
			x, ok := n.X.(*ast.Ident)
			if !ok {
				return true
			}
			k.importsOf(f)
			dir, ok := f.imports[x.Name]
			if !ok {
				// A field or a method: only what it is taken from may
				// name a key.
				ast.Inspect(n.X, visit)
				return false
			}
			if held, ok := k.member(k.dir(dir, false), n.Sel.Name, false); ok {
				key = held
				how, named = dir+"."+n.Sel.Name+", which holds "+held, true
			}
			return false
		case *ast.Ident:
			if held, ok := k.member(d, n.Name, f.test); ok {
				key = held
				how, named = n.Name+", which holds "+held, true
				return false
			}
			k.importsOf(f)
			for _, dot := range f.dots {
				if held, ok := k.member(k.dir(dot, false), n.Name, false); ok {
					key = held
					how, named = dot+"."+n.Name+", which holds "+held, true
					return false
				}
			}
		}
		return true
	}
	ast.Inspect(node, visit)
	return how, key, named
}

// member returns the key a constant or a holder of d named name holds.
func (k *keyNames) member(d *keyDir, name string, test bool) (string, bool) {
	if text, ok := k.value(d, name, test, 0); ok && k.keys[text] {
		return strconv.Quote(text), true
	}
	if key, ok := k.holdersOf(d)[name]; ok {
		return key, true
	}
	return "", false
}
