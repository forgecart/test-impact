// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"cmp"
	"encoding/json"
	"go/ast"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Keyed embedded files. A package that embeds a directory of data often
// embeds many files of one shape: a JSON object whose keys the code names,
// such as the texts of messages by their identifier or the declarations of
// errors by their code, one file for each part of the program. One reader
// reads them all (the //go:embed rule), and most tests execute it, while a
// test can only see the value of a key that it asks for, and whether the
// file has it. Where the config lists the file (KeyedEmbed), a key whose
// value changed, one that came and one that went reach, among the tests that
// executed a reader of the variable, only those that may have asked for the
// key:
//
//   - the tests of the embedding package itself, which hold the files to
//     their rules: a file the reader refuses fails every test that reads
//     it, and these first (unheld);
//   - the tests that executed a function whose body names the key: as a
//     string literal, as a Go string constant whose value it is (followed
//     through other constants, the packages the file imports among them), or
//     as a package-level variable whose initialiser names it (followed the
//     same way); a function literal of such a variable is its file's
//     VarsFunc. A function of the tree that the map does not hold stands
//     for every function of its package, unless the change itself adds it
//     (addedHere), and so does one a test executes in one run and not in
//     another (markFunc); an init function, or an initialiser that calls,
//     stands for every test whose binary links the package;
//   - the tests that executed one of KeyedEmbed.Every: the functions that
//     read, list or count every key, or read a key named by a text made at
//     run time;
//   - the tests of a package whose test files name the key, the same way;
//   - where a package that came after the map's commit names the key, the
//     tests whose record is older than the code they run (namedSince).
//
// What named a key that went may have gone with it: the functions and the
// test files are read for it at the map's commit too.
//
// The keys are those of the file's outermost object, and a value may be any
// JSON: whatever differs in it is the change of its key. A function whose
// result depends on keys that neither it nor its caller names, by their
// number, by what their values hold or by a value that refers to another
// key, is for the config to name in Every: the source does not tell it from
// one that reads the key it is handed.
//
// Every test that executed a reader is picked instead, as the //go:embed
// rule picks, when the file is not a JSON object at the map's commit or in
// the tree under test, or gives a key twice (which of its values counts is
// the reader's own affair); when nothing is known to hold the file to the
// reader's rules (unheld); when the map holds the package of a function of
// Every and not the function; and when a Go file that has to be read does
// not parse. A file that came or went as a whole is not judged by its keys,
// but as any embedded file is (pickEmbedded): its name came or went too,
// which a function that lists the files hands on and no key says.

// KeyedEmbed is a set of embedded files whose keys the code names
// (keyedEmbeds of the config).
type KeyedEmbed struct {
	// Paths are the patterns of the files.
	Paths []string
	// Every are the keys of the functions that read, list or count every
	// key of a file, hand on the file as it is, pick keys by what their
	// values hold, or read a key a text names that no constant holds.
	Every []string
	// Why says what the files are, and why a test sees no more of them
	// than the keys it asks for, for the reasons of the picks.
	Why string
}

// keyReach is what a changed keyed file reaches: the tests that may have
// asked for one of its changed keys, each with the first reason found.
type keyReach struct {
	// tests are the places of the tests, with their reason. spread are
	// those that may ask for one only because a test executes the function
	// that does in one run and not in another (RuleSometimes).
	tests, spread map[int]string
	// entry is the config's entry of the file, and names finds what names a
	// changed key in the tree under test; nil where no key changed.
	entry *KeyedEmbed
	names *keyNames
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
	// Two packages may embed one file: the tests that hold it to its rules
	// are each package's own.
	key := dir + " " + c.Path
	if r, ok := s.keyed[key]; ok {
		return r
	}
	if s.keyed == nil {
		s.keyed = map[string]*keyReach{}
	}
	r := s.readKeyReach(dir, c, entry)
	s.keyed[key] = r
	return r
}

