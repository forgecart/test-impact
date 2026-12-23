// Copyright 2026 Forgecart Inc.
// SPDX-License-Identifier: Apache-2.0

package testimpact

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
)

// What can see a declaration that came to a proto file (protoinit.go).
//
// Code that was there before the declaration does not name it. It can still
// meet it, in the ways below and in no other: whatever reads a descriptor, a
// registry or a type at run time asks for one member by its name, or for
// all.
//
//   - It lists what a descriptor, a registry or a Go type holds, counts what
//     it holds, or reads a place in such a list (memberLists), or it hands a
//     descriptor to a package outside the workspace that may, or anything to
//     one whose work that is (descriptorImports).
//   - It writes the fields of a message that no one set (printsUnset).
//   - It has the newcomer's name in a text, to look it up by.
//   - It names the Go type that grew, a message that gained a field or the
//     interfaces of a service that gained an rpc, and so may ask at run time
//     what the type has, prints or satisfies.
//   - It handles a message that gained a field within a message of another
//     file: what writes, reads or checks the outer one does so with the
//     inner one. The test then ran code generated from the outer one's file,
//     which imports the inner one's.
//   - It reads what was generated as files, beside the code it links: it
//     runs the go command on packages or loads them (goReaders), names such
//     a file or its package in a text (generatedFiles), opens a directory
//     such files may stand in, or embeds a file the tree does not hold
//     (readAsFiles).
//
// The code asked is that of the map's commit, which the tests were recorded
// with: a function that can see a newcomer reaches the tests that executed
// it. A declaration that landed since, in a file no record knows as it is
// now, leaves the answer open (landedSight). Generated code the tree does not
// hold cannot be asked, and is taken to see it (unread).
//
// Two things are out of sight, as they are for every change to a proto file:
// a library outside the workspace that lists what the registry holds, or a
// descriptor it was handed in a way the text of the call does not show, and a
// name, the newcomer's or a generated file's, that code that was there reads
// from a file or puts together from parts.

// serviceTypes are what the generators of Go code add to a service's name to
// name the interfaces of its client and of what serves it, which hold a
// method for each rpc.
var serviceTypes = []string{"Client", "Handler", "Server"}

// memberLists are the methods and functions that list, count or place what a
// descriptor, a registry or a Go type holds, by the kind of what came: only
// a list that gained something reads differently. "" are those that may show
// any of it.
var memberLists = map[string][]string{
	"rpc":     {"Methods", "NumMethod", "GetServiceInfo"},
	"message": {"Messages", "RangeMessages", "NumMessages"},
	"enum":    {"Enums", "RangeEnums", "NumEnums"},
	"service": {"Services"},
	"field":   {"Fields", "Oneofs", "NumField", "VisibleFields"},
	"":        {"RangeFiles", "RangeFilesByPackage", "Index"},
}

// lookups are the methods of a list of descriptors that return the one
// member of a name: a list read by them alone is not listed.
var lookups = map[string]bool{"ByName": true, "ByJSONName": true, "ByTextName": true}

// printsUnset are the options of protobuf's JSON that write a field no one
// set; every other writer leaves it out.
var printsUnset = []string{"EmitUnpopulated", "EmitDefaultValues"}

// generatedFiles are what the names of the files generated from a proto file
// hold (.pb.go, _grpc.pb.go, .pb.gw.go, .connect.go).
var generatedFiles = []string{".pb.", ".connect.go"}

// goReaders are the packages that read the packages of a Go workspace, and
// goCommands the commands of the go command that do.
var (
	goReaders  = map[string]bool{"go/build": true, "go/importer": true, "golang.org/x/tools/go/packages": true}
	goCommands = map[string]bool{"build": true, "doc": true, "fix": true, "generate": true, "get": true, "install": true, "list": true, "mod": true, "run": true, "test": true, "tool": true, "vet": true, "work": true}
)

