// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"cmp"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Entries that act on call.
//
// An init function that only registers is seen by the tests that executed a
// reader of the registry (registryOnly). Where the entries act by themselves,
// as the jobs that a clock starts each of, that is the smallest answer: every
// test that starts the clock runs the new one. A command, a route or a handler
// does nothing until a caller names it. The program that starts reads them all,
// to put each under its name, and every test that starts the program executes
// that reader, but a new name changes nothing for a test that calls another.
//
// So the config says of a registry when its entries act (Registry.OnCall),
// and which functions go through all of them for whoever asks
// (Registry.Enumerators): a list of the commands, or of the names a command
// may be called by. At the level registration=on-call an entry that is new
// (cameTo) then reaches
//
//   - the tests that executed an enumerator, and those whose own test code
//     names the registry's variable, a writer, or a reader that they executed
//     and that hands them what it reads, directly or through others of their
//     package's test files (pickLookers): they look at the entries themselves,
//     or register one that the new one may be named as;
//   - the cheapest test of each binary that links the package, as before: the
//     init function may fail there, in every test of the binary alike;
//   - for each reader the cheapest test of each such binary that executed it
//     (pickReaderProbes): an entry that is wrong, or whose name is taken, fails
//     where the program reads the entries as it starts, alike in every test
//     that starts it.
//
// The levels before it pick the readers' tests as for any registry, and the
// tests of the first list beside them. An entry that changed or went is judged
// so at every level, and so is a new one that is a function which may do more
// than add what the entry stands for when the program calls it at start
// (startsMore).
//
// What the entries promise is the config's word, but the selector holds it
// against the source of the registry's package in the tree under test
// (refusedOnCall). Each writer only stores what it is handed (storeCode): it
// calls none of it, starts nothing, writes nothing else, replaces no entry and
// leaves none out. And no function of the package comes to the entries that the
// config does not list as a reader or as an enumerator. A registry whose
// setting does not hold is judged as one that is not listed: every test whose
// binary links the package runs, and the reason names the function and what it
// does.
//
// At the same level a package that a file imports for the first time, and
// that does nothing at start but register into listed registries, is judged by
// its entries too (entersAnew): all of them are new to the binaries that link
// it for the first time. Whether every other package starts where it did is
// judged as for a package that does nothing at start (firstLink), or, where
// that does not show it, as for one that the binary links already (reorders).

// initStatements returns a Go file as parsed, and the statements of its init
// functions in their order, each with its tokens as its text. ok is false where
// the file does not parse; one that is not there has none.
func initStatements(src []byte) (file *ast.File, stmts []ast.Stmt, texts []string, ok bool) {
	if src == nil {
		return nil, nil, nil, true
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.ParseComments)
	if err != nil {
		return nil, nil, nil, false
	}
	tokens := scanTokens(src)
	for _, decl := range file.Decls {
		if !isInit(decl) {
			continue
		}
		for _, stmt := range decl.(*ast.FuncDecl).Body.List {
			stmts = append(stmts, stmt)
			texts = append(texts, tokens.between(fset.Position(stmt.Pos()).Offset, fset.Position(stmt.End()).Offset))
		}
	}
	return file, stmts, texts, true
}

// isInit reports whether a declaration is an init function with a body.
func isInit(decl ast.Decl) bool {
	fn, ok := decl.(*ast.FuncDecl)
	return ok && fn.Recv == nil && fn.Name.Name == "init" && fn.Body != nil
}

// cameEntries is what came to the init functions of a changed file.
type cameEntries struct {
	// only says that they gained statements and did nothing else: each one they
	// had, at the map's commit and, where a landing changed the file too, as the
	// change came to it, still stands in the same order. Every other entry of the
	// file is then the one it was.
	only bool
	// onCall says that each statement that came writes a registry whose entries
	// act on call, and more what such an entry may do as the program starts
	// (startsMore), "" for no more than to add what it stands for.
	onCall bool
	more   string
}

