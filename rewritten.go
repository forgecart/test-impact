// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/types"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Rewritten returns the functions of in.Map.Sometimes that need no mark: Carry
// marked them only because a landing rewrote tests. in.Map is the map that
// Carry made of the map before and the recording fresh, in.Source reads the
// trees of the two, and in.Changes says what differs.
//
// Carry marks a function that a test executed in one of the two recordings and
// not in the other. Where the landing changed the test files of the test's
// package, that may be another test now: it says no more of the function than
// the first record of a new test does, which marks none. The mark is there for
// the tests whose record does not hold the function, though another run of them
// may come to it. None does where each of them is of one of two kinds:
//
//   - Its code does not lead there. Code comes to a function by a name: its own,
//     or that of another that leads to it, for it calls it, hands it on as a
//     value or calls one that does (leading). The first of these that runs in a
//     test is named by the test's own code, or by that of another which it starts
//     in a child process (startsTest). So a test that executed none of them, names
//     none in its own code and starts no other comes to the function in no run.
//   - Its code is steady (steadyPackages), and did not come there.
//
// So the mark goes where every test of the map that did not execute the function
// is of one of the two, and each test that executed it in one recording alone
// is so by the other recording. A background pass that fired in one of the two
// keeps its mark, whatever the landing did to the test. The code by which that
// test came to the function has to be steady as well: a test that is still to be
// written may call it.
//
// The mark stays where names do not tell what leads to the function: code that
// runs as a process starts, an exported method, which any code may call through
// an interface, a file that does not parse or that the tree does not hold, and
// what is linked by another name (aside).
func Rewritten(in Input, before, fresh *Map) []string {
	r := &rewrites{
		before: before, fresh: fresh, was: map[string]Test{}, lost: map[string][]string{}, changed: map[string]bool{},
		tests: map[string]*testRefs{}, codes: map[string]ownCode{}, typed: map[string]*typedPackage{}, imported: map[string]*types.Package{},
		same: map[string]bool{}, loose: map[string]bool{}, starting: map[string]bool{}, asides: map[string]bool{}, links: map[string][]string{},
	}
	for _, c := range in.Changes {
		if packageTestFile(c.Path) {
			r.changed[path.Dir(c.Path)] = true
		}
	}
	marked := map[string]bool{}
	for _, f := range before.Sometimes {
		marked[before.Funcs[f]] = true
	}
	var marks []string
	for _, f := range in.Map.Sometimes {
		if key := in.Map.Funcs[f]; !marked[key] {
			marks = append(marks, key)
		}
	}
	if len(marks) == 0 || len(r.changed) == 0 || in.Map.Imported {
		return nil
	}
	r.selection = newReading(in).selection(in)
	for _, t := range before.Tests {
		r.was[t.ID()] = t
	}
	// The map holds every function of the map before that the tree still has, and
	// those of the files that the landing changed (Carry).
	gone := func(key string) bool {
		_, held := slices.BinarySearch(in.Map.Funcs, key)
		return !held
	}
	var landed []string
	for _, c := range in.Changes {
		for _, f := range r.ix.byFile[c.Path] {
			landed = append(landed, in.Map.Funcs[f])
		}
	}
	homes := homesOf(landed)
	for _, t := range in.Map.Tests {
		r.lost[t.ID()] = append(before.lostBy(r.was[t.ID()], gone, homes), t.Lost...)
	}
	return slices.DeleteFunc(marks, r.needed)
}

// rewrites answers for the marks of one landing (Rewritten). was are the tests
// of the map before, and lost the packages each test lost a function of, by
// Test.ID: those that the landing took functions of which it executed by the map
// before, whether or not Carry lists them, and those of Test.Lost; changed are the packages a test file of which the
// landing changed. The others hold what was read of a tree (treeOf): tests the
// declarations of a package's test files, codes what the own code of a test
// holds, typed the packages, imported the same as others import them, same which
// functions and tests are steady, loose the fields that hold what is not known
// (known), and starting the answers of startsTest by file. asides and links are
// those of aside and linknames.
type rewrites struct {
	*selection
	before, fresh *Map
	was           map[string]Test
	lost          map[string][]string
	changed       map[string]bool
	tests         map[string]*testRefs
	codes         map[string]ownCode
	typed         map[string]*typedPackage
	imported      map[string]*types.Package
	same, loose   map[string]bool
	starting      map[string]bool
	asides        map[string]bool
	links         map[string][]string
}

