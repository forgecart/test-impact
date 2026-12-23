// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/forgecart/test-impact/internal/protofile"
)

// Which tests a changed proto file reaches.
//
// It reached every test that executed code generated from it, whichever
// message changed. A program that asks its generated messages for their
// descriptors as it starts executes some of every file, so a value more in one
// enum reached nearly every end-to-end test.
//
// Now the two versions of the file are held against each other, statement by
// statement (protofile.Compare), and the file reaches:
//
//   - the tests that executed code generated for a message, an enum or a
//     service that changed, came or went, or for one that holds such a one, to
//     the end: a message with a field, a oneof or a map of it, or in which it
//     is declared, in this file or in one that imports it, and an rpc that
//     takes or returns it (protofile.Holders). A message is handled by its
//     holder's code too, and an enum's values are read through the message
//     that holds them, without a call of the enum's own code;
//   - of the other tests that executed code generated from it, those that can
//     meet what changed without executing its code (protoreach.go);
//   - the tests that read its descriptor by its variable (descriptorReaders).
//
// The other tests cannot tell the two versions apart. What a generator writes
// for one message into the code of another of the same file is the raw
// descriptor, which all of them share and which is read when the process
// starts, and the places in its lists: what asks for either is found by the
// second rule. A message that crosses to a process no recording follows is
// written or read in the recorded one by the message's own code: the wire
// changes for no test that did not execute it. A function that went by another
// name is one of those that no declaration of the file explains, which count
// as changed. And Go code that names what went, or what is of another type
// now, no longer builds: it changed with the file, and its tests are picked by
// that.
//
// Every test that executed code generated from the file runs, as before, where
// that cannot be shown (protoChange.whole says why):
//
//   - the file came, went or does not parse, or what changed says something of
//     all of it: its syntax, its package, an import, an option, an extension
//     (protofile.Compare);
//   - an extension is of what changed, or holds it;
//   - a name that came is one that another file registers too, which fails
//     every process at its start;
//   - a file that imports it does not parse, or hands on all it declares
//     (import public), or the files of the tree cannot be listed;
//   - a landing changed the file since the map's commit, and the change's base
//     cannot be read; or code that landed since then can meet what changed,
//     which no record shows (landedSight);
//   - the generated code is part of what one test process builds for the
//     others (Shared), or the map is imported, whose tests run code that no
//     recording follows.
//
// A change in comments and spacing alone changes no code that runs and no
// descriptor, which holds no comment: it reaches the tests that opened the
// file (change), and of those that executed code generated from it the ones
// that read what was generated as a text (textReaders).
//
// None of this reads the generated code. A repository may commit it, and then
// its changed Go files are judged as any others are, or a job may make it, and
// then the map holds the functions of the code made at the map's commit and
// nothing in the tree has them. So a function is told by its name alone, and by
// the declarations of the file at the map's commit and now: whichever of the
// two the map was recorded with, its function is found.

// protoChange is what a changed proto file does to the code generated from it.
type protoChange struct {
	// file is the proto file, dir the directory its Go code goes to, and pkg
	// the name in that package's clause.
	file, dir, pkg string
	// whole says why every test that executed code generated from it runs, ""
	// where only those that what changed reaches do; same is set where nothing
	// changed but comments.
	whole string
	same  bool
	// change is what differs, names are the names of the messages and the enums
	// that changed or hold one that did, and files the versions of the file and
	// of those that import it, with the declarations of each that are among
	// them (protofile.Holders).
	change protofile.Comparison
	names  map[string]bool
	files  map[string][]protofile.File
	held   map[string]map[string]bool
	// funcs are the recorded functions generated for them, each with the proto
	// file it is of.
	funcs map[int]string
	// sources are what the search for other code that can meet them shares
	// between the levels of a plan (protoreach.go), and readers the tests that
	// read the file's descriptor by its variable, by package directory
	// (descriptorReaders).
	sources *protoSources
	readers map[string]descriptorTests
}

// descriptorTests are the tests of a package that read a descriptor, each with
// how, or why every one may.
type descriptorTests struct {
	all   string
	tests map[string]string
}

