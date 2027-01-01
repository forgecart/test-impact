// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/forgecart/test-impact/internal/protofile"
)

// What can meet a declaration that a proto file had and that changed, without
// executing the code generated for it (protochange.go).
//
// Whoever holds a message of a type has executed its code: a message is made,
// read and written through its method ProtoReflect, whether it stands alone or
// in another, and whether the caller names its type or found it in the
// registry. What is left are the ways to its descriptor that touch no message,
// and those to its Go type:
//
//   - the lists of a descriptor: the messages and the enums of a file or of a
//     message (Messages, Enums) and, where a service changed, the services of
//     a file and the rpcs of one (Services, Methods);
//   - the registry, which lists what it holds (RangeMessages, RangeEnums) and
//     is asked for a name (finders);
//   - an rpc, for what it takes and returns (Input, Output), where a message
//     that changed or that holds one is among them; and what stands within
//     such a message or such a service, for the one it stands in (Parent);
//   - what is handed a descriptor and cannot be asked what it does with it: a
//     library outside the workspace, a template, and the packages whose work
//     is to read descriptors, as for a newcomer (protoseers.go), with those
//     that go from any message to the file it is of (fileReaders) and with the
//     registry that makes messages of every type of a file (NewTypes);
//   - its name in a text, to ask one of these for it;
//   - its Go type, or that of a message that holds it, in code that names one
//     and may read its fields by reflection, and the constants and variables
//     that are generated for it, or that nobody knows the meaning of
//     (dataUses);
//   - a call made by hand of an rpc that takes or returns it, whose path stands
//     in a text or, in a test file, in the generated constant: what answers it
//     may be a program that no recording follows, or one that ended before it
//     wrote down what it executed. Code that is no test's names the constant to
//     serve the rpc.
//
// A program that asks every rpc for what it returns, to compare its name with
// that of a message it has, meets nothing of the message: so a descriptor that
// a route leads to is followed through the declaration, through its variables
// and into the functions of the workspace it is handed to, and counts only
// where something else is asked of it than a name (routeFlow.only). Where a name
// came or went, one that is looked up by a name the text does not show counts for
// that too, and for the question whether it is there (routeFlow.there). A type
// that the registry returned is followed likewise: making a message of it
// executes the message's code, and is seen by that (madeBefore). What is done
// where the registry does not hold what the file declares is done by no test
// that is asked (unregistered). Whatever this does not follow counts: a method
// it is handed to, a function that two files declare or whose file changed, a
// variable outside the functions.
//
// As for a newcomer, the code asked is that of the map's commit, which the
// tests were recorded with, each test answers for the functions it executed,
// and what a text does not show is what protoseers.go lists: a library that
// reads the registry of its own accord, or the file of a message it is handed,
// and is none of fileReaders, and a name that is read from a file or put together
// from parts.

// routes are the ways that lead to what changed in a proto file, whose Go code
// goes to dir, in the files of the tree under test.
type routes struct {
	in    Input
	tree  map[string]bool
	dir   string
	inner func(importPath string) (dir, clause string, ok bool)
	// generated are the directories that the code of proto files goes to.
	generated map[string]bool
	// changed are the names of the messages and the enums that changed or hold
	// one that did, of the values, the services and the rpcs that did, and
	// takes and returns the rpcs that take, or return, such a message.
	changed, takes, returns map[string]bool
	// calls are the services of the rpcs of takes and returns, by the rpc's
	// name, and procedures the generated constants that hold the path of one.
	calls      map[string][]string
	procedures map[string]bool
	// ways are the names of the methods that can lead to it, and renamed the kinds
	// of declarations of which a name came or went, "" among them where one of
	// any kind did, or of what stands in one: whoever looks one up by a name that
	// the text does not show may ask whether there is one.
	ways, renamed map[string]bool
	// types are the names that generated Go code gives the messages that
	// changed or hold one that did, and the types made for them, by the
	// package's directory, interfaces those of a service that changed, in dir
	// or below it, and enums those of the enums that did.
	types             map[string]map[string]bool
	interfaces, enums map[string]bool
	// uses are what code of the workspace reads of the generated constants and
	// variables that may stand for something else now (dataUses).
	uses []generatedUses
	// marks are the words of which a file that can meet them holds one, each
	// with where it counts, and starts how long those are that start with a
	// letter: most words of a file are none by that. places are the names of
	// the generated code and of its directories, which count outside the
	// imports, and visible the names that stand for a descriptor behind a dot,
	// by the package that would name them: for code that landed those of every
	// package, for the map does not say what it imports.
	marks        map[string]mark
	starts       [256]uint32
	places       []string
	visible      map[string]map[string]bool
	importsEvery bool
	// differs are the files that changed since the map's commit, funcs the
	// functions of a package that a descriptor was handed to, named what is
	// known of their parameters, methods the names of the methods in a file, and
	// foreign those of the fields in a package whose type is from outside the
	// workspace (fromOutside).
	differs          map[string]bool
	funcs            map[string]map[string]*routeFunc
	named            map[string]bool
	methods, foreign map[string]map[string]bool
}

// mark says where a word counts (routes.near): wherever it stands, behind a
// dot, behind one where its value is called or handed on, in quotes, behind a
// "/", or where a package of the workspace has a descriptor of that name.
type mark uint8

const (
	markWord mark = 1 << iota
	markSelected
	markAsked
	markQuoted
	markCalled
	markHeld
)

// routeFunc is a function of the workspace, and what its names stand for.
type routeFunc struct {
	decl    *ast.FuncDecl
	imports descriptorImports
	names   bindings
}

// A value a route leads to is a descriptor, a list of them, or a type of the
// registry.
type routed int

const (
	aDescriptor routed = iota
	aList
	aType
)

// finders are the methods of a registry that return the declaration of a name,
// with what they return.
var finders = map[string]routed{"FindDescriptorByName": aDescriptor, "FindMessageByName": aType, "FindMessageByURL": aType, "FindEnumByName": aType}

// kindsOf are the kinds of declarations that a list has, or that a finder finds,
// by its name: a finder that has none here finds any.
var kindsOf = map[string]string{"Messages": "message", "Enums": "enum", "Services": "service", "Methods": "rpc", "FindMessageByName": "message", "FindMessageByURL": "message", "FindEnumByName": "enum"}

// meetProtos asks the tests that executed code generated from a changed proto
// file, those of a package whose test files hold a helper that reads the
// descriptor of one (descriptorReaders), and those that have what one declares at
// hand without either (atHand), how they can meet what changed in each of these
// files, and picks the ones that can (meetProto). A test is asked of a
// file that it executed nothing of too: it may read a Go type of that one by
// reflection, and ran for the other file as long as each was judged as a whole.
// Those that have a file at hand that is judged as a whole all run, and so do,
// for any changed one, those that read what is generated from it (readsGenerated).
func (s *selection) meetProtos(plan *Plan) {
	// of says of each file what each test has of it. Every one runs already
	// that has something of a file which is judged as a whole, and where comments
	// alone changed nothing is asked.
	of := make([]map[int]string, len(s.protoReads))
	if slices.ContainsFunc(s.protoReads, func(r protoRead) bool { return !r.of.same }) {
		for i, r := range s.protoReads {
			if r.of.whole == "" {
				of[i] = s.testsOf(r)
			}
		}
	}
	defer func() { s.origin = "" }()
	for i, r := range s.protoReads {
		s.origin = r.of.file
		reached := s.readsGenerated(r.of)
		if !r.of.same {
			reached = s.meetWithout(i, of) || reached
			reached = s.listsRPCs(r.of) || reached
		}
		if reached {
			plan.Unreached = slices.DeleteFunc(plan.Unreached, func(file string) bool { return file == r.of.file })
		}
	}
}

