// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"cmp"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// A key that came to a keyed file, and the tests with an older record. Which
// test asks for a key is read off the functions its record holds (keyed.go).
// Where a landing has changed the code of a test since the map's commit, the
// test may ask through a function that stood already and that its record does
// not hold: a key that went reaches every such test that executed a reader of
// the file (keysSince). A key that came was not in the file when the code of the
// change's base was written, and that code sees it in two ways alone:
//
//   - through a function of KeyedEmbed.Every, which sees every key;
//   - by its name, which the code held before the file had the key: it asks
//     whether there is such a key, can do without it, or knows it from another
//     file of the set.
//
// So where all that a change does to a keyed file is to add keys, it reaches
// those of these tests alone whose test binary may hold such code. That is read
// by name off the tree under test, and errs wide. The binary may hold every
// package that it linked when the map was recorded, and every one that those
// import in any build. Of the test files of the test's own package only what the
// test comes to by name counts (testReaders).
//
// A test that breaks in one of these ways is left out:
//
//   - it comes, by a landing, to code that the change itself wrote or edited to
//     ask for the key. The rules of changed code judge that, and trust an older
//     record there, as they do for every change (stale);
//   - it reads the file by its name, or starts another program that sees the
//     key, and its record does not say so;
//   - it comes, by a landing, to a function of Every that runs without its name:
//     by reflection, in a template, by a //go:linkname directive, or as a method
//     that a library calls through an interface. Where a test whose record is
//     not older came to one so, no name is trusted (unnamed);
//   - it comes, by a landing, to a function that sees every key and that Every
//     does not list.

// addedKeys are the keys that a change adds to a keyed file to which it does
// nothing else, and what is known of the code that may see them.
type addedKeys struct {
	s     *selection
	entry *KeyedEmbed
	// now is the tree under test, by the keys that differ (keyReach.names), and
	// base the change's base, by the keys that the change adds.
	now, base *keyNames
	// every are the functions of Every by the name that code has for each:
	// "<package directory>.<name>", and ".<name>" for a method, whose type no
	// name shows.
	every map[string]string
	// before is namedBefore, code what sees says of a package, and binaries what
	// seenBy says of the tests of one: each is worked out once.
	before   func() string
	code     map[string]string
	binaries map[string]binarySight
}

// binarySight is how the tests of a package may see a key that came: all says
// why each of them may, and tests why a single one does, by its name.
type binarySight struct {
	all   string
	tests map[string]string
}

// addedTo returns the keys that the change adds to a keyed file, by what its
// base and the tree under test have in it; nil where the change does more to the
// file, and where no source reads the base.
func (s *selection) addedTo(base, after map[string][]byte, entry *KeyedEmbed, now *keyNames) *addedKeys {
	if _, ok := s.in.Source.(BaseSource); !ok {
		return nil
	}
	added := map[string]bool{}
	for key := range after {
		added[key] = true
	}
	for key, value := range base {
		if !bytes.Equal(value, after[key]) {
			return nil
		}
		delete(added, key)
	}
	atBase := s.namesOf(added, true)
	atBase.base = true
	a := &addedKeys{s: s, entry: entry, now: now, base: atBase, every: map[string]string{}, code: map[string]string{}, binaries: map[string]binarySight{}}
	a.before = sync.OnceValue(a.namedBefore)
	for _, key := range entry.Every {
		file, name := splitKey(key)
		dir := path.Dir(file)
		if _, method, ok := strings.Cut(name, "."); ok {
			dir, name = "", method
		}
		a.every[dir+"."+name] = key
	}
	return a
}

// askers returns those of the tests that may see one of the keys, each with the
// reason. older are all tests with a record older than the code they run, these
// among them.
func (a *addedKeys) askers(tests, older []int) map[int]string {
	asks := map[int]string{}
	for _, at := range tests {
		if why := a.seen(at); why != "" {
			asks[at] = why
		}
	}
	blind := a.unnamed(older)
	if blind = cmp.Or(blind, a.now.problem, a.base.problem); blind != "" {
		firstReason(asks, tests, "it may ask for that through a function its record does not hold, for "+blind)
	}
	return asks
}