// protoFile: a changed proto file code is generated from (ProtoSource) reaches
// the tests that executed the code generated for what changed in it, those
// that can meet that otherwise, and those that read its descriptor. Where its
// go_package names no directory of the workspace, nothing says which code it
// makes, and every test runs. judged is false where no recorded test executed
// code generated from it, so that no record says who uses it.
func (s *selection) protoFile(c Change, plan *Plan) (reached, judged bool) {
	src := s.in.Source.New(c.Path)
	if src == nil {
		src = s.in.Source.Old(c.Path)
	}
	gen, pkg, ok := goPackage(src, s.in.Config)
	if !ok {
		plan.Full = append(plan.Full, c.Path+" changed: a proto file whose go_package names no directory of the workspace")
		return true, true
	}
	every := s.generatedFuncs(c.Path, gen)
	judged = len(every) > 0
	of := s.protoChange(c.Path, gen, pkg)
	if of.same {
		return s.textReaders(of, every), judged
	}
	if of.whole != "" {
		reached = s.pickFuncs(every, func(key string) string {
			return "executed " + show(key) + ", generated from " + c.Path + ", which changed"
		})
		return s.descriptorReaders(of) || reached, judged
	}
	what := strings.Join(slices.Sorted(maps.Keys(of.change.Changed)), ", ")
	for _, at := range slices.Sorted(maps.Keys(of.funcs)) {
		key, from := s.in.Map.Funcs[at], c.Path+", which changed in "+what
		if of.funcs[at] != c.Path {
			from = of.funcs[at] + ", which holds what changed in " + c.Path + " (" + what + ")"
		}
		reached = s.pickFuncs([]int{at}, func(string) string { return "executed " + show(key) + ", generated from " + from }) || reached
		if !s.ix.sometimes[at] {
			continue
		}
		// Another test of the file may execute it the next time.
		spread := func() bool {
			return s.pickFuncs(every, func(other string) string {
				return "executed " + show(other) + ", generated from " + c.Path + ", which changed in " + what + ", and " + show(key) + ", generated for that, is one a test executes in one run and not in another"
			})
		}
		if s.narrowed(RuleSometimes, levelFunction) {
			s.withhold(spread)
		} else {
			reached = spread() || reached
		}
	}
	reached = s.pickMeeting(of, every, what) || reached
	return s.descriptorReaders(of) || reached, judged
}

// protoChange works out what a changed proto file does to the code generated
// from it, once for all the levels of a plan. The selection of stale, which
// asks which records are older than their code, asks at the widest: every
// record that holds code of the file is, unless comments alone changed.
func (s *selection) protoChange(file, dir, pkg string) *protoChange {
	p, key := s.protoSources(), file
	if s.sinceBase {
		key = "since " + file
	}
	of := p.changes[key]
	if of == nil {
		of = &protoChange{file: file, dir: dir, pkg: pkg, names: map[string]bool{}, files: map[string][]protofile.File{}, funcs: map[int]string{}}
		of.whole = s.readProtoChange(of)
		if s.sinceBase && !of.same {
			of.whole = "a record that holds code of it is older than that code"
		}
		if p.changes == nil {
			p.changes = map[string]*protoChange{}
		}
		p.changes[key] = of
	}
	if of.whole != "" && !s.sinceBase {
		s.note(file + " changed: every test that executed code generated from it runs: " + of.whole)
	}
	return of
}