// newcomers is what the proto files gained, as code that was there could
// meet it.
type newcomers struct {
	// lists are the names of what lists it (memberLists); words the names
	// of messages, enums, services and rpcs, which any word of a text may
	// be, and texts those of fields, as the proto file, JSON and the
	// generated Go code have them, which a text is as a whole.
	lists, words, texts map[string]bool
	// places are the parts of a text that name a generated file, or a package
	// of generated code that grew, by the end of its directory.
	places []string
	// idents are the names naming which is seeing it, with why: those of
	// printsUnset where a message gained a field, and the Go types that grew
	// where they are not followed to their users (landedSight).
	idents map[string]string
	// inner reports whether an import path is one of the workspace.
	inner func(importPath string) bool
}

// newcomersOf gathers what the proto files gained.
func newcomersOf(gained []gainedProto, inner func(importPath string) bool) newcomers {
	n := newcomers{inner: inner, lists: map[string]bool{}, words: map[string]bool{}, texts: map[string]bool{}, places: slices.Clone(generatedFiles), idents: map[string]string{}}
	list := func(kind string) {
		for _, name := range memberLists[kind] {
			n.lists[name] = true
		}
	}
	list("")
	for _, g := range gained {
		n.places = append(n.places, path.Join(path.Base(path.Dir(g.dir)), path.Base(g.dir)))
		for _, a := range g.added {
			list(a.Kind)
			if a.Kind != "field" {
				n.words[a.Name], n.words[camelCase(a.Name, true)] = true, true
				continue
			}
			for _, name := range []string{a.Name, camelCase(a.Name, false), camelCase(a.Name, true), "Get" + camelCase(a.Name, true)} {
				n.texts[name] = true
			}
			for _, name := range printsUnset {
				n.idents[name] = "writes the fields of a message that are not set (" + name + ")"
			}
		}
	}
	return n
}

// camelCase is a field's name as JSON has it, or, with a capital first, a
// name as the generated Go code does.
func camelCase(name string, capital bool) string {
	var b strings.Builder
	for part := range strings.SplitSeq(name, "_") {
		if part != "" && (capital || b.Len() > 0) {
			part = strings.ToUpper(part[:1]) + part[1:]
		}
		b.WriteString(part)
	}
	return b.String()
}

// grownTypes are the names of the Go types that grew: the messages that
// gained a field, and the interfaces of the services that gained an rpc.
func (g gainedProto) grownTypes() (messages, services []string) {
	grown, asked := map[string]bool{}, map[string]bool{}
	for _, a := range g.added {
		switch a.Kind {
		case "field":
			grown[strings.Join(a.In, "_")] = true
		case "rpc":
			for _, suffix := range serviceTypes {
				asked[a.In[0]+suffix] = true
			}
		}
	}
	return sortedKeys(grown), sortedKeys(asked)
}

// sighting is a declaration of a Go file that can see a newcomer, how, and
// its text.
type sighting struct {
	decl      ast.Decl
	how, text string
}

// sighted is what sightings said of a Go file.
type sighted struct {
	sightings []sighting
	ok        bool
}

// near reports whether a Go file may have a declaration that can see a
// newcomer, by its words alone: nearly every file is told apart so, without
// being parsed.
func (n newcomers) near(src []byte) bool {
	for at := 0; at < len(src); at++ {
		if !wordByte(src[at]) {
			continue
		}
		start := at
		for at < len(src) && wordByte(src[at]) {
			at++
		}
		word := string(src[start:at])
		if n.words[word] || n.texts[word] || n.idents[word] != "" || namesDescriptor(word) || descriptorGetters[word] {
			return true
		}
		if !n.lists[word] {
			continue
		}
		next, called := bytes.CutPrefix(bytes.TrimLeft(src[at:], " \t\r\n"), []byte("("))
		if !called && start > 0 && src[start-1] == '.' || called && (takesNothing(next) || takesFunc(word)) {
			return true
		}
	}
	if bytes.Contains(src, []byte(`"go"`)) || slices.ContainsFunc(n.places, func(place string) bool { return bytes.Contains(src, []byte(place)) }) {
		return true
	}
	if !slices.ContainsFunc(append([]string{"go/"}, descriptorPackages...), func(part string) bool { return bytes.Contains(src, []byte(part)) }) {
		return false
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly)
	if err != nil {
		return true
	}
	return len(n.importsOf(file).readers) > 0
}