// cameTo reads what came to the init functions of a changed file, each
// version of which only registers (registryOnly).
func (s *selection) cameTo(c Change) cameEntries {
	return once(s, "what came to its init functions", c, func() cameEntries {
		dir, came := path.Dir(c.Path), cameEntries{only: true, onCall: true}
		file, stmts, now, ok := initStatements(s.judged(c.Path))
		if !ok {
			return cameEntries{}
		}
		for _, src := range s.former(c.Path) {
			_, _, was, ok := initStatements(src)
			if !ok {
				return cameEntries{}
			}
			for at, text := range now {
				if len(was) > 0 && was[0] == text {
					was = was[1:]
					continue
				}
				registry, ok := registryCall(stmts[at], dir, newInitScope(file.Imports, s.resolver(dir, false), nilConversions{}), s.in.Config)
				if !ok || !s.in.Config.Registries[registry].OnCall {
					came.onCall = false
					continue
				}
				came.more = cmp.Or(came.more, s.startsMore(dir, file, stmts[at]))
			}
			if len(was) > 0 {
				return cameEntries{}
			}
		}
		return came
	})
}

// newOnCall reports whether a changed file's init functions only gained
// entries that act on call, at the level that judges those by themselves: the
// tests that executed the init function are not picked for it then, for
// initChange answers.
func (s *selection) newOnCall(c Change, change GoChange) bool {
	if !s.narrowed(RuleRegistration, levelOnCall) || !change.InitChanged {
		return false
	}
	if came := s.cameTo(c); !came.only || !came.onCall || came.more != "" {
		return false
	}
	_, _, narrow := s.registryOnly(c, change)
	return narrow
}

// pickReadersOf picks the tests that executed a reader of a registry; into says
// what registers into it, and tag ends each reason (levelTag).
func (s *selection) pickReadersOf(r Registry, into, tag string) bool {
	which := "the one reader"
	if len(r.Readers) > 1 {
		which = "a reader"
	}
	reached := false
	for _, key := range r.Readers {
		reached = s.pickKey(key, "executed "+show(key)+", "+which+" of "+r.Var+", "+into+tag) || reached
	}
	return reached
}

// pickLookers picks the tests that look at the entries of a registry
// themselves, whatever they call: those that executed an enumerator, and those
// whose test code names an enumerator that a test file declares, the
// registry's variable, a reader that hands them what it reads, or a writer.
func (s *selection) pickLookers(r Registry, into, tag string) bool {
	reached := false
	for _, key := range r.Enumerators {
		file, fn := splitKey(key)
		if packageTestFile(file) {
			reached = s.pickNaming(path.Dir(file), lastName(fn), "", s.testsIn(path.Dir(file)), true, "its test code names "+lastName(fn)+" of "+file+", which goes through the entries of "+r.Var+", "+into+tag) || reached
			continue
		}
		reached = s.pickKey(key, "executed "+show(key)+", which goes through the entries of "+r.Var+", "+into+tag) || reached
	}
	looks := func(name string) string {
		return "its test code names " + name + ", by which it may look at the entries of " + r.Var + " itself, " + into + tag
	}
	// The variable is not exported (refusedOnCall): the test files of its own
	// package alone can name it.
	reached = s.pickNaming(r.Package, r.Var, "", s.testsIn(r.Package), true, looks(r.Var)) || reached
	byBinary := func(tests []int) map[string][]int {
		binaries := map[string][]int{}
		for _, test := range tests {
			binary := s.in.Map.Tests[test].Package
			binaries[binary] = append(binaries[binary], test)
		}
		return binaries
	}
	// What a test registers itself may have the new one's name. What a test file
	// registers as the process starts is there for every test of the binary, as
	// the new one is: that they do not agree one test shows (pickReaderProbes).
	linkers := byBinary(s.ix.linkers[r.Package])
	for _, writer := range r.Writers {
		for _, dir := range slices.Sorted(maps.Keys(linkers)) {
			from := ""
			if dir != r.Package {
				from = s.in.Config.ImportPath(r.Package)
			}
			reached = s.pickNaming(dir, writer, from, linkers[dir], false, "its test code names "+writer+", by which it may register an entry of the same name in "+r.Var+", "+into+tag) || reached
		}
	}
	for _, key := range r.Readers {
		at, held := s.ix.place[key]
		if !held {
			continue
		}
		executed := byBinary(s.ix.byFunc[at])
		file, fn := splitKey(key)
		name, from := lastName(fn), ""
		if !strings.Contains(fn, ".") {
			from = s.in.Config.ImportPath(path.Dir(file))
		}
		for _, dir := range slices.Sorted(maps.Keys(executed)) {
			switch {
			case dir == path.Dir(file):
				// It may leave what it reads in a variable or a field, for the
				// tests beside it to look at.
				reached = s.pickNaming(dir, name, "", executed[dir], true, looks(name)) || reached
			case ast.IsExported(name) && s.handsOut(file, fn):
				reached = s.pickNaming(dir, name, from, executed[dir], true, looks(name)) || reached
			}
		}
	}
	return reached
}