// meetWithout picks those that can meet what changed in the proto file at place i
// of protoReads without executing the code generated for it. of says of each file
// what each test has of it (meetProtos).
func (s *selection) meetWithout(i int, of []map[int]string) (reached bool) {
	file, declared := s.protoReads[i].of.file, s.asDeclared(s.protoReads[i].of)
	if len(s.protoSources().tree) == 0 {
		// Nobody can tell what the code holds.
		for _, at := range s.ix.linkers[declared.dir] {
			reached = s.pick(at, "its binary links the package "+declared.dir+", generated from "+file+", which changed, and the files of the tree cannot be listed") || reached
		}
		return reached
	}
	hand := s.atHand(declared)
	left, what := map[int]string{}, declared.what()
	// Each test runs that has a file at hand which counts as a whole, or that asks
	// for an interface which has other methods now. Of the others is asked what they
	// can meet.
	for _, at := range slices.Sorted(maps.Keys(hand.how)) {
		switch {
		case hand.asks[at]:
			reached = s.pick(at, hand.how[at]+", which has other methods since "+file+" changed") || reached
		case declared.whole != "":
			reached = s.pick(at, hand.how[at]+", which leads to what "+file+" declares, and that changed") || reached
		default:
			left[at] = hand.how[at] + ", which leads to what " + file + " declares, and that changed in " + what + ": "
		}
	}
	s.withhold(func() bool {
		for at := range hand.withheld {
			if left[at] = file + " changed: "; hand.asks[at] || declared.whole != "" {
				s.pick(at, file+" changed")
			}
		}
		return false
	})
	if declared.whole != "" {
		return reached
	}
	if s.protoReads[i].of.whole != "" {
		// What the others have of any file, they run for.
		of = nil
	}
	for j, tests := range of {
		for at, has := range tests {
			switch {
			case j == i:
				left[at] = has + ", which changed in " + what + ", and can meet that without executing the code generated for it: "
				delete(hand.withheld, at)
			case left[at] == "" || hand.withheld[at]:
				left[at] = has + ", which changed too, and can meet what changed in " + file + " (" + what + ") without executing the code generated for it: "
				delete(hand.withheld, at)
			}
		}
	}
	return s.meetProto(declared, left, hand.withheld) || reached
}

// testsOf returns the tests that executed code generated from a changed proto
// file, and those of a package with a helper that reads its descriptor, each
// with which it is.
func (s *selection) testsOf(r protoRead) map[int]string {
	tests, readers := map[int]string{}, s.readersOf(r.of)
	for at, t := range s.in.Map.Tests {
		if of := readers[t.Package]; of.helper != "" || of.all != "" {
			tests[at] = "a test file of its package reads the descriptor of " + r.of.file
		}
	}
	for _, f := range r.every {
		for _, at := range s.ix.byFunc[f] {
			tests[at] = "executed code generated from " + r.of.file
		}
	}
	return tests
}

// meetProto picks those of the tests in left that did not execute the code
// generated for what changed in a proto file and can meet it otherwise. Those of
// withheld a wider level asks alone.
func (s *selection) meetProto(of *protoChange, left map[int]string, withheld map[int]bool) bool {
	for f := range of.funcs {
		for _, at := range s.ix.byFunc[f] {
			// It executed the code generated for what changed, and runs.
			delete(left, at)
		}
	}
	if len(left) == 0 {
		return false
	}
	s.protoLeft[of.file] = left
	seen, reached := s.protoMeeting(of, left), false
	for _, at := range slices.Sorted(maps.Keys(left)) {
		how := seen.how[at]
		if seen.problem != "" {
			how = seen.problem
		}
		switch {
		case how != "" && !withheld[at]:
			reached = s.pick(at, left[at]+how) || reached
		case how != "", seen.withheld[at]:
			s.withhold(func() bool { return s.pick(at, of.file+" changed") })
		}
	}
	return reached
}

// protoMeeting returns which of the tests in left can meet what changed in a
// proto file, at the levels of s.
func (s *selection) protoMeeting(of *protoChange, left map[int]string) *protoSeen {
	if of.sources == nil {
		of.sources = s.meetingSources(of)
	}
	p := of.sources
	if seen := p.seen[s.in.Levels]; seen != nil {
		return seen
	}
	seen := &protoSeen{how: map[int]string{}, withheld: map[int]bool{}}
	p.seen[s.in.Levels] = seen
	landed := *p
	landed.newcomers = p.newcomers.routes.landed(p.newcomers)
	if seen.problem = s.landedSight(&landed); seen.problem != "" {
		return seen
	}
	o, binaries := s.withoutProtos(), map[string]bool{}
	for at := range left {
		binaries[s.in.Map.Tests[at].Package] = true
	}
	o.ix = s.ix.among(left)
	for _, dir := range slices.Sorted(maps.Keys(s.in.Map.Packages)) {
		if len(o.ix.linkers[dir]) == 0 {
			continue
		}
		for _, file := range s.in.Source.GoFiles(dir) {
			if p.tree[file] && !p.generates(file) {
				o.seesIn(p, dir, file)
			}
		}
	}
	for _, file := range slices.Sorted(maps.Keys(s.ix.byFile)) {
		if s.unreadable(p, file) {
			o.pickFuncs(s.ix.byFile[file], func(key string) string {
				return "executed " + show(key) + ", generated code the tree does not hold, which may list what a descriptor holds"
			})
		}
	}
	o.readAsFiles(p)
	for _, dir := range slices.Sorted(maps.Keys(binaries)) {
		o.testsSee(p, dir)
	}
	for _, uses := range p.newcomers.routes.uses {
		o.users(uses.dir, uses.pkg, uses.names, nil, of.file)
	}
	for at := range left {
		t := s.in.Map.Tests[at]
		for _, file := range t.Read {
			if s.madeByABuild(p, file) {
				o.pick(at, s.ix.opened(at, file)+", which the tree does not hold and may be generated")
				break
			}
		}
		for _, dir := range t.Lost {
			if dir == of.dir || strings.HasPrefix(dir, of.dir+"/") {
				o.pickLost(dir, at, "executed a function of "+dir+" that the tree no longer has under that name")
			}
		}
		if pick := o.picks[at]; pick != nil {
			seen.how[at] = pick.Reason
		} else if o.codeReached[at] {
			seen.withheld[at] = true
		}
	}
	return seen
}

