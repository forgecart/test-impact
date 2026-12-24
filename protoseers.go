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
	"iter"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// What can see a declaration that came to a proto file (protoinit.go).
//
// Code that was there before the declaration does not name it. It can still
// meet it as it runs: whatever reads a descriptor, a registry or a type asks
// for one member by its name, or for all. These are the ways this file looks
// for.
//
//   - It lists what a descriptor, a registry or a Go type holds, counts what
//     it holds, or reads a place in such a list (memberLists), or it hands a
//     descriptor to code outside the workspace that may (taker), or anything
//     to a package whose work that is (descriptorImports) or to a template
//     (renders).
//   - It writes the fields of a message that no one set (printsUnset).
//   - It has the newcomer's name in a text, to look it up by.
//   - It names a Go type that grew, and so may ask at run time what the type
//     has, prints or satisfies: a message that gained a field, or a type with
//     a method for each rpc of a service that gained one (serves), which are
//     its interfaces and the one that serves none of it
//     (Unimplemented<Service>Handler). A type of the workspace that embeds
//     such a type grew with it, and is followed as well.
//   - It handles a message that gained a field within a message of another
//     file: what writes, reads or checks the outer one does so with the
//     inner one. The test then ran code generated from the outer one's file,
//     which imports the inner one's.
//   - It reads what was generated as files, beside the code it links: it
//     runs the go command on packages or loads them (goReaders), names such
//     a file, its directory or its package in a text (generatedFiles), opens
//     a go.mod, as the go command does however it is run, or a directory
//     such files may stand in, or embeds a file the tree does not hold
//     (readAsFiles).
//
// The code asked is that of the map's commit, which the tests were recorded
// with: a function that can see a newcomer reaches the tests that executed
// it. A declaration that landed since, in a file no record knows as it is
// now, leaves the answer open (landedSight). Generated code the tree does not
// hold cannot be asked, and is taken to see it (unread).
//
// A text does not show every way. A test that sees a newcomer is left out
// where a library outside the workspace lists the registry of its own accord,
// or a descriptor it was handed in a way no declaration shows (protonames.go)
// or by a method that has the name of one of the workspace's (taker);
// and where code that was there reads the name, the newcomer's or a generated
// file's, from a file or puts it together from parts.

// What the generators of Go code name after a service that is no type with a
// method for each rpc: serviceFuncs are what the names of functions start
// with, which make a client, or make or register what serves the service, and
// serviceTexts what those of constants end in, which hold the name of the
// service or of one rpc. A test that ran such a function ran generated code,
// and is picked for that (protoFile, unread).
var (
	serviceFuncs = []string{"New", "Register", "DRPCRegister"}
	serviceTexts = []string{"Name", "Procedure", "PathPrefix"}
)

// memberLists are the methods and functions that list, count or place what a
// descriptor, a registry or a Go type holds, by the kind of what came: only
// a list that gained something reads differently. "" are those that may show
// any of it.
var memberLists = map[string][]string{
	"rpc":     {"Methods", "Streams", "NumMethod", "GetServiceInfo"},
	"message": {"Messages", "RangeMessages", "NumMessages"},
	"enum":    {"Enums", "RangeEnums", "NumEnums"},
	"service": {"Services"},
	"field":   {"Fields", "Oneofs", "NumField", "VisibleFields", "NumMethod"},
	"":        {"RangeFiles", "RangeFilesByPackage", "Index"},
}

// listFields are those of memberLists that gRPC's own descriptor of a
// service (grpc.ServiceDesc) has as fields: they are read without a call, in
// a file that need not import anything of protobuf's.
var listFields = map[string]bool{"Methods": true, "Streams": true}

// lookups are the methods of a list of descriptors that return the one
// member of a name: a list read by them alone is not listed.
var lookups = map[string]bool{"ByName": true, "ByJSONName": true, "ByTextName": true}

// printsUnset are the options of protobuf's JSON that write a field no one
// set; every other writer leaves it out.
var printsUnset = []string{"EmitUnpopulated", "EmitDefaultValues"}

