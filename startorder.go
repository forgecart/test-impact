// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"slices"
	"strconv"
	"strings"
)

// What a changed file does to the packages that a binary starts beside its own
// (startOrder). newImport judges what a package links anew. Three other changes
// can have a process start otherwise:
//
//   - a file imports a package that the binary links already: its package then
//     waits for that one;
//   - a file imports a package no more: its package waits for it no more, and a
//     binary may link it no more, with what it did at start (unlinked);
//   - a variable gets a value that the compiler has to make at start, or loses
//     it: a package with nothing else to run then gets a place in the order the
//     packages start in, or loses it, and each package that imports it waits
//     for one more or one less.
//
// The linker starts the packages one at a time, always the first by its key
// (startKey) of those whose imports have all started. So an import between two
// packages tells nothing where the one imported starts before the importer
// without it too. That is asked of the imports that the trees before the change
// and after it have in common, so that no import that came or went vouches for
// itself or for another: where each of those agrees with the order the common
// ones make, both trees start their packages in that one order.
//
// The one imported surely starts first (settled) where the importer waits for
// it by another way, or where it is before a package J that surely has a place,
// and that the importer waits for or is. It is before J where its key is, and
// so is that of every package it waits for, but for those that J waits for too
// and those that never have a place (startsBefore): when the linker takes J,
// all that J waits for has started, and the first of the others that had not
// would be ready and be taken before J.
//
// Where that does not show it, the order itself is worked out for both trees, and
// matters only where two packages that act at start changed places in it (inOrder,
// schedule.go). Where it cannot be told, it matters only where what moves can
// tell: the importer and all that waits for it (movers).

// later and earlier are when a package starts for a change (movers).
const (
	later   = "later"
	earlier = "earlier"
)

// steadyFiles is what the files of a package that every build compiles have
// in common in the trees of a plan (steady): the imports, and whether one of
// them has the package run an init function that the compiler keeps.
type steadyFiles struct {
	imports []string
	starts  bool
}

// startWalk is what a package surely waits for in every tree of a plan, by
// import path, and whether it surely has a place in the order the packages
// start in.
type startWalk struct {
	waits  map[string]bool
	placed bool
}

// startOrder judges what a changed Go file, no test file, does to the packages
// that the binaries linking its package start, and to their order.
func (s *selection) startOrder(c Change) bool {
	dir := path.Dir(c.Path)
	gained, lost, ok := s.importsMoved(c, true)
	linkers := s.linkersOf(dir)
	if !ok || len(linkers) == 0 {
		return false
	}
	binaries := map[string][]int{}
	for _, at := range linkers {
		binary := s.in.Map.Tests[at].Package
		binaries[binary] = append(binaries[binary], at)
	}
	when := once(s, "place", c, func() string { return s.placeMoves(c, s.in.Map.Tests[linkers[0]].Package) })
	picked := false
	for _, imported := range gained {
		// One that a landing took from the file and the change brings back is none
		// that the file gained since the map's commit, of which newImport is asked. A
		// binary that lost the package with it links it anew.
		had := once(s, "imports at the map's commit", c, func() []string { held, _ := importsOf(s.in.Source.Old(c.Path)); return held.imports })
		if slices.Contains(had, imported) {
			picked = s.newImport(c.Path, imported) || picked
		}
	}
	for _, binary := range sortedKeys(mapKeys(binaries)) {
		reached := func(what, why string) {
			if why == "" {
				return
			}
			for _, at := range binaries[binary] {
				cause := "its binary links the package " + dir + ", " + what
				picked = s.pick(at, s.forCause(cause, cause+": "+why)) || picked
			}
		}
		for _, imported := range gained {
			if links, known := s.linksBefore(binaries[binary][0], imported); links && known {
				reached("which imports "+imported+", a package that the binary links already, for the first time in "+c.Path, s.reorders(binary, dir, imported, later))
			}
		}
		for _, imported := range lost {
			why := s.toldOnce("unlinked", []string{binary, dir, imported}, func() string { return s.unlinked(binary, dir, imported) })
			if why == "" {
				why = s.reorders(binary, dir, imported, earlier)
			}
			reached("whose file "+c.Path+" no longer imports "+imported, why)
		}
		if when != "" {
			why := s.toldOnce("replaces", []string{binary, dir, when}, func() string { return s.replaces(binaries[binary][0], dir, when) })
			reached("which may get a place in the order the packages start in, or lose it, by the value of a variable in "+c.Path, why)
		}
	}
	return picked
}