// meetingSources makes what the search for the code that can meet a change
// reads and shares between the levels of a plan.
func (s *selection) meetingSources(of *protoChange) *protoSources {
	shared := s.protoSources()
	p := &protoSources{
		read: true, names: shared.names, tree: shared.tree, changed: map[string]bool{},
		gained: []gainedProto{{file: of.file, dir: of.dir, pkg: of.pkg}}, sighted: map[string]sighted{}, tested: map[string]tested{}, seen: map[Levels]*protoSeen{},
	}
	for _, c := range slices.Concat(s.in.Changes, s.in.Since) {
		p.changed[c.Path] = true
	}
	r := &routes{
		in: s.in, tree: shared.tree, dir: of.dir, inner: s.packageNamed, generated: map[string]bool{}, changed: maps.Clone(of.names), takes: map[string]bool{}, returns: map[string]bool{}, calls: map[string][]string{}, procedures: map[string]bool{}, types: map[string]map[string]bool{}, interfaces: map[string]bool{}, enums: map[string]bool{},
		uses: s.dataUses(of), ways: map[string]bool{"Messages": true, "Enums": true, "RangeMessages": true, "RangeEnums": true},
		visible: map[string]map[string]bool{}, differs: p.changed, funcs: map[string]map[string]*routeFunc{}, named: map[string]bool{}, methods: map[string]map[string]bool{}, foreign: map[string]map[string]bool{},
		renamed: renamed(of.files[of.file]),
	}
	n := newcomersOf(p.gained, s.packageNamed)
	n.came, n.routes = true, r
	list := func(kinds ...string) {
		for _, kind := range kinds {
			for _, name := range memberLists[kind] {
				n.lists[name] = true
			}
		}
	}
	for _, dir := range of.dirs {
		r.generated[dir] = true
	}
	for file, versions := range of.files {
		for _, f := range versions {
			for _, d := range f.Declared() {
				r.read(d, file, of)
				if d.Kind == "service" && file == of.file && of.change.Changed[d.Name()] {
					list("rpc", "service", "")
				}
			}
		}
	}
	if of.change.Moved {
		list("message", "enum")
		n.lists["Index"] = true
	}
	for name, used := range map[string]bool{"Input": len(r.takes) > 0, "Output": len(r.returns) > 0} {
		if used {
			r.ways[name] = true
		}
	}
	for name := range finders {
		r.ways[name] = true
	}
	p.newcomers = n
	s.generatedDirs(p)
	if shared.code == nil {
		s.readDescriptorCode(p, func(dir string) bool { return len(s.in.Tests[dir]) > 0 })
		shared.code = &p.newcomers.code
	}
	p.newcomers.code = *shared.code
	r.gatherMarks(p.newcomers)
	return p
}

// renamed returns the kinds of declarations of which the versions of a proto file
// do not have the same names, "" among them where those of any do not, or of the
// fields, the oneofs and the values that stand in one.
func renamed(versions []protofile.File) map[string]bool {
	kinds, counts := map[string]bool{}, map[[2]string]int{}
	for _, f := range versions {
		for _, d := range f.Declared() {
			counts[[2]string{d.Kind, d.Name()}]++
			for _, member := range d.Members() {
				counts[[2]string{"", d.Name() + "." + member}]++
			}
		}
	}
	for name, n := range counts {
		if n != len(versions) {
			kinds[""], kinds[name[0]] = true, true
		}
	}
	return kinds
}

// read notes how Go code can meet a declaration of a proto file: by the names
// of what changed and, of an rpc, of what it takes and returns; by those the
// generated code has for it; and by the methods that lead there from what is
// declared within it, or from its service.
func (r *routes) read(d protofile.Declared, file string, of *protoChange) {
	name, held := d.Path[len(d.Path)-1], of.held[file]
	changed := file == of.file && (of.change.Changed[d.Name()] || of.change.RPCs[d.Name()])
	switch d.Kind {
	case "rpc":
		if changed {
			r.changed[name] = true
		}
		if changed || d.Takes(of.names) {
			r.takes[name] = true
		}
		if changed || d.Returns(of.names) {
			r.returns[name] = true
		}
		if changed || d.Takes(of.names) || d.Returns(of.names) {
			r.calls[name] = append(r.calls[name], d.Path[0])
			service, rpc := goTypeName(d.Path[:1]), goTypeName(d.Path[1:])
			// Connect's name for it, and gRPC's.
			r.procedures[service+rpc+"Procedure"], r.procedures[service+"_"+rpc+"_FullMethodName"] = true, true
		}
	case "service":
		if changed {
			for _, way := range []string{"Services", "Methods", "Parent"} {
				r.ways[way] = true
			}
			for _, suffix := range serviceTypes {
				r.interfaces[goTypeName(d.Path)+suffix] = true
			}
		}
	default:
		if held[strings.Join(d.Path[:len(d.Path)-1], ".")] {
			r.ways["Parent"] = true
		}
		switch {
		case d.Kind == "message" && held[d.Name()]:
			dir := of.dirs[file]
			if r.types[dir] == nil {
				r.types[dir] = map[string]bool{}
			}
			typ := goTypeName(d.Path)
			r.types[dir][typ], r.types[dir][typ+"_builder"] = true, true
			for _, member := range d.Members() {
				// The field of a oneof has a type of its own, with a "_" where
				// another one has the name.
				field := typ + "_" + goTypeName([]string{member})
				r.types[dir][field], r.types[dir][field+"_"] = true, true
			}
		case changed && d.Kind == "enum":
			r.enums[goTypeName(d.Path)] = true
			// The registry finds a value by its own name.
			for _, value := range of.change.Members[d.Name()] {
				r.changed[value] = true
			}
		}
	}
}

// gatherMarks gathers the words near looks for.
func (r *routes) gatherMarks(n newcomers) {
	r.marks, r.starts = map[string]mark{}, [256]uint32{}
	add := func(as mark, names ...string) {
		for _, name := range names {
			r.marks[name] |= as
			r.starts[name[0]] |= 1 << min(len(name), 31)
		}
	}
	// A descriptor's variable has a name of any length (namesDescriptor).
	r.starts['F'] = ^uint32(0)
	add(markWord, "protoregistry")
	for _, names := range append(slices.Collect(maps.Values(r.types)), r.changed, r.interfaces, r.procedures, mapKeys(n.idents)) {
		add(markWord, sortedKeys(names)...)
	}
	for _, names := range []map[string]bool{n.lists, generatedFiles, descriptorGetters} {
		add(markSelected, sortedKeys(names)...)
	}
	add(markCalled, slices.Collect(maps.Keys(r.calls))...)
	add(markAsked, "Execute", "ExecuteTemplate", "NewTypes")
	add(markAsked, sortedKeys(r.ways)...)
	// The go command.
	add(markQuoted, "go")
	for _, of := range []map[string]map[string]bool{n.code.kept, n.code.members} {
		for _, names := range of {
			add(markHeld, sortedKeys(names)...)
		}
	}
	r.places = slices.Clone(n.places)
	for dir := range n.dirs {
		// A text names a directory as an element of a path.
		r.places = append(r.places, `"`+dir+`"`, "`"+dir+"`", dir+"/", "/"+dir)
	}
}

// landed is what code that landed since the map's commit is asked for: it may
// use what changed, which no record says, so the names it has in Go and those
// of the rpcs that take or return it count there too.
func (r *routes) landed(n newcomers) newcomers {
	more := *r
	more.visible, more.importsEvery = map[string]map[string]bool{}, true
	n.routes, n.idents = &more, maps.Clone(n.idents)
	for _, names := range append(slices.Collect(maps.Values(r.types)), r.interfaces, r.enums) {
		for name := range names {
			n.idents[name] = "names " + name + ", which changed or holds what did"
		}
	}
	for _, rpcs := range []map[string]bool{r.takes, r.returns} {
		for name := range rpcs {
			n.idents[goTypeName([]string{name})] = "names " + name + ", an rpc that takes or returns what changed"
		}
	}
	for _, uses := range r.uses {
		for _, name := range uses.names {
			n.idents[name] = "names " + name + " of the generated code, which may stand for something else now"
		}
	}
	more.gatherMarks(n)
	return n
}