// handsOut reports whether a function may hand what it reads to a caller in
// another package: it has a result that is no error, or takes what it could hand
// something on by, anything but a context and values of the basic types. What a
// method of a type that is not exported takes does not count: another package
// calls it through an interface, as every other type's that has one of the
// name. A function that the tree under test does not declare may.
func (s *selection) handsOut(file, fn string) bool {
	parsed, err := parser.ParseFile(token.NewFileSet(), "", s.in.Source.New(file), parser.SkipObjectResolution)
	if err != nil {
		return true
	}
	at := slices.IndexFunc(parsed.Decls, func(decl ast.Decl) bool {
		d, ok := decl.(*ast.FuncDecl)
		return ok && funcName(d) == fn
	})
	if at < 0 {
		return true
	}
	of := parsed.Decls[at].(*ast.FuncDecl).Type
	return returnsMore(of) || ast.IsExported(fn) && takesMore(of)
}

// returnsMore reports whether a function has a result that is no error.
func returnsMore(of *ast.FuncType) bool {
	return of.Results != nil && slices.ContainsFunc(of.Results.List, func(result *ast.Field) bool {
		name, ok := result.Type.(*ast.Ident)
		return !ok || name.Name != "error"
	})
}

// takesMore reports whether a function takes what it could hand something on
// by: anything but a context and values of the basic types.
func takesMore(of *ast.FuncType) bool {
	return slices.ContainsFunc(of.Params.List, func(param *ast.Field) bool {
		return !basicType(param.Type) && types.ExprString(param.Type) != "context.Context"
	})
}

// lastName is the name of a function without its receiver's type.
func lastName(fn string) string { return fn[strings.LastIndexByte(fn, '.')+1:] }

// pickNaming picks, of the tests of the package in dir at the places given,
// those whose test code names name, directly or through others of the package's
// test files (testrefs.go), and all of them where those do not show which: one of
// them may name it by a method that other code may call or, where starts is set,
// as the test process starts. from is the import path of the package whose
// function it is, where that is another and code names it by its import.
func (s *selection) pickNaming(dir, name, from string, of []int, starts bool, reason string) bool {
	if len(of) == 0 || !slices.ContainsFunc(s.in.Source.TestFiles(dir), func(file string) bool {
		src := s.in.Source.New(file)
		return src == nil || bytes.Contains(src, []byte(name))
	}) {
		return false
	}
	refs := s.testRefsOf(dir)
	// What its test files name may not be known.
	every, by := refs.why != "", map[string]bool{}
	if !every {
		reach := testReach{next: map[int]int{}, changed: map[int]changedDecl{}}
		if from == "" {
			reach = refs.reach([]changedDecl{{key: name + " as a name", triggers: []string{name}}})
		} else {
			reach = refs.follow(reach, s.namingImported(refs, dir, name, from, reach))
		}
		every = refs.lent(reach) != ""
		for at, d := range refs.decls {
			if _, ok := reach.next[at]; ok {
				every = every || starts && d.start
				by[d.key] = by[d.key] || d.test
			}
		}
	}
	reached := false
	for _, at := range of {
		if every || by[s.in.Map.Tests[at].Name] {
			reached = s.pick(at, reason) || reached
		}
	}
	return reached
}

