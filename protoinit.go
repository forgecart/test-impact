// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/forgecart/test-impact/internal/protofile"
)

// The descriptor of a proto file whose generated code is not in the tree.
//
// An initialiser that looks a service or a method up in a generated
// descriptor is pure (pure.go), and the text shows it by the declaration of
// the variable File_<name>_proto in the generated package. A repository that
// generates its code in every build does not commit that package, and the
// plan is made before it is generated: such a lookup was a call of something
// unknown, and one new remote call reached every test of every binary that
// links the package that names it.
//
// The proto file says what the generated package declares: the generator
// makes, in the package the file's go_package names, one variable
// File_<name>_proto of the type protoreflect.FileDescriptor, and sets it in
// an init function of the same file. So where no Go file of the package
// declares the name, or only one that a build left in the working tree
// (leftByABuild), the proto file answers for it (protoVar), and the lookup
// is judged as one in a generated file of the tree is.
//
// That the initialiser is pure says that it acts on nothing. It does not say
// that the descriptor is the one the tests were recorded with, and the
// change that brings a lookup often brings the rpc it looks up. As long as
// the lookup was unknown, every test of the binaries ran, whatever else the
// proto file changed. So a proto file answers only where its change can
// reach no test but those picked here, as far as the code shows it. What
// speaks for that is this, and what no text shows protoseers.go says:
//
//   - What was there is generated as before, but for the comments the
//     generator copies. Every proto file that changed since the map's commit
//     has only gained declarations: each statement it had stands in it with
//     the same words in the same order, and no field that came may take the
//     Go name of one that was there (protofile.Added).
//     None of the names that came is a word of the old file, nor of a proto
//     file that imports it, where a type of that name would take the place
//     of the one the word meant before.
//   - What came is a declaration no code of the map's commit names: a
//     message, an enum, a service, an rpc or a field. Code that is new or
//     changed is judged as such. Code that was there can meet the newcomer
//     in the ways protoseers.go lists, and the tests in which it can are
//     picked (protoSeers).
//   - The tests that executed code generated from a changed proto file, and
//     those that read its descriptor, are picked for the file itself
//     (protoFile), and so is one test of each binary that links the code of
//     a service that gained an rpc, which code written by hand may no longer
//     serve (pickServed).
//   - What is generated may not build, or may clash with another
//     declaration as the binary starts, alike in every test of the binary:
//     the cheapest test of each one that links the package runs.
//
// Whatever else the proto files show, or do not show, leaves the lookup
// unknown, and every test of the binaries runs as before: another change
// than an addition, a proto file that came, went or does not parse, a file
// of the generator that changed, a Go file of the generated package that
// changed, a file two proto files could answer for.

// protoSources is what the proto files code is generated from say of the
// packages generated from them. It is read once for a selection, which
// shares it with the selection of stale, and those of one plan at several
// levels share it (judgeLevels).
type protoSources struct {
	read bool
	// problem says why no proto file answers; "" where they do.
	problem string
	// declares is the proto file whose generated code declares a
	// descriptor's variable, by "<directory of the package> <name>"; ""
	// where two may.
	declares map[string]string
	// names are the names of the proto files, without their directories and
	// their ending.
	names map[string]bool
	// types are the messages and the enums the proto files of a generated
	// package declare, as its code names them, and services their services, by
	// the package's directory.
	types, services map[string][]string
	// changed are the files that differ from the map's commit, and touched
	// is one of them that is a Go file, no test file, by its directory.
	changed map[string]bool
	touched map[string]string
	// tree holds the files of the tree under test, and each directory one
	// lies under, with its closing slash.
	tree map[string]bool
	// gained are the changed proto files, those that gained nothing but a
	// comment among them, and newcomers what they gained, as Go code could
	// meet it; sighted are the Go
	// files that were asked whether they do, and tested the packages whose
	// test files were, by directory.
	gained    []gainedProto
	newcomers newcomers
	sighted   map[string]sighted
	tested    map[string]tested
	// seen are the tests that can see what was gained, by the levels they
	// are asked for at (protoSeers), and apart is what the selections that
	// find them share (reading.withoutProtos).
	seen  map[Levels]*protoSeen
	apart *reading
}

