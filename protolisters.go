// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/forgecart/test-impact/internal/protofile"
)

// Which tests a declaration that came to a proto file reaches by itself.
//
// The tests that executed the code generated from the file, and those whose
// test files name its descriptor, are picked for any change of it
// (protoFile). A declaration that came can break others. About one landing in
// twenty of a large workspace changes a proto file, so what picks them is kept
// to what few tests do:
//
//   - A test that holds what a descriptor lists against a list of its own, or
//     renders or writes it, finds one entry more. So the tests are picked that
//     executed, or whose test files hold, code that lists a descriptor, a
//     registry of them or gRPC's description of a service, or hands one on,
//     and those that read generated files: by the go command, by the name of
//     the file, its directory or its package, or by an embed pattern.
//   - A hand-written type that serves a service, or stands in for one, lacks
//     the method of an rpc that came. Its binary does not build, in each of
//     its tests alike: the cheapest test of each binary that links the package
//     with the service's interfaces shows it.
//
// The first are looked for as protoseers.go does, but not in the ways of its
// that much code has and hardly any uses to see what came. It passes by code
// that names a message that gained a field, asks a Go type for its fields and
// methods, holds the newcomer's name in a text, or writes the fields that are
// not set; code that ran messages of a file that imports the changed one; and
// code of another generator, whether or not the tree holds it. A lookup in the
// descriptor that came or changed asks for all of these (pickLive), since
// without them it runs every test of its binaries.
//
// What came is told by the names of the declarations alone
// (protofile.Came), whatever else changed in the file or beside it: an import
// that came with an rpc hides nothing here. A proto file that is new gained
// all it declares.

// everyKind are the additions that stand for those of a file that cannot be
// read: one of each kind.
var everyKind = []protofile.Addition{{Kind: "rpc"}, {Kind: "message"}, {Kind: "enum"}, {Kind: "service"}, {Kind: "field"}}

// gainedDeclaration picks the tests that can see a declaration that came to a
// changed proto file, beside those that executed its code or name its
// descriptor. In the stale pass it picks none: what came is in no code that a
// test of an older record runs, and the gate of the landing ran those that see
// it.
func (s *selection) gainedDeclaration(file string) bool {
	if s.sinceBase {
		return false
	}
	p := s.protoListers()
	at := slices.IndexFunc(p.gained, func(g gainedProto) bool { return g.file == file })
	if at < 0 {
		return false
	}
	reached := s.unbuiltServers(p, p.gained[at])
	if len(p.tree) == 0 {
		s.note(file + ": which tests list what it gained is not told: the files of the tree cannot be listed")
		return reached
	}
	seen, came := s.protoSeers(p), cameTo(p.gained)
	for _, at := range slices.Sorted(maps.Keys(seen.how)) {
		reached = s.pick(at, seen.how[at]+", and "+came) || reached
	}
	s.withhold(func() bool {
		for at := range seen.withheld {
			s.pick(at, came)
		}
		return false
	})
	return reached
}

// protoListers returns what the proto files of the change gained, to be asked
// who lists it. It is read once for a plan, and shares what protoSources read
// of the tree.
func (s *selection) protoListers() *protoSources {
	all := s.protoSources()
	if all.listers != nil {
		return all.listers
	}
	p := *all
	p.listing, p.problem, p.gained, p.newcomers, p.apart = true, "", nil, newcomers{}, nil
	p.changed, p.landed = map[string]bool{}, map[string]bool{}
	p.sighted, p.tested, p.seen = map[string]sighted{}, map[string]tested{}, map[Levels]*protoSeen{}
	for _, c := range s.in.Since {
		p.changed[c.Path], p.landed[c.Path] = true, true
	}
	for _, c := range s.in.Changes {
		p.changed[c.Path] = true
		if !s.in.Config.ProtoSource(c.Path) {
			continue
		}
		if g := s.cameProto(c.Path); len(g.added) > 0 {
			p.gained = append(p.gained, g)
		}
	}
	slices.SortFunc(p.gained, func(a, b gainedProto) int { return strings.Compare(a.file, b.file) })
	all.listers = &p
	return all.listers
}

// cameProto returns what a proto file gained since the map's commit, whatever
// else changed in it: nothing for one that went, or whose go_package names no
// directory of the workspace, for which every test runs (protoFile).
func (s *selection) cameProto(file string) gainedProto {
	before, after := s.in.Source.Old(file), s.in.Source.New(file)
	dir, pkg, ok := goPackage(after, s.in.Config)
	if after == nil || !ok {
		return gainedProto{}
	}
	g := gainedProto{file: file, dir: dir, pkg: pkg}
	old, okBefore := protofile.Parse(before)
	updated, ok := protofile.Parse(after)
	if g.unread = !ok || !okBefore; g.unread {
		g.added = everyKind
		return g
	}
	g.added = protofile.Came(old, updated)
	return g
}

// cameTo words for a reason what proto files gained.
func cameTo(gained []gainedProto) string {
	g := gained[0]
	what := fmt.Sprintf("%s gained the %s %s", g.file, g.added[0].Kind, g.added[0].Name)
	if more := len(g.added) - 1; more > 0 {
		what += fmt.Sprintf(" and %d more", more)
	}
	if g.unread {
		what = g.file + ", which cannot be read, may have gained a declaration"
	}
	if more := len(gained) - 1; more > 0 {
		what += fmt.Sprintf(", as did %d more of the changed proto files", more)
	}
	return what
}

// unbuiltServers picks the cheapest test of each binary that links the
// interfaces of a service that gained an rpc: a hand-written type of the binary
// that has the methods of one, to serve it or in its stead, may lack the new
// one, and the binary does not build then.
func (s *selection) unbuiltServers(p *protoSources, g gainedProto) bool {
	at := slices.IndexFunc(g.added, func(a protofile.Addition) bool { return a.Kind == "rpc" })
	if at < 0 {
		return false
	}
	what := cameTo([]gainedProto{{file: g.file, added: g.added[at : at+1], unread: g.unread}})
	reached := false
	for _, dir := range s.interfacesOf(p, g) {
		reached = s.pickCheapest(dir, "the cheapest test of its binary, which links the package "+dir+": "+what+", and a hand-written type that serves the service or stands in for it may no longer build") || reached
	}
	return reached
}

// interfacesOf returns the packages that hold the interfaces of the services
// of a proto file: the one connect's generator writes under the package of the
// messages, where the map has it, and that package itself, where the map does
// not or shows code of another generator in it, such as gRPC's.
func (s *selection) interfacesOf(p *protoSources, g gainedProto) []string {
	under := path.Join(g.dir, g.pkg+"connect")
	if _, ok := s.in.Map.Packages[under]; !ok {
		return []string{g.dir}
	}
	if slices.ContainsFunc(s.ix.byDir[g.dir], func(at int) bool {
		file, _ := splitKey(s.in.Map.Funcs[at])
		return !p.generates(file)
	}) {
		return []string{g.dir, under}
	}
	return []string{under}
}