// importsMoved returns the import paths that a changed Go file has and did not
// have, and those that it had and has no more; with built set, none of a version
// that no build of the tests takes, nor unsafe, which holds no code. ok is false
// where one does not parse: every test whose binary links the package runs for
// that.
func (s *selection) importsMoved(c Change, built bool) (gained, lost []string, ok bool) {
	what := "imports"
	if built {
		what = "imports of the builds"
	}
	held := once(s, what, c, func() [][]string { return s.importsHeld(c, built) })
	if held == nil {
		return nil, nil, false
	}
	but := func(of, without []string) []string {
		return slices.DeleteFunc(slices.Clone(of), func(imported string) bool { return built && imported == "unsafe" || slices.Contains(without, imported) })
	}
	return but(held[1], held[0]), but(held[0], held[1]), true
}

// importsHeld returns the import paths of a changed Go file before the change
// and after it (importsMoved); nil where one does not parse.
func (s *selection) importsHeld(c Change, built bool) [][]string {
	held := make([][]string, 2)
	for i, src := range [][]byte{s.before(c.Path), s.judged(c.Path)} {
		read, ok := importsOf(src)
		if !ok {
			return nil
		}
		if !built || src != nil && !unbuilt(c.Path) && s.in.Config.somePass(c.Path, src) {
			held[i] = sortedSet(read.imports)
		}
	}
	return held
}

// listImports picks the tests that opened the directory of a changed Go file
// whose imports are not what they were. A test may ask the go command what a
// package imports, or its test files (go list -deps, {{.TestImports}}). That
// lists the package's directory and opens none of the files the go command has
// in its index: the test's record holds the directory alone.
func (s *selection) listImports(c Change) bool {
	readers := s.ix.readers[path.Dir(c.Path)+"/"]
	if len(readers) == 0 || c.Status != 'M' {
		// Such a test runs for a file that came or went (change).
		return false
	}
	gained, lost, _ := s.importsMoved(c, false)
	reached := false
	for _, at := range readers {
		opened := s.ix.opened(at, path.Dir(c.Path)+"/") + ", whose file " + c.Path
		if len(gained) > 0 {
			reached = s.pick(at, opened+" imports "+strings.Join(gained, ", ")+", which it did not") || reached
		}
		if len(lost) > 0 {
			reached = s.pick(at, opened+" no longer imports "+strings.Join(lost, ", ")) || reached
		}
	}
	return reached
}

// reorders says why the packages of the test binary of the package binary may
// start in another order, in a way that can be told, for an import of the
// package at the path imported that the package in dir importer has in one of
// the trees before the change and after it alone; "" where they do not.
func (s *selection) reorders(binary, importer, imported, when string) string {
	return s.toldOnce("reorders", []string{binary, importer, imported, when}, func() string { return s.judgeEdge(binary, importer, imported, when) })
}

// toldOnce keeps a judgement of the start order for every selection of the
// plan: it depends on the trees and the map alone.
func (s *selection) toldOnce(what string, of []string, judge func() string) string {
	key := strings.Join(slices.Concat([]string{what, s.treeName(true)}, of), " ")
	why, ok := s.start.moved[key]
	if !ok {
		why = judge()
		s.start.moved[key] = why
	}
	return why
}

// judgeEdge is reorders' judgement.
func (s *selection) judgeEdge(binary, importer, imported, when string) string {
	if !s.hasGo(importer) && !s.in.Config.GeneratedDir(importer) {
		// It starts no more, and nor does anything wait for it.
		return ""
	}
	from := s.waitsIn(binary, importer)
	if from(false).waits[imported] {
		return ""
	}
	if _, ok := s.in.Config.PackageDir(imported); !ok {
		s.outsideAtHand(binary)
	}
	if s.neverPlaced(imported) || s.settled(from, s.in.Config.ImportPath(importer), imported) {
		return ""
	}
	return s.tells(binary, importer, false, when)
}