// near reports whether a text of the package in dir, a file or a declaration,
// may hold what can meet a change, by its words alone, as newcomers.near does.
func (r *routes) near(n newcomers, dir string, src []byte) bool {
	if end := importsEnd(src); importsReader(src[:end]) || mentionsAny(src[end:], r.places...) {
		return true
	}
	kept, visible := n.code.kept[dir], r.visibleIn(n.code, dir)
	for at := 0; at < len(src); at++ {
		if !wordBytes[src[at]] {
			continue
		}
		start := at
		for at < len(src) && wordBytes[src[at]] {
			at++
		}
		word := src[start:at]
		if r.starts[word[0]]&(1<<min(len(word), 31)) == 0 && !(len(word) > 9 && descriptorEnds[word[len(word)-1]]) {
			continue
		}
		as := r.marks[string(word)]
		dotted := as != 0 && behindDot(src[:start])
		switch {
		case as&markWord != 0, as&markSelected != 0 && dotted, len(word) > 5 && namesDescriptor(string(word)):
			return true
		case as&markCalled != 0 && start > 0 && src[start-1] == '/':
			return true
		case as&markQuoted != 0 && start > 0 && at < len(src) && src[at] == '"' && src[start-1] == '"':
			return true
		case (as&markAsked != 0 && dotted || as&markHeld != 0 && (kept[string(word)] || dotted && visible[string(word)])) && handsOn(src[at:]):
			return true
		}
	}
	return false
}

// wordBytes are the bytes a name of a proto file is made of (wordByte), and
// descriptorEnds the last ones of the names of descriptors (namesDescriptor).
var wordBytes, descriptorEnds = func() (words, ends [256]bool) {
	for c := range words {
		words[c] = wordByte(byte(c))
	}
	ends['r'], ends['s'], ends['c'] = true, true, true
	return words, ends
}()

// behindDot reports whether a name that follows a text in a Go file may be
// selected of something: the dot may end a line above, and a comment may stand
// between the two.
func behindDot(text []byte) bool {
	before := bytes.TrimRight(text, " \t\r\n")
	switch {
	case bytes.HasSuffix(before, []byte(".")), bytes.HasSuffix(before, []byte("*/")):
		return true
	case len(before) == len(text):
		return false
	}
	return bytes.Contains(before[bytes.LastIndexByte(before, '\n')+1:], []byte("//"))
}

// handsOn reports whether what follows a name in a Go file may hand on the
// value it stands for: not where the name is compared, set or declared, nor
// where something is selected of it, which is asked by its own name.
func handsOn(rest []byte) bool {
	rest = bytes.TrimLeft(rest, " \t\r")
	if after, dot := bytes.CutPrefix(rest, []byte(".")); dot {
		after = bytes.TrimLeft(after, " \t\r\n")
		return len(after) == 0 || !wordBytes[after[0]]
	}
	return len(rest) == 0 || strings.IndexByte("\n,;:()[]{}/", rest[0]) >= 0
}

// importsReader reports whether the imports of a Go file name a package whose
// work is to read Go packages (goReaders), or descriptors, but for those whose
// lists are known by name (descriptorPackages).
func importsReader(imports []byte) bool {
	for reader := range goReaders {
		if bytes.Contains(imports, []byte(strconv.Quote(reader))) {
			return true
		}
	}
	for _, part := range slices.Concat(fileReaders, descriptorPackages) {
		for rest := imports; ; {
			at := bytes.Index(rest, []byte(part))
			if at < 0 {
				break
			}
			from, to := bytes.LastIndexAny(rest[:at], "\"`\n")+1, bytes.IndexAny(rest[at:], "\"`\n")
			if from > 0 && rest[from-1] != '\n' && to >= 0 && rest[at+to] != '\n' && !knownReflection[string(rest[from:at+to])] {
				return true
			}
			rest = rest[at+len(part):]
		}
	}
	return false
}

// fileReaders are what the import path of a package holds that asks the registry
// by functions of its own, or that is handed a message and reads the file it is
// of, with all that stands there: protobuf's first module for Go and the forks of
// it; CEL, whose expressions may name any type of such a file; and what writes
// messages for a schema registry, which is given the file, and with each message
// its place there.
var fileReaders = []string{"golang/protobuf/", "gogo/protobuf/", "gogoproto/", "cel-go/", "schemaregistry"}

// knownReflection are the import paths with "reflect" in them whose lists are
// known by name (descriptorPackages).
var knownReflection = map[string]bool{"reflect": true, protoreflectPath: true, protoregistryPath: true}

// importsEnd returns where the imports of a Go file end: at the first line
// that starts another declaration, in no comment. The text of a declaration has
// none.
func importsEnd(src []byte) int {
	for at := 0; at < len(src); {
		line, _, _ := bytes.Cut(src[at:], []byte("\n"))
		for _, start := range []string{"func", "var", "const", "type"} {
			if bytes.HasPrefix(line, []byte(start)) {
				return at
			}
		}
		code, _, _ := bytes.Cut(line, []byte("//"))
		if open := bytes.LastIndex(code, []byte("/*")); open >= 0 {
			if closed := bytes.Index(src[at+open:], []byte("*/")); closed > len(line)-open {
				at += open + closed
				continue
			}
		}
		at += len(line) + 1
	}
	return len(src)
}

// mentionsAny reports whether a text holds one of some parts.
func mentionsAny(src []byte, parts ...string) bool {
	return slices.ContainsFunc(parts, func(part string) bool { return bytes.Contains(src, []byte(part)) })
}

// visibleIn returns the fields, the methods and the exported variables and
// functions that stand for a descriptor and that the package in dir can name
// behind a dot: those of its own and of the packages it imports.
func (r *routes) visibleIn(code descriptorCode, dir string) map[string]bool {
	if names, ok := r.visible[dir]; ok {
		return names
	}
	names := map[string]bool{}
	maps.Copy(names, code.members[dir])
	if r.importsEvery {
		maps.Copy(names, code.shown)
	}
	for _, imported := range r.in.Map.Packages[dir].Imports {
		for _, of := range []map[string]bool{code.members[imported], code.kept[imported]} {
			for name := range of {
				if ast.IsExported(name) {
					names[name] = true
				}
			}
		}
	}
	r.visible[dir] = names
	return names
}

// quietStd reports whether a package is one of Go's standard library that
// cannot show what a descriptor holds: all but those that print or encode any
// value they are handed.
func quietStd(importPath string) bool {
	first, _, _ := strings.Cut(importPath, "/")
	return !strings.Contains(first, ".") && first != "encoding" && !strings.HasSuffix(importPath, "/template") &&
		!slices.Contains([]string{"fmt", "log", "log/slog", "reflect", "expvar"}, importPath)
}

// handsBack are the packages of the standard library that return values of the
// types they are handed.
var handsBack = map[string]bool{"cmp": true, "iter": true, "maps": true, "slices": true, "sync": true, "sync/atomic": true, "unique": true}