// treeOf names a thing of one of the two trees.
func treeOf(old bool, name string) string { return strconv.FormatBool(old) + " " + name }

// recording is what a test executed, by a map, on one of the two trees.
type recording struct {
	*Map
	test Test
	old  bool
}

// did reports whether the test executed a function.
func (r recording) did(key string) bool {
	at, known := slices.BinarySearch(r.Funcs, key)
	if !known {
		return false
	}
	_, did := slices.BinarySearch(r.test.Executed, at)
	return did
}

// needed reports whether a function that Carry marked needs its mark
// (Rewritten).
func (r *rewrites) needed(key string) bool {
	lead, known := r.leading(key)
	if !known {
		return true
	}
	for _, now := range r.fresh.Tests {
		then, again := r.was[now.ID()]
		if !again || !now.Passed || now.Skipped || !then.Passed || then.Skipped {
			continue
		}
		with, without := recording{r.fresh, now, false}, recording{r.before, then, true}
		if without.did(key) {
			with, without = without, with
		}
		if with.did(key) && !without.did(key) && (!r.changed[now.Package] || r.mayCome(without, lead) || !r.steadyWay(with, lead)) {
			return true
		}
	}
	return slices.ContainsFunc(r.in.Map.Tests, func(t Test) bool {
		all := recording{r.in.Map, t, false}
		return !all.did(key) && r.mayCome(all, lead)
	})
}

// mayCome reports whether a test may come to a function in another run that it
// did not execute in this one: its code leads there (lead), and is not steady.
func (r *rewrites) mayCome(did recording, lead leads) bool {
	leads := slices.ContainsFunc(r.lost[did.test.ID()], func(dir string) bool { return lead.dirs[dir] })
	for key := range lead.funcs {
		leads = leads || did.did(key)
	}
	if !leads && !did.old && !lead.tests[did.test.Package] {
		return false
	}
	own := r.code(did)
	for name := range lead.names {
		leads = leads || own.names[name]
	}
	// A test may start another of its package, in a child process.
	leads = leads || own.starts && lead.tests[did.test.Package]
	return own.names == nil || leads && !r.steadyTest(did, own)
}

// steadyTest reports whether a test is steady: its own code, and every function
// that it executed.
func (r *rewrites) steadyTest(did recording, own ownCode) bool {
	at := treeOf(did.old, did.test.ID())
	steady, known := r.same[at]
	if !known {
		steady = !slices.ContainsFunc(own.funcs, func(key string) bool { return !r.steadyFunc(key, did.old) }) &&
			!slices.ContainsFunc(did.test.Executed, func(f int) bool { return !r.steadyFunc(did.Funcs[f], did.old) })
		r.same[at] = steady
	}
	return steady
}

// steadyWay reports whether the code by which a test came to a function is
// steady: the functions that lead there (lead), of those it executed, and what
// they call of these, directly or through others.
func (r *rewrites) steadyWay(did recording, lead leads) bool {
	funcs, methods, seen := map[string][]string{}, map[string][]string{}, map[string]bool{}
	var queue []string
	for _, f := range did.test.Executed {
		key := did.Funcs[f]
		file, fn := splitKey(key)
		full := r.in.Config.ImportPath(path.Dir(file)) + "." + fn
		funcs[full] = append(funcs[full], key)
		if _, method, ok := strings.Cut(fn, "."); ok {
			methods[method] = append(methods[method], key)
		}
		if lead.funcs[key] {
			queue = append(queue, key)
		}
	}
	for ; len(queue) > 0; queue = queue[1:] {
		if seen[queue[0]] {
			continue
		}
		seen[queue[0]] = true
		if !r.steadyFunc(queue[0], did.old) {
			return false
		}
		p, decl := r.declared(queue[0], did.old)
		ast.Inspect(decl.Body, func(n ast.Node) bool {
			name, ok := n.(*ast.Ident)
			if _, declares := p.info.Defs[name]; !ok || declares {
				return true
			}
			of, function := p.info.Uses[name].(*types.Func)
			if function && len(funcs[fullName.Replace(of.FullName())]) > 0 {
				queue = append(queue, funcs[fullName.Replace(of.FullName())]...)
			} else if function || p.info.Uses[name] == nil {
				// A method of an interface, or of a type that is not known here.
				queue = append(queue, methods[name.Name]...)
			}
			return true
		})
	}
	return true
}