// tells says why it may matter that the package importer of the test binary of
// the package binary, and all that waits for it, start later or earlier than
// they did, "" where it does not (inOrder, movers); or, where external is set, the
// external test package of binary.
func (s *selection) tells(binary, importer string, external bool, when string) string {
	return s.toldOnce("tells", []string{binary, importer, strconv.FormatBool(external), when}, func() string {
		return s.inOrder(binary, when, func() string {
			if linked, listed := s.ix.linked[binary]; listed {
				// The list may hold more than the binary links, what a pass with other
				// tags does: that does no harm here.
				if unknown := s.landedImports(binary, linked, nil); unknown != "" {
					return moved + unknown
				}
			}
			if external {
				return s.movers(binary, true, when)
			}
			return s.movers(binary, false, when, importer, binary)
		})
	})
}

// placeMoves reports whether a changed file may give its package a place in
// the order the packages start in, or take it: later for a value that the file
// now has a variable made with at start, earlier for one that it did and does
// no more, and "" where the package surely has a place in any case, or no such
// value changed. A package that makes one of a proto file's descriptor waits for
// the code generated from that file, which has an init function.
func (s *selection) placeMoves(c Change, binary string) string {
	dir := path.Dir(c.Path)
	vars, fromProto := s.changedVars(c)
	if len(vars) == 0 || fromProto || s.steady(dir).starts {
		return ""
	}
	was, is := s.before(c.Path), s.judged(c.Path)
	made := func(src []byte) bool {
		names := madeAtStart(src)
		return slices.ContainsFunc(vars, func(name string) bool { return names[name] })
	}
	when := ""
	switch {
	case made(is) || constantTurned(was, is):
		when = later
	case made(was):
		when = earlier
	}
	if when == "" || s.surely(dir, "", false).placed {
		return ""
	}
	s.outsideAtHand(binary)
	if s.surely(dir, "", true).placed {
		return ""
	}
	return when
}

// changedVars returns the package-level variables of a changed Go file that
// came, went or changed (GoChange.Vars), from the version before the change,
// and whether one is made of a proto file's descriptor (GoChange.FromProto).
func (s *selection) changedVars(c Change) (vars []string, fromProto bool) {
	change, _ := s.changeOf(c, true)
	if s.againstBase(c.Path) {
		return s.ownChange(c.Path, nil).Vars, change.FromProto
	}
	return change.Vars, change.FromProto
}

// replaces says why the packages of the binary of the test at place at may
// start in another order, in a way that can be told, where the package in dir
// gets a place in that order or loses it; "" where they do not. Each package
// that imports it then waits for it or does no more, the test files' among
// them. What they wait for by it alone does not count.
func (s *selection) replaces(at int, dir, when string) string {
	binary, imported := s.in.Map.Tests[at].Package, s.in.Config.ImportPath(dir)
	s.outsideAtHand(binary)
	users := slices.Concat(s.ix.importers[dir], s.madeUsers(dir))
	for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
		if strings.HasSuffix(c.Path, ".go") {
			users = append(users, path.Dir(c.Path))
		}
	}
	for _, user := range sortedSet(users) {
		if links, known := s.linksBefore(at, s.in.Config.ImportPath(user)); known && !links || user == binary+"_test" {
			continue
		}
		// The map alone speaks for one that the tree does not hold and that did
		// not go: generated code.
		if held := s.hasGo(user); held && !slices.Contains(s.startFacts(user).imports, imported) || !held && s.goChanged(user) {
			continue
		}
		if s.settled(func(outside bool) startWalk { return s.surely(user, imported, outside) }, s.in.Config.ImportPath(user), imported) {
			continue
		}
		if why := s.tells(binary, user, false, when); why != "" {
			return why
		}
	}
	for _, external := range []bool{false, true} {
		if !slices.ContainsFunc(s.testFilesOf(binary, external, false), func(file string) bool {
			specs, _ := importSpecs(s.in.Source.New(file))
			return importsPath(specs, imported)
		}) {
			continue
		}
		_, own := s.testImporter(binary, external)
		if s.settled(func(outside bool) startWalk { return s.surelyTests(binary, imported, external, outside) }, own, imported) {
			continue
		}
		if why := s.tells(binary, binary, external, when); why != "" {
			return why
		}
	}
	return ""
}