// readProtoChange reads the versions of a changed proto file into of, and says
// why every test that executed code generated from it runs, "" where only
// those that what changed reaches do.
func (s *selection) readProtoChange(of *protoChange) (whole string) {
	old, updated := s.in.Source.Old(of.file), s.in.Source.New(of.file)
	switch {
	case old == nil:
		return "it is new since the map's commit"
	case updated == nil:
		return "it is gone"
	}
	is, ok := protofile.Parse(updated)
	if !ok {
		return "it cannot be read"
	}
	versions := []protofile.File{is}
	// What a landing changed since the map's commit and the change took back is
	// the change's too: it differs from the base, and not from the map's commit.
	before := [][]byte{old}
	if !s.sinceBase && slices.ContainsFunc(s.in.Since, func(c Change) bool { return c.Path == of.file }) {
		if !s.twice[of.file] {
			return "it changed before the change too, and the change's base cannot be read"
		}
		before = append(before, s.in.Source.(BaseSource).Base(of.file))
	}
	of.change = protofile.Comparison{Changed: map[string]bool{}, Gone: map[string][]string{}, RPCs: map[string]bool{}}
	for _, src := range before {
		was, ok := protofile.Parse(src)
		if src == nil || !ok {
			return "a version of it cannot be read"
		}
		versions = append(versions, was)
		change := protofile.Compare(was, is)
		if change.Whole != "" {
			return change.Whole
		}
		maps.Copy(of.change.Changed, change.Changed)
		maps.Copy(of.change.RPCs, change.RPCs)
		of.change.Moved = of.change.Moved || change.Moved
		for at, names := range change.Gone {
			of.change.Gone[at] = append(of.change.Gone[at], names...)
		}
	}
	if of.same = of.change.Same(); of.same || s.sinceBase {
		return ""
	}
	if s.in.Map.Imported {
		return "the map is imported, and its tests run code no recording follows"
	}
	of.files[of.file] = versions
	for _, f := range versions {
		for _, d := range f.Declared() {
			if of.change.Changed[d.Name()] && d.Kind != "service" {
				of.names[d.Path[len(d.Path)-1]] = true
			}
		}
	}
	if whole := s.readImporters(of, is, versions[1:]); whole != "" {
		return whole
	}
	of.held = protofile.Holders(of.files, of.names)
	for _, file := range slices.Sorted(maps.Keys(of.files)) {
		if slices.ContainsFunc(of.files[file], func(f protofile.File) bool { return f.Extends(of.names) }) {
			return "an extension of " + file + " is of what changed, or holds it"
		}
		if whole := s.generatedFor(of, file); whole != "" {
			return whole
		}
	}
	return ""
}

// readImporters reads the proto files that import the changed one, directly or
// through others, as the tree under test has them and, where they changed, as
// the map's commit had them. It says why what changed cannot be followed: one
// that does not parse, or a name that came (is against before) that another
// file has too.
func (s *selection) readImporters(of *protoChange, is protofile.File, before []protofile.File) (whole string) {
	lister, ok := s.in.Source.(ListSource)
	var listed []string
	if ok {
		listed, ok = lister.List()
	}
	if !ok {
		return "the files of the tree cannot be listed"
	}
	changed := map[string]bool{}
	files := map[string]bool{}
	for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
		changed[c.Path], files[c.Path] = true, true
	}
	for _, file := range listed {
		files[file] = true
	}
	came := map[string]bool{}
	for _, name := range is.Registers() {
		came[name] = true
	}
	for _, f := range before {
		for _, name := range f.Registers() {
			delete(came, name)
		}
	}
	versions := map[string][]protofile.File{}
	for _, file := range slices.Sorted(maps.Keys(files)) {
		if file == of.file || !s.in.Config.ProtoSource(file) {
			continue
		}
		updated := s.in.Source.New(file)
		texts := [][]byte{updated}
		if changed[file] {
			texts = append(texts, s.in.Source.Old(file))
		}
		for _, src := range texts {
			if src == nil {
				continue
			}
			f, ok := protofile.Parse(src)
			if !ok {
				return file + " cannot be read"
			}
			versions[file] = append(versions[file], f)
		}
		if updated == nil {
			continue
		}
		for _, name := range versions[file][0].Registers() {
			if came[name] {
				return "it came to declare " + name + ", as " + file + " does"
			}
		}
	}
	for queue := []string{of.file}; len(queue) > 0; queue = queue[1:] {
		for _, file := range slices.Sorted(maps.Keys(versions)) {
			for _, f := range versions[file] {
				// A file is imported by its path from one of the directories the
				// generator was given.
				at := slices.IndexFunc(f.Imports, func(name string) bool { return strings.HasSuffix("/"+queue[0], "/"+name) })
				if at < 0 {
					continue
				}
				if f.PassesOn(f.Imports[at]) {
					return file + " declares all of it again (import public)"
				}
				if of.files[file] == nil {
					of.files[file], queue = versions[file], append(queue, file)
				}
			}
		}
	}
	return ""
}