// fullName leaves of types.Func.FullName the import path, the type and the name.
var fullName = strings.NewReplacer("(", "", "*", "", ")", "")

// leads are what leads to a function by name in the tree under test: funcs the
// functions, names what they, the function itself and the declarations between
// them are called, dirs the packages that hold them, and tests the packages
// whose test files hold one of the names.
type leads struct{ funcs, names, dirs, tests map[string]bool }

// leading returns what leads to a function; known is false where that cannot be
// told (Rewritten).
func (r *rewrites) leading(key string) (lead leads, known bool) {
	lead = leads{funcs: map[string]bool{}, names: map[string]bool{}, dirs: map[string]bool{}, tests: map[string]bool{}}
	var queue []batch
	// follow asks who names a function of the package in dir.
	follow := func(dir, fn string) (told bool) {
		_, method, isMethod := strings.Cut(fn, ".")
		if isMethod {
			queue = append(queue, batch{dir: dir, members: map[string]bool{method: true}})
		} else {
			queue = append(queue, batch{dir: dir, names: map[string]bool{fn: true}})
		}
		return fn != "init" && fn != VarsFunc && !(isMethod && ast.IsExported(method))
	}
	file, fn := splitKey(key)
	if !follow(path.Dir(file), fn) {
		return lead, false
	}
	followed := map[string]bool{}
	for ; len(queue) > 0; queue = queue[1:] {
		b := queue[0]
		if b.pkg = r.clauseOf(b.dir, false); followed[b.asks()] {
			continue
		}
		if !lead.dirs[b.dir] && (r.aside(b.dir) || slices.ContainsFunc(r.ix.importers[b.dir], func(user string) bool {
			return slices.ContainsFunc(r.linknames(user), func(line string) bool { return strings.Contains(line, " "+r.in.Config.ImportPath(b.dir)+".") })
		})) {
			return lead, false
		}
		followed[b.asks()], lead.dirs[b.dir] = true, true
		// A name or a method that is not exported is named in its package alone.
		scope := []string{b.dir}
		for _, name := range append(sortedKeys(b.names), sortedKeys(b.members)...) {
			if lead.names[name] = true; b.names[name] && ast.IsExported(name) {
				scope = append(scope, r.ix.importers[b.dir]...)
			}
		}
		for _, user := range scope {
			if r.in.Config.GeneratedDir(user) || r.unheld(user) {
				// A file of it that the tree does not hold may name it.
				return lead, false
			}
			for _, found := range r.usersIn(user, b, b.asks(), b.names, b.members) {
				if strings.HasSuffix(found.file, "_test.go") {
					lead.tests[user] = lead.tests[user] || !found.ok || len(found.uses.Funcs)+len(found.uses.Decls) > 0
					continue
				}
				if !found.ok || found.uses.Live {
					return lead, false
				}
				for _, fn := range found.uses.Funcs {
					if key := FuncKey(found.file, fn); !lead.funcs[key] {
						lead.funcs[key] = true
						if !follow(user, fn) {
							return lead, false
						}
					}
				}
				for _, name := range found.uses.Decls {
					// Nothing names a blank one.
					if name != "_" {
						queue = append(queue, batch{dir: user, names: map[string]bool{name: true}})
					}
				}
			}
		}
	}
	return lead, true
}

// aside reports whether a Go file of the tree under test may not show the body of
// a function that the package in dir declares, or what comes to it: where the
// package has a //go:linkname directive, cgo or a file that is not Go.
func (r *rewrites) aside(dir string) bool {
	if aside, ok := r.asides[dir]; ok {
		return aside
	}
	files, tests := r.parsedFiles(dir)
	lister, ok := r.in.Source.(DirSource)
	aside := !ok || slices.ContainsFunc(slices.Concat(files, tests), func(f parsedFile) bool { return linkedAside(f) != "" }) ||
		slices.ContainsFunc(lister.Files(dir), func(file string) bool { return notGoSource[path.Ext(file)] })
	r.asides[dir] = aside
	return aside
}