// namingImported returns the declarations of a package's test files that name
// a function of the package at an import path, by a name that their file imports
// it under or, where the file takes all its names for its own, by the function's;
// reach then holds each (testReach).
func (s *selection) namingImported(refs *testRefs, dir, name, importPath string, reach testReach) []int {
	naming := map[string]bool{}
	for _, file := range s.in.Source.TestFiles(dir) {
		parsed, err := s.read.syntax.parse(s.in.Source.New(file))
		if err != nil {
			// testRefs.why says so of one that counts.
			continue
		}
		as := map[string]bool{}
		for _, spec := range parsed.Imports {
			if of, err := strconv.Unquote(spec.Path.Value); err == nil && of == importPath {
				local := ""
				if spec.Name != nil {
					local = spec.Name.Name
				}
				for _, bound := range importNames(local, importPath, s.resolver(dir, false)) {
					as[bound] = true
				}
			}
		}
		for _, decl := range parsed.Decls {
			found := false
			ast.Inspect(decl, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.SelectorExpr:
					of, ok := x.X.(*ast.Ident)
					found = found || ok && as[of.Name] && x.Sel.Name == name
				case *ast.Ident:
					found = found || as["."] && x.Name == name
				}
				return !found && len(as) > 0
			})
			if found {
				for _, key := range declaredKeys(decl) {
					naming[file+" "+key] = true
				}
			}
		}
	}
	var found []int
	for at, d := range refs.decls {
		if naming[d.file+" "+d.key] {
			reach.next[at] = -1
			found = append(found, at)
		}
	}
	return found
}

// pickReaderProbes picks, for each reader of a registry, the cheapest test
// that executed it of each binary that links the package in dir: an entry that
// the program refuses as it starts fails there, in every such test alike.
func (s *selection) pickReaderProbes(r Registry, dir, into string) bool {
	reached := false
	for _, key := range r.Readers {
		at, held := s.ix.place[key]
		if !held {
			continue
		}
		binaries := map[string][]int{}
		for _, test := range s.ix.byFunc[at] {
			if links, known := s.ix.links(test, s.in.Config.ImportPath(dir)); links || !known {
				binary := s.in.Map.Tests[test].Package
				binaries[binary] = append(binaries[binary], test)
			}
		}
		for _, binary := range slices.Sorted(maps.Keys(binaries)) {
			if probe := s.cheapest(binaries[binary]); probe >= 0 {
				reached = s.pick(probe, "the cheapest test of its binary that executed "+show(key)+", which reads "+r.Var+", "+into+
					": an entry acts only on call, and one that is wrong fails where it is read as the program starts, in every such test alike"+levelTag(RuleRegistration, levelOnCall)) || reached
			}
		}
	}
	return reached
}

// entries is what a package that a binary links for the first time registers
// as it starts, where that is all it does (entersAnew): the registries by
// their places in the config, sorted, and why it may do something else, ""
// where it does not.
type entries struct {
	into []int
	why  string
}

// entriesOf reads what the package in dir of the tree under test does at
// start beside init functions that only register into listed registries.
func (s *selection) entriesOf(dir string) entries {
	if read, ok := s.start.entries[dir]; ok {
		return read
	}
	files := s.in.Source.GoFiles(dir)
	parsed, into := map[string]*ast.File{}, map[int]bool{}
	for _, file := range files {
		src := s.in.Source.New(file)
		tree, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ParseComments)
		if src == nil || err != nil {
			continue
		}
		scope := newInitScope(tree.Imports, s.resolver(dir, false), nilConversions{})
		tree.Decls = slices.DeleteFunc(tree.Decls, func(decl ast.Decl) bool {
			if !isInit(decl) {
				return false
			}
			for _, stmt := range decl.(*ast.FuncDecl).Body.List {
				at, ok := registryCall(stmt, dir, scope, s.in.Config)
				if !ok || s.in.Config.Registries[at].OnCall && s.startsMore(dir, tree, stmt) != "" {
					return false
				}
				into[at] = true
			}
			return true
		})
		parsed[file] = tree
	}
	read := entries{into: slices.Sorted(maps.Keys(into))}
	read.why, _, _, _ = s.startWork(dir, files, parsed, false)
	s.start.entries[dir] = read
	return read
}