// gainedProto is a proto file that only gained declarations since the map's
// commit: the package its code goes to and the name in that package's
// clause, what the file gained, and the proto files that import it, directly
// or through others. messages are those that gained a field, as the generated
// code names them, and asked the services that gained an rpc; types and
// services are all that the proto files of the package declare (protoSources).
type gainedProto struct {
	file, dir, pkg  string
	added           []protofile.Addition
	importers       []string
	messages        map[string]bool
	asked           []string
	types, services []string
}

// protoAnswers counts the variables proto files answered for while one
// file's initialisers were judged, and holds why they did not.
type protoAnswers struct {
	count   int
	refused string
}

// answered returns how many variables proto files answered for so far; none
// for a resolver that does not ask them.
func (r *typeResolver) answered() int {
	if r == nil || r.protos == nil {
		return 0
	}
	return r.protos.count
}

// resolverWithProtos is resolver that also asks the proto files, for the
// initialisers of a changed file and of those that name a changed
// declaration: a variable that a package of generated code declares and the
// tree does not hold is answered by the proto file (protoVar).
func (s *selection) resolverWithProtos(dir string, old bool, answers *protoAnswers) *typeResolver {
	r := s.resolver(dir, old)
	r.protos = answers
	r.vars = func(name string) (pureVar, bool) {
		v, ok := s.pureVarIn(dir, old, name)
		v.scope.types = r
		return v, ok
	}
	r.importedVars = func(importPath, name string) (pureVar, bool) {
		inner, ok := s.in.Config.PackageDir(importPath)
		if !ok {
			return pureVar{}, false
		}
		if v, ok := s.pureVarIn(inner, old, name); ok && !s.leftByABuild(inner, name) {
			v.scope.types = s.resolverWithProtos(inner, old, answers)
			return v, true
		}
		return s.protoVar(inner, old, name, answers)
	}
	return r
}

// protoVar returns the descriptor's variable of that name which the code
// generated from a proto file declares in the package at dir, in the map's
// commit when old is true, else in the tree under test: declared and set as
// the generator writes it. ok is false where a Go file of the package
// declares the name, or may (one does not parse, or changed), and where no
// proto file answers.
func (s *selection) protoVar(dir string, old bool, name string, answers *protoAnswers) (v pureVar, ok bool) {
	if !strings.HasPrefix(name, "File_") || s.declaredIn(dir, old)(name) && !s.leftByABuild(dir, name) {
		return pureVar{}, false
	}
	sources := s.protoSources()
	if sources.problem != "" {
		answers.refused = sources.problem
		return pureVar{}, false
	}
	if sources.declares[dir+" "+name] == "" {
		return pureVar{}, false
	}
	if changed := sources.touched[dir]; changed != "" {
		answers.refused = changed + " changed, a Go file of the generated package"
		return pureVar{}, false
	}
	declared := pureNames([][]byte{[]byte("package generated\n\nimport \"" + protoreflectPath + "\"\n\nvar " + name + " protoreflect.FileDescriptor\n\nfunc init() { " + name + " = nil }\n")}, nil)
	known := s.resolver(dir, old)
	v = pureVar{packageVar: declared.vars[name], key: dir + " " + name}
	v.scope = newInitScope(v.imports, known, nilConversions{isStruct: known.structTypes(), bare: true})
	answers.count++
	return v, true
}

// leftByABuild reports whether a descriptor's variable that a proto file of
// the tree answers for is one a build declared too: in a Go file of the
// working tree that git ignores, and that the tree under test does not hold.
// The proto file answers for it as it does where nothing was built, and the
// plan is the same.
func (s *selection) leftByABuild(dir, name string) bool {
	if !strings.HasPrefix(name, "File_") {
		return false
	}
	p := s.protoSources()
	_, answers := p.declares[dir+" "+name]
	return answers && slices.ContainsFunc(s.in.Source.GoFiles(dir), func(file string) bool {
		return !p.tree[file] && bytes.Contains(s.in.Source.New(file), []byte(name))
	})
}

