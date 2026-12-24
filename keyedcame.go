// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"cmp"
	"go/ast"
	"path"
	"slices"
	"strings"
)

// A key that came to a keyed file, and the tests with a record older than their
// code (keysSince). Code sees a key that the file did not have in two ways alone:
// through a function that sees every key (KeyedEmbed.Every), and by its name. So
// where all that a change does to the file is to add keys, such a test runs only
// where its binary may hold code that uses such a function, or that names a key
// that came. That is read by name off the tree under test, every file of every
// build, and errs wide. Of the test files of the test's own package only what the
// test comes to by name counts (testReaders).
//
// A test that breaks in one of these ways is left out. A landing has it come to a
// function of Every that runs without its name (unnamed), or to one that sees
// every key and that Every does not list, as one that makes the names of keys at
// run time. Or it reads the file by its name, or starts another program that sees
// the key, and its record does not say so.

// onlyAdds reports whether all the change does to a keyed file is to add keys, by
// what its base and the tree under test have in it; false where no source reads
// the base.
func (s *selection) onlyAdds(base, after map[string][]byte) bool {
	if _, ok := s.in.Source.(BaseSource); !ok {
		return false
	}
	for key, value := range base {
		if !bytes.Equal(value, after[key]) {
			return false
		}
	}
	return true
}

// newKeySeen says how the test at place at may see a key that came to the file of
// r, which of names, "" for no way.
func (s *selection) newKeySeen(of string, r *keyReach, at int) string {
	for _, key := range r.entry.Every {
		if why := s.comesTo(r.entry, key, at); why != "" {
			return why
		}
	}
	for _, p := range s.mayLink(s.in.Map.Tests[at].Package) {
		why := once(s, "names a new key of "+of, Change{Path: p}, func() string {
			why := ""
			r.names.namers(p, func(key, named string) { why = cmp.Or(why, show(key)+", which names "+named) },
				func(file, what, named string) { why = cmp.Or(why, "the "+what+" in "+file+", which names "+named) })
			return why
		})
		if why != "" {
			return "its test binary may hold " + why
		}
	}
	return ""
}

// unnamed says why names do not show which code comes to a function of Every, ""
// where they do: the tree under test has none of that name, or a test whose record
// is as new as its code, for it is none of older, came to one, and no name shows
// how: by reflection, in a template, or as a method that a library calls.
func (s *selection) unnamed(entry *KeyedEmbed, older []int) string {
	for _, key := range entry.Every {
		file, name := splitKey(key)
		if !slices.Contains(ParseFuncs(s.in.Source.New(file)).Names(), name) {
			return "the tree under test has no " + show(key) + ", which " + entry.readsEvery()
		}
		place, held := s.ix.place[key]
		if !held {
			continue
		}
		for _, at := range s.ix.byFunc[place] {
			if s.held[at] && !slices.Contains(older, at) && s.comesTo(entry, key, at) == "" {
				return "no name shows how " + s.in.Map.Tests[at].ID() + " came to " + show(key) + ", which " + entry.readsEvery()
			}
		}
	}
	return ""
}

// comesTo says how the test at place at may come to the function key of Every, ""
// for no way: through the test files of its package, or through any other code that
// its binary may hold.
func (s *selection) comesTo(entry *KeyedEmbed, key string, at int) string {
	t := s.in.Map.Tests[at]
	// ways are those of the package's tests, by name, and "" is the way of them all.
	ways := once(s, "comes to "+key+" of "+strings.Join(entry.Every, " "), Change{Path: t.Package}, func() map[string]string {
		ways, inTests := map[string]string{}, map[string]bool{}
		file, _ := splitKey(key)
		for _, p := range s.mayLink(t.Package) {
			if s.notInTree(p) && s.mayImport(p, path.Dir(file)) {
				ways[""] = cmp.Or(ways[""], "its test binary may hold "+p+", whose code the tree under test does not hold, and which may link "+show(key))
			}
			for _, use := range s.usesEvery(entry, key, p) {
				if file, _ := splitKey(use); !strings.HasSuffix(file, "_test.go") {
					ways[""] = cmp.Or(ways[""], "its test binary may hold "+show(use)+", which uses "+show(key))
				} else if p == t.Package {
					inTests[use] = true
				}
			}
		}
		if ways[""] != "" || len(inTests) == 0 {
			return ways
		}
		src, refs := s.testSourceOf(t.Package)
		reach, queue := testReach{next: map[int]int{}, changed: map[int]changedDecl{}}, []int{}
		for at, d := range refs.decls {
			if inTests[FuncKey(d.file, d.key)] {
				reach.next[at], reach.changed[at] = -1, changedDecl{key: show(key)}
				queue = append(queue, at)
			}
		}
		readers, why := s.testReaders(t.Package, refs.follow(reach, queue), "uses "+show(key), "")
		if why = cmp.Or(src.testProblem, why); why != "" {
			ways[""] = "a test file of its package uses " + show(key) + ", and " + why
		}
		for _, r := range readers {
			ways[r.test] = "it " + r.way
		}
		return ways
	})
	if why := cmp.Or(ways[""], ways[t.Name]); why != "" {
		return why + ", which " + entry.readsEvery()
	}
	return ""
}