// readKeyReach reads the keys that differ between the map's commit and the
// tree under test (a key whose value changed, one that came and one that
// went), and the tests that may have asked for them.
func (s *selection) readKeyReach(dir string, c Change, entry *KeyedEmbed) *keyReach {
	before, problem := objectKeys(s.in.Source.Old(c.Path))
	if problem != "" {
		return &keyReach{problem: "it " + problem + " at the map's commit"}
	}
	after, problem := objectKeys(s.in.Source.New(c.Path))
	if problem != "" {
		return &keyReach{problem: "it " + problem + " in the tree under test"}
	}
	for _, key := range entry.Every {
		// A map that holds the package's functions and not this one was
		// recorded before it came, moved or was renamed. One that holds
		// none of them is of tests that can execute none.
		file, _ := splitKey(key)
		if _, ok := s.ix.place[key]; !ok && len(s.ix.byDir[path.Dir(file)]) > 0 {
			return &keyReach{problem: "the map does not hold " + show(key) + ", which reads every key"}
		}
	}
	changed, went := map[string]bool{}, map[string]bool{}
	for k, v := range before {
		now, kept := after[k]
		if !kept {
			went[k] = true
		}
		if !kept || !bytes.Equal(v, now) {
			changed[k] = true
		}
	}
	for k := range after {
		if _, had := before[k]; !had {
			changed[k] = true
		}
	}
	r := &keyReach{tests: map[int]string{}, spread: map[int]string{}, entry: entry}
	byPackage := map[string][]int{}
	for at, t := range s.in.Map.Tests {
		byPackage[t.Package] = append(byPackage[t.Package], at)
	}
	r.mark(byPackage[dir], "is a test of "+dir+", which holds the files to its rules")
	if len(changed) == 0 {
		return r
	}
	now := &keyNames{s: s, keys: changed, dirs: map[string]*keyDir{}}
	r.names = now
	now.testFiles(byPackage, r)
	for _, key := range entry.Every {
		s.markFunc(r, key, entry.readsEvery())
	}
	now.functions(r)
	// What named a key that went may have gone with it: the constant that
	// held it, the function that named the constant.
	was := &keyNames{s: s, old: true, keys: went, dirs: map[string]*keyDir{}}
	if len(went) > 0 {
		was.testFiles(byPackage, r)
		was.functions(r)
	}
	for _, k := range []*keyNames{now, was} {
		if k.problem != "" {
			return &keyReach{problem: k.problem}
		}
	}
	return r
}

// readsEvery words, for a reason, what a function of Every does.
func (e *KeyedEmbed) readsEvery() string { return "can read every key (" + e.Why + ")" }

// mark notes that the tests may have asked for a changed key, and why.
func (r *keyReach) mark(tests []int, why string) { firstReason(r.tests, tests, why) }

// firstReason gives each of the tests that has none yet the reason why.
func firstReason(reasons map[int]string, tests []int, why string) {
	for _, at := range tests {
		if _, ok := reasons[at]; !ok {
			reasons[at] = why
		}
	}
}

// markFunc marks the tests that may execute the function key, which asks
// for a changed key as asks says it: those that executed it when recorded;
// every test that executed its package, where the map does not hold it and,
// apart (keyReach.spread), where a test executes it in one run and not in
// another; and those that lost a function of its package (Test.Lost), of
// which this may be the new name.
func (s *selection) markFunc(r *keyReach, key, asks string) {
	file, _ := splitKey(key)
	dir := path.Dir(file)
	at, held := s.ix.place[key]
	if held {
		r.mark(s.ix.byFunc[at], "executed "+show(key)+", which "+asks)
	} else {
		r.mark(s.funcsTests(s.ix.byDir[dir]), "executed the package "+dir+", whose "+show(key)+", which the map does not hold, "+asks)
	}
	if held && s.ix.sometimes[at] {
		firstReason(r.spread, s.funcsTests(s.ix.byDir[dir]), "executed the package "+dir+", and "+show(key)+", which a test executes in one run and not in another, "+asks)
	}
	r.mark(s.ix.lost[dir], "executed a function of "+dir+" the tree no longer has under that name, which may be "+show(key)+" now, which "+asks)
}

// unfollowed says why the tests that executed the function reader of the
// package in dir cannot be told apart by the keys of a file it reads
// (keyed); "" where they can, and where the config lists no such file.
func (s *selection) unfollowed(dir, reader string, keyed *keyReach) string {
	switch {
	case keyed == nil:
		return ""
	case keyed.problem != "":
		return keyed.problem
	}
	return s.unheld(dir, reader, keyed)
}