// unnamed says why names do not show which code comes to a function of Every, ""
// where they do: the tree under test has none of that name, or a test whose
// record is as new as its code came to one, and no name shows how.
func (a *addedKeys) unnamed(older []int) string {
	ix := a.s.ix
	for _, key := range a.entry.Every {
		file, name := splitKey(key)
		declares := func(f *keyFile) bool {
			return slices.ContainsFunc(f.file.Decls, func(decl ast.Decl) bool {
				fn, ok := decl.(*ast.FuncDecl)
				return ok && funcName(fn) == name
			})
		}
		if !slices.ContainsFunc(a.now.dir(path.Dir(file), false).files, declares) {
			return "the tree under test has no " + show(key) + ", which " + a.entry.readsEvery()
		}
		place, held := ix.place[key]
		if !held {
			continue
		}
		// This function alone: a test may name another.
		one := a.s.addedTo(nil, nil, &KeyedEmbed{Every: []string{key}, Why: a.entry.Why}, a.now)
		for _, at := range ix.byFunc[place] {
			if a.s.held[at] && !slices.Contains(older, at) && one.seen(at) == "" {
				return "no name shows how " + a.s.in.Map.Tests[at].ID() + " came to " + show(key) + ", which " + a.entry.readsEvery()
			}
		}
	}
	return ""
}

// seen says why the test at place at may see one of the keys, "" for no reason.
func (a *addedKeys) seen(at int) string {
	t := a.s.in.Map.Tests[at]
	by := a.seenBy(t.Package)
	return cmp.Or(by.all, by.tests[t.Name])
}

// seenBy says how the tests of the package in dir may see one of the keys.
func (a *addedKeys) seenBy(dir string) binarySight {
	by, ok := a.binaries[dir]
	if ok {
		return by
	}
	by = a.seenByTests(dir)
	for _, p := range a.links(dir) {
		if why := a.sees(p); why != "" && by.all == "" {
			by.all = "its test binary may hold " + why
		}
	}
	a.binaries[dir] = by
	return by
}

// links returns the directories of the workspace's packages that the test binary
// of the package in dir may hold: those that it linked when the map was
// recorded, and those that these import in the tree under test, in any build,
// directly or through others.
func (a *addedKeys) links(dir string) []string {
	return a.s.ix.closure(dir, func(p string) []string {
		var dirs []string
		if p == dir {
			for importPath := range a.s.ix.linked[dir] {
				// The external test package of dir, which the map lists beside the
				// packages, is no directory: its files are among those of dir.
				if linked, ok := a.s.in.Config.PackageDir(importPath); ok && linked != dir+"_test" {
					dirs = append(dirs, linked)
				}
			}
		}
		for _, f := range a.now.dir(p, p == dir).files {
			// No other binary holds the test files of a package.
			if f.test && p != dir {
				continue
			}
			for _, spec := range f.file.Imports {
				importPath, err := strconv.Unquote(spec.Path.Value)
				if imported, ok := a.s.in.Config.PackageDir(importPath); ok && err == nil {
					dirs = append(dirs, imported)
				}
			}
		}
		if a.unread(p) {
			dirs = append(dirs, a.s.in.Map.Packages[p].Imports...)
		}
		return dirs
	})
}

// unread reports whether the tree under test does not hold the code of the
// package in dir, which is generated before the tests are built. A directory
// that holds nothing but test files, and of which the map knows no function, has
// none.
func (a *addedKeys) unread(dir string) bool {
	src := a.s.in.Source
	return a.s.in.Config.GeneratedDir(dir) || len(src.GoFiles(dir)) == 0 && (len(src.TestFiles(dir)) == 0 || len(a.s.ix.byDir[dir]) > 0)
}

