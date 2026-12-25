// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"path"
	"slices"
	"strings"
)

// What a test binary links as the change comes to it. The map's list says what
// it linked at the map's commit. A landing since may have had one of its packages
// import another that the list does not hold, or have taken the last import of
// one that it holds. So may one that changed what generated code is made from.
// The packages of the tree before the change (linkedIn) show both: a package came
// where one of the binary imports it now, and went where none is sure to. So a
// package that went and that the change brings back is new to the
// binary, with all it does at start, and one that came is not; and the binary is
// one of those that link a package which came to it.
//
// Where the order the packages start in cannot be told (listTold, linkedIn), the
// list is taken as it is.

// landedImporters are what the landings since the map's commit did to what the
// packages import.
type landedImporters struct {
	// dirs are the directories of the packages a Go file of which landed, each
	// with whether one of these is no test file.
	dirs map[string]bool
	// edges are the imports that a file gained or lost, or a package of generated
	// code did or may have.
	edges []landedEdge
}

// landedEdge is an import of a file in dir, one of its test files where test is
// set, that a landing brought or, where came is not set, took. may is set for one
// of generated code that it may have taken or left.
type landedEdge struct {
	dir, path       string
	test, came, may bool
}

// of reports whether an edge is one of the packages of the test binary of the
// package binary, which linked these.
func (e landedEdge) of(cfg *Config, binary string, listed map[string]bool) bool {
	if e.test || e.dir == binary {
		return e.dir == binary
	}
	return listed[cfg.ImportPath(e.dir)]
}

// landedImporters reads the landings, once for the plan.
func (s *selection) landedImporters() *landedImporters {
	if s.start.landings != nil {
		return s.start.landings
	}
	l := &landedImporters{dirs: map[string]bool{}}
	s.start.landings = l
	for _, c := range s.in.Since {
		if !strings.HasSuffix(c.Path, ".go") {
			continue
		}
		dir, test := path.Dir(c.Path), strings.HasSuffix(c.Path, "_test.go")
		l.dirs[dir] = l.dirs[dir] || !test
		was, _ := importSpecs(s.in.Source.Old(c.Path))
		is, _ := importSpecs(s.atBase(c.Path))
		for _, moved := range []struct {
			of, without []importSpec
			came        bool
		}{{is, was, true}, {was, is, false}} {
			for _, spec := range moved.of {
				if !importsPath(moved.without, spec.path) {
					l.edges = append(l.edges, landedEdge{dir: dir, path: spec.path, test: test, came: moved.came})
				}
			}
		}
	}
	if len(s.in.Since) > 0 {
		for _, dir := range sortedKeys(mapKeys(s.in.Map.Packages)) {
			if recorded := s.in.Map.Packages[dir].Builds; len(recorded) > 0 && s.in.Config.GeneratedDir(dir) {
				l.edges = append(l.edges, s.madeEdges(dir, recorded)...)
			}
		}
	}
	return l
}

// madeEdges returns the imports that the landings had a package of generated code
// gain, and those that it lost by them or may have. What sqlc chooses for a type
// is not among the latter: the driver waits for it.
func (s *selection) madeEdges(dir string, recorded []BuildImports) (edges []landedEdge) {
	made := s.madeCode(dir, true)
	if made.why != "" || len(made.sources) == 0 {
		return nil
	}
	for i, b := range made.builds {
		for _, importPath := range without(b.surely, recorded[i].Imports) {
			edges = append(edges, landedEdge{dir: dir, path: importPath, came: true})
		}
		for _, importPath := range without(recorded[i].Imports, b.surely) {
			if may := slices.Contains(b.maybe, importPath); !may || !slices.Contains(sqlcTyped, importPath) {
				edges = append(edges, landedEdge{dir: dir, path: importPath, may: may})
			}
		}
	}
	return edges
}

// landedGo reports whether a landing before the change changed a Go file of the
// package in dir, a test file too where tests is set. While the landings are
// judged themselves (sinceBase), none came before.
func (s *selection) landedGo(dir string, tests bool) bool {
	if s.sinceBase {
		return false
	}
	code, landed := s.landedImporters().dirs[dir]
	return code || landed && tests
}

// baseLinks is how the test binary of a package at the change's base differs
// from the one that the map lists. told is set where the packages of the base
// say it. came are the packages that landings brought, each with whether every
// build links it, and went those that some build links no more.
type baseLinks struct {
	told       bool
	came, went map[string]bool
}