// unheld says why nothing is known to hold the files the package in dir
// embeds to the rules of the function reader, one that can read them; ""
// where something is, or where every test that executed the reader is
// reached all the same (KeyedEmbed.Every). A file the reader refuses, for a
// value that breaks its rules or for two keys that do not agree, fails
// every test that executed the reader, whichever key it asks for: only
// where a test of the package itself executes the reader, and so fails
// first, may the others be left to the keys they name.
//
// The map says what the tests of the module planned executed; a reader that
// a test executes in one run and not in another (Map.Sometimes) may be one
// the package's own test comes to only sometimes. Of a package of another
// module the map holds no test: that module's own plan picks them, and here
// the package's source says whether one of them comes to the reader, by
// name (testNames).
func (s *selection) unheld(dir, reader string, keyed *keyReach) string {
	if slices.Contains(keyed.entry.Every, reader) {
		return ""
	}
	if len(s.in.Tests[dir]) == 0 {
		if s.testNames(dir, reader) {
			return ""
		}
		return "the map holds no test of " + dir + ", and no test in its test files names it, which would hold the file to its rules"
	}
	place := s.ix.place[reader]
	if s.ix.sometimes[place] {
		return "a test executes it in one run and not in another, and no test of " + dir + " is known to execute it in every run, which would hold the file to its rules"
	}
	for _, at := range s.ix.byFunc[place] {
		if t := s.in.Map.Tests[at]; t.Package == dir && t.Passed && !t.Skipped && s.head[t.ID()] {
			return ""
		}
	}
	return "no test of " + dir + " executed it when recorded, which would hold the file to its rules"
}

// testNames reports whether a test of the package in dir, of those the
// gate's build holds, names the function reader of the package, directly
// or through other declarations of the package and of its test files.
func (s *selection) testNames(dir, reader string) bool {
	src := s.in.Source
	tests := src.TestFiles(dir)
	refs := newTestRefs()
	for _, file := range slices.Concat(src.GoFiles(dir), tests) {
		if parsed, ok := parseForEmbeds(file, src.New(file)); ok {
			for _, decl := range parsed.file.Decls {
				refs.add(file, decl)
			}
		}
	}
	refs.index()
	_, fn := splitKey(reader)
	reach := refs.reach([]changedDecl{{key: fn, triggers: []string{fn[strings.LastIndexByte(fn, '.')+1:]}}})
	for _, file := range tests {
		body := src.New(file)
		if !s.in.Config.Built(file, body) {
			continue
		}
		for _, name := range TestsOf(body) {
			for _, at := range refs.byName[name] {
				if _, ok := reach.next[at]; ok && refs.decls[at].test {
					return true
				}
			}
		}
	}
	return false
}

// testFiles marks the tests of each package with recorded tests one of
// whose test files names a key.
func (k *keyNames) testFiles(byPackage map[string][]int, r *keyReach) {
	for _, p := range slices.Sorted(maps.Keys(byPackage)) {
		d := k.dir(p, true)
		for _, f := range d.files {
			if !f.test {
				continue
			}
			if key, _, ok := k.namedIn(d, f, f.file); ok {
				r.mark(byPackage[p], "a test file of its package, "+f.path+", "+k.names()+key)
				break
			}
		}
	}
}

// functions marks the tests that may execute a function that names a key,
// or whose binary runs one as it starts, of every package the map holds a
// function of.
func (k *keyNames) functions(r *keyReach) {
	s := k.s
	for _, p := range slices.Sorted(maps.Keys(s.ix.byDir)) {
		k.namers(p, func(key, named string) {
			if _, held := s.ix.place[key]; held || !s.addedHere(key) {
				s.markFunc(r, key, k.names()+named)
			}
		}, func(what, named string) {
			r.mark(s.ix.linkers[p], "links "+p+", whose "+what+" "+k.names()+named+" when every process that links the package starts")
		})
	}
}