// sees says which code of the package in dir, its test files left out, may see
// one of the keys, "" for none.
func (a *addedKeys) sees(dir string) string {
	if why, ok := a.code[dir]; ok {
		return why
	}
	why := ""
	d := a.now.dir(dir, false)
	for _, f := range d.files {
		if f.test {
			continue
		}
		for _, use := range a.uses(d, f) {
			why = cmp.Or(why, f.path+" "+use.decl+", which uses "+show(use.every)+", which "+a.entry.readsEvery())
		}
	}
	if why == "" && a.unread(dir) {
		why = a.seesUnread(dir)
	}
	if why == "" && a.now.named[dir] && a.before() != "" {
		why = dir + ", which names a key of it, as code did before the file had the key: " + a.before()
	}
	a.code[dir] = why
	return why
}

// seesUnread is sees for a package whose code the tree under test does not hold
// (unread): it may use whatever it linked when the map was recorded.
func (a *addedKeys) seesUnread(dir string) string {
	const generated = ", whose code the tree under test does not hold, and which "
	packages := a.s.in.Map.Packages
	if _, known := packages[dir]; !known {
		return dir + generated + "the map does not know"
	}
	linked := a.s.ix.closure(dir, func(p string) []string { return packages[p].Imports })
	for _, key := range a.entry.Every {
		if file, _ := splitKey(key); slices.Contains(linked, path.Dir(file)) {
			return dir + generated + "links " + show(key) + ", which " + a.entry.readsEvery()
		}
	}
	return ""
}

// namedBefore says where the code of the change's base names one of the keys, ""
// for nowhere. It is looked for in the packages that name a key of the file in
// the tree under test, and in those with code that the change touches: what named
// the key there may stand in one of the others now.
func (a *addedKeys) namedBefore() string {
	if len(a.base.keys) == 0 {
		return ""
	}
	packages := maps.Clone(a.now.named)
	for _, c := range a.s.in.Changes {
		if strings.HasSuffix(c.Path, ".go") {
			packages[path.Dir(c.Path)] = true
		}
	}
	before := ""
	for _, p := range sortedKeys(packages) {
		a.base.namers(p, func(key, named string) {
			before = cmp.Or(before, show(key)+" "+a.base.names()+named)
		}, func(file, what, named string) {
			before = cmp.Or(before, "the "+what+" in "+file+" "+a.base.names()+named)
		})
	}
	return before
}

// seenByTests is seenBy for what the test files of the package in dir hold.
func (a *addedKeys) seenByTests(dir string) binarySight {
	d := a.now.dir(dir, true)
	uses := map[string]string{}
	for _, f := range d.files {
		if !f.test {
			continue
		}
		for _, use := range a.uses(d, f) {
			uses[FuncKey(f.path, use.decl)] = use.every
		}
	}
	if len(uses) == 0 {
		return binarySight{}
	}
	src, refs := a.s.testSourceOf(dir)
	if src.testProblem != "" {
		return binarySight{all: "a test file of its package uses a function that " + a.entry.readsEvery() + ", and " + src.testProblem}
	}
	reach := testReach{next: map[int]int{}, changed: map[int]changedDecl{}}
	var queue []int
	for at, decl := range refs.decls {
		if key, ok := uses[FuncKey(decl.file, decl.key)]; ok {
			reach.next[at], reach.changed[at] = -1, changedDecl{key: show(key)}
			queue = append(queue, at)
		}
	}
	readers, why := a.s.testReaders(dir, refs.follow(reach, queue), "uses a function that "+a.entry.readsEvery(), ", which "+a.entry.readsEvery())
	by := binarySight{all: why, tests: map[string]string{}}
	for _, r := range readers {
		by.tests[r.test] = "it " + r.way
	}
	return by
}

// everyUse is a declaration that uses a function of Every.
type everyUse struct{ decl, every string }