// generatedFor tells the recorded functions that were generated for what
// changed from those generated for anything else of a proto file, and says why
// that is not enough.
func (s *selection) generatedFor(of *protoChange, file string) (whole string) {
	src := s.in.Source.New(file)
	if src == nil {
		src = s.in.Source.Old(file)
	}
	dir, _, ok := goPackage(src, s.in.Config)
	if !ok {
		if len(of.held[file]) == 0 {
			return ""
		}
		return file + ", which holds what changed, names no go_package of the workspace"
	}
	names := s.goNamesOf(of, file)
	for _, name := range slices.Sorted(maps.Keys(s.ix.byFile)) {
		if !s.generatedFrom(name, dir, file) {
			continue
		}
		if shares := s.in.Config.sharesOf(name); len(shares) > 0 && len(of.held[file]) > 0 {
			return name + ", generated from " + file + ", is part of what one test process builds for the others"
		}
		for _, at := range s.ix.byFile[name] {
			_, fn := splitKey(s.in.Map.Funcs[at])
			switch {
			case registration(fn):
			case names.changed(strings.HasSuffix(name, ".pb.go") && !strings.HasSuffix(name, grpcFile), fn):
				of.funcs[at] = file
			}
		}
	}
	return ""
}

// grpcFile is the end of the name of the file that gRPC's own generator
// writes the services of a proto file to.
const grpcFile = "_grpc.pb.go"

// registration reports whether a function of a generated file is one that
// every process runs, as it registers what the file declares. The one that
// hands out the raw descriptor of the file is none.
func registration(fn string) bool {
	return fn == "init" || fn == VarsFunc || strings.HasPrefix(fn, "file_") && !strings.HasSuffix(fn, "_rawDescGZIP")
}

// generatedFrom reports whether a Go file is named as one that a generator
// writes for a proto file, whose code goes to dir or below: after the file,
// and after no other one whose name is longer (orders_v2.pb.go is not of
// orders.proto where there is an orders_v2.proto).
func (s *selection) generatedFrom(name, dir, file string) bool {
	if !strings.HasPrefix(name, dir+"/") {
		return false
	}
	base := path.Base(name)
	of := strings.TrimSuffix(path.Base(file), ".proto")
	rest, ok := strings.CutPrefix(base, of)
	if !ok || rest == "" || rest[0] != '.' && rest[0] != '_' {
		return false
	}
	for at := len(of) + 1; at < len(base); at++ {
		if (base[at] == '.' || base[at] == '_') && s.protoSources().names[base[:at]] {
			return false
		}
	}
	return true
}

// goNames are the names that the declarations of a proto file have in the Go
// code generated from it.
type goNames struct {
	// types are the messages and the enums, by the name of their type, and
	// rpcs the services, each with the names of its rpcs, in small letters:
	// the generators write a service's name with a small first letter too.
	types map[string]goType
	rpcs  map[string]map[string]bool
	// services are those that changed.
	services map[string]bool
}

// goType is a message, or an enum, and whether it is one of those that changed
// or that hold one.
type goType struct{ enum, held bool }

func (s *selection) goNamesOf(of *protoChange, file string) goNames {
	names := goNames{types: map[string]goType{}, rpcs: map[string]map[string]bool{}, services: map[string]bool{}}
	for _, f := range of.files[file] {
		for _, d := range f.Declared() {
			held := of.held[file][d.Name()]
			switch d.Kind {
			case "service":
				service := strings.ToLower(goTypeName(d.Path))
				if names.rpcs[service] == nil {
					names.rpcs[service] = map[string]bool{}
				}
				names.services[service] = names.services[service] || file == of.file && of.change.Changed[d.Name()]
			case "rpc":
				rpcs := names.rpcs[strings.ToLower(goTypeName(d.Path[:1]))]
				rpc := strings.ToLower(goTypeName(d.Path[1:]))
				rpcs[rpc] = rpcs[rpc] || held
			default:
				name := goTypeName(d.Path)
				names.types[name] = goType{enum: d.Kind == "enum", held: names.types[name].held || held}
			}
		}
	}
	return names
}