// takesNothing reports whether the text after the "(" of a call shows no
// argument, or a comment where one may stand.
func takesNothing(text []byte) bool {
	text = bytes.TrimLeft(text, " \t\r\n")
	return len(text) == 0 || text[0] == ')' || text[0] == '/'
}

// takesFunc reports whether a method that lists hands each member to a
// function, or is reflect's function of a type: the others take nothing, and
// one of the same name that does is another.
func takesFunc(list string) bool {
	return strings.HasPrefix(list, "Range") || list == "VisibleFields"
}

// sightings returns the declarations of a Go file that can see a newcomer,
// and false for a file that may have one and does not parse. No file has
// none.
func (n newcomers) sightings(src []byte) ([]sighting, bool) {
	if !n.near(src) {
		return nil, true
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}
	imports := n.importsOf(file)
	var out []sighting
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.GenDecl); ok && d.Tok == token.IMPORT {
			continue
		}
		if how := n.seenIn(decl, imports); how != "" {
			out = append(out, sighting{decl, how, string(src[fset.Position(decl.Pos()).Offset:fset.Position(decl.End()).Offset])})
		}
	}
	return out, true
}

// seenIn says how a declaration of a file with those imports can see a
// newcomer; "" where it cannot.
func (n newcomers) seenIn(decl ast.Decl, imports descriptorImports) (how string) {
	called, looked := calledIn(decl)
	held := descriptorNames(decl)
	ast.Inspect(decl, func(node ast.Node) bool {
		if how != "" {
			return false
		}
		switch x := node.(type) {
		case *ast.CallExpr:
			method, _ := ast.Unparen(x.Fun).(*ast.SelectorExpr)
			other := ""
			if method != nil {
				if q, ok := method.X.(*ast.Ident); ok {
					other = imports.others[q.Name]
				}
			}
			switch {
			case other != "" && slices.ContainsFunc(x.Args, func(arg ast.Expr) bool { return isDescriptor(arg, held) }):
				how = "hands a descriptor to " + other
			case method != nil && n.lists[method.Sel.Name] && !looked[x] && (len(x.Args) == 0 || takesFunc(method.Sel.Name)):
				how = "lists what a descriptor or a type holds (" + method.Sel.Name + ")"
			case runsGo(x.Args, method != nil && programCalls[method.Sel.Name]):
				how = "runs the go command, which reads generated code"
			}
		case *ast.CompositeLit:
			if runsGo(x.Elts, false) {
				how = "runs the go command, which reads generated code"
			}
		case *ast.SelectorExpr:
			q, _ := x.X.(*ast.Ident)
			switch {
			case q != nil && goReaders[imports.readers[q.Name]]:
				how = "reads Go packages by " + imports.readers[q.Name]
			case q != nil && imports.readers[q.Name] != "" && !(path.Base(imports.readers[q.Name]) == "protodesc" && strings.HasPrefix(x.Sel.Name, "NewFile")):
				how = "hands descriptors to " + imports.readers[q.Name]
			case imports.descriptors && n.lists[x.Sel.Name] && !called[x]:
				how = "hands on what lists a descriptor or a type (" + x.Sel.Name + ")"
			}
		case *ast.Ident:
			how = n.idents[x.Name]
		case *ast.BasicLit:
			if x.Kind == token.STRING {
				if name := n.named(x.Value); name != "" {
					how = "holds the name " + name + " in a text"
				}
			}
		}
		return how == ""
	})
	return how
}

// programCalls are the functions of os/exec that run a program or look one
// up.
var programCalls = map[string]bool{"Command": true, "CommandContext": true, "LookPath": true}

// runsGo reports whether the arguments of a call, or the elements of a
// literal, run the go command on packages: "go" stands before one of its
// commands, or anywhere in a call of what runs programs (runs).
func runsGo(args []ast.Expr, runs bool) bool {
	text := func(at int) string {
		if at < len(args) {
			if lit, ok := args[at].(*ast.BasicLit); ok {
				return lit.Value
			}
		}
		return ""
	}
	for at := range args {
		if text(at) == `"go"` && (runs || goCommands[strings.Trim(text(at+1), `"`)]) {
			return true
		}
	}
	return false
}