// uses returns the declarations of the file f of the package d that use a
// function of Every: functions by their body, and package-level variables by
// their initialiser. A function of Every is none of them: what comes to it names
// it.
func (a *addedKeys) uses(d *keyDir, f *keyFile) []everyUse {
	var uses []everyUse
	for _, decl := range f.file.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			name := funcName(decl)
			if decl.Body == nil || slices.Contains(a.entry.Every, FuncKey(f.path, name)) {
				continue
			}
			if key := a.used(d, f, decl, decl.Body); key != "" {
				uses = append(uses, everyUse{name, key})
			}
		case *ast.GenDecl:
			if decl.Tok != token.VAR {
				continue
			}
			for _, spec := range decl.Specs {
				vs := spec.(*ast.ValueSpec)
				for _, value := range vs.Values {
					if key := a.used(d, f, vs, value); key != "" {
						for _, name := range vs.Names {
							uses = append(uses, everyUse{name.Name, key})
						}
					}
				}
			}
		}
	}
	return uses
}

// used returns the function of Every that node, a part of the declaration decl
// of the file f of the package d, names, to call it or to hand it on, "" for
// none. A method is found by its name alone, on whatever stands before it but a
// package that the file imports and a value that has a field of that name
// (fieldOf). The name before the colon in a composite literal is that of a field
// or of a constant.
func (a *addedKeys) used(d *keyDir, f *keyFile, decl, node ast.Node) string {
	a.now.importsOf(f)
	scope := newInitScope(f.file.Imports, a.s.resolver(d.dir, false), nilConversions{})
	found := ""
	var visit func(ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.KeyValueExpr:
			if _, name := n.Key.(*ast.Ident); name {
				ast.Inspect(n.Value, visit)
				return false
			}
		case *ast.SelectorExpr:
			ast.Inspect(n.X, visit)
			x, name := n.X.(*ast.Ident)
			if name {
				for _, dir := range f.imports[x.Name] {
					found = cmp.Or(found, a.every[dir+"."+n.Sel.Name])
				}
			}
			method := a.every["."+n.Sel.Name]
			if method != "" && name && (scope.packageName(x.Name) && !hides(decl, x.Name) || d.fieldOf(f, decl, x.Name, n.Sel.Name)) {
				method = ""
			}
			found = cmp.Or(found, method)
			return false
		case *ast.Ident:
			for _, dir := range slices.Concat(f.dots, []string{d.dir}) {
				found = cmp.Or(found, a.every[dir+"."+n.Name])
			}
		}
		return found == ""
	}
	ast.Inspect(node, visit)
	return found
}

// fieldOf reports whether x.name in the declaration decl of the file f can only be
// a field: x is a parameter or the receiver of a function without type parameters
// whose body does not hide it, and each declaration of its type in the package is
// a struct type with a field of that name, which leaves no room for a method of it.
func (d *keyDir) fieldOf(f *keyFile, decl ast.Node, x, name string) bool {
	fn, ok := decl.(*ast.FuncDecl)
	if !ok || fn.Type.TypeParams != nil || hides(fn.Body, x) {
		return false
	}
	if fn.Recv != nil && strings.Contains(types.ExprString(fn.Recv.List[0].Type), "[") {
		return false
	}
	named := func(fields *ast.FieldList, name string) *ast.Field {
		if fields != nil {
			for _, field := range fields.List {
				if slices.ContainsFunc(field.Names, func(id *ast.Ident) bool { return id.Name == name }) {
					return field
				}
			}
		}
		return nil
	}
	value := cmp.Or(named(fn.Recv, x), named(fn.Type.Params, x))
	if value == nil {
		return false
	}
	found := false
	for _, of := range d.files {
		if of.file.Name.Name != f.file.Name.Name {
			continue
		}
		for _, decl := range of.file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				t := spec.(*ast.TypeSpec)
				if t.Name.Name != typeName(value.Type) {
					continue
				}
				fields, ok := t.Type.(*ast.StructType)
				if !ok || named(fields.Fields, name) == nil {
					return false
				}
				found = true
			}
		}
	}
	return found
}