// entersAnew returns the registries that a package registers into which a
// first-time import in file links into the binary of the test at place at, at
// the level that judges it by its entries. ok is false where they do not say
// what it does there: it is no package of the workspace or does something else
// at start, it links another anew, the packages may start in another order
// (firstLink), a registry's setting does not hold, or the map does not hold one
// of its readers.
func (s *selection) entersAnew(at int, file, imported string) (touched []Registry, ok bool) {
	if !s.narrowed(RuleRegistration, levelOnCall) || s.in.Carries {
		return nil, false
	}
	dir, inner := s.in.Config.PackageDir(imported)
	if !inner {
		return nil, false
	}
	read := s.entriesOf(dir)
	if read.why != "" || len(read.into) == 0 {
		return nil, false
	}
	facts := s.startFacts(dir)
	if !facts.readable || slices.ContainsFunc(facts.imports, func(next string) bool {
		links, known := s.ix.links(at, next)
		return !links || !known
	}) {
		return nil, false
	}
	// Where it starts matters to no other package: it only registers. But its
	// importer, and what waits for that one, may start later for it.
	importer := path.Dir(file)
	if _, kept := s.orderKept(importer, dir); (!kept || s.edgeRule(importer, dir) != "") && s.reorders(s.in.Map.Tests[at].Package, importer, imported, later) != "" {
		return nil, false
	}
	for _, at := range read.into {
		r := s.in.Config.Registries[at]
		if why := s.refusedOnCall(r); why != "" {
			s.note(refusal(r, why))
			return nil, false
		}
		if s.readerLost(r) != "" {
			return nil, false
		}
		touched = append(touched, r)
	}
	return touched, true
}

// pickEntering picks, of the tests whose binary links the package imported for
// the first time, those that its entries reach (entersAnew): the ones that
// look at the entries of a registry that acts on call, or that executed a
// reader of another, and the probes of each binary. importer is the directory
// of the package whose file imports it, and reason says so.
func (s *selection) pickEntering(tests []int, touched []Registry, importer, imported, reason string) bool {
	if len(tests) == 0 {
		return false
	}
	among := map[int]*Pick{}
	binaries := map[string][]int{}
	for _, at := range tests {
		among[at] = &Pick{}
		binary := s.in.Map.Tests[at].Package
		binaries[binary] = append(binaries[binary], at)
	}
	was := s.only
	s.only = among
	defer func() { s.only = was }()
	into, tag := "into which "+imported+", which "+importer+" imports for the first time, only registers", levelTag(RuleRegistration, levelOnCall)
	reached := false
	for _, r := range touched {
		if !r.OnCall {
			reached = s.pickReadersOf(r, into, tag) || reached
			continue
		}
		reached = s.pickLookers(r, into, tag) || reached
		reached = s.pickReaderProbes(r, importer, into) || reached
	}
	for _, binary := range slices.Sorted(maps.Keys(binaries)) {
		if probe := s.cheapest(binaries[binary]); probe >= 0 {
			reached = s.pick(probe, reason+": all that does at start is to register, and a failure there fails every test of the binary alike: the cheapest test of its binary"+tag) || reached
		}
	}
	return reached
}

// readerLost returns the first reader of a registry whose tests cannot be
// found, since the map does not hold it or no test executed it; "" for none.
func (s *selection) readerLost(r Registry) string {
	for _, key := range r.Readers {
		if place, held := s.ix.place[key]; !held || len(s.ix.byFunc[place]) == 0 {
			return key
		}
	}
	return ""
}

// refusal says that a registry's setting is not used, and why.
func refusal(r Registry, why string) string {
	return "the setting of the registry " + r.Var + " of " + r.Package + ", whose entries act on call, is refused: " + why
}

// refusedOnCall says why the setting of a registry whose entries act on call
// does not hold in the tree under test, "" where it does, and for any other
// registry.
func (s *selection) refusedOnCall(r Registry) string {
	if !r.OnCall {
		return ""
	}
	key := r.Package + " " + r.Var
	why, judged := s.start.refused[key]
	if !judged {
		why = s.judgeOnCall(r)
		s.start.refused[key] = why
	}
	return why
}

// judgeOnCall is refusedOnCall's judgement.
func (s *selection) judgeOnCall(r Registry) string {
	if ast.IsExported(r.Var) {
		return "the variable is exported, and code of any package may come to its entries"
	}
	for _, key := range r.Enumerators {
		file, fn := splitKey(key)
		declares := func(src []byte) bool { return slices.Contains(ParseFuncs(src).Names(), fn) }
		if !declares(s.in.Source.New(file)) {
			return "the tree under test does not declare its enumerator " + show(key)
		}
		// One that the map does not hold was executed by no test, unless it
		// came to its place since: the map then holds it by another key.
		if _, held := s.ix.place[key]; !held && !packageTestFile(file) && !declares(s.in.Source.Old(file)) {
			return "its enumerator " + show(key) + " came since the map's commit, or was moved, and the map does not say which tests execute it"
		}
	}
	code, why := readStore(r, s.goFilesOf(r.Package))
	return cmp.Or(why, code.refused())
}