// protoSources reads the proto files code is generated from, once.
func (s *selection) protoSources() *protoSources {
	if p := s.protos; !p.read {
		*p = protoSources{read: true, declares: map[string]string{}, names: map[string]bool{}, types: map[string][]string{}, services: map[string][]string{}, changed: map[string]bool{}, touched: map[string]string{}, tree: map[string]bool{}, sighted: map[string]sighted{}, tested: map[string]tested{}, seen: map[Levels]*protoSeen{}}
		p.problem = s.readProtos(p)
	}
	return s.protos
}

// readProtos reads the proto files of the tree under test into p, and says
// why they cannot answer for generated code that is not there, "" where they
// can.
func (s *selection) readProtos(p *protoSources) (problem string) {
	cfg, source := s.in.Config, s.in.Source
	lister, ok := source.(ListSource)
	var files []string
	if ok {
		files, ok = lister.List()
	}
	if !ok {
		return "the files of the tree cannot be listed"
	}
	sources := map[string]protofile.File{}
	for _, file := range files {
		p.tree[file] = true
		for dir := path.Dir(file); dir != "." && dir != "/" && !p.tree[dir+"/"]; dir = path.Dir(dir) {
			p.tree[dir+"/"] = true
		}
		if !cfg.ProtoSource(file) {
			continue
		}
		src := source.New(file)
		if sources[file], ok = protofile.Parse(src); !ok {
			problem = cmp.Or(problem, file+" cannot be read")
		}
		p.names[strings.TrimSuffix(path.Base(file), ".proto")] = true
		dir, _, ok := goPackage(src, cfg)
		if !ok {
			continue
		}
		types, services := sources[file].Declares()
		for _, name := range types {
			p.types[dir] = append(p.types[dir], camelCase(name, true))
		}
		p.services[dir] = append(p.services[dir], services...)
		for _, name := range DescriptorVars(file) {
			key := dir + " " + name
			if _, twice := p.declares[key]; twice {
				file = ""
			}
			p.declares[key] = file
		}
	}
	if problem != "" {
		return problem
	}
	for _, c := range append(slices.Clone(s.in.Changes), s.in.Since...) {
		if p.changed[c.Path] {
			continue
		}
		p.changed[c.Path] = true
		if cfg.ProtoSource(c.Path) {
			gained, problem := s.gainedProto(c.Path, sources)
			if problem != "" {
				return problem
			}
			gained.types, gained.services = p.types[gained.dir], p.services[gained.dir]
			p.gained = append(p.gained, gained)
			continue
		}
		if strings.HasSuffix(c.Path, ".go") {
			if !strings.HasSuffix(c.Path, "_test.go") {
				p.touched[path.Dir(c.Path)] = c.Path
			}
			continue
		}
		root := cfg.Generated.Proto.Root
		if moduleFile(c.Path) || strings.HasPrefix(path.Base(c.Path), "buf.") || root != "" && strings.HasPrefix(c.Path, root+"/") && !inTestdata(c.Path) {
			return c.Path + " changed, which may say how the code is generated"
		}
	}
	slices.SortFunc(p.gained, func(a, b gainedProto) int { return strings.Compare(a.file, b.file) })
	return ""
}