// changed reports whether a function of a generated file is one of what
// changed, or may be: of a message or an enum that did or that holds one, of an
// rpc that takes or returns one, or of a service that changed; one that hands
// out the raw descriptor of the whole file; or one that belongs to nothing the
// file declares. messages is set for a file of messages and enums.
func (n goNames) changed(messages bool, fn string) bool {
	if strings.HasPrefix(fn, "file_") {
		return true
	}
	recv, method, isMethod := strings.Cut(fn, ".")
	known := false
	if messages || isMethod {
		// The type itself, or one made for it: the wrapper of a oneof's field,
		// a builder, whose names the generator starts with the message's.
		for name := strings.TrimPrefix(recv, "case_"); name != "" && isMethod; name = beforeUnderscore(name) {
			t, ok := n.types[name]
			switch {
			case ok && name == recv:
				return t.held || t.enum && method == "EnumDescriptor" || !t.enum && method == "Descriptor"
			case t.held:
				return true
			}
			known = known || ok
		}
		if messages {
			return !known
		}
	}
	fn = strings.ToLower(fn)
	for service, rpcs := range n.rpcs {
		if !strings.Contains(fn, service) {
			continue
		}
		known = true
		for rpc, held := range rpcs {
			if held && strings.Contains(strings.Replace(fn, service, "", 1), rpc) {
				return true
			}
		}
		if n.services[service] {
			return true
		}
	}
	return !known
}

// beforeUnderscore is a name up to its last "_"; "" for one that has none.
func beforeUnderscore(name string) string {
	return name[:max(strings.LastIndexByte(name, '_'), 0)]
}

// goTypeName is the name protoc-gen-go gives the type of a message or an enum,
// by its path: each word starts with a capital, and a "_" stands between the
// names of messages within one another (protogen's GoCamelCase).
func goTypeName(at []string) string {
	name := strings.Join(at, ".")
	small := func(i int) bool { return i < len(name) && 'a' <= name[i] && name[i] <= 'z' }
	var out []byte
	for i := 0; i < len(name); i++ {
		switch c := name[i]; {
		case c == '_' && (i == 0 || name[i-1] == '.'):
			out = append(out, 'X')
		case (c == '.' || c == '_') && small(i+1):
		case c == '.':
			out = append(out, '_')
		case small(i):
			out = append(out, c-'a'+'A')
			for ; small(i + 1); i++ {
				out = append(out, name[i+1])
			}
		default:
			out = append(out, c)
			for ; small(i+1) && (c < '0' || c > '9'); i++ {
				out = append(out, name[i+1])
			}
		}
	}
	return string(out)
}

// textReaders picks, for a proto file whose comments alone changed, the tests
// that executed code generated from it and read what was generated as a text:
// those that opened a file that neither tree holds, where a build may have
// written it, and those that executed code of another generator, which may
// write a comment into a text of its code. every are the functions generated
// from the file.
func (s *selection) textReaders(of *protoChange, every []int) bool {
	p, reached := s.protoSources(), false
	executed := map[int]bool{}
	for _, f := range every {
		for _, at := range s.ix.byFunc[f] {
			executed[at] = true
		}
	}
	for _, at := range slices.Sorted(maps.Keys(executed)) {
		t := s.in.Map.Tests[at]
		for _, file := range t.Read {
			if s.madeByABuild(p, file) {
				reached = s.pick(at, s.ix.opened(at, file)+", which the tree does not hold and may be generated from "+of.file+", a comment of which changed") || reached
				break
			}
		}
		for _, f := range t.Executed {
			if file, _ := splitKey(s.in.Map.Funcs[f]); s.unreadable(p, file) {
				reached = s.pick(at, "executed "+show(s.in.Map.Funcs[f])+", generated code the tree does not hold, which may hold a comment of "+of.file+", which changed") || reached
				break
			}
		}
	}
	return reached
}

// madeByABuild reports whether a file a test opened may be one that a build
// made: neither tree holds it, and it is no test's own.
func (s *selection) madeByABuild(p *protoSources, file string) bool {
	return !p.tree[file] && !inTestdata(file) && !strings.HasSuffix(file, "_test.go") && s.in.Source.Old(file) == nil
}