// generatedFiles are what the name of a file made from a proto file holds
// after a dot: of generated Go code (.pb.go, _grpc.pb.go, .pb.gw.go), or of a
// set of descriptors (.pb, .binpb, .protoset). connectFile is the end of the
// one generated for connect.
var generatedFiles = map[string]bool{"pb": true, "binpb": true, "protoset": true}

const connectFile = ".connect.go"

// goReaders are the packages that read the packages of a Go workspace, and
// goCommands the commands of the go command that do.
var (
	goReaders  = map[string]bool{"go/build": true, "go/importer": true, "golang.org/x/tools/go/packages": true}
	goCommands = map[string]bool{"build": true, "doc": true, "fix": true, "generate": true, "get": true, "install": true, "list": true, "mod": true, "run": true, "test": true, "tool": true, "vet": true, "work": true}
)

// newcomers is what the proto files gained, as code that was there could
// meet it.
type newcomers struct {
	// came is set where a declaration did: with a comment or the like alone,
	// what was generated differs as a text, and no descriptor does.
	came bool
	// lists are the names of what lists it (memberLists), and words the names
	// of messages, enums, services and rpcs. fields are those of fields, as
	// the generated Go code has them, and, set to true, as the proto file and
	// JSON do (named).
	lists, words, fields map[string]bool
	// places are the parts of a text that name a generated file, or a package
	// of generated code that grew, by the end of its directory, and dirs the
	// names of the directories generated code stands in: those the config has
	// (Generated.Dirs), and, of those over each package that grew, the
	// outermost that holds no Go file of the tree and the outermost the tree
	// does not hold at all.
	places []string
	dirs   map[string]bool
	// idents are the names naming which is seeing it, with why: those of
	// printsUnset where a message gained a field.
	idents map[string]string
	// grown are the proto files of which naming a Go type that grew is seeing
	// a newcomer: none where those types are followed to their users, all
	// where they are not (landedSight).
	grown []gainedProto
	// inner returns the directory of a package of the workspace by its
	// import path, clauses are the names in the clauses of the packages that
	// grew, by directory, and code is what the workspace's declarations say
	// of descriptors.
	inner   func(importPath string) (dir string, ok bool)
	clauses map[string]string
	code    descriptorCode
}

// newcomersOf gathers what the proto files gained. What the workspace's own
// files say, dirs and code, it leaves to protoSeers.
func newcomersOf(gained []gainedProto, inner func(importPath string) (string, bool)) newcomers {
	n := newcomers{inner: inner, clauses: map[string]string{}, lists: map[string]bool{}, words: map[string]bool{}, fields: map[string]bool{}, places: []string{connectFile}, dirs: map[string]bool{}, idents: map[string]string{}}
	list := func(kind string) {
		for _, name := range memberLists[kind] {
			n.lists[name] = true
		}
	}
	for _, g := range gained {
		n.clauses[g.dir] = g.pkg
		n.places = append(n.places, path.Join(path.Base(path.Dir(g.dir)), path.Base(g.dir)))
		for _, a := range g.added {
			n.came = true
			list("")
			list(a.Kind)
			if a.Kind != "field" {
				n.words[a.Name], n.words[camelCase(a.Name, true)] = true, true
				continue
			}
			for _, name := range []string{camelCase(a.Name, true), "Get" + camelCase(a.Name, true)} {
				n.fields[name] = n.fields[name]
			}
			n.fields[a.Name], n.fields[camelCase(a.Name, false)] = true, true
			for _, name := range printsUnset {
				n.idents[name] = "writes the fields of a message that are not set (" + name + ")"
			}
		}
	}
	return n
}

// camelCase is a field's name as JSON has it, or, with a capital first, a
// name as the generated Go code does, where a "_" that starts one is an X.
func camelCase(name string, capital bool) string {
	var b strings.Builder
	if capital && strings.HasPrefix(name, "_") {
		b.WriteByte('X')
	}
	for i, part := range strings.Split(name, "_") {
		if part != "" && (capital || i > 0) {
			part = strings.ToUpper(part[:1]) + part[1:]
		}
		b.WriteString(part)
	}
	return b.String()
}