// gainedProto holds a changed proto file against its version of the map's
// commit: what it gained, or why that is not all that changed. sources are
// the proto files of the tree under test.
func (s *selection) gainedProto(file string, sources map[string]protofile.File) (gained gainedProto, problem string) {
	before, after := s.in.Source.Old(file), s.in.Source.New(file)
	switch {
	case before == nil:
		return gained, file + " is new"
	case after == nil:
		return gained, file + " is gone"
	}
	old, ok := protofile.Parse(before)
	if !ok {
		return gained, file + " cannot be read at the map's commit"
	}
	added, why := protofile.Added(old, sources[file])
	if why != "" {
		return gained, file + " changed in more than what it gained: " + why
	}
	dir, pkg, ok := goPackage(after, s.in.Config)
	if !ok {
		return gained, file + " names no go_package of the workspace"
	}
	gained = gainedProto{file: file, dir: dir, pkg: pkg, added: added, messages: map[string]bool{}}
	// The file and those that import it, as the map's commit has them. One
	// that cannot be read there changed too, and is refused itself.
	reading := map[string]protofile.File{file: old}
	for queue := []string{file}; len(queue) > 0; queue = queue[1:] {
		for _, importer := range slices.Sorted(maps.Keys(sources)) {
			if _, had := reading[importer]; had || !slices.ContainsFunc(sources[importer].Imports, func(name string) bool { return strings.HasSuffix("/"+queue[0], "/"+name) }) {
				continue
			}
			reading[importer], _ = protofile.Parse(s.in.Source.Old(importer))
			gained.importers, queue = append(gained.importers, importer), append(queue, importer)
		}
	}
	for _, a := range added {
		if a.Kind == "rpc" || a.Kind == "field" {
			grown := strings.Join(a.In, "_")
			switch {
			case !plainGoName(grown):
				return gained, file + " gained the " + a.Kind + " " + a.Name + " of " + grown + ", which the generated code names otherwise"
			case a.Kind == "field":
				gained.messages[grown] = true
			case !slices.Contains(gained.asked, grown):
				gained.asked = append(gained.asked, grown)
			}
			continue
		}
		for _, reader := range slices.Sorted(maps.Keys(reading)) {
			if reading[reader].Mentions(a.Name) {
				return gained, file + " gained the " + a.Kind + " " + a.Name + ", a word " + reader + " held already and may mean something else by now"
			}
		}
	}
	return gained, ""
}

// plainGoName reports whether the Go code generated for a message or a
// service names it as the proto file does, with a "_" between the names of
// messages within one another: every part between underscores starts with a
// capital.
func plainGoName(name string) bool {
	for part := range strings.SplitSeq(name, "_") {
		if part == "" || part[0] < 'A' || part[0] > 'Z' {
			return false
		}
	}
	return true
}

// pickLive picks for the changed initialisers of a file of the package in
// dir which proto files were asked about: as pickInitialisers does, and
// where one is pure because a proto file showed it, the cheapest test of
// each binary that links the package, which sees whether what is generated
// anew builds and starts, and the tests of those binaries that can see what
// the proto files gained (protoSeers). At the level startup=probe, which
// picks the cheapest test alone for an initialiser that is not pure, it does
// so here, and the others are withheld.
func (s *selection) pickLive(dir, reason, impure string, probe, fromProto bool, protos *protoAnswers) bool {
	refused := protos.refused
	if impure == "" && fromProto {
		seen := s.protoSeers()
		if seen.problem == "" {
			picked := s.pickCheapest(dir, reason+": it only reads the descriptor of a proto file, whose code is generated anew: the cheapest test of its binary")
			if s.narrowed(RuleStartup, levelProbe) {
				s.withhold(func() bool { return s.pickSeers(dir, reason, seen) })
				return picked
			}
			return s.pickSeers(dir, reason, seen) || picked
		}
		impure, refused = "it reads the descriptor of a proto file", seen.problem
	}
	if impure != "" && refused != "" {
		s.notes = append(s.notes, reason+": the proto files do not show that it reaches no other test: "+refused)
	}
	return s.pickInitialisers(dir, reason, impure, probe)
}

// pickSeers picks the tests of the binaries that link the package in dir
// which can see what the proto files gained since the map's commit.
func (s *selection) pickSeers(dir, reason string, seen *protoSeen) bool {
	picked := false
	for _, at := range s.ix.linkers[dir] {
		if how, sees := seen.how[at]; sees {
			picked = s.pick(at, reason+": it only reads the descriptor of a proto file, and the test can see what the proto files gained: "+how) || picked
		}
	}
	s.withhold(func() bool {
		for _, at := range s.ix.linkers[dir] {
			if seen.withheld[at] {
				s.pick(at, reason)
			}
		}
		return false
	})
	return picked
}