// owns reports whether a method called on a value whose type the text does not
// show is taken for one of the workspace's, which is asked itself: one of the
// file's package or of a package it imports, or else one of any package that
// takes a descriptor. One that takes any value does not say in its text that it
// is handed a descriptor, and is not taken for it.
func (r *routes) owns(d descriptorImports, name string) bool {
	typed, found := r.methodOf(d.dir, name, true)
	for _, dir := range d.packages {
		if of, ok := r.methodOf(dir, name, false); ok {
			typed, found = of && (typed || !found), true
		}
	}
	if found {
		return typed
	}
	return d.code.takers[name]
}

// fromOutside reports whether the value that a method is called on is a field
// whose type is from outside the workspace, as a type of the file's package or of
// one that it imports has one of that name. Its methods are none of the
// workspace's, whatever they are called.
func (r *routes) fromOutside(d descriptorImports, value ast.Expr) bool {
	field, ok := ast.Unparen(value).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	return slices.ContainsFunc(append(slices.Collect(maps.Values(d.packages)), d.dir), func(dir string) bool { return dir != "" && r.foreignFields(dir)[field.Sel.Name] })
}

// foreignFields returns the names of the fields in the types of a package whose
// type is of a package from outside the workspace that may show what it is handed.
func (r *routes) foreignFields(dir string) map[string]bool {
	if names, ok := r.foreign[dir]; ok {
		return names
	}
	names := map[string]bool{}
	r.foreign[dir] = names
	n := newcomers{inner: r.inner, routes: r}
	for _, file := range append(r.goFiles(dir), r.in.Source.TestFiles(dir)...) {
		parsed, err := parser.ParseFile(token.NewFileSet(), "", r.in.Source.New(file), parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		imports := n.importsOf(dir, parsed)
		foreign := func(name string) bool { return imports.others[name] != "" || imports.readers[name] != "" }
		ast.Inspect(parsed, func(node ast.Node) bool {
			if of, ok := node.(*ast.StructType); ok {
				for _, field := range of.Fields.List {
					for _, name := range field.Names {
						names[name.Name] = names[name.Name] || slices.ContainsFunc(slices.Collect(maps.Keys(identsIn(field.Type))), foreign)
					}
				}
			}
			return true
		})
	}
	return names
}

// methodOf reports whether a type of a package has a method of that name, or a
// field of it that holds a function, its interfaces among them, and whether
// each says what it takes. tests asks the package's test files too, and "" is
// no package of the workspace.
func (r *routes) methodOf(dir, name string, tests bool) (typed, found bool) {
	if dir == "" {
		return false, false
	}
	files := r.goFiles(dir)
	if tests {
		files = append(files, r.in.Source.TestFiles(dir)...)
	}
	for _, file := range files {
		if of, ok := r.methodsIn(file, name)[name]; ok {
			typed, found = of && (typed || !found), true
		}
	}
	return typed, found
}

// goFiles returns the Go files directly in dir, no test files, without those
// that a build left in the working tree.
func (r *routes) goFiles(dir string) []string {
	return slices.DeleteFunc(slices.Clone(r.in.Source.GoFiles(dir)), func(file string) bool { return !r.tree[file] })
}

// methodsIn returns the names of the methods and of the fields that hold a
// function in a Go file, each with whether all of that name say what they take,
// as none does in a file that changed since the map's commit; nil for one that
// does not hold the name asked for.
func (r *routes) methodsIn(file, name string) map[string]bool {
	names, read := r.methods[file]
	if read {
		return names
	}
	src := r.in.Source.New(file)
	if !bytes.Contains(src, []byte(name)) {
		return nil
	}
	names = map[string]bool{}
	r.methods[file] = names
	note := func(method string, of *ast.FuncType, generic map[string]bool) {
		typed, had := names[method]
		names[method] = (typed || !had) && !takesAny(of, generic) && !r.differs[file]
	}
	parsed, err := parser.ParseFile(token.NewFileSet(), "", src, parser.SkipObjectResolution)
	if err != nil {
		return names
	}
	ast.Inspect(parsed, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.FuncDecl:
			if x.Recv != nil && len(x.Recv.List) == 1 {
				note(x.Name.Name, x.Type, identsIn(x.Recv.List[0].Type))
			}
			return false
		case *ast.Field:
			if of, ok := x.Type.(*ast.FuncType); ok {
				for _, name := range x.Names {
					note(name.Name, of, nil)
				}
			}
		}
		return true
	})
	return names
}

// takesAny reports whether a method takes a value of any type: of any, of an
// interface written out, or of a type its receiver was given (generic).
func takesAny(method *ast.FuncType, generic map[string]bool) (takes bool) {
	ast.Inspect(method.Params, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.InterfaceType:
			takes = true
		case *ast.Field:
			for name := range identsIn(x.Type) {
				takes = takes || name == "any" || generic[name]
			}
		}
		return !takes
	})
	return takes
}

// identsIn are the names in an expression.
func identsIn(e ast.Expr) map[string]bool {
	names := map[string]bool{}
	ast.Inspect(e, func(node ast.Node) bool {
		if id, ok := node.(*ast.Ident); ok {
			names[id.Name] = true
		}
		return true
	})
	return names
}

// routeFlow is the search for what a declaration does with what a route leads
// it to.
type routeFlow struct {
	*routes
	routeFunc
	in     ast.Decl
	parent map[ast.Node]ast.Node
	// asked are its variables that are asked about, by their names, and at is
	// the parameter that is followed, by its key in named.
	asked map[string]bool
	at    string
	// renames is set where a name of the kind came or went that is followed
	// (routes.renamed), and there while what was looked up by such a name is that
	// the text does not show: whoever compares it with nil, or asks for its name,
	// asks whether there is one.
	renames, there bool
}

func (r *routes) flow(decl ast.Decl, imports descriptorImports, names bindings) *routeFlow {
	f := &routeFlow{routes: r, in: decl, parent: map[ast.Node]ast.Node{}, asked: map[string]bool{}}
	f.imports, f.names = imports, names
	f.decl, _ = decl.(*ast.FuncDecl)
	var within []ast.Node
	ast.Inspect(decl, func(node ast.Node) bool {
		if node == nil {
			within = within[:len(within)-1]
			return true
		}
		if len(within) > 0 {
			f.parent[node] = within[len(within)-1]
		}
		within = append(within, node)
		return true
	})
	return f
}

// meets says how a declaration of a file can meet what changed by a route, by
// the name of a Go type, or by a call made by hand; "" where it cannot.
// reflects is set for a file that imports the types of descriptors, and given
// where what is declared outside the functions may be a value of that type, or
// the path of that call, for those that name it.
func (r *routes) meets(decl ast.Decl, imports descriptorImports, names bindings, reflects bool) (how string, given bool) {
	var flow *routeFlow
	follow := func() *routeFlow {
		if flow == nil {
			flow = r.flow(decl, imports, names)
		}
		return flow
	}
	_, function := decl.(*ast.FuncDecl)
	named := func(dir, name string, at ast.Node) {
		isType, service := r.types[dir][name], r.interfaces[name] && (dir == r.dir || strings.HasPrefix(dir, r.dir+"/"))
		switch {
		case (isType || service) && function, isType && follow().gives(at):
			how, given = "names "+name+", generated for what changed or holds it", !function
		case imports.test && r.procedures[name]:
			how = "names " + name + ", the path of an rpc that takes or returns what changed"
		}
	}
	var visit func(ast.Node) bool
	visit = func(node ast.Node) bool {
		if how != "" {
			return false
		}
		switch x := node.(type) {
		case *ast.BasicLit:
			if call := r.called(x.Value); call != "" {
				how, given = "names the path of "+call+", an rpc that takes or returns what changed", !function
			}
		case *ast.Ident:
			for _, dir := range imports.bare {
				named(dir, x.Name, x)
			}
		case *ast.SelectorExpr:
			q, ofPackage := names.imported(x.X)
			switch {
			case ofPackage && x.Sel.Name == "NewTypes":
				how = "makes messages of every type it has the descriptor of (NewTypes)"
			case ofPackage:
				named(imports.packages[q], x.Sel.Name, x)
			case r.ways[x.Sel.Name]:
				how = follow().leads(x, reflects)
			}
			ast.Inspect(x.X, visit)
			return false
		}
		return true
	}
	ast.Inspect(decl, visit)
	return how, given
}

