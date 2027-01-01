// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strings"
)

// A key that came to a keyed file, and the tests with a record older than their
// code (keysSince). Code sees a key that the file did not have in two ways alone:
// through a function that sees every key (KeyedEmbed.Every), and by its name. So
// where a change takes no key away from the file, such a test runs only where one of
// its processes, its test binary or a program that it started when it was recorded,
// may hold code that uses such a function, or that names a key that the change adds
// or edits (newKeySeen). That is read by name off the tree under test, every file of
// every build, and errs wide. Of the test files of the test's own package only what
// the test comes to by name counts (testReaders). What a program holds that the test
// starts since a landing nothing says: where its code may start one now, it runs
// (startsNow).
//
// A test that breaks in one of these ways is left out. A landing has it come to a
// function of Every that runs without its name, and no recorded test did (unnamed),
// or to one that sees every key and that Every does not list, as one that makes the
// names of keys at run time. Or it reads the file by its name, or has a program run
// that its own code is not seen to start (startsNow), and its record does not say so.

// newKeySeen says how the test at place at may see a key that came to the file of
// r, which of names, "" for no way: through code that one of its processes may hold
// and that uses a function of Every, names the key, or does not parse, or by another
// program that it may start now.
func (s *selection) newKeySeen(of string, r *keyReach, at int) string {
	for _, key := range r.entry.Every {
		// What comes to another function of Every names that one.
		if why := s.comesTo(key, at, func(use everyUse) bool { return !slices.Contains(r.entry.Every, use.key) }); why != "" {
			return why + ", which " + r.entry.readsEvery()
		}
	}
	packages, which := s.heldBy(at)
	for _, p := range packages {
		why := once(s, "names a new key of "+of, Change{Path: p}, func() string {
			why := ""
			r.names.namers(p, func(key, named string) { why = cmp.Or(why, show(key)+", which names "+named) },
				func(file, what, named string) { why = cmp.Or(why, "the "+what+" in "+file+", which names "+named) })
			if broken := r.names.dir(p, false).broken; broken != "" {
				why = cmp.Or(why, broken+", which does not parse")
			}
			return why
		})
		if why != "" {
			return which + " may hold " + why
		}
	}
	if slices.Contains(s.programs()[at], "") {
		return "a program that it started when it was recorded may hold any code"
	}
	return s.startsNow(at)
}

// unnamed says why names do not show which code comes to a function of Every, ""
// where they do: no code can name it (everyName), or a recorded test came to it and
// executed nothing that names it, as by reflection, in a template, or where a library
// calls a method. A landing may have taken the name since: that is not told apart.
func (s *selection) unnamed(entry *KeyedEmbed) string {
	for _, key := range entry.Every {
		if _, called := s.everyName(key); called == "" {
			return "no code of the tree under test can name " + show(key) + ", which " + entry.readsEvery()
		}
		came, held := s.ix.place[key]
		if !held {
			continue
		}
		for _, at := range s.ix.byFunc[came] {
			// What is no function was read as the binary started.
			ran := func(use everyUse) bool {
				fn, held := s.ix.place[use.key]
				return !use.fn || use.key != key && held && slices.Contains(s.ix.byFunc[fn], at)
			}
			if s.held[at] && s.comesTo(key, at, ran) == "" {
				return "no name shows how " + s.in.Map.Tests[at].ID() + " came to " + show(key) + ", which " + entry.readsEvery()
			}
		}
	}
	return ""
}

// everyUse is a declaration that uses a function of Every, by its file and name,
// and whether it is a function itself.
type everyUse struct {
	key string
	fn  bool
}

// everyWays are the ways to a function of Every that the processes of a test may
// hold: uses are the declarations that use it, but for those of test files, and by
// says how else each test of the package may come to it, "" for all of them.
type everyWays struct {
	uses []everyUse
	by   map[string]string
}