// holds reports whether the code of the proto file goes to the package in dir:
// that of the messages, or one of the services under it.
func (g gainedProto) holds(dir string) bool {
	return dir == g.dir || path.Dir(dir) == g.dir
}

// grew reports whether a name of the package in dir is that of a Go type
// generated from the proto file that grew: a message that gained a field, or a
// type of a service that gained an rpc (serves).
func (g gainedProto) grew(dir, name string) bool {
	return g.holds(dir) && (dir == g.dir && g.messages[name] || slices.ContainsFunc(g.asked, func(service string) bool {
		return g.serves(dir, service, name)
	}))
}

// mayName reports whether a word may be the name of a Go type that grew,
// whichever package it is of.
func (g gainedProto) mayName(word string) bool {
	return g.messages[word] || slices.ContainsFunc(g.asked, func(service string) bool { return strings.Contains(word, service) })
}

// serves reports whether a name of the generated package in dir is that of a
// type with a method for each rpc of a service. Each generator has names of
// its own for the interfaces (OrderServiceHandler, OrderServiceServer, twirp's
// OrderService, drpc's DRPCOrderServiceServer) and for the type that serves
// none of it (UnimplementedOrderServiceHandler), and each holds the name of
// the service. So any name that does is taken for one, but for these:
//
//   - a message or an enum of the package, and what stands in one;
//   - a name of a service of the package whose own name holds this one's;
//   - what is of one rpc, and gRPC's descriptor of the service, which have a
//     "_" behind the service's name: who reads that descriptor is found by
//     what it reads (listFields);
//   - a function or a constant (serviceFuncs, serviceTexts).
func (g gainedProto) serves(dir, service, name string) bool {
	before, after, ok := strings.Cut(name, service)
	if !ok || strings.HasPrefix(after, "_") || slices.ContainsFunc(serviceFuncs, func(start string) bool { return strings.HasPrefix(before, start) }) || slices.ContainsFunc(serviceTexts, func(end string) bool { return strings.HasSuffix(after, end) }) {
		return false
	}
	if slices.ContainsFunc(g.services, func(other string) bool {
		return other != service && strings.Contains(other, service) && strings.Contains(name, other)
	}) {
		return false
	}
	return dir != g.dir || !slices.ContainsFunc(g.types, func(other string) bool { return name == other || strings.HasPrefix(name, other+"_") })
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
func (n newcomers) near(dir string, src []byte) bool {
	text, kept, members, member := string(src), n.code.kept[dir], n.code.members[dir], false
	for start, end := range wordsIn(text) {
		word := text[start:end]
		if _, field := n.fields[word]; field || n.words[word] || n.idents[word] != "" || kept[word] || namesDescriptor(word) || word == "protoregistry" || descriptorGetters[word] || word == "Execute" || word == "ExecuteTemplate" {
			return true
		}
		if slices.ContainsFunc(n.grown, func(g gainedProto) bool { return g.mayName(word) }) {
			return true
		}
		dotted := start > 0 && text[start-1] == '.'
		if dotted && (generatedFiles[word] || members[word]) {
			return true
		}
		member = member || dotted && n.code.shown[word]
		if !n.lists[word] {
			continue
		}
		next, called := bytes.CutPrefix(bytes.TrimLeft(src[end:], " \t\r\n"), []byte("("))
		if !called && dotted || called && (takesNothing(next) || takesFunc(word)) {
			return true
		}
	}
	if strings.Contains(text, `"go"`) || slices.ContainsFunc(n.places, func(place string) bool { return strings.Contains(text, place) }) {
		return true
	}
	for dir := range n.dirs {
		for _, part := range []string{`"` + dir + `"`, "`" + dir + "`", dir + "/", "/" + dir} {
			if strings.Contains(text, part) {
				return true
			}
		}
	}
	if !member && !slices.ContainsFunc(append([]string{"go/"}, descriptorPackages...), func(part string) bool { return strings.Contains(text, part) }) {
		return false
	}
	file, err := parser.ParseFile(token.NewFileSet(), "", src, parser.ImportsOnly)
	if err != nil {
		return true
	}
	imports := n.importsOf(dir, file)
	for _, dir := range imports.packages {
		if member && len(n.code.kept[dir])+len(n.code.members[dir]) > 0 {
			return true
		}
	}
	return len(imports.readers) > 0
}

// wordsIn yields where each word of a text that may be a name of a proto file
// starts and ends. A word behind a "\" comes without its first letter too,
// which the "\" may make a sign of.
func wordsIn(text string) iter.Seq2[int, int] {
	return func(yield func(start, end int) bool) {
		for at := 0; at < len(text); at++ {
			if !wordByte(text[at]) {
				continue
			}
			start := at
			for at < len(text) && wordByte(text[at]) {
				at++
			}
			if !yield(start, at) || start > 0 && text[start-1] == '\\' && start+1 < at && !yield(start+1, at) {
				return
			}
		}
	}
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

// sightings returns the declarations of a Go file of the package in dir that
// can see a newcomer, and false for a file that may have one and does not
// parse. No file has none.
func (n newcomers) sightings(dir string, src []byte) ([]sighting, bool) {
	if !n.near(dir, src) {
		return nil, true
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}
	imports := n.importsOf(dir, file)
	names := imports.bindings()
	var out []sighting
	for _, decl := range file.Decls {
		if d, ok := decl.(*ast.GenDecl); ok && d.Tok == token.IMPORT {
			continue
		}
		if how := n.seenIn(decl, imports, names.of(decl)); how != "" {
			out = append(out, sighting{decl, how, string(src[fset.Position(decl.Pos()).Offset:fset.Position(decl.End()).Offset])})
		}
	}
	return out, true
}

// seenIn says how a declaration of a file with those imports can see a
// newcomer; "" where it cannot.
func (n newcomers) seenIn(decl ast.Decl, imports descriptorImports, names bindings) (how string) {
	called, looked := calledIn(decl)
	// handed names what may list the descriptor that is among some values,
	// the arguments of a call of to or the fields of a literal of that type.
	handed := func(to ast.Expr, values []ast.Expr) string {
		if !n.came || !slices.ContainsFunc(values, names.descriptor) {
			return ""
		}
		return imports.taker(decl, to, names)
	}
	ast.Inspect(decl, func(node ast.Node) bool {
		if how != "" {
			return false
		}
		switch x := node.(type) {
		case *ast.CallExpr:
			method, _ := callee(x).(*ast.SelectorExpr)
			switch taker := handed(callee(x), x.Args); {
			case taker != "":
				how = "hands a descriptor to " + taker
			case n.came && method != nil && renders(method.Sel.Name, x.Args):
				how = "renders a template (" + method.Sel.Name + "), which may list what a descriptor holds"
			case method != nil && n.lists[method.Sel.Name] && !looked[x] && (len(x.Args) == 0 || takesFunc(method.Sel.Name)):
				how = "lists what a descriptor or a type holds (" + method.Sel.Name + ")"
			case runsGo(x.Args, method != nil && programCalls[method.Sel.Name]):
				how = "runs the go command, which reads generated code"
			}
		case *ast.CompositeLit:
			switch taker := handed(x.Type, x.Elts); {
			case taker != "":
				how = "hands a descriptor to " + taker
			case runsGo(x.Elts, false):
				how = "runs the go command, which reads generated code"
			}
		case *ast.AssignStmt:
			for i, to := range x.Lhs {
				if _, field := to.(*ast.SelectorExpr); field && n.came && i < len(x.Rhs) && names.descriptor(x.Rhs[i]) && imports.others[names.origin(to)] != "" {
					how = "hands a descriptor to " + imports.others[names.origin(to)]
				}
			}
		case *ast.SelectorExpr:
			q, _ := x.X.(*ast.Ident)
			switch {
			case q != nil && goReaders[imports.readers[q.Name]]:
				how = "reads Go packages by " + imports.readers[q.Name]
			case n.came && q != nil && imports.readers[q.Name] != "" && !(path.Base(imports.readers[q.Name]) == "protodesc" && strings.HasPrefix(x.Sel.Name, "NewFile")):
				how = "hands descriptors to " + imports.readers[q.Name]
			case n.lists[x.Sel.Name] && !called[x] && (imports.descriptors || listFields[x.Sel.Name]):
				how = "reads or hands on what lists a descriptor or a type (" + x.Sel.Name + ")"
			default:
				if q, ok := names.imported(x.X); ok {
					how = n.grownIn(imports.packages[q], x.Sel.Name)
				}
			}
		case *ast.Ident:
			// By its bare name, one of the file's package or of a dot import.
			how = cmp.Or(n.idents[x.Name], n.grownIn(imports.dir, x.Name), n.grownIn(imports.packages["."], x.Name))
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

// grownIn says how naming a declaration of the package in dir is seeing a
// newcomer: it is a Go type that grew (grown). "" where it is none.
func (n newcomers) grownIn(dir, name string) string {
	if !slices.ContainsFunc(n.grown, func(g gainedProto) bool { return g.grew(dir, name) }) {
		return ""
	}
	return "names " + name + ", whose generated type grew"
}

// renders reports whether a call of a method of that name with those
// arguments renders a template of the standard library, which calls the
// methods its text names on whatever it is handed and on what that holds. An
// Execute that takes a context is another.
func renders(method string, args []ast.Expr) bool {
	if method != "Execute" || len(args) != 2 {
		return method == "ExecuteTemplate"
	}
	first := strings.ToLower(types.ExprString(args[0]))
	return !strings.Contains(first, "ctx") && !strings.Contains(first, "context")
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

// named returns what a string literal names of what came, or of what is
// generated: the newcomer, by a word of the text; a file made from a proto
// file or a package that grew, by a part of it; or a directory generated
// files stand in, by an element of a path. The name of a field is a word of
// many a sentence: in a text with white space it counts where a quote, a
// colon or a brace follows it, as in JSON and in protobuf's text format,
// which have the proto file's name for it or JSON's.
func (n newcomers) named(literal string) string {
	text, err := strconv.Unquote(literal)
	if err != nil {
		text = literal
	}
	sentence := strings.ContainsFunc(text, unicode.IsSpace)
	for start, end := range wordsIn(text) {
		word := text[start:end]
		written, field := n.fields[word]
		switch {
		case n.words[word], field && !sentence, written && strings.IndexAny(strings.TrimLeft(text[end:], " "), "\"'`:{\\") == 0:
			return word
		case generatedFiles[word] && start > 0 && text[start-1] == '.':
			return "." + word
		}
	}
	if at := slices.IndexFunc(n.places, func(place string) bool { return strings.Contains(text, place) }); at >= 0 {
		return n.places[at]
	}
	for part := range strings.FieldsFuncSeq(text, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("\"'`=,:;<>()", r) }) {
		if (part == text || strings.Contains(part, "/")) && slices.ContainsFunc(strings.Split(part, "/"), func(dir string) bool { return n.dirs[dir] }) {
			return part
		}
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
// by name (memberLists). Protobuf's protodesc, one of them, turns a
// descriptor into a message that holds all of it, and its NewFile and
// NewFiles only make one from such a message; vanguard serves every method of
// a service it is given by name.
var descriptorPackages = []string{"reflect", "vanguard"}

// protoregistryPath is the import path of the registry of descriptors.
const protoregistryPath = "google.golang.org/protobuf/reflect/protoregistry"

// listNothing are packages outside the workspace that list nothing of a
// descriptor they are handed, or, as testing does, in the log of a test
// alone, beside those of protobuf's runtime, whose lists are known by name.
// Those of texts, paths and times take none: what a file hands them only has
// the name of one.
var listNothing = map[string]bool{
	"connectrpc.com/connect": true, "context": true, "maps": true, "slices": true, "testing": true,
	"bytes": true, "path": true, "path/filepath": true, "strconv": true, "strings": true, "time": true,
}

// keepers are the methods of protobuf's messages and of its registry that
// take a descriptor and list nothing of it.
var keepers = map[string]bool{"Clear": true, "Get": true, "Has": true, "Mutable": true, "NewField": true, "RegisterFile": true, "Set": true, "WhichOneof": true}

// descriptorImports is what the imports of a Go file say of the names its
// declarations use.
type descriptorImports struct {
	// packages are the names the file may call the packages by that it
	// imports, each with its directory for one of the workspace. readers are
	// those of the packages whose work is to read whole descriptors
	// (descriptorPackages) or Go packages (goReaders), and others those of the
	// ones outside the workspace that may list a descriptor they are handed,
	// each with its import path.
	packages, readers, others map[string]string
	// descriptors is set for a file that imports a package of protobuf's or
	// names the variable of a descriptor: a method of its may be handed on
	// uncalled there.
	descriptors bool
	// code is what the workspace's declarations say of descriptors, those of
	// the file's own package, in dir, among them.
	code descriptorCode
	dir  string
}

// taker names what may list a descriptor that a declaration hands to a
// function or a method: a package outside the workspace, or a method, whose
// text does not show whose it is. "" is what does not list it: protobuf's
// own (keepers), and the workspace's, which is asked itself. A method counts
// as the workspace's where its name is not exported, or is that of one of its
// methods that takes a descriptor: where the text does not show whose a value
// is, that is nearly always so, and a library's method of the same name is not
// told apart. Such a method may hand the descriptor on to one of its own name.
func (d descriptorImports) taker(decl ast.Decl, to ast.Expr, names bindings) string {
	q := names.origin(to)
	method, ok := to.(*ast.SelectorExpr)
	if !ok || q != "" && d.packages[q] == "" {
		return d.others[q]
	}
	if _, ok := names.imported(method.X); ok {
		return ""
	}
	name := method.Sel.Name
	within, _ := decl.(*ast.FuncDecl)
	if keepers[name] || !ast.IsExported(name) || d.code.takers[name] && (within == nil || within.Name.Name != name) {
		return ""
	}
	return "the method " + name
}

// importsOf reads the imports of a file of the package in dir.
func (n newcomers) importsOf(dir string, file *ast.File) descriptorImports {
	out := descriptorImports{packages: map[string]string{}, readers: map[string]string{}, others: map[string]string{}, code: n.code, dir: dir}
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		names := packageNamesOf(importPath)
		inner, ok := n.inner(importPath)
		switch clause := n.clauses[inner]; {
		case spec.Name != nil:
			names = []string{spec.Name.Name}
		case clause != "":
			names = []string{clause}
		}
		for _, name := range names {
			out.packages[name] = inner
		}
		if ok {
			continue
		}
		protobuf := strings.HasPrefix(importPath, "google.golang.org/protobuf/")
		out.descriptors = out.descriptors || protobuf
		kind := out.others
		switch {
		case goReaders[importPath], !slices.Contains([]string{"reflect", protoreflectPath, protoregistryPath}, importPath) && slices.ContainsFunc(descriptorPackages, func(part string) bool { return strings.Contains(importPath, part) }):
			kind = out.readers
		case protobuf, listNothing[versionless(importPath)]:
			continue
		}
		for _, name := range names {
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

// versionless is an import path without the "/v2" of a module's version.
func versionless(importPath string) string {
	if version, ok := strings.CutPrefix(path.Base(importPath), "v"); ok && strings.Trim(version, "0123456789") == "" {
		return path.Dir(importPath)
	}
	return importPath
}

// packageNamesOf returns the names a package may have in its clause, which is
// not in sight: that of its directory, without what tells its version and
// that it is Go.
func packageNamesOf(importPath string) []string {
	name, _, _ := strings.Cut(path.Base(versionless(importPath)), ".v")
	return []string{name, strings.TrimPrefix(name, "go-"), strings.TrimSuffix(name, "-go")}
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
	if p.newcomers.lists == nil {
		p.newcomers = newcomersOf(p.gained, s.in.Config.PackageDir)
		s.generatedDirs(p)
		s.readDescriptorCode(p)
	}
	if seen.problem = s.landedSight(p); seen.problem != "" {
		return seen
	}
	// A selection of its own, in which no proto file answers for a descriptor:
	// what it cannot tell reaches every test. The code a build left in the
	// working tree is asked for nothing, as where there is none.
	if p.apart == nil {
		p.apart = s.read.withoutProtos()
	}
	o := p.apart.selection(s.in)
	o.landings, o.left, o.byTest = s.landings, func(file string) bool { return !p.tree[file] }, true
	packages := slices.Sorted(maps.Keys(s.in.Map.Packages))
	held := map[string]bool{}
	for _, dir := range packages {
		for _, file := range s.in.Source.GoFiles(dir) {
			if held[file] = p.tree[file]; held[file] && !p.generates(file) {
				o.seesIn(p, dir, file)
			}
		}
	}
	if p.newcomers.came {
		o.unread(p, held)
	}
	o.readAsFiles(p)
	for _, dir := range slices.Sorted(maps.Keys(s.in.Tests)) {
		o.testsSee(p, dir)
	}
	for _, g := range p.gained {
		for _, dir := range packages {
			if !g.holds(dir) {
				continue
			}
			o.users(dir, cmp.Or(p.newcomers.clauses[dir], path.Base(dir)), o.grownNames(p, g, dir), nil, g.file+", from which it is generated,")
		}
		if len(g.messages) == 0 {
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

// grownNames returns the names of the Go types that grew in the package in
// dir, to which code of the proto file g goes. The package itself is not there
// to say which types it has: these are the names of such types that stand in
// the files that may name one, those of the package and of its importers.
func (s *selection) grownNames(p *protoSources, g gainedProto, dir string) []string {
	names := map[string]bool{}
	for _, user := range append([]string{dir}, s.ix.importers[dir]...) {
		for _, file := range append(s.in.Source.GoFiles(user), s.in.Source.TestFiles(user)...) {
			if !p.tree[file] {
				continue
			}
			text := string(s.in.Source.New(file))
			for start, end := range wordsIn(text) {
				if word := text[start:end]; g.grew(dir, word) {
					names[word] = true
				}
			}
		}
	}
	return sortedKeys(names)
}

// generatedDirs notes the directories generated code stands in
// (newcomers.dirs).
func (s *selection) generatedDirs(p *protoSources) {
	dirs := p.newcomers.dirs
	for _, dir := range s.in.Config.Generated.Dirs {
		dirs[dir] = true
	}
	// code are the directories a Go file of the tree lies under.
	code := map[string]bool{}
	for file := range p.tree {
		for dir := path.Dir(file); strings.HasSuffix(file, ".go") && !code[dir]; dir = path.Dir(dir) {
			code[dir] = true
		}
	}
	for _, g := range p.gained {
		for dir := g.dir; dir != "." && !code[dir]; dir = path.Dir(dir) {
			if above := path.Dir(dir); code[above] || !p.tree[dir+"/"] && p.tree[above+"/"] {
				dirs[path.Base(dir)] = true
			}
		}
	}
}

// landedSight says why the records do not show every test that can see a
// newcomer: a declaration that can came or changed in a Go file landed since
// the map's commit, so no test was recorded with it. "" where none did. A
// declaration of the change itself is judged as any change is; one in a file
// that landed too is not told from it here. Nor does one count that names a
// type of the workspace which grew with what it embeds: every change of a
// server would. A test that ran such a declaration as it was has a record
// older than its code, and what the declaration comes to there is followed
// from the type as it is now.
func (s *selection) landedSight(p *protoSources) string {
	n := p.newcomers
	n.grown = p.gained
	for _, c := range s.in.Since {
		if !strings.HasSuffix(c.Path, ".go") || inTestdata(c.Path) || p.generates(c.Path) {
			continue
		}
		seen, ok := n.sightings(path.Dir(c.Path), s.in.Source.New(c.Path))
		had, okBefore := n.sightings(path.Dir(c.Path), s.in.Source.Old(c.Path))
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
		sightings, ok := p.newcomers.sightings(path.Dir(file), src(file))
		seen = sighted{sightings, ok}
		p.sighted[file] = seen
	}
	return seen.sightings, seen.ok
}

// seesIn picks the tests that a Go file of the package in dir, no test file,
// lets see a newcomer. What a builder of shared state sees (Share), the
// tests that stand on that state do; and of a function that went since the
// map was recorded, a test that lost one of the package (Test.Lost) may have
// executed any.
func (s *selection) seesIn(p *protoSources, dir, file string) {
	sightings, ok := p.sightingsIn(s.in.Source, file)
	if !ok {
		s.pickLinks(dir, "its binary links the package "+dir+", whose file "+file+" does not parse at the map's commit")
		return
	}
	for _, sight := range sightings {
		fn, ok := sight.decl.(*ast.FuncDecl)
		if !ok {
			s.pickLinks(dir, "its binary links the package "+dir+", and a declaration of "+file+" outside its functions "+sight.how)
			continue
		}
		what := file + " " + funcName(fn)
		s.pickKeyAs(FuncKey(file, funcName(fn)), "executed "+what+", which "+sight.how, what+", which a test executes in one run and not in another, "+sight.how)
		for _, share := range s.in.Config.sharesOf(file) {
			c := Change{Path: file, Status: 'M'}
			if built, _ := s.reachesChange(share, c, GoChange{Funcs: []string{funcName(fn)}}); built {
				s.pickShared(share, c, GoChange{File: true}, what+" "+sight.how)
			}
		}
		for _, at := range s.ix.lost[dir] {
			s.pick(at, "executed a function of "+dir+" that the tree no longer has under that name, and "+what+" "+sight.how)
		}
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
// beside the code they link: those whose record opened a go.mod, as the go
// command does before it reads a package, whatever started it, a directory
// of the generated code, or one that is not in the tree, where such code or
// anything else may be generated, and those that executed a package which
// embeds a file that is not in the tree.
func (s *selection) readAsFiles(p *protoSources) {
	for _, file := range slices.Sorted(maps.Keys(s.ix.readers)) {
		in := slices.IndexFunc(p.gained, func(g gainedProto) bool { return strings.HasPrefix(file, g.dir+"/") })
		why := ""
		switch {
		case in >= 0:
			why = ", where code generated from " + p.gained[in].file + " stands"
		case inTestdata(file):
			continue
		case moduleFile(file):
			why = ", as the go command does, which reads generated code"
		case strings.HasSuffix(file, "/") && !p.tree[file]:
			why = ", which the tree does not hold: generated files may stand in it"
		default:
			continue
		}
		for _, at := range s.ix.readers[file] {
			s.pick(at, s.ix.opened(at, file)+why)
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
	s.pickTested(dir, seen)
}

// pickTested picks the tests of the package in dir that seen names.
func (s *selection) pickTested(dir string, seen tested) bool {
	reached := seen.all != "" && s.pickPackage(dir, seen.all)
	for _, name := range slices.Sorted(maps.Keys(seen.tests)) {
		reached = s.pickTest(dir, name, seen.tests[name]) || reached
	}
	return reached
}

// pickRunners is what users does with a test file of the package in dir where
// it asks for the tests that can run a declaration (byTest): it picks those
// that can run one of the file's that names a changed one, which why words.
// With onlyDirect set, at the level declUses=direct, what the types, the
// variables and the constants among them reach is withheld.
func (s *selection) pickRunners(dir, file string, uses Uses, why string, onlyDirect bool) bool {
	pick := func(keys []string) bool {
		how := map[string]string{}
		for _, key := range keys {
			how[key] = key + " of " + file + why
		}
		return s.pickTested(dir, s.testsRunning(dir, how))
	}
	reached := pick(uses.Funcs)
	if onlyDirect {
		s.withhold(func() bool { return pick(uses.Decls) })
		return reached
	}
	return pick(uses.Decls) || reached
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
	return s.testsRunning(dir, how)
}

// testsRunning returns the tests of the package in dir that can run one of
// the declarations of its test files in how (runners). A blank variable whose
// initialiser cannot fail as the process starts runs nothing there: it has the
// compiler ask whether a type satisfies an interface.
func (s *selection) testsRunning(dir string, how map[string]string) tested {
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
		case d.key == "_" && !d.fails:
			continue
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
		if len(d.names) > 1 && !r.own[d.pkg+"."+name] {
			return nil, "a test file of its package can see it, and " + d.key + " is a method of a type of its other code"
		}
		for _, at := range r.naming(name) {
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