// starting are the variables of a declaration in which meets found something, and
// whose initialisers run something as the process starts, with the imports of
// their file.
type starting struct {
	vars    []*ast.ValueSpec
	imports []*ast.ImportSpec
}

// starting returns those of a declaration; nil for one of no variables.
func (r *routes) starting(decl ast.Decl, imports descriptorImports, names bindings, file *ast.File) *starting {
	d, _ := decl.(*ast.GenDecl)
	if d == nil || d.Tok != token.VAR {
		return nil
	}
	generated := nilConversions{qualifiers: map[string]bool{}, isStruct: func(string) bool { return true }}
	for name, dir := range imports.packages {
		generated.qualifiers[name] = r.generated[dir]
	}
	out := &starting{imports: file.Imports}
	for _, spec := range d.Specs {
		of := spec.(*ast.ValueSpec)
		if how, _ := r.meets(&ast.GenDecl{Tok: d.Tok, Specs: []ast.Spec{of}}, imports, names, reflects(file)); how != "" && !makes(of, generated) {
			out.vars = append(out.vars, of)
		}
	}
	return out
}

// makes reports whether the initialiser of a variable only makes values: it calls
// nothing but new, and converts nil to a pointer to a type of generated code.
func makes(spec *ast.ValueSpec, generated nilConversions) (only bool) {
	only = true
	for _, value := range spec.Values {
		ast.Inspect(value, func(node ast.Node) bool {
			switch x := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				call, ok := x.Fun.(*ast.Ident)
				only = only && (ok && call.Name == "new" || generated.runsNothing(x))
			case *ast.UnaryExpr:
				only = only && x.Op != token.ARROW
			}
			return only
		})
	}
	return only
}

// among returns the index as if the binaries that link each package had no other
// tests than those: one test of a binary answers for what the binary runs as it
// starts, and has to be one that is asked.
func (ix *index) among(tests map[int]string) *index {
	few := *ix
	few.linkers = map[string][]int{}
	for dir, every := range ix.linkers {
		few.linkers[dir] = slices.DeleteFunc(slices.Clone(every), func(at int) bool { return tests[at] == "" })
	}
	return &few
}

// startsSeeing picks the tests for what the variables of a sighting do beside
// taking a value, which those that name them read: a function that one holds,
// for the tests that executed it, and an initialiser, which may keep the value
// where no name leads to it, or fail (pickInitialisers).
func (s *selection) startsSeeing(p *protoSources, dir, file string, sight sighting) {
	if sight.starts == nil {
		return
	}
	what := "a function of a package-level variable of " + file
	s.pickKeyAs(FuncKey(file, VarsFunc), "executed "+what+", which "+sight.how, what+", which a test executes in one run and not in another, "+sight.how)
	known := s.resolver(dir, p.changed[file])
	scope := newInitScope(sight.starts.imports, known, nilConversions{isStruct: known.structTypes(), bare: true})
	for _, spec := range sight.starts.vars {
		impure, fails := pureInit(spec, scope)
		if impure != "" {
			impure = "it is not pure: " + impure
		}
		s.pickInitialisers(dir, "its binary links the package "+dir+", and the initialiser of "+spec.Names[0].Name+" in "+file+" "+sight.how, impure, fails)
	}
}

// called returns the rpc of calls whose path a text holds, "" for none:
// "desk.v1.OrderService/Place", or "/Place" where the text does not show whose
// it is.
func (r *routes) called(text string) string {
	for at := range len(text) {
		if text[at] != '/' {
			continue
		}
		start, end := at, at+1
		for start > 0 && wordBytes[text[start-1]] {
			start--
		}
		for end < len(text) && wordBytes[text[end]] {
			end++
		}
		service, rpc := text[start:at], text[at+1:end]
		for _, of := range r.calls[rpc] {
			if service == of || service == "" || start > 0 && text[start-1] == '%' {
				return of + "/" + rpc
			}
		}
	}
	return ""
}

// gives reports whether a declaration outside the functions that names a type
// lets code that names the one hold a value of the other, or a measure of it: a
// variable, a constant, a type that is another name for it or a list of it, or a
// struct type with a field that is one. A field that is a pointer to one, a list
// or a map of them is set where the type is named again, but for an exported
// one, which a decoder sets by reflection, and one that is embedded, whose
// fields and methods the struct has too.
func (f *routeFlow) gives(x ast.Node) bool {
	if f.in.(*ast.GenDecl).Tok != token.TYPE {
		return true
	}
	value := true
	for node := f.parent[x]; node != nil; node = f.parent[node] {
		switch at := node.(type) {
		case *ast.FuncType, *ast.InterfaceType:
			return false
		case *ast.StructType:
			return value
		case *ast.Field:
			value = value || len(at.Names) == 0 || slices.ContainsFunc(at.Names, (*ast.Ident).IsExported)
		case *ast.StarExpr, *ast.MapType, *ast.ChanType:
			value = false
		case *ast.ArrayType:
			value = value && at.Len != nil
		}
	}
	return true
}

// leads says how a selector that is named as a route leads to what changed, ""
// where it does not, or where no more than a name is asked of what it leads
// to.
func (f *routeFlow) leads(x *ast.SelectorExpr, reflects bool) string {
	name := x.Sel.Name
	call, called := f.up(x).(*ast.CallExpr)
	if !called || ast.Unparen(call.Fun) != x || f.ofType(x.X) {
		// A method that is handed on, or called as a function of its type, or a
		// field of that name.
		if f.names.descriptor(x.X) || reflects && !f.isField(x) {
			return "hands on what leads to it (" + name + ")"
		}
		return ""
	}
	if f.imports.std[f.names.origin(x.X)] {
		// A method of a type of the standard library, as exec.Cmd's Output.
		return ""
	}
	of, shown := f.lookedUp(x.X)
	asks := len(call.Args) == 0
	f.renames = f.renamed[kindsOf[name]]
	switch kind, finder := finders[name]; {
	case finder:
		f.there = f.renames && !ownName(call.Args)
		asks = f.finds(call) && !f.only(call, kind)
		f.there = false
	case strings.HasPrefix(name, "Range"):
		asks = true
	case name == "Input" || name == "Output":
		rpcs := map[string]map[string]bool{"Input": f.takes, "Output": f.returns}[name]
		asks = asks && (!shown || rpcs[of]) && !f.only(call, aDescriptor)
	case name == "Parent":
		asks = asks && !f.only(call, aDescriptor)
	default:
		asks = asks && !f.only(call, aList)
	}
	if !asks {
		return ""
	}
	return "asks more than its name of what it is led to (" + name + ")"
}