// comesTo says how the test at place at may come to the function key of Every, ""
// for no way: through a declaration that uses it, where counts takes that, through
// code that the tree lacks, or through the test files of its package.
func (s *selection) comesTo(key string, at int, counts func(use everyUse) bool) string {
	t := s.in.Map.Tests[at]
	packages, which := s.heldBy(at)
	ways := once(s, "comes to "+key+" in "+which, Change{Path: t.Package}, func() everyWays {
		ways, inTests := everyWays{by: map[string]string{}}, map[string]bool{}
		file, _ := splitKey(key)
		for _, p := range packages {
			if s.notInTree(p) && s.mayImport(p, path.Dir(file)) {
				ways.by[""] = cmp.Or(ways.by[""], which+" may hold code of "+p+" that the tree under test does not hold, and that may use "+show(key))
			}
			for _, use := range s.everyUses(key, p) {
				if file, _ := splitKey(use.key); !strings.HasSuffix(file, "_test.go") {
					ways.uses = append(ways.uses, use)
				} else if p == t.Package {
					// No other binary holds the test files of a package.
					inTests[use.key] = true
				}
			}
		}
		if len(inTests) == 0 {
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
			ways.by[""] = "a test file of its package uses " + show(key) + ", and " + why
		}
		for _, r := range readers {
			ways.by[r.test] = "it " + r.way
		}
		return ways
	})
	for _, use := range ways.uses {
		if counts(use) {
			return which + " may hold " + show(use.key) + ", which uses " + show(key)
		}
	}
	return cmp.Or(ways.by[""], ways.by[t.Name])
}

// mayLink returns the directories of the workspace's packages that the test binary
// of the package in dir may hold: those that it linked when the map was recorded,
// and those that these import in the tree under test, in any build. What code
// imports that the tree does not hold (notInTree) the map says.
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

// mayHold reports whether a binary made of the package in dir, its test binary or a
// program, may hold the code of the one in inner: it may link it (mayLink), or a
// package of which neither the tree under test nor the map says what it imports.
func (s *selection) mayHold(dir, inner string) bool {
	links := s.mayLink(dir)
	if _, held := slices.BinarySearch(links, inner); held {
		return true
	}
	return once(s, "may link what no one knows", Change{Path: dir}, func() bool {
		return slices.ContainsFunc(links, func(p string) bool {
			_, known := s.in.Map.Packages[p]
			return !known && s.notInTree(p)
		})
	})
}

// mayRun reports whether the test at place at may run the code of the package in
// dir: in its test binary, or in a program that it started when it was recorded
// (programs). Whether it may start another now, startsNow says.
func (s *selection) mayRun(at int, dir string) bool {
	return s.mayHold(s.in.Map.Tests[at].Package, dir) ||
		slices.ContainsFunc(s.programs()[at], func(program string) bool { return program == "" || s.mayHold(program, dir) })
}

// heldBy returns the packages that the test binary of the test at place at may hold, and
// those that a program may that it started when it was recorded (programs), by
// directory, and says for a reason which of these processes there are.
func (s *selection) heldBy(at int) (packages []string, which string) {
	dir := s.in.Map.Tests[at].Package
	packages, which = s.mayLink(dir), "its test binary"
	for _, program := range s.programs()[at] {
		if program != "" {
			packages, which = slices.Concat(packages, s.mayLink(program)), which+" or the program "+program
		}
	}
	return packages, which
}

// programs returns the main packages of the programs that each test started when it
// was recorded, or the holder of its package did (Map.Holders), by the test's place:
// those of which it executed a function and that its own binary cannot hold. "" is
// one of them where the record shows no main package that explains all it executed
// elsewhere: such a program may hold any code. What a test lost of a package for
// functions alone that a test executes only sometimes (Test.LostSometimes) shows
// none at the level sometimes=function.
func (s *selection) programs() map[int][]string {
	which, narrow := "programs", s.narrowed(RuleSometimes, levelFunction)
	if narrow {
		which += " at " + levelFunction
	}
	return once(s, which, Change{}, func() map[int][]string {
		elsewhere := map[int][]string{}
		executed := func(at int, dir string) {
			if !s.mayHold(s.in.Map.Tests[at].Package, dir) && !slices.Contains(elsewhere[at], dir) {
				elsewhere[at] = append(elsewhere[at], dir)
			}
		}
		for _, dir := range sortedKeys(mapKeys(s.ix.byDir)) {
			for _, at := range s.ix.testsOf(dir) {
				executed(at, dir)
			}
		}
		held := map[string][]string{}
		for _, h := range s.in.Map.Holders {
			dirs := slices.Clone(h.Lost)
			for _, fn := range h.Executed {
				file, _ := splitKey(s.in.Map.Funcs[fn])
				dirs = append(dirs, path.Dir(file))
			}
			slices.Sort(dirs)
			held[h.Package] = slices.Compact(dirs)
		}
		for at, t := range s.in.Map.Tests {
			for _, dir := range t.Lost {
				if !narrow || t.lostForSure(dir) {
					executed(at, dir)
				}
			}
			for _, dir := range held[t.Package] {
				executed(at, dir)
			}
		}
		for at, dirs := range elsewhere {
			programs := slices.DeleteFunc(slices.Clone(dirs), func(dir string) bool { return s.clauseOf(dir, false) != "main" })
			if slices.ContainsFunc(dirs, func(dir string) bool {
				return !slices.ContainsFunc(programs, func(program string) bool { return s.mayHold(program, dir) })
			}) {
				programs = append(programs, "")
			}
			elsewhere[at] = programs
		}
		return elsewhere
	})
}