// calledIn returns the methods a declaration calls, and the calls whose list
// is only looked in by name (lookups): at once, or through a variable the
// list is kept in, every mention of whose name is such a lookup.
func calledIn(decl ast.Decl) (called, looked map[ast.Expr]bool) {
	called, looked = map[ast.Expr]bool{}, map[ast.Expr]bool{}
	kept, mentioned, asked := map[string][]ast.Expr{}, map[string]int{}, map[string]int{}
	ast.Inspect(decl, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.Ident:
			mentioned[x.Name]++
		case *ast.AssignStmt:
			if x.Tok != token.DEFINE || len(x.Lhs) != len(x.Rhs) {
				break
			}
			for i, value := range x.Rhs {
				if name, ok := x.Lhs[i].(*ast.Ident); ok {
					kept[name.Name] = append(kept[name.Name], ast.Unparen(value))
				}
			}
		case *ast.CallExpr:
			fun := ast.Unparen(x.Fun)
			called[fun] = true
			if method, ok := fun.(*ast.SelectorExpr); ok && lookups[method.Sel.Name] {
				list := ast.Unparen(method.X)
				looked[list] = true
				if name, ok := list.(*ast.Ident); ok {
					asked[name.Name]++
				}
			}
		}
		return true
	})
	for name, lists := range kept {
		if mentioned[name] == len(lists)+asked[name] {
			for _, list := range lists {
				looked[list] = true
			}
		}
	}
	return called, looked
}

// named returns the newcomer a string literal names, a word of it, or, for a
// field, all of it; or the generated file or package it names, a part of it.
func (n newcomers) named(literal string) string {
	for _, word := range strings.FieldsFunc(literal, func(r rune) bool { return r > 'z' || !wordByte(byte(r)) }) {
		if n.words[word] {
			return word
		}
	}
	if text, err := strconv.Unquote(literal); err == nil && n.texts[text] {
		return text
	}
	if at := slices.IndexFunc(n.places, func(place string) bool { return strings.Contains(literal, place) }); at >= 0 {
		return n.places[at]
	}
	return ""
}

// wordByte reports whether c is part of a name of a proto file.
func wordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// descriptorPackages are what the import path of a package holds whose work
// is to read whole descriptors: a name with "reflect", but for Go's own and
// those of the descriptors' types and their registry, whose lists are known
// by name (memberLists). protodesc turns a descriptor into a message that
// holds all of it, and its NewFile and NewFiles only make one from such a
// message; vanguard serves every method of a service it is given by name.
var descriptorPackages = []string{"reflect", "protodesc", "vanguard"}

// protoregistryPath is the import path of the registry of descriptors.
const protoregistryPath = "google.golang.org/protobuf/reflect/protoregistry"

// listNothing are packages outside the workspace that list nothing of a
// descriptor they are handed, beside those of protobuf's runtime, whose lists
// are known by name.
var listNothing = map[string]bool{"connectrpc.com/connect": true, "maps": true, "slices": true}

// descriptorImports is what the imports of a Go file say of it.
type descriptorImports struct {
	// readers are the packages whose work is to read whole descriptors
	// (descriptorPackages) or Go packages (goReaders), and others those
	// outside the workspace that may list a descriptor they are handed, each
	// by the names the file may call it by.
	readers, others map[string]string
	// descriptors is set for a file that imports a package of protobuf's or
	// names the variable of a descriptor: a method of its may be handed on
	// uncalled there.
	descriptors bool
}