// linknames returns the lines of the //go:linkname directives of the package in
// dir, by which it may come to what another declares.
func (r *rewrites) linknames(dir string) []string {
	lines, ok := r.links[dir]
	if !ok {
		for _, file := range slices.Concat(r.in.Source.GoFiles(dir), r.in.Source.TestFiles(dir)) {
			for _, rest := range strings.Split(string(r.in.Source.New(file)), "//go:linkname ")[1:] {
				line, _, _ := strings.Cut(rest, "\n")
				lines = append(lines, line)
			}
		}
		r.links[dir] = lines
	}
	return lines
}

// unheld reports whether the map knows a function of a file of the package in
// dir that the tree under test does not hold, as of generated code.
func (r *rewrites) unheld(dir string) bool {
	return slices.ContainsFunc(r.ix.byDir[dir], func(f int) bool {
		file, _ := splitKey(r.in.Map.Funcs[f])
		return r.in.Source.New(file) == nil
	})
}

// ownCode is what a test's own code holds in one tree: its test function, what
// this names of its package's test files, directly or through others, and what
// of them runs as the test binary starts. funcs are its functions, by their keys
// (FuncKey), and names the names it holds, nil where they cannot be read. starts
// is set where the test may start another in a child process (startsTest).
type ownCode struct {
	names  map[string]bool
	funcs  []string
	starts bool
}

// code reads the own code of a test in the tree of a recording.
func (r *rewrites) code(did recording) ownCode {
	t, old := did.test, did.old
	if own, ok := r.codes[treeOf(old, t.ID())]; ok {
		return own
	}
	refs := r.tests[treeOf(old, t.Package)]
	if refs == nil {
		refs = newTestRefs()
		for _, file := range r.filesAtMap(t.Package, true) {
			src := r.reader(old)(file)
			if src == nil || !r.in.Config.somePass(file, src) {
				continue
			}
			parsed, err := r.read.syntax.parse(src)
			if err != nil {
				refs.why = file + " does not parse"
				break
			}
			for _, decl := range parsed.Decls {
				refs.add(file, decl, initScope{})
			}
		}
		refs.index()
		r.tests[treeOf(old, t.Package)] = refs
	}
	var own ownCode
	if queue := slices.Clone(refs.byName[t.Name]); len(queue) > 0 && refs.why == "" {
		own.names = map[string]bool{}
		for at, d := range refs.decls {
			if d.start {
				queue = append(queue, at)
			}
		}
		read := map[int]bool{}
		for ; len(queue) > 0; queue = queue[1:] {
			if read[queue[0]] {
				continue
			}
			read[queue[0]] = true
			d := refs.decls[queue[0]]
			if d.test || strings.Contains(d.key, ".") {
				own.funcs = append(own.funcs, FuncKey(d.file, d.key))
			}
			for name := range d.refs {
				if !own.names[name] {
					own.names[name] = true
					queue = append(queue, refs.byName[name]...)
				}
			}
		}
	}
	for _, f := range t.Executed {
		own.starts = own.starts || r.startsTest(did.Funcs[f], old)
	}
	own.starts = own.starts || slices.ContainsFunc(own.funcs, func(key string) bool { return r.startsTest(key, old) })
	r.codes[treeOf(old, t.ID())] = own
	return own
}

// startFlagWord matches startFlag, and no longer word that begins so.
var startFlagWord = regexp.MustCompile(regexp.QuoteMeta(startFlag) + `\b`)

// startsTest reports whether the file of a function holds the flag by which a
// test starts another one (startFlag).
func (r *rewrites) startsTest(key string, old bool) bool {
	file, _ := splitKey(key)
	starts, known := r.starting[treeOf(old, file)]
	if !known {
		if src := r.reader(old)(file); startFlagWord.Match(src) {
			parsed, ok := parseForEmbeds(file, src)
			starts = ok && parsed.holdsStartFlag()
		}
		r.starting[treeOf(old, file)] = starts
	}
	return starts
}