// unreadable reports whether a Go file is generated code that the tree does not
// hold, and that no generator wrote whose code is known: those of messages and
// services, and that of typed queries.
func (s *selection) unreadable(p *protoSources, file string) bool {
	if p.tree[file] || p.generates(file) || strings.HasSuffix(file, grpcFile) || s.queryPackages()[path.Dir(file)] {
		return false
	}
	return s.in.Source.Old(file) == nil
}

// queryPackages are the directories of the packages of typed queries.
func (s *selection) queryPackages() map[string]bool {
	p := s.protoSources()
	if p.queries == nil {
		p.queries = map[string]bool{}
		for file := range s.ix.byFile {
			if strings.HasSuffix(file, ".sql.go") {
				p.queries[path.Dir(file)] = true
			}
		}
	}
	return p.queries
}

// descriptorReaders: a test that reads what a proto file declares (its
// messages and their fields, its services, methods and options) from the
// file's descriptor executes no function of the generated code: the
// descriptor is built when the process starts, and the test reads it
// through the variable the generated code declares for it (DescriptorVars).
// A contract test that holds a message to its fields is such a test. A test
// function that names the variable is its reader, and so is one that names a
// declaration of its package's test files that does, directly or through
// others (testRefs.runners). Every test of the package is one where that
// cannot be told, or where what runs as its process starts names it. Only test
// files are read: the code that hands the descriptor to a server when it
// starts is the registration every process runs, and a test reaches a server's
// calls through the generated code it executes.
func (s *selection) descriptorReaders(of *protoChange) bool {
	if of.readers == nil {
		of.readers = map[string]descriptorTests{}
		names := map[string]bool{}
		for _, name := range DescriptorVars(of.file) {
			names[name] = true
		}
		for dir := range s.in.Tests {
			if tests := s.readDescriptor(of, dir, names); tests.all != "" || len(tests.tests) > 0 {
				of.readers[dir] = tests
			}
		}
	}
	reached := false
	for _, dir := range slices.Sorted(maps.Keys(of.readers)) {
		readers := of.readers[dir]
		if readers.all != "" {
			reached = s.pickPackage(dir, readers.all) || reached
			continue
		}
		for _, name := range slices.Sorted(maps.Keys(readers.tests)) {
			reached = s.pickTest(dir, name, readers.tests[name]) || reached
		}
	}
	return reached
}

// readDescriptor returns the tests of the package in dir that read the
// descriptor of a proto file by one of the names of its variable.
func (s *selection) readDescriptor(of *protoChange, dir string, names map[string]bool) descriptorTests {
	reads := " reads the descriptor of " + of.file + ", which changed"
	how := map[string]string{}
	for _, file := range s.in.Source.TestFiles(dir) {
		src := s.in.Source.New(file)
		if src == nil || !mentions(src, names, nil) {
			continue
		}
		uses, ok := FindUses(src, s.in.Config.ImportPath(of.dir), of.pkg, false, names, nil)
		if !ok {
			// A file that does not parse may read anything.
			return descriptorTests{all: "the test file " + file + " of its package does not parse and may read the descriptor of " + of.file + ", which changed"}
		}
		for _, name := range slices.Concat(uses.Funcs, uses.Decls) {
			how[name] = name + " of " + file + reads
			if isTestName(name) {
				how[name] = "its test function in " + file + reads
			}
		}
	}
	if len(how) == 0 {
		return descriptorTests{}
	}
	refs := s.testRefsOf(dir)
	runners, why := refs.runners(how)
	if why != "" {
		return descriptorTests{all: "a test file of its package" + reads + ", and which of its tests run that cannot be told: " + why}
	}
	readers := descriptorTests{tests: map[string]string{}}
	for _, at := range slices.Sorted(maps.Keys(runners)) {
		switch d := refs.decls[at]; {
		case d.start:
			return descriptorTests{all: "what runs as the process of its package starts" + reads + ": " + runners[at]}
		case d.test:
			readers.tests[d.key] = runners[at]
		}
	}
	return readers
}