// importsOf reads the imports of a file from outside the workspace, whose own
// code is asked itself.
func (n newcomers) importsOf(file *ast.File) descriptorImports {
	out := descriptorImports{readers: map[string]string{}, others: map[string]string{}}
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || n.inner(importPath) {
			continue
		}
		protobuf := strings.HasPrefix(importPath, "google.golang.org/protobuf/")
		out.descriptors = out.descriptors || protobuf
		kind := out.others
		switch {
		case goReaders[importPath], !slices.Contains([]string{"reflect", protoreflectPath, protoregistryPath}, importPath) && slices.ContainsFunc(descriptorPackages, func(part string) bool { return strings.Contains(importPath, part) }):
			kind = out.readers
		case protobuf, listNothing[importPath]:
			continue
		}
		if spec.Name != nil {
			kind[spec.Name.Name] = importPath
			continue
		}
		// The name in the package's clause is not in sight: that of its
		// directory, without what tells its version and that it is Go.
		name := path.Base(importPath)
		if version, ok := strings.CutPrefix(name, "v"); ok && strings.Trim(version, "0123456789") == "" {
			name = path.Base(path.Dir(importPath))
		}
		name, _, _ = strings.Cut(name, ".v")
		for _, name := range []string{name, strings.TrimPrefix(name, "go-"), strings.TrimSuffix(name, "-go")} {
			kind[name] = importPath
		}
	}
	if !out.descriptors {
		ast.Inspect(file, func(node ast.Node) bool {
			id, ok := node.(*ast.Ident)
			out.descriptors = out.descriptors || ok && strings.HasPrefix(id.Name, "File_")
			return !out.descriptors
		})
	}
	return out
}

// descriptorGetters are the methods that return a descriptor.
var descriptorGetters = map[string]bool{"ByName": true, "Descriptor": true, "FindDescriptorByName": true, "FindFileByPath": true, "ParentFile": true}

// namesDescriptor reports whether a name is that of a proto file's descriptor
// or of a type of descriptors.
func namesDescriptor(name string) bool {
	return strings.HasPrefix(name, "File_") || strings.HasSuffix(strings.TrimSuffix(name, "s"), "Descriptor")
}

// isDescriptor reports whether an expression is a descriptor or holds one, as
// far as the text shows: held are the names bound to one (descriptorNames).
func isDescriptor(e ast.Expr, held map[string]bool) bool {
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		return held[x.Name]
	case *ast.SelectorExpr:
		return strings.HasPrefix(x.Sel.Name, "File_")
	case *ast.CallExpr:
		method, ok := ast.Unparen(x.Fun).(*ast.SelectorExpr)
		return ok && descriptorGetters[method.Sel.Name]
	case *ast.CompositeLit:
		return slices.ContainsFunc(x.Elts, func(e ast.Expr) bool { return isDescriptor(e, held) })
	}
	return false
}

// descriptorNames returns the names a declaration binds to a descriptor or to
// a list of them: by their type, or by what they are set to.
func descriptorNames(decl ast.Decl) map[string]bool {
	held := map[string]bool{}
	bind := func(name ast.Expr, descriptor bool) {
		if id, ok := name.(*ast.Ident); ok && descriptor {
			held[id.Name] = true
		}
	}
	typed := func(t ast.Expr) (descriptor bool) {
		if t != nil {
			ast.Inspect(t, func(node ast.Node) bool {
				x, ok := node.(*ast.SelectorExpr)
				descriptor = descriptor || ok && namesDescriptor(x.Sel.Name)
				return !descriptor
			})
		}
		return descriptor
	}
	ast.Inspect(decl, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.Field:
			for _, name := range x.Names {
				bind(name, typed(x.Type))
			}
		case *ast.ValueSpec:
			for i, name := range x.Names {
				bind(name, typed(x.Type) || i < len(x.Values) && isDescriptor(x.Values[i], held))
			}
		case *ast.AssignStmt:
			for i, name := range x.Lhs {
				bind(name, isDescriptor(x.Rhs[min(i, len(x.Rhs)-1)], held))
			}
		case *ast.RangeStmt:
			bind(x.Value, isDescriptor(x.X, held))
		}
		return true
	})
	return held
}

// protoSeen are the tests that can see what the proto files gained since the
// map's commit.
type protoSeen struct {
	// problem says why they cannot be told; "" where they can.
	problem string
	// how says how each can, by its place in the map, and withheld are
	// those a narrower level of a rule leaves out.
	how      map[int]string
	withheld map[int]bool
}