// ofType reports whether what a method is selected of is a type of descriptors, or
// of a registry, and no value: protoreflect.FileDescriptor.Messages(file).
func (f *routeFlow) ofType(of ast.Expr) bool {
	of = ast.Unparen(of)
	if to, ok := of.(*ast.StarExpr); ok {
		of = ast.Unparen(to.X)
	}
	x, ok := of.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	q, ok := f.names.imported(x.X)
	return ok && f.imports.packages[q] == "" && shows(x) && !strings.HasPrefix(x.Sel.Name, "Global")
}

// ownName reports whether what something is looked up by is the full name of a
// descriptor at hand: there is one of that name.
func ownName(args []ast.Expr) bool {
	if len(args) != 1 {
		return false
	}
	name, ok := unconverted(args[0]).(*ast.CallExpr)
	if !ok {
		return false
	}
	of, ok := name.Fun.(*ast.SelectorExpr)
	return ok && of.Sel.Name == "FullName"
}

// finds reports whether the name a registry is asked for may be that of what
// changed: not where the text shows it, for a text that holds the name of what
// changed counts by itself (newcomers.named), nor where it is that of what an
// rpc takes, or returns, and none of those changed.
func (f *routeFlow) finds(call *ast.CallExpr) bool {
	if len(call.Args) != 1 {
		return false
	}
	if _, shown := literalName(call.Args[0]); shown {
		return false
	}
	name, ok := unconverted(call.Args[0]).(*ast.CallExpr)
	if !ok {
		return true
	}
	of, ok := name.Fun.(*ast.SelectorExpr)
	if !ok || of.Sel.Name != "FullName" {
		return true
	}
	end, ok := f.setTo(of.X).(*ast.CallExpr)
	if !ok {
		return true
	}
	route, ok := end.Fun.(*ast.SelectorExpr)
	return !ok || !(route.Sel.Name == "Input" && len(f.takes) == 0 || route.Sel.Name == "Output" && len(f.returns) == 0)
}

// lookedUp returns the name that the member of a list was looked up by, where
// the text shows it.
func (f *routeFlow) lookedUp(e ast.Expr) (name string, shown bool) {
	call, ok := f.setTo(e).(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return "", false
	}
	if by, ok := call.Fun.(*ast.SelectorExpr); !ok || by.Sel.Name != "ByName" {
		return "", false
	}
	return literalName(call.Args[0])
}

// setTo returns what a variable of the declaration that is set in one place is
// set to there, or the expression itself.
func (f *routeFlow) setTo(e ast.Expr) ast.Expr {
	e = ast.Unparen(e)
	name, ok := e.(*ast.Ident)
	if !ok {
		return e
	}
	var values []ast.Expr
	set := func(to ast.Expr, value ast.Expr) {
		if id, ok := to.(*ast.Ident); ok && id.Name == name.Name {
			values = append(values, value)
		}
	}
	ast.Inspect(f.in, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.AssignStmt:
			for i, to := range x.Lhs {
				switch {
				case len(x.Lhs) == len(x.Rhs):
					set(to, x.Rhs[i])
				case i == 0:
					set(to, x.Rhs[0])
				default:
					set(to, nil)
				}
			}
		case *ast.ValueSpec:
			// One without a value is nil until it is set.
			for i, to := range x.Names {
				if i < len(x.Values) {
					set(to, x.Values[i])
				} else if len(x.Values) > 0 {
					set(to, nil)
				}
			}
		case *ast.Field:
			for _, to := range x.Names {
				set(to, nil)
			}
		case *ast.RangeStmt:
			set(x.Key, nil)
			set(x.Value, nil)
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				set(x.X, nil)
			}
		}
		return true
	})
	if len(values) != 1 || values[0] == nil {
		return e
	}
	return ast.Unparen(values[0])
}

// unconverted returns what a conversion to one of the types of names converts,
// or the expression itself.
func unconverted(e ast.Expr) ast.Expr {
	e = ast.Unparen(e)
	if call, ok := e.(*ast.CallExpr); ok && len(call.Args) == 1 {
		if to, ok := call.Fun.(*ast.SelectorExpr); ok && (to.Sel.Name == "FullName" || to.Sel.Name == "Name") {
			return ast.Unparen(call.Args[0])
		}
	}
	return e
}

// literalName returns the text of a string literal, converted to a name or
// not.
func literalName(e ast.Expr) (text string, ok bool) {
	lit, ok := unconverted(e).(*ast.BasicLit)
	if !ok {
		return "", false
	}
	text, err := strconv.Unquote(lit.Value)
	return text, err == nil
}

// up returns what a node stands in, its parentheses left out.
func (f *routeFlow) up(node ast.Node) ast.Node {
	at := f.parent[node]
	for {
		paren, ok := at.(*ast.ParenExpr)
		if !ok {
			return at
		}
		at = f.parent[paren]
	}
}

// isField reports whether a selector that is not called is a field or a type,
// and no method that is handed on: something is selected of it, it is indexed,
// ranged over, compared or set, or it is the type of a literal.
func (f *routeFlow) isField(x *ast.SelectorExpr) bool {
	switch at := f.up(x).(type) {
	case *ast.SelectorExpr, *ast.IndexExpr, *ast.BinaryExpr, *ast.RangeStmt:
		return true
	case *ast.CompositeLit:
		return at.Type == x
	case *ast.AssignStmt:
		return slices.Contains(at.Lhs, ast.Expr(x))
	}
	return false
}

// only reports whether what is done with a value a route leads to asks no more
// of it than a name, or makes a message of it, which executes the message's
// code.
func (f *routeFlow) only(e ast.Expr, kind routed) bool {
	switch at := f.up(e).(type) {
	case *ast.SelectorExpr:
		call, ok := f.up(at).(*ast.CallExpr)
		if !ok || ast.Unparen(call.Fun) != at {
			return false
		}
		switch at.Sel.Name {
		case "FullName", "Name":
			return kind == aDescriptor && !f.there
		case "New":
			return kind == aType
		case "Descriptor":
			return f.only(call, aDescriptor)
		case "Len":
			// Where one came or went, a list is one whatever it is asked for
			// (memberLists).
			return kind == aList
		case "ByName":
			if len(call.Args) != 1 {
				return false
			}
			if _, shown := literalName(call.Args[0]); shown {
				return true
			}
			defer func(was bool) { f.there = was }(f.there)
			f.there = f.renames
			return f.only(call, aDescriptor)
		}
		return false
	case *ast.BinaryExpr:
		// One descriptor is compared with another, or with nil.
		return !f.there && (at.Op == token.EQL || at.Op == token.NEQ)
	case *ast.ExprStmt:
		return true
	case *ast.TypeAssertExpr:
		// What was found is taken for no message and no enum.
		to, ok := at.Type.(*ast.SelectorExpr)
		return ok && (to.Sel.Name == "FileDescriptor" || !f.ways["Services"] && (to.Sel.Name == "ServiceDescriptor" || to.Sel.Name == "MethodDescriptor"))
	case *ast.AssignStmt:
		place := slices.Index(at.Rhs, e)
		if place < 0 || at.Tok != token.DEFINE {
			return false
		}
		name, ok := at.Lhs[place].(*ast.Ident)
		return ok && f.variable(name.Name, kind)
	case *ast.ValueSpec:
		// One outside the functions may be read anywhere.
		place := slices.Index(at.Values, e)
		return f.decl != nil && place >= 0 && f.variable(at.Names[place].Name, kind)
	case *ast.CallExpr:
		return kind == aDescriptor && f.parameter(at, slices.Index(at.Args, e))
	}
	return false
}