// unlinked says what may be gone from the start of the test binary of the
// package binary once a file of the package in dir importer no longer imports
// the package at the path imported: a package that nothing is sure to link into
// it any more (stillLinked), and that may have acted when the binary started.
// "" where there is none.
func (s *selection) unlinked(binary, importer, imported string) string {
	if slices.Contains(s.steady(importer).imports, imported) {
		return ""
	}
	s.outsideAtHand(binary)
	still, seen := s.stillLinked(binary), map[string]bool{imported: true}
	for queue := []string{imported}; len(queue) > 0; queue = queue[1:] {
		gone := queue[0]
		if gone == "unsafe" || still[gone] {
			continue
		}
		dir, ok := s.packageAt(gone)
		if !ok {
			return gone + " may be gone from the binary, and what it did at start cannot be told"
		}
		facts := s.factsBefore(dir)
		if facts.acts != "" {
			return gone + " may be gone from the binary, with what it did at start: " + facts.acts
		}
		for _, next := range facts.imports {
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return ""
}

// stillLinked returns the import paths that the test binary of the package in
// dir surely links in the tree under test: what its test files and the files of
// every build bring, and what go test links into every test binary. The tests of
// an imported map ran against a program instead: what it links starts at the
// packages that no other of it imports, by the map.
func (s *selection) stillLinked(dir string) map[string]bool {
	key := "links " + dir
	if links, ok := s.start.walks[key]; ok {
		return links
	}
	roots, links := []string{dir}, map[string]bool{}
	for importPath := range s.ix.linked[dir] {
		root, ok := s.in.Config.PackageDir(importPath)
		if s.in.Map.Imported && ok && !slices.ContainsFunc(s.ix.importers[root], func(user string) bool { return s.ix.linked[dir][s.in.Config.ImportPath(user)] }) {
			roots = append(roots, strings.TrimSuffix(root, "_test"))
		}
	}
	walks := []map[string]bool{testBinaryStd}
	for _, root := range roots {
		links[s.in.Config.ImportPath(root)] = true
		walks = append(walks, s.testWalk(root, false, false), s.testWalk(root, true, false))
	}
	for _, brought := range walks {
		for importPath := range brought {
			links[importPath] = true
			if _, ok := s.in.Config.PackageDir(importPath); ok {
				continue
			}
			if at, ok := s.packageAt(importPath); ok {
				for imported := range s.surely(at, "", true).waits {
					links[imported] = true
				}
			}
		}
	}
	s.start.walks[key] = links
	return links
}

// waitsIn returns what the package in dir importer surely waits for in the test
// binary of the package binary: the go command builds the package under test
// into its own with its test files.
func (s *selection) waitsIn(binary, importer string) func(outside bool) startWalk {
	return func(outside bool) startWalk {
		if outside {
			s.outsideAtHand(binary)
		}
		if importer == binary {
			return s.surelyTests(binary, "", false, outside)
		}
		return s.surely(importer, "", outside)
	}
}

// outsideAtHand has the source read, all at once, the packages outside the
// workspace that the test binary of the package binary links, but for those that
// another binary had it read: what follows asks for many of them one by one.
func (s *selection) outsideAtHand(binary string) {
	src, ok := s.in.Source.(OutsideSource)
	if !ok || s.start.gathered[binary] {
		return
	}
	s.start.gathered[binary] = true
	var paths []string
	for importPath := range s.ix.linked[binary] {
		if _, ok := s.in.Config.PackageDir(importPath); !ok && !s.start.asked[importPath] {
			s.start.asked[importPath] = true
			paths = append(paths, importPath)
		}
	}
	if len(paths) == 0 {
		return
	}
	slices.Sort(paths)
	src.Outside(paths...)
}

// settled reports whether the package at the path imported surely starts before
// the package at the path importer, by what that one surely waits for: from,
// without what lies outside the workspace, and with it where that does not show
// it. A keeper that waits for the package itself, or for another by it alone, says
// nothing of that.
func (s *selection) settled(from func(outside bool) startWalk, importer, imported string) bool {
	for _, outside := range []bool{false, true} {
		if _, ok := s.in.Source.(OutsideSource); outside && !ok {
			break
		}
		walk := from(outside)
		if walk.waits[imported] || walk.placed && s.startsBefore(imported, importer, walk.waits, outside) {
			return true
		}
		for keeper := range walk.waits {
			if s.keyOf(keeper) <= s.keyOf(imported) {
				continue
			}
			dir, ok := s.startAt(keeper, outside)
			if !ok {
				continue
			}
			if held := s.surely(dir, imported, outside); held.placed && s.startsBefore(imported, keeper, held.waits, outside) {
				return true
			}
		}
	}
	return false
}

// startsBefore reports whether the package at an import path is sure to start
// before the one at the path keeper, which has a place in the order the packages
// start in and surely waits for waits.
func (s *selection) startsBefore(importPath, keeper string, waits map[string]bool, outside bool) bool {
	seen, taken := map[string]bool{importPath: true}, startKey(keeper)
	for queue := []string{importPath}; len(queue) > 0; queue = queue[1:] {
		at := queue[0]
		if waits[at] || at == "unsafe" {
			continue
		}
		dir, ok := s.startAt(at, outside)
		if !ok {
			return false
		}
		place := s.placeOf(at, dir)
		if place.never {
			continue
		}
		if !place.told || place.key >= taken {
			return false
		}
		for _, next := range place.imports {
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return true
}

// startPlace is what startsBefore asks of a package, the same for every keeper:
// whether it never has a place in the order the packages start in (neverPlaced),
// its key there, and what it imports, told where that can be (everyImport).
type startPlace struct {
	never, told bool
	key         string
	imports     []string
}

// placeOf returns the startPlace of the package at an import path, which lies in
// dir. A plan holds the same packages against one keeper after the other.
func (s *selection) placeOf(importPath, dir string) startPlace {
	key := s.treeName(true) + " " + importPath
	place, ok := s.start.places[key]
	if !ok {
		place = startPlace{never: s.neverPlaced(importPath), key: startKey(importPath)}
		place.imports, place.told = s.everyImport(dir)
		s.start.places[key] = place
	}
	return place
}

// startAt is packageAt, but that it knows a package outside the workspace only
// where outside is set: to read one may take the go command.
func (s *selection) startAt(importPath string, outside bool) (dir string, ok bool) {
	if outside {
		return s.packageAt(importPath)
	}
	return s.in.Config.PackageDir(importPath)
}

// startKey is the name of the linker's symbol of a package's inittask, by which
// it orders the packages that are ready to start (initKey).
func startKey(importPath string) string { return pathToPrefix(importPath) + "..inittask" }

// keyOf is startKey, made once for each package of a plan.
func (s *selection) keyOf(importPath string) string {
	key, ok := s.start.keys[importPath]
	if !ok {
		key = startKey(importPath)
		s.start.keys[importPath] = key
	}
	return key
}

// hasGo reports whether the tree under test has a Go file of the package in dir,
// test files left out. The source is asked once for each: every test binary asks
// it of much the same ones.
func (s *selection) hasGo(dir string) bool {
	has, ok := s.start.hasGo[dir]
	if !ok {
		has = len(s.in.Source.GoFiles(dir)) > 0
		s.start.hasGo[dir] = has
	}
	return has
}

// startsOf returns what the package in dir does at start in the tree under test
// and in the one before the change, of those that hold it; none of generated
// code, which no tree does.
func (s *selection) startsOf(dir string) []*startFacts {
	var facts []*startFacts
	if s.in.Config.GeneratedDir(dir) {
		return nil
	}
	if s.hasGo(dir) {
		facts = append(facts, s.startFacts(dir))
	}
	if s.goChanged(dir) {
		if before := s.factsBefore(dir); before.held {
			facts = append(facts, before)
		}
	}
	return facts
}

// neverPlaced reports whether the package at an import path has no place in the
// order the packages start in, before the change and after it (placeless).
func (s *selection) neverPlaced(importPath string) bool {
	dir, ok := s.packageAt(importPath)
	if !ok {
		return false
	}
	facts := s.startsOf(dir)
	return len(facts) > 0 && !slices.ContainsFunc(facts, func(facts *startFacts) bool { return !facts.placeless() })
}

// everyImport returns what the files of the package in dir import, those of
// every build, before the change and after it; ok is false where that cannot be
// told.
func (s *selection) everyImport(dir string) (imports []string, ok bool) {
	facts := s.startsOf(dir)
	for _, version := range facts {
		if !version.readable {
			return nil, false
		}
		imports = append(imports, version.imports...)
	}
	return imports, len(facts) > 0
}

// filesBefore returns the Go files of the package in dir that the tree before
// the change has.
func (s *selection) filesBefore(dir string) []string {
	return slices.DeleteFunc(s.filesAtMap(dir, false), func(file string) bool { return s.before(file) == nil })
}

// factsBefore is startFacts of the tree before the change: what the package in
// dir imported, whether it had anything to run at start, and why it may have
// acted then.
func (s *selection) factsBefore(dir string) *startFacts {
	if !s.goChanged(dir) {
		return s.startFacts(dir)
	}
	key := s.treeName(true) + " " + dir
	if facts, ok := s.start.former[key]; ok {
		return facts
	}
	files, parsed, imports, values := s.filesBefore(dir), map[string]*ast.File{}, map[string]bool{}, false
	for _, file := range files {
		tree, err := parser.ParseFile(token.NewFileSet(), "", s.before(file), parser.SkipObjectResolution|parser.ParseComments)
		if err != nil {
			continue
		}
		parsed[file], values = tree, values || len(valued(tree)) > 0
		for _, spec := range tree.Imports {
			if importPath, err := strconv.Unquote(spec.Path.Value); err == nil {
				imports[importPath] = true
			}
		}
	}
	facts := &startFacts{imports: sortedKeys(imports), held: len(files) > 0, readable: len(files) > 0 && len(parsed) == len(files)}

	facts.bare = facts.readable && len(imports) == 0 && !values
	facts.why, facts.acts, facts.fails = s.startWork(dir, files, parsed, true)
	s.start.former[key] = facts
	return facts
}

// trees are the versions of a file that a plan knows: the one of the tree under
// test, the change's base's and the map's commit's.
func (s *selection) trees() []func(file string) []byte {
	return []func(string) []byte{s.in.Source.New, s.atBase, s.in.Source.Old}
}

// inEach returns the import paths that every one of the sets holds, sorted.
func inEach(sets []map[string]bool) []string {
	return slices.DeleteFunc(sortedKeys(sets[0]), func(importPath string) bool {
		return slices.ContainsFunc(sets[1:], func(set map[string]bool) bool { return !set[importPath] })
	})
}

// steady returns what the files of the package in dir that every build compiles
// (counted) have in common in every tree of the plan. An import that one file
// lost and another gained is one of the package all along.
func (s *selection) steady(dir string) steadyFiles {
	if files, ok := s.start.steady[dir]; ok {
		return files
	}
	trees, files := s.trees(), s.filesAtMap(dir, false)
	if !s.goChanged(dir) {
		trees = trees[:1]
	}
	out, sets := steadyFiles{starts: true}, make([]map[string]bool, len(trees))
	for i, read := range trees {
		starts := false
		sets[i] = map[string]bool{}
		for _, file := range files {
			held, ok := s.countedOnce(file, read(file))
			if !ok {
				continue
			}
			starts = starts || held.init
			for _, importPath := range held.imports {
				if outsidePath(dir) && !domain(dir[1:]) && domain(importPath) {
					// The standard library has copies of its own.
					importPath = "vendor/" + importPath
				}
				sets[i][importPath] = true
			}
		}
		out.starts = out.starts && starts
	}
	out.imports = inEach(sets)
	s.start.steady[dir] = out
	return out
}

// surely returns what the package in dir surely waits for in every tree of the
// plan (steady), of packages outside the workspace too where outside is set.
// The package at the path skip, and what is waited for by it alone, is left
// out; "" leaves out none.
func (s *selection) surely(dir, skip string, outside bool) startWalk {
	key := strings.Join([]string{dir, skip, strconv.FormatBool(outside)}, " ")
	if walk, ok := s.start.surely[key]; ok {
		return walk
	}
	walk := s.walkSteady(s.steady(dir), skip, outside)
	s.start.surely[key] = walk
	return walk
}

// walkSteady is surely's walk from what one package surely imports and runs.
func (s *selection) walkSteady(from steadyFiles, skip string, outside bool) startWalk {
	walk := startWalk{waits: map[string]bool{}}
	for queue := []steadyFiles{from}; len(queue) > 0; queue = queue[1:] {
		walk.placed = walk.placed || queue[0].starts
		for _, importPath := range queue[0].imports {
			if importPath == skip || importPath == "unsafe" || walk.waits[importPath] {
				continue
			}
			walk.waits[importPath] = true
			if dir, ok := s.startAt(importPath, outside); ok {
				queue = append(queue, s.steady(dir))
			}
		}
	}
	return walk
}

// surelyTests is surely of the package of the test files of dir: the package
// itself with them, or its external test package where external is set. What
// waits for the testing package has a place, and starts after every one of
// testBinaryStd.
func (s *selection) surelyTests(dir, skip string, external, outside bool) startWalk {
	key := strings.Join([]string{"test", dir, skip, strconv.FormatBool(external), strconv.FormatBool(outside)}, " ")
	if walk, ok := s.start.surely[key]; ok {
		return walk
	}
	var from steadyFiles
	if !external {
		from = s.steady(dir)
	}
	trees, sets := s.trees(), []map[string]bool{}
	for _, read := range trees {
		imports := map[string]bool{}
		for _, file := range s.filesAtMap(dir, true) {
			src := read(file)
			if src == nil || !unconstrained(file, src) || s.externalTest(dir, src) != external {
				continue
			}
			specs, _ := importSpecs(src)
			for _, spec := range specs {
				imports[spec.path] = true
			}
		}
		sets = append(sets, imports)
	}
	from.imports = sortedSet(slices.Concat(from.imports, inEach(sets)))
	walk := s.walkSteady(from, skip, outside)
	if own := s.in.Config.ImportPath(dir); external && walk.waits[own] {
		for importPath := range s.surelyTests(dir, skip, false, outside).waits {
			walk.waits[importPath] = true
		}
	}
	if walk.waits["testing"] {
		walk.placed = true
		for importPath := range testBinaryStd {
			walk.waits[importPath] = true
		}
	}
	s.start.surely[key] = walk
	return walk
}

// constantTurned reports whether a constant of a Go file became a variable, or
// a variable a constant: what names it kept its text, and the compiler lays it
// out in the one case alone.
func constantTurned(old, updated []byte) bool {
	was, had := readGo(old, nil)
	is, has := readGo(updated, nil)
	if !had || !has {
		return false
	}
	for name := range is.decls {
		if was.decls[name] != "" && was.vars[name] != is.vars[name] {
			return true
		}
	}
	return false
}

// madeAtStart returns the package-level variables of a Go file, as
// GoChange.Vars names them, whose value the compiler may have to make when a
// process starts: those declared with one that it is not sure to lay out itself
// (laidOut). None for a file that is not there.
func madeAtStart(src []byte) map[string]bool {
	made := map[string]bool{}
	if src == nil {
		return made
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
	if err != nil {
		return made
	}
	for _, value := range valued(file) {
		if slices.ContainsFunc(value.Values, func(e ast.Expr) bool { return !laidOut(e) }) {
			for _, name := range value.Names {
				made[name.Name] = true
			}
		}
	}
	return made
}

// laidOut reports whether the compiler surely lays out a value in the binary's
// data, so that nothing makes it at start: a literal, true, false and nil, the
// constants made of them, a function literal, and an array or a slice of a basic
// type that holds nothing else.
func laidOut(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.BasicLit, *ast.FuncLit:
		return true
	case *ast.Ident:
		return x.Name == "true" || x.Name == "false" || x.Name == "nil"
	case *ast.ParenExpr:
		return laidOut(x.X)
	case *ast.UnaryExpr:
		return x.Op != token.AND && x.Op != token.ARROW && laidOut(x.X)
	case *ast.BinaryExpr:
		return laidOut(x.X) && laidOut(x.Y)
	case *ast.CompositeLit:
		list, ok := x.Type.(*ast.ArrayType)
		if !ok || !basicType(list.Elt) {
			return false
		}
		return !slices.ContainsFunc(x.Elts, func(e ast.Expr) bool {
			if at, ok := e.(*ast.KeyValueExpr); ok {
				e = at.Value
			}
			return !laidOut(e)
		})
	}
	return false
}

// basicType reports whether a type is written as one of the language's own
// strings, numbers and booleans.
func basicType(e ast.Expr) bool {
	name, ok := e.(*ast.Ident)
	if !ok {
		return false
	}
	declared, ok := types.Universe.Lookup(name.Name).(*types.TypeName)
	if !ok {
		return false
	}
	_, basic := declared.Type().Underlying().(*types.Basic)
	return basic
}