// protoSeers returns the tests that can see what the proto files gained
// since the map's commit, at the levels of s.
//
// A function that can see a newcomer reaches the tests that executed it.
// What stands outside the functions of a package, a variable's initialiser
// or a constant, reaches every test whose binary links the package. In a
// test file, a declaration reaches the tests that can run it (testsSee).
func (s *selection) protoSeers() *protoSeen {
	p := s.protoSources()
	if seen := p.seen[s.in.Levels]; seen != nil {
		return seen
	}
	seen := &protoSeen{how: map[int]string{}, withheld: map[int]bool{}}
	p.seen[s.in.Levels] = seen
	if len(p.gained) == 0 {
		return seen
	}
	p.newcomers = newcomersOf(p.gained, func(importPath string) bool {
		_, inner := s.in.Config.PackageDir(importPath)
		return inner
	})
	if seen.problem = s.landedSight(p); seen.problem != "" {
		return seen
	}
	// A selection of its own, in which no proto file answers: what it cannot
	// tell reaches every test.
	o := &selection{
		in: s.in, ix: s.ix, head: s.head, picks: map[int]*Pick{}, place: s.place, spread: map[string]bool{}, reasons: map[int]map[string]bool{}, extra: map[string]*Pick{}, start: s.start,
		codeReached: map[int]bool{}, dropped: map[int]bool{}, twice: s.twice, landings: s.landings, protos: &protoSources{read: true},
	}
	packages := slices.Sorted(maps.Keys(s.in.Map.Packages))
	held := map[string]bool{}
	for _, dir := range packages {
		for _, file := range s.in.Source.GoFiles(dir) {
			held[file] = true
			if !p.generates(file) {
				o.seesIn(p, dir, file)
			}
		}
	}
	o.unread(p, held)
	o.readAsFiles(p)
	for _, dir := range slices.Sorted(maps.Keys(s.in.Tests)) {
		o.testsSee(p, dir)
	}
	for _, g := range p.gained {
		messages, services := g.grownTypes()
		for _, dir := range packages {
			// The package of the messages, and those of the services, under it.
			switch origin := g.file + ", from which it is generated,"; {
			case dir == g.dir:
				o.users(dir, g.pkg, append(messages, services...), nil, origin)
			case path.Dir(dir) == g.dir:
				o.users(dir, path.Base(dir), services, nil, origin)
			}
		}
		if len(messages) == 0 {
			continue
		}
		for _, importer := range g.importers {
			if seen.problem = o.importerSees(importer, g.file); seen.problem != "" {
				return seen
			}
		}
	}
	for at := range o.codeReached {
		if pick := o.picks[at]; pick != nil {
			seen.how[at] = pick.Reason
			continue
		}
		seen.withheld[at] = true
	}
	return seen
}

// landedSight says why the records do not show every test that can see a
// newcomer: a declaration that can came or changed in a Go file landed since
// the map's commit, so no test was recorded with it. "" where none did. A
// declaration of the change itself is judged as any change is; one in a file
// that landed too is not told from it here.
func (s *selection) landedSight(p *protoSources) string {
	n := p.newcomers
	n.idents = maps.Clone(n.idents)
	for _, g := range p.gained {
		messages, services := g.grownTypes()
		for _, name := range append(messages, services...) {
			n.idents[name] = "names " + name + ", whose generated type grew"
		}
	}
	for _, c := range s.in.Since {
		if !strings.HasSuffix(c.Path, ".go") || inTestdata(c.Path) || p.generates(c.Path) {
			continue
		}
		seen, ok := n.sightings(s.in.Source.New(c.Path))
		had, okBefore := n.sightings(s.in.Source.Old(c.Path))
		if !ok || !okBefore {
			return c.Path + ", which landed since the map's commit, does not parse"
		}
		for _, sight := range seen {
			if !slices.ContainsFunc(had, func(was sighting) bool { return was.text == sight.text }) {
				return "a declaration of " + c.Path + " landed since the map's commit and " + sight.how
			}
		}
	}
	return ""
}

// generates reports whether a Go file is named as the one a generator writes
// the messages or the services of a proto file to: the tests that executed it
// are picked for that file (protoFile). One named after a proto file of the
// tree and more (orders_grpc.pb.go) is another generator's.
func (p *protoSources) generates(file string) bool {
	name, ok := strings.CutSuffix(path.Base(file), ".pb.go")
	if !ok {
		name, ok = strings.CutSuffix(path.Base(file), ".connect.go")
	}
	for at := range name {
		ok = ok && (name[at] != '_' || !p.names[name[:at]] || p.names[name])
	}
	return ok
}