// notInTree reports whether the tree under test lacks code of the package in dir,
// which is generated before the tests are built: all of it, or a file that the map
// holds a function of and the map's commit did not have either.
func (s *selection) notInTree(dir string) bool {
	return s.in.Config.GeneratedDir(dir) || len(s.in.Source.GoFiles(dir))+len(s.in.Source.TestFiles(dir)) == 0 || s.generated(dir) != ""
}

// generated returns a file of the package in dir that the map holds a function of
// and that neither the tree under test nor the map's commit holds: it is generated
// before the tests are built. "" for none.
func (s *selection) generated(dir string) string {
	files := s.in.Source.GoFiles(dir)
	for _, at := range s.ix.byDir[dir] {
		if file, _ := splitKey(s.in.Map.Funcs[at]); !slices.Contains(files, file) && s.in.Source.Old(file) == nil {
			return file
		}
	}
	return ""
}

// mayImport reports whether the package in dir imported the one in inner when the
// map was recorded, directly or through others; true for one that the map does not
// know.
func (s *selection) mayImport(dir, inner string) bool {
	packages := s.in.Map.Packages
	_, known := packages[dir]
	return !known || slices.Contains(s.ix.closure(dir, func(p string) []string { return packages[p].Imports }), inner)
}

// everyName returns how code names the function key of Every: by called, in the
// package of b, whose name its file says, or for a method on any value. called is ""
// where no code can: the tree under test has no such function, or it is an init
// function or a function literal of a variable (VarsFunc).
func (s *selection) everyName(key string) (b batch, called string) {
	file, name := splitKey(key)
	parsed, _ := s.read.syntax.parse(s.in.Source.New(file))
	if name == "init" || !slices.ContainsFunc(parsed.Decls, func(d ast.Decl) bool {
		fn, ok := d.(*ast.FuncDecl)
		return ok && funcName(fn) == name
	}) {
		return b, ""
	}
	b = batch{dir: path.Dir(file), pkg: parsed.Name.Name, names: map[string]bool{name: true}}
	if _, method, ok := strings.Cut(name, "."); ok {
		b.names, b.members, name = nil, map[string]bool{method: true}, method
	}
	return b, name
}

// everyUses returns the declarations of the package in p that use the function key
// of Every (usersIn).
func (s *selection) everyUses(key, p string) []everyUse {
	return once(s, "uses "+key, Change{Path: p}, func() []everyUse {
		b, called := s.everyName(key)
		if p != b.dir && !ast.IsExported(called) {
			return nil
		}
		var found []everyUse
		for _, in := range s.usersIn(p, b, b.asks(), b.names, b.members) {
			for at, decl := range slices.Concat(in.uses.Funcs, in.uses.Decls) {
				if len(b.members) == 0 || !s.onlyField(in.file, decl, called) {
					found = append(found, everyUse{key: FuncKey(in.file, decl), fn: at < len(in.uses.Funcs)})
				}
			}
		}
		return found
	})
}

// onlyField reports whether, in a declaration of a file, the name of a method stands
// for a field alone: before the colon in a composite literal, or after a dot on a
// parameter or a receiver whose type is a struct type that the file declares with a
// field of that name, which leaves no room for a method of it.
func (s *selection) onlyField(file, decl, name string) bool {
	parsed, _ := parser.ParseFile(token.NewFileSet(), "", s.in.Source.New(file), 0)
	only := true
	for _, d := range parsed.Decls {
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