// mayLink returns the directories of the workspace's packages that the test binary
// of the package in dir may hold: those that it linked when the map was recorded,
// and those that these import in the tree under test, in any build. What a package
// imports that is not in the tree (notInTree) the map says.
func (s *selection) mayLink(dir string) []string {
	return once(s, "may link", Change{Path: dir}, func() []string {
		return s.ix.closure(dir, func(p string) []string {
			files, imported := s.in.Source.GoFiles(p), map[string]bool{}
			if p == dir {
				files = slices.Concat(files, s.in.Source.TestFiles(p))
				for importPath := range s.ix.linked[dir] {
					imported[importPath] = true
				}
				// The map lists the external test package beside the packages: it is
				// no directory, and its files are among those of dir.
				delete(imported, s.in.Config.ImportPath(dir)+"_test")
			}
			for _, file := range files {
				specs, _ := importSpecs(s.in.Source.New(file))
				for _, spec := range specs {
					imported[spec.path] = true
				}
			}
			var dirs []string
			if s.notInTree(p) {
				dirs = append(dirs, s.in.Map.Packages[p].Imports...)
			}
			for importPath := range imported {
				if inner, ok := s.in.Config.PackageDir(importPath); ok {
					dirs = append(dirs, inner)
				}
			}
			return dirs
		})
	})
}

// notInTree reports whether the tree under test does not hold the code of the
// package in dir, which is generated before the tests are built. A directory that
// holds nothing but test files, and of which the map knows no function, has none.
func (s *selection) notInTree(dir string) bool {
	src := s.in.Source
	return s.in.Config.GeneratedDir(dir) || len(src.GoFiles(dir)) == 0 && (len(src.TestFiles(dir)) == 0 || len(s.ix.byDir[dir]) > 0)
}

// mayImport reports whether the package in dir imported the one in inner when the
// map was recorded, directly or through others; true for one that the map does not
// know.
func (s *selection) mayImport(dir, inner string) bool {
	packages := s.in.Map.Packages
	_, known := packages[dir]
	return !known || slices.Contains(s.ix.closure(dir, func(p string) []string { return packages[p].Imports }), inner)
}

// usesEvery returns the declarations of the package in p that use the function key
// of Every, by their file and name (usersIn). The functions of Every are none of
// them: what comes to one names it.
func (s *selection) usesEvery(entry *KeyedEmbed, key, p string) []string {
	file, name := splitKey(key)
	dir := path.Dir(file)
	b := batch{dir: dir, pkg: cmp.Or(s.clauseOf(dir, false), path.Base(dir)), names: map[string]bool{name: true}}
	_, method, isMethod := strings.Cut(name, ".")
	if isMethod {
		b.names, b.members = nil, map[string]bool{method: true}
	}
	var found []string
	for _, in := range s.usersIn(p, b, b.asks(), b.names, b.members) {
		for _, decl := range slices.Concat(in.uses.Funcs, in.uses.Decls) {
			if use := FuncKey(in.file, decl); !slices.Contains(entry.Every, use) && !(isMethod && s.onlyField(in.file, decl, method)) {
				found = append(found, use)
			}
		}
	}
	return found
}

// onlyField reports whether, in a declaration of a file, the name of a method stands
// for a field alone: before the colon in a composite literal, or after a dot on a
// parameter or a receiver whose type is a struct type that the file declares with a
// field of that name, which leaves no room for a method of it.
func (s *selection) onlyField(file, decl, name string) bool {
	parsed, _ := parseForEmbeds(file, s.in.Source.New(file))
	only := true
	for _, d := range parsed.file.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && funcName(fn) != decl {
			continue
		}
		ast.Inspect(d, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
				only = only && fieldOf(sel.X, name)
			}
			return only
		})
	}
	return only
}

// fieldOf reports whether x is a parameter or a receiver of such a struct type. The
// parser says what a name of the file stands for (ast.Object).
func fieldOf(x ast.Expr, name string) bool {
	decl := func(e ast.Expr) any {
		if star, ok := e.(*ast.StarExpr); ok {
			e = star.X
		}
		if id, ok := e.(*ast.Ident); ok && id.Obj != nil {
			return id.Obj.Decl
		}
		return nil
	}
	param, ok := decl(x).(*ast.Field)
	if !ok {
		return false
	}
	spec, ok := decl(param.Type).(*ast.TypeSpec)
	if !ok {
		return false
	}
	of, ok := spec.Type.(*ast.StructType)
	return ok && slices.ContainsFunc(of.Fields.List, func(f *ast.Field) bool {
		return slices.ContainsFunc(f.Names, func(id *ast.Ident) bool { return id.Name == name })
	})
}