// namedSince says, of a keyed file, what asks for a changed key of it in a
// package that came after the map's commit (came, by directory), or may; ""
// for nothing. Such a package is code no record knows: a test whose code
// changed since may ask for the key through it (stale).
func (s *selection) namedSince(file string, came map[string]bool) string {
	const since = ", in a package that came after the map's commit, "
	for _, of := range sortedKeys(mapKeys(s.keyed)) {
		r := s.keyed[of]
		if r.names == nil || !strings.HasSuffix(of, " "+file) {
			continue
		}
		asks := ""
		for _, p := range sortedKeys(came) {
			r.names.namers(p, func(key, named string) {
				asks = cmp.Or(asks, "of which "+show(key)+since+"names "+named)
			}, func(what, named string) {
				asks = cmp.Or(asks, "of which the "+what+since+"names "+named)
			})
			for _, key := range r.entry.Every {
				if of, _ := splitKey(key); path.Dir(of) == p {
					asks = cmp.Or(asks, "of which "+show(key)+since+r.entry.readsEvery())
				}
			}
			if r.names.problem != "" {
				asks = cmp.Or(asks, "and "+r.names.problem+since+"and may name a key of it")
			}
		}
		if asks != "" {
			return asks
		}
	}
	return ""
}

// names words, for a reason, that code names a key, and in which tree.
func (k *keyNames) names() string {
	if k.old {
		return "at the map's commit names "
	}
	return "names "
}

// namers calls byName for each function of the package in p whose body
// names a key, with its key in the map and how it names it (VarsFunc for a
// function literal of a package-level variable), and atStart for what names
// one as every process that links the package starts: an init function, and
// an initialiser that calls.
func (k *keyNames) namers(p string, byName, atStart func(what, named string)) {
	d := k.dir(p, false)
	for _, f := range d.files {
		if f.test {
			continue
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
				byName(FuncKey(f.path, funcName(decl)), named)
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
							byName(FuncKey(f.path, VarsFunc), named)
						}
					}
				}
			}
		}
	}
}

// addedHere reports whether the change itself added the function key. No
// recorded test executed such a function, and one comes to it only through
// code that changed with it, which its own rule judges. One that a landing
// added since the map's commit is not: a record older than the landing may
// lack its caller too. Where the change edits a file a landing changed as
// well, and what each did to it cannot be told apart (landedOf), it reports
// false.
func (s *selection) addedHere(key string) bool {
	file, fn := splitKey(key)
	of := func(c Change) bool { return c.Path == file }
	at := slices.IndexFunc(s.in.Changes, of)
	if at < 0 {
		return false
	}
	var base *goFile
	if slices.ContainsFunc(s.in.Since, of) {
		l := s.landedOf(file)
		if l == nil {
			return false
		}
		base = l.file
	} else if s.in.Changes[at].Status == 'A' {
		// Its function literals too.
		return true
	}
	return slices.Contains(diffGo(s.in.Source.Old(file), s.in.Source.New(file), nil, nil, base).Added, fn)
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

// keyNames finds where the Go source of one tree names one of keys: the
// packages are read as asked for, each once.
type keyNames struct {
	s *selection
	// old is set for the tree of the map's commit, and not for the tree
	// under test.
	old  bool
	keys map[string]bool
	dirs map[string]*keyDir
	// problem is the first problem of a package read.
	problem string
}

// keyDir is the source of one package: its files, its constants and
// variables, and which of them hold a key.
type keyDir struct {
	dir   string
	name  string
	files []*keyFile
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

// read returns a file as the tree has it, nil where it has none.
func (k *keyNames) read(file string) []byte {
	if k.old {
		return k.s.in.Source.Old(file)
	}
	return k.s.in.Source.New(file)
}

// files returns the Go files of the package in p, or its test files, that
// the tree may hold.
func (k *keyNames) files(p string, tests bool) []string {
	switch {
	case k.old:
		return k.s.filesAtMap(p, tests)
	case tests:
		return k.s.in.Source.TestFiles(p)
	}
	return k.s.in.Source.GoFiles(p)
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
			body := k.read(name)
			if body == nil && k.old {
				// It came since.
				continue
			}
			parsed, ok := parseForEmbeds(name, body)
			if !ok {
				if k.problem == "" {
					k.problem = name + " does not parse"
					if k.old {
						k.problem += " at the map's commit"
					}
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
	read(k.files(p, false), false)
	if tests {
		read(k.files(p, true), true)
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