// variable is only for every mention of a variable of the declaration, but for
// those that set it.
func (f *routeFlow) variable(name string, kind routed) bool {
	if name == "_" {
		// The error beside it says whether there is one.
		return !f.there
	}
	// One may be set to itself, or to another that is set to it.
	key := fmt.Sprintln(name, kind, f.there)
	if f.asked[key] {
		return true
	}
	f.asked[key] = true
	defer delete(f.asked, key)
	ok := true
	ast.Inspect(f.in, func(node ast.Node) bool {
		id, isName := node.(*ast.Ident)
		if !isName || id.Name != name {
			return ok
		}
		switch at := f.parent[id].(type) {
		case *ast.SelectorExpr:
			if at.Sel == id {
				return ok
			}
		case *ast.AssignStmt:
			if slices.Contains(at.Lhs, ast.Expr(id)) {
				return ok
			}
		case *ast.ValueSpec:
			if slices.Contains(at.Names, id) {
				return ok
			}
		case *ast.Field:
			return ok
		}
		ok = ok && (f.only(id, kind) || kind == aType && f.madeBefore(id) || kind == aDescriptor && f.unregistered(id))
		return ok
	})
	return ok
}

// madeBefore reports whether a message of the type that a variable holds was
// made before one of its mentions, by a statement of the function's own body
// that every way to the mention runs: the message's code was executed then, and
// whatever becomes of the type is seen by that.
func (f *routeFlow) madeBefore(id *ast.Ident) bool {
	if f.decl == nil || jumps(f.decl) || f.setTo(id) == ast.Expr(id) {
		return false
	}
	makes := func(node ast.Node) (made bool) {
		ast.Inspect(node, func(node ast.Node) bool {
			switch x := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BinaryExpr:
				// The right side of these may not run.
				return x.Op != token.LAND && x.Op != token.LOR
			case *ast.CallExpr:
				if method, ok := x.Fun.(*ast.SelectorExpr); ok && method.Sel.Name == "New" && len(x.Args) == 0 {
					of, ok := method.X.(*ast.Ident)
					made = made || ok && of.Name == id.Name
				}
			}
			return !made
		})
		return made
	}
	for _, statement := range f.decl.Body.List {
		if id.Pos() < statement.End() {
			return false
		}
		switch x := statement.(type) {
		case *ast.AssignStmt, *ast.ExprStmt:
			if makes(x) {
				return true
			}
		case *ast.IfStmt:
			if x.Init != nil && makes(x.Init) || makes(x.Cond) {
				return true
			}
		}
	}
	return false
}

// unregistered reports whether a mention of a descriptor is reached only where
// the registry holds no message of its name: in the else of a search for it,
// or after one that returned what it found. A test that is asked executed code
// generated from the file, or is of a package whose test files name its
// descriptor, so what the test links has registered all that the file declares.
func (f *routeFlow) unregistered(id *ast.Ident) bool {
	for node := ast.Node(id); f.parent[node] != nil; node = f.parent[node] {
		switch at := f.parent[node].(type) {
		case *ast.IfStmt:
			if node == ast.Node(at.Else) && findsIt(at, id.Name) {
				return true
			}
		case *ast.BlockStmt:
			for _, statement := range at.List {
				if statement.Pos() >= node.Pos() {
					break
				}
				found, ok := statement.(*ast.IfStmt)
				if ok && findsIt(found, id.Name) && len(found.Body.List) > 0 {
					if _, returns := found.Body.List[len(found.Body.List)-1].(*ast.ReturnStmt); returns {
						return true
					}
				}
			}
		}
	}
	return false
}

// findsIt reports whether an if statement asks the registry for the message
// that a variable is the descriptor of, and runs its body where it has it:
//
//	if t, err := protoregistry.GlobalTypes.FindMessageByName(desc.FullName()); err == nil {
func findsIt(is *ast.IfStmt, desc string) bool {
	set, ok := is.Init.(*ast.AssignStmt)
	if !ok || len(set.Lhs) != 2 || len(set.Rhs) != 1 {
		return false
	}
	return types.ExprString(set.Rhs[0]) == "protoregistry.GlobalTypes.FindMessageByName("+desc+".FullName())" &&
		types.ExprString(is.Cond) == types.ExprString(set.Lhs[1])+" == nil"
}

// parameter is only for what a call hands to a function of the workspace, by
// its place among the arguments. A method is not followed, nor is a function
// outside the workspace or one that the declaration makes itself.
func (f *routeFlow) parameter(call *ast.CallExpr, place int) bool {
	dir, name := f.imports.dir, ""
	switch to := callee(call).(type) {
	case *ast.Ident:
		if _, own := f.names.own[to.Name]; !own {
			name = to.Name
		}
	case *ast.SelectorExpr:
		if q, ok := f.names.imported(to.X); ok && f.imports.packages[q] != "" {
			dir, name = f.imports.packages[q], to.Sel.Name
		}
	}
	key := fmt.Sprintln(dir, name, place, f.there)
	if key == f.at {
		// One that hands it to itself asks no more of it there.
		return true
	}
	if known, ok := f.named[key]; ok {
		return known
	}
	// Two that hand it to each other are not told apart.
	f.named[key] = false
	fn := f.function(dir, name)
	if fn == nil || fn.decl.Body == nil {
		return false
	}
	at := 0
	for _, field := range fn.decl.Type.Params.List {
		if _, more := field.Type.(*ast.Ellipsis); more {
			return false
		}
		for _, id := range field.Names {
			if at == place {
				inner := f.flow(fn.decl, fn.imports, fn.names)
				inner.at, inner.there = key, f.there
				f.named[key] = inner.variable(id.Name, aDescriptor)
				return f.named[key]
			}
			at++
		}
	}
	return false
}

// function returns a function of the package in dir that is no method; nil for
// one that two of its files declare, for two systems, and for one of a file
// that changed since the map's commit: a test executed what it was, and executes
// what it is.
func (r *routes) function(dir, name string) *routeFunc {
	if funcs, ok := r.funcs[dir]; ok {
		return funcs[name]
	}
	funcs := map[string]*routeFunc{}
	r.funcs[dir] = funcs
	n := newcomers{inner: r.inner, routes: r}
	for _, file := range r.goFiles(dir) {
		parsed, err := parser.ParseFile(token.NewFileSet(), "", r.in.Source.New(file), parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		imports := n.importsOf(dir, parsed)
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			if _, twice := funcs[fn.Name.Name]; twice || r.differs[file] {
				funcs[fn.Name.Name] = nil
				continue
			}
			funcs[fn.Name.Name] = &routeFunc{decl: fn, imports: imports, names: imports.bindings().of(fn)}
		}
	}
	return funcs[name]
}

// reflects reports whether a file imports one of the packages of protobuf's
// descriptors.
func reflects(file *ast.File) bool {
	return slices.ContainsFunc(file.Imports, func(spec *ast.ImportSpec) bool {
		at, err := strconv.Unquote(spec.Path.Value)
		return err == nil && path.Dir(at) == path.Dir(protoreflectPath)
	})
}