// sightingsIn returns the sightings of a Go file as it was before the change
// and before what landed since the map's commit: the version the tests were
// recorded with. Each file is read once. Where nothing changed a file, the
// tree under test has that version too, and is the cheaper one to ask.
func (p *protoSources) sightingsIn(source Source, file string) ([]sighting, bool) {
	seen, asked := p.sighted[file]
	if !asked {
		src := source.New
		if p.changed[file] {
			src = source.Old
		}
		sightings, ok := p.newcomers.sightings(src(file))
		seen = sighted{sightings, ok}
		p.sighted[file] = seen
	}
	return seen.sightings, seen.ok
}

// seesIn picks the tests that a Go file of the package in dir, no test file,
// lets see a newcomer.
func (s *selection) seesIn(p *protoSources, dir, file string) {
	sightings, ok := p.sightingsIn(s.in.Source, file)
	if !ok {
		s.pickLinks(dir, "its binary links the package "+dir+", whose file "+file+" does not parse at the map's commit")
		return
	}
	for _, sight := range sightings {
		if fn, ok := sight.decl.(*ast.FuncDecl); ok {
			what := file + " " + funcName(fn)
			s.pickKeyAs(FuncKey(file, funcName(fn)), "executed "+what+", which "+sight.how, what+", which a test executes in one run and not in another, "+sight.how)
			continue
		}
		s.pickLinks(dir, "its binary links the package "+dir+", and a declaration of "+file+" outside its functions "+sight.how)
	}
}

// unread picks the tests that executed generated code the tree does not
// hold, whose text cannot be asked: held are the Go files that were read.
// The code of a proto file's messages and services is answered for by that
// file (generates), what another generator made of it is not, and that of a
// package of typed queries holds queries alone.
func (s *selection) unread(p *protoSources, held map[string]bool) {
	queries := map[string]bool{}
	for file := range s.ix.byFile {
		if strings.HasSuffix(file, ".sql.go") {
			queries[path.Dir(file)] = true
		}
	}
	for _, file := range slices.Sorted(maps.Keys(s.ix.byFile)) {
		if held[file] || p.generates(file) || queries[path.Dir(file)] || s.in.Source.Old(file) != nil {
			continue
		}
		s.pickFuncs(s.ix.byFile[file], func(key string) string {
			return "executed " + show(key) + ", generated code the tree does not hold, which may list what a descriptor holds"
		})
	}
}