// baseLinks returns the baseLinks of the test binary of the package binary.
func (s *selection) baseLinks(binary string) *baseLinks {
	if s.sinceBase {
		// The change is what landed: the map's list is of the tree before it.
		return &baseLinks{told: s.listTold(binary)}
	}
	base, ok := s.start.bases[binary]
	if !ok {
		base = s.readBaseLinks(binary)
		s.start.bases[binary] = base
	}
	return base
}

// readBaseLinks is baseLinks' reading.
func (s *selection) readBaseLinks(binary string) *baseLinks {
	cfg, listed := s.in.Config, s.ix.linked[binary]
	if !s.listTold(binary) {
		return &baseLinks{}
	}
	came := false
	var lost []string
	for _, e := range s.landedImporters().edges {
		switch {
		case !e.of(cfg, binary, listed):
		case e.came:
			came = came || !listed[e.path]
		case listed[e.path]:
			lost = append(lost, e.path)
		}
	}
	if !came && len(lost) == 0 {
		return &baseLinks{told: true}
	}
	s.outsideAtHand(binary)
	was := s.linkedIn(binary, nil)
	if was.why != "" {
		return &baseLinks{}
	}
	base := &baseLinks{told: true, came: map[string]bool{}, went: map[string]bool{}}
	var links []map[string]bool
	for at, broken := range was.broken {
		if !broken {
			links = append(links, was.linksIn(at, cfg.ImportPath(binary)))
		}
	}
	for importPath := range was.packages {
		in := func(linked map[string]bool) bool { return linked[importPath] }
		if !listed[importPath] && slices.ContainsFunc(links, in) {
			base.came[importPath] = !slices.ContainsFunc(links, func(linked map[string]bool) bool { return !in(linked) })
		}
	}
	// What went hung on an import that a landing took.
	hung := map[string]bool{}
	for queue := lost; len(queue) > 0; queue = queue[1:] {
		if hung[queue[0]] {
			continue
		}
		hung[queue[0]] = true
		if listed[queue[0]] && slices.ContainsFunc(links, func(linked map[string]bool) bool { return !linked[queue[0]] }) {
			base.went[queue[0]] = true
		}
		if p := was.packages[queue[0]]; p != nil {
			for _, built := range p.builds {
				queue = append(queue, built.imports...)
			}
		}
	}
	return base
}

// linksIn returns the packages that the test binary of the package at the path
// own surely links in the build at place at: what its test files bring, and what
// go test links into every test binary.
func (l *linkedPackages) linksIn(at int, own string) map[string]bool {
	links := map[string]bool{}
	for queue := append([]string{own, own + "_test", "testing/internal/testdeps"}, sortedKeys(testBinaryStd)...); len(queue) > 0; queue = queue[1:] {
		p := l.packages[queue[0]]
		if links[queue[0]] || p == nil || len(p.in(at).files) == 0 {
			continue
		}
		links[queue[0]] = true
		queue = append(queue, p.in(at).imports...)
	}
	return links
}

// linksBefore is index.links of the test binary that the change comes to.
func (s *selection) linksBefore(at int, importPath string) (links, known bool) {
	links, known = s.ix.links(at, importPath)
	if !known {
		return links, known
	}
	base := s.baseLinks(s.in.Map.Tests[at].Package)
	if links {
		return !base.went[importPath], true
	}
	return base.came[importPath], true
}

// linkersOf returns the places of the tests whose binary links the package in
// dir as the change comes to it: those the map names, and those of the binaries
// that a landing brought it to.
func (s *selection) linkersOf(dir string) []int {
	linkers := s.ix.linkers[dir]
	if s.sinceBase || !slices.ContainsFunc(s.landedImporters().edges, func(e landedEdge) bool { return !e.may }) {
		return linkers
	}
	if s.start.brought == nil {
		s.start.brought = map[string][]int{}
		for at, t := range s.in.Map.Tests {
			for importPath := range s.baseLinks(t.Package).came {
				if came, ok := s.in.Config.PackageDir(importPath); ok {
					s.start.brought[came] = append(s.start.brought[came], at)
				}
			}
		}
	}
	if came := s.start.brought[dir]; len(came) > 0 {
		return slices.Concat(linkers, came)
	}
	return linkers
}