// readAsFiles picks the tests that can read what was generated as files,
// beside the code they link: those whose record opened a directory of the
// generated code, or one that is not in the tree, where such code or
// anything else may be generated, and those that executed a package which
// embeds a file that is not in the tree.
func (s *selection) readAsFiles(p *protoSources) {
	for _, dir := range slices.Sorted(maps.Keys(s.ix.readers)) {
		why := ", which the tree does not hold: generated files may stand in it"
		if in := slices.IndexFunc(p.gained, func(g gainedProto) bool { return strings.HasPrefix(dir, g.dir+"/") }); in >= 0 {
			why = ", where code generated from " + p.gained[in].file + " stands"
		} else if !strings.HasSuffix(dir, "/") || p.tree[dir] || inTestdata(dir) {
			continue
		}
		for _, at := range s.ix.readers[dir] {
			s.pick(at, s.ix.opened(at, dir)+why)
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(s.in.Map.Packages)) {
		for _, file := range s.in.Map.Packages[dir].Embeds {
			if !p.tree[file] {
				s.pickFuncs(s.ix.byDir[dir], func(string) string {
					return "executed the package " + dir + ", which embeds " + file + ", a file the tree does not hold and that may be generated"
				})
			}
		}
	}
}

// testsSee picks the tests that the test files of the package in dir let see
// a newcomer: those that can run a declaration that does (runners), and every
// test of the package where what runs as the process starts can, or where
// that cannot be told.
func (s *selection) testsSee(p *protoSources, dir string) {
	seen, asked := p.tested[dir]
	if !asked {
		seen = s.testsSeeing(p, dir)
		p.tested[dir] = seen
	}
	if seen.all != "" {
		s.pickPackage(dir, seen.all)
	}
	for _, name := range slices.Sorted(maps.Keys(seen.tests)) {
		s.pickTest(dir, name, seen.tests[name])
	}
}

// tested says which tests of a package its test files let see a newcomer,
// each with how, or why every one may.
type tested struct {
	all   string
	tests map[string]string
}

func (s *selection) testsSeeing(p *protoSources, dir string) tested {
	how := map[string]string{}
	for _, file := range s.in.Source.TestFiles(dir) {
		sightings, ok := p.sightingsIn(s.in.Source, file)
		if !ok {
			return tested{all: "the test file " + file + " of its package does not parse at the map's commit"}
		}
		for _, sight := range sightings {
			for _, key := range declaredKeys(sight.decl) {
				how[key] = key + " of " + file + " " + sight.how
			}
		}
	}
	if len(how) == 0 {
		return tested{}
	}
	refs := s.testRefsOf(dir)
	runners, why := refs.runners(how)
	if why != "" {
		return tested{all: why}
	}
	out := tested{tests: map[string]string{}}
	for _, at := range slices.Sorted(maps.Keys(runners)) {
		switch d := refs.decls[at]; {
		case d.start:
			return tested{all: "what runs as the process of its package starts can see it: " + runners[at]}
		case d.test:
			out.tests[d.key] = runners[at]
		}
	}
	return out
}

// runners returns the declarations of a package's test files that can run
// one of those in how, by their place, each with how: those that name it,
// directly or through others. What runs a method holds a value of its type,
// and so names the type, directly or through others: the method's own name,
// which others share, reaches nothing. why says why that cannot be told, ""
// where it can: the test files cannot be judged (testRefs.why), or a method
// is of a type the package's other code declares, which may call it.
func (r *testRefs) runners(how map[string]string) (runners map[int]string, why string) {
	if r.why != "" {
		return nil, r.why
	}
	naming := map[string][]int{}
	for at, d := range r.decls {
		for name := range d.refs {
			naming[name] = append(naming[name], at)
		}
	}
	runners = map[int]string{}
	var queue []int
	for at, d := range r.decls {
		if how[d.key] != "" {
			runners[at] = how[d.key]
			queue = append(queue, at)
		}
	}
	for ; len(queue) > 0; queue = queue[1:] {
		d := r.decls[queue[0]]
		if len(d.names) == 0 {
			continue
		}
		name := d.names[len(d.names)-1]
		if len(d.names) > 1 && !r.types[name] {
			return nil, "a test file of its package can see it, and " + d.key + " is a method of a type of its other code"
		}
		for _, at := range naming[name] {
			if _, had := runners[at]; !had {
				runners[at] = "it references " + strings.TrimPrefix(runners[queue[0]], "it references ")
				queue = append(queue, at)
			}
		}
	}
	return runners, ""
}

// declaredKeys returns what a declaration of a test file declares, by the
// keys testDecl has.
func declaredKeys(decl ast.Decl) []string {
	d, ok := decl.(*ast.GenDecl)
	if !ok {
		return []string{funcName(decl.(*ast.FuncDecl))}
	}
	var keys []string
	for _, spec := range d.Specs {
		switch x := spec.(type) {
		case *ast.TypeSpec:
			keys = append(keys, x.Name.Name)
		case *ast.ValueSpec:
			for _, name := range x.Names {
				keys = append(keys, name.Name)
			}
		}
	}
	return keys
}

// importerSees picks the tests that executed code generated from a proto
// file that imports a changed one, and says why they cannot be told.
func (s *selection) importerSees(importer, changed string) (problem string) {
	dir, _, ok := goPackage(s.in.Source.New(importer), s.in.Config)
	if !ok {
		return importer + ", which imports " + changed + ", names no go_package of the workspace"
	}
	s.pickFuncs(s.generatedFuncs(importer, dir), func(key string) string {
		return "executed " + show(key) + ", generated from " + importer + ", which imports " + changed
	})
	return ""
}
